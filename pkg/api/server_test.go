package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nuulab/goflow/pkg/api"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/tools"
	"github.com/nuulab/goflow/pkg/workflow"
	"github.com/nuulab/goflow/pkg/workspace"
)

type stubTestLLM struct{}

func (s *stubTestLLM) Generate(ctx context.Context, prompt string, opts ...core.Option) (string, error) {
	return `{"action":"final_answer","action_input":"ok-output"}`, nil
}

func (s *stubTestLLM) GenerateChat(ctx context.Context, messages []core.Message, opts ...core.Option) (string, error) {
	return s.Generate(ctx, "", opts...)
}

func (s *stubTestLLM) Stream(ctx context.Context, prompt string, opts ...core.Option) (<-chan string, error) {
	ch := make(chan string, 2)
	ch <- `{"action":"final_answer",`
	ch <- `"action_input":"ok-output"}`
	close(ch)
	return ch, nil
}

func (s *stubTestLLM) StreamChat(ctx context.Context, messages []core.Message, opts ...core.Option) (<-chan string, error) {
	return s.Stream(ctx, "", opts...)
}

func newTestHandler() http.Handler {
	engine := workflow.NewEngine(nil)
	wf := workflow.New("order-process").
		Step("init", func(ctx context.Context, st *workflow.State) (any, error) {
			return "initialized", nil
		}).Then().
		Build()
	engine.Register(wf)
	engine.Register(workflow.New("approval-wf").
		AwaitSignal("wait", "approved").Then().
		Build())

	srv := api.NewServer(api.Config{
		LLM:      &stubTestLLM{},
		Registry: tools.BuiltinTools(),
		Engine:   engine,
	})
	return srv.Handler()
}

func TestServer_AgentsRunAndStream(t *testing.T) {
	h := newTestHandler()

	// Run agent
	req := httptest.NewRequest(http.MethodPost, "/api/agents/agent-1/run", strings.NewReader(`{"task":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var runResp api.RunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &runResp); err != nil {
		t.Fatal(err)
	}
	if !runResp.Success || runResp.Output != "ok-output" {
		t.Fatalf("unexpected run response: %+v", runResp)
	}

	// Stream agent SSE
	req2 := httptest.NewRequest(http.MethodPost, "/api/agents/agent-1/stream", strings.NewReader(`{"task":"hello"}`))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on stream, got %d", rec2.Code)
	}
	body := rec2.Body.String()
	for _, want := range []string{`"type":"start"`, `"type":"token"`, `"type":"step"`, `"type":"done"`, `"output":"ok-output"`, `"iterations":1`} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %s in agent SSE stream, got %s", want, body)
		}
	}
	// Tokens arrive before the final frame.
	if strings.Index(body, `"type":"token"`) > strings.Index(body, `"type":"done"`) {
		t.Fatalf("token frames must precede done: %s", body)
	}
}

func TestServer_QueueJobsStatsDLQEventsAndWorkflows(t *testing.T) {
	h := newTestHandler()

	// Enqueue job
	req := httptest.NewRequest(http.MethodPost, "/api/queue/enqueue", bytes.NewBufferString(`{"name":"send_email","data":{"to":"a@b.com"},"priority":5}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var job api.JobRecord
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if job.ID == "" || job.Type != "send_email" || job.Priority != 5 {
		t.Fatalf("unexpected job record: %+v", job)
	}

	// List jobs via both /api/jobs and /api/queue/jobs
	for _, path := range []string{"/api/jobs", "/api/queue/jobs"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		var list []api.JobRecord
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 1 {
			t.Fatalf("unexpected list on %s: %s", path, w.Body.String())
		}
	}

	// Retrying a job that is still pending is a conflict (it would run twice).
	retryReq := httptest.NewRequest(http.MethodPost, "/api/jobs/"+job.ID+"/retry", nil)
	retryRec := httptest.NewRecorder()
	h.ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusConflict {
		t.Fatalf("retry of pending job returned %d: %s", retryRec.Code, retryRec.Body.String())
	}

	// Stats
	statsReq := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
	statsRec := httptest.NewRecorder()
	h.ServeHTTP(statsRec, statsReq)
	if statsRec.Code != http.StatusOK || !strings.Contains(statsRec.Body.String(), `"pending":1`) {
		t.Fatalf("unexpected stats: %d %s", statsRec.Code, statsRec.Body.String())
	}

	// Start, pause, resume, signal workflow (approval-wf waits for a signal)
	wfStart := httptest.NewRequest(http.MethodPost, "/api/workflows/approval-wf/start", strings.NewReader(`{"input":{"orderId":42}}`))
	wfRec := httptest.NewRecorder()
	h.ServeHTTP(wfRec, wfStart)
	if wfRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 starting workflow, got %d: %s", wfRec.Code, wfRec.Body.String())
	}
	var wf api.WorkflowRecord
	_ = json.Unmarshal(wfRec.Body.Bytes(), &wf)

	for _, action := range []struct {
		path string
		body string
	}{
		{"/api/workflows/" + wf.ID + "/pause", ""},
		{"/api/workflows/" + wf.ID + "/resume", ""},
		{"/api/workflows/" + wf.ID + "/signal", `{"signal":"approved","data":true}`},
	} {
		r := httptest.NewRequest(http.MethodPost, action.path, strings.NewReader(action.body))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", action.path, w.Code, w.Body.String())
		}
	}

	// Events feed should contain job.queued, workflow.started, paused, resumed, signal
	evReq := httptest.NewRequest(http.MethodGet, "/api/events?limit=20", nil)
	evRec := httptest.NewRecorder()
	h.ServeHTTP(evRec, evReq)
	if evRec.Code != http.StatusOK {
		t.Fatalf("events returned %d", evRec.Code)
	}
	var events []api.EventRecord
	if err := json.Unmarshal(evRec.Body.Bytes(), &events); err != nil || len(events) < 4 {
		t.Fatalf("expected >=4 events, got %d (%s)", len(events), evRec.Body.String())
	}

	// Connect API: discover + create connector
	discReq := httptest.NewRequest(http.MethodGet, "/api/connect/discover?q=linear", nil)
	discRec := httptest.NewRecorder()
	h.ServeHTTP(discRec, discReq)
	if discRec.Code != http.StatusOK || !strings.Contains(discRec.Body.String(), "linear") {
		t.Fatalf("unexpected connect discover: %d %s", discRec.Code, discRec.Body.String())
	}

	connReq := httptest.NewRequest(http.MethodPost, "/api/connect/connectors", strings.NewReader(`{"provider":"linear","name":"team-linear","auth_type":"oauth2"}`))
	connRec := httptest.NewRecorder()
	h.ServeHTTP(connRec, connReq)
	if connRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating connector, got %d: %s", connRec.Code, connRec.Body.String())
	}
}

func TestServer_PlatformRoutes_AI_Gateway_Workspace_Connect_Streams(t *testing.T) {
	gw := gateway.New(gateway.Config{
		Providers: []gateway.ProviderConfig{
			{
				Name:      "stub",
				APIKey:    "k",
				CostPer1K: 0.002,
				Factory: func(model, apiKey string) core.LLM {
					return &stubTestLLM{}
				},
			},
		},
	})

	wsDir := t.TempDir()
	wsAgent, err := workspace.NewAgent(workspace.AgentConfig{
		WorkspaceDir: wsDir,
		Model:        gw.Model("stub/test-model"),
		MemorySlots: []workspace.MemorySlot{
			{Name: "default", Scope: workspace.ByPrincipal},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	engine := workflow.NewEngine(nil)
	wf := workflow.New("stream-wf").
		Step("emit", func(ctx context.Context, st *workflow.State) (any, error) {
			workflow.GetWritable(st).Write("emit", map[string]any{"progress": 100})
			return "done", nil
		}).Then().
		Build()
	engine.Register(wf)

	srv := api.NewServer(api.Config{
		LLM:       &stubTestLLM{},
		Registry:  tools.BuiltinTools(),
		Engine:    engine,
		Gateway:   gw,
		Workspace: wsAgent,
	})
	h := srv.Handler()

	// 1. AI generate & stream
	aiReq := httptest.NewRequest(http.MethodPost, "/api/ai/generate", strings.NewReader(`{"model":"stub/test-model","prompt":"hi"}`))
	aiRec := httptest.NewRecorder()
	h.ServeHTTP(aiRec, aiReq)
	if aiRec.Code != http.StatusOK || !strings.Contains(aiRec.Body.String(), "ok-output") {
		t.Fatalf("unexpected /api/ai/generate response: %d %s", aiRec.Code, aiRec.Body.String())
	}

	aiStreamReq := httptest.NewRequest(http.MethodPost, "/api/ai/stream", strings.NewReader(`{"model":"stub/test-model","prompt":"hi"}`))
	aiStreamRec := httptest.NewRecorder()
	h.ServeHTTP(aiStreamRec, aiStreamReq)
	if aiStreamRec.Code != http.StatusOK || !strings.Contains(aiStreamRec.Body.String(), `"type":"text-delta"`) {
		t.Fatalf("unexpected /api/ai/stream response: %d %s", aiStreamRec.Code, aiStreamRec.Body.String())
	}

	// 2. Gateway providers & stats
	gwProvRec := httptest.NewRecorder()
	h.ServeHTTP(gwProvRec, httptest.NewRequest(http.MethodGet, "/api/gateway/providers", nil))
	if gwProvRec.Code != http.StatusOK || !strings.Contains(gwProvRec.Body.String(), `"name":"stub"`) {
		t.Fatalf("unexpected /api/gateway/providers: %d %s", gwProvRec.Code, gwProvRec.Body.String())
	}

	gwStatsRec := httptest.NewRecorder()
	h.ServeHTTP(gwStatsRec, httptest.NewRequest(http.MethodGet, "/api/gateway/stats", nil))
	if gwStatsRec.Code != http.StatusOK || !strings.Contains(gwStatsRec.Body.String(), `"requests":2`) {
		t.Fatalf("unexpected /api/gateway/stats: %d %s", gwStatsRec.Code, gwStatsRec.Body.String())
	}

	// 3. Connect triggers create + list
	_ = httptest.NewRecorder()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/connect/connectors", strings.NewReader(`{"provider":"github","name":"gh-app","auth_type":"oauth2"}`)))
	trigCreate := httptest.NewRecorder()
	h.ServeHTTP(trigCreate, httptest.NewRequest(http.MethodPost, "/api/connect/triggers", strings.NewReader(`{"connector":"github/gh-app","event":"push","path":"/hooks/gh"}`)))
	if trigCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating trigger, got %d: %s", trigCreate.Code, trigCreate.Body.String())
	}
	trigList := httptest.NewRecorder()
	h.ServeHTTP(trigList, httptest.NewRequest(http.MethodGet, "/api/connect/triggers?connector=github/gh-app", nil))
	if trigList.Code != http.StatusOK || !strings.Contains(trigList.Body.String(), `"event":"push"`) {
		t.Fatalf("unexpected triggers list: %d %s", trigList.Code, trigList.Body.String())
	}

	// 4. Workspace run, sessions, memory
	wsRun := httptest.NewRecorder()
	h.ServeHTTP(wsRun, httptest.NewRequest(http.MethodPost, "/api/workspace/run", strings.NewReader(`{"session_id":"sess-1","principal":"user-7","message":"remember this"}`)))
	if wsRun.Code != http.StatusOK || !strings.Contains(wsRun.Body.String(), `"session_id":"sess-1"`) {
		t.Fatalf("unexpected workspace run: %d %s", wsRun.Code, wsRun.Body.String())
	}
	wsSessions := httptest.NewRecorder()
	h.ServeHTTP(wsSessions, httptest.NewRequest(http.MethodGet, "/api/workspace/sessions", nil))
	if wsSessions.Code != http.StatusOK || !strings.Contains(wsSessions.Body.String(), "sess-1") {
		t.Fatalf("unexpected workspace sessions: %d %s", wsSessions.Code, wsSessions.Body.String())
	}
	memSave := httptest.NewRecorder()
	h.ServeHTTP(memSave, httptest.NewRequest(http.MethodPost, "/api/workspace/memory", strings.NewReader(`{"slot":"default","principal":"user-7","key":"tone","value":"concise"}`)))
	if memSave.Code != http.StatusOK {
		t.Fatalf("unexpected memory save: %d %s", memSave.Code, memSave.Body.String())
	}
	memGet := httptest.NewRecorder()
	h.ServeHTTP(memGet, httptest.NewRequest(http.MethodGet, "/api/workspace/memory?slot=default&principal=user-7", nil))
	if memGet.Code != http.StatusOK || !strings.Contains(memGet.Body.String(), `"value":"concise"`) {
		t.Fatalf("unexpected memory recall: %d %s", memGet.Code, memGet.Body.String())
	}
	// "query" is accepted as an alias of "q" (the goflow MCP tools send it).
	for _, qs := range []string{"q=tone", "query=tone"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/workspace/memory?slot=default&principal=user-7&"+qs, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"value":"concise"`) {
			t.Fatalf("memory recall with %s: %d %s", qs, rec.Code, rec.Body.String())
		}
	}

	// 5. Workflow SSE stream
	wfRec := httptest.NewRecorder()
	h.ServeHTTP(wfRec, httptest.NewRequest(http.MethodPost, "/api/workflows/stream-wf/start", strings.NewReader(`{}`)))
	var wfRecBody api.WorkflowRecord
	_ = json.Unmarshal(wfRec.Body.Bytes(), &wfRecBody)
	_, _ = engine.GetRun(wfRecBody.ID).Wait(context.Background())

	streamRec := httptest.NewRecorder()
	h.ServeHTTP(streamRec, httptest.NewRequest(http.MethodGet, "/api/workflows/"+wfRecBody.ID+"/stream", nil))
	if streamRec.Code != http.StatusOK || !strings.Contains(streamRec.Body.String(), `"progress":100`) {
		t.Fatalf("unexpected workflow stream: %d %s", streamRec.Code, streamRec.Body.String())
	}
}
