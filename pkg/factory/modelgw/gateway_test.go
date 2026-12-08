package modelgw

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/llm/anthropic"
	"github.com/nuulab/goflow/pkg/llm/openai"
	"github.com/nuulab/goflow/pkg/trace"
)

// A request with unusual formatting and key order, to prove the bytes pass
// through unchanged.
const oddMessages = `{ "stream":false,"model" : "claude-opus-5-5",
  "max_tokens": 100, "messages":[{"role":"user","content":"hi é"}],"metadata":{"user_id":"u1"} }`

func TestAnthropicPassthroughByteForByte(t *testing.T) {
	h := newHarness(t)
	status, hdr, body := h.post("/v1/messages", h.token(), oddMessages, "anthropic-version", "2023-06-01", "anthropic-beta", "beta-a")
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	if string(body) != anthropicNonStream {
		t.Fatalf("response bytes changed:\n%s", body)
	}
	up := h.anth.last()
	if string(up.Body) != oddMessages {
		t.Fatalf("request bytes changed:\n%s", up.Body)
	}
	if up.Header.Get("x-api-key") != testAnthropicKey || up.Header.Get("anthropic-beta") != "beta-a" || up.Header.Get("Authorization") != "" {
		t.Fatalf("upstream headers %v", up.Header)
	}
	if hdr.Get("x-upstream-request-id") != "req_upstream_1" || hdr.Get("anthropic-organization-id") != "" || hdr.Get("x-goflow-request-id") == "" {
		t.Fatalf("response headers %v", hdr)
	}
	if hdr.Get("x-goflow-budget-remaining") == "" || hdr.Get("x-goflow-queue-ms") == "" {
		t.Fatalf("gateway headers missing: %v", hdr)
	}
	rec := h.lastRecord()
	want := Usage{InputTokens: 12, CacheWrite5m: 15, CacheWrite1h: 5, CacheRead: 100, OutputTokens: 7, Source: UsageReported}
	if rec.Usage != want || rec.Mode != "passthrough" || rec.Status != "ok" {
		t.Fatalf("record %+v", rec)
	}
	// 12×1 + 15×1.25 + 5×2 + 100×0.1 + 7×5 = 85.75 → 86
	if rec.WeightedTokens != 86 {
		t.Fatalf("weighted %d", rec.WeightedTokens)
	}
	b, _ := h.budgets.Get("job-1")
	if b.Used != 86 || b.Reserved != 0 {
		t.Fatalf("budget %+v", b)
	}

	// Streaming: the client receives exactly the upstream's bytes.
	streamBody := strings.Replace(oddMessages, `"stream":false`, `"stream":true`, 1)
	status, hdr, body = h.post("/v1/messages", h.token(), streamBody)
	if status != 200 || !strings.HasPrefix(hdr.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream status %d %v", status, hdr)
	}
	ts := readTranscripts(t, h.sink.Path)
	last := ts[len(ts)-1]
	if last.UpstreamResponse.Text != string(body) || last.Response.Text != string(body) {
		t.Fatalf("stream bytes differ from the upstream's")
	}
	if string(h.anth.last().Body) != streamBody {
		t.Fatal("stream request bytes changed")
	}
	if rec := h.lastRecord(); rec.Usage.OutputTokens != 7 || rec.Usage.CacheRead != 100 || !rec.Stream {
		t.Fatalf("stream record %+v", rec)
	}
}

func readTranscripts(t *testing.T, path string) []Transcript {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []Transcript
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var tr Transcript
		if err := json.Unmarshal(sc.Bytes(), &tr); err != nil {
			t.Fatal(err)
		}
		out = append(out, tr)
	}
	return out
}

var weatherTool = core.ToolSchema{Name: "get_weather", Description: "Weather for a city",
	Parameters: map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []string{"city"}}}

func TestAnthropicClientThroughGateway(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	tok := h.token()
	for _, route := range []string{"claude-opus-5-5", "gfr-gpt"} { // passthrough, then translated
		c := anthropic.New(tok, anthropic.WithBaseURL(h.srv.URL+"/v1"), anthropic.WithModel(route))
		res, err := c.GenerateWithTools(ctx, core.ModelRequest{Messages: []core.ChatMessage{{Role: core.RoleUser, Content: "hello"}}, Options: core.CallOptions{MaxTokens: 200}})
		if err != nil {
			t.Fatalf("%s generate: %v", route, err)
		}
		if res.Text == "" || res.Usage.OutputTokens == 0 {
			t.Fatalf("%s: %+v", route, res)
		}
		// Tool calling, non-streaming.
		res, err = c.GenerateWithTools(ctx, core.ModelRequest{Messages: []core.ChatMessage{{Role: core.RoleUser, Content: "weather?"}}, Tools: []core.ToolSchema{weatherTool}})
		if err != nil || len(res.ToolCalls) != 1 || res.ToolCalls[0].Name != "get_weather" {
			t.Fatalf("%s tools: %v %+v", route, err, res)
		}
		// Streaming with a tool call.
		events, err := c.StreamWithTools(ctx, core.ModelRequest{Messages: []core.ChatMessage{{Role: core.RoleUser, Content: "weather?"}}, Tools: []core.ToolSchema{weatherTool}})
		if err != nil {
			t.Fatalf("%s stream: %v", route, err)
		}
		var text strings.Builder
		var final *core.ModelResponse
		for ev := range events {
			if ev.Err != nil {
				t.Fatalf("%s stream event: %v", route, ev.Err)
			}
			text.WriteString(ev.TextDelta)
			if ev.Response != nil {
				final = ev.Response
			}
		}
		if final == nil || text.Len() == 0 || len(final.ToolCalls) != 1 || final.Usage.OutputTokens == 0 {
			t.Fatalf("%s stream result %q %+v", route, text.String(), final)
		}
		var args map[string]string
		json.Unmarshal(final.ToolCalls[0].Arguments, &args)
		if args["city"] == "" {
			t.Fatalf("%s tool args %s", route, final.ToolCalls[0].Arguments)
		}
	}
	// The translated route reached the OpenAI fake with the upstream model id.
	var up map[string]any
	json.Unmarshal(h.oai.last().Body, &up)
	if up["model"] != "gpt-6.2-sol" {
		t.Fatalf("upstream model %v", up["model"])
	}
}

func TestOpenAIClientThroughGateway(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	tok := h.token()
	for _, route := range []string{"gfr-gpt", "claude-opus-5-5", "gfr-agg"} { // passthrough, translated, aggregator
		c := openai.New(tok, openai.WithBaseURL(h.srv.URL+"/v1"), openai.WithModel(route))
		res, err := c.GenerateWithTools(ctx, core.ModelRequest{System: "be brief", Messages: []core.ChatMessage{{Role: core.RoleUser, Content: "hello"}}})
		if err != nil || res.Text == "" {
			t.Fatalf("%s generate: %v %+v", route, err, res)
		}
		res, err = c.GenerateWithTools(ctx, core.ModelRequest{Messages: []core.ChatMessage{{Role: core.RoleUser, Content: "weather?"}}, Tools: []core.ToolSchema{weatherTool}})
		if err != nil || len(res.ToolCalls) != 1 {
			t.Fatalf("%s tools: %v %+v", route, err, res)
		}
		events, err := c.StreamWithTools(ctx, core.ModelRequest{Messages: []core.ChatMessage{{Role: core.RoleUser, Content: "weather?"}}, Tools: []core.ToolSchema{weatherTool}})
		if err != nil {
			t.Fatalf("%s stream: %v", route, err)
		}
		var text strings.Builder
		var final *core.ModelResponse
		for ev := range events {
			if ev.Err != nil {
				t.Fatalf("%s: %v", route, ev.Err)
			}
			text.WriteString(ev.TextDelta)
			if ev.Response != nil {
				final = ev.Response
			}
		}
		if final == nil || text.Len() == 0 || len(final.ToolCalls) != 1 || final.Usage.TotalTokens == 0 {
			t.Fatalf("%s stream: %q %+v", route, text.String(), final)
		}
		rec := h.lastRecord()
		if rec.Route != route || rec.Usage.Source != UsageReported {
			t.Fatalf("%s record %+v", route, rec)
		}
		if route == "gfr-gpt" && (rec.Usage.CacheRead != 10 || rec.Usage.InputTokens != 40) {
			t.Fatalf("chat usage not normalised: %+v", rec.Usage)
		}
	}
	// The aggregator route pinned its upstream and asked for usage.
	var up map[string]any
	json.Unmarshal(h.oai.last().Body, &up)
	prov, _ := up["provider"].(map[string]any)
	if up["model"] != "examplelab/coder-2026-10" || prov["allow_fallbacks"] != false || prov["data_collection"] != "deny" {
		t.Fatalf("aggregator body %s", h.oai.last().Body)
	}
}

func TestResponsesEndpoint(t *testing.T) {
	h := newHarness(t)
	tok := h.token()
	// Passthrough to an openai_responses route: model rewritten, store forced false.
	status, _, body := h.post("/v1/responses", tok, `{"model":"gfr-resp","input":"hi","max_output_tokens":100}`)
	if status != 200 || !strings.Contains(string(body), "resp text") {
		t.Fatalf("passthrough %d %s", status, body)
	}
	var up map[string]any
	json.Unmarshal(h.oai.last().Body, &up)
	if up["model"] != "gpt-6.2-sol" || up["store"] != false {
		t.Fatalf("upstream body %s", h.oai.last().Body)
	}
	if rec := h.lastRecord(); rec.Usage.CacheRead != 5 || rec.Usage.InputTokens != 25 || rec.Usage.ReasoningTokens != 2 {
		t.Fatalf("responses usage %+v", rec.Usage)
	}
	if status, _, body = h.post("/openai/v1/responses", tok, `{"model":"gfr-resp","input":"hi","max_output_tokens":100,"stream":true}`); status != 200 || !strings.Contains(string(body), "response.completed") {
		t.Fatalf("stream passthrough %d %s", status, body)
	}

	// Translated: Responses request to an Anthropic route.
	req := `{"model":"claude-opus-5-5","instructions":"be nice","input":[{"role":"user","content":[{"type":"input_text","text":"hello"}]}],"max_output_tokens":50,"tools":[{"type":"function","name":"get_weather","parameters":{"type":"object"}}]}`
	status, _, body = h.post("/v1/responses", tok, req)
	if status != 200 {
		t.Fatalf("translated %d %s", status, body)
	}
	var resp struct {
		Object string `json:"object"`
		Status string `json:"status"`
		Output []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"output"`
		Usage struct {
			InputTokens int `json:"input_tokens"`
		} `json:"usage"`
	}
	json.Unmarshal(body, &resp)
	if resp.Object != "response" || len(resp.Output) != 2 || resp.Output[1].Type != "function_call" || resp.Output[1].Name != "get_weather" || resp.Usage.InputTokens == 0 {
		t.Fatalf("translated response %s", body)
	}
	var sentUp map[string]any
	json.Unmarshal(h.anth.last().Body, &sentUp)
	if sentUp["system"] != "be nice" {
		t.Fatalf("instructions not mapped: %s", h.anth.last().Body)
	}
	status, _, body = h.post("/v1/responses", tok, strings.Replace(req, `"max_output_tokens":50`, `"max_output_tokens":50,"stream":true`, 1))
	if status != 200 || !strings.Contains(string(body), "event: response.output_text.delta") || !strings.Contains(string(body), "event: response.completed") ||
		!strings.Contains(string(body), "response.function_call_arguments.done") {
		t.Fatalf("translated stream %d %s", status, body)
	}
}

func TestChatPassthroughKeepsBytesAndAddsUsage(t *testing.T) {
	h := newHarness(t)
	body := `{"model":"gfr-gpt","messages":[{"role":"user","content":"hi"}],"stream":true}`
	status, _, out := h.post("/v1/chat/completions", h.token(), body)
	if status != 200 || !strings.Contains(string(out), "[DONE]") {
		t.Fatalf("%d %s", status, out)
	}
	var up map[string]any
	json.Unmarshal(h.oai.last().Body, &up)
	so, _ := up["stream_options"].(map[string]any)
	if up["model"] != "gpt-6.2-sol" || so["include_usage"] != true {
		t.Fatalf("upstream body %s", h.oai.last().Body)
	}
	if rec := h.lastRecord(); rec.Usage.OutputTokens != 8 || rec.Usage.Source != UsageReported {
		t.Fatalf("usage %+v", rec.Usage)
	}
}

func TestCredentialChecks(t *testing.T) {
	h := newHarness(t)
	msg := `{"model":"claude-opus-5-5","max_tokens":10,"messages":[{"role":"user","content":"x"}]}`
	cases := []struct {
		name, tok string
		hdr       []string
		status    int
		code      string
	}{
		{"missing", "", nil, 401, "run_token_missing"},
		{"personal access token", "gfp_abcdefghijklmnop", nil, 401, "personal_access_token_refused"},
		{"goflow pat", "gf_pat_abcdefghijklmnop", nil, 401, "personal_access_token_refused"},
		{"provider key", "sk-ant-api03-realkey", nil, 400, "key_header_not_allowed"},
		{"provider key in x-api-key", "", []string{"x-api-key", "sk-proj-abc"}, 400, "key_header_not_allowed"},
		{"org header", h.token(), []string{"OpenAI-Organization", "org-1"}, 400, "key_header_not_allowed"},
		{"garbage", "gfrt_k1.e30.AAAA", nil, 401, "run_token_invalid"},
		{"unknown kid", "gfrt_k9.e30.AAAA", nil, 401, "run_token_invalid"},
		{"no model scope", h.token(func(c *RunClaims) { c.Scope = []string{"mcp"} }), nil, 403, "scope_not_allowed"},
		{"route not on token", h.token(func(c *RunClaims) { c.Routes = []string{"gfr-gpt"} }), nil, 400, "model_not_allowed"},
	}
	for _, c := range cases {
		status, hdr, body := h.post("/v1/messages", c.tok, msg, c.hdr...)
		if status != c.status || problemCode(t, body) != c.code {
			t.Errorf("%s: %d %s", c.name, status, body)
		}
		if c.status != 0 && !strings.HasPrefix(hdr.Get("Content-Type"), "application/problem+json") {
			t.Errorf("%s: content type %s", c.name, hdr.Get("Content-Type"))
		}
	}
	// A tampered payload fails the MAC.
	tok := h.token()
	parts := strings.Split(tok, ".")
	parts[1] = parts[1][:len(parts[1])-2] + "AA"
	if status, _, body := h.post("/v1/messages", strings.Join(parts, "."), msg); status != 401 || problemCode(t, body) != "run_token_invalid" {
		t.Fatalf("tampered: %d %s", status, body)
	}
	// Expired.
	h.signer.Now = func() time.Time { return time.Now().Add(-5 * time.Hour) }
	old := h.token()
	h.signer.Now = time.Now
	if status, _, body := h.post("/v1/messages", old, msg); status != 401 || problemCode(t, body) != "run_token_expired" {
		t.Fatalf("expired: %d %s", status, body)
	}
	// The Anthropic SDK's x-api-key header carries a run token too.
	if status, _, body := h.post("/v1/messages", "", msg, "x-api-key", h.token()); status != 200 {
		t.Fatalf("x-api-key run token: %d %s", status, body)
	}
	// Revocation.
	tok = h.token()
	claims, _ := h.signer.Verify(tok)
	h.gw.Revoke(claims.ID)
	if status, _, body := h.post("/v1/messages", tok, msg); status != 401 || problemCode(t, body) != "run_token_revoked" {
		t.Fatalf("revoked: %d %s", status, body)
	}
	// Team pause, through the internal route.
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/internal/v1/teams/dev2/pause", nil)
	req.Header.Set("Authorization", "Service svc-secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("pause: %v %d", err, resp.StatusCode)
	}
	status, hdr, body := h.post("/v1/messages", h.token(), msg)
	if status != 503 || problemCode(t, body) != "team_paused" || hdr.Get("Retry-After") != "30" {
		t.Fatalf("paused: %d %s", status, body)
	}
	h.gw.PauseTeam("dev2", false)
	// Internal routes need the service credential.
	req, _ = http.NewRequest(http.MethodGet, h.srv.URL+"/internal/v1/status", nil)
	req.Header.Set("Authorization", "Bearer "+h.token())
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 401 {
		t.Fatalf("internal without service token: %d", resp.StatusCode)
	}
}

func TestProjectPolicy(t *testing.T) {
	h := newHarness(t, func(c *Config) {
		c.Policies = map[string]ModelPolicy{"GF": {AllowedProviders: []string{"anthropic", "openai"}, AllowedRegions: []string{"us"}}}
	})
	if status, _, body := h.post("/v1/chat/completions", h.token(), `{"model":"gfr-agg","messages":[{"role":"user","content":"x"}]}`); status != 403 || problemCode(t, body) != "provider_not_allowed" {
		t.Fatalf("outside policy: %d %s", status, body)
	}
	if status, _, body := h.post("/v1/messages", h.token(func(c *RunClaims) { c.Project = "OTHER" }), `{"model":"claude-opus-5-5","max_tokens":5,"messages":[]}`); status != 403 || problemCode(t, body) != "provider_not_allowed" {
		t.Fatalf("project without policy: %d %s", status, body)
	}
}

func TestRequestPolicy(t *testing.T) {
	h := newHarness(t)
	tok := h.token(func(c *RunClaims) { c.MaxOutputTokens = 1000 })
	cases := []struct {
		path, body, rule string
	}{
		{"/v1/messages", `{"model":"claude-opus-5-5","max_tokens":5000,"messages":[]}`, "output_cap"},
		{"/v1/messages", `{"model":"claude-opus-5-5","max_tokens":5,"messages":[],"tools":[{"type":"web_search_20250305","name":"web_search"}]}`, "server_tool"},
		{"/v1/messages", `{"model":"claude-opus-5-5","max_tokens":5,"messages":[],"mcp_servers":[{"url":"https://x"}]}`, "remote_connector"},
		{"/v1/responses", `{"model":"gfr-resp","input":"x","max_output_tokens":5,"store":true}`, "storage"},
		{"/v1/responses", `{"model":"gfr-resp","input":"x"}`, "output_cap"},
		{"/v1/responses", `{"model":"gfr-resp","input":"x","max_output_tokens":5,"tools":[{"type":"web_search"}]}`, "server_tool"},
		{"/v1/chat/completions", `{"model":"gfr-gpt","messages":[],"tools":[{"type":"code_interpreter"}]}`, "server_tool"},
		// Translated routes refuse what they cannot carry.
		{"/v1/messages", `{"model":"gfr-gpt","max_tokens":5,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}}]}]}`, "unsupported_feature"},
		{"/v1/chat/completions", `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"x"}],"logprobs":true}`, "unsupported_feature"},
		{"/v1/messages", `{"model":"claude-opus-5-5","max_tokens":5,"messages":[],"background":true}`, "remote_connector"},
	}
	for _, c := range cases {
		status, _, body := h.post(c.path, tok, c.body)
		var p struct {
			Code   string            `json:"code"`
			GoFlow map[string]string `json:"goflow"`
		}
		json.Unmarshal(body, &p)
		if status != 400 || p.Code != "request_not_allowed" || p.GoFlow["rule"] != c.rule {
			t.Errorf("%s %s: %d %s", c.path, c.rule, status, body)
		}
	}
	// A translated route strips what its registry entry lists.
	status, _, body := h.post("/v1/messages", tok, `{"model":"gfr-gpt","max_tokens":5,"top_k":3,"metadata":{"user_id":"u"},"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":"x"}]}`)
	if status != 200 {
		t.Fatalf("strips: %d %s", status, body)
	}
	if rec := h.lastRecord(); len(rec.Strips) != 3 {
		t.Fatalf("strips recorded %v", rec.Strips)
	}
	// Body size.
	small := newHarness(t, func(c *Config) { c.MaxBodyBytes = 50 })
	if status, _, body := small.post("/v1/messages", small.token(), strings.Repeat(" ", 100)+"{}"); status != 413 || problemCode(t, body) != "body_too_large" {
		t.Fatalf("body size: %d %s", status, body)
	}
}

func TestBudgetExhausted(t *testing.T) {
	h := newHarness(t)
	h.budgets.Set(Budget{ID: "job-1", Scope: "job", Limit: 500})
	msg := `{"model":"claude-opus-5-5","max_tokens":100,"messages":[{"role":"user","content":"x"}]}`
	// Reservation: ceil(len/3)×2 (highest input weight) + 100×5 = over 500.
	status, hdr, body := h.post("/v1/messages", h.token(), msg)
	if status != 403 || hdr.Get("x-goflow-error") != "budget_exhausted" || !strings.HasPrefix(hdr.Get("Content-Type"), "application/problem+json") {
		t.Fatalf("status %d %v %s", status, hdr, body)
	}
	var p struct {
		Type  string `json:"type"`
		Code  string `json:"code"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
		GoFlow map[string]any `json:"goflow"`
	}
	json.Unmarshal(body, &p)
	if p.Type != "error" || p.Code != "budget_exhausted" || p.Error.Type != "budget_exhausted" || p.GoFlow["scope"] != "job" || p.GoFlow["budget_id"] != "job-1" {
		t.Fatalf("problem %s", body)
	}
	if h.anth.count() != 0 {
		t.Fatal("a refused call reached the provider")
	}
	if b, _ := h.budgets.Get("job-1"); b.Reserved != 0 {
		t.Fatalf("reservation leaked: %+v", b)
	}
	// The OpenAI envelope carries the same code.
	status, _, body = h.post("/v1/chat/completions", h.token(), `{"model":"claude-opus-5-5","max_tokens":100,"messages":[{"role":"user","content":"x"}]}`)
	var o struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	json.Unmarshal(body, &o)
	if status != 403 || o.Error.Code != "budget_exhausted" {
		t.Fatalf("openai envelope %d %s", status, body)
	}
	// Every budget of the chain counts: a roomy job budget under a spent project budget.
	h.budgets.Set(Budget{ID: "job-1", Scope: "job", Limit: Unlimited})
	h.budgets.Set(Budget{ID: "proj-1", Scope: "project", Limit: 10, Used: 10})
	if status, _, body := h.post("/v1/messages", h.token(), msg); status != 403 || !strings.Contains(string(body), `"scope":"project"`) {
		t.Fatalf("project budget: %d %s", status, body)
	}
	// A failed upstream call is not charged.
	h.budgets.Set(Budget{ID: "proj-1", Scope: "project", Limit: Unlimited})
	h.budgets.Set(Budget{ID: "job-1", Scope: "job", Limit: 100000})
	h.anth.status, h.anth.errMsg = 400, "bad thing"
	status, _, body = h.post("/v1/messages", h.token(), msg)
	if status != 400 || !strings.Contains(string(body), "bad thing") {
		t.Fatalf("upstream 400 should pass through: %d %s", status, body)
	}
	if b, _ := h.budgets.Get("job-1"); b.Used != 0 || b.Reserved != 0 {
		t.Fatalf("failed call charged: %+v", b)
	}
}

func TestRevocationCutsStream(t *testing.T) {
	h := newHarness(t)
	h.anth.delay = 100 * time.Millisecond
	tok := h.token()
	claims, _ := h.signer.Verify(tok)
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/v1/messages", strings.NewReader(`{"model":"claude-opus-5-5","max_tokens":10,"stream":true,"messages":[{"role":"user","content":"x"}]}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	h.gw.Revoke(claims.ID)
	start := time.Now()
	rest, _ := readAllTimeout(r, 3*time.Second)
	if time.Since(start) > 2*time.Second {
		t.Fatal("the stream was not cut")
	}
	if strings.Contains(rest, "message_stop") {
		t.Fatal("a revoked stream ran to the end")
	}
	time.Sleep(50 * time.Millisecond)
	if rec := h.lastRecord(); rec.Status != "revoked" || rec.Usage.Source != UsagePartial {
		t.Fatalf("record %+v", rec)
	}
}

func readAllTimeout(r *bufio.Reader, d time.Duration) (string, error) {
	done := make(chan struct{})
	var b strings.Builder
	var err error
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, e := r.Read(buf)
			b.Write(buf[:n])
			if e != nil {
				err = e
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(d):
	}
	return b.String(), err
}

func TestKeysNeverLeak(t *testing.T) {
	h := newHarness(t)
	tok := h.token()
	msg := `{"model":"claude-opus-5-5","max_tokens":10,"messages":[{"role":"user","content":"x"}]}`
	var outputs []string
	collect := func(status int, hdr http.Header, body []byte) {
		outputs = append(outputs, string(body))
		for k, v := range hdr {
			outputs = append(outputs, k+": "+strings.Join(v, ","))
		}
	}
	collect(h.post("/v1/messages", tok, msg))
	collect(h.post("/v1/chat/completions", tok, `{"model":"gfr-gpt","messages":[{"role":"user","content":"x"}]}`))
	// An upstream that echoes the key in an error body (a 4xx passed through).
	h.anth.status, h.anth.errMsg = 422, "your key "+testAnthropicKey+" is odd"
	collect(h.post("/v1/messages", tok, msg))
	collect(h.post("/v1/chat/completions", tok, `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"x"}]}`))
	h.anth.status = 0
	// A wrong key at the provider: 401 upstream becomes a 502 without the body.
	h.gw.mu.Lock()
	h.gw.keys["anthropic"] = keyInfo{key: testAnthropicKey}
	h.gw.mu.Unlock()
	req, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/internal/v1/status", nil)
	req.Header.Set("Authorization", "Service svc-secret")
	resp, _ := http.DefaultClient.Do(req)
	var st strings.Builder
	bufio.NewReader(resp.Body).WriteTo(&st)
	resp.Body.Close()
	outputs = append(outputs, st.String())
	if !strings.Contains(st.String(), "fingerprint") {
		t.Fatalf("status: %s", st.String())
	}
	transcripts, _ := os.ReadFile(h.sink.Path)
	outputs = append(outputs, string(transcripts), h.logs.String())
	for _, out := range outputs {
		for _, key := range []string{testAnthropicKey, testOpenAIKey} {
			if strings.Contains(out, key) {
				t.Fatalf("key leaked: %.300s", out)
			}
		}
	}
	if !strings.Contains(string(transcripts), "[redacted]") {
		t.Fatal("the echoed key was not redacted in the transcript")
	}
}

func TestUpstreamAuthFailureIsHidden(t *testing.T) {
	h := newHarness(t, func(c *Config) {
		c.Secrets = func(ctx context.Context, ref string) (string, error) { return "sk-wrong-key-abcdefgh", nil }
	})
	status, _, body := h.post("/v1/messages", h.token(), `{"model":"claude-opus-5-5","max_tokens":10,"messages":[{"role":"user","content":"x"}]}`)
	if status != 502 || problemCode(t, body) != "upstream_auth_failed" || strings.Contains(string(body), "sk-wrong") {
		t.Fatalf("%d %s", status, body)
	}
	status, _, body = h.post("/v1/messages", h.token(), `{"model":"gfr-gpt","max_tokens":10,"messages":[{"role":"user","content":"x"}]}`)
	if status != 502 || problemCode(t, body) != "upstream_auth_failed" || strings.Contains(string(body), "sk-wrong") {
		t.Fatalf("translated: %d %s", status, body)
	}
}

func TestTraceSpans(t *testing.T) {
	store := trace.NewMemoryStore(10)
	h := newHarness(t, func(c *Config) { c.Tracer = store })
	if status, _, body := h.post("/v1/messages", h.token(), `{"model":"claude-opus-5-5","max_tokens":10,"messages":[{"role":"user","content":"x"}]}`); status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	sums := store.Search(trace.Query{})
	if len(sums) == 0 {
		t.Fatal("no trace")
	}
	spans, _ := store.Trace(sums[0].TraceID)
	var llm, httpSpan bool
	for _, s := range spans {
		if s.Kind == trace.KindLLM && s.Attrs[trace.AttrProvider] == "anthropic" {
			llm = true
		}
		if s.Kind == trace.KindHTTP && s.Attrs["route"] == "claude-opus-5-5" {
			httpSpan = true
		}
	}
	if !llm || !httpSpan {
		t.Fatalf("spans %+v", spans)
	}
}

func TestModelsAndCountTokens(t *testing.T) {
	h := newHarness(t)
	req, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+h.token(func(c *RunClaims) { c.Routes = []string{"claude-opus-5-5"} }))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	json.NewDecoder(resp.Body).Decode(&m)
	resp.Body.Close()
	if len(m.Data) != 1 || m.Data[0].ID != "claude-opus-5-5" {
		t.Fatalf("models %+v", m)
	}
	status, hdr, body := h.post("/v1/messages/count_tokens", h.token(), `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hello world"}]}`)
	if status != 200 || hdr.Get("x-goflow-estimate") != "true" || !strings.Contains(string(body), "input_tokens") {
		t.Fatalf("count tokens %d %s", status, body)
	}
}

func TestTranslatedCallGetsTheReservedOutputCap(t *testing.T) {
	h := newHarness(t)
	status, _, body := h.post("/v1/chat/completions", h.token(func(c *RunClaims) { c.MaxOutputTokens = 3000 }), `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"x"}]}`)
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	var up map[string]any
	json.Unmarshal(h.anth.last().Body, &up)
	if up["max_tokens"] != float64(3000) {
		t.Fatalf("upstream max_tokens %v", up["max_tokens"])
	}
	if rec := h.lastRecord(); rec.ReservedTokens <= 0 {
		t.Fatalf("record %+v", rec)
	}
	if defaultOutputCap(0, 0, 0) != 4096 || defaultOutputCap(0, 64000, 0) != 4096 || defaultOutputCap(8000, 0, 2000) != 2000 {
		t.Fatal("defaultOutputCap")
	}
}
