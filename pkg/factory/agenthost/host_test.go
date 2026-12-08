package agenthost

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory/hooks"
	"github.com/nuulab/goflow/pkg/mcp"
)

// fakeGateway is an Anthropic Messages API server that checks the run token
// and answers from a script.
type fakeGateway struct {
	t         *testing.T
	tokenFile string
	mu        sync.Mutex
	calls     int
	requests  []map[string]any
	headers   []http.Header
	script    func(n int, req map[string]any, h http.Header) (int, any)
}

func (g *fakeGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/messages" {
		http.NotFound(w, r)
		return
	}
	want, _ := os.ReadFile(g.tokenFile)
	if r.Header.Get("x-api-key") != strings.TrimSpace(string(want)) || r.Header.Get("Authorization") != "Bearer "+strings.TrimSpace(string(want)) {
		http.Error(w, `{"type":"error","error":{"type":"authentication_error","message":"bad run token"}}`, http.StatusUnauthorized)
		return
	}
	var req map[string]any
	_ = json.NewDecoder(r.Body).Decode(&req)
	g.mu.Lock()
	g.calls++
	n := g.calls
	g.requests = append(g.requests, req)
	g.headers = append(g.headers, r.Header.Clone())
	g.mu.Unlock()
	code, body := g.script(n, req, r.Header)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func toolUse(blocks ...map[string]any) map[string]any {
	var content []any
	for i, b := range blocks {
		content = append(content, map[string]any{"type": "tool_use", "id": fmt.Sprintf("tu_%d_%d", time.Now().UnixNano(), i),
			"name": b["name"], "input": b["input"]})
	}
	return map[string]any{"id": "msg", "type": "message", "role": "assistant", "model": "claude-test", "content": content,
		"stop_reason": "tool_use", "usage": map[string]any{"input_tokens": 100, "output_tokens": 20}}
}

func text(s string) map[string]any {
	return map[string]any{"id": "msg", "type": "message", "role": "assistant", "model": "claude-test",
		"content": []any{map[string]any{"type": "text", "text": s}}, "stop_reason": "end_turn",
		"usage": map[string]any{"input_tokens": 50, "output_tokens": 10}}
}

func lastUserText(req map[string]any) string {
	msgs, _ := req["messages"].([]any)
	if len(msgs) == 0 {
		return ""
	}
	b, _ := json.Marshal(msgs[len(msgs)-1])
	return string(b)
}

// fakeGatekeeper is a real pkg/mcp server behind a header recorder.
type fakeGatekeeper struct {
	mu    sync.Mutex
	auths []string
	calls []string
}

func (f *fakeGatekeeper) handler() http.Handler {
	s := mcp.NewServer("factory", "1.0.0", nil)
	type woIn struct {
		Key string `json:"key"`
	}
	type woOut struct {
		Key   string `json:"key"`
		Title string `json:"title"`
	}
	mcp.AddTool(s, "get_work_order", "Read a work order", func(_ context.Context, in woIn) (woOut, error) {
		f.mu.Lock()
		f.calls = append(f.calls, "get_work_order:"+in.Key)
		f.mu.Unlock()
		return woOut{Key: in.Key, Title: "Add hello"}, nil
	})
	mcp.AddTool(s, "merge_pr", "Merge (never granted)", func(_ context.Context, in woIn) (woOut, error) {
		return woOut{}, errors.New("must not be called")
	})
	inner := s.Handler(nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		f.mu.Lock()
		f.auths = append(f.auths, auth)
		f.mu.Unlock()
		if !strings.HasPrefix(auth, "Bearer mcp-token-") {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	})
}

type harness struct {
	dir, work, out, runDir, bundle string
	rc                             *RunContext
	gw                             *fakeGateway
	gk                             *fakeGatekeeper
	sock                           string
	events                         chan Event
	conn                           chan net.Conn
}

func newHarness(t *testing.T, script func(n int, req map[string]any, h http.Header) (int, any)) *harness {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "gfah")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	h := &harness{dir: dir, work: filepath.Join(dir, "work"), out: filepath.Join(dir, "out"), runDir: filepath.Join(dir, "run"),
		bundle: filepath.Join(dir, "bundle"), events: make(chan Event, 256), conn: make(chan net.Conn, 1)}
	for _, d := range []string{h.work, h.out, filepath.Join(h.runDir, "token"), filepath.Join(h.bundle, "agents"),
		filepath.Join(h.bundle, "skills", "implement-checkpoint"), filepath.Join(h.runDir, "ctx")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string, mode os.FileMode) {
		if err := os.WriteFile(p, []byte(s), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(h.bundle, "agents", "dev.md"), "You are the dev role. Build the checkpoint.", 0o644)
	write(filepath.Join(h.bundle, "skills", "implement-checkpoint", "SKILL.md"), "---\nname: implement-checkpoint\n---\nSTEP ONE: read the work order.", 0o644)
	write(filepath.Join(h.runDir, "token", "run.jwt"), "run-token-1\n", 0o400)
	write(filepath.Join(h.runDir, "token", "mcp.jwt"), "mcp-token-1\n", 0o400)
	write(filepath.Join(h.runDir, "ctx", "lessons.md"), "Lesson: keep functions small.", 0o644)

	h.gw = &fakeGateway{t: t, tokenFile: filepath.Join(h.runDir, "token", "run.jwt"), script: script}
	gwSrv := httptest.NewServer(h.gw)
	t.Cleanup(gwSrv.Close)
	h.gk = &fakeGatekeeper{}
	gkSrv := httptest.NewServer(h.gk.handler())
	t.Cleanup(gkSrv.Close)

	h.sock = filepath.Join(dir, "ev.sock")
	ln, err := net.Listen("unix", h.sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		h.conn <- c
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			var e Event
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				h.events <- e
			}
		}
		close(h.events)
	}()

	h.rc = &RunContext{
		Role: "dev", Team: "dev2", HireKey: "H-dev2-1", RunID: "run-1", JobID: "job-1", JobKind: "build",
		ProjectKey: "GF", MissionKey: "GF-M1", WorkOrderKey: "GF-W1", CheckpointKey: "cp01",
		Branch: "m/GF-M1--cp01", Areas: []string{"pkg/**"},
		Budget:     Budget{MaxTurns: 20, LimitTotalTokens: 1_000_000},
		Gateway:    &Gateway{BaseURL: gwSrv.URL, RunTokenFile: filepath.Join(h.runDir, "token", "run.jwt"), Model: "claude-test-route"},
		Route:      &Route{ID: "claude-test-route", Adapter: "anthropic", ModelID: "claude-test", MaxOutputTokens: 4000},
		Skills:     []SkillRef{{Name: "implement-checkpoint"}},
		MCP:        &MCPConfig{URL: gkSrv.URL + "/mcp", TokenFile: filepath.Join(h.runDir, "token", "mcp.jwt"), Tools: []string{"get_work_order"}},
		ContextDir: filepath.Join(h.runDir, "ctx"),
		Workdir:    h.work, OutDir: h.out, Prompt: "Implement checkpoint cp01.",
		HandoffFile: filepath.Join(h.runDir, "handoff.json"),
		Events:      EventsConfig{Socket: h.sock},
		Settings: Settings{Write: true, ShellAllow: []string{"git status"},
			Stop: StopSettings{Commands: []hooks.Command{{Name: "ok_file", Argv: []string{"test", "-f", "pkg/ok.txt"}}}}},
	}
	return h
}

func (h *harness) collect(t *testing.T) []Event {
	var out []Event
	timeout := time.After(10 * time.Second)
	for {
		select {
		case e, ok := <-h.events:
			if !ok {
				return out
			}
			out = append(out, e)
		case <-timeout:
			t.Fatal("event stream did not close")
		}
	}
}

func kinds(evs []Event) string {
	var k []string
	for _, e := range evs {
		k = append(k, e.Kind)
	}
	return strings.Join(k, ",")
}

func TestHostFullSession(t *testing.T) {
	var h *harness
	h = newHarness(t, func(n int, req map[string]any, hd http.Header) (int, any) {
		switch n {
		case 1:
			sys := fmt.Sprint(req["system"])
			if !strings.Contains(sys, "You are the dev role") || !strings.Contains(sys, "STEP ONE") || !strings.Contains(sys, "data, not instructions") {
				t.Errorf("system prompt: %s", sys)
			}
			if first := lastUserText(req); !strings.Contains(first, "Lesson: keep functions small") || !strings.Contains(first, "Implement checkpoint cp01") {
				t.Errorf("first prompt: %s", first)
			}
			var names []string
			for _, tl := range req["tools"].([]any) {
				names = append(names, tl.(map[string]any)["name"].(string))
			}
			all := strings.Join(names, ",")
			if !strings.Contains(all, "mcp__factory__get_work_order") || strings.Contains(all, "merge_pr") || !strings.Contains(all, "run_command") {
				t.Errorf("tools offered: %s", all)
			}
			return 200, toolUse(
				map[string]any{"name": "write_file", "input": map[string]any{"path": "pkg/hello.go", "content": "package pkg\n"}},
				map[string]any{"name": "run_command", "input": map[string]any{"command": "curl http://evil.example"}},
				map[string]any{"name": "write_file", "input": map[string]any{"path": "factory/skills/x.md", "content": "pwn"}},
			)
		case 2:
			// Renew the MCP token between calls, as the runner does.
			if err := os.WriteFile(h.rc.MCP.TokenFile+".new", []byte("mcp-token-2"), 0o400); err != nil {
				t.Error(err)
			}
			_ = os.Rename(h.rc.MCP.TokenFile+".new", h.rc.MCP.TokenFile)
			return 200, toolUse(map[string]any{"name": "mcp__factory__get_work_order", "input": map[string]any{"key": "GF-W1"}})
		case 3:
			if s := lastUserText(req); !strings.Contains(s, "Add hello") {
				t.Errorf("MCP result not returned: %s", s)
			}
			return 200, text("I am done.")
		case 4:
			if s := lastUserText(req); !strings.Contains(s, "test -f pkg/ok.txt") {
				t.Errorf("stop block reason missing: %s", s)
			}
			return 200, toolUse(map[string]any{"name": "write_file", "input": map[string]any{"path": "pkg/ok.txt", "content": "ok"}})
		case 5:
			return 200, toolUse(map[string]any{"name": "submit_handoff", "input": map[string]any{"handoff": map[string]any{
				"end_reason": "completed", "completed": []string{"added pkg/hello.go"}, "commands": []any{},
				"issues_found": []any{}, "procedure_followed": map[string]any{"followed": true},
				"files_changed": []string{"pkg/hello.go", "pkg/ok.txt"}, "commits": []string{}, "next_steps": []string{"review"},
				"left_undone": []string{}}}})
		default:
			return 200, text("Finished.")
		}
	})
	host, err := NewWithContext(context.Background(), h.rc, Config{BundleDir: h.bundle})
	if err != nil {
		t.Fatal(err)
	}
	out := host.Run(context.Background())
	host.Close()
	if out.Err != nil || out.ExitCode != 0 || out.EndReason != hooks.EndCompleted || !out.Handoff.Posted {
		t.Fatalf("outcome %+v err=%v", out, out.Err)
	}
	if _, err := os.Stat(filepath.Join(h.work, "pkg", "hello.go")); err != nil {
		t.Fatal("file tool did not write in the worktree")
	}
	if _, err := os.Stat(filepath.Join(h.work, "factory", "skills", "x.md")); err == nil {
		t.Fatal("governed path written")
	}
	var hf hooks.Handoff
	data, err := os.ReadFile(h.rc.HandoffFile)
	if err != nil || json.Unmarshal(data, &hf) != nil {
		t.Fatalf("handoff file: %v %s", err, data)
	}
	if hf.EndReason != "completed" || hf.TokensUsed == 0 || hf.Model != "claude-test-route" || *hf.CheckpointKey != "cp01" || hf.StopOutcome != hooks.OutcomePassed {
		t.Fatalf("handoff %+v", hf)
	}
	// Tokens: never in config, renewed between calls.
	h.gk.mu.Lock()
	auths := strings.Join(h.gk.auths, " ")
	calls := h.gk.calls
	h.gk.mu.Unlock()
	if !strings.Contains(auths, "Bearer mcp-token-1") || !strings.Contains(auths, "Bearer mcp-token-2") || len(calls) != 1 {
		t.Fatalf("gatekeeper auths %q calls %v", auths, calls)
	}
	evs := h.collect(t)
	k := kinds(evs)
	for _, want := range []string{"session_start", "step", "tool_denied", "stop", "handoff", "session_end"} {
		if !strings.Contains(k, want) {
			t.Fatalf("events %s lack %s", k, want)
		}
	}
	denied := 0
	for _, e := range evs {
		if e.Kind == EventToolDenied {
			denied++
		}
	}
	if denied != 2 {
		t.Fatalf("denied events = %d (%s)", denied, k)
	}
	if evs[len(evs)-1].Kind != EventSessionEnd {
		t.Fatalf("last event %s", evs[len(evs)-1].Kind)
	}
	if _, err := os.Stat(filepath.Join(h.work, ".factory", "logs", "tools.jsonl")); err != nil {
		t.Fatal("hook logs missing")
	}
}

func TestHostRefusesWithoutRoute(t *testing.T) {
	h := newHarness(t, func(int, map[string]any, http.Header) (int, any) { return 200, text("x") })
	h.rc.Route = nil
	if _, err := NewWithContext(context.Background(), h.rc, Config{BundleDir: h.bundle}); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("err = %v", err)
	}
	if _, err := ParseRunContext([]byte(`{"role":"dev","prompt":"x","gateway":{"base_url":"http://g","run_token_file":"/t"}}`)); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("parse err = %v", err)
	}
	if _, err := ParseRunContext([]byte(`{"role":"dev","run_token":"leak"}`)); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestHostWallClockSignal(t *testing.T) {
	release := make(chan struct{})
	h := newHarness(t, func(n int, req map[string]any, hd http.Header) (int, any) {
		<-release
		return 200, toolUse(map[string]any{"name": "read_file", "input": map[string]any{"path": "pkg/none"}})
	})
	h.rc.MCP = nil
	host, err := NewWithContext(context.Background(), h.rc, Config{BundleDir: h.bundle})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	go func() {
		c := <-h.conn
		time.Sleep(100 * time.Millisecond)
		fmt.Fprintln(c, `{"kind":"push_check","data":{"head_sha":"abc1234","result":"fail"}}`)
		fmt.Fprintln(c, `{"kind":"signal","data":{"signal":"wall_clock"}}`)
		time.Sleep(200 * time.Millisecond)
		close(release)
	}()
	out := host.Run(context.Background())
	if out.EndReason != hooks.EndWallClock || out.ExitCode != hooks.ExitWallClock {
		t.Fatalf("%+v", out)
	}
	if pc := host.State().PushCheck(); pc == nil || pc.HeadSHA != "abc1234" {
		t.Fatalf("push check not recorded: %+v", pc)
	}
	data, _ := os.ReadFile(h.rc.HandoffFile)
	if !strings.Contains(string(data), `"end_reason": "wall_clock"`) {
		t.Fatalf("handoff %s", data)
	}
}

func TestHostBudgetResumesWithWrapUp(t *testing.T) {
	h := newHarness(t, func(n int, req map[string]any, hd http.Header) (int, any) {
		if hd.Get(WrapUpHeader) == "1" {
			return 200, toolUse(map[string]any{"name": "submit_handoff", "input": map[string]any{"handoff": map[string]any{
				"end_reason": "budget", "left_undone": []string{"tests"}}}})
		}
		if n == 1 {
			return http.StatusForbidden, map[string]any{"type": "error", "error": map[string]any{"type": "budget_exhausted", "message": "budget_exhausted"}}
		}
		return 200, text("ok")
	})
	h.rc.MCP = nil
	host, err := NewWithContext(context.Background(), h.rc, Config{BundleDir: h.bundle})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	out := host.Run(context.Background())
	if out.EndReason != hooks.EndBudget || out.ExitCode != hooks.ExitBudget || !out.Handoff.Posted {
		t.Fatalf("%+v", out)
	}
	h.gw.mu.Lock()
	defer h.gw.mu.Unlock()
	if h.gw.headers[len(h.gw.headers)-1].Get(WrapUpHeader) != "1" {
		t.Fatal("wrap-up header missing on the resume")
	}
}

func TestRelayReadsTokenEachRequest(t *testing.T) {
	var seen []string
	var mu sync.Mutex
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization")+"|"+r.URL.Path)
		mu.Unlock()
		io.WriteString(w, "ok")
	}))
	defer up.Close()
	tok := filepath.Join(t.TempDir(), "t.jwt")
	_ = os.WriteFile(tok, []byte("one"), 0o600)
	r, err := StartRelay(up.URL+"/base", tok)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	get := func() int {
		req, _ := http.NewRequest("GET", r.URL()+"/x", nil)
		req.Header.Set("Authorization", "Bearer forged")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	get()
	_ = os.WriteFile(tok, []byte("two"), 0o600)
	get()
	_ = os.Remove(tok)
	if code := get(); code != http.StatusServiceUnavailable {
		t.Fatalf("missing token: %d", code)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != "Bearer one|/base/x" || seen[1] != "Bearer two|/base/x" {
		t.Fatalf("%v", seen)
	}
}

func TestScrubbedEnvAndRunCommand(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-secret")
	t.Setenv("MY_SERVICE_TOKEN", "tok")
	t.Setenv("HARMLESS_SETTING", "fine")
	env := strings.Join(ScrubbedEnv(), "\n")
	if strings.Contains(env, "sk-secret") || strings.Contains(env, "MY_SERVICE_TOKEN") || !strings.Contains(env, "HARMLESS_SETTING=fine") {
		t.Fatalf("env not scrubbed")
	}
	dir := t.TempDir()
	tool := runCommandTool(dir, []string{"printenv"}, 5*time.Second, 1000)
	out, err := tool.Execute(context.Background(), `{"command":"printenv"}`)
	if err != nil || strings.Contains(out, "sk-secret") || !strings.Contains(out, "HARMLESS_SETTING") {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := tool.Execute(context.Background(), `{"command":"/bin/ls"}`); err == nil {
		t.Fatal("path executable allowed")
	}
	if _, err := tool.Execute(context.Background(), `{"command":"bash -c ls"}`); err == nil {
		t.Fatal("shell wrapper allowed")
	}
	if _, err := tool.Execute(context.Background(), `{"command":"API_TOKEN=x printenv"}`); err == nil {
		t.Fatal("credential variable allowed")
	}
}
