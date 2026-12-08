package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/factory/hooks"
	"github.com/nuulab/goflow/pkg/factory/sandbox"
)

// PushRules are the push gate's limits.
type PushRules struct {
	MaxFileBytes   int64 // 1 MiB
	MaxPaths       int   // 2000
	MaxLines       int   // 100000
	MaxBundleBytes int64 // 64 MiB
	MaxCommits     int   // 500
	// Governed paths no agent push may change (hooks.AgentInstructionPaths
	// are always included; nil Governed means hooks.DefaultGoverned).
	Governed []string
	// ProtectedBranches are never a push target ("main", "master").
	ProtectedBranches []string
	// BranchPattern every target branch must match (optional).
	BranchPattern *regexp.Regexp
	// AllowMergeCommits is false for every agent job.
	AllowMergeCommits bool
	// RequireCoAuthoredBy requires a Co-Authored-By trailer on every commit.
	RequireCoAuthoredBy bool
	// ForbiddenTrailers may not appear on a pushed commit.
	ForbiddenTrailers []string
	// SecretPatterns replace DefaultSecretPatterns when non-nil.
	SecretPatterns []*regexp.Regexp
}

// DefaultSecretPatterns find common credentials in added lines.
var DefaultSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{40,}`),
	regexp.MustCompile(`-----BEGIN ((RSA|EC|DSA|OPENSSH|PGP|ENCRYPTED) )?PRIVATE KEY( BLOCK)?-----`),
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\bsk-(ant-|proj-)?[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`),
}

func (r PushRules) withDefaults() PushRules {
	if r.MaxFileBytes <= 0 {
		r.MaxFileBytes = 1 << 20
	}
	if r.MaxPaths <= 0 {
		r.MaxPaths = 2000
	}
	if r.MaxLines <= 0 {
		r.MaxLines = 100000
	}
	if r.MaxBundleBytes <= 0 {
		r.MaxBundleBytes = 64 << 20
	}
	if r.MaxCommits <= 0 {
		r.MaxCommits = 500
	}
	if r.Governed == nil {
		r.Governed = hooks.DefaultGoverned
	}
	if r.ProtectedBranches == nil {
		r.ProtectedBranches = []string{"main", "master"}
	}
	if r.ForbiddenTrailers == nil {
		r.ForbiddenTrailers = []string{"Factory-Approval", "Approved-by", "Factory-Receipt"}
	}
	if r.SecretPatterns == nil {
		r.SecretPatterns = DefaultSecretPatterns
	}
	return r
}

// PushRequest is what the Pusher pushes after every check passed.
type PushRequest struct {
	RepoDir string // the runner-owned repository
	Ref     string // refs/goflow/incoming/<sandbox>
	Branch  string // the target branch
	Head    string // the head commit
	Job     *Job
}

// Pusher pushes a checked ref to the remote. GitPusher is the default.
type Pusher interface {
	Push(ctx context.Context, req PushRequest) error
}

// PushGate exports an agent's commits without running anything on the host
// and checks them before any push.
type PushGate struct {
	// Provider creates the export container (same sandbox name, offline,
	// worktree read-only).
	Provider sandbox.Provider
	// Image is the gate image (with git).
	Image string
	// RepoDir holds the runner-owned repositories (<repo>.git). Each must
	// already contain the job's base commit (keep it fetched from the
	// remote).
	RepoDir string
	Pusher  Pusher
	Rules   PushRules
	// Git is the git binary on the host ("git").
	Git string
}

// PushInput describes one job's push.
type PushInput struct {
	Job     *Job
	Sandbox string
	Key     string
	WorkDir string // host worktree (mounted read-only in the export)
	OutDir  string // host /out of the job
	// Secrets are values that must never appear in the pushed diff (the
	// run's own tokens).
	Secrets []string
}

// PushCheckResult is one check of the gate.
type PushCheckResult struct {
	Name   string `json:"name"`
	Result string `json:"result"` // pass, fail
	Detail string `json:"detail,omitempty"`
}

// PushReport is the gate's outcome.
type PushReport struct {
	Branch   string            `json:"branch"`
	Head     string            `json:"head,omitempty"`
	Commits  []string          `json:"commits,omitempty"`
	Checks   []PushCheckResult `json:"checks"`
	Rejected bool              `json:"rejected"`
	Pushed   bool              `json:"pushed"`
	Nothing  bool              `json:"nothing_to_push,omitempty"`
}

// Summary lists the failing checks.
func (p *PushReport) Summary() string {
	var f []string
	for _, c := range p.Checks {
		if c.Result != "pass" {
			f = append(f, c.Name+": "+c.Detail)
		}
	}
	return "push rejected: " + strings.Join(f, "; ")
}

func (p *PushReport) add(name string, ok bool, detail string) {
	res := "pass"
	if !ok {
		res, p.Rejected = "fail", true
	}
	p.Checks = append(p.Checks, PushCheckResult{Name: name, Result: res, Detail: detail})
}

var gitConfigSafe = []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=", "-c", "diff.external=",
	"-c", "core.pager=cat", "-c", "credential.helper=", "-c", "submodule.recurse=false"}

// Run exports, imports, checks and pushes.
func (g *PushGate) Run(ctx context.Context, in PushInput) (*PushReport, error) {
	job := in.Job
	rules := g.Rules.withDefaults()
	rep := &PushReport{Branch: job.Branch}
	if job.Branch == "" || job.BaseSHA == "" || job.Repo == "" {
		return rep, errors.New("push gate: the job has no branch, base or repository")
	}
	bundle, err := g.export(ctx, in)
	if err != nil {
		return rep, err
	}
	if bundle == "" {
		rep.Nothing = true
		return rep, nil
	}
	repo := filepath.Join(g.RepoDir, filepath.Base(job.Repo)+".git")
	ref := "refs/goflow/incoming/" + in.Sandbox
	if err := g.importBundle(ctx, repo, bundle, job.Branch, ref, rules.MaxBundleBytes); err != nil {
		return rep, err
	}
	head, err := g.git(ctx, repo, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return rep, err
	}
	rep.Head = head
	g.check(ctx, repo, ref, in, rules, rep)
	if rep.Rejected {
		return rep, nil
	}
	if g.Pusher == nil {
		return rep, errors.New("push gate: no pusher configured")
	}
	if err := g.Pusher.Push(ctx, PushRequest{RepoDir: repo, Ref: ref, Branch: job.Branch, Head: head, Job: job}); err != nil {
		return rep, fmt.Errorf("push: %w", err)
	}
	rep.Pushed = true
	return rep, nil
}

// export runs git bundle create in an offline container with the worktree
// read-only and returns the host path of the bundle ("" when there is
// nothing new).
func (g *PushGate) export(ctx context.Context, in PushInput) (string, error) {
	pushDir := filepath.Join(in.OutDir, ".push")
	if err := os.RemoveAll(pushDir); err != nil {
		return "", err
	}
	if err := os.Mkdir(pushDir, 0o777); err != nil {
		return "", err
	}
	_ = os.Chmod(pushDir, 0o777)
	spec := sandbox.NewSpec(in.Key, in.Sandbox, g.Image, labelValue(in.Job.ID))
	spec.Mounts = append(spec.Mounts,
		sandbox.Mount{Type: "bind", Source: in.WorkDir, Target: "/work", ReadOnly: true},
		sandbox.Mount{Type: "bind", Source: pushDir, Target: "/out"})
	spec.TimeoutMs = (10 * time.Minute).Milliseconds()
	if _, err := g.Provider.Create(ctx, spec); err != nil {
		return "", fmt.Errorf("push gate: export container: %w", err)
	}
	defer g.Provider.Destroy(context.WithoutCancel(ctx), in.Sandbox)
	if err := g.Provider.Verify(ctx, in.Sandbox, spec); err != nil {
		return "", fmt.Errorf("push gate: export container: %w", err)
	}
	argv := append([]string{"git"}, gitConfigSafe...)
	argv = append(argv, "-c", "safe.directory=*", "-C", "/work", "bundle", "create", "/out/push.bundle",
		"refs/heads/"+in.Job.Branch, "^"+in.Job.BaseSHA)
	res, err := g.Provider.Exec(ctx, in.Sandbox, argv, sandbox.ExecOptions{WorkDir: "/work", Timeout: 5 * time.Minute})
	if err != nil {
		return "", fmt.Errorf("push gate: bundle: %w", err)
	}
	if res.ExitCode != 0 {
		if strings.Contains(string(res.Stderr), "empty bundle") {
			return "", nil
		}
		return "", fmt.Errorf("push gate: bundle: exit %d: %s", res.ExitCode, strings.TrimSpace(string(res.Stderr)))
	}
	return filepath.Join(pushDir, "push.bundle"), nil
}

// importBundle fetches the bundle into the runner's repository.
func (g *PushGate) importBundle(ctx context.Context, repo, bundle, branch, ref string, max int64) error {
	f, err := openRegular(bundle)
	if err != nil {
		return fmt.Errorf("push gate: bundle: %w", err)
	}
	st, _ := f.Stat()
	f.Close()
	if st.Size() > max {
		return fmt.Errorf("push gate: bundle is %d bytes, over %d", st.Size(), max)
	}
	// Copy it out of the agent-writable folder first.
	tmp, err := os.CreateTemp("", "goflow-push-*.bundle")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	data, err := readRegular(bundle, max)
	if err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	tmp.Close()
	if _, err := os.Stat(repo); err != nil {
		return fmt.Errorf("push gate: repository %s: %w", repo, err)
	}
	if _, err := g.git(ctx, repo, "bundle", "verify", tmp.Name()); err != nil {
		return fmt.Errorf("push gate: bundle does not apply (is the base in the runner's repository?): %w", err)
	}
	_, err = g.git(ctx, repo, "fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", tmp.Name(),
		"+refs/heads/"+branch+":"+ref)
	return err
}

func (g *PushGate) git(ctx context.Context, repo string, args ...string) (string, error) {
	bin := g.Git
	if bin == "" {
		bin = "git"
	}
	full := append(append([]string{}, gitConfigSafe...), args...)
	cmd := exec.CommandContext(ctx, bin, full...)
	cmd.Dir = repo
	cmd.Env = append(scrubbedEnv(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_DIR="+repo, "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// check runs every rule on the imported commits.
func (g *PushGate) check(ctx context.Context, repo, ref string, in PushInput, rules PushRules, rep *PushReport) {
	job := in.Job
	// Branch: from the job record, never the agent.
	branchOK := !slices.Contains(rules.ProtectedBranches, job.Branch) && !strings.HasPrefix(job.Branch, "refs/") &&
		(rules.BranchPattern == nil || rules.BranchPattern.MatchString(job.Branch))
	rep.add("branch", branchOK, job.Branch)

	// Ancestry.
	_, err := g.git(ctx, repo, "merge-base", "--is-ancestor", job.BaseSHA, ref)
	rep.add("ancestry", err == nil, "base "+job.BaseSHA)

	// Commits and merges.
	revs, err := g.git(ctx, repo, "rev-list", "--parents", "--reverse", job.BaseSHA+".."+ref)
	if err != nil {
		rep.add("commits", false, err.Error())
		return
	}
	var merges []string
	for _, line := range strings.Split(revs, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		rep.Commits = append(rep.Commits, f[0])
		if len(f) > 2 {
			merges = append(merges, f[0][:12])
		}
	}
	rep.add("commit_count", len(rep.Commits) > 0 && len(rep.Commits) <= rules.MaxCommits, fmt.Sprintf("%d commits", len(rep.Commits)))
	rep.add("no_merge_commits", rules.AllowMergeCommits || len(merges) == 0, strings.Join(merges, ", "))

	// Paths: governed, areas, count, size, lines.
	numstat, err := g.git(ctx, repo, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--numstat", job.BaseSHA, ref)
	if err != nil {
		rep.add("paths", false, err.Error())
		return
	}
	var paths, governed, outside, big []string
	lines := 0
	for _, l := range strings.Split(numstat, "\n") {
		f := strings.SplitN(l, "\t", 3)
		if len(f) != 3 {
			continue
		}
		p := f[2]
		paths = append(paths, p)
		a, _ := strconv.Atoi(f[0])
		d, _ := strconv.Atoi(f[1])
		lines += a + d
		if isGoverned(p, rules.Governed) {
			governed = append(governed, p)
		}
		if len(job.Areas) > 0 && !inAreas(p, job.Areas) {
			outside = append(outside, p)
		}
	}
	tree, _ := g.git(ctx, repo, "ls-tree", "-r", "-l", ref)
	for _, l := range strings.Split(tree, "\n") {
		meta, p, ok := strings.Cut(l, "\t")
		if !ok || !slices.Contains(paths, p) {
			continue
		}
		fs := strings.Fields(meta)
		if len(fs) == 4 {
			if n, err := strconv.ParseInt(fs[3], 10, 64); err == nil && n > rules.MaxFileBytes {
				big = append(big, p)
			}
		}
	}
	rep.add("governed_paths", len(governed) == 0, strings.Join(clipList(governed), ", "))
	rep.add("areas", len(outside) == 0, strings.Join(clipList(outside), ", "))
	rep.add("size", len(paths) <= rules.MaxPaths && lines <= rules.MaxLines && len(big) == 0,
		fmt.Sprintf("%d paths, %d lines; over %d bytes: %s", len(paths), lines, rules.MaxFileBytes, strings.Join(clipList(big), ", ")))

	// Secret scan over added lines, including the run's own tokens.
	diff, err := g.git(ctx, repo, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "-U0", job.BaseSHA, ref)
	if err != nil {
		rep.add("secret_scan", false, err.Error())
	} else {
		var hits []string
		file := ""
		for _, l := range strings.Split(diff, "\n") {
			if p, ok := strings.CutPrefix(l, "+++ b/"); ok {
				file = p
				continue
			}
			if !strings.HasPrefix(l, "+") || strings.HasPrefix(l, "+++") {
				continue
			}
			for _, s := range in.Secrets {
				if len(s) >= 8 && strings.Contains(l, s) {
					hits = append(hits, file+": the run's own token")
				}
			}
			for _, re := range rules.SecretPatterns {
				if re.MatchString(l) {
					hits = append(hits, file+": matches "+re.String()[:min(24, len(re.String()))])
				}
			}
		}
		rep.add("secret_scan", len(hits) == 0, strings.Join(clipList(hits), "; "))
	}

	// Trailers and author.
	logOut, err := g.git(ctx, repo, "log", "--format=%H%x00%ae%x00%B%x1e", job.BaseSHA+".."+ref)
	if err != nil {
		rep.add("trailers", false, err.Error())
		return
	}
	var trailerErrs, authorErrs []string
	for _, rec := range strings.Split(logOut, "\x1e") {
		parts := strings.SplitN(strings.TrimLeft(rec, "\n"), "\x00", 3)
		if len(parts) != 3 {
			continue
		}
		sha, email, body := parts[0][:min(12, len(parts[0]))], parts[1], parts[2]
		if job.AuthorEmail != "" && !strings.EqualFold(email, job.AuthorEmail) {
			authorErrs = append(authorErrs, sha+" by "+email)
		}
		tr := Trailers(body)
		for k, want := range job.Trailers {
			got, ok := tr[strings.ToLower(k)]
			if !ok || (want != "" && !slices.Contains(got, want)) {
				trailerErrs = append(trailerErrs, fmt.Sprintf("%s: %s must be %q", sha, k, want))
			}
		}
		for _, k := range rules.ForbiddenTrailers {
			if _, ok := tr[strings.ToLower(k)]; ok {
				trailerErrs = append(trailerErrs, fmt.Sprintf("%s: %s may not be pushed", sha, k))
			}
		}
		if rules.RequireCoAuthoredBy {
			if _, ok := tr["co-authored-by"]; !ok {
				trailerErrs = append(trailerErrs, sha+": Co-Authored-By is required")
			}
		}
	}
	rep.add("trailers", len(trailerErrs) == 0, strings.Join(clipList(trailerErrs), "; "))
	rep.add("author", len(authorErrs) == 0, strings.Join(clipList(authorErrs), "; "))
}

// Trailers parses the trailer block (the last paragraph of "Key: value"
// lines) of a commit message. Keys are lower-cased.
func Trailers(msg string) map[string][]string {
	paras := strings.Split(strings.TrimSpace(strings.ReplaceAll(msg, "\r\n", "\n")), "\n\n")
	out := map[string][]string{}
	if len(paras) < 2 {
		return out
	}
	last := paras[len(paras)-1]
	re := regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9-]*):\s*(.*)$`)
	for _, l := range strings.Split(last, "\n") {
		m := re.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			return map[string][]string{} // not a pure trailer block
		}
		k := strings.ToLower(m[1])
		out[k] = append(out[k], strings.TrimSpace(m[2]))
	}
	return out
}

func isGoverned(p string, governed []string) bool {
	lp := strings.ToLower(p)
	for _, pat := range hooks.AgentInstructionPaths {
		lpat := strings.ToLower(pat)
		if hooks.MatchGlob(lpat, lp) || hooks.MatchGlob("**/"+lpat, lp) {
			return true
		}
	}
	for _, pat := range governed {
		if hooks.MatchGlob(pat, p) {
			return true
		}
	}
	return false
}

func inAreas(p string, areas []string) bool {
	for _, a := range areas {
		if hooks.MatchGlob(a, p) {
			return true
		}
	}
	return false
}

func clipList(s []string) []string {
	if len(s) > 10 {
		return append(s[:10:10], fmt.Sprintf("and %d more", len(s)-10))
	}
	return s
}

// scrubbedEnv is the process environment without credentials.
func scrubbedEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || sensitive(name) || strings.HasPrefix(name, "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func sensitive(name string) bool {
	u := strings.ToUpper(name)
	for _, part := range []string{"TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "API_KEY", "APIKEY", "PRIVATE",
		"_KEY", "AUTH", "SESSION", "COOKIE", "AWS_", "GITHUB_", "GH_", "SSH_"} {
		if strings.Contains(u, part) {
			return true
		}
	}
	return false
}

/* ───────────────────────── the git pusher ───────────────────────── */

// GitPusher pushes from the runner's repository to Remote, authenticating
// with an HTTP header from Auth (e.g. "Authorization: Basic …" built from a
// short-lived push token minted for this job's lease). The token is passed
// through the environment of this one git process only, never written to
// any config.
type GitPusher struct {
	Remote string
	Auth   func(ctx context.Context, req PushRequest) (header string, err error)
	Git    string
}

// Push implements Pusher.
func (p *GitPusher) Push(ctx context.Context, req PushRequest) error {
	bin := p.Git
	if bin == "" {
		bin = "git"
	}
	args := append(append([]string{}, gitConfigSafe...), "push", "--no-verify", "--porcelain", p.Remote,
		req.Head+":refs/heads/"+req.Branch)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.RepoDir
	cmd.Env = append(scrubbedEnv(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_DIR="+req.RepoDir)
	if p.Auth != nil {
		h, err := p.Auth(ctx, req)
		if err != nil {
			return err
		}
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0="+h)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git push: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
