package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/spf13/viper"
)

func TestExpandEnv(t *testing.T) {
	t.Setenv("GF_TEST_KEY", "sk-123")
	t.Setenv("GF_TEST_EMPTY", "")
	in := `a: "${GF_TEST_KEY}"
b: "${GF_TEST_MISSING}"
c: "${GF_TEST_MISSING:-fallback}"
d: "${GF_TEST_EMPTY:-used}"
e: "$GF_TEST_KEY"
f: "$${GF_TEST_KEY}"
g: "pre-${GF_TEST_KEY}-post"`
	want := `a: "sk-123"
b: ""
c: "fallback"
d: "used"
e: "$GF_TEST_KEY"
f: "${GF_TEST_KEY}"
g: "pre-sk-123-post"`
	if got := string(ExpandEnv([]byte(in))); got != want {
		t.Fatalf("ExpandEnv:\n%s\nwant:\n%s", got, want)
	}
}

func newViper() *viper.Viper {
	v := viper.New()
	Setup(v)
	return v
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadExpandsAndValidates(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-from-env")
	dir := t.TempDir()
	p := writeFile(t, dir, "goflow.yaml", `
llm:
  provider: google
  api_key: "${OPENAI_API_KEY}"
server:
  port: 9090
cron:
  jobs:
    - id: nightly
      workflow: agent_task
      schedule: "@daily"
      input: {task: "hi"}
`)
	v := newViper()
	used, err := Load(v, p)
	if err != nil {
		t.Fatal(err)
	}
	if used != p {
		t.Fatalf("used = %q", used)
	}
	if got := v.GetString("llm.api_key"); got != "sk-from-env" {
		t.Fatalf("llm.api_key = %q", got)
	}
	if NormalizeProvider(v.GetString("llm.provider")) != "gemini" {
		t.Fatalf("google not normalized to gemini")
	}
	if v.GetInt("server.port") != 9090 || v.GetInt("worker.concurrency") != 5 {
		t.Fatalf("port=%d concurrency=%d", v.GetInt("server.port"), v.GetInt("worker.concurrency"))
	}
	var jobs []struct {
		ID, Workflow, Schedule string
		Input                  map[string]any
	}
	if err := v.UnmarshalKey("cron.jobs", &jobs); err != nil || len(jobs) != 1 || jobs[0].Input["task"] != "hi" {
		t.Fatalf("cron.jobs = %+v, %v", jobs, err)
	}

	bad := writeFile(t, dir, "bad.yaml", "llm:\n  provider: bogus-provider\n")
	if _, err := Load(newViper(), bad); !errors.Is(err, ErrUnknownProvider) {
		t.Fatalf("unknown provider err = %v", err)
	}
	if _, err := Load(newViper(), filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("explicit missing file should fail")
	}
}

func TestFindPrefersWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", t.TempDir())
	if got := Find(); got != "" {
		t.Fatalf("Find with no file = %q", got)
	}
	writeFile(t, dir, "goflow.yml", "api:\n  url: http://x\n")
	v := newViper()
	used, err := Load(v, "")
	if err != nil || used != "goflow.yml" {
		t.Fatalf("used=%q err=%v", used, err)
	}
	if v.GetString("api.url") != "http://x" {
		t.Fatalf("api.url = %q", v.GetString("api.url"))
	}
}

func TestEnvOverridesNestedKeys(t *testing.T) {
	t.Setenv("GOFLOW_API_URL", "http://env:1")
	t.Setenv("GOFLOW_SERVER_PORT", "7070")
	t.Setenv("GOFLOW_MCP_READ_ONLY", "true")
	t.Setenv("GOFLOW_REDIS", "redis:6379")
	t.Setenv("GOFLOW_TOOLS_ALLOWED_ENV", "A, B")
	v := newViper()
	if got := v.GetString("api.url"); got != "http://env:1" {
		t.Fatalf("api.url = %q", got)
	}
	if v.GetInt("server.port") != 7070 || !v.GetBool("mcp.read_only") {
		t.Fatal("nested env keys not applied")
	}
	if v.GetString("queue.redis") != "redis:6379" {
		t.Fatalf("GOFLOW_REDIS alias: %q", v.GetString("queue.redis"))
	}
	if got := StringList(v, "tools.allowed_env"); !reflect.DeepEqual(got, []string{"A", "B"}) {
		t.Fatalf("tools.allowed_env = %v", got)
	}

	// The canonical name wins over the alias.
	t.Setenv("GOFLOW_URL", "http://alias:2")
	if got := newViper().GetString("api.url"); got != "http://env:1" {
		t.Fatalf("canonical should win, got %q", got)
	}
	t.Setenv("GOFLOW_API_URL", "")
	os.Unsetenv("GOFLOW_API_URL")
	if got := newViper().GetString("api.url"); got != "http://alias:2" {
		t.Fatalf("alias GOFLOW_URL ignored, got %q", got)
	}
}

func TestStringListShapes(t *testing.T) {
	v := viper.New()
	v.Set("a", []any{"x", "y,z"})
	v.Set("b", "p, q")
	v.Set("c", []string{"m"})
	for key, want := range map[string][]string{"a": {"x", "y", "z"}, "b": {"p", "q"}, "c": {"m"}, "missing": nil} {
		if got := StringList(v, key); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v want %v", key, got, want)
		}
	}
}

func TestValidateModes(t *testing.T) {
	v := newViper()
	v.Set("mcp.mode", "weird")
	if err := Validate(v); err == nil {
		t.Fatal("bad mcp.mode accepted")
	}
	v = newViper()
	v.Set("server.mode", "worker")
	if err := Validate(v); err != nil {
		t.Fatal(err)
	}
}

func TestExampleConfigLoads(t *testing.T) {
	t.Setenv("GOFLOW_API_KEY", "from-env")
	v := newViper()
	if _, err := Load(v, "../../config.example.yaml"); err != nil {
		t.Fatal(err)
	}
	if v.GetString("api.key") != "from-env" || v.GetInt("server.port") != 8080 || v.GetString("mcp.mode") != "gateway" ||
		!v.GetBool("mcp.code_mode") || v.GetInt("worker.concurrency") != 5 || v.GetString("queue.redis") != "" {
		t.Fatalf("example config values: %v", v.AllSettings())
	}
	for _, key := range []string{"api.url", "server.cors.allowed_origins", "llm.provider", "agent.max_iterations", "cron.jobs", "tools.allowed_env"} {
		if !v.IsSet(key) {
			t.Errorf("example config missing %s", key)
		}
	}
}
