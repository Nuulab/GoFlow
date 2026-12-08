package factory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentToolsAreConfined(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(ws, "a.txt"), "hello")
	writeFile(t, filepath.Join(ws, ".git", "config"), "[core]")
	writeFile(t, filepath.Join(outside, "secret.txt"), "secret")

	reg, err := agentTools(ws, true, []string{"echo", "ls"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(name string, args map[string]any) (string, error) {
		raw, _ := json.Marshal(args)
		return reg.Execute(ctx, name, string(raw))
	}

	if out, err := call("read_file", map[string]any{"path": "a.txt"}); err != nil || out != "hello" {
		t.Fatalf("relative read: %q %v", out, err)
	}
	if _, err := call("read_file", map[string]any{"path": filepath.Join(outside, "secret.txt")}); err == nil {
		t.Fatal("read outside the workspace")
	}
	if _, err := call("read_file", map[string]any{"path": "../" + filepath.Base(outside) + "/secret.txt"}); err == nil {
		t.Fatal("read via ..")
	}
	if _, err := call("write_file", map[string]any{"path": ".git/hooks/pre-commit", "content": "#!/bin/sh\nexit 0"}); err == nil {
		t.Fatal("wrote into .git")
	}
	if _, err := call("read_file", map[string]any{"path": ".git/config"}); err == nil {
		t.Fatal("read .git")
	}
	if _, err := call("write_file", map[string]any{"path": "src/new.go", "content": "package src\n"}); err != nil {
		t.Fatalf("write in the workspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "src", "new.go")); err != nil {
		t.Fatal("the file was not written in the workspace")
	}
	// A symlink out of the workspace is refused by FileToolkit's validator.
	if err := os.Symlink(outside, filepath.Join(ws, "link")); err == nil {
		if _, err := call("read_file", map[string]any{"path": "link/secret.txt"}); err == nil {
			t.Fatal("read through a symlink out of the workspace")
		}
	}

	// run_command: only allow-listed executables, no shells, no paths.
	out, err := call("run_command", map[string]any{"command": "echo hi there"})
	if err != nil || !strings.Contains(out, "hi there") {
		t.Fatalf("echo: %q %v", out, err)
	}
	for _, cmd := range []string{"sh -c 'echo pwned'", "bash", "/bin/echo hi", "rm -rf .", "env", "cat a.txt", "ls .git"} {
		if _, err := call("run_command", map[string]any{"command": cmd}); err == nil {
			t.Errorf("%q ran", cmd)
		}
	}
	// The environment is scrubbed of credentials.
	t.Setenv("GITHUB_TOKEN", "ghp_secret")
	t.Setenv("MY_API_KEY", "k")
	reg2, _ := agentTools(ws, true, []string{"printenv"})
	raw, _ := json.Marshal(map[string]any{"command": "printenv"})
	out, err = reg2.Execute(ctx, "run_command", string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "ghp_secret") || strings.Contains(out, "MY_API_KEY") {
		t.Fatal("credentials reached the command's environment")
	}

	// Read-only roles get no write_file and no run_command.
	ro, _ := agentTools(ws, false, []string{"echo"})
	for _, name := range []string{"write_file", "run_command"} {
		if _, ok := ro.Get(name); ok {
			t.Errorf("read-only registry has %s", name)
		}
	}
	if _, ok := ro.Get("git_diff"); !ok {
		t.Error("read-only registry lacks git_diff")
	}
}

func TestSensitiveEnv(t *testing.T) {
	for _, name := range []string{"GITHUB_TOKEN", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "AWS_SECRET_ACCESS_KEY", "DB_PASSWORD", "GH_TOKEN", "AI_GATEWAY_API_KEY", "GIT_CONFIG_VALUE_0"} {
		if !sensitiveEnv(name) {
			t.Errorf("%s passes", name)
		}
	}
	for _, name := range []string{"PATH", "HOME", "GOPATH", "GOCACHE", "LANG", "TMPDIR", "GOFLAGS"} {
		if sensitiveEnv(name) {
			t.Errorf("%s is scrubbed", name)
		}
	}
}

func TestExtractJSONObject(t *testing.T) {
	cases := map[string]string{
		`{"a":1}`: `{"a":1}`,
		"Here you go:\n```json\n{\"verdict\":\"pass\",\"x\":{\"y\":\"}\"}}\n```": `{"verdict":"pass","x":{"y":"}"}}`,
		`first {"a":1} then {"b":2}`: `{"b":2}`,
		`no json here`:               ``,
		`{broken`:                    ``,
	}
	for in, want := range cases {
		if got := extractJSONObject(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}
