package factory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/tools"
)

// Tool sandboxing. Every tool an agent gets is confined to the mission's
// workspace:
//   - file tools come from tools.FileToolkit limited to the workspace; a
//     relative path is resolved against the workspace, and any path through
//     a ".git" directory is refused (hooks and config there would run on the
//     host);
//   - run_command runs only executables named in the project's shell_allow,
//     directly (no shell, no wrappers), in the workspace, with a scrubbed
//     environment (no tokens or keys), a timeout and an output cap;
//   - git tools are read-only (status, log, diff); the factory itself makes
//     every commit, push and merge.

var shellWrappers = []string{"sh", "bash", "zsh", "dash", "ksh", "csh", "tcsh", "fish", "env", "sudo", "doas",
	"nohup", "nice", "time", "xargs", "timeout", "exec", "eval", "su", "ssh", "scp", "curl", "wget"}

// agentTools builds the tool registry for a role in a workspace.
func agentTools(ws string, write bool, shellAllow []string) (*tools.Registry, error) {
	reg := tools.NewRegistry()
	fileKit := tools.FileToolkit(ws)
	for _, t := range fileKit.Tools {
		if t.Name == "write_file" && !write {
			continue
		}
		if err := reg.Register(confinePaths(ws, t)); err != nil {
			return nil, err
		}
	}
	for _, t := range tools.GitToolkit(ws).Tools {
		switch t.Name {
		case "git_status", "git_log", "git_diff":
			if err := reg.Register(t); err != nil {
				return nil, err
			}
		}
	}
	if write && len(shellAllow) > 0 {
		if err := reg.Register(runCommandTool(ws, shellAllow, 2*time.Minute, 64<<10)); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// confinePaths wraps a file tool: "path" (and "directory"/"dir") arguments
// are resolved against ws and refused when they reach into .git.
func confinePaths(ws string, t *tools.Tool) *tools.Tool {
	inner := t.Execute
	wrapped := *t
	wrapped.Execute = func(ctx context.Context, input string) (string, error) {
		var args map[string]any
		if err := json.Unmarshal([]byte(input), &args); err != nil {
			// Plain-string input is a path.
			args = map[string]any{"path": strings.TrimSpace(input)}
		}
		for _, key := range []string{"path", "directory", "dir"} {
			v, ok := args[key].(string)
			if !ok {
				continue
			}
			p, err := resolveInWorkspace(ws, v)
			if err != nil {
				return "", err
			}
			args[key] = p
		}
		if _, ok := args["path"]; !ok && (t.Name == "list_directory" || t.Name == "search_files") {
			args["path"] = ws
		}
		b, _ := json.Marshal(args)
		return inner(ctx, string(b))
	}
	return &wrapped
}

// resolveInWorkspace maps p into ws (relative paths are relative to ws) and
// refuses .git paths. FileToolkit's own validator then refuses anything that
// resolves outside ws (symlinks included).
func resolveInWorkspace(ws, p string) (string, error) {
	if strings.TrimSpace(p) == "" || p == "." {
		return ws, nil
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(ws, p)
	}
	p = filepath.Clean(p)
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == ".git" {
			return "", fmt.Errorf("path %q is inside .git, which agents may not touch", p)
		}
	}
	return p, nil
}

// runCommandTool runs allow-listed executables in ws.
func runCommandTool(ws string, allow []string, timeout time.Duration, maxOut int) *tools.Tool {
	desc := "Run a command in the workspace (no shell). Allowed executables: " + strings.Join(allow, ", ")
	return tools.Build("run_command").
		Description(desc).
		Param("command", "string", "The command line, e.g. \"go test ./...\". It is split on spaces; quotes are honoured; no shell features").
		OptionalParam("args", "array", "Extra arguments, each passed verbatim").
		Handler(func(ctx context.Context, input string) (string, error) {
			var params struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
			}
			if err := json.Unmarshal([]byte(input), &params); err != nil {
				params.Command = input
			}
			argv := splitArgs(params.Command)
			argv = append(argv, params.Args...)
			if len(argv) == 0 {
				return "", fmt.Errorf("empty command")
			}
			name := argv[0]
			if strings.ContainsAny(name, `/\`) {
				return "", fmt.Errorf("command %q: give the executable's name, not a path", name)
			}
			if slices.Contains(shellWrappers, name) && !slices.Contains(allow, name) {
				return "", fmt.Errorf("command %q is not allowed", name)
			}
			if !slices.Contains(allow, name) {
				return "", fmt.Errorf("command %q is not in the project's shell_allow list (%s)", name, strings.Join(allow, ", "))
			}
			for _, a := range argv[1:] {
				if strings.Contains(a, ".git/") || a == ".git" {
					return "", fmt.Errorf("argument %q reaches into .git", a)
				}
			}
			cctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			cmd := exec.CommandContext(cctx, name, argv[1:]...)
			cmd.Dir = ws
			cmd.Env = scrubbedEnv("GIT_TERMINAL_PROMPT=0")
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			res := map[string]any{"exit_code": 0, "stdout": tail(stdout.String(), maxOut), "stderr": tail(stderr.String(), maxOut)}
			if err != nil {
				if cctx.Err() == context.DeadlineExceeded {
					res["exit_code"] = -1
					res["error"] = "timed out after " + timeout.String()
				} else if code := exitCode(err); code >= 0 {
					res["exit_code"] = code
				} else {
					return "", fmt.Errorf("command failed to start: %w", err)
				}
			}
			out, _ := json.Marshal(res)
			return string(out), nil
		}).
		Create()
}

// splitArgs splits a command line on whitespace, honouring single and double quotes.
func splitArgs(s string) []string {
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
		case r == ' ' || r == '\t' || r == '\n':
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

// tail keeps the last max bytes of s.
func tail(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return fmt.Sprintf("…(%d bytes cut)…\n", len(s)-max) + s[len(s)-max:]
}
