package harness

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/core"
)

func TestHarnessHTTP_EndToEndAndSecurityGuards(t *testing.T) {
	dir := t.TempDir()
	extDir := filepath.Join(dir, ".goflow", "extensions")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extDir, "ping.js"), []byte(`
		harness.registerCommand("ping", "test ping", function(args) { return "pong " + args; });
	`), 0o644); err != nil {
		t.Fatal(err)
	}

	llm := &mockStreamLLM{
		handler: func(call int, req core.ModelRequest) (*core.ModelResponse, []string, error) {
			return &core.ModelResponse{
				Text:  "http reply #" + string(rune('0'+call)),
				Usage: core.Usage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15},
			}, []string{"http ", "reply"}, nil
		},
	}

	mgr := NewManager(ManagerConfig{
		DefaultWorkDir: dir,
		AllowedRootDir: dir,
		DefaultModel:   "mock/v1",
		DefaultProfile: ProfileSafe,
		LLM:            llm,
	})
	defer mgr.CloseAll()

	srv := httptest.NewServer(Handler(mgr))
	defer srv.Close()

	doJSON := func(method, path string, body any) (*http.Response, []byte) {
		t.Helper()
		var rdr *bytes.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp, buf.Bytes()
	}

	// Security guard 1: work_dir escaping AllowedRootDir must be rejected.
	resp, _ := doJSON(http.MethodPost, "/api/harness/sessions", map[string]any{"work_dir": ".."})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for escaping work_dir, got %d", resp.StatusCode)
	}

	// Security guard 2: profile=yolo must be rejected unless AllowYOLOOverride is set.
	resp, _ = doJSON(http.MethodPost, "/api/harness/sessions", map[string]any{"profile": "yolo"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for disallowed yolo override, got %d", resp.StatusCode)
	}

	// Create session cleanly.
	resp, raw := doJSON(http.MethodPost, "/api/harness/sessions", map[string]any{})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create session status=%d body=%s", resp.StatusCode, raw)
	}
	var st SessionStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if st.SessionID == "" || st.Profile != ProfileSafe {
		t.Fatalf("unexpected session status: %+v", st)
	}
	id := st.SessionID

	// Connect SSE events stream BEFORE prompting.
	sseCtx, cancelSSE := context.WithCancel(context.Background())
	defer cancelSSE()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, srv.URL+"/api/harness/sessions/"+id+"/events", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("SSE connect: %v", err)
	}
	defer sseResp.Body.Close()

	eventsCh := make(chan Event, 16)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data: ") {
				var ev Event
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) == nil {
					eventsCh <- ev
				}
			}
		}
	}()
	// Small pause so subscription is registered before prompt fires.
	time.Sleep(30 * time.Millisecond)

	// Run prompt.
	resp, raw = doJSON(http.MethodPost, "/api/harness/sessions/"+id+"/prompt", map[string]any{"text": "hello http"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("prompt status=%d body=%s", resp.StatusCode, raw)
	}
	var tr TurnResult
	if err := json.Unmarshal(raw, &tr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tr.Text, "http reply") {
		t.Fatalf("unexpected turn result: %+v", tr)
	}

	// Verify SSE delivered at least one text_delta and turn_end.
	gotDelta, gotEnd := false, false
	deadline := time.After(2 * time.Second)
	for !(gotDelta && gotEnd) {
		select {
		case ev := <-eventsCh:
			if ev.Kind == EventTextDelta {
				gotDelta = true
			}
			if ev.Kind == EventTurnEnd {
				gotEnd = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for SSE events (gotDelta=%v gotEnd=%v)", gotDelta, gotEnd)
		}
	}
	cancelSSE()

	// Hot-swap model, inspect tree, label, branch, compact, command, reload, tools, extensions, delete.
	resp, raw = doJSON(http.MethodPost, "/api/harness/sessions/"+id+"/model", map[string]any{"model": "mock/v2"})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "mock/v2") {
		t.Fatalf("set model failed: %d %s", resp.StatusCode, raw)
	}

	resp, raw = doJSON(http.MethodGet, "/api/harness/sessions/"+id+"/tree", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get tree failed: %d %s", resp.StatusCode, raw)
	}
	var treeResp struct {
		LeafID  string  `json:"leaf_id"`
		Entries []Entry `json:"entries"`
	}
	if err := json.Unmarshal(raw, &treeResp); err != nil || len(treeResp.Entries) < 2 {
		t.Fatalf("unexpected tree response: err=%v entries=%d", err, len(treeResp.Entries))
	}

	// Run a second prompt so we have enough turns on the branch to compact.
	resp, raw = doJSON(http.MethodPost, "/api/harness/sessions/"+id+"/prompt", map[string]any{"text": "second turn"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second prompt failed: %d %s", resp.StatusCode, raw)
	}
	resp, raw = doJSON(http.MethodPost, "/api/harness/sessions/"+id+"/compact", map[string]any{"keep_recent": 1})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("compact failed: %d %s", resp.StatusCode, raw)
	}
	resp, _ = doJSON(http.MethodPost, "/api/harness/sessions/"+id+"/label", map[string]any{"name": "v1"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("label failed: %d", resp.StatusCode)
	}
	resp, _ = doJSON(http.MethodPost, "/api/harness/sessions/"+id+"/branch", map[string]any{"target": treeResp.Entries[0].ID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("branch failed: %d", resp.StatusCode)
	}
	resp, raw = doJSON(http.MethodPost, "/api/harness/sessions/"+id+"/command", map[string]any{"line": "/ping world"})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "pong world") {
		t.Fatalf("command failed: %d %s", resp.StatusCode, raw)
	}
	resp, raw = doJSON(http.MethodPost, "/api/harness/sessions/"+id+"/reload", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "ping.js") {
		t.Fatalf("reload failed: %d %s", resp.StatusCode, raw)
	}
	resp, raw = doJSON(http.MethodGet, "/api/harness/sessions/"+id+"/tools", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "edit") {
		t.Fatalf("tools failed: %d %s", resp.StatusCode, raw)
	}
	resp, raw = doJSON(http.MethodGet, "/api/harness/sessions/"+id+"/extensions", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "ping.js") {
		t.Fatalf("extensions failed: %d %s", resp.StatusCode, raw)
	}
	resp, _ = doJSON(http.MethodDelete, "/api/harness/sessions/"+id, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete failed: %d", resp.StatusCode)
	}
	if len(mgr.List()) != 0 {
		t.Fatalf("expected 0 sessions after delete, got %d", len(mgr.List()))
	}
}
