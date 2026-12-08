package modelgw

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/core"
)

// apiError is a gateway answer other than the upstream's own: a refused
// credential or request, a spent budget, a queue timeout, an upstream
// failure. It is rendered in the caller's wire format as problem+json.
type apiError struct {
	Status     int
	Code       string // problem code: budget_exhausted, model_not_allowed, ...
	Type       string // provider-style error type
	Rule       string // request_not_allowed rule
	Msg        string
	RetryAfter int
	Extra      map[string]any
}

func (e *apiError) Error() string { return e.Code + ": " + e.Msg }

func newAPIError(status int, code, format string, a ...any) *apiError {
	return &apiError{Status: status, Code: code, Msg: fmt.Sprintf(format, a...)}
}

func notAllowed(rule, format string, a ...any) *apiError {
	return &apiError{Status: http.StatusBadRequest, Code: "request_not_allowed", Rule: rule, Msg: fmt.Sprintf(format, a...)}
}

func unsupportedFeature(format string, a ...any) *apiError {
	return notAllowed("unsupported_feature", format, a...)
}

// ---------- Anthropic Messages → core ----------

type anthropicBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// anthropicKnown are the request fields the translation maps or reads.
var anthropicKnown = map[string]bool{
	"model": true, "messages": true, "system": true, "max_tokens": true, "temperature": true,
	"top_p": true, "stop_sequences": true, "stream": true, "tools": true, "tool_choice": true,
}

// anthropicStrippable may be dropped on a translated route when the route
// lists them in strips (each drop is recorded on the call).
var anthropicStrippable = map[string]string{
	"top_k": "top_k", "metadata": "metadata", "thinking": "thinking", "service_tier": "service_tier",
	"context_management": "betas", "output_config": "betas",
}

// anthropicToCore translates a Messages request for a translated route.
// Anything the route cannot carry is refused; the route's strips are
// dropped and returned.
func anthropicToCore(body []byte, strips map[string]bool) (core.ModelRequest, []string, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return core.ModelRequest{}, nil, newAPIError(http.StatusBadRequest, "invalid_request", "body is not a JSON object")
	}
	var dropped []string
	drop := func(name string) { dropped = appendOnce(dropped, name) }
	for k := range top {
		if anthropicKnown[k] {
			continue
		}
		if s, ok := anthropicStrippable[k]; ok && (strips[s] || strips[k]) {
			drop(k)
			continue
		}
		return core.ModelRequest{}, nil, unsupportedFeature("field %q has no mapping on this route", k)
	}
	var req core.ModelRequest
	var p struct {
		MaxTokens     int             `json:"max_tokens"`
		Temperature   *float64        `json:"temperature"`
		TopP          *float64        `json:"top_p"`
		StopSequences []string        `json:"stop_sequences"`
		System        json.RawMessage `json:"system"`
		Messages      []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Type        string          `json:"type"`
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools"`
		ToolChoice *struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"tool_choice"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return req, nil, newAPIError(http.StatusBadRequest, "invalid_request", "invalid Messages request: %v", err)
	}
	req.Options.MaxTokens = p.MaxTokens
	if p.Temperature != nil {
		req.Options.Temperature = *p.Temperature
	}
	if p.TopP != nil {
		req.Options.TopP = *p.TopP
	}
	req.Options.StopSequences = p.StopSequences

	sys, err := anthropicText(p.System, strips, drop)
	if err != nil {
		return req, nil, err
	}
	req.System = sys

	for _, m := range p.Messages {
		var blocks []anthropicBlock
		if len(m.Content) > 0 && m.Content[0] == '"' {
			var s string
			_ = json.Unmarshal(m.Content, &s)
			blocks = []anthropicBlock{{Type: "text", Text: s}}
		} else if err := json.Unmarshal(m.Content, &blocks); err != nil {
			return req, nil, newAPIError(http.StatusBadRequest, "invalid_request", "message content must be a string or an array of blocks")
		}
		if err := checkBlocksCache(m.Content, strips, drop); err != nil {
			return req, nil, err
		}
		switch m.Role {
		case "user":
			var text strings.Builder
			for _, b := range blocks {
				switch b.Type {
				case "text":
					text.WriteString(b.Text)
				case "tool_result":
					out, err := anthropicText(b.Content, strips, drop)
					if err != nil {
						return req, nil, err
					}
					if b.IsError && !strings.HasPrefix(out, "Error:") {
						out = "Error: " + out
					}
					req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleTool, ToolCallID: b.ToolUseID, Content: out})
				default:
					return req, nil, unsupportedFeature("content block %q is not supported on this route", b.Type)
				}
			}
			if text.Len() > 0 {
				req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleUser, Content: text.String()})
			}
		case "assistant":
			msg := core.ChatMessage{Role: core.RoleAssistant}
			for _, b := range blocks {
				switch b.Type {
				case "text":
					msg.Content += b.Text
				case "tool_use":
					args := b.Input
					if len(args) == 0 {
						args = json.RawMessage(`{}`)
					}
					msg.ToolCalls = append(msg.ToolCalls, core.ToolCall{ID: b.ID, Name: b.Name, Arguments: args})
				case "thinking", "redacted_thinking":
					// Only an Anthropic route produces these; a translated
					// route cannot replay them.
					drop("thinking_blocks")
				default:
					return req, nil, unsupportedFeature("content block %q is not supported on this route", b.Type)
				}
			}
			req.Messages = append(req.Messages, msg)
		default:
			return req, nil, newAPIError(http.StatusBadRequest, "invalid_request", "unknown message role %q", m.Role)
		}
	}
	for _, t := range p.Tools {
		if t.Type != "" && t.Type != "custom" {
			return req, nil, notAllowed("server_tool", "server tool %q is not allowed", t.Type)
		}
		var schema any
		if len(t.InputSchema) > 0 {
			_ = json.Unmarshal(t.InputSchema, &schema)
		}
		req.Tools = append(req.Tools, core.ToolSchema{Name: t.Name, Description: t.Description, Parameters: schema})
	}
	if tc := p.ToolChoice; tc != nil {
		switch tc.Type {
		case "auto":
			req.ToolChoice = &core.ToolChoice{Type: core.ToolChoiceAuto}
		case "any":
			req.ToolChoice = &core.ToolChoice{Type: core.ToolChoiceRequired}
		case "none":
			req.ToolChoice = &core.ToolChoice{Type: core.ToolChoiceNone}
		case "tool":
			req.ToolChoice = &core.ToolChoice{Type: core.ToolChoiceSpecific, ToolName: tc.Name}
		}
	}
	return req, dropped, nil
}

// anthropicText reads a string or an array of text blocks.
func anthropicText(raw json.RawMessage, strips map[string]bool, drop func(string)) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s, nil
	}
	var blocks []anthropicBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return "", newAPIError(http.StatusBadRequest, "invalid_request", "expected text or text blocks")
	}
	if err := checkBlocksCache(raw, strips, drop); err != nil {
		return "", err
	}
	var parts []string
	for _, b := range blocks {
		if b.Type != "text" {
			return "", unsupportedFeature("content block %q is not supported on this route", b.Type)
		}
		parts = append(parts, b.Text)
	}
	return strings.Join(parts, "\n\n"), nil
}

// checkBlocksCache refuses cache_control unless the route strips it.
func checkBlocksCache(raw json.RawMessage, strips map[string]bool, drop func(string)) error {
	if !bytes.Contains(raw, []byte(`"cache_control"`)) {
		return nil
	}
	if strips["cache_control"] {
		drop("cache_control")
		return nil
	}
	return unsupportedFeature("cache_control has no mapping on this route (add cache_control to the route's strips)")
}

func appendOnce(list []string, s string) []string {
	for _, v := range list {
		if v == s {
			return list
		}
	}
	return append(list, s)
}

// ---------- core → Anthropic Messages ----------

// anthropicStopReason maps a finish reason from any provider.
func anthropicStopReason(finish string, toolCalls int) string {
	switch finish {
	case "end_turn", "max_tokens", "stop_sequence", "tool_use", "pause_turn", "refusal":
		return finish
	case "length", "MAX_TOKENS":
		return "max_tokens"
	case "tool_calls", "function_call":
		return "tool_use"
	case "content_filter", "SAFETY":
		return "refusal"
	}
	if toolCalls > 0 {
		return "tool_use"
	}
	return "end_turn"
}

func anthropicContent(res *core.ModelResponse) []map[string]any {
	content := []map[string]any{}
	if res.Text != "" {
		content = append(content, map[string]any{"type": "text", "text": res.Text})
	}
	for _, tc := range res.ToolCalls {
		content = append(content, map[string]any{"type": "tool_use", "id": toolID(tc.ID, "toolu_"), "name": tc.Name, "input": rawArgs(tc.Arguments)})
	}
	return content
}

func rawArgs(a json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(a)) == 0 || !json.Valid(a) {
		return json.RawMessage(`{}`)
	}
	return a
}

func toolID(id, prefix string) string {
	if id != "" {
		return id
	}
	return prefix + randomID(12)
}

func coreToAnthropic(res *core.ModelResponse, model string, u Usage) []byte {
	out := map[string]any{
		"id":            "msg_gf" + randomID(12),
		"type":          "message",
		"role":          "assistant",
		"model":         model,
		"content":       anthropicContent(res),
		"stop_reason":   anthropicStopReason(res.FinishReason, len(res.ToolCalls)),
		"stop_sequence": nil,
		"usage":         map[string]any{"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens, "cache_read_input_tokens": u.CacheRead, "cache_creation_input_tokens": u.CacheWrite5m + u.CacheWrite1h},
	}
	b, _ := json.Marshal(out)
	return b
}

// sseWriter writes server-sent events and flushes each one.
type sseWriter struct {
	w       http.ResponseWriter
	f       http.Flusher
	capture *limitedBuffer
	started bool
}

func newSSEWriter(w http.ResponseWriter, capture *limitedBuffer) *sseWriter {
	f, _ := w.(http.Flusher)
	return &sseWriter{w: w, f: f, capture: capture}
}

func (s *sseWriter) start() {
	if s.started {
		return
	}
	s.started = true
	h := s.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	s.w.WriteHeader(http.StatusOK)
}

func (s *sseWriter) send(event string, v any) {
	s.start()
	data, _ := json.Marshal(v)
	var b bytes.Buffer
	if event != "" {
		b.WriteString("event: " + event + "\n")
	}
	b.WriteString("data: ")
	b.Write(data)
	b.WriteString("\n\n")
	s.raw(b.Bytes())
}

func (s *sseWriter) raw(b []byte) {
	s.start()
	_, _ = s.w.Write(b)
	if s.capture != nil {
		_, _ = s.capture.Write(b)
	}
	if s.f != nil {
		s.f.Flush()
	}
}

// streamRenderer renders a core event stream in one wire format.
type streamRenderer interface {
	text(delta string)
	finish(res *core.ModelResponse, u Usage)
	fail(msg string)
}

// anthropicStream renders Messages API streaming events.
type anthropicStream struct {
	sse      *sseWriter
	model    string
	id       string
	started  bool
	textOpen bool
	index    int
	inTokens int64
}

func (a *anthropicStream) begin() {
	if a.started {
		return
	}
	a.started = true
	a.id = "msg_gf" + randomID(12)
	a.sse.send("message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": a.id, "type": "message", "role": "assistant", "model": a.model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil, "usage": map[string]any{"input_tokens": a.inTokens, "output_tokens": 0},
	}})
}

func (a *anthropicStream) text(delta string) {
	a.begin()
	if !a.textOpen {
		a.textOpen = true
		a.sse.send("content_block_start", map[string]any{"type": "content_block_start", "index": a.index, "content_block": map[string]any{"type": "text", "text": ""}})
	}
	a.sse.send("content_block_delta", map[string]any{"type": "content_block_delta", "index": a.index, "delta": map[string]any{"type": "text_delta", "text": delta}})
}

func (a *anthropicStream) closeText() {
	if a.textOpen {
		a.sse.send("content_block_stop", map[string]any{"type": "content_block_stop", "index": a.index})
		a.textOpen = false
		a.index++
	}
}

func (a *anthropicStream) finish(res *core.ModelResponse, u Usage) {
	a.begin()
	if !a.textOpen && res.Text != "" && a.index == 0 {
		// The upstream delivered text only in the final response.
		a.text(res.Text)
	}
	a.closeText()
	for _, tc := range res.ToolCalls {
		a.sse.send("content_block_start", map[string]any{"type": "content_block_start", "index": a.index,
			"content_block": map[string]any{"type": "tool_use", "id": toolID(tc.ID, "toolu_"), "name": tc.Name, "input": map[string]any{}}})
		a.sse.send("content_block_delta", map[string]any{"type": "content_block_delta", "index": a.index,
			"delta": map[string]any{"type": "input_json_delta", "partial_json": string(rawArgs(tc.Arguments))}})
		a.sse.send("content_block_stop", map[string]any{"type": "content_block_stop", "index": a.index})
		a.index++
	}
	a.sse.send("message_delta", map[string]any{"type": "message_delta",
		"delta": map[string]any{"stop_reason": anthropicStopReason(res.FinishReason, len(res.ToolCalls)), "stop_sequence": nil},
		"usage": map[string]any{"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens}})
	a.sse.send("message_stop", map[string]any{"type": "message_stop"})
}

func (a *anthropicStream) fail(msg string) {
	a.sse.send("error", map[string]any{"type": "error", "error": map[string]any{"type": "api_error", "message": msg}})
}

func unixNow() int64 { return time.Now().Unix() }
