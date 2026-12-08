package modelgw

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/nuulab/goflow/pkg/core"
)

// ---------- Chat Completions → core ----------

var chatKnown = map[string]bool{
	"model": true, "messages": true, "max_tokens": true, "max_completion_tokens": true, "temperature": true,
	"top_p": true, "stop": true, "stream": true, "stream_options": true, "tools": true, "tool_choice": true,
	"response_format": true, "n": true, "presence_penalty": true, "frequency_penalty": true,
	"parallel_tool_calls": true, "user": true, "store": true, "metadata": true,
}

var chatStrippable = map[string]bool{"seed": true, "logit_bias": true, "reasoning_effort": true, "service_tier": true, "prediction": true}

type chatContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func chatText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s, nil
	}
	var parts []chatContentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", newAPIError(http.StatusBadRequest, "invalid_request", "content must be a string or an array of parts")
	}
	var b strings.Builder
	for _, p := range parts {
		switch p.Type {
		case "text", "input_text", "output_text":
			b.WriteString(p.Text)
		default:
			return "", unsupportedFeature("content part %q is not supported on this route", p.Type)
		}
	}
	return b.String(), nil
}

func chatToCore(body []byte, strips map[string]bool) (core.ModelRequest, []string, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return core.ModelRequest{}, nil, newAPIError(http.StatusBadRequest, "invalid_request", "body is not a JSON object")
	}
	var dropped []string
	for k := range top {
		if chatKnown[k] {
			continue
		}
		if chatStrippable[k] && strips[k] {
			dropped = appendOnce(dropped, k)
			continue
		}
		return core.ModelRequest{}, nil, unsupportedFeature("field %q has no mapping on this route", k)
	}
	var p struct {
		Messages []struct {
			Role       string          `json:"role"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"tool_call_id"`
			ToolCalls  []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
		MaxTokens           int             `json:"max_tokens"`
		MaxCompletionTokens int             `json:"max_completion_tokens"`
		Temperature         *float64        `json:"temperature"`
		TopP                *float64        `json:"top_p"`
		PresencePenalty     float64         `json:"presence_penalty"`
		FrequencyPenalty    float64         `json:"frequency_penalty"`
		Stop                json.RawMessage `json:"stop"`
		N                   *int            `json:"n"`
		Tools               []struct {
			Type     string `json:"type"`
			Function struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Parameters  any    `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
		ToolChoice     json.RawMessage `json:"tool_choice"`
		ResponseFormat *struct {
			Type       string `json:"type"`
			JSONSchema *struct {
				Name   string `json:"name"`
				Schema any    `json:"schema"`
				Strict bool   `json:"strict"`
			} `json:"json_schema"`
		} `json:"response_format"`
	}
	var req core.ModelRequest
	if err := json.Unmarshal(body, &p); err != nil {
		return req, nil, newAPIError(http.StatusBadRequest, "invalid_request", "invalid Chat Completions request: %v", err)
	}
	if p.N != nil && *p.N != 1 {
		return req, nil, unsupportedFeature("n other than 1 is not supported")
	}
	req.Options.MaxTokens = p.MaxCompletionTokens
	if req.Options.MaxTokens == 0 {
		req.Options.MaxTokens = p.MaxTokens
	}
	if p.Temperature != nil {
		req.Options.Temperature = *p.Temperature
	}
	if p.TopP != nil {
		req.Options.TopP = *p.TopP
	}
	req.Options.PresencePenalty, req.Options.FrequencyPenalty = p.PresencePenalty, p.FrequencyPenalty
	if len(p.Stop) > 0 && string(p.Stop) != "null" {
		var one string
		if json.Unmarshal(p.Stop, &one) == nil {
			req.Options.StopSequences = []string{one}
		} else {
			_ = json.Unmarshal(p.Stop, &req.Options.StopSequences)
		}
	}
	var system []string
	for i, m := range p.Messages {
		text, err := chatText(m.Content)
		if err != nil {
			return req, nil, err
		}
		switch m.Role {
		case "system", "developer":
			if len(req.Messages) == 0 {
				system = append(system, text)
			} else {
				req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleSystem, Content: text})
			}
		case "user":
			req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleUser, Content: text})
		case "assistant":
			msg := core.ChatMessage{Role: core.RoleAssistant, Content: text}
			for _, tc := range m.ToolCalls {
				args := json.RawMessage(tc.Function.Arguments)
				if !json.Valid(args) {
					args = json.RawMessage(`{}`)
				}
				msg.ToolCalls = append(msg.ToolCalls, core.ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: args})
			}
			req.Messages = append(req.Messages, msg)
		case "tool":
			req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleTool, ToolCallID: m.ToolCallID, Content: text})
		default:
			return req, nil, newAPIError(http.StatusBadRequest, "invalid_request", "message %d: unknown role %q", i, m.Role)
		}
	}
	req.System = strings.Join(system, "\n\n")
	for _, t := range p.Tools {
		if t.Type != "function" {
			return req, nil, notAllowed("server_tool", "tool type %q is not allowed", t.Type)
		}
		req.Tools = append(req.Tools, core.ToolSchema{Name: t.Function.Name, Description: t.Function.Description, Parameters: t.Function.Parameters})
	}
	req.ToolChoice = openAIToolChoice(p.ToolChoice)
	if rf := p.ResponseFormat; rf != nil {
		switch rf.Type {
		case "json_object":
			req.ResponseFormat = &core.ResponseFormat{Type: "json_object"}
		case "json_schema":
			if rf.JSONSchema != nil {
				req.ResponseFormat = &core.ResponseFormat{Type: "json_schema", Name: rf.JSONSchema.Name, Schema: rf.JSONSchema.Schema, Strict: rf.JSONSchema.Strict}
			}
		}
	}
	return req, dropped, nil
}

// openAIToolChoice reads "auto" | "none" | "required" | {type:function, function:{name}} | {type:function, name}.
func openAIToolChoice(raw json.RawMessage) *core.ToolChoice {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch s {
		case "auto":
			return &core.ToolChoice{Type: core.ToolChoiceAuto}
		case "none":
			return &core.ToolChoice{Type: core.ToolChoiceNone}
		case "required":
			return &core.ToolChoice{Type: core.ToolChoiceRequired}
		}
		return nil
	}
	var o struct {
		Name     string `json:"name"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if json.Unmarshal(raw, &o) == nil {
		name := o.Function.Name
		if name == "" {
			name = o.Name
		}
		if name != "" {
			return &core.ToolChoice{Type: core.ToolChoiceSpecific, ToolName: name}
		}
	}
	return nil
}

// ---------- core → Chat Completions ----------

func chatFinish(finish string, toolCalls int) string {
	switch finish {
	case "stop", "length", "tool_calls", "content_filter":
		return finish
	case "max_tokens", "MAX_TOKENS":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal", "SAFETY":
		return "content_filter"
	}
	if toolCalls > 0 {
		return "tool_calls"
	}
	return "stop"
}

func chatToolCalls(res *core.ModelResponse) []map[string]any {
	var out []map[string]any
	for _, tc := range res.ToolCalls {
		out = append(out, map[string]any{"id": toolID(tc.ID, "call_"), "type": "function",
			"function": map[string]any{"name": tc.Name, "arguments": string(rawArgs(tc.Arguments))}})
	}
	return out
}

func chatUsage(u Usage) map[string]any {
	return map[string]any{
		"prompt_tokens": u.PromptTokens(), "completion_tokens": u.OutputTokens, "total_tokens": u.Raw(),
		"prompt_tokens_details":     map[string]any{"cached_tokens": u.CacheRead},
		"completion_tokens_details": map[string]any{"reasoning_tokens": u.ReasoningTokens},
	}
}

func coreToChat(res *core.ModelResponse, model string, u Usage) []byte {
	msg := map[string]any{"role": "assistant", "content": nil}
	if res.Text != "" || len(res.ToolCalls) == 0 {
		msg["content"] = res.Text
	}
	if tcs := chatToolCalls(res); len(tcs) > 0 {
		msg["tool_calls"] = tcs
	}
	out := map[string]any{
		"id": "chatcmpl-gf" + randomID(12), "object": "chat.completion", "created": unixNow(), "model": model,
		"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": chatFinish(res.FinishReason, len(res.ToolCalls))}},
		"usage":   chatUsage(u),
	}
	b, _ := json.Marshal(out)
	return b
}

// chatStream renders Chat Completions chunks.
type chatStream struct {
	sse          *sseWriter
	model        string
	id           string
	created      int64
	started      bool
	includeUsage bool
	sentText     bool
}

func (c *chatStream) chunk(delta map[string]any, finish any) map[string]any {
	return map[string]any{"id": c.id, "object": "chat.completion.chunk", "created": c.created, "model": c.model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}}
}

func (c *chatStream) begin() {
	if c.started {
		return
	}
	c.started = true
	c.id = "chatcmpl-gf" + randomID(12)
	c.created = unixNow()
	c.sse.send("", c.chunk(map[string]any{"role": "assistant", "content": ""}, nil))
}

func (c *chatStream) text(delta string) {
	c.begin()
	c.sentText = true
	c.sse.send("", c.chunk(map[string]any{"content": delta}, nil))
}

func (c *chatStream) finish(res *core.ModelResponse, u Usage) {
	c.begin()
	if !c.sentText && res.Text != "" {
		c.text(res.Text)
	}
	if len(res.ToolCalls) > 0 {
		var tcs []any
		for i, tc := range chatToolCalls(res) {
			tc["index"] = i
			tcs = append(tcs, tc)
		}
		c.sse.send("", c.chunk(map[string]any{"tool_calls": tcs}, nil))
	}
	c.sse.send("", c.chunk(map[string]any{}, chatFinish(res.FinishReason, len(res.ToolCalls))))
	if c.includeUsage {
		c.sse.send("", map[string]any{"id": c.id, "object": "chat.completion.chunk", "created": c.created, "model": c.model, "choices": []any{}, "usage": chatUsage(u)})
	}
	c.sse.raw([]byte("data: [DONE]\n\n"))
}

func (c *chatStream) fail(msg string) {
	c.sse.send("", map[string]any{"error": map[string]any{"type": "server_error", "message": msg}})
}

// ---------- Responses → core ----------

var responsesKnown = map[string]bool{
	"model": true, "input": true, "instructions": true, "max_output_tokens": true, "temperature": true,
	"top_p": true, "stream": true, "tools": true, "tool_choice": true, "text": true, "store": true,
	"metadata": true, "parallel_tool_calls": true, "user": true, "safety_identifier": true, "include": true,
	"truncation": true, "background": true,
}

var responsesStrippable = map[string]bool{"reasoning": true, "service_tier": true, "prompt_cache_key": true}

func responsesToCore(body []byte, strips map[string]bool) (core.ModelRequest, []string, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return core.ModelRequest{}, nil, newAPIError(http.StatusBadRequest, "invalid_request", "body is not a JSON object")
	}
	var dropped []string
	for k := range top {
		if responsesKnown[k] {
			continue
		}
		if responsesStrippable[k] && strips[k] {
			dropped = appendOnce(dropped, k)
			continue
		}
		return core.ModelRequest{}, nil, unsupportedFeature("field %q has no mapping on this route", k)
	}
	var p struct {
		Instructions    string          `json:"instructions"`
		Input           json.RawMessage `json:"input"`
		MaxOutputTokens int             `json:"max_output_tokens"`
		Temperature     *float64        `json:"temperature"`
		TopP            *float64        `json:"top_p"`
		Tools           []struct {
			Type        string `json:"type"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Parameters  any    `json:"parameters"`
		} `json:"tools"`
		ToolChoice json.RawMessage `json:"tool_choice"`
		Text       *struct {
			Format *struct {
				Type   string `json:"type"`
				Name   string `json:"name"`
				Schema any    `json:"schema"`
				Strict bool   `json:"strict"`
			} `json:"format"`
		} `json:"text"`
	}
	var req core.ModelRequest
	if err := json.Unmarshal(body, &p); err != nil {
		return req, nil, newAPIError(http.StatusBadRequest, "invalid_request", "invalid Responses request: %v", err)
	}
	req.System = p.Instructions
	req.Options.MaxTokens = p.MaxOutputTokens
	if p.Temperature != nil {
		req.Options.Temperature = *p.Temperature
	}
	if p.TopP != nil {
		req.Options.TopP = *p.TopP
	}
	if len(p.Input) > 0 && p.Input[0] == '"' {
		var s string
		_ = json.Unmarshal(p.Input, &s)
		req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleUser, Content: s})
	} else if len(p.Input) > 0 && string(p.Input) != "null" {
		var items []struct {
			Type      string          `json:"type"`
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			CallID    string          `json:"call_id"`
			Name      string          `json:"name"`
			Arguments string          `json:"arguments"`
			Output    json.RawMessage `json:"output"`
		}
		if err := json.Unmarshal(p.Input, &items); err != nil {
			return req, nil, newAPIError(http.StatusBadRequest, "invalid_request", "input must be a string or an array of items")
		}
		for _, it := range items {
			typ := it.Type
			if typ == "" && it.Role != "" {
				typ = "message"
			}
			switch typ {
			case "message":
				text, err := chatText(it.Content)
				if err != nil {
					return req, nil, err
				}
				switch it.Role {
				case "user":
					req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleUser, Content: text})
				case "assistant":
					req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleAssistant, Content: text})
				case "system", "developer":
					if len(req.Messages) == 0 {
						req.System = strings.TrimSpace(req.System + "\n\n" + text)
					} else {
						req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleSystem, Content: text})
					}
				default:
					return req, nil, newAPIError(http.StatusBadRequest, "invalid_request", "unknown role %q", it.Role)
				}
			case "function_call":
				args := json.RawMessage(it.Arguments)
				if !json.Valid(args) {
					args = json.RawMessage(`{}`)
				}
				tc := core.ToolCall{ID: it.CallID, Name: it.Name, Arguments: args}
				// Consecutive calls belong to one assistant turn.
				if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == core.RoleAssistant {
					req.Messages[n-1].ToolCalls = append(req.Messages[n-1].ToolCalls, tc)
				} else {
					req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{tc}})
				}
			case "function_call_output":
				out := ""
				if len(it.Output) > 0 && it.Output[0] == '"' {
					_ = json.Unmarshal(it.Output, &out)
				} else if len(it.Output) > 0 {
					t, err := chatText(it.Output)
					if err != nil {
						return req, nil, err
					}
					out = t
				}
				req.Messages = append(req.Messages, core.ChatMessage{Role: core.RoleTool, ToolCallID: it.CallID, Content: out})
			case "reasoning":
				if !strips["reasoning"] {
					return req, nil, unsupportedFeature("reasoning items cannot be replayed on this route")
				}
				dropped = appendOnce(dropped, "reasoning")
			default:
				return req, nil, unsupportedFeature("input item %q is not supported on this route", typ)
			}
		}
	}
	for _, t := range p.Tools {
		if t.Type != "function" {
			return req, nil, notAllowed("server_tool", "hosted tool %q is not allowed", t.Type)
		}
		req.Tools = append(req.Tools, core.ToolSchema{Name: t.Name, Description: t.Description, Parameters: t.Parameters})
	}
	req.ToolChoice = openAIToolChoice(p.ToolChoice)
	if p.Text != nil && p.Text.Format != nil {
		switch f := p.Text.Format; f.Type {
		case "json_object":
			req.ResponseFormat = &core.ResponseFormat{Type: "json_object"}
		case "json_schema":
			req.ResponseFormat = &core.ResponseFormat{Type: "json_schema", Name: f.Name, Schema: f.Schema, Strict: f.Strict}
		}
	}
	return req, dropped, nil
}

// ---------- core → Responses ----------

func responsesUsage(u Usage) map[string]any {
	return map[string]any{
		"input_tokens": u.PromptTokens(), "input_tokens_details": map[string]any{"cached_tokens": u.CacheRead},
		"output_tokens": u.OutputTokens, "output_tokens_details": map[string]any{"reasoning_tokens": u.ReasoningTokens},
		"total_tokens": u.Raw(),
	}
}

type responsesItems struct {
	msgID string
	calls []map[string]any
}

func responsesOutput(res *core.ModelResponse, ids *responsesItems) []any {
	out := []any{}
	if res.Text != "" || len(res.ToolCalls) == 0 {
		out = append(out, map[string]any{"type": "message", "id": ids.msgID, "status": "completed", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "text": res.Text, "annotations": []any{}}}})
	}
	for _, c := range ids.calls {
		out = append(out, c)
	}
	return out
}

func responsesCalls(res *core.ModelResponse) []map[string]any {
	var out []map[string]any
	for _, tc := range res.ToolCalls {
		out = append(out, map[string]any{"type": "function_call", "id": "fc_gf" + randomID(10), "call_id": toolID(tc.ID, "call_"),
			"name": tc.Name, "arguments": string(rawArgs(tc.Arguments)), "status": "completed"})
	}
	return out
}

func responseObject(id, model string, created int64, res *core.ModelResponse, u Usage, ids *responsesItems) map[string]any {
	status := "completed"
	var incomplete any
	if f := chatFinish(res.FinishReason, len(res.ToolCalls)); f == "length" {
		status = "incomplete"
		incomplete = map[string]any{"reason": "max_output_tokens"}
	}
	return map[string]any{
		"id": id, "object": "response", "created_at": created, "status": status, "model": model,
		"output": responsesOutput(res, ids), "output_text": res.Text, "usage": responsesUsage(u),
		"incomplete_details": incomplete, "error": nil, "store": false,
	}
}

func coreToResponses(res *core.ModelResponse, model string, u Usage) []byte {
	ids := &responsesItems{msgID: "msg_gf" + randomID(10), calls: responsesCalls(res)}
	b, _ := json.Marshal(responseObject("resp_gf"+randomID(12), model, unixNow(), res, u, ids))
	return b
}

// responsesStream renders Responses API streaming events.
type responsesStream struct {
	sse      *sseWriter
	model    string
	id       string
	created  int64
	seq      int
	started  bool
	textOpen bool
	text_    strings.Builder
	ids      responsesItems
}

func (r *responsesStream) send(typ string, fields map[string]any) {
	fields["type"] = typ
	fields["sequence_number"] = r.seq
	r.seq++
	r.sse.send(typ, fields)
}

func (r *responsesStream) shell(status string) map[string]any {
	return map[string]any{"id": r.id, "object": "response", "created_at": r.created, "status": status, "model": r.model, "output": []any{}, "store": false}
}

func (r *responsesStream) begin() {
	if r.started {
		return
	}
	r.started = true
	r.id = "resp_gf" + randomID(12)
	r.created = unixNow()
	r.ids.msgID = "msg_gf" + randomID(10)
	r.send("response.created", map[string]any{"response": r.shell("in_progress")})
	r.send("response.in_progress", map[string]any{"response": r.shell("in_progress")})
}

func (r *responsesStream) openText() {
	if r.textOpen {
		return
	}
	r.textOpen = true
	r.send("response.output_item.added", map[string]any{"output_index": 0, "item": map[string]any{
		"type": "message", "id": r.ids.msgID, "status": "in_progress", "role": "assistant", "content": []any{}}})
	r.send("response.content_part.added", map[string]any{"item_id": r.ids.msgID, "output_index": 0, "content_index": 0,
		"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}})
}

func (r *responsesStream) text(delta string) {
	r.begin()
	r.openText()
	r.text_.WriteString(delta)
	r.send("response.output_text.delta", map[string]any{"item_id": r.ids.msgID, "output_index": 0, "content_index": 0, "delta": delta})
}

func (r *responsesStream) finish(res *core.ModelResponse, u Usage) {
	r.begin()
	if r.text_.Len() == 0 && res.Text != "" {
		r.text(res.Text)
	}
	idx := 0
	if r.textOpen || len(res.ToolCalls) == 0 {
		r.openText()
		full := r.text_.String()
		part := map[string]any{"type": "output_text", "text": full, "annotations": []any{}}
		r.send("response.output_text.done", map[string]any{"item_id": r.ids.msgID, "output_index": 0, "content_index": 0, "text": full})
		r.send("response.content_part.done", map[string]any{"item_id": r.ids.msgID, "output_index": 0, "content_index": 0, "part": part})
		r.send("response.output_item.done", map[string]any{"output_index": 0, "item": map[string]any{
			"type": "message", "id": r.ids.msgID, "status": "completed", "role": "assistant", "content": []any{part}}})
		idx = 1
	}
	res.Text = r.text_.String()
	r.ids.calls = responsesCalls(res)
	for i, c := range r.ids.calls {
		added := map[string]any{}
		for k, v := range c {
			added[k] = v
		}
		added["arguments"], added["status"] = "", "in_progress"
		r.send("response.output_item.added", map[string]any{"output_index": idx + i, "item": added})
		r.send("response.function_call_arguments.delta", map[string]any{"item_id": c["id"], "output_index": idx + i, "delta": c["arguments"]})
		r.send("response.function_call_arguments.done", map[string]any{"item_id": c["id"], "output_index": idx + i, "arguments": c["arguments"]})
		r.send("response.output_item.done", map[string]any{"output_index": idx + i, "item": c})
	}
	final := responseObject(r.id, r.model, r.created, res, u, &r.ids)
	typ := "response.completed"
	if final["status"] == "incomplete" {
		typ = "response.incomplete"
	}
	r.send(typ, map[string]any{"response": final})
}

func (r *responsesStream) fail(msg string) {
	r.begin()
	shell := r.shell("failed")
	shell["error"] = map[string]any{"code": "server_error", "message": msg}
	r.send("response.failed", map[string]any{"response": shell})
}
