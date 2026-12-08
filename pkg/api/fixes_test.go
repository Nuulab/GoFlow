package api_test

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/api"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/tools"
	"github.com/nuulab/goflow/pkg/workflow"
	"golang.org/x/net/websocket"
)

// ---------- helpers ----------

func call(t *testing.T, h http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func expectStatus(t *testing.T, rec *httptest.ResponseRecorder, want int, what string) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s: want %d, got %d: %s", what, want, rec.Code, rec.Body.String())
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// funcLLM is a core.LLM driven by a function; streaming is unsupported so
// agents fall back to GenerateChat.
type funcLLM struct {
	fn func(ctx context.Context) (string, error)
}

func (f *funcLLM) Generate(ctx context.Context, _ string, _ ...core.Option) (string, error) {
	return f.fn(ctx)
}
func (f *funcLLM) GenerateChat(ctx context.Context, _ []core.Message, _ ...core.Option) (string, error) {
	return f.fn(ctx)
}
func (f *funcLLM) Stream(context.Context, string, ...core.Option) (<-chan string, error) {
	return nil, errors.New("streaming not supported")
}
func (f *funcLLM) StreamChat(context.Context, []core.Message, ...core.Option) (<-chan string, error) {
	return nil, errors.New("streaming not supported")
}

// blockingLLM blocks until the context ends and signals when called.
func blockingLLM() (*funcLLM, <-chan struct{}) {
	started := make(chan struct{}, 16)
	return &funcLLM{fn: func(ctx context.Context) (string, error) {
		started <- struct{}{}
		<-ctx.Done()
		return "", ctx.Err()
	}}, started
}

// ---------- agents ----------

func TestAgents_MaxIterationsLastRunAndFailureStatus(t *testing.T) {
	loop := &funcLLM{fn: func(context.Context) (string, error) {
		return `{"action":"no_such_tool","action_input":{}}`, nil
	}}
	h := api.NewServer(api.Config{LLM: loop}).Handler()

	rec := call(t, h, "POST", "/api/agents", `{"id":"a1","max_iterations":3}`)
	expectStatus(t, rec, http.StatusCreated, "create agent")
	if strings.Contains(rec.Body.String(), "last_run_at") {
		t.Fatalf("last_run_at must be omitted before the first run: %s", rec.Body.String())
	}
	if info := decode[api.AgentInfo](t, rec); info.MaxIterations != 3 {
		t.Fatalf("max_iterations not honored: %+v", info)
	}
	expectStatus(t, call(t, h, "POST", "/api/agents", `{"id":"a1"}`), http.StatusConflict, "duplicate agent")
	if list := call(t, h, "GET", "/api/agents", ""); strings.Contains(list.Body.String(), "last_run_at") {
		t.Fatalf("list must omit zero last_run_at: %s", list.Body.String())
	}

	run := call(t, h, "POST", "/api/agents/a1/run", `{"task":"loop"}`)
	expectStatus(t, run, http.StatusBadGateway, "failed run")
	res := decode[api.RunResponse](t, run)
	if res.Success || res.Iterations != 3 || !strings.Contains(res.Error, "max iterations (3)") {
		t.Fatalf("unexpected failed run body: %+v", res)
	}
	if info := call(t, h, "GET", "/api/agents/a1", ""); !strings.Contains(info.Body.String(), "last_run_at") {
		t.Fatalf("last_run_at must be set after a run: %s", info.Body.String())
	}
}

func TestAgents_TimeoutStopAndDelete(t *testing.T) {
	llm, started := blockingLLM()
	h := api.NewServer(api.Config{LLM: llm}).Handler()

	// Timeout → 504.
	rec := call(t, h, "POST", "/api/agents/slow/run", `{"task":"x","timeout":1}`)
	expectStatus(t, rec, http.StatusGatewayTimeout, "timed out run")
	<-started

	// Stop cancels the running run → the run returns 409.
	runDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { runDone <- call(t, h, "POST", "/api/agents/slow/run", `{"task":"x"}`) }()
	<-started
	expectStatus(t, call(t, h, "POST", "/api/agents/slow/run", `{"task":"x"}`), http.StatusConflict, "concurrent run")
	stop := call(t, h, "POST", "/api/agents/slow/stop", "")
	expectStatus(t, stop, http.StatusOK, "stop")
	if !strings.Contains(stop.Body.String(), `"was_running":true`) {
		t.Fatalf("stop should report the running run: %s", stop.Body.String())
	}
	select {
	case r := <-runDone:
		expectStatus(t, r, http.StatusConflict, "stopped run")
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not cancel the run")
	}

	// DELETE cancels a running run and removes the agent.
	go func() { runDone <- call(t, h, "POST", "/api/agents/slow/run", `{"task":"x"}`) }()
	<-started
	expectStatus(t, call(t, h, "DELETE", "/api/agents/slow", ""), http.StatusOK, "delete running agent")
	select {
	case r := <-runDone:
		expectStatus(t, r, http.StatusConflict, "run of deleted agent")
	case <-time.After(5 * time.Second):
		t.Fatal("delete did not cancel the run")
	}
	expectStatus(t, call(t, h, "GET", "/api/agents/slow", ""), http.StatusNotFound, "deleted agent")
	expectStatus(t, call(t, h, "DELETE", "/api/agents/slow", ""), http.StatusNotFound, "delete again")
	expectStatus(t, call(t, h, "DELETE", "/api/agents/never-existed", ""), http.StatusNotFound, "delete unknown")
}

func TestAgents_StreamErrorFrame(t *testing.T) {
	llm := &funcLLM{fn: func(context.Context) (string, error) { return "", errors.New("llm down") }}
	srv := api.NewServer(api.Config{LLM: llm})
	// StopOnError is off, so the run retries until max_iterations.
	rec := call(t, srv.Handler(), "POST", "/api/agents/e1/stream", `{"task":"x"}`)
	expectStatus(t, rec, http.StatusOK, "stream")
	body := rec.Body.String()
	if !strings.Contains(body, `"type":"error"`) || !strings.Contains(body, `"status":502`) {
		t.Fatalf("expected error frame with status: %s", body)
	}
}

// ---------- settings & CORS ----------

func TestSettings_PartialUpdateAndTimeoutFormats(t *testing.T) {
	h := api.NewServer(api.Config{}).Handler()
	expectStatus(t, call(t, h, "PUT", "/api/settings", `{"verbose_logging":true}`), http.StatusOK, "set verbose")
	rec := call(t, h, "PUT", "/api/settings", `{"max_iterations":7}`)
	expectStatus(t, rec, http.StatusOK, "set max_iterations")

	type settings struct {
		MaxIterations  int      `json:"max_iterations"`
		DefaultTimeout float64  `json:"default_timeout"`
		VerboseLogging bool     `json:"verbose_logging"`
		AllowedOrigins []string `json:"allowed_origins"`
	}
	got := decode[settings](t, call(t, h, "GET", "/api/settings", ""))
	if !got.VerboseLogging || got.MaxIterations != 7 || got.DefaultTimeout != 300 || len(got.AllowedOrigins) != 1 {
		t.Fatalf("partial update reset fields: %+v", got)
	}

	for body, want := range map[string]float64{
		`{"default_timeout":"90s"}`: 90,
		`{"default_timeout":45}`:    45,
		`{"default_timeout":"2m"}`:  120,
		`{"default_timeout":"30"}`:  30,
	} {
		got := decode[settings](t, call(t, h, "PUT", "/api/settings", body))
		if got.DefaultTimeout != want || !got.VerboseLogging {
			t.Fatalf("%s: got %+v", body, got)
		}
	}
	for _, bad := range []string{`{"default_timeout":"soon"}`, `{"default_timeout":0}`, `{"max_iterations":0}`, `nope`} {
		expectStatus(t, call(t, h, "PUT", "/api/settings", bad), http.StatusBadRequest, bad)
	}
}

func TestCORS_HeadersVaryAndOrigins(t *testing.T) {
	h := api.NewServer(api.Config{}).Handler()
	pre := call(t, h, "OPTIONS", "/api/agents", "", "Origin", "https://app.example", "Access-Control-Request-Method", "POST")
	expectStatus(t, pre, http.StatusNoContent, "preflight")
	allow := pre.Header().Get("Access-Control-Allow-Headers")
	for _, hdr := range []string{"Authorization", "Content-Type", "X-API-Key", "Last-Event-ID", "X-Connect-Event", "X-Connect-Signature", "X-Connect-Environment"} {
		if !strings.Contains(allow, hdr) {
			t.Fatalf("Allow-Headers missing %s: %q", hdr, allow)
		}
	}
	if pre.Header().Get("Access-Control-Allow-Origin") != "https://app.example" || !strings.Contains(strings.Join(pre.Header().Values("Vary"), ","), "Origin") {
		t.Fatalf("bad CORS headers: %v", pre.Header())
	}

	expectStatus(t, call(t, h, "PUT", "/api/settings", `{"allowed_origins":["https://ok.example"]}`), http.StatusOK, "origins")
	if got := call(t, h, "GET", "/api/agents", "", "Origin", "https://evil.example").Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("disallowed origin must not be echoed, got %q", got)
	}
	if got := call(t, h, "GET", "/api/agents", "", "Origin", "https://ok.example").Header().Get("Access-Control-Allow-Origin"); got != "https://ok.example" {
		t.Fatalf("allowed origin not echoed: %q", got)
	}
}

// ---------- queue ----------

// plainQueue hides MemoryQueue's EnqueueAt, so delays are unsupported.
type plainQueue struct{ q *queue.MemoryQueue }

func (p plainQueue) Enqueue(ctx context.Context, j *queue.Job) error { return p.q.Enqueue(ctx, j) }
func (p plainQueue) Dequeue(ctx context.Context, d time.Duration) (*queue.Job, error) {
	return p.q.Dequeue(ctx, d)
}
func (p plainQueue) Peek(ctx context.Context) (*queue.Job, error) { return p.q.Peek(ctx) }
func (p plainQueue) Len(ctx context.Context) (int64, error)       { return p.q.Len(ctx) }
func (p plainQueue) Close() error                                 { return p.q.Close() }

func TestQueue_DelayMS(t *testing.T) {
	h := api.NewServer(api.Config{}).Handler() // in-memory queue fallback
	rec := call(t, h, "POST", "/api/queue/enqueue", `{"name":"later","data":{},"delay_ms":60000}`)
	expectStatus(t, rec, http.StatusCreated, "delayed enqueue")
	job := decode[api.JobRecord](t, rec)
	if job.Status != "scheduled" || job.RunAt.Before(time.Now().Add(50*time.Second)) {
		t.Fatalf("delay not applied: %+v", job)
	}
	stats := decode[map[string]float64](t, call(t, h, "GET", "/api/queue/stats", ""))
	if stats["scheduled"] != 1 || stats["pending"] != 0 || stats["workers_active"] != 0 {
		t.Fatalf("unexpected stats: %v", stats)
	}
	expectStatus(t, call(t, h, "POST", "/api/queue/enqueue", `{"name":"x","delay_ms":-1}`), http.StatusBadRequest, "negative delay")

	h2 := api.NewServer(api.Config{Queue: plainQueue{queue.NewMemoryQueue(queue.Config{})}}).Handler()
	expectStatus(t, call(t, h2, "POST", "/api/queue/enqueue", `{"name":"later","delay_ms":1000}`), http.StatusNotImplemented, "unsupported delay")
	expectStatus(t, call(t, h2, "POST", "/api/queue/enqueue", `{"name":"now"}`), http.StatusCreated, "no delay")
	if list := decode[[]api.JobRecord](t, call(t, h2, "GET", "/api/jobs", "")); len(list) != 1 {
		t.Fatalf("failed enqueue must not leave a record: %+v", list)
	}
}

func TestQueue_AttachWorkerStatsEventsAndDLQ(t *testing.T) {
	srv := api.NewServer(api.Config{})
	h := srv.Handler()
	w := queue.NewWorker(srv.Queue()).WithWorkerID("w-1")
	w.Handle("ok", func(ctx context.Context, j *queue.Job) error {
		time.Sleep(5 * time.Millisecond)
		return nil
	})
	var failing atomic.Bool
	failing.Store(true)
	w.Handle("bad", func(ctx context.Context, j *queue.Job) error {
		if failing.Load() {
			return errors.New("boom")
		}
		return nil
	})
	srv.AttachWorker(w)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx, 1)
	defer w.Stop()

	okJob := decode[api.JobRecord](t, call(t, h, "POST", "/api/queue/enqueue", `{"name":"ok"}`))
	badJob := decode[api.JobRecord](t, call(t, h, "POST", "/api/queue/enqueue", `{"name":"bad","max_retries":1}`))

	jobStatus := func(id string) api.JobRecord {
		return decode[api.JobRecord](t, call(t, h, "GET", "/api/jobs/"+id, ""))
	}
	waitFor(t, "ok job completed", func() bool { return jobStatus(okJob.ID).Status == "completed" })
	waitFor(t, "bad job failed", func() bool { return jobStatus(badJob.ID).Status == "failed" })
	if j := jobStatus(okJob.ID); j.DurationMS < 5 || j.WorkerID != "w-1" || j.CompletedAt.IsZero() {
		t.Fatalf("completed record incomplete: %+v", j)
	}
	if j := jobStatus(badJob.ID); j.Error != "boom" {
		t.Fatalf("failed record missing error: %+v", j)
	}

	stats := decode[map[string]float64](t, call(t, h, "GET", "/api/queue/stats", ""))
	if stats["workers_active"] != 1 || stats["completed"] != 1 || stats["failed"] != 1 ||
		stats["completed_24h"] != 1 || stats["failed_24h"] != 1 || stats["dlq_size"] != 1 {
		t.Fatalf("stats not from worker: %v", stats)
	}

	evRec := call(t, h, "GET", "/api/events?job_id="+okJob.ID, "")
	if body := evRec.Body.String(); !strings.Contains(body, `"type":"job.completed"`) || !strings.Contains(body, `"duration_ms"`) || strings.Contains(body, `"duration":`) {
		t.Fatalf("expected job.completed with duration_ms: %s", body)
	}
	events := decode[[]api.EventRecord](t, evRec)
	for _, e := range events {
		if e.Type == "job.completed" && (e.DurationMS < 5 || e.DurationMS > 5000) {
			t.Fatalf("duration_ms must be milliseconds: %+v", e)
		}
	}

	dlq := decode[[]api.DLQRecord](t, call(t, h, "GET", "/api/dlq", ""))
	if len(dlq) != 1 || dlq[0].ID != badJob.ID {
		t.Fatalf("failed job not in DLQ: %+v", dlq)
	}
	failing.Store(false)
	expectStatus(t, call(t, h, "POST", "/api/dlq/"+badJob.ID+"/retry", ""), http.StatusOK, "dlq retry")
	waitFor(t, "retried job completed", func() bool { return jobStatus(badJob.ID).Status == "completed" })
	if dlq := decode[[]api.DLQRecord](t, call(t, h, "GET", "/api/dlq", "")); len(dlq) != 0 {
		t.Fatalf("retried entry still in DLQ: %+v", dlq)
	}
	expectStatus(t, call(t, h, "POST", "/api/dlq/nope/retry", ""), http.StatusNotFound, "unknown dlq entry")
}

func TestQueue_RetryFindsRedisOnlyDLQEntries(t *testing.T) {
	f := startFakeRedis(t)
	client := f.client()
	defer client.Close()
	dlq := queue.NewDLQ(client, "api-test")
	ctx := context.Background()
	var ids []string
	for i := 0; i < 2; i++ {
		job, _ := queue.NewJob("send_email", map[string]int{"n": i})
		job.Attempts = 3
		if err := dlq.Add(ctx, job, errors.New("smtp down"), "w-9"); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, job.ID)
	}

	// A corrupt entry at the head shifts DLQ.Get positions by one; retry must
	// still pick the right Redis index.
	if err := client.LPush(ctx, "goflow:dlq:api-test", "not json").Err(); err != nil {
		t.Fatal(err)
	}

	srv := api.NewServer(api.Config{DLQ: dlq})
	h := srv.Handler()
	list := decode[[]api.DLQRecord](t, call(t, h, "GET", "/api/dlq", ""))
	if len(list) != 2 || list[0].Job == nil || list[0].Error != "smtp down" {
		t.Fatalf("redis DLQ not listed: %+v", list)
	}

	// Neither job has an in-memory record: retry must find them in Redis.
	rec := call(t, h, "POST", "/api/jobs/"+ids[0]+"/retry", "")
	expectStatus(t, rec, http.StatusOK, "job retry from redis DLQ")
	expectStatus(t, call(t, h, "POST", "/api/queue/dlq/"+ids[1]+"/retry", ""), http.StatusOK, "dlq retry from redis")
	if n, _ := dlq.Len(ctx); n != 1 {
		t.Fatalf("only the corrupt entry should remain in the redis DLQ: %d", n)
	}
	if n, _ := srv.Queue().Len(ctx); n != 2 {
		t.Fatalf("jobs not re-enqueued: %d", n)
	}
	got := map[string]bool{}
	for i := 0; i < 2; i++ {
		j, err := srv.Queue().Dequeue(ctx, time.Second)
		if err != nil || j == nil {
			t.Fatalf("dequeue: %v", err)
		}
		got[j.ID] = true
	}
	if !got[ids[0]] || !got[ids[1]] {
		t.Fatalf("wrong jobs re-enqueued: %v want %v", got, ids)
	}
	for _, id := range ids { // put them back for the record checks below
		job, _ := queue.NewJob("send_email", map[string]int{})
		job.ID = id
		_ = srv.Queue().Enqueue(ctx, job)
	}
	j := decode[api.JobRecord](t, call(t, h, "GET", "/api/jobs/"+ids[0], ""))
	if j.Status != "pending" || j.Attempts != 0 || j.Type != "send_email" {
		t.Fatalf("retried record: %+v", j)
	}
	expectStatus(t, call(t, h, "POST", "/api/jobs/"+ids[0]+"/retry", ""), http.StatusConflict, "retry pending job")
	expectStatus(t, call(t, h, "POST", "/api/jobs/unknown/retry", ""), http.StatusNotFound, "retry unknown job")
}

// ---------- workflows ----------

type approvalPayload struct {
	Name string `json:"name"`
}

func newWorkflowServer(t *testing.T) (*api.Server, *workflow.Engine) {
	t.Helper()
	engine := workflow.NewEngine(nil)
	engine.Register(workflow.New("approval-wf").AwaitSignal("wait", "approved").Then().Build())
	engine.Register(workflow.New("quick").
		Step("emit", func(ctx context.Context, st *workflow.State) (any, error) {
			workflow.GetWritable(st).Write("emit", map[string]any{"progress": 100})
			return "done", nil
		}).Then().Build())
	return api.NewServer(api.Config{Engine: engine}), engine
}

func TestWorkflows_StartValidationSignalPauseResume(t *testing.T) {
	srv, engine := newWorkflowServer(t)
	h := srv.Handler()

	expectStatus(t, call(t, h, "POST", "/api/workflows/nope/start", `{}`), http.StatusNotFound, "unknown workflow")
	expectStatus(t, call(t, h, "POST", "/api/workflows/quick/start", `{"input":[1,2]}`), http.StatusBadRequest, "array input")
	expectStatus(t, call(t, h, "POST", "/api/workflows/quick/start", `{"input":"x"}`), http.StatusBadRequest, "string input")
	expectStatus(t, call(t, h, "POST", "/api/workflows/quick/start", ``), http.StatusCreated, "empty body")

	rec := call(t, h, "POST", "/api/workflows/approval-wf/start", `{"input":{"order":1}}`)
	expectStatus(t, rec, http.StatusCreated, "start")
	run := decode[api.WorkflowRecord](t, rec)
	if !strings.HasPrefix(run.ID, "approval-wf") || engine.GetRun(run.ID).Done() == nil {
		t.Fatalf("record id must be the engine run id: %+v", run)
	}

	expectStatus(t, call(t, h, "POST", "/api/workflows/"+run.ID+"/pause", ""), http.StatusOK, "pause")
	if !engine.IsPaused(run.ID) {
		t.Fatal("pause did not reach the engine")
	}
	expectStatus(t, call(t, h, "POST", "/api/workflows/"+run.ID+"/resume", ""), http.StatusOK, "resume paused")
	if engine.IsPaused(run.ID) {
		t.Fatal("resume did not unpause the run")
	}
	expectStatus(t, call(t, h, "POST", "/api/workflows/"+run.ID+"/resume", ""), http.StatusConflict, "resume running")

	expectStatus(t, call(t, h, "POST", "/api/workflows/missing-run/signal", `{"signal":"approved"}`), http.StatusNotFound, "signal unknown run")
	expectStatus(t, call(t, h, "POST", "/api/workflows/missing-run/pause", ""), http.StatusNotFound, "pause unknown run")
	expectStatus(t, call(t, h, "POST", "/api/workflows/"+run.ID+"/signal", `{"signal":"approved","data":true}`), http.StatusOK, "signal")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	snap, err := engine.GetRun(run.ID).Wait(ctx)
	if err != nil || snap.Status != workflow.StatusCompleted {
		t.Fatalf("signal did not reach the run: %v %+v", err, snap)
	}
	expectStatus(t, call(t, h, "POST", "/api/workflows/"+run.ID+"/signal", `{"signal":"approved"}`), http.StatusConflict, "signal finished run")
	expectStatus(t, call(t, h, "POST", "/api/workflows/"+run.ID+"/pause", ""), http.StatusConflict, "pause finished run")

	got := decode[api.WorkflowRecord](t, call(t, h, "GET", "/api/workflows/"+run.ID, ""))
	if got.Status != "completed" || got.CompletedAt == nil {
		t.Fatalf("finished run status not synced: %+v", got)
	}
}

func TestWorkflows_StreamLiveUnknownAndDone(t *testing.T) {
	srv, engine := newWorkflowServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unknown run: 404 right away.
	resp, err := http.Get(ts.URL + "/api/workflows/nope/stream")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown run stream: %d", resp.StatusCode)
	}

	// Live run: the stream stays open until the run ends, then [DONE].
	handle, err := engine.StartRun(context.Background(), "approval-wf", nil)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		body string
		err  error
	}
	out := make(chan result, 1)
	go func() {
		resp, err := http.Get(ts.URL + "/api/workflows/" + handle.ID + "/stream")
		if err != nil {
			out <- result{err: err}
			return
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		out <- result{string(b), err}
	}()
	time.Sleep(50 * time.Millisecond)
	if err := engine.SendSignalTo(context.Background(), handle.ID, "approved", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-out:
		if r.err != nil || !strings.HasSuffix(r.body, "data: [DONE]\n\n") {
			t.Fatalf("live stream: %v %q", r.err, r.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not end with the run")
	}
}

func TestWorkflows_HookResumeAndWebhook(t *testing.T) {
	srv, engine := newWorkflowServer(t)
	h := srv.Handler()

	hook := workflow.DefineHook[approvalPayload]("approval", func(p approvalPayload) error {
		if p.Name == "" {
			return errors.New("name is required")
		}
		return nil
	}).Create(engine, "tok-approval")
	got := make(chan approvalPayload, 1)
	go func() {
		p, err := hook.Await(context.Background())
		if err == nil {
			got <- p
		}
	}()

	expectStatus(t, call(t, h, "POST", "/api/workflows/hooks/tok-approval", `{}`), http.StatusBadRequest, "hook validation")
	expectStatus(t, call(t, h, "POST", "/api/workflows/hooks/tok-approval", `{"name":`), http.StatusBadRequest, "hook invalid JSON")
	expectStatus(t, call(t, h, "POST", "/api/workflows/hooks/tok-approval", `{"name":"ada"}`), http.StatusOK, "hook resume")
	select {
	case p := <-got:
		if p.Name != "ada" {
			t.Fatalf("hook payload: %+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hook not resumed")
	}
	expectStatus(t, call(t, h, "POST", "/api/workflows/hooks/tok-approval", `{"name":"ada"}`), http.StatusNotFound, "hook already resumed")

	wh := engine.CreateWebhook()
	go func() { _, _ = wh.Await(context.Background()) }()
	rec := call(t, h, "POST", "/.well-known/workflow/v1/webhook/"+wh.Token, `{"x":1}`, "Origin", "https://app.example")
	expectStatus(t, rec, http.StatusOK, "webhook")
	if strings.TrimSpace(rec.Body.String()) != `{"ok":true}` || rec.Header().Get("Access-Control-Allow-Origin") != "https://app.example" {
		t.Fatalf("webhook response: %v %s", rec.Header(), rec.Body.String())
	}
	bad := call(t, h, "POST", "/.well-known/workflow/v1/webhook/unknown", `{}`)
	expectStatus(t, bad, http.StatusNotFound, "unknown webhook")
	if bad.Header().Get("Content-Type") != "application/json" || !strings.Contains(bad.Body.String(), `"error"`) {
		t.Fatalf("webhook error must be JSON: %v %s", bad.Header(), bad.Body.String())
	}
	expectStatus(t, call(t, h, "OPTIONS", "/.well-known/workflow/v1/webhook/x", "", "Origin", "https://app.example"), http.StatusNoContent, "webhook preflight")
}

// ---------- connect ----------

func TestConnect_RefsRedactionInstallationsAndDispatch(t *testing.T) {
	h := api.NewServer(api.Config{}).Handler()
	expectStatus(t, call(t, h, "POST", "/api/connect/connectors", `{"provider":"github","name":"shared","auth_type":"oauth2"}`), http.StatusCreated, "gh")
	expectStatus(t, call(t, h, "POST", "/api/connect/connectors", `{"provider":"linear","name":"shared","auth_type":"oauth2"}`), http.StatusCreated, "linear")
	expectStatus(t, call(t, h, "POST", "/api/connect/connectors", `{"provider":"linear","name":"shared","auth_type":"oauth2"}`), http.StatusConflict, "duplicate")

	expectStatus(t, call(t, h, "GET", "/api/connect/connectors/shared", ""), http.StatusConflict, "ambiguous bare name")
	expectStatus(t, call(t, h, "DELETE", "/api/connect/connectors/shared", ""), http.StatusConflict, "ambiguous delete")
	expectStatus(t, call(t, h, "GET", "/api/connect/connectors/nope", ""), http.StatusNotFound, "unknown connector")
	expectStatus(t, call(t, h, "DELETE", "/api/connect/connectors/nope", ""), http.StatusNotFound, "delete unknown")
	gh := call(t, h, "GET", "/api/connect/connectors/github/shared", "")
	expectStatus(t, gh, http.StatusOK, "exact ref")
	if !strings.Contains(gh.Body.String(), `"ref":"github/shared"`) {
		t.Fatalf("connector JSON must include ref: %s", gh.Body.String())
	}

	// Triggers: secrets are never returned.
	trig := call(t, h, "POST", "/api/connect/triggers", `{"connector":"github/shared","event":"push","signing_secret":"s3cret"}`)
	expectStatus(t, trig, http.StatusCreated, "register trigger")
	if strings.Contains(trig.Body.String(), "s3cret") || !strings.Contains(trig.Body.String(), `"has_signing_secret":true`) {
		t.Fatalf("trigger response leaks secret: %s", trig.Body.String())
	}
	expectStatus(t, call(t, h, "POST", "/api/connect/triggers", `{"connector":"linear/shared","event":"issue","environment":"production"}`), http.StatusCreated, "linear trigger")
	all := call(t, h, "GET", "/api/connect/triggers", "")
	expectStatus(t, all, http.StatusOK, "list all triggers")
	if strings.Contains(all.Body.String(), "s3cret") || len(decode[[]map[string]any](t, all)) != 2 {
		t.Fatalf("list all triggers: %s", all.Body.String())
	}
	expectStatus(t, call(t, h, "GET", "/api/connect/triggers?connector=nope", ""), http.StatusNotFound, "triggers unknown connector")

	body := `{"ref":"main"}`
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write([]byte(body))
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	expectStatus(t, call(t, h, "POST", "/api/connect/triggers/github/shared", body, "X-Connect-Event", "push", "X-Connect-Signature", "sha256=00"), http.StatusUnauthorized, "bad signature")
	ok := call(t, h, "POST", "/api/connect/triggers/github/shared", body, "X-Connect-Event", "push", "X-Connect-Signature", sig)
	expectStatus(t, ok, http.StatusOK, "signed dispatch")
	if !strings.Contains(ok.Body.String(), `"dispatched":1`) {
		t.Fatalf("dispatch: %s", ok.Body.String())
	}
	preview := call(t, h, "POST", "/api/connect/triggers/linear/shared", `{}`, "X-Connect-Event", "issue", "X-Connect-Environment", "preview")
	if !strings.Contains(preview.Body.String(), `"dispatched":0`) {
		t.Fatalf("environment filter ignored: %s", preview.Body.String())
	}
	prod := call(t, h, "POST", "/api/connect/triggers/linear/shared", `{}`, "X-Connect-Event", "issue", "X-Connect-Environment", "production")
	if !strings.Contains(prod.Body.String(), `"dispatched":1`) {
		t.Fatalf("environment dispatch: %s", prod.Body.String())
	}
	expectStatus(t, call(t, h, "POST", "/api/connect/triggers/nope", `{}`), http.StatusNotFound, "dispatch unknown connector")

	// Installations accept token_type and expires_at; tokens are never listed.
	inst := call(t, h, "POST", "/api/connect/installations", `{"connector":"github/shared","subject":{"type":"user","id":"u1"},"access_token":"at-123","refresh_token":"rt-456","token_type":"token","expires_at":"2030-01-01T00:00:00Z"}`)
	expectStatus(t, inst, http.StatusCreated, "install")
	list := call(t, h, "GET", "/api/connect/installations", "")
	b := list.Body.String()
	if !strings.Contains(b, `"expires_at":"2030-01-01T00:00:00Z"`) || !strings.Contains(b, `"token_type":"token"`) || strings.Contains(b, "at-123") || strings.Contains(b, "rt-456") || strings.Contains(inst.Body.String(), "at-123") {
		t.Fatalf("installations: %s / %s", inst.Body.String(), b)
	}
	expectStatus(t, call(t, h, "POST", "/api/connect/installations", `{"connector":"github/shared","subject":{"type":"user"},"access_token":"x","expires_at":"tomorrow"}`), http.StatusBadRequest, "bad expires_at")
	expectStatus(t, call(t, h, "POST", "/api/connect/installations", `{"connector":"nope","subject":{"type":"user"},"access_token":"x"}`), http.StatusNotFound, "install unknown connector")

	expectStatus(t, call(t, h, "POST", "/api/connect/links", `{"connector":"github/shared","project_id":"p1"}`), http.StatusCreated, "attach")
	if links := decode[[]map[string]any](t, call(t, h, "GET", "/api/connect/links", "")); len(links) != 1 {
		t.Fatalf("links without connector must list all: %v", links)
	}
	expectStatus(t, call(t, h, "GET", "/api/connect/links?connector=nope", ""), http.StatusNotFound, "links unknown connector")
}

// ---------- websocket ----------

type wsClient struct {
	t    *testing.T
	conn *websocket.Conn
}

func dialWS(t *testing.T, ts *httptest.Server, path, origin string) (*wsClient, error) {
	t.Helper()
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + path
	conn, err := websocket.Dial(url, "", origin)
	if err != nil {
		return nil, err
	}
	c := &wsClient{t: t, conn: conn}
	t.Cleanup(func() { conn.Close() })
	if ev := c.next(); ev.Type != "connected" {
		t.Fatalf("expected welcome, got %+v", ev)
	}
	return c, nil
}

func (c *wsClient) send(v any) {
	c.t.Helper()
	if err := websocket.JSON.Send(c.conn, v); err != nil {
		c.t.Fatal(err)
	}
}

func (c *wsClient) next() api.Event {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var ev api.Event
	if err := websocket.JSON.Receive(c.conn, &ev); err != nil {
		c.t.Fatalf("receive: %v", err)
	}
	return ev
}

func TestWebSocket_TopicFilteringWithoutStart(t *testing.T) {
	srv := api.NewServer(api.Config{LLM: &stubTestLLM{}, Registry: tools.NewRegistry()})
	ts := httptest.NewServer(srv.Handler()) // Server.Start is never called
	defer ts.Close()
	h := srv.Handler()

	sub, err := dialWS(t, ts, "/ws", "http://localhost/")
	if err != nil {
		t.Fatal(err)
	}
	all, err := dialWS(t, ts, "/ws", "http://localhost/")
	if err != nil {
		t.Fatal(err)
	}
	sub.send(map[string]any{"type": "subscribe", "topic": "agent:a1"})
	if ev := sub.next(); ev.Type != "subscribed" || ev.Timestamp.IsZero() {
		t.Fatalf("subscribe reply: %+v", ev)
	}

	// A channel message reaches the unsubscribed client only.
	expectStatus(t, call(t, h, "POST", "/api/channels", `{"channel":"orders","topic":"created","data":{"id":1}}`), http.StatusOK, "publish")
	if ev := all.next(); ev.Type != "channel.message" || ev.Topic != "channel:orders" {
		t.Fatalf("firehose client: %+v", ev)
	}
	// Agent events reach the subscriber (and the firehose client).
	expectStatus(t, call(t, h, "POST", "/api/agents/a1/run", `{"task":"hi"}`), http.StatusOK, "run")
	ev := sub.next()
	if ev.Type != "agent.started" || ev.AgentID != "a1" || ev.Topic != "agent:a1" {
		t.Fatalf("subscriber got %+v (channel message must have been filtered)", ev)
	}
	for ev.Type != "agent.completed" {
		ev = sub.next()
	}

	// Another agent's events are filtered out.
	sub.send(map[string]any{"type": "subscribe", "payload": map[string]any{"topics": []string{"channel:orders"}}})
	_ = sub.next()
	expectStatus(t, call(t, h, "POST", "/api/agents/other/run", `{"task":"hi"}`), http.StatusOK, "run other")
	expectStatus(t, call(t, h, "POST", "/api/channels", `{"channel":"orders","data":2}`), http.StatusOK, "publish 2")
	if ev := sub.next(); ev.Type != "channel.message" {
		t.Fatalf("agent:other events must be filtered, got %+v", ev)
	}

	// unsubscribe honors the top-level topic.
	sub.send(map[string]any{"type": "unsubscribe", "topic": "channel:orders"})
	if ev := sub.next(); ev.Type != "unsubscribed" {
		t.Fatalf("unsubscribe reply: %+v", ev)
	}
	expectStatus(t, call(t, h, "POST", "/api/channels", `{"channel":"orders","data":3}`), http.StatusOK, "publish 3")
	expectStatus(t, call(t, h, "POST", "/api/agents/a1/run", `{"task":"again"}`), http.StatusOK, "run again")
	if ev := sub.next(); ev.Type != "agent.started" {
		t.Fatalf("channel message after unsubscribe: %+v", ev)
	}
	expectStatus(t, call(t, h, "POST", "/api/channels", `{"topic":"x"}`), http.StatusBadRequest, "publish without channel")
}

func rawUpgrade(t *testing.T, ts *httptest.Server, path string, headers map[string]string) string {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n", path, strings.TrimPrefix(ts.URL, "http://"))
	for k, v := range headers {
		req += k + ": " + v + "\r\n"
	}
	_, _ = conn.Write([]byte(req + "\r\n"))
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, _ := bufio.NewReader(conn).ReadString('\n')
	return line
}

func TestWebSocket_OriginAndToken(t *testing.T) {
	srv := api.NewServer(api.Config{APIKey: "k-1"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Node-style clients send no Origin header.
	if line := rawUpgrade(t, ts, "/ws?token=k-1", nil); !strings.Contains(line, "101") {
		t.Fatalf("no-Origin client rejected: %q", line)
	}
	if line := rawUpgrade(t, ts, "/ws", nil); !strings.Contains(line, "401") {
		t.Fatalf("missing token accepted: %q", line)
	}
	if _, err := dialWS(t, ts, "/ws?token=wrong", "http://localhost/"); err == nil {
		t.Fatal("wrong token accepted")
	}
	if _, err := dialWS(t, ts, "/ws?token=k-1", "http://localhost/"); err != nil {
		t.Fatalf("token auth failed: %v", err)
	}

	expectStatus(t, call(t, srv.Handler(), "PUT", "/api/settings", `{"allowed_origins":["https://ok.example"]}`, "X-API-Key", "k-1"), http.StatusOK, "origins")
	if line := rawUpgrade(t, ts, "/ws?token=k-1", map[string]string{"Origin": "https://evil.example"}); !strings.Contains(line, "403") {
		t.Fatalf("disallowed origin accepted: %q", line)
	}
	if _, err := dialWS(t, ts, "/ws?token=k-1", "https://ok.example"); err != nil {
		t.Fatalf("allowed origin rejected: %v", err)
	}
}

// ---------- AI ----------

type stubEmbedder struct{ stubTestLLM }

func (*stubEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{float32(i), 1}
	}
	return out, nil
}
func (*stubEmbedder) EmbedQuery(context.Context, string) ([]float32, error) {
	return []float32{0.5, 1}, nil
}

func TestAI_EmbedGatewayFallbackAndModelLabel(t *testing.T) {
	gw := gateway.New(gateway.Config{Providers: []gateway.ProviderConfig{{
		Name:            "stub",
		APIKey:          "k",
		Factory:         func(model, key string) core.LLM { return &stubTestLLM{} },
		EmbedderFactory: func(model, key string) core.Embedder { return &stubEmbedder{} },
		DefaultModels:   map[string]string{"default": "chat-1", "embedding": "embed-1"},
	}}})
	h := api.NewServer(api.Config{Gateway: gw}).Handler()

	rec := call(t, h, "POST", "/api/ai/embed", `{"values":["a","b"]}`)
	expectStatus(t, rec, http.StatusOK, "gateway embed many")
	if b := rec.Body.String(); !strings.Contains(b, `"provider":"stub"`) || !strings.Contains(b, `"usage"`) || !strings.Contains(b, `"embeddings":[[0,1],[1,1]]`) {
		t.Fatalf("embed many: %s", b)
	}
	rec = call(t, h, "POST", "/api/ai/embed", `{"value":"q","model":"stub/embed-1"}`)
	expectStatus(t, rec, http.StatusOK, "gateway embed")
	if b := rec.Body.String(); !strings.Contains(b, `"embedding":[0.5,1]`) || !strings.Contains(b, `"model":"embed-1"`) {
		t.Fatalf("embed: %s", b)
	}

	gen := call(t, h, "POST", "/api/ai/generate", `{"prompt":"hi"}`)
	expectStatus(t, gen, http.StatusOK, "generate via gateway default")
	if !strings.Contains(gen.Body.String(), `"model":"stub/chat-1"`) {
		t.Fatalf("generate must report the resolved model: %s", gen.Body.String())
	}

	// No gateway: the server LLM is used when it implements embeddings.
	h2 := api.NewServer(api.Config{LLM: &stubEmbedder{}}).Handler()
	expectStatus(t, call(t, h2, "POST", "/api/ai/embed", `{"value":"q"}`), http.StatusOK, "llm embedder")
	h3 := api.NewServer(api.Config{LLM: &stubTestLLM{}}).Handler()
	expectStatus(t, call(t, h3, "POST", "/api/ai/embed", `{"value":"q"}`), http.StatusNotImplemented, "no embedder")
	expectStatus(t, call(t, h3, "POST", "/api/ai/embed", `{}`), http.StatusBadRequest, "no value")
}

func TestAI_StreamErrorFrameAndDone(t *testing.T) {
	llm := &funcLLM{fn: func(context.Context) (string, error) { return "", errors.New("provider exploded") }}
	h := api.NewServer(api.Config{LLM: llm}).Handler()
	rec := call(t, h, "POST", "/api/ai/stream", `{"prompt":"hi"}`)
	body := rec.Body.String()
	if !strings.Contains(body, `"type":"error"`) || !strings.Contains(body, `"error":"streaming not supported"`) || !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("stream error frame: %d %s", rec.Code, body)
	}

	ok := call(t, api.NewServer(api.Config{LLM: &stubTestLLM{}}).Handler(), "POST", "/api/ai/stream", `{"prompt":"hi"}`)
	if b := ok.Body.String(); !strings.Contains(b, `"type":"finish"`) || !strings.Contains(b, `"type":"result"`) || !strings.Contains(b, `"model":"default"`) {
		t.Fatalf("stream frames: %s", b)
	}
}
