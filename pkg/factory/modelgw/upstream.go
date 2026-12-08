package modelgw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/llm/anthropic"
	"github.com/nuulab/goflow/pkg/llm/gemini"
	"github.com/nuulab/goflow/pkg/llm/openai"
)

// Endpoints the gateway serves (wire formats).
const (
	endpointMessages  = "messages"
	endpointChat      = "chat"
	endpointResponses = "responses"
)

// nativeAdapter reports whether an endpoint's wire format is the route's
// own, in which case the call passes through.
func nativeAdapter(endpoint, adapter string) bool {
	switch endpoint {
	case endpointMessages:
		return adapter == AdapterAnthropic
	case endpointChat:
		return adapter == AdapterOpenAIChat || adapter == AdapterAggregator
	case endpointResponses:
		return adapter == AdapterOpenAIResponses
	}
	return false
}

const (
	maxCapture      = 32 << 20 // per captured body in a transcript
	maxResponseBody = 64 << 20 // a non-streaming upstream response
)

// callState travels in the context of one call through pkg/gateway to the
// provider client, and carries the results back.
type callState struct {
	endpoint    string
	route       *Route
	baseURL     string
	passthrough bool
	body        []byte      // upstream body for a passthrough call
	header      http.Header // client headers forwarded on a passthrough call
	w           http.ResponseWriter
	respHeaders map[string]string // x-goflow-* headers for the client
	inject      map[string]any    // fields added to a translated Chat body (aggregator)

	upReq      limitedBuffer
	upResp     limitedBuffer
	clientResp limitedBuffer

	mu             sync.Mutex
	wroteHeader    bool
	status         int
	respBody       []byte
	upstreamReqID  string
	upstreamStatus int
	upstreamCT     string
	upstreamErr    []byte
	retryAfter     string
	usage          Usage
	usageSet       bool
	model          string
	streamErr      string
	cut            bool
}

type callKey struct{}

func withCall(ctx context.Context, cs *callState) context.Context {
	return context.WithValue(ctx, callKey{}, cs)
}

func callFrom(ctx context.Context) *callState {
	cs, _ := ctx.Value(callKey{}).(*callState)
	return cs
}

func (cs *callState) setUsage(u Usage, model string) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.usage, cs.usageSet = u, true
	if model != "" {
		cs.model = model
	}
}

// upstreamClient is the core.LLM that pkg/gateway's routed model calls for
// a registry provider. A passthrough call forwards the client's bytes to
// the provider with the gateway's key; a translated call delegates to the
// pkg/llm client of the route's adapter.
type upstreamClient struct {
	s        *Server
	provider string
	model    string
	key      string
}

var (
	_ core.ToolLLM      = (*upstreamClient)(nil)
	_ core.ToolStreamer = (*upstreamClient)(nil)
)

func (c *upstreamClient) delegate(ctx context.Context) core.ToolLLM {
	cs := callFrom(ctx)
	adapter, base := c.s.providerDefaults(c.provider)
	if cs != nil {
		adapter, base = cs.route.Adapter, cs.baseURL
	}
	switch adapter {
	case AdapterAnthropic:
		return anthropic.New(c.key, anthropic.WithModel(c.model), anthropic.WithBaseURL(strings.TrimSuffix(base, "/")+"/v1"))
	case AdapterGemini:
		return gemini.New(c.key, gemini.WithModel(c.model), gemini.WithBaseURL(base))
	}
	return openai.New(c.key, openai.WithModel(c.model), openai.WithBaseURL(base),
		openai.WithHTTPClient(&http.Client{Transport: &captureTransport{base: c.s.transport}}))
}

func (c *upstreamClient) Generate(ctx context.Context, prompt string, opts ...core.Option) (string, error) {
	return c.delegate(ctx).Generate(ctx, prompt, opts...)
}

func (c *upstreamClient) GenerateChat(ctx context.Context, m []core.Message, opts ...core.Option) (string, error) {
	return c.delegate(ctx).GenerateChat(ctx, m, opts...)
}

func (c *upstreamClient) Stream(ctx context.Context, prompt string, opts ...core.Option) (<-chan string, error) {
	return c.delegate(ctx).Stream(ctx, prompt, opts...)
}

func (c *upstreamClient) StreamChat(ctx context.Context, m []core.Message, opts ...core.Option) (<-chan string, error) {
	return c.delegate(ctx).StreamChat(ctx, m, opts...)
}

func (c *upstreamClient) GenerateWithTools(ctx context.Context, req core.ModelRequest) (*core.ModelResponse, error) {
	if cs := callFrom(ctx); cs != nil && cs.passthrough {
		return c.passthroughOnce(ctx, cs)
	}
	return c.delegate(ctx).GenerateWithTools(ctx, req)
}

func (c *upstreamClient) StreamWithTools(ctx context.Context, req core.ModelRequest) (<-chan core.ModelStreamEvent, error) {
	if cs := callFrom(ctx); cs != nil && cs.passthrough {
		return c.passthroughStream(ctx, cs)
	}
	d := c.delegate(ctx)
	if ts, ok := d.(core.ToolStreamer); ok {
		return ts.StreamWithTools(ctx, req)
	}
	return nil, fmt.Errorf("provider client cannot stream")
}

// upstreamURL is the provider endpoint for a passthrough call.
func upstreamURL(endpoint, base string) string {
	base = strings.TrimSuffix(base, "/")
	switch endpoint {
	case endpointMessages:
		return strings.TrimSuffix(base, "/v1") + "/v1/messages"
	case endpointResponses:
		return base + "/responses"
	}
	return base + "/chat/completions"
}

func (c *upstreamClient) newRequest(ctx context.Context, cs *callState) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL(cs.endpoint, cs.baseURL), bytes.NewReader(cs.body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if a := cs.header.Get("Accept"); a != "" {
		req.Header.Set("Accept", a)
	}
	switch cs.endpoint {
	case endpointMessages:
		req.Header.Set("x-api-key", c.key)
		v := cs.header.Get("anthropic-version")
		if v == "" {
			v = "2023-06-01"
		}
		req.Header.Set("anthropic-version", v)
		for _, b := range c.s.allowedBetas(cs.header.Values("anthropic-beta")) {
			req.Header.Add("anthropic-beta", b)
		}
	default:
		req.Header.Set("Authorization", "Bearer "+c.key)
		if k := cs.header.Get("Idempotency-Key"); k != "" {
			req.Header.Set("Idempotency-Key", k)
		}
	}
	_, _ = cs.upReq.Write(cs.body)
	return req, nil
}

// errUpstreamStatus marks an upstream that answered with an error status;
// the body is kept on the call state for the handler.
var errUpstreamStatus = errors.New("upstream error status")

func (c *upstreamClient) do(ctx context.Context, cs *callState) (*http.Response, error) {
	req, err := c.newRequest(ctx, cs)
	if err != nil {
		return nil, err
	}
	resp, err := c.s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	cs.mu.Lock()
	cs.upstreamStatus = resp.StatusCode
	cs.upstreamCT = resp.Header.Get("Content-Type")
	cs.upstreamReqID = firstNonEmpty(resp.Header.Get("request-id"), resp.Header.Get("x-request-id"))
	cs.retryAfter = resp.Header.Get("retry-after")
	cs.mu.Unlock()
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_, _ = cs.upResp.Write(body)
		cs.mu.Lock()
		cs.upstreamErr = body
		cs.mu.Unlock()
		return nil, fmt.Errorf("%w %d", errUpstreamStatus, resp.StatusCode)
	}
	return resp, nil
}

func (c *upstreamClient) passthroughOnce(ctx context.Context, cs *callState) (*core.ModelResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	resp, err := c.do(ctx, cs)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponseBody {
		return nil, fmt.Errorf("upstream response over %d bytes", maxResponseBody)
	}
	_, _ = cs.upResp.Write(body)
	u, model, text := bodyUsage(cs.route.Adapter, cs.route.UsageDialect, body)
	cs.setUsage(u, model)
	cs.mu.Lock()
	cs.status = resp.StatusCode
	cs.respBody = body
	cs.mu.Unlock()
	return &core.ModelResponse{Text: text, Usage: u.core(), Model: model, Provider: c.provider, FinishReason: "stop"}, nil
}

// passthroughStream relays the upstream's event stream to the client
// unbuffered, frame by frame, while a tee feeds the metering parser.
func (c *upstreamClient) passthroughStream(ctx context.Context, cs *callState) (<-chan core.ModelStreamEvent, error) {
	resp, err := c.do(ctx, cs)
	if err != nil {
		return nil, err
	}
	ch := make(chan core.ModelStreamEvent, 16)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		h := cs.w.Header()
		ct := resp.Header.Get("Content-Type")
		if ct == "" {
			ct = "text/event-stream"
		}
		h.Set("Content-Type", ct)
		h.Set("Cache-Control", "no-cache")
		if id := cs.upstreamReqID; id != "" {
			h.Set("x-upstream-request-id", id)
		}
		for k, v := range cs.respHeaders {
			h.Set(k, v)
		}
		cs.w.WriteHeader(resp.StatusCode)
		cs.mu.Lock()
		cs.wroteHeader, cs.status = true, resp.StatusCode
		cs.mu.Unlock()
		flusher, _ := cs.w.(http.Flusher)
		if flusher != nil {
			flusher.Flush()
		}

		meter := &streamMeter{adapter: cs.route.Adapter, dialect: cs.route.UsageDialect}
		parser := &sseParser{onEvent: func(event, data string) {
			before := meter.text.Len()
			meter.event(event, data)
			if d := meter.text.String()[before:]; d != "" {
				select {
				case ch <- core.ModelStreamEvent{TextDelta: d}:
				case <-ctx.Done():
				}
			}
		}}
		buf := make([]byte, 32<<10)
		var readErr error
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				if _, werr := cs.w.Write(chunk); werr != nil {
					readErr = werr
				} else if flusher != nil {
					flusher.Flush()
				}
				_, _ = cs.upResp.Write(chunk)
				_, _ = cs.clientResp.Write(chunk)
				parser.feed(chunk)
			}
			if readErr != nil {
				break
			}
			if err != nil {
				if err != io.EOF {
					readErr = err
				}
				break
			}
		}
		parser.close()
		u := meter.usage
		if readErr != nil || !meter.sawEnd {
			if u.Source == UsageReported {
				u.Source = UsagePartial
			}
			cs.mu.Lock()
			cs.cut = true
			cs.mu.Unlock()
		}
		if u.empty() && u.Source == "" {
			u.Source = UsageEstimate
		}
		cs.setUsage(u, meter.model)
		cs.mu.Lock()
		cs.streamErr = meter.errMsg
		cs.mu.Unlock()
		final := core.ModelStreamEvent{Response: &core.ModelResponse{Text: meter.text.String(), Usage: u.core(), Model: meter.model, Provider: c.provider, FinishReason: "stop"}}
		if readErr != nil {
			final = core.ModelStreamEvent{Err: readErr}
		}
		select {
		case ch <- final:
		case <-ctx.Done():
		}
	}()
	return ch, nil
}

// captureTransport records the upstream request and response of a
// translated OpenAI-shaped call for the transcript, adds route fields
// (aggregator pinning), and reads the upstream's own usage object so the
// cache classes are metered exactly.
type captureTransport struct {
	base http.RoundTripper
}

func (t *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cs := callFrom(req.Context())
	if cs == nil || req.Body == nil {
		return t.base.RoundTrip(req)
	}
	body, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return nil, err
	}
	if len(cs.inject) > 0 && strings.HasSuffix(req.URL.Path, "/chat/completions") {
		var m map[string]any
		if json.Unmarshal(body, &m) == nil {
			for k, v := range cs.inject {
				m[k] = v
			}
			if nb, err := json.Marshal(m); err == nil {
				body = nb
			}
		}
	}
	_, _ = cs.upReq.Write(body)
	req2 := req.Clone(req.Context())
	req2.Body = io.NopCloser(bytes.NewReader(body))
	req2.ContentLength = int64(len(body))
	resp, err := t.base.RoundTrip(req2)
	if err != nil {
		return nil, err
	}
	cs.mu.Lock()
	cs.upstreamStatus = resp.StatusCode
	cs.upstreamReqID = firstNonEmpty(resp.Header.Get("x-request-id"), resp.Header.Get("request-id"))
	cs.retryAfter = resp.Header.Get("retry-after")
	cs.mu.Unlock()
	stream := strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")
	tee := &meteredBody{rc: resp.Body, cs: cs, stream: stream && resp.StatusCode < 400, ok: resp.StatusCode < 400}
	if tee.stream {
		tee.meter = &streamMeter{adapter: AdapterOpenAIChat, dialect: cs.route.UsageDialect}
		tee.parser = &sseParser{onEvent: tee.meter.event}
	}
	resp.Body = tee
	return resp, nil
}

// meteredBody tees a translated upstream response into the transcript and
// the usage meter.
type meteredBody struct {
	rc     io.ReadCloser
	cs     *callState
	stream bool
	ok     bool
	meter  *streamMeter
	parser *sseParser
	buf    limitedBuffer
	done   bool
}

func (m *meteredBody) Read(p []byte) (int, error) {
	n, err := m.rc.Read(p)
	if n > 0 {
		_, _ = m.cs.upResp.Write(p[:n])
		if m.stream {
			m.parser.feed(p[:n])
		} else {
			if m.buf.max == 0 {
				m.buf.max = maxResponseBody
			}
			_, _ = m.buf.Write(p[:n])
		}
	}
	if err == io.EOF {
		m.finish()
	}
	return n, err
}

func (m *meteredBody) finish() {
	if m.done || !m.ok {
		return
	}
	m.done = true
	if m.stream {
		m.parser.close()
		if m.meter.usage.Source != "" {
			m.cs.setUsage(m.meter.usage, m.meter.model)
		}
		return
	}
	if u, model, _ := bodyUsage(AdapterOpenAIChat, m.cs.route.UsageDialect, m.buf.b); u.Source == UsageReported {
		m.cs.setUsage(u, model)
	}
}

func (m *meteredBody) Close() error {
	m.finish()
	return m.rc.Close()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
