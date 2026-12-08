package agenthost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/factory/hooks"
	"github.com/nuulab/goflow/pkg/tools"
)

// ReadTools and WriteTools are the local file tools by role kind.
var (
	ReadTools  = []string{"read_file", "list_directory", "file_info", "search_files"}
	WriteTools = []string{"write_file", "run_command"}
)

// SensitiveEnv reports whether an environment variable must not reach a
// command the agent runs: provider and cloud credentials, tokens, keys,
// sessions, the factory's own settings.
func SensitiveEnv(name string) bool {
	u := strings.ToUpper(name)
	for _, prefix := range []string{"AWS_", "GITHUB_", "GH_", "GIT_CONFIG", "GIT_ASKPASS", "SSH_", "ANTHROPIC_", "OPENAI_",
		"GEMINI_", "GOOGLE_", "AZURE_", "AI_GATEWAY", "VERCEL_", "GOFLOW_", "REDIS_", "DATABASE_", "PG", "NPM_TOKEN", "DOCKER_"} {
		if strings.HasPrefix(u, prefix) {
			return true
		}
	}
	for _, part := range []string{"TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "API_KEY", "APIKEY", "PRIVATE",
		"_KEY", "AUTH", "SESSION", "COOKIE", "JWT"} {
		if strings.Contains(u, part) {
			return true
		}
	}
	return false
}

// ScrubbedEnv returns the process environment without credentials, plus extra.
func ScrubbedEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || SensitiveEnv(name) {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

// localTools builds the local tool registry for the session.
func localTools(rc *RunContext, st *hooks.State, onBlocked func(category, reason string)) (*tools.Registry, error) {
	allowed := rc.Settings.Tools
	if allowed == nil {
		allowed = slices.Clone(ReadTools)
		if rc.Settings.Write {
			allowed = append(allowed, WriteTools...)
		}
	}
	reg := tools.NewRegistry()
	roots := []string{rc.Workdir, "/tmp", rc.OutDir}
	for _, t := range tools.FileToolkit(roots...).Tools {
		if !slices.Contains(allowed, t.Name) {
			continue
		}
		if err := reg.Register(confine(rc.Workdir, t)); err != nil {
			return nil, err
		}
	}
	if slices.Contains(allowed, "run_command") {
		timeout := time.Duration(rc.Settings.CommandTimeoutS) * time.Second
		if timeout <= 0 {
			timeout = 5 * time.Minute
		}
		if err := reg.Register(runCommandTool(rc.Workdir, rc.Settings.ShellAllow, timeout, 64<<10)); err != nil {
			return nil, err
		}
	}
	if err := reg.Register(submitHandoffTool(rc, st)); err != nil {
		return nil, err
	}
	if err := reg.Register(reportBlockedTool(onBlocked)); err != nil {
		return nil, err
	}
	return reg, nil
}

// confine resolves relative path arguments against ws before the tool (and
// before the hooks, which see the resolved path through the same input).
func confine(ws string, t *tools.Tool) *tools.Tool {
	inner := t.Execute
	w := *t
	w.Execute = func(ctx context.Context, input string) (string, error) {
		var args map[string]any
		if err := json.Unmarshal([]byte(input), &args); err != nil {
			args = map[string]any{"path": strings.TrimSpace(input)}
		}
		for _, k := range []string{"path", "directory", "dir"} {
			if v, ok := args[k].(string); ok {
				if strings.TrimSpace(v) == "" || v == "." {
					args[k] = ws
				} else if !filepath.IsAbs(v) {
					args[k] = filepath.Join(ws, v)
				}
			}
		}
		if _, ok := args["path"]; !ok && (t.Name == "list_directory" || t.Name == "search_files") {
			args["path"] = ws
		}
		b, _ := json.Marshal(args)
		return inner(ctx, string(b))
	}
	return &w
}

// shellWrappers never run unless the allow-list names them.
var shellWrappers = []string{"sh", "bash", "zsh", "dash", "ksh", "csh", "tcsh", "fish", "env", "sudo", "doas",
	"nohup", "nice", "time", "xargs", "timeout", "exec", "eval", "su", "ssh", "scp", "curl", "wget"}

// runCommandTool runs one command directly (no shell) in ws with a scrubbed
// environment. The command screen decides what may run; the tool itself
// refuses paths as executables and shell wrappers as a second layer.
func runCommandTool(ws string, allow []string, timeout time.Duration, maxOut int) *tools.Tool {
	desc := "Run one command in the worktree, directly (no shell: no pipes, redirects, globbing or variables)."
	if len(allow) > 0 {
		desc += " Allowed: " + strings.Join(allow, ", ") + "."
	}
	return tools.Build("run_command").
		Description(desc).
		Param("command", "string", `The command line, e.g. "go test ./...". Split on spaces; quotes are honoured`).
		OptionalParam("args", "array", "Extra arguments, each passed verbatim").
		Handler(func(ctx context.Context, input string) (string, error) {
			argv, err := hooks.CommandArgv(json.RawMessage(input))
			if err != nil {
				return "", err
			}
			if len(argv) == 0 {
				return "", errors.New("empty command")
			}
			var env []string
			for len(argv) > 0 && strings.Contains(argv[0], "=") && !strings.ContainsAny(strings.SplitN(argv[0], "=", 2)[0], "/.-") {
				if name, _, _ := strings.Cut(argv[0], "="); SensitiveEnv(name) {
					return "", fmt.Errorf("variable %s may not be set", name)
				}
				env = append(env, argv[0])
				argv = argv[1:]
			}
			if len(argv) == 0 {
				return "", errors.New("no command after the variables")
			}
			name := argv[0]
			if strings.ContainsAny(name, `/\`) {
				return "", fmt.Errorf("command %q: give the executable's name, not a path", name)
			}
			if slices.Contains(shellWrappers, name) && !slices.Contains(allow, name) {
				return "", fmt.Errorf("command %q is not allowed", name)
			}
			cctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			cmd := exec.CommandContext(cctx, name, argv[1:]...)
			cmd.Dir = ws
			cmd.Env = ScrubbedEnv(append([]string{"GIT_TERMINAL_PROMPT=0"}, env...)...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err = cmd.Run()
			res := map[string]any{"exit_code": 0, "stdout": tailOf(stdout.String(), maxOut), "stderr": tailOf(stderr.String(), maxOut)}
			if err != nil {
				var ee *exec.ExitError
				switch {
				case cctx.Err() == context.DeadlineExceeded:
					res["exit_code"], res["error"] = -1, "timed out after "+timeout.String()
				case errors.As(err, &ee):
					res["exit_code"] = ee.ExitCode()
				default:
					return "", fmt.Errorf("command failed to start: %w", err)
				}
			}
			out, _ := json.Marshal(res)
			return string(out), nil
		}).
		Create()
}

func tailOf(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return fmt.Sprintf("…(%d bytes cut)…\n", len(s)-max) + s[len(s)-max:]
}

// submitHandoffTool records the agent's structured handoff.
func submitHandoffTool(rc *RunContext, st *hooks.State) *tools.Tool {
	return &tools.Tool{
		Name: "submit_handoff",
		Description: "Post your structured handoff once, at the end of the job, success or not. " +
			`Input: {"handoff": {"end_reason": "completed|blocked|stop_hook_limit|budget", "completed": [...], "left_undone": [...], ` +
			`"commands": [{"command": "...", "exit_code": 0}], "issues_found": [{"summary": "...", "blocking": true, "file": "...", "needs": "..."}], ` +
			`"procedure_followed": {"followed": true, "skipped": []}, "files_changed": [...], "commits": [...], "next_steps": [...]}}`,
		Parameters: tools.Schema{Type: "object", Properties: map[string]tools.Property{
			"handoff": {Type: "object", Description: "The handoff document"}}, Required: []string{"handoff"}},
		Execute: func(ctx context.Context, input string) (string, error) {
			var in struct {
				Handoff json.RawMessage `json:"handoff"`
			}
			if err := json.Unmarshal([]byte(input), &in); err != nil || len(in.Handoff) == 0 {
				return "", errors.New(`input must be {"handoff": {...}}`)
			}
			var h hooks.Handoff
			dec := json.NewDecoder(bytes.NewReader(in.Handoff))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&h); err != nil {
				return "", fmt.Errorf("handoff: %w", err)
			}
			if err := h.Validate(); err != nil {
				return "", err
			}
			if h.MissionKey == nil && rc.MissionKey != "" {
				m := rc.MissionKey
				h.MissionKey = &m
			}
			if h.CheckpointKey == nil && rc.CheckpointKey != "" {
				c := rc.CheckpointKey
				h.CheckpointKey = &c
			}
			st.SetHandoff(&h)
			return `{"status":"recorded"}`, nil
		},
	}
}

// reportBlockedTool records a declared blocker.
func reportBlockedTool(onBlocked func(category, reason string)) *tools.Tool {
	return tools.Build("report_blocked").
		Description("Declare that something outside the work order blocks you (a dependency, access, a decision or an approval). Then post your handoff with end_reason blocked.").
		Param("category", "string", "dependency, access, decision, approval or other").
		Param("reason", "string", "Exactly what is missing").
		Handler(func(ctx context.Context, input string) (string, error) {
			var in struct{ Category, Reason string }
			if err := json.Unmarshal([]byte(input), &in); err != nil || strings.TrimSpace(in.Reason) == "" {
				return "", errors.New("category and reason are required")
			}
			if onBlocked != nil {
				onBlocked(in.Category, in.Reason)
			}
			return `{"status":"recorded"}`, nil
		}).Create()
}
