package modelgw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testAnthropicKey = "sk-ant-test-SECRETKEY-0123456789"
	testOpenAIKey    = "sk-proj-test-SECRETKEY-9876543210"
)

// seen is one request a fake upstream received.
type seen struct {
	Path   string
	Header http.Header
	Body   []byte
}

type fakeUpstream struct {
	*httptest.Server
	mu       sync.Mutex
	requests []seen
	// delay between streamed events (revocation tests)
	delay time.Duration
	// status forces an error answer
	status int
	errMsg string
}

func (f *fakeUpstream) record(r *http.Request) []byte {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, seen{Path: r.URL.Path, Header: r.Header.Clone(), Body: b})
	f.mu.Unlock()
	return b
}

func (f *fakeUpstream) last() seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return seen{}
	}
	return f.requests[len(f.requests)-1]
}

func (f *fakeUpstream) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func writeSSE(w http.ResponseWriter, event string, v any) {
	data, _ := json.Marshal(v)
	if event != "" {
		fmt.Fprintf(w, "event: %s\n", event)
	}
	fmt.Fprintf(w, "data: %s\n\n", data)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// anthropicNonStream is the fixed body the fake Anthropic upstream returns,
// formatted oddly so a byte-for-byte check means something.
const anthropicNonStream = `{"id":"msg_1",  "type":"message","role":"assistant","model":"claude-opus-5-5",
 "content":[{"type":"text","text":"Hello from Claude"}],"stop_reason":"end_turn","stop_sequence":null,
 "usage":{"input_tokens":12,"cache_creation_input_tokens":20,"cache_read_input_tokens":100,"cache_creation":{"ephemeral_5m_input_tokens":15,"ephemeral_1h_input_tokens":5},"output_tokens":7}}`

func newFakeAnthropic(t *testing.T) *fakeUpstream {
	f := &fakeUpstream{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := f.record(r)
		if r.URL.Path != "/v1/messages" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("x-api-key") != testAnthropicKey {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key %s"}}`, r.Header.Get("x-api-key"))
			return
		}
		if f.status != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(f.status)
			fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":%q}}`, f.errMsg)
			return
		}
		var req struct {
			Stream bool              `json:"stream"`
			Tools  []json.RawMessage `json:"tools"`
		}
		json.Unmarshal(body, &req)
		w.Header().Set("request-id", "req_upstream_1")
		w.Header().Set("anthropic-organization-id", "org-should-not-leak")
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			if len(req.Tools) > 0 {
				fmt.Fprint(w, `{"id":"msg_2","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"Calling."},{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"Paris"}}],"stop_reason":"tool_use","usage":{"input_tokens":30,"output_tokens":9}}`)
				return
			}
			fmt.Fprint(w, anthropicNonStream)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		writeSSE(w, "message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_s", "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": []any{},
			"usage": map[string]any{"input_tokens": 12, "cache_creation_input_tokens": 20, "cache_read_input_tokens": 100, "cache_creation": map[string]any{"ephemeral_5m_input_tokens": 15, "ephemeral_1h_input_tokens": 5}, "output_tokens": 1}}})
		writeSSE(w, "content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
		words := []string{"Hello", " from", " a", " stream"}
		if f.delay > 0 {
			words = append(words, " slow", " slow", " slow", " slow", " slow")
		}
		for _, w2 := range words {
			if f.delay > 0 {
				select {
				case <-time.After(f.delay):
				case <-r.Context().Done():
					return
				}
			}
			writeSSE(w, "content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": w2}})
		}
		writeSSE(w, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		if len(req.Tools) > 0 {
			writeSSE(w, "content_block_start", map[string]any{"type": "content_block_start", "index": 1, "content_block": map[string]any{"type": "tool_use", "id": "toolu_9", "name": "get_weather", "input": map[string]any{}}})
			writeSSE(w, "content_block_delta", map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": `{"city":`}})
			writeSSE(w, "content_block_delta", map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": `"Rome"}`}})
			writeSSE(w, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 1})
		}
		stop := "end_turn"
		if len(req.Tools) > 0 {
			stop = "tool_use"
		}
		writeSSE(w, "message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop}, "usage": map[string]any{"output_tokens": 7}})
		writeSSE(w, "message_stop", map[string]any{"type": "message_stop"})
	}))
	t.Cleanup(f.Close)
	return f
}

func newFakeOpenAI(t *testing.T) *fakeUpstream {
	f := &fakeUpstream{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := f.record(r)
		if r.Header.Get("Authorization") != "Bearer "+testOpenAIKey {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"error":{"message":"Incorrect API key provided: %s","type":"invalid_request_error"}}`, r.Header.Get("Authorization"))
			return
		}
		var req struct {
			Model  string            `json:"model"`
			Stream bool              `json:"stream"`
			Tools  []json.RawMessage `json:"tools"`
			Opts   *struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		json.Unmarshal(body, &req)
		w.Header().Set("x-request-id", "req_oai_1")
		switch r.URL.Path {
		case "/v1/chat/completions":
			usage := map[string]any{"prompt_tokens": 50, "completion_tokens": 8, "total_tokens": 58, "prompt_tokens_details": map[string]any{"cached_tokens": 10}}
			if !req.Stream {
				msg := map[string]any{"role": "assistant", "content": "Hi from OpenAI"}
				finish := "stop"
				if len(req.Tools) > 0 {
					msg = map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "get_weather", "arguments": `{"city":"Oslo"}`}}}}
					finish = "tool_calls"
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"id": "chatcmpl-1", "object": "chat.completion", "model": req.Model,
					"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": finish}}, "usage": usage})
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			chunk := func(delta map[string]any, finish any) map[string]any {
				return map[string]any{"id": "c1", "object": "chat.completion.chunk", "model": req.Model, "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}}
			}
			writeSSE(w, "", chunk(map[string]any{"role": "assistant", "content": ""}, nil))
			writeSSE(w, "", chunk(map[string]any{"content": "Hi"}, nil))
			writeSSE(w, "", chunk(map[string]any{"content": " there"}, nil))
			finish := "stop"
			if len(req.Tools) > 0 {
				writeSSE(w, "", chunk(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "call_7", "type": "function", "function": map[string]any{"name": "get_weather", "arguments": `{"city":`}}}}, nil))
				writeSSE(w, "", chunk(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"arguments": `"Lima"}`}}}}, nil))
				finish = "tool_calls"
			}
			writeSSE(w, "", chunk(map[string]any{}, finish))
			if req.Opts != nil && req.Opts.IncludeUsage {
				writeSSE(w, "", map[string]any{"id": "c1", "object": "chat.completion.chunk", "model": req.Model, "choices": []any{}, "usage": usage})
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		case "/v1/responses":
			usage := map[string]any{"input_tokens": 30, "input_tokens_details": map[string]any{"cached_tokens": 5}, "output_tokens": 4, "output_tokens_details": map[string]any{"reasoning_tokens": 2}, "total_tokens": 34}
			resp := map[string]any{"id": "resp_1", "object": "response", "status": "completed", "model": req.Model,
				"output": []any{map[string]any{"type": "message", "id": "msg_1", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "resp text"}}}}, "usage": usage}
			if !req.Stream {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(resp)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			writeSSE(w, "response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "resp_1", "status": "in_progress"}})
			writeSSE(w, "response.output_text.delta", map[string]any{"type": "response.output_text.delta", "delta": "resp "})
			writeSSE(w, "response.output_text.delta", map[string]any{"type": "response.output_text.delta", "delta": "text"})
			writeSSE(w, "response.completed", map[string]any{"type": "response.completed", "response": resp})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// harness is a gateway wired to the fakes.
type harness struct {
	t         *testing.T
	anth, oai *fakeUpstream
	gw        *Server
	srv       *httptest.Server
	signer    *TokenSigner
	budgets   *MemoryBudgets
	sink      *JSONLSink
	logs      *bytes.Buffer
	records   []CallRecord
	recMu     sync.Mutex
}

func intp(v int64) *int64 { return &v }

func newHarness(t *testing.T, mut ...func(*Config)) *harness {
	t.Helper()
	h := &harness{t: t, anth: newFakeAnthropic(t), oai: newFakeOpenAI(t), logs: &bytes.Buffer{}}
	reg := &Registry{
		Providers: []Provider{
			{Key: "anthropic", KeyRef: "env://TEST_ANTHROPIC_KEY", BaseURL: h.anth.URL, DataRegion: "us"},
			{Key: "openai", KeyRef: "env://TEST_OPENAI_KEY", BaseURL: h.oai.URL + "/v1", DataRegion: "us"},
			{Key: "openrouter", KeyRef: "env://TEST_OPENAI_KEY", BaseURL: h.oai.URL + "/v1", DataRegion: "eu"},
		},
		Routes: []Route{
			{ID: "claude-opus-5-5", ModelID: "claude-opus-5-5", ProviderKey: "anthropic", Adapter: AdapterAnthropic,
				Weights:         &Weights{Tiers: []Tier{{Name: "standard", MaxInputTokens: nil, UncachedInput: 1, CacheWrite5m: 1.25, CacheWrite1h: 2, CacheRead: 0.1, Output: 5}}},
				MaxOutputTokens: 64000},
			{ID: "gfr-gpt", ModelID: "gpt-6.2-sol", ProviderKey: "openai", Adapter: AdapterOpenAIChat, Strips: []string{"cache_control", "top_k", "metadata"}},
			{ID: "gfr-resp", ModelID: "gpt-6.2-sol", ProviderKey: "openai", Adapter: AdapterOpenAIResponses},
			{ID: "gfr-agg", ModelID: "examplelab/coder-2026-10", ProviderKey: "openrouter", Adapter: AdapterAggregator,
				Upstream: Upstream{ProviderOrder: []string{"examplelab"}, DataPolicy: "zero_retention"}},
		},
	}
	signer, err := NewTokenSigner("k1", bytes.Repeat([]byte("k"), 32))
	if err != nil {
		t.Fatal(err)
	}
	h.signer = signer
	h.budgets = NewMemoryBudgets(
		Budget{ID: "job-1", Scope: "job", Limit: 1_000_000},
		Budget{ID: "proj-1", Scope: "project", Limit: Unlimited},
	)
	h.sink = NewJSONLSink(t.TempDir() + "/transcripts.jsonl")
	secrets := func(ctx context.Context, ref string) (string, error) {
		switch ref {
		case "env://TEST_ANTHROPIC_KEY":
			return testAnthropicKey, nil
		case "env://TEST_OPENAI_KEY":
			return testOpenAIKey, nil
		}
		return "", fmt.Errorf("no secret %s", ref)
	}
	cfg := Config{
		Registry: reg, Signer: signer, Budgets: h.budgets, Secrets: secrets, Transcripts: h.sink,
		Logger:       slog.New(slog.NewJSONHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		ServiceToken: "svc-secret",
		OnCall: func(r CallRecord) {
			h.recMu.Lock()
			h.records = append(h.records, r)
			h.recMu.Unlock()
		},
	}
	for _, m := range mut {
		m(&cfg)
	}
	gw, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.gw = gw
	h.srv = httptest.NewServer(gw.Handler())
	t.Cleanup(h.srv.Close)
	return h
}

func (h *harness) token(mut ...func(*RunClaims)) string {
	c := RunClaims{Team: "dev2", Project: "GF", Run: "run-1", Job: "job-1", Hire: "H-1", Role: "dev",
		Routes: []string{"claude-opus-5-5", "gfr-gpt", "gfr-resp", "gfr-agg"}, BudgetChain: []string{"job-1", "proj-1"},
		MaxOutputTokens: 64000, Priority: 1}
	for _, m := range mut {
		m(&c)
	}
	tok, _, err := h.signer.Mint(c, time.Hour)
	if err != nil {
		h.t.Fatal(err)
	}
	return tok
}

// post sends a raw request and returns status, headers and body.
func (h *harness) post(path, tok string, body string, hdr ...string) (int, http.Header, []byte) {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, b
}

func (h *harness) lastRecord() CallRecord {
	h.recMu.Lock()
	defer h.recMu.Unlock()
	if len(h.records) == 0 {
		return CallRecord{}
	}
	return h.records[len(h.records)-1]
}

func problemCode(t *testing.T, body []byte) string {
	t.Helper()
	var p struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("not problem JSON: %s", body)
	}
	return p.Code
}
