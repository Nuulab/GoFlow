package app

import (
	"context"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/internal/config"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/llm/anthropic"
	"github.com/nuulab/goflow/pkg/llm/gemini"
	"github.com/nuulab/goflow/pkg/llm/openai"
	"github.com/nuulab/goflow/pkg/mcp/platform"
	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/workflow"
)

func clearLLMEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "OPENAI_BASE_URL", "AI_GATEWAY_API_KEY"} {
		t.Setenv(k, "")
	}
}

func TestNewLLM(t *testing.T) {
	clearLLMEnv(t)
	if _, _, err := NewLLM(LLMConfig{}); !errors.Is(err, ErrNoLLM) {
		t.Fatalf("no env: %v", err)
	}
	if _, _, err := NewLLM(LLMConfig{APIKey: "k"}); err == nil {
		t.Fatal("api key without provider accepted")
	}
	if _, _, err := NewLLM(LLMConfig{Provider: "bogus-provider", APIKey: "k"}); !errors.Is(err, config.ErrUnknownProvider) {
		t.Fatalf("unknown provider: %v", err)
	}
	for _, p := range []string{"groq", "deepseek", "mistral", "grok", "together", "perplexity", "cohere"} {
		if _, _, err := NewLLM(LLMConfig{Provider: p, APIKey: "k"}); err != nil {
			t.Fatalf("preset %s failed: %v", p, err)
		}
	}
	if _, _, err := NewLLM(LLMConfig{Provider: "openai"}); err == nil {
		t.Fatal("openai without key accepted")
	}

	for _, p := range []string{"google", "gemini", "GOOGLE"} {
		llm, name, err := NewLLM(LLMConfig{Provider: p, APIKey: "k", Model: "gemini-x"})
		if err != nil || name != "gemini" {
			t.Fatalf("%s: name=%q err=%v", p, name, err)
		}
		if _, ok := llm.(*gemini.Client); !ok {
			t.Fatalf("%s: got %T", p, llm)
		}
	}
	if llm, name, err := NewLLM(LLMConfig{Provider: "claude", APIKey: "k"}); err != nil || name != "anthropic" {
		t.Fatalf("claude: %q %v", name, err)
	} else if _, ok := llm.(*anthropic.Client); !ok {
		t.Fatalf("claude: got %T", llm)
	}

	// Auto-detect from env, GEMINI_API_KEY first for gemini.
	t.Setenv("GOOGLE_API_KEY", "g")
	if _, name, err := NewLLM(LLMConfig{}); err != nil || name != "gemini" {
		t.Fatalf("auto gemini: %q %v", name, err)
	}
	t.Setenv("OPENAI_API_KEY", "o")
	llm, name, err := NewLLM(LLMConfig{Model: "gpt-test"})
	if err != nil || name != "openai" {
		t.Fatalf("auto openai: %q %v", name, err)
	}
	if c := llm.(*openai.Client); c.Model() != "gpt-test" {
		t.Fatalf("model = %q", c.Model())
	}
	if c, _, _ := NewLLM(LLMConfig{Provider: "openai"}); c.(*openai.Client).Model() != openai.DefaultModel {
		t.Fatal("default openai model not used")
	}
}

func TestResolveTools(t *testing.T) {
	reg, err := ResolveTools(nil, "", nil)
	if err != nil || len(reg.List()) != 2 {
		t.Fatalf("builtins only: %v %d", err, len(reg.List()))
	}
	has := func(names ...string) {
		t.Helper()
		for _, n := range names {
			if _, ok := reg.Get(n); !ok {
				t.Fatalf("missing tool %s", n)
			}
		}
	}

	reg, err = ResolveTools([]string{"web", "math,data", "git"}, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	has("final_answer", "think", "http_get", "calculator", "statistics", "json_parse", "git_status")

	reg, err = ResolveTools([]string{"files", "shell"}, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	has("read_file", "write_file", "run_command")

	reg, err = ResolveTools([]string{"http_get", "calculator"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	has("http_get", "calculator")
	if _, ok := reg.Get("http_post"); ok {
		t.Fatal("single tool pulled in its whole toolkit")
	}

	if _, err := ResolveTools([]string{"nope"}, "", nil); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("unknown: %v", err)
	}
	// Restricted (queued jobs): no shell/file, even by single tool name.
	if _, err := ResolveTools([]string{"shell"}, "", SafeToolkits); err == nil {
		t.Fatal("shell allowed in safe mode")
	}
	if _, err := ResolveTools([]string{"run_command"}, "", SafeToolkits); err == nil {
		t.Fatal("run_command allowed in safe mode")
	}
	if _, err := ResolveTools([]string{"web", "calculator"}, "", SafeToolkits); err != nil {
		t.Fatal(err)
	}

	srv := ServerRegistry()
	for _, n := range []string{"calculator", "http_get", "json_parse", "statistics"} {
		if _, ok := srv.Get(n); !ok {
			t.Fatalf("server registry missing %s", n)
		}
	}
	if _, ok := srv.Get("run_command"); ok {
		t.Fatal("server registry exposes shell")
	}
}

func TestMCPOptions(t *testing.T) {
	if c, err := (MCPOptions{Disabled: true}).APIConfig(); c != nil || err != nil {
		t.Fatalf("disabled: %v %v", c, err)
	}
	if _, err := (MCPOptions{Mode: "both"}).APIConfig(); err == nil {
		t.Fatal("bad mode accepted")
	}
	c, err := MCPOptions{Mode: "Direct", ManageTools: true, AllowScriptTools: true, ReadOnly: true, DisableCodeMode: true,
		AllowedEnv: []string{"A"}, AllowPrivateNetwork: true, UpstreamsFile: "u.json", ToolsFile: "t.json"}.APIConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != platform.ModeDirect || !c.ManageTools || !c.AllowScriptTools || !c.ReadOnly || !c.DisableCodeMode ||
		c.CustomTools.AllowedEnv[0] != "A" || !c.CustomTools.AllowPrivateNetwork || c.UpstreamsFile != "u.json" || c.ToolsFile != "t.json" {
		t.Fatalf("config = %+v", c)
	}
	if c, _ := (MCPOptions{}).APIConfig(); c.Mode != platform.ModeGateway {
		t.Fatalf("default mode = %q", c.Mode)
	}
}

func TestParseFlags(t *testing.T) {
	env := map[string]string{
		"GOFLOW_PORT": "9000", "GOFLOW_REDIS": "r:6379", "GOFLOW_API_KEY": "envkey", "GOFLOW_MODE": "api",
		"GOFLOW_TOOLS_ALLOWED_ENV": "A,B", "GOFLOW_MCP_READ_ONLY": "true", "GOFLOW_LLM_PROVIDER": "google",
	}
	getenv := func(k string) string { return env[k] }

	cfg, err := ParseFlags(flag.NewFlagSet("t", flag.ContinueOnError), nil, getenv, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 9000 || cfg.Redis.Address != "r:6379" || cfg.APIKey != "envkey" || cfg.Mode != "api" ||
		len(cfg.MCP.AllowedEnv) != 2 || !cfg.MCP.ReadOnly || cfg.LLM.Provider != "google" || cfg.MCP.Mode != "gateway" {
		t.Fatalf("env config = %+v", cfg)
	}

	cfg, err = ParseFlags(flag.NewFlagSet("t", flag.ContinueOnError),
		[]string{"-port", "1234", "--api-key", "flagkey", "-mode", "all", "-mcp-mode", "direct", "-no-code-mode", "-mcp-manage-tools", "-tools-allowed-env", "X", "-no-mcp"},
		getenv, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 1234 || cfg.APIKey != "flagkey" || cfg.Mode != "all" || cfg.MCP.Mode != "direct" ||
		!cfg.MCP.DisableCodeMode || !cfg.MCP.ManageTools || cfg.MCP.AllowedEnv[0] != "X" || !cfg.MCP.Disabled {
		t.Fatalf("flag config = %+v", cfg)
	}

	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfg, err = ParseFlags(fs, nil, getenv, ModeWorker)
	if err != nil || cfg.Mode != ModeWorker {
		t.Fatalf("fixed mode: %+v %v", cfg, err)
	}
	fs = flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if _, err := ParseFlags(fs, []string{"-mode", "api"}, getenv, ModeWorker); err == nil {
		t.Fatal("-mode accepted with a fixed mode")
	}
}

// fakeLLM records prompts and answers in the agent's JSON format.
type fakeLLM struct {
	mu    sync.Mutex
	calls int
}

func (f *fakeLLM) answer() string {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return `{"action": "final_answer", "action_input": "42"}`
}
func (f *fakeLLM) Generate(context.Context, string, ...core.Option) (string, error) {
	return f.answer(), nil
}
func (f *fakeLLM) GenerateChat(context.Context, []core.Message, ...core.Option) (string, error) {
	return f.answer(), nil
}
func (f *fakeLLM) Stream(context.Context, string, ...core.Option) (<-chan string, error) {
	ch := make(chan string, 1)
	ch <- f.answer()
	close(ch)
	return ch, nil
}
func (f *fakeLLM) StreamChat(ctx context.Context, _ []core.Message, o ...core.Option) (<-chan string, error) {
	return f.Stream(ctx, "", o...)
}

func testConfig(t *testing.T, mode string) Config {
	t.Helper()
	clearLLMEnv(t)
	dir := t.TempDir()
	return Config{
		Mode:         mode,
		WorkspaceDir: dir,
		ConnectStore: dir + "/connect.json",
		MCP:          MCPOptions{UpstreamsFile: dir + "/mcp.json", ToolsFile: dir + "/tools.json"},
		Log:          io.Discard,
	}
}

func TestWorkerModeNeedsRedis(t *testing.T) {
	if _, err := New(testConfig(t, ModeWorker)); err == nil || !strings.Contains(err.Error(), "Redis") {
		t.Fatalf("err = %v", err)
	}
	if _, err := New(Config{Mode: "bogus", Log: io.Discard}); err == nil {
		t.Fatal("bogus mode accepted")
	}
}

func TestModesWireComponents(t *testing.T) {
	a, err := New(testConfig(t, ModeAPI))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.Server == nil || a.Workspace == nil || a.Connect == nil || a.Gateway == nil || !a.MemoryQueue {
		t.Fatalf("api mode: %+v", a)
	}
	if a.Worker == nil {
		t.Fatal("api mode with an in-memory queue must run its own workers")
	}
	if a.Cron != nil || a.LLMProvider != "stub" {
		t.Fatalf("api mode cron=%v provider=%s", a.Cron, a.LLMProvider)
	}

	s, err := New(testConfig(t, ModeScheduler))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Server != nil || s.Worker != nil || s.Cron == nil {
		t.Fatalf("scheduler mode: server=%v worker=%v cron=%v", s.Server, s.Worker, s.Cron)
	}
}

func TestSchedulesAndHooks(t *testing.T) {
	RegisterWorkflow("hooked_wf", func(a *App) (*workflow.Workflow, error) {
		return workflow.New("hooked_wf").Step("s", func(context.Context, *workflow.State) (any, error) { return "ok", nil }).Then().Build(), nil
	})
	cfg := testConfig(t, ModeAll)
	cfg.Schedules = []Schedule{{ID: "nightly", Workflow: "hooked_wf", Schedule: "@daily"}, {Workflow: WorkflowAgentTask, Schedule: "*/5 * * * *", Input: map[string]any{"task": "x"}}}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if got := len(a.Cron.List()); got != 2 {
		t.Fatalf("schedules = %d", got)
	}
	for _, want := range []string{"agent_task", "ai_generate", "hooked_wf"} {
		if !contains(a.Workflows(), want) {
			t.Fatalf("workflows %v missing %s", a.Workflows(), want)
		}
	}
	for _, want := range []string{JobAgentTask, JobAIGenerate, JobWorkflowStart} {
		if !contains(a.JobTypes(), want) {
			t.Fatalf("job types %v missing %s", a.JobTypes(), want)
		}
	}

	cfg = testConfig(t, ModeAll)
	cfg.Schedules = []Schedule{{ID: "x", Workflow: "missing", Schedule: "@daily"}}
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("unknown workflow: %v", err)
	}
	cfg.Schedules = []Schedule{{ID: "x", Workflow: "hooked_wf", Schedule: "not cron"}}
	if _, err := New(cfg); err == nil {
		t.Fatal("bad cron expression accepted")
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func TestBuiltins(t *testing.T) {
	a, err := New(testConfig(t, ModeAll))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	llm := &fakeLLM{}
	a.LLM = llm
	ctx := context.Background()

	if out, err := a.Generate(ctx, AIGenerate{Prompt: "hi", System: "be brief", MaxTokens: 5}); err != nil || out == "" {
		t.Fatalf("Generate: %q %v", out, err)
	}
	if _, err := a.Generate(ctx, AIGenerate{}); err == nil {
		t.Fatal("empty prompt accepted")
	}
	if out, err := a.RunAgentTask(ctx, AgentTask{Task: "what is 6*7", Tools: []string{"math"}}); err != nil || out != "42" {
		t.Fatalf("RunAgentTask: %q %v", out, err)
	}
	if _, err := a.RunAgentTask(ctx, AgentTask{Task: "x", Tools: []string{"shell"}}); err == nil {
		t.Fatal("agent_task allowed shell")
	}
	if _, err := a.Model("openai/some-model"); err == nil {
		t.Fatal("gateway model without providers accepted")
	}
}

// TestRunServesAPIAndProcessesJobs runs the whole process: auth, MCP tool
// API, worker job handling (built-in and per-App), and graceful shutdown.
func TestRunServesAPIAndProcessesJobs(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t, ModeAll)
	cfg.Listener = ln
	cfg.APIKey = "secret"
	cfg.Concurrency = 2
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.LLM = &fakeLLM{}
	done := make(chan string, 1)
	a.HandleJob("echo", func(ctx context.Context, job *queue.Job) error {
		var p struct{ Msg string }
		_ = job.UnmarshalPayload(&p)
		done <- p.Msg
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- a.Run(ctx) }()

	base := "http://" + ln.Addr().String()
	get := func(path, key string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, base+path, nil)
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		var resp *http.Response
		for i := 0; i < 50; i++ {
			if resp, err = http.DefaultClient.Do(req); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := get("/health", ""); c != 200 {
		t.Fatalf("/health = %d", c)
	}
	if c := get("/api/tools", ""); c != http.StatusUnauthorized {
		t.Fatalf("/api/tools without key = %d", c)
	}
	if c := get("/api/tools", "secret"); c != 200 {
		t.Fatalf("/api/tools with key = %d", c)
	}

	job, _ := queue.NewJob("echo", map[string]string{"Msg": "hello"})
	if err := a.Queue.Enqueue(ctx, job); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-done:
		if msg != "hello" {
			t.Fatalf("payload = %q", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("job not processed")
	}

	// workflow_start job starts a run that outlives the job.
	job, _ = queue.NewJob(JobWorkflowStart, WorkflowStart{Workflow: WorkflowAIGenerate, Input: map[string]any{"prompt": "hi"}})
	if err := a.Queue.Enqueue(ctx, job); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for a.Worker.Stats().Completed < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if s := a.Worker.Stats(); s.Completed < 2 {
		t.Fatalf("worker stats = %+v", s)
	}

	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not shut down")
	}
	if _, err := net.DialTimeout("tcp", ln.Addr().String(), 200*time.Millisecond); err == nil {
		t.Fatal("listener still open after shutdown")
	}
}
