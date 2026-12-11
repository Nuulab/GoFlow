package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/tools"
)

// Profile controls workspace safety defaults.
type Profile string

const (
	// ProfileYOLO matches Pi's default: no permission prompts and full access inside WorkDir.
	ProfileYOLO Profile = "yolo"
	// ProfileSafe confines read/write/edit strictly within WorkDir (rejecting path traversal
	// and symlinks escaping WorkDir) and blocks destructive shell patterns.
	ProfileSafe Profile = "safe"
)

// CoreToolConfig configures the four minimalist built-in coding tools (read, write, edit, bash).
type CoreToolConfig struct {
	WorkDir        string
	Profile        Profile
	BashTimeout    time.Duration
	MaxReadBytes   int
	MaxOutputBytes int
	Env            []string // optional extra env vars for bash
}

// DefaultSystemPrompt returns GoFlow Harness's deliberately minimal (<450 token)
// coding prompt — transparent, predictable, and free of hidden boilerplate.
func DefaultSystemPrompt(workDir string) string {
	return fmt.Sprintf(`You are a concise, disciplined coding agent operating in %s.

Tools available by default: read, write, edit, bash.
- Read files before editing them. Prefer surgical edits with "edit" over rewriting whole files with "write".
- Verify changes with real commands via "bash" (tests, linters, builds) before finishing.
- Keep responses direct, accurate, and grounded in observed tool output. Never fabricate files or test results.`, workDir)
}

// RegisterCoreTools registers the four minimalist Pi-style coding tools
// (read, write, edit, bash) into reg.
func RegisterCoreTools(reg *tools.Registry, cfg CoreToolConfig) error {
	if cfg.WorkDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("harness: resolve workdir: %w", err)
		}
		cfg.WorkDir = wd
	}
	absRoot, err := filepath.Abs(cfg.WorkDir)
	if err != nil {
		return fmt.Errorf("harness: abs workdir: %w", err)
	}
	cfg.WorkDir = absRoot
	if cfg.Profile == "" {
		cfg.Profile = ProfileYOLO
	}
	if cfg.BashTimeout <= 0 {
		cfg.BashTimeout = 2 * time.Minute
	}
	if cfg.MaxReadBytes <= 0 {
		cfg.MaxReadBytes = 64 * 1024
	}
	if cfg.MaxOutputBytes <= 0 {
		cfg.MaxOutputBytes = 32 * 1024
	}

	resolvePath := func(p string) (string, error) {
		p = strings.TrimSpace(p)
		if p == "" {
			return "", errors.New("path is required")
		}
		full := p
		if !filepath.IsAbs(full) {
			full = filepath.Join(cfg.WorkDir, full)
		}
		full = filepath.Clean(full)
		if cfg.Profile == ProfileSafe {
			rel, err := filepath.Rel(cfg.WorkDir, full)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("safe profile: path %q escapes workspace %q", p, cfg.WorkDir)
			}
			// Check symlink target when the file or parent exists.
			if realRoot, err := filepath.EvalSymlinks(cfg.WorkDir); err == nil {
				checkTarget := full
				if _, statErr := os.Lstat(checkTarget); errors.Is(statErr, os.ErrNotExist) {
					checkTarget = filepath.Dir(full)
				}
				if realPath, err := filepath.EvalSymlinks(checkTarget); err == nil {
					if rel2, err := filepath.Rel(realRoot, realPath); err != nil || rel2 == ".." || strings.HasPrefix(rel2, ".."+string(filepath.Separator)) {
						return "", fmt.Errorf("safe profile: symlink %q escapes workspace", p)
					}
				}
			}
		}
		return full, nil
	}

	coreTools := []*tools.Tool{
		{
			Name:        "read",
			Description: "Read a file with 1-indexed line numbers. Use offset and limit for large files.",
			Parameters: tools.Schema{
				Type: "object",
				Properties: map[string]tools.Property{
					"path":   {Type: "string", Description: "File path (relative to workspace or absolute)."},
					"offset": {Type: "integer", Description: "1-based start line (default 1)."},
					"limit":  {Type: "integer", Description: "Maximum number of lines to return (default 400)."},
				},
				Required: []string{"path"},
			},
			Execute: func(_ context.Context, raw string) (string, error) {
				var in struct {
					Path   string `json:"path"`
					Offset int    `json:"offset"`
					Limit  int    `json:"limit"`
				}
				if err := json.Unmarshal([]byte(raw), &in); err != nil {
					return "", fmt.Errorf("invalid read args: %w", err)
				}
				full, err := resolvePath(in.Path)
				if err != nil {
					return "", err
				}
				data, err := os.ReadFile(full)
				if err != nil {
					return "", err
				}
				lines := strings.Split(string(data), "\n")
				start := in.Offset
				if start <= 0 {
					start = 1
				}
				limit := in.Limit
				if limit <= 0 {
					limit = 400
				}
				if start > len(lines) {
					return fmt.Sprintf("(file has %d lines; offset %d is past EOF)", len(lines), start), nil
				}
				end := start - 1 + limit
				if end > len(lines) {
					end = len(lines)
				}
				var b strings.Builder
				fmt.Fprintf(&b, "File: %s (lines %d-%d of %d)\n", in.Path, start, end, len(lines))
				for i := start - 1; i < end; i++ {
					line := fmt.Sprintf("%4d | %s\n", i+1, lines[i])
					if b.Len()+len(line) > cfg.MaxReadBytes {
						fmt.Fprintf(&b, "... (truncated at %d bytes; pass a higher offset to continue)\n", cfg.MaxReadBytes)
						break
					}
					b.WriteString(line)
				}
				return b.String(), nil
			},
		},
		{
			Name:        "write",
			Description: "Create or overwrite a file with full contents (creates parent directories automatically).",
			Parameters: tools.Schema{
				Type: "object",
				Properties: map[string]tools.Property{
					"path":    {Type: "string", Description: "File path to write."},
					"content": {Type: "string", Description: "Complete file content."},
				},
				Required: []string{"path", "content"},
			},
			Execute: func(_ context.Context, raw string) (string, error) {
				var in struct {
					Path    string `json:"path"`
					Content string `json:"content"`
				}
				if err := json.Unmarshal([]byte(raw), &in); err != nil {
					return "", fmt.Errorf("invalid write args: %w", err)
				}
				full, err := resolvePath(in.Path)
				if err != nil {
					return "", err
				}
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					return "", err
				}
				if err := os.WriteFile(full, []byte(in.Content), 0o644); err != nil {
					return "", err
				}
				lines := strings.Count(in.Content, "\n") + 1
				return fmt.Sprintf("wrote %s (%d bytes, %d lines)", in.Path, len(in.Content), lines), nil
			},
		},
		{
			Name:        "edit",
			Description: "Surgically replace exact old_text with new_text in an existing file.",
			Parameters: tools.Schema{
				Type: "object",
				Properties: map[string]tools.Property{
					"path":        {Type: "string", Description: "Path of existing file."},
					"old_text":    {Type: "string", Description: "Exact text to replace."},
					"new_text":    {Type: "string", Description: "Replacement text."},
					"replace_all": {Type: "boolean", Description: "Replace all occurrences instead of requiring a unique match."},
				},
				Required: []string{"path", "old_text", "new_text"},
			},
			Execute: func(_ context.Context, raw string) (string, error) {
				var in struct {
					Path       string `json:"path"`
					OldText    string `json:"old_text"`
					NewText    string `json:"new_text"`
					ReplaceAll bool   `json:"replace_all"`
				}
				if err := json.Unmarshal([]byte(raw), &in); err != nil {
					return "", fmt.Errorf("invalid edit args: %w", err)
				}
				if in.OldText == "" {
					return "", errors.New("old_text must not be empty")
				}
				full, err := resolvePath(in.Path)
				if err != nil {
					return "", err
				}
				data, err := os.ReadFile(full)
				if err != nil {
					return "", err
				}
				src := string(data)
				count := strings.Count(src, in.OldText)
				if count == 0 {
					return "", fmt.Errorf("old_text not found in %s", in.Path)
				}
				if count > 1 && !in.ReplaceAll {
					return "", fmt.Errorf("old_text matched %d times in %s; provide more surrounding context or set replace_all=true", count, in.Path)
				}
				var updated string
				if in.ReplaceAll {
					updated = strings.ReplaceAll(src, in.OldText, in.NewText)
				} else {
					updated = strings.Replace(src, in.OldText, in.NewText, 1)
				}
				if err := os.WriteFile(full, []byte(updated), 0o644); err != nil {
					return "", err
				}
				return formatCompactDiff(in.Path, in.OldText, in.NewText, count), nil
			},
		},
		{
			Name:        "bash",
			Description: "Run a shell command in the workspace and return stdout, stderr, and exit code.",
			Parameters: tools.Schema{
				Type: "object",
				Properties: map[string]tools.Property{
					"command":         {Type: "string", Description: "Shell command to execute via sh -c."},
					"timeout_seconds": {Type: "integer", Description: "Optional timeout override in seconds."},
				},
				Required: []string{"command"},
			},
			Execute: func(ctx context.Context, raw string) (string, error) {
				var in struct {
					Command        string `json:"command"`
					TimeoutSeconds int    `json:"timeout_seconds"`
				}
				if err := json.Unmarshal([]byte(raw), &in); err != nil {
					return "", fmt.Errorf("invalid bash args: %w", err)
				}
				cmdStr := strings.TrimSpace(in.Command)
				if cmdStr == "" {
					return "", errors.New("command is required")
				}
				if cfg.Profile == ProfileSafe && looksDestructiveCommand(cmdStr) {
					return "", fmt.Errorf("safe profile: blocked potentially destructive command %q", cmdStr)
				}
				timeout := cfg.BashTimeout
				if in.TimeoutSeconds > 0 {
					timeout = time.Duration(in.TimeoutSeconds) * time.Second
				}
				cctx, cancel := context.WithTimeout(ctx, timeout)
				defer cancel()

				cmd := exec.CommandContext(cctx, "sh", "-c", cmdStr)
				cmd.Dir = cfg.WorkDir
				if len(cfg.Env) > 0 {
					cmd.Env = append(os.Environ(), cfg.Env...)
				}
				var out bytes.Buffer
				cmd.Stdout = &out
				cmd.Stderr = &out

				err := cmd.Run()
				text := truncateMiddle(out.String(), cfg.MaxOutputBytes)
				exitCode := 0
				if err != nil {
					var ee *exec.ExitError
					if errors.As(err, &ee) {
						exitCode = ee.ExitCode()
					} else if errors.Is(cctx.Err(), context.DeadlineExceeded) {
						return fmt.Sprintf("exit_code: -1 (timeout after %s)\n%s", timeout, text), nil
					} else {
						return "", err
					}
				}
				return fmt.Sprintf("exit_code: %d\n%s", exitCode, text), nil
			},
		},
	}

	for _, t := range coreTools {
		if err := reg.Register(t); err != nil {
			return err
		}
	}
	return nil
}

func formatCompactDiff(path, oldText, newText string, replacements int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "edited %s (%d replacement(s))\n", path, replacements)
	for _, line := range strings.Split(oldText, "\n") {
		fmt.Fprintf(&b, "- %s\n", line)
	}
	for _, line := range strings.Split(newText, "\n") {
		fmt.Fprintf(&b, "+ %s\n", line)
	}
	return strings.TrimRight(b.String(), "\n")
}

func truncateMiddle(s string, max int) string {
	if len(s) <= max {
		return s
	}
	half := max / 2
	return s[:half] + fmt.Sprintf("\n... (%d bytes omitted) ...\n", len(s)-max) + s[len(s)-half:]
}

func looksDestructiveCommand(cmd string) bool {
	lower := strings.ToLower(cmd)
	for _, pat := range []string{"rm -rf /", "mkfs", "dd if=", ":(){", "git push --force", "git reset --hard"} {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}
