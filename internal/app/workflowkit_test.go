package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestWorkflowKitWiring(t *testing.T) {
	t.Setenv("GOFLOW_WORKFLOW_KIT_DIR", filepath.Join(t.TempDir(), "kit"))
	t.Setenv("GOFLOW_WORKFLOW_KIT_DEMO_ACTIONS", "1")
	cfg := testConfig(t, ModeAll)
	cfg.APIKey = "k-123"
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.WorkflowKit == nil {
		t.Fatal("workflow kit not wired")
	}
	if _, ok := a.WorkflowKit.Registry().Get("email.send"); !ok {
		t.Fatal("demo actions not registered")
	}
	ts := httptest.NewServer(a.Server.Handler())
	defer ts.Close()

	do := func(method, path, cred string, body any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, ts.URL+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+cred)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	status, tok := do("POST", "/api/workflow-kit/tokens", "k-123", map[string]any{"tenant_id": "acme"})
	if status != 201 {
		t.Fatalf("mint: %d %v", status, tok)
	}
	token := tok["token"].(string)
	if s, body := do("GET", "/api/workflow-kit/actions", token, nil); s != 200 || len(body["actions"].([]any)) < 5 {
		t.Fatalf("actions with tenant token: %d %v", s, body)
	}
	if s, _ := do("GET", "/api/jobs", token, nil); s != 401 {
		t.Fatalf("tenant token on /api/jobs: %d", s)
	}

	// The signing key is derived from the API key, so a second process agrees.
	b, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := b.WorkflowKit.VerifyToken(token); err != nil {
		t.Fatalf("token from another process: %v", err)
	}
}

func TestWorkflowKitOff(t *testing.T) {
	t.Setenv("GOFLOW_WORKFLOW_KIT", "off")
	a, err := New(testConfig(t, ModeAll))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.WorkflowKit != nil {
		t.Fatal("GOFLOW_WORKFLOW_KIT=off ignored")
	}
}
