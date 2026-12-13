package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/webhook"
)

func TestScopedOperations(t *testing.T) {
	a := NewAccess(map[string]http.Handler{"acme": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("forwarded credentials")
		}
		w.WriteHeader(204)
	})})
	a.ReplaceKeys(map[string]Grant{"read": {Routes: []string{"GET /api/agents"}, RPM: 1}, "tenant": {Tenant: "acme", Routes: []string{"GET /api/agents"}}})
	wh := webhook.NewWebhookHandler(nil, nil)
	wh.Register(&webhook.WebhookConfig{Path: "/events", Secret: "sensitive", Action: webhook.ActionEnqueueJob, JobType: "events"})
	s := NewServer(Config{Access: a, APIKey: "admin", Webhooks: wh})
	h := s.Handler()
	for _, tc := range []struct {
		method, path, key string
		status            int
	}{
		{"GET", "/api/agents", "read", 200}, {"POST", "/api/agents", "read", 403}, {"GET", "/api/agents", "read", 429},
		{"GET", "/api/agents", "tenant", 204}, {"GET", "/api/webhooks", "", 401}, {"GET", "/api/webhooks", "admin", 200},
		{"POST", "/webhooks/events", "", 401}, {"GET", "/metrics", "admin", 200}, {"GET", "/openapi.json", "admin", 200},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Header.Set("Authorization", "Bearer "+tc.key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "sensitive") {
			t.Fatalf("%+v status %d", tc, w.Code)
		}
		if tc.path == "/metrics" && !strings.Contains(w.Body.String(), `_bucket{le="+Inf"}`) {
			t.Fatal("missing histogram")
		}
	}
}

type meteredModel struct{ core.LLM }

func (meteredModel) GenerateWithTools(ctx context.Context, r core.ModelRequest) (*core.ModelResponse, error) {
	return &core.ModelResponse{Text: r.Messages[0].Content, Usage: core.Usage{InputTokens: 2, OutputTokens: 1, TotalTokens: 3}}, nil
}
func TestBudget(t *testing.T) {
	access := NewAccess(nil)
	access.ReplaceKeys(map[string]Grant{"paid": {Routes: []string{"POST /api/ai/generate"}, TokensPerDay: 3}})
	h := NewServer(Config{Access: access, LLM: meteredModel{}}).Handler()
	for _, status := range []int{200, 429} {
		r := httptest.NewRequest("POST", "/api/ai/generate", strings.NewReader(`{"prompt":"hello"}`))
		r.Header.Set("X-API-Key", "paid")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("want %d, got %d %s", status, w.Code, w.Body.String())
		}
	}
}
