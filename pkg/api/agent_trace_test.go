package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nuulab/goflow/pkg/api"
	"github.com/nuulab/goflow/pkg/tools"
	"github.com/nuulab/goflow/pkg/trace"
)

// A managed agent's spans carry the id it is managed under, so the console
// finds its runs with attr=agent_id:<id>.
func TestManagedAgentSpansCarryItsID(t *testing.T) {
	store := trace.NewMemoryStore(10)
	trace.SetRecorder(store)
	t.Cleanup(func() { trace.SetRecorder(nil) })
	h := api.NewServer(api.Config{LLM: &stubTestLLM{}, Registry: tools.NewRegistry(), Traces: store}).Handler()

	req := httptest.NewRequest(http.MethodPost, "/api/agents/support-bot/run", strings.NewReader(`{"task":"hello"}`)).WithContext(context.Background())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("run = %d: %s", rec.Code, rec.Body.String())
	}
	spans := store.SearchSpans(trace.SpanQuery{Kind: trace.KindAgent, Attr: map[string]string{trace.AttrAgentID: "support-bot"}})
	if len(spans) != 1 || spans[0].Input != "hello" {
		t.Fatalf("agent spans for support-bot = %+v", spans)
	}
}
