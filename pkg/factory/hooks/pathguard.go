package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// DefaultWriteTools are the tools PathGuard treats as writes.
var DefaultWriteTools = []string{"write_file", "edit_file", "append_file", "delete_file", "move_file", "create_directory"}

// DefaultReadTools are the tools PathGuard checks for the protected places.
var DefaultReadTools = []string{"read_file", "list_directory", "file_info", "search_files"}

// AgentInstructionPaths are paths no agent may change, at any depth and in
// any case: they would tell a later agent what to do.
var AgentInstructionPaths = []string{".claude/**", ".mcp.json", "CLAUDE.md", "AGENTS.md", ".cursor/**", ".github/copilot-instructions.md"}

// DefaultGoverned are the governed paths no building agent writes (relative
// to the worktree; ** matches any depth). factory/** is the factory's own
// skills, settings and evals; .factory/** is the project's factory files;
// lockfiles change only through the dependency path; workflows only for
// devops (remove the entry for that role).
var DefaultGoverned = []string{
	"factory/**", ".factory/**", ".github/workflows/**",
	"**/go.sum", "**/Cargo.lock", "**/package-lock.json", "**/pnpm-lock.yaml", "**/yarn.lock",
	"**/uv.lock", "**/poetry.lock", "**/packages.lock.json",
}

// PathGuard is the PreToolUse guard for file tools. It resolves the target
// (relative paths against Workdir, symlinks followed for the existing part)
// and denies:
//
//   - any tool on a Protected path (by default the run folder, /proc, /sys,
//     .git config and hooks, the hook state mirror);
//   - writes outside Writable (Workdir, /tmp and /out by default);
//   - writes into any .git directory;
//   - writes when ReadOnly;
//   - writes to Governed paths and agent instruction files;
//   - writes inside Workdir outside Areas, when Areas is set;
//   - writes outside OutputOnly roots, when OutputOnly is set.
type PathGuard struct {
	Workdir    string
	Writable   []string
	Protected  []string
	Governed   []string // nil: DefaultGoverned; empty slice: none
	Areas      []string // globs relative to Workdir
	OutputOnly []string // when set, writes only under these roots
	ReadOnly   bool
	WriteTools []string
	ReadTools  []string
}

// Name implements PreToolHook.
func (g *PathGuard) Name() string { return "path_guard" }

func (g *PathGuard) workdir() string {
	if g.Workdir == "" {
		return "/work"
	}
	return filepath.Clean(g.Workdir)
}

// PreToolUse implements PreToolHook.
func (g *PathGuard) PreToolUse(_ context.Context, call ToolCall) Decision {
	writeTools, readTools := g.WriteTools, g.ReadTools
	if writeTools == nil {
		writeTools = DefaultWriteTools
	}
	if readTools == nil {
		readTools = DefaultReadTools
	}
	write := slices.Contains(writeTools, call.Tool)
	if !write && !slices.Contains(readTools, call.Tool) {
		return Allow
	}
	paths, err := toolPaths(call.Input)
	if err != nil {
		return Deny("bad_input", "%v", err)
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}
	for _, p := range paths {
		if d := g.check(p, write); d.Deny {
			return d
		}
	}
	return Allow
}

func (g *PathGuard) check(p string, write bool) Decision {
	ws := g.workdir()
	if r, err := Resolve("/", ws); err == nil {
		ws = r
	}
	abs, err := Resolve(ws, p)
	if err != nil {
		return Deny("unresolvable", "path %q: %v", p, err)
	}
	protected := g.Protected
	if protected == nil {
		protected = []string{"/run/factory", "/proc", "/sys", "/home/agent/.claude",
			filepath.Join(ws, ".git", "config"), filepath.Join(ws, ".git", "hooks"),
			filepath.Join(ws, ".factory", "markers"), filepath.Join(ws, ".factory", "stop_state.json")}
	}
	for _, pr := range protected {
		rp, err := Resolve("/", pr)
		if err != nil {
			rp = filepath.Clean(pr)
		}
		if within(abs, rp) || within(abs, filepath.Clean(pr)) {
			return Deny("protected", "%s is protected", abs)
		}
	}
	if !write {
		return Allow
	}
	if g.ReadOnly {
		return Deny("read_only_role", "this role writes no files")
	}
	writable := g.Writable
	if writable == nil {
		writable = []string{ws, "/tmp", "/out"}
	}
	if !withinAny(abs, writable) {
		return Deny("outside_writable", "%s is outside the places this sandbox may write (%s)", abs, strings.Join(writable, ", "))
	}
	if len(g.OutputOnly) > 0 && !withinAny(abs, g.OutputOnly) {
		return Deny("output_only", "this role writes only under %s", strings.Join(g.OutputOnly, ", "))
	}
	for _, part := range strings.Split(filepath.ToSlash(abs), "/") {
		if part == ".git" {
			return Deny("git_internals", "%s is inside .git, which agents may not write", abs)
		}
	}
	if !within(abs, ws) {
		return Allow // /tmp or /out: no governed paths or areas there
	}
	rel, _ := filepath.Rel(ws, abs)
	rel = filepath.ToSlash(rel)
	for _, pat := range AgentInstructionPaths {
		if MatchGlob(strings.ToLower(pat), strings.ToLower(rel)) || MatchGlob("**/"+strings.ToLower(pat), strings.ToLower(rel)) {
			return Deny("governed", "%s is an agent instruction file, which no agent may change", rel)
		}
	}
	governed := g.Governed
	if governed == nil {
		governed = DefaultGoverned
	}
	for _, pat := range governed {
		if MatchGlob(pat, rel) {
			return Deny("governed", "%s is a governed path (%s) this role may not change", rel, pat)
		}
	}
	if len(g.Areas) > 0 {
		for _, a := range g.Areas {
			if MatchGlob(a, rel) {
				return Allow
			}
		}
		return Deny("outside_areas", "%s is outside the checkpoint's areas (%s); note the needed change in your handoff as an issue", rel, strings.Join(g.Areas, ", "))
	}
	return Allow
}

// toolPaths extracts the path arguments of a file tool's input.
func toolPaths(input json.RawMessage) ([]string, error) {
	var m map[string]any
	if err := json.Unmarshal(input, &m); err != nil {
		var s string
		if json.Unmarshal(input, &s) != nil {
			return nil, errors.New("file tool input is neither an object nor a string")
		}
		return []string{strings.TrimSpace(s)}, nil
	}
	var out []string
	for _, k := range []string{"path", "file_path", "directory", "dir", "source", "destination", "target"} {
		if v, ok := m[k].(string); ok {
			out = append(out, v)
		}
	}
	return out, nil
}

// Resolve maps p into an absolute, clean path: relative paths are relative to
// ws, and symlinks are followed for the longest existing prefix (so a link
// inside the worktree pointing out of it resolves to its target).
func Resolve(ws, p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || p == "." {
		p = ws
	}
	if strings.ContainsRune(p, 0) {
		return "", errors.New("path contains NUL")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(ws, p)
	}
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var tail []string
	cur := p
	for {
		parent := filepath.Dir(cur)
		tail = append([]string{filepath.Base(cur)}, tail...)
		if parent == cur {
			return p, nil
		}
		if r, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(append([]string{r}, tail...)...), nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		cur = parent
	}
}

func within(p, root string) bool {
	return p == root || strings.HasPrefix(p, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
}

func withinAny(p string, roots []string) bool {
	for _, r := range roots {
		if rr, err := Resolve("/", r); err == nil && within(p, rr) {
			return true
		}
		if within(p, filepath.Clean(r)) {
			return true
		}
	}
	return false
}

// MatchGlob matches a slash-separated path against a glob where "**" matches
// any number of segments (including none) and the other segments use
// path.Match syntax.
func MatchGlob(pattern, name string) bool {
	return matchSegs(strings.Split(strings.Trim(pattern, "/"), "/"), strings.Split(strings.Trim(name, "/"), "/"))
}

func matchSegs(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			rest := pat[1:]
			if len(rest) == 0 {
				return true
			}
			for i := 0; i <= len(name); i++ {
				if matchSegs(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], name[0]); err != nil || !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

/* ───────────────────────── grant guard ───────────────────────── */

// GrantGuard is the PreToolUse guard for MCP tools. Tools named
// Prefix+<tool> run only when <tool> is in Granted; any other MCP-looking
// name ("mcp__<server>__…") is denied unless its server is in Servers.
type GrantGuard struct {
	// Prefix of the factory MCP tools ("mcp__factory__" when empty).
	Prefix string
	// Granted tool names (without the prefix). Nil allows every tool of the
	// factory server (the gatekeeper still checks the grant).
	Granted []string
	// Servers are other in-process MCP servers allowed by name.
	Servers []string
}

// Name implements PreToolHook.
func (g *GrantGuard) Name() string { return "grant_guard" }

// PreToolUse implements PreToolHook.
func (g *GrantGuard) PreToolUse(_ context.Context, call ToolCall) Decision {
	prefix := g.Prefix
	if prefix == "" {
		prefix = "mcp__factory__"
	}
	if tool, ok := strings.CutPrefix(call.Tool, prefix); ok {
		if g.Granted != nil && !slices.Contains(g.Granted, tool) {
			return Deny("not_granted", "the tool %s is not granted to your hire", tool)
		}
		return Allow
	}
	if rest, ok := strings.CutPrefix(call.Tool, "mcp__"); ok {
		server, _, _ := strings.Cut(rest, "__")
		if !slices.Contains(g.Servers, server) {
			return Deny("unknown_server", "there is no MCP server %q in this session", server)
		}
	}
	return Allow
}
