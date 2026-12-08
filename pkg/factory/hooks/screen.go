package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
)

// DefaultDenyCommands is the command screen's deny list: an argv[0] (or the
// first two words, for "git push") here is refused at once, without asking
// the decider. It covers privilege escalation,
// network tools, infrastructure and forge CLIs, publishing, background
// persistence, environment dumps and shell indirection, and git commands that
// talk to a remote or change config.
var DefaultDenyCommands = []string{
	"sudo", "su", "doas",
	"curl", "wget", "nc", "ncat", "socat", "ssh", "scp", "sftp", "rsync", "telnet", "ftp",
	"docker", "podman", "kubectl", "helm", "flux", "aws", "az", "gcloud", "flyctl", "fly", "railway",
	"vault", "bao", "terraform", "tofu", "bicep", "gh", "hub",
	"cargo publish", "npm publish", "pnpm publish", "yarn publish", "twine", "dotnet nuget push", "go install",
	"nohup", "setsid", "disown", "systemctl", "crontab", "at",
	"env", "printenv", "export", "set", "declare", "eval", "source", ".", "exec",
	"sh", "bash", "zsh", "dash", "ksh", "csh", "tcsh", "fish", "xargs",
	"git push", "git remote", "git config", "git fetch", "git pull", "git clone", "git ls-remote",
	"git submodule", "git credential", "git daemon", "git send-email", "git filter-branch",
}

// DefaultPrefixEnv are the only VAR=value assignments allowed in front of a
// command.
var DefaultPrefixEnv = []string{"CI", "NO_COLOR", "FORCE_COLOR", "RUST_BACKTRACE", "RUST_LOG", "CARGO_TERM_COLOR", "BASE", "GOFLAGS", "CGO_ENABLED"}

// Decider is a local decision model (such as Laya): it is asked about
// a command the allow-list does not cover.
type Decider interface {
	Decide(ctx context.Context, req DecideRequest) (DecideResult, error)
}

// DecideRequest is one question to the decider.
type DecideRequest struct {
	Area   string         `json:"area"`
	Group  string         `json:"group"`
	Inputs map[string]any `json:"inputs"`
}

// DecideResult is the decider's answer.
type DecideResult struct {
	// Effective is the effective answer ("safe" or "risky").
	Effective string `json:"effective"`
	// RoutedTo is "act" when the answer is confident enough to act on.
	RoutedTo   string  `json:"routed_to"`
	Confidence float64 `json:"confidence"`
}

// CommandScreen is the PreToolUse screen for the command tool. A command runs
// only if it is not denied and either every word matches the allow-list
// (and names no path outside Roots, no ~ or $VARIABLE, no ".."), or the
// Decider answers safe, routed to act, at MinConfidence or more. With no
// Decider anything outside the allow-list is denied.
type CommandScreen struct {
	// Tool is the tool to screen ("run_command" when empty).
	Tool string
	// Allow are allow-list entries: an executable ("go") or an executable
	// and its first words ("go test", "git status"). Matched on word
	// boundaries.
	Allow []string
	// Deny replaces DefaultDenyCommands when non-nil.
	Deny []string
	// Roots are the absolute paths a command may name ("/work", "/tmp",
	// "/out" when empty).
	Roots []string
	// PrefixEnv replaces DefaultPrefixEnv when non-nil.
	PrefixEnv []string
	// Decider is asked about everything else (optional).
	Decider Decider
	// MinConfidence for a decider allow (0.9 when zero).
	MinConfidence float64
	// DecideTimeout bounds the decider call (3s when zero).
	DecideTimeout time.Duration
	// Role, Profile and Workdir are passed to the decider.
	Role, Profile, Workdir string
}

// Name implements PreToolHook.
func (c *CommandScreen) Name() string { return "command_screen" }

// PreToolUse implements PreToolHook.
func (c *CommandScreen) PreToolUse(ctx context.Context, call ToolCall) Decision {
	tool := c.Tool
	if tool == "" {
		tool = "run_command"
	}
	if call.Tool != tool {
		return Allow
	}
	argv, err := CommandArgv(call.Input)
	if err != nil {
		return Deny("bad_input", "%v", err)
	}
	if len(argv) == 0 {
		return Deny("empty", "empty command")
	}
	envs, argv := splitPrefixEnv(argv)
	if len(argv) == 0 {
		return Deny("empty", "only variable assignments, no command")
	}
	if strings.ContainsAny(argv[0], `/\`) {
		return Deny("path_command", "give the executable's name, not a path (%q)", argv[0])
	}
	deny := c.Deny
	if deny == nil {
		deny = DefaultDenyCommands
	}
	if e := matchEntry(deny, argv); e != "" {
		return Deny("denylist", "%q is never allowed in a sandbox", e)
	}
	notes := c.facts(envs, argv)
	if len(notes) == 0 && matchEntry(c.Allow, argv) != "" {
		return Allow
	}
	if c.Decider == nil {
		why := "it is not on the allow-list"
		if len(notes) > 0 {
			why = strings.Join(notes, "; ")
		}
		return Deny("not_allowlisted", "no decider is configured, so only allow-listed commands run: %s", why)
	}
	timeout := c.DecideTimeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := c.Decider.Decide(dctx, DecideRequest{Area: "sandbox", Group: "command", Inputs: map[string]any{
		"command": strings.Join(argv, " "), "cwd": c.Workdir, "role": c.Role, "profile": c.Profile,
		"notes": strings.Join(notes, "; "),
	}})
	if err != nil {
		return Deny("decider_error", "the command could not be screened: %v", err)
	}
	minC := c.MinConfidence
	if minC == 0 {
		minC = 0.9
	}
	switch {
	case res.Effective == "safe" && res.RoutedTo == "act" && res.Confidence >= minC:
		return Allow
	case res.Effective == "risky" && res.RoutedTo == "act":
		return Deny("risky", "the screen judged this command risky (possible injection)")
	default:
		return Deny("unsure", "the screen could not confirm this command is safe (%s, %.2f)", res.Effective, res.Confidence)
	}
}

// facts lists why argv is not plainly allow-listable.
func (c *CommandScreen) facts(envs, argv []string) []string {
	var notes []string
	allowEnv := c.PrefixEnv
	if allowEnv == nil {
		allowEnv = DefaultPrefixEnv
	}
	for _, e := range envs {
		name, _, _ := strings.Cut(e, "=")
		if !slices.Contains(allowEnv, name) {
			notes = append(notes, "sets "+name+" in front of the command")
		}
	}
	roots := c.Roots
	if len(roots) == 0 {
		roots = []string{"/work", "/tmp", "/out"}
	}
	for _, a := range argv[1:] {
		switch {
		case strings.Contains(a, "$(") || strings.Contains(a, "`") || strings.Contains(a, "<("):
			notes = append(notes, "contains a substitution")
		case strings.Contains(a, "$"):
			notes = append(notes, "names a $VARIABLE")
		case strings.HasPrefix(a, "~"):
			notes = append(notes, "names a ~ path")
		}
		for _, part := range strings.FieldsFunc(a, func(r rune) bool { return r == '=' || r == ',' || r == ':' }) {
			if slices.Contains(strings.Split(part, "/"), "..") {
				notes = append(notes, "has a .. path segment")
			}
			if path.IsAbs(part) && !underAny(path.Clean(part), roots) {
				notes = append(notes, "names a path outside the worktree ("+part+")")
			}
		}
		if a == ".git" || strings.HasPrefix(a, ".git/") || strings.Contains(a, "/.git/") {
			notes = append(notes, "reaches into .git")
		}
		for _, op := range []string{";", "&&", "||", "|", "&", ">", "<"} {
			if a == op || strings.HasPrefix(a, ">") || strings.HasPrefix(a, "2>") {
				notes = append(notes, "uses a shell operator (there is no shell)")
				break
			}
		}
	}
	return dedupe(notes)
}

// matchEntry returns the first entry that argv starts with, word for word.
func matchEntry(entries, argv []string) string {
	for _, e := range entries {
		words := strings.Fields(e)
		if len(words) == 0 || len(words) > len(argv) {
			continue
		}
		ok := true
		for i, w := range words {
			if argv[i] != w {
				ok = false
				break
			}
		}
		if ok {
			return e
		}
	}
	return ""
}

func splitPrefixEnv(argv []string) (envs, rest []string) {
	i := 0
	for ; i < len(argv); i++ {
		name, _, ok := strings.Cut(argv[i], "=")
		if !ok || name == "" || strings.ToUpper(name) != name || strings.ContainsAny(name, "-/.") {
			break
		}
		envs = append(envs, argv[i])
	}
	return envs, argv[i:]
}

func underAny(p string, roots []string) bool {
	for _, r := range roots {
		r = path.Clean(r)
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

func dedupe(in []string) []string {
	var out []string
	for _, s := range in {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// CommandArgv extracts the argv of a run_command input: {"command": "go test
// ./...", "args": ["-run", "X"]} or a bare string. The command line is split
// on whitespace with single and double quotes honoured; nothing else of a
// shell applies.
func CommandArgv(input json.RawMessage) ([]string, error) {
	var params struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		var s string
		if json.Unmarshal(input, &s) != nil {
			return nil, fmt.Errorf("command input is neither an object nor a string")
		}
		params.Command = s
	}
	return append(SplitArgs(params.Command), params.Args...), nil
}

// SplitArgs splits a command line on whitespace, honouring single and double
// quotes (no escapes, no expansion).
func SplitArgs(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	has := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, has = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if has || cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if has || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

/* ───────────────────────── destructive guard ───────────────────────── */

// DestructiveGuard refuses destructive forms whatever the allow-list says:
// recursive rm outside /tmp, git reset --hard, git clean, git checkout or
// restore of everything, branch and tag deletion, history rewriting and
// force flags on git.
type DestructiveGuard struct {
	// Tool is the tool to guard ("run_command" when empty).
	Tool string
}

// Name implements PreToolHook.
func (g *DestructiveGuard) Name() string { return "destructive_guard" }

// PreToolUse implements PreToolHook.
func (g *DestructiveGuard) PreToolUse(_ context.Context, call ToolCall) Decision {
	tool := g.Tool
	if tool == "" {
		tool = "run_command"
	}
	if call.Tool != tool {
		return Allow
	}
	argv, err := CommandArgv(call.Input)
	if err != nil {
		return Deny("bad_input", "%v", err)
	}
	_, argv = splitPrefixEnv(argv)
	if len(argv) == 0 {
		return Allow
	}
	has := func(flags ...string) bool {
		for _, a := range argv[1:] {
			for _, f := range flags {
				if a == f || (len(f) == 2 && strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, f[1:])) {
					return true
				}
			}
		}
		return false
	}
	switch argv[0] {
	case "rm":
		if has("-r", "-R", "--recursive") {
			for _, a := range argv[1:] {
				if !strings.HasPrefix(a, "-") && !strings.HasPrefix(path.Clean(a), "/tmp/") {
					return Deny("destructive", "recursive rm is allowed only under /tmp")
				}
			}
		}
	case "git":
		if len(argv) < 2 {
			return Allow
		}
		sub := argv[1]
		switch {
		case sub == "reset" && has("--hard", "--merge", "--keep"):
			return Deny("destructive", "git reset --hard discards work")
		case sub == "clean":
			return Deny("destructive", "git clean deletes untracked files")
		case (sub == "checkout" || sub == "restore") && slices.Contains(argv[2:], "."):
			return Deny("destructive", "git %s . discards every change", sub)
		case (sub == "branch" || sub == "tag") && has("-d", "-D", "--delete"):
			return Deny("destructive", "deleting branches or tags is not allowed")
		case sub == "rebase" || sub == "filter-repo" || sub == "replace" || sub == "update-ref" || sub == "reflog" || sub == "gc" || sub == "prune":
			return Deny("destructive", "git %s rewrites history or removes objects", sub)
		case has("--force", "-f") && (sub == "checkout" || sub == "switch" || sub == "branch" || sub == "worktree"):
			return Deny("destructive", "forced git %s discards work", sub)
		case sub == "commit" && has("--amend", "--no-verify"):
			return Deny("destructive", "amend and --no-verify are not allowed; make a new commit")
		}
	}
	return Allow
}

/* ───────────────────────── Laya client ───────────────────────── */

// HTTPDecider calls a Laya-style decision service: POST <URL>/v1/decide with
// the request as JSON, answered with a DecideResult.
type HTTPDecider struct {
	URL    string
	Client *http.Client
}

// Decide implements Decider.
func (d *HTTPDecider) Decide(ctx context.Context, req DecideRequest) (DecideResult, error) {
	body, _ := json.Marshal(req)
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(d.URL, "/")+"/v1/decide", bytes.NewReader(body))
	if err != nil {
		return DecideResult{}, err
	}
	hr.Header.Set("Content-Type", "application/json")
	c := d.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(hr)
	if err != nil {
		return DecideResult{}, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return DecideResult{}, fmt.Errorf("decider: HTTP %d", resp.StatusCode)
	}
	var out DecideResult
	if err := json.Unmarshal(data, &out); err != nil {
		return DecideResult{}, fmt.Errorf("decider: %w", err)
	}
	return out, nil
}
