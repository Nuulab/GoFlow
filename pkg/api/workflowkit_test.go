package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nuulab/goflow/pkg/memory"
	"github.com/nuulab/goflow/pkg/trace"
	"github.com/nuulab/goflow/pkg/workflowkit"
)

// kitServer serves the API with an API key and the Workflow Kit enabled.
func kitServer(t *testing.T) (*httptest.Server, *workflowkit.Kit) {
	t.Helper()
	kit, err := workflowkit.New(workflowkit.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := kit.RegisterAction(workflowkit.Action{Kind: "noop", Name: "No-op",
		Handler: func(ctx context.Context, c *workflowkit.Call) (any, error) { return map[string]any{"ok": true}, nil }}); err != nil {
		t.Fatal(err)
	}
	if err := kit.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kit.Close() })
	s := NewServer(Config{APIKey: "the-api-key", WorkflowKit: kit, Memory: memory.New(memory.Config{Store: memory.NewInMemoryStore()}), Traces: trace.NewMemoryStore(10)})
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, kit
}

func call(t *testing.T, ts *httptest.Server, method, path, cred string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, ts.URL+path, &buf)
	if cred != "" {
		req.Header.Set("Authorization", "Bearer "+cred)
	}
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func mint(t *testing.T, ts *httptest.Server, tenant string) string {
	t.Helper()
	status, body := call(t, ts, "POST", "/api/workflow-kit/tokens", "the-api-key", map[string]any{"tenant_id": tenant})
	if status != http.StatusCreated {
		t.Fatalf("mint with API key: %d %v", status, body)
	}
	return body["token"].(string)
}

func TestWorkflowKitTenantTokenAuth(t *testing.T) {
	ts, kit := kitServer(t)
	acme := mint(t, ts, "acme")
	globex := mint(t, ts, "globex")

	// Accepted on /api/workflow-kit/*, for that tenant.
	status, created := call(t, ts, "POST", "/api/workflow-kit/workflows", acme, map[string]any{
		"name": "Hello", "enabled": true, "trigger": map[string]any{"type": "manual"},
		"nodes": []any{map[string]any{"id": "a", "type": "action", "action": "noop"}},
		"edges": []any{map[string]any{"from": "$trigger", "to": "a"}},
	})
	if status != http.StatusCreated {
		t.Fatalf("tenant token create: %d %v", status, created)
	}
	wf := created["workflow"].(map[string]any)
	if wf["tenant_id"] != "acme" {
		t.Fatalf("workflow tenant = %v", wf["tenant_id"])
	}
	id := wf["id"].(string)
	if s, _ := call(t, ts, "GET", "/api/workflow-kit/actions", acme, nil); s != 200 {
		t.Fatalf("actions: %d", s)
	}
	if s, _ := call(t, ts, "POST", "/api/workflow-kit/workflows/"+id+"/run", acme, nil); s != 201 {
		t.Fatalf("run: %d", s)
	}

	// ONLY for that tenant.
	if s, _ := call(t, ts, "GET", "/api/workflow-kit/workflows/"+id, globex, nil); s != 404 {
		t.Fatalf("other tenant read: %d", s)
	}
	if s, _ := call(t, ts, "GET", "/api/workflow-kit/workflows?tenant_id=acme", globex, nil); s != 403 {
		t.Fatalf("other tenant naming acme: %d", s)
	}
	if s, _ := call(t, ts, "POST", "/api/workflow-kit/events", globex, map[string]any{"tenant_id": "acme", "name": "x"}); s != 403 {
		t.Fatalf("event for another tenant: %d", s)
	}

	// NEVER for token minting or the operator routes.
	for _, p := range []string{"/api/workflow-kit/tokens", "/api/workflow-kit/remotes", "/api/workflow-kit/tenants"} {
		method := "GET"
		if strings.HasSuffix(p, "tokens") {
			method = "POST"
		}
		if s, _ := call(t, ts, method, p, acme, map[string]any{"tenant_id": "acme"}); s != http.StatusUnauthorized {
			t.Errorf("%s %s with tenant token: %d, want 401", method, p, s)
		}
	}

	// NEVER for other APIs.
	for _, p := range []string{"/api/jobs", "/api/traces", "/api/memory", "/api/settings", "/api/workflows", "/api/workflow-kitty", "/api/workflow-kit"} {
		if s, _ := call(t, ts, "GET", p, acme, nil); s != http.StatusUnauthorized {
			t.Errorf("GET %s with tenant token: %d, want 401", p, s)
		}
	}
	// Path tricks don't widen the prefix.
	for _, p := range []string{"/api/workflow-kit/../jobs", "/api/workflow-kit/./tokens", "/api/workflow-kit//tokens", "/api/workflow-kit/%2e%2e/jobs"} {
		if s, _ := call(t, ts, "GET", p, acme, nil); s == 200 {
			t.Errorf("GET %s with tenant token succeeded", p)
		}
	}
	// Not as the WebSocket query token either.
	if s, _ := call(t, ts, "GET", "/ws?token="+acme, "", nil); s != http.StatusUnauthorized {
		t.Errorf("/ws with tenant token: %d", s)
	}

	// Forged, expired or foreign-secret tokens are rejected everywhere.
	if s, _ := call(t, ts, "GET", "/api/workflow-kit/workflows", acme[:len(acme)-3]+"abc", nil); s != http.StatusUnauthorized {
		t.Errorf("forged token: %d", s)
	}
	other, _ := workflowkit.New(workflowkit.Config{})
	foreign, _ := other.MintToken(workflowkit.TokenRequest{TenantID: "acme"})
	if s, _ := call(t, ts, "GET", "/api/workflow-kit/workflows", foreign.Token, nil); s != http.StatusUnauthorized {
		t.Errorf("token from another secret: %d", s)
	}

	// The API key still has full access.
	if s, body := call(t, ts, "GET", "/api/workflow-kit/workflows", "the-api-key", nil); s != 200 || len(body["workflows"].([]any)) != 1 {
		t.Fatalf("API key list: %d %v", s, body)
	}
	if s, _ := call(t, ts, "GET", "/api/jobs", "the-api-key", nil); s != 200 {
		t.Fatalf("API key on other APIs: %d", s)
	}
	_ = kit
}

func TestWorkflowKitWebhookNeedsNoKey(t *testing.T) {
	ts, kit := kitServer(t)
	res, err := kit.CreateWorkflow(context.Background(), "acme", &workflowkit.Definition{
		Name: "Hook", Enabled: true, Trigger: workflowkit.Trigger{Type: workflowkit.TriggerWebhook},
		Nodes: []workflowkit.Node{{ID: "a", Type: "action", Action: "noop"}},
		Edges: []workflowkit.Edge{{From: "$trigger", To: "a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	tok := res.Workflow.Trigger.WebhookToken
	if s, body := call(t, ts, "POST", "/api/workflow-kit/hooks/"+tok, "", map[string]any{"x": 1}); s != http.StatusAccepted {
		t.Fatalf("webhook: %d %v", s, body)
	}
	if s, _ := call(t, ts, "POST", "/api/workflow-kit/hooks/not-a-real-token-123456", "", nil); s != http.StatusNotFound {
		t.Fatalf("unknown webhook: %d", s)
	}
	// The exemption covers POST /hooks/* only.
	if s, _ := call(t, ts, "GET", "/api/workflow-kit/hooks/"+tok, "", nil); s != http.StatusUnauthorized {
		t.Fatalf("GET on hooks without key: %d", s)
	}
	if s, _ := call(t, ts, "POST", "/api/workflow-kit/hooks/../workflows", "", map[string]any{"name": "x"}); s == http.StatusCreated {
		t.Fatal("path trick through the webhook exemption")
	}
}
