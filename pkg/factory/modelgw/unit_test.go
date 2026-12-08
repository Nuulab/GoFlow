package modelgw

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestLimiterPriorityAgingAndCaps(t *testing.T) {
	l := NewLimiter(LimiterConfig{TeamMaxInFlight: 1, TokenMaxInFlight: 2, Aging: time.Hour, MaxWait: time.Minute})
	ctx := context.Background()
	rel, _, err := l.Acquire(ctx, Slot{Team: "a", Route: "r", Token: "t0", Priority: 1})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	start := func(name string, prio int) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, _, err := l.Acquire(ctx, Slot{Team: "a", Route: "r", Token: name, Priority: prio})
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			r()
		}()
		waitQueued(t, l, len(l.waitersSnapshot())+1)
	}
	start("bg", 2)
	start("build1", 1)
	start("gate", 0)
	start("build2", 1)
	rel()
	wg.Wait()
	want := []string{"gate", "build1", "build2", "bg"}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order %v, want %v", order, want)
		}
	}

	// Aging: a class-2 call that has waited long enough goes before a fresh class-0.
	now := time.Now()
	l2 := NewLimiter(LimiterConfig{TeamMaxInFlight: 1, Aging: time.Minute})
	l2.now = func() time.Time { return now }
	hold, _, _ := l2.Acquire(ctx, Slot{Team: "a", Route: "r", Token: "h"})
	got := make(chan string, 2)
	go func() {
		r, _, _ := l2.Acquire(ctx, Slot{Team: "a", Route: "r", Token: "old", Priority: 2})
		got <- "old"
		r()
	}()
	waitQueued(t, l2, 1)
	l2.mu.Lock()
	now = now.Add(3 * time.Minute) // "old" has aged two classes and more
	l2.mu.Unlock()
	go func() {
		r, _, _ := l2.Acquire(ctx, Slot{Team: "a", Route: "r", Token: "new", Priority: 1})
		got <- "new"
		r()
	}()
	waitQueued(t, l2, 2)
	hold()
	if first := <-got; first != "old" {
		t.Fatalf("aging: %s went first", first)
	}
	<-got

	// The per-token cap refuses at once; a full queue times out.
	l3 := NewLimiter(LimiterConfig{TeamMaxInFlight: 1, TokenMaxInFlight: 1, MaxWait: 30 * time.Millisecond})
	r3, _, _ := l3.Acquire(ctx, Slot{Team: "a", Route: "r", Token: "t"})
	if _, _, err := l3.Acquire(ctx, Slot{Team: "a", Route: "r", Token: "t"}); !errors.Is(err, ErrTokenConcurrency) {
		t.Fatalf("token cap: %v", err)
	}
	if _, waited, err := l3.Acquire(ctx, Slot{Team: "a", Route: "r", Token: "u"}); !errors.Is(err, ErrQueueTimeout) || waited < 30*time.Millisecond {
		t.Fatalf("timeout: %v %v", err, waited)
	}
	r3()
	if h := l3.Snapshot(); len(h.InFlightByTeam) != 0 || h.QueuedByClass != [3]int{} {
		t.Fatalf("slots leaked: %+v", h)
	}

	// A busy route does not block another route of the same team.
	l4 := NewLimiter(LimiterConfig{TeamMaxInFlight: 5, RouteMaxInFlight: map[string]int{"slow": 1}})
	r4, _, _ := l4.Acquire(ctx, Slot{Team: "a", Route: "slow", Token: "1"})
	waiting := make(chan struct{})
	go func() {
		r, _, _ := l4.Acquire(ctx, Slot{Team: "a", Route: "slow", Token: "2"})
		close(waiting)
		r()
	}()
	waitQueued(t, l4, 1)
	r5, waited, err := l4.Acquire(ctx, Slot{Team: "a", Route: "fast", Token: "3"})
	if err != nil || waited > 50*time.Millisecond {
		t.Fatalf("other route blocked: %v %v", err, waited)
	}
	r5()
	r4()
	<-waiting
}

func (l *Limiter) waitersSnapshot() []*waiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]*waiter(nil), l.waiters...)
}

func waitQueued(t *testing.T, l *Limiter, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(l.waitersSnapshot()) >= n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("queue never reached %d", n)
}

func TestUsageNormalisation(t *testing.T) {
	u := NormaliseAnthropic(json.RawMessage(`{"input_tokens":10,"cache_creation_input_tokens":30,"cache_read_input_tokens":5,"output_tokens":4}`))
	if u != (Usage{InputTokens: 10, CacheWrite5m: 30, CacheRead: 5, OutputTokens: 4, Source: UsageReported}) {
		t.Fatalf("anthropic no split: %+v", u)
	}
	u = NormaliseOpenAIChat(json.RawMessage(`{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":40},"completion_tokens_details":{"reasoning_tokens":6}}`), "")
	if u.InputTokens != 60 || u.CacheRead != 40 || u.OutputTokens != 20 || u.ReasoningTokens != 6 {
		t.Fatalf("chat: %+v", u)
	}
	u = NormaliseOpenAIChat(json.RawMessage(`{"prompt_tokens":100,"completion_tokens":20,"completion_tokens_details":{"reasoning_tokens":6}}`), "reasoning_separate")
	if u.OutputTokens != 26 {
		t.Fatalf("reasoning_separate: %+v", u)
	}
	u = NormaliseOpenAIChat(json.RawMessage(`{"prompt_tokens":100,"completion_tokens":20,"prompt_cache_hit_tokens":70,"prompt_cache_miss_tokens":30}`), "deepseek")
	if u.InputTokens != 30 || u.CacheRead != 70 {
		t.Fatalf("deepseek: %+v", u)
	}
	u = NormaliseOpenAIResponses(json.RawMessage(`{"input_tokens":50,"input_tokens_details":{"cached_tokens":20},"output_tokens":9}`))
	if u.InputTokens != 30 || u.CacheRead != 20 || u.OutputTokens != 9 {
		t.Fatalf("responses: %+v", u)
	}
	if u := NormaliseOpenAIChat(json.RawMessage(`{}`), ""); u.Source != UsagePartial {
		t.Fatalf("missing fields: %+v", u)
	}
}

func TestWeightsAndTiers(t *testing.T) {
	w := &Weights{Tiers: []Tier{
		{Name: "small", MaxInputTokens: intp(200000), UncachedInput: 1, CacheWrite5m: 1.25, CacheWrite1h: 2, CacheRead: 0.1, Output: 5},
		{Name: "large", UncachedInput: 2, CacheWrite5m: 2.5, CacheWrite1h: 4, CacheRead: 0.2, Output: 7.5},
	}}
	if w.TierFor(1000).Name != "small" || w.TierFor(200001).Name != "large" {
		t.Fatal("tier choice")
	}
	if got := w.TierFor(10).Weighted(Usage{InputTokens: 3, CacheRead: 1, OutputTokens: 1}); got != 9 { // 3 + 0.1 + 5 = 8.1 → 9
		t.Fatalf("weighted %d", got)
	}
	if got := w.TierFor(10).Estimate(100, 10); got != 250 { // 100×2 (highest input weight) + 10×5
		t.Fatalf("estimate %d", got)
	}
	var none *Weights
	if none.TierFor(5).Name != "unit" {
		t.Fatal("unweighted route")
	}
}

func TestRegistryFormats(t *testing.T) {
	// A per-provider file.
	spec := `{
	  "schema_version": "1",
	  "provider": {"key": "openrouter", "name": "OpenRouter", "wire_api": "openai_chat", "data_region": "us", "retains_data": false,
	    "trains_on_data": false, "zero_retention_available": true, "reports_cache": true, "rate_limit_headers": false, "default_allowed": false, "enabled": true},
	  "models": [{"id": "example-coder-2026-10", "provider_key": "openrouter", "family": "example-coder", "wire_api": "openai_chat",
	    "context_window": 200000, "max_output_tokens": 32000, "capabilities": {}, "tier": "standard", "status": "candidate"}],
	  "routes": [{"id": "gfr-example-coder", "model_id": "example-coder-2026-10", "provider_key": "openrouter", "adapter": "aggregator",
	    "upstream": {"base_url_ref": "https://openrouter.ai/api/v1", "provider_order": ["examplelab"], "data_policy": "zero_retention"},
	    "configured_limits": {"rpm": 600, "tpm": 2000000, "max_concurrent": 8}, "caching_kind": "automatic", "strips": ["betas", "cache_control", "top_k"], "status": "active"}]
	}`
	yamlFile := `
providers:
  - key: anthropic
    data_region: us
routes:
  - id: claude-opus-5-5
    model_id: claude-opus-5-5
    provider_key: anthropic
    adapter: anthropic
    weights:
      tiers:
        - {name: standard, max_input_tokens: 200000, uncached_input: 1, cache_write_5m: 1.25, cache_write_1h: 2, cache_read: 0.1, output: 5}
        - {name: long, max_input_tokens: null, uncached_input: 2, cache_write_5m: 2.5, cache_write_1h: 4, cache_read: 0.2, output: 7.5}
`
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "openrouter.json"), []byte(spec), 0o644)
	os.WriteFile(filepath.Join(dir, "anthropic.yaml"), []byte(yamlFile), 0o644)
	reg, err := LoadRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	rt := reg.Route("gfr-example-coder")
	if rt == nil || rt.ContextWindow != 200000 || rt.MaxOutputTokens != 32000 || rt.ConfiguredLimits.MaxConcurrent != 8 {
		t.Fatalf("spec route %+v", rt)
	}
	if c := reg.Route("claude-opus-5-5"); c == nil || len(c.Weights.Tiers) != 2 || c.Weights.Tiers[1].MaxInputTokens != nil {
		t.Fatalf("yaml route %+v", c)
	}
	bad := []string{
		`{"providers":[{"key":"a"}],"routes":[{"id":"r","model_id":"m","provider_key":"zzz","adapter":"anthropic"}]}`,
		`{"providers":[{"key":"a"}],"routes":[{"id":"r","model_id":"m","provider_key":"a","adapter":"magic"}]}`,
		`{"providers":[{"key":"a"}],"routes":[{"id":"r","model_id":"m-latest","provider_key":"a","adapter":"aggregator","upstream":{"provider_order":["x"]}}]}`,
		`{"providers":[{"key":"a"}],"routes":[{"id":"r","model_id":"m","provider_key":"a","adapter":"aggregator"}]}`,
		`{"providers":[{"key":"a","base_url":"http://example.com"}],"routes":[]}`,
		`{"providers":[{"key":"a"}],"routes":[{"id":"r","model_id":"m","provider_key":"a","adapter":"anthropic","weights":{"tiers":[{"name":"x","uncached_input":0,"cache_write_5m":1,"cache_write_1h":1,"cache_read":1,"output":1}]}}]}`,
	}
	for _, b := range bad {
		r, err := ParseRegistry([]byte(b))
		if err == nil {
			err = r.Validate()
		}
		if err == nil {
			t.Errorf("accepted: %s", b)
		}
	}
}

func TestTokenSigner(t *testing.T) {
	s, err := NewTokenSigner("k1", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewTokenSigner("k1", make([]byte, 16)); err == nil {
		t.Fatal("short key accepted")
	}
	tok, c, err := s.Mint(RunClaims{Team: "t", Routes: []string{"r"}}, 10*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if c.ExpiresAt-c.IssuedAt != int64(MaxTokenTTL/time.Second) || c.Scope[0] != ScopeModel || c.ID == "" {
		t.Fatalf("claims %+v", c)
	}
	// Rotation: a token from the old key still verifies once the new key is current.
	s.AddKey("k2", []byte("0123456789abcdef0123456789abcdef"), true)
	if _, err := s.Verify(tok); err != nil {
		t.Fatalf("old token after rotation: %v", err)
	}
	other, _ := NewTokenSigner("k1", []byte("a different key of 32 bytes!!!!!"))
	if _, err := other.Verify(tok); err == nil {
		t.Fatal("token verified under another key")
	}
	if _, _, err := s.Mint(RunClaims{Routes: []string{"r"}}, time.Hour); err == nil {
		t.Fatal("token without a team")
	}
}

func TestMemoryBudgetsAllOrNothing(t *testing.T) {
	m := NewMemoryBudgets(Budget{ID: "a", Scope: "job", Limit: 100}, Budget{ID: "b", Scope: "team", Limit: 50})
	ctx := context.Background()
	if _, err := m.Reserve(ctx, []string{"a", "b"}, 60); err == nil {
		t.Fatal("over the team budget")
	}
	if a, _ := m.Get("a"); a.Reserved != 0 {
		t.Fatal("a partial reservation stayed")
	}
	r, err := m.Reserve(ctx, []string{"a", "b"}, 40)
	if err != nil || r.Remaining != 10 {
		t.Fatalf("%v %+v", err, r)
	}
	m.Settle(ctx, r, 70) // measured use can pass the limit
	m.Settle(ctx, r, 70) // settling twice is a no-op
	if b, _ := m.Get("b"); b.Used != 70 || b.Reserved != 0 {
		t.Fatalf("settle %+v", b)
	}
	var be *BudgetExhaustedError
	if _, err := m.Reserve(ctx, []string{"a", "b"}, 1); !errors.As(err, &be) || be.BudgetID != "b" {
		t.Fatalf("next call: %v", err)
	}
	var ue *UnknownBudgetError
	if _, err := m.Reserve(ctx, []string{"zz"}, 1); !errors.As(err, &ue) {
		t.Fatalf("unknown: %v", err)
	}
}

func FuzzSSEParser(f *testing.F) {
	f.Add([]byte("event: a\ndata: {\"x\":1}\n\ndata: [DONE]\n\n"))
	f.Add([]byte("data: x\r\ndata: y\r\n\r\n:comment\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		m := &streamMeter{adapter: AdapterAnthropic}
		p := &sseParser{onEvent: m.event}
		for len(b) > 0 {
			n := min(len(b), 7)
			p.feed(b[:n])
			b = b[n:]
		}
		p.close()
	})
}
