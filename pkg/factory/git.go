package factory

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Git identity used for the factory's commits and local merges.
const (
	gitAuthorName  = "GoFlow Factory"
	gitAuthorEmail = "factory@goflow.invalid"
)

// sensitiveEnv reports whether an environment variable must not reach a
// command the factory runs on behalf of an agent or a check.
func sensitiveEnv(name string) bool {
	u := strings.ToUpper(name)
	for _, prefix := range []string{"AWS_", "GITHUB_", "GH_", "GIT_CONFIG", "ANTHROPIC_", "OPENAI_", "GEMINI_", "GOOGLE_", "AZURE_", "AI_GATEWAY", "VERCEL_", "GOFLOW_", "REDIS_", "DATABASE_", "PG"} {
		if strings.HasPrefix(u, prefix) {
			return true
		}
	}
	for _, part := range []string{"TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "API_KEY", "APIKEY", "PRIVATE", "_KEY", "AUTH", "SESSION", "COOKIE"} {
		if strings.Contains(u, part) {
			return true
		}
	}
	return false
}

// scrubbedEnv returns the process environment without credentials.
func scrubbedEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || sensitiveEnv(name) {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

// gitCmd runs git with hooks disabled, no prompts and a scrubbed environment.
// extraEnv is appended (used for the GitHub auth header).
func gitCmd(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	full := append([]string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "user.name=" + gitAuthorName,
		"-c", "user.email=" + gitAuthorEmail,
		"-c", "commit.gpgsign=false",
		"-c", "advice.detachedHead=false",
	}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = dir
	cmd.Env = scrubbedEnv(append([]string{"GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}, extraEnv...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = out
		}
		return out, &gitError{args: args, msg: msg, err: err}
	}
	return out, nil
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return gitCmd(ctx, dir, nil, args...)
}

type gitError struct {
	args []string
	msg  string
	err  error
}

func (e *gitError) Error() string {
	return fmt.Sprintf("git %s: %s", strings.Join(e.args, " "), lastLines(e.msg, 6))
}
func (e *gitError) Unwrap() error { return e.err }

func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// githubAuthEnv returns environment entries that give git an Authorization
// header for github.com through GIT_CONFIG_* variables: the token is never
// written to .git/config or a remote URL, and never appears in argv.
func githubAuthEnv(gitHost, token string) []string {
	if token == "" {
		return nil
	}
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	return []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http." + strings.TrimSuffix(gitHost, "/") + "/.extraheader",
		"GIT_CONFIG_VALUE_0=AUTHORIZATION: basic " + basic,
	}
}

func isGitRepo(ctx context.Context, path string) bool {
	if path == "" {
		return false
	}
	_, err := git(ctx, path, "rev-parse", "--git-dir")
	return err == nil
}

func revParse(ctx context.Context, dir, rev string) (string, error) {
	return git(ctx, dir, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
}

// addWorktree creates (or reuses, on a retry) a worktree of repo at ws on
// branch, cut from base. It returns the base commit.
func addWorktree(ctx context.Context, repo, ws, branch, base string) (string, error) {
	baseSHA, err := revParse(ctx, repo, base)
	if err != nil {
		return "", fmt.Errorf("default branch %q not found in %s: %w", base, repo, err)
	}
	if isGitRepo(ctx, ws) {
		cur, _ := git(ctx, ws, "rev-parse", "--abbrev-ref", "HEAD")
		if cur == branch {
			return baseSHA, nil
		}
		return "", fmt.Errorf("workspace %s exists on branch %q, not %q", ws, cur, branch)
	}
	if err := os.MkdirAll(filepath.Dir(ws), 0o700); err != nil {
		return "", err
	}
	if _, err := git(ctx, repo, "worktree", "add", "-B", branch, ws, baseSHA); err != nil {
		return "", err
	}
	return baseSHA, nil
}

// cloneWorkspace clones a GitHub repository into ws and creates branch from
// the default branch. It returns the base commit.
func cloneWorkspace(ctx context.Context, cloneURL, authHost, token, ws, branch, base string) (string, error) {
	auth := githubAuthEnv(authHost, token)
	if isGitRepo(ctx, ws) {
		cur, _ := git(ctx, ws, "rev-parse", "--abbrev-ref", "HEAD")
		if cur != branch {
			return "", fmt.Errorf("workspace %s exists on branch %q, not %q", ws, cur, branch)
		}
		baseSHA, err := revParse(ctx, ws, "origin/"+base)
		return baseSHA, err
	}
	if err := os.MkdirAll(filepath.Dir(ws), 0o700); err != nil {
		return "", err
	}
	if _, err := gitCmd(ctx, filepath.Dir(ws), auth, "clone", "--no-tags", "--branch", base, cloneURL, ws); err != nil {
		return "", err
	}
	baseSHA, err := revParse(ctx, ws, "HEAD")
	if err != nil {
		return "", err
	}
	if _, err := git(ctx, ws, "checkout", "-B", branch); err != nil {
		return "", err
	}
	return baseSHA, nil
}

// commitAll stages every change in ws and commits it. changed is false (and
// no commit is made) when the tree has no changes.
func commitAll(ctx context.Context, ws, message string) (sha string, changed bool, err error) {
	if _, err := git(ctx, ws, "add", "-A"); err != nil {
		return "", false, err
	}
	if _, err := git(ctx, ws, "diff", "--cached", "--quiet"); err == nil {
		head, herr := revParse(ctx, ws, "HEAD")
		return head, false, herr
	} else if exitCode(err) != 1 {
		return "", false, err
	}
	if _, err := git(ctx, ws, "commit", "--no-verify", "-q", "-m", message); err != nil {
		return "", false, err
	}
	head, err := revParse(ctx, ws, "HEAD")
	return head, true, err
}

// worktreeClean reports whether ws has no uncommitted changes (untracked
// files included).
func worktreeClean(ctx context.Context, ws string) (bool, error) {
	out, err := git(ctx, ws, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return false, err
	}
	return out == "", nil
}

// diffFrom returns the diff of HEAD against base, truncated to max bytes.
func diffFrom(ctx context.Context, ws, base string, max int) string {
	out, err := git(ctx, ws, "diff", "--stat", "--patch", base+"..HEAD")
	if err != nil {
		return "(diff unavailable: " + err.Error() + ")"
	}
	if max > 0 && len(out) > max {
		return out[:max] + fmt.Sprintf("\n… (diff truncated, %d more bytes)", len(out)-max)
	}
	return out
}

// pushBranch pushes branch from ws to origin with the token header.
func pushBranch(ctx context.Context, ws, authHost, token, branch string) error {
	_, err := gitCmd(ctx, ws, githubAuthEnv(authHost, token), "push", "--force-with-lease", "origin", branch+":refs/heads/"+branch)
	return err
}

// removeWorktree removes a mission's worktree (or clone).
func removeWorktree(ctx context.Context, repo, ws string) {
	if ws == "" {
		return
	}
	if repo != "" && isGitRepo(ctx, repo) {
		if _, err := git(ctx, repo, "worktree", "remove", "--force", ws); err == nil {
			return
		}
	}
	_ = os.RemoveAll(ws)
	if repo != "" {
		_, _ = git(ctx, repo, "worktree", "prune")
	}
}

// ErrMergeConflict is returned when a local merge conflicts.
var ErrMergeConflict = errors.New("merge_conflict")

// mergeLocal merges the receipt's exact head into the default branch of a
// local repository with a merge commit and returns the new default-branch
// commit. It refuses when branch no longer points at headSHA (the receipt
// would not cover what is merged). When the default branch is checked out
// in a worktree, the merge runs there (it must be clean); otherwise the
// merge commit is built with merge-tree and the ref is moved with a
// compare-and-swap update-ref. Nothing is ever forced.
func mergeLocal(ctx context.Context, repo, defaultBranch, branch, headSHA, message string) (string, error) {
	cur, err := revParse(ctx, repo, "refs/heads/"+branch)
	if err != nil {
		return "", fmt.Errorf("branch %s not found: %w", branch, err)
	}
	if !strings.EqualFold(cur, headSHA) {
		return "", fmt.Errorf("%w: branch %s is at %s, the receipt is for %s", ErrReceiptStale, branch, short(cur), short(headSHA))
	}
	baseRef := "refs/heads/" + defaultBranch
	oldMain, err := revParse(ctx, repo, baseRef)
	if err != nil {
		return "", fmt.Errorf("default branch %s not found: %w", defaultBranch, err)
	}
	if checkout := worktreeFor(ctx, repo, baseRef); checkout != "" {
		clean, err := gitTrackedClean(ctx, checkout)
		if err != nil {
			return "", err
		}
		if !clean {
			return "", fmt.Errorf("local_checkout_dirty: %s has uncommitted changes on %s; commit or stash them, then retry", checkout, defaultBranch)
		}
		if _, err := git(ctx, checkout, "merge", "--no-ff", "--no-edit", "-m", message, headSHA); err != nil {
			_, _ = git(ctx, checkout, "merge", "--abort")
			return "", fmt.Errorf("%w: %v", ErrMergeConflict, err)
		}
		return revParse(ctx, checkout, "HEAD")
	}
	tree, err := git(ctx, repo, "merge-tree", "--write-tree", oldMain, headSHA)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrMergeConflict, err)
	}
	tree = strings.SplitN(tree, "\n", 2)[0]
	commit, err := git(ctx, repo, "commit-tree", tree, "-p", oldMain, "-p", headSHA, "-m", message)
	if err != nil {
		return "", err
	}
	if _, err := git(ctx, repo, "update-ref", baseRef, commit, oldMain); err != nil {
		return "", fmt.Errorf("default branch moved during the merge: %w", err)
	}
	return commit, nil
}

// gitTrackedClean reports whether tracked files in dir have no changes.
func gitTrackedClean(ctx context.Context, dir string) (bool, error) {
	out, err := git(ctx, dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return false, err
	}
	return out == "", nil
}

// worktreeFor returns the path of the worktree that has ref checked out, or "".
func worktreeFor(ctx context.Context, repo, ref string) string {
	out, err := git(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return ""
	}
	var path string
	bare := false
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			path, bare = strings.TrimPrefix(line, "worktree "), false
		case line == "bare":
			bare = true
		case strings.HasPrefix(line, "branch "):
			if strings.TrimPrefix(line, "branch ") == ref && !bare {
				return path
			}
		}
	}
	return ""
}

// diffStatsFrom returns files changed, lines added/deleted, and changed paths
// between base and HEAD (or working tree when includeWorkingTree is true).
func diffStatsFrom(ctx context.Context, ws, base string, includeWorkingTree bool) DiffStats {
	var stats DiffStats
	args := []string{"diff", "--numstat"}
	if base != "" {
		if includeWorkingTree {
			args = append(args, base)
		} else {
			args = append(args, base+"..HEAD")
		}
	}
	out, err := git(ctx, ws, args...)
	if err == nil && out != "" {
		for _, line := range strings.Split(out, "\n") {
			parts := strings.Split(line, "\t")
			if len(parts) < 3 {
				continue
			}
			add, _ := strconv.Atoi(parts[0])
			del, _ := strconv.Atoi(parts[1])
			path := strings.TrimSpace(parts[2])
			if path == "" {
				continue
			}
			stats.FilesChanged++
			stats.LinesAdded += add
			stats.LinesDeleted += del
			stats.ChangedPaths = append(stats.ChangedPaths, path)
		}
	}
	if includeWorkingTree {
		if untracked, uerr := git(ctx, ws, "ls-files", "--others", "--exclude-standard"); uerr == nil && untracked != "" {
			seen := map[string]bool{}
			for _, p := range stats.ChangedPaths {
				seen[p] = true
			}
			for _, line := range strings.Split(untracked, "\n") {
				p := strings.TrimSpace(line)
				if p == "" || seen[p] {
					continue
				}
				seen[p] = true
				stats.FilesChanged++
				stats.ChangedPaths = append(stats.ChangedPaths, p)
				if raw, rerr := os.ReadFile(filepath.Join(ws, p)); rerr == nil {
					stats.LinesAdded += bytes.Count(raw, []byte{'\n'}) + 1
				}
			}
		}
	}
	return stats
}

// ensureBranch ensures refs/heads/<branch> exists in repo, creating it at fromRef if missing.
func ensureBranch(ctx context.Context, repo, branch, fromRef string) (string, error) {
	if sha, err := revParse(ctx, repo, "refs/heads/"+branch); err == nil {
		return sha, nil
	}
	baseSHA, err := revParse(ctx, repo, fromRef)
	if err != nil {
		return "", fmt.Errorf("base ref %q not found: %w", fromRef, err)
	}
	if _, err := git(ctx, repo, "branch", branch, baseSHA); err != nil {
		return "", err
	}
	return baseSHA, nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
