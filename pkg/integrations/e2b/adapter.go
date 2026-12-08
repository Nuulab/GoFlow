package e2b

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nuulab/goflow/pkg/tools"
)

// AsTool returns the tool as a *tools.Tool named "e2b_sandbox". Each call
// creates a fresh sandbox, runs the code and kills the sandbox. Input:
// {"code": "...", "language": "python|javascript|bash"} (a plain string is
// run as Python).
func (t *Tool) AsTool() *tools.Tool {
	return &tools.Tool{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: tools.Schema{
			Type: "object",
			Properties: map[string]tools.Property{
				"code":     {Type: "string", Description: "Code to execute"},
				"language": {Type: "string", Description: "Language (default python)", Enum: []string{"python", "javascript", "bash"}},
			},
			Required: []string{"code"},
		},
		Execute: t.Execute,
	}
}

// NewGoFlowTool returns a ready-to-register *tools.Tool ("e2b_sandbox")
// that runs code in a fresh sandbox per call.
func NewGoFlowTool(apiKey, template string) *tools.Tool {
	return NewTool(apiKey, template).AsTool()
}

// Toolkit returns a toolkit with the one-shot "e2b_sandbox" tool.
func Toolkit(apiKey, template string) *tools.Toolkit {
	return &tools.Toolkit{
		Name:        "e2b",
		Description: "Run code in isolated E2B cloud sandboxes",
		Tools:       []*tools.Tool{NewGoFlowTool(apiKey, template)},
	}
}

// SandboxToolkit returns tools bound to one existing sandbox, so files and
// installed packages persist between calls: e2b_run_code, e2b_write_file,
// e2b_read_file, e2b_list_files and e2b_install_package. The caller owns
// the sandbox and must Kill it when done.
func SandboxToolkit(s *Sandbox) *tools.Toolkit {
	return &tools.Toolkit{
		Name:        "e2b_sandbox",
		Description: "Run code and manage files in a persistent E2B sandbox",
		Tools: []*tools.Tool{
			{
				Name:        "e2b_run_code",
				Description: "Run code in the sandbox and return stdout/stderr",
				Parameters: tools.Schema{Type: "object", Properties: map[string]tools.Property{
					"code":     {Type: "string", Description: "Code to execute"},
					"language": {Type: "string", Description: "Language (default python)", Enum: []string{"python", "javascript", "bash"}},
				}, Required: []string{"code"}},
				Execute: func(ctx context.Context, input string) (string, error) {
					var in ExecuteInput
					if err := decodeInput(input, &in); err != nil {
						in = ExecuteInput{Code: input}
					}
					if in.Language == "" {
						in.Language = "python"
					}
					res, err := s.RunCode(ctx, in.Code, in.Language)
					if err != nil {
						return "", err
					}
					return formatResult(res), nil
				},
			},
			{
				Name:        "e2b_write_file",
				Description: "Write a file in the sandbox",
				Parameters: tools.Schema{Type: "object", Properties: map[string]tools.Property{
					"path":    {Type: "string", Description: "File path"},
					"content": {Type: "string", Description: "File content"},
				}, Required: []string{"path", "content"}},
				Execute: func(ctx context.Context, input string) (string, error) {
					var in struct {
						Path    string `json:"path"`
						Content string `json:"content"`
					}
					if err := decodeInput(input, &in); err != nil {
						return "", err
					}
					if err := s.WriteFile(ctx, in.Path, []byte(in.Content)); err != nil {
						return "", err
					}
					return fmt.Sprintf("Wrote %d bytes to %s", len(in.Content), in.Path), nil
				},
			},
			{
				Name:        "e2b_read_file",
				Description: "Read a file from the sandbox",
				Parameters: tools.Schema{Type: "object", Properties: map[string]tools.Property{
					"path": {Type: "string", Description: "File path"},
				}, Required: []string{"path"}},
				Execute: func(ctx context.Context, input string) (string, error) {
					path := pathArg(input)
					data, err := s.ReadFile(ctx, path)
					if err != nil {
						return "", err
					}
					return string(data), nil
				},
			},
			{
				Name:        "e2b_list_files",
				Description: "List files in a sandbox directory",
				Parameters: tools.Schema{Type: "object", Properties: map[string]tools.Property{
					"path": {Type: "string", Description: "Directory path"},
				}, Required: []string{"path"}},
				Execute: func(ctx context.Context, input string) (string, error) {
					files, err := s.ListFiles(ctx, pathArg(input))
					if err != nil {
						return "", err
					}
					if files == nil {
						files = []FileInfo{}
					}
					b, _ := json.Marshal(files)
					return string(b), nil
				},
			},
			{
				Name:        "e2b_install_package",
				Description: "Install a package in the sandbox",
				Parameters: tools.Schema{Type: "object", Properties: map[string]tools.Property{
					"manager": {Type: "string", Description: "Package manager", Enum: []string{"pip", "npm", "go"}},
					"package": {Type: "string", Description: "Package name"},
				}, Required: []string{"manager", "package"}},
				Execute: func(ctx context.Context, input string) (string, error) {
					var in struct {
						Manager string `json:"manager"`
						Package string `json:"package"`
					}
					if err := decodeInput(input, &in); err != nil {
						return "", err
					}
					if strings.ContainsAny(in.Package, ";&|`$\n") {
						return "", fmt.Errorf("invalid package name %q", in.Package)
					}
					res, err := s.InstallPackage(ctx, in.Manager, in.Package)
					if err != nil {
						return "", err
					}
					return formatResult(res), nil
				},
			},
		},
	}
}

func decodeInput(input string, v any) error {
	if err := json.Unmarshal([]byte(input), v); err != nil {
		return fmt.Errorf("invalid input: %w", err)
	}
	return nil
}

// pathArg accepts {"path": "..."} or a plain path string.
func pathArg(input string) string {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(input), &in); err == nil {
		return in.Path
	}
	return strings.TrimSpace(input)
}

func formatResult(res *ExecutionResult) string {
	if res.Error != "" {
		return fmt.Sprintf("Error: %s\nStderr: %s", res.Error, res.Stderr)
	}
	out := res.Stdout
	if res.Stderr != "" {
		out += "\nStderr: " + res.Stderr
	}
	return out
}
