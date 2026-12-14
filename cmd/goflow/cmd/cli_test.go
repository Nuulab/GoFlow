package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/nuulab/goflow/internal/app"
	"github.com/nuulab/goflow/pkg/llm/openai"
	"github.com/nuulab/goflow/pkg/mcp/platform"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// resetFlags restores every flag to its default, as in a fresh process.
func resetFlags() {
	var reset func(c *cobra.Command)
	reset = func(c *cobra.Command) {
		for _, fs := range []*pflag.FlagSet{c.Flags(), c.PersistentFlags()} {
			fs.VisitAll(func(f *pflag.Flag) {
				if sv, ok := f.Value.(pflag.SliceValue); ok {
					_ = sv.Replace(nil)
				} else {
					_ = f.Value.Set(f.DefValue)
				}
				f.Changed = false
			})
		}
		for _, sub := range c.Commands() {
			reset(sub)
		}
	}
	reset(rootCmd)
}

// resetCLI restores flags and viper so each test runs commands from scratch.
func resetCLI(t *testing.T) {
	t.Helper()
	resetFlags()
	viper.Reset()
	setupViper()
	cfgFile, verbose, configErr, noColor = "", false, nil, true
	for _, k := range []string{"GOFLOW_URL", "GOFLOW_API_URL", "GOFLOW_API_KEY", "GOFLOW_REDIS", "GOFLOW_MCP_MODE"} {
		t.Setenv(k, "")
	}
	t.Chdir(t.TempDir()) // no stray goflow.yaml
	t.Setenv("HOME", t.TempDir())
}

// run executes the CLI and returns what it wrote to the swappable stdout.
func run(t *testing.T, in string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	oldOut, oldIn := stdout, stdin
	stdout, stdin = &out, strings.NewReader(in)
	defer func() { stdout, stdin = oldOut, oldIn }()
	// Silence fmt.Println-based output of other commands.
	devnull, _ := os.Open(os.DevNull)
	osOut := os.Stdout
	os.Stdout = devnull
	defer func() { os.Stdout = osOut; devnull.Close() }()

	resetFlags()
	rootCmd.SetArgs(args)
	rootCmd.SetOut(io.Discard)
	rootCmd.SetErr(io.Discard)
	err := rootCmd.Execute()
	return out.String(), err
}

type recorded struct {
	Method, Path, Query, Auth, Body string
}

// fakeServer records requests and answers from a route table "METHOD /path".
func fakeServer(t *testing.T, routes map[string]string) (*httptest.Server, func() []recorded) {
	t.Helper()
	var mu sync.Mutex
	var reqs []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, recorded{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), string(body)})
		mu.Unlock()
		resp, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"no route `+r.Method+" "+r.URL.Path+`"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(resp, "!") { // "!401 {...}"
			code, rest, _ := strings.Cut(resp[1:], " ")
			c, _ := strconv.Atoi(code)
			w.WriteHeader(c)
			resp = rest
		}
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return append([]recorded(nil), reqs...)
	}
}

func TestClientSendsAPIKeyAndParsesErrors(t *testing.T) {
	resetCLI(t)
	srv, reqs := fakeServer(t, map[string]string{
		"PUT /x":    `{"ok":true}`,
		"DELETE /x": `{"ok":true}`,
		"GET /deny": `!401 {"error":"unauthorized: missing or invalid API key"}`,
		"GET /text": `!500 boom`,
	})
	c := &APIClient{BaseURL: srv.URL, APIKey: "k1", Client: srv.Client()}
	var out map[string]bool
	if err := c.Put("/x", map[string]int{"a": 1}, &out); err != nil || !out["ok"] {
		t.Fatalf("put: %v %v", out, err)
	}
	if err := c.Delete("/x", nil); err != nil {
		t.Fatal(err)
	}
	err := c.Get("/deny", nil)
	var apiErr *APIError
	if !errorsAs(err, &apiErr) || apiErr.Status != 401 || !strings.Contains(err.Error(), "GOFLOW_API_KEY") {
		t.Fatalf("401 err = %v", err)
	}
	if err := c.Get("/text", nil); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("text err = %v", err)
	}
	for _, r := range reqs() {
		if r.Auth != "Bearer k1" {
			t.Fatalf("%s %s auth = %q", r.Method, r.Path, r.Auth)
		}
	}

	// NewAPIClient reads --url/--api-key and env.
	t.Setenv("GOFLOW_URL", "http://alias:1/")
	t.Setenv("GOFLOW_API_KEY", "envkey")
	if c := NewAPIClient(); c.BaseURL != "http://alias:1" || c.APIKey != "envkey" {
		t.Fatalf("client = %+v", c)
	}
}

func errorsAs(err error, target **APIError) bool {
	e, ok := err.(*APIError)
	if ok {
		*target = e
	}
	return ok
}

func TestToolsCommands(t *testing.T) {
	resetCLI(t)
	srv, reqs := fakeServer(t, map[string]string{
		"GET /api/tools":                                 `{"tools":[{"name":"goflow.queue_stats","description":"Queue statistics.","read_only":true},{"name":"goflow.queue_enqueue","args":["name*","data"]}]}`,
		"GET /api/tools/goflow.queue_stats":              `{"name":"goflow.queue_stats","input_schema":{"type":"object"}}`,
		"POST /api/tools/goflow.queue_enqueue/call":      `{"output":{"id":"job-1"}}`,
		"POST /api/tools/batch":                          `{"results":[{"id":"a","tool":"goflow.queue_stats","ok":true,"output":{"pending":1},"duration_ms":2}],"duration_ms":3}`,
		"POST /api/tools/run":                            `{"result":{"n":3},"logs":["hi"],"calls":1,"duration_ms":5}`,
		"GET /api/tools/definitions":                     `{"tools":[{"name":"create_ticket","kind":"http","description":"Open a ticket"}]}`,
		"POST /api/tools/definitions":                    `{"name":"create_ticket","kind":"http"}`,
		"PUT /api/tools/definitions/create_ticket":       `{"name":"create_ticket","kind":"http"}`,
		"DELETE /api/tools/definitions/create_ticket":    `{"status":"deleted"}`,
		"POST /api/tools/definitions/create_ticket/test": `{"output":{"id":"T-1"}}`,
	})
	base := []string{"--url", srv.URL, "--api-key", "secret"}
	cli := func(in string, args ...string) string {
		t.Helper()
		out, err := run(t, in, append(append([]string{}, args...), base...)...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out
	}

	if out := cli("", "tools", "search", "queue stats", "-n", "5"); !strings.Contains(out, "goflow.queue_stats (ro)") || !strings.Contains(out, "name*,data") {
		t.Fatalf("search out:\n%s", out)
	}
	if out := cli("", "tools", "search", "--json"); !strings.HasPrefix(out, `{"tools":[`) {
		t.Fatalf("search --json out: %s", out)
	}
	if out := cli("", "tools", "describe", "goflow.queue_stats"); !strings.Contains(out, `"input_schema": {`) {
		t.Fatalf("describe out: %s", out)
	}
	if out := cli("", "tools", "call", "goflow.queue_enqueue", "--args", `{"name":"agent_task"}`); !strings.Contains(out, `"id": "job-1"`) {
		t.Fatalf("call out: %s", out)
	}
	cli(`{"name":"from-stdin"}`, "tools", "call", "goflow.queue_enqueue", "--args-file", "-")
	if out := cli(`{"calls":[{"id":"a","tool":"goflow.queue_stats"}]}`, "tools", "batch", "-"); !strings.Contains(out, "a goflow.queue_stats") || !strings.Contains(out, `"pending": 1`) {
		t.Fatalf("batch out: %s", out)
	}
	if out := cli("return 3", "tools", "run", "-", "--timeout", "2000"); !strings.Contains(out, `"n": 3`) {
		t.Fatalf("run out: %s", out)
	}
	if out := cli("", "tools", "definitions"); !strings.Contains(out, "custom.create_ticket") {
		t.Fatalf("definitions out: %s", out)
	}
	def := filepath.Join(t.TempDir(), "def.json")
	_ = os.WriteFile(def, []byte(`{"name":"create_ticket","kind":"http","http":{"method":"POST","url":"https://x"}}`), 0o600)
	cli("", "tools", "create", "-f", def)
	cli("", "tools", "update", "custom.create_ticket", "-f", def)
	cli("", "tools", "delete", "create_ticket")
	if out := cli("", "tools", "test", "create_ticket", "--args", `{"title":"x"}`); !strings.Contains(out, `"T-1"`) {
		t.Fatalf("test out: %s", out)
	}

	got := reqs()
	want := []struct{ method, path, body string }{
		{"GET", "/api/tools", ""},
		{"GET", "/api/tools", ""},
		{"GET", "/api/tools/goflow.queue_stats", ""},
		{"POST", "/api/tools/goflow.queue_enqueue/call", `{"name":"agent_task"}`},
		{"POST", "/api/tools/goflow.queue_enqueue/call", `{"name":"from-stdin"}`},
		{"POST", "/api/tools/batch", `{"calls":[{"id":"a","tool":"goflow.queue_stats"}]}`},
		{"POST", "/api/tools/run", `{"code":"return 3","timeout_ms":2000}`},
		{"GET", "/api/tools/definitions", ""},
		{"POST", "/api/tools/definitions", ""},
		{"PUT", "/api/tools/definitions/create_ticket", ""},
		{"DELETE", "/api/tools/definitions/create_ticket", ""},
		{"POST", "/api/tools/definitions/create_ticket/test", `{"title":"x"}`},
	}
	if len(got) != len(want) {
		t.Fatalf("requests = %+v", got)
	}
	for i, w := range want {
		g := got[i]
		if g.Method != w.method || g.Path != w.path || g.Auth != "Bearer secret" || (w.body != "" && g.Body != w.body) {
			t.Errorf("request %d = %+v, want %+v", i, g, w)
		}
	}
	if got[0].Query != "limit=5&q=queue+stats" {
		t.Errorf("search query = %q", got[0].Query)
	}

	// Argument validation fails before any request.
	for _, args := range [][]string{
		{"tools", "call", "x.y", "--args", "[1]"},
		{"tools", "call", "x.y", "--args", "{}", "--args-file", "f"},
		{"tools", "batch", "/does/not/exist.json"},
		{"tools", "create"},
	} {
		if _, err := run(t, "", append(args, base...)...); err == nil {
			t.Errorf("%v: expected error", args)
		}
	}
}

func TestToolsRunScriptErrorExitsNonZero(t *testing.T) {
	resetCLI(t)
	srv, _ := fakeServer(t, map[string]string{"POST /api/tools/run": `{"error":"ReferenceError: x is not defined","calls":0}`})
	if _, err := run(t, "x", "tools", "run", "-", "--url", srv.URL); err == nil || !strings.Contains(err.Error(), "ReferenceError") {
		t.Fatalf("err = %v", err)
	}
}

func TestMCPAddListRemove(t *testing.T) {
	resetCLI(t)
	srv, reqs := fakeServer(t, map[string]string{
		"POST /api/mcp/servers":        `{"config":{"name":"github"},"connected":true,"tools":12}`,
		"GET /api/mcp/servers":         `{"servers":[{"config":{"name":"github","command":"npx","args":["-y","@modelcontextprotocol/server-github"]},"connected":true,"tools":12},{"config":{"name":"docs","url":"https://mcp.example.com/mcp"},"connected":true,"tools":3}]}`,
		"DELETE /api/mcp/servers/docs": `{"status":"removed","name":"docs"}`,
	})
	// On `mcp add`, --url names the MCP server, so the GoFlow server URL
	// comes from GOFLOW_URL (or api.url in goflow.yaml).
	t.Setenv("GOFLOW_URL", srv.URL)
	u := []string{}
	if _, err := run(t, "", append([]string{"mcp", "add", "github", "--command", "npx", "--args", "-y,@modelcontextprotocol/server-github", "--env", "GITHUB_TOKEN=abc=def"}, u...)...); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, "", append([]string{"mcp", "add", "docs", "--url", "https://mcp.example.com/mcp", "--header", "Authorization=Bearer t,with,commas"}, u...)...); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "", append([]string{"mcp", "list"}, u...)...)
	if err != nil || !strings.Contains(out, "github") || !strings.Contains(out, "stdio") || !strings.Contains(out, "https://mcp.example.com/mcp") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if _, err := run(t, "", append([]string{"mcp", "remove", "docs"}, u...)...); err != nil {
		t.Fatal(err)
	}

	got := reqs()
	var first, second mcpServerRequest
	_ = json.Unmarshal([]byte(got[0].Body), &first)
	_ = json.Unmarshal([]byte(got[1].Body), &second)
	if !reflect.DeepEqual(first, mcpServerRequest{Name: "github", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-github"}, Env: map[string]string{"GITHUB_TOKEN": "abc=def"}}) {
		t.Fatalf("add github body = %+v", first)
	}
	if !reflect.DeepEqual(second, mcpServerRequest{Name: "docs", URL: "https://mcp.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer t,with,commas"}}) {
		t.Fatalf("add docs body = %+v", second)
	}
	if got[3].Method != "DELETE" || got[3].Path != "/api/mcp/servers/docs" {
		t.Fatalf("remove = %+v", got[3])
	}

	for _, args := range [][]string{
		{"mcp", "add", "x"},
		{"mcp", "add", "x", "--command", "a", "--url", "http://b"},
		{"mcp", "add", "x", "--url", "http://b", "--env", "A=1"},
		{"mcp", "add", "x", "--command", "a", "--header", "A=1"},
		{"mcp", "add", "x", "--command", "a", "--env", "novalue"},
	} {
		if _, err := run(t, "", append(args, u...)...); err == nil {
			t.Errorf("%v: expected error", args)
		}
	}
}

func TestMCPConfigSnippets(t *testing.T) {
	resetCLI(t)
	for client, wants := range map[string][]string{
		"claude":      {`"command": "goflow"`, `"args": ["mcp", "serve"]`, `"GOFLOW_URL": "https://gf.example.com"`, `<GOFLOW_API_KEY>`},
		"claude-code": {"claude mcp add goflow -e GOFLOW_URL=https://gf.example.com -e GOFLOW_API_KEY=$GOFLOW_API_KEY -- goflow mcp serve", "--transport http goflow https://gf.example.com/mcp"},
		"cursor":      {`"url": "https://gf.example.com/mcp"`, `"Authorization": "Bearer <GOFLOW_API_KEY>"`},
		"codex":       {"[mcp_servers.goflow]", `args = ["mcp", "serve"]`, `GOFLOW_URL = "https://gf.example.com"`},
		"openai":      {"server_url: 'https://gf.example.com/mcp'", "type: 'mcp'", "model: '" + openai.DefaultModel + "'"},
	} {
		out, err := run(t, "", "mcp", "config", client, "--url", "https://gf.example.com/")
		if err != nil {
			t.Fatalf("%s: %v", client, err)
		}
		for _, w := range wants {
			if !strings.Contains(out, w) {
				t.Errorf("%s snippet missing %q:\n%s", client, w, out)
			}
		}
		if strings.HasPrefix(client, "c") && client != "claude-code" {
			var v any
			if client != "codex" && json.Unmarshal([]byte(out), &v) != nil {
				t.Errorf("%s snippet is not valid JSON:\n%s", client, out)
			}
		}
	}
	if _, err := run(t, "", "mcp", "config", "vim"); err == nil {
		t.Fatal("unknown client accepted")
	}
}

func TestMCPServeOptions(t *testing.T) {
	resetCLI(t)
	// --config on `mcp serve` is the upstreams file, not goflow.yaml.
	dir := t.TempDir()
	up := filepath.Join(dir, "claude.json")
	_ = os.WriteFile(up, []byte(`{"mcpServers":{}}`), 0o600)
	t.Setenv("GOFLOW_URL", "http://remote:9000")
	t.Setenv("GOFLOW_API_KEY", "k")

	var captured serveOptions
	mcpServeCmd.RunE = func(cmd *cobra.Command, args []string) error {
		var err error
		captured, err = resolveServeOptions(cmd, viper.GetViper())
		return err
	}
	defer func() { mcpServeCmd.RunE = serveRunE }()

	if _, err := run(t, "", "mcp", "serve", "--config", up, "--mode", "direct", "--read-only", "--no-code", "--tools-file", filepath.Join(dir, "t.json"), "--tools-allowed-env", "A,B"); err != nil {
		t.Fatal(err)
	}
	if captured.URL != "http://remote:9000" || captured.APIKey != "k" || captured.Mode != platform.ModeDirect || !captured.ReadOnly ||
		!captured.NoCode || captured.UpstreamsFile != up || !reflect.DeepEqual(captured.AllowedEnv, []string{"A", "B"}) {
		t.Fatalf("options = %+v", captured)
	}

	resetCLI(t)
	mcpServeCmd.RunE = func(cmd *cobra.Command, args []string) error {
		var err error
		captured, err = resolveServeOptions(cmd, viper.GetViper())
		return err
	}
	if _, err := run(t, "", "mcp", "serve"); err != nil {
		t.Fatal(err)
	}
	if captured.URL != "http://localhost:8080" || captured.Mode != platform.ModeGateway || captured.UpstreamsFile != ".goflow/mcp.json" || captured.ToolsFile != ".goflow/tools.json" {
		t.Fatalf("defaults = %+v", captured)
	}
	for _, args := range [][]string{
		{"mcp", "serve", "--mode", "fancy"},
		{"mcp", "serve", "--read-only", "--manage-tools"},
		{"mcp", "serve", "--allow-script-tools"},
	} {
		resetCLI(t)
		if _, err := run(t, "", args...); err == nil {
			t.Errorf("%v: expected error", args)
		}
	}
}

func TestMCPServePlatformBuildsWithoutStdout(t *testing.T) {
	resetCLI(t)
	srv, reqs := fakeServer(t, map[string]string{"GET /api/queue/stats": `{"pending":4}`})
	dir := t.TempDir()
	var captured *platform.Platform
	var logs bytes.Buffer
	mcpServeCmd.RunE = func(cmd *cobra.Command, args []string) error {
		var err error
		captured, err = buildServePlatform(context.Background(), cmd, viper.GetViper(), &logs)
		return err
	}
	defer func() { mcpServeCmd.RunE = serveRunE }()
	out, err := run(t, "", "mcp", "serve", "--url", srv.URL, "--api-key", "s", "--config", filepath.Join(dir, "mcp.json"), "--tools-file", filepath.Join(dir, "tools.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer captured.Close()
	if out != "" {
		t.Fatalf("stdout must stay clean, got %q", out)
	}
	if !strings.Contains(logs.String(), "serving gateway mode") {
		t.Fatalf("logs = %q", logs.String())
	}
	res, err := captured.Hub.Call(context.Background(), "goflow.queue_stats", json.RawMessage(`{}`))
	if err != nil || !strings.Contains(string(res), `"pending":4`) {
		t.Fatalf("call = %s %v", res, err)
	}
	if r := reqs(); len(r) != 1 || r[0].Auth != "Bearer s" {
		t.Fatalf("requests = %+v", r)
	}
	if captured.Custom == nil || captured.Runtime == nil {
		t.Fatal("custom tools or code mode missing")
	}
}

func TestWorkflowStatusDecodesServerRecord(t *testing.T) {
	resetCLI(t)
	srv, _ := fakeServer(t, map[string]string{
		"GET /api/workflows/run-1": `{"id":"run-1","name":"refund","status":"completed","current_state":"completed","current_step":2,"states":["started","running","completed"],"started_at":"2026-01-02T03:04:05Z","created_at":"2026-01-02T03:04:05Z","completed_at":"2026-01-02T03:04:07Z","input":{"order":42},"result":{"refunded":true}}`,
	})
	if _, err := run(t, "", "workflow", "status", "run-1", "--url", srv.URL); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "", "workflow", "status", "run-1", "--json", "--url", srv.URL)
	if err != nil || !strings.Contains(out, `"current_state":"completed"`) {
		t.Fatalf("json: %v %s", err, out)
	}
	var wf workflowRun
	raw := `{"id":"run-1","name":"refund","status":"failed","current_step":1,"error":"boom","input":{"a":1}}`
	if err := json.Unmarshal([]byte(raw), &wf); err != nil || wf.Error != "boom" || wf.CurrentStep != 1 || wf.Input["a"] != float64(1) {
		t.Fatalf("decode: %+v %v", wf, err)
	}
	if _, err := run(t, "", "workflow", "status", "missing", "--url", srv.URL); err == nil {
		t.Fatal("404 should exit non-zero")
	}
}

func TestAgentFailuresExitNonZero(t *testing.T) {
	resetCLI(t)
	for _, k := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"} {
		t.Setenv(k, "")
	}
	if _, err := run(t, "", "agent"); err == nil || !strings.Contains(err.Error(), "task required") {
		t.Fatalf("no task: %v", err)
	}
	if _, err := run(t, "", "agent", "hi"); err == nil {
		t.Fatal("missing LLM should fail")
	}
	t.Setenv("OPENAI_API_KEY", "k")
	if _, err := run(t, "", "agent", "hi", "--tools", "nope"); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("bad tool: %v", err)
	}
	// A run that fails (unreachable LLM) exits non-zero.
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:1")
	if _, err := run(t, "", "agent", "hi", "--tools", "math", "--timeout", "5s"); err == nil || !strings.Contains(err.Error(), "agent failed") {
		t.Fatalf("failed run: %v", err)
	}
}

func TestServerConfigFromFileEnvAndFlags(t *testing.T) {
	resetCLI(t)
	t.Setenv("OPENAI_API_KEY", "sk-env")
	t.Setenv("GOFLOW_API_KEY", "server-key")
	_ = os.WriteFile("goflow.yaml", []byte(`
server:
  port: 9191
  cors:
    allowed_origins: ["https://app.example.com"]
worker:
  concurrency: 7
llm:
  provider: google
  api_key: "${OPENAI_API_KEY}"
agent:
  max_iterations: 4
  default_timeout: 2m
queue:
  redis: "dragonfly:6379"
mcp:
  mode: direct
  manage_tools: true
tools:
  allowed_env: [TRACKER_TOKEN]
cron:
  enabled: true
  jobs:
    - id: nightly
      workflow: agent_task
      schedule: "@daily"
      input: {task: "report"}
`), 0o600)

	var cfg app.Config
	serverCmd.RunE = func(cmd *cobra.Command, args []string) error {
		var err error
		cfg, err = appConfig(viper.GetViper(), cmd.Flags(), "")
		return err
	}
	defer func() { serverCmd.RunE = serverRunE }()

	if _, err := run(t, "", "server"); err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 9191 || cfg.Concurrency != 7 || cfg.Redis.Address != "dragonfly:6379" || cfg.APIKey != "server-key" ||
		cfg.LLM.Provider != "google" || cfg.LLM.APIKey != "sk-env" || cfg.MaxIterations != 4 || cfg.DefaultTimeout.Minutes() != 2 ||
		cfg.AllowedOrigins[0] != "https://app.example.com" || cfg.MCP.Mode != "direct" || !cfg.MCP.ManageTools ||
		cfg.MCP.AllowedEnv[0] != "TRACKER_TOKEN" || len(cfg.Schedules) != 1 || cfg.Schedules[0].Input["task"] != "report" || cfg.Mode != "all" {
		t.Fatalf("config = %+v", cfg)
	}

	// Flags win over the file.
	if _, err := run(t, "", "server", "--port", "1111", "-c", "2", "--mcp-mode", "gateway", "--no-mcp", "--no-code-mode", "--redis", "", "--mode", "api"); err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 1111 || cfg.Concurrency != 2 || cfg.MCP.Mode != "gateway" || !cfg.MCP.Disabled || !cfg.MCP.DisableCodeMode || cfg.Redis.Address != "" || cfg.Mode != "api" {
		t.Fatalf("flag config = %+v", cfg)
	}

	// A bad config file fails every command.
	_ = os.WriteFile("goflow.yaml", []byte("llm:\n  provider: bogus-provider\n"), 0o600)
	if _, err := run(t, "", "server"); err == nil || !strings.Contains(err.Error(), "llm.provider") {
		t.Fatalf("bad provider: %v", err)
	}
}
