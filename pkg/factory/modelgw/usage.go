package modelgw

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/nuulab/goflow/pkg/core"
)

// Usage sources.
const (
	UsageReported = "reported" // every field came from the upstream
	UsagePartial  = "partial"  // the call was cut, or fields were missing
	UsageEstimate = "estimate" // no usage was reported; metered at the estimate
)

// Usage is the canonical token accounting of one call:
// five billed classes plus reasoning tokens for reporting only.
type Usage struct {
	InputTokens     int64  `json:"input_tokens"`          // uncached input
	CacheWrite5m    int64  `json:"cache_write_5m_tokens"` // 5-minute cache writes
	CacheWrite1h    int64  `json:"cache_write_1h_tokens"` // 1-hour cache writes
	CacheRead       int64  `json:"cache_read_tokens"`
	OutputTokens    int64  `json:"output_tokens"`    // reasoning included
	ReasoningTokens int64  `json:"reasoning_tokens"` // reporting only, never added again
	Source          string `json:"usage_source"`
}

// PromptTokens is the whole prompt: uncached input, cache writes and reads.
func (u Usage) PromptTokens() int64 {
	return u.InputTokens + u.CacheWrite5m + u.CacheWrite1h + u.CacheRead
}

// Raw is the raw sum of the billed classes (model_call.counted_tokens).
func (u Usage) Raw() int64 { return u.PromptTokens() + u.OutputTokens }

func (u Usage) core() core.Usage {
	in := int(u.PromptTokens())
	return core.Usage{InputTokens: in, OutputTokens: int(u.OutputTokens), TotalTokens: in + int(u.OutputTokens)}
}

func (u Usage) empty() bool { return u.Raw() == 0 }

// anthropicUsage is the Messages API usage object.
type anthropicUsage struct {
	InputTokens              *int64 `json:"input_tokens"`
	OutputTokens             *int64 `json:"output_tokens"`
	CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     *int64 `json:"cache_read_input_tokens"`
	CacheCreation            *struct {
		Ephemeral5m *int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h *int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

func val(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// NormaliseAnthropic maps an Anthropic usage object: input_tokens is
// already uncached; the cache-creation split goes to the 5m and 1h classes
// (all of cache_creation_input_tokens to 5m when the split is absent).
func NormaliseAnthropic(raw json.RawMessage) Usage {
	var a anthropicUsage
	if json.Unmarshal(raw, &a) != nil {
		return Usage{Source: UsagePartial}
	}
	u := Usage{InputTokens: val(a.InputTokens), OutputTokens: val(a.OutputTokens), CacheRead: val(a.CacheReadInputTokens), Source: UsageReported}
	if a.CacheCreation != nil && (a.CacheCreation.Ephemeral5m != nil || a.CacheCreation.Ephemeral1h != nil) {
		u.CacheWrite5m = val(a.CacheCreation.Ephemeral5m)
		u.CacheWrite1h = val(a.CacheCreation.Ephemeral1h)
	} else {
		u.CacheWrite5m = val(a.CacheCreationInputTokens)
	}
	if a.InputTokens == nil || a.OutputTokens == nil {
		u.Source = UsagePartial
	}
	return u
}

// mergeAnthropic folds a later (message_delta) usage into an earlier
// (message_start) one: output_tokens is cumulative, the last one wins, and
// any other field the later event carries replaces the earlier value.
func mergeAnthropic(base Usage, raw json.RawMessage) Usage {
	var a anthropicUsage
	if json.Unmarshal(raw, &a) != nil {
		return base
	}
	if a.OutputTokens != nil {
		base.OutputTokens = *a.OutputTokens
	}
	if a.InputTokens != nil && *a.InputTokens > 0 {
		base.InputTokens = *a.InputTokens
	}
	if a.CacheReadInputTokens != nil && *a.CacheReadInputTokens > 0 {
		base.CacheRead = *a.CacheReadInputTokens
	}
	if a.CacheCreationInputTokens != nil && *a.CacheCreationInputTokens > 0 && base.CacheWrite5m+base.CacheWrite1h == 0 {
		base.CacheWrite5m = *a.CacheCreationInputTokens
	}
	if base.Source == "" {
		base.Source = UsageReported
	}
	return base
}

// NormaliseOpenAIChat maps a Chat Completions usage object. Dialects:
// "openai" (default), "reasoning_separate" (reasoning reported on top of
// completion_tokens) and "deepseek" (prompt_cache_hit/miss_tokens).
func NormaliseOpenAIChat(raw json.RawMessage, dialect string) Usage {
	var o struct {
		PromptTokens        *int64 `json:"prompt_tokens"`
		CompletionTokens    *int64 `json:"completion_tokens"`
		PromptCacheHit      *int64 `json:"prompt_cache_hit_tokens"`
		PromptCacheMiss     *int64 `json:"prompt_cache_miss_tokens"`
		PromptTokensDetails *struct {
			CachedTokens     *int64 `json:"cached_tokens"`
			CacheWriteTokens *int64 `json:"cache_write_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails *struct {
			ReasoningTokens *int64 `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	}
	if json.Unmarshal(raw, &o) != nil || o.PromptTokens == nil {
		return Usage{Source: UsagePartial}
	}
	u := Usage{Source: UsageReported, OutputTokens: val(o.CompletionTokens)}
	var cached, writes int64
	if o.PromptTokensDetails != nil {
		cached = val(o.PromptTokensDetails.CachedTokens)
		writes = val(o.PromptTokensDetails.CacheWriteTokens)
	}
	if o.CompletionTokensDetails != nil {
		u.ReasoningTokens = val(o.CompletionTokensDetails.ReasoningTokens)
	}
	switch dialect {
	case "deepseek":
		u.CacheRead = val(o.PromptCacheHit)
		u.InputTokens = val(o.PromptCacheMiss)
		if o.PromptCacheMiss == nil {
			u.InputTokens = val(o.PromptTokens) - u.CacheRead
		}
	default:
		u.CacheRead = cached
		u.CacheWrite5m = writes
		u.InputTokens = val(o.PromptTokens) - cached - writes
	}
	if dialect == "reasoning_separate" {
		u.OutputTokens += u.ReasoningTokens
	}
	if u.InputTokens < 0 {
		u.InputTokens = 0
	}
	if o.CompletionTokens == nil {
		u.Source = UsagePartial
	}
	return u
}

// NormaliseOpenAIResponses maps a Responses API usage object.
func NormaliseOpenAIResponses(raw json.RawMessage) Usage {
	var o struct {
		InputTokens        *int64 `json:"input_tokens"`
		OutputTokens       *int64 `json:"output_tokens"`
		InputTokensDetails *struct {
			CachedTokens *int64 `json:"cached_tokens"`
		} `json:"input_tokens_details"`
		OutputTokensDetails *struct {
			ReasoningTokens *int64 `json:"reasoning_tokens"`
		} `json:"output_tokens_details"`
	}
	if json.Unmarshal(raw, &o) != nil || o.InputTokens == nil {
		return Usage{Source: UsagePartial}
	}
	u := Usage{Source: UsageReported, OutputTokens: val(o.OutputTokens)}
	if o.InputTokensDetails != nil {
		u.CacheRead = val(o.InputTokensDetails.CachedTokens)
	}
	if o.OutputTokensDetails != nil {
		u.ReasoningTokens = val(o.OutputTokensDetails.ReasoningTokens)
	}
	u.InputTokens = max(0, val(o.InputTokens)-u.CacheRead)
	if o.OutputTokens == nil {
		u.Source = UsagePartial
	}
	return u
}

// FromCore maps a pkg/llm usage (no cache classes: all input is counted as
// uncached, the conservative charge).
func FromCore(u core.Usage) Usage {
	if u.InputTokens == 0 && u.OutputTokens == 0 {
		return Usage{Source: UsageEstimate}
	}
	return Usage{InputTokens: int64(u.InputTokens), OutputTokens: int64(u.OutputTokens), Source: UsageReported}
}

// ---------- SSE ----------

// sseParser splits a byte stream into server-sent events without buffering
// the whole stream. Feed it chunks; it calls onEvent for each complete event.
type sseParser struct {
	buf     []byte
	event   string
	data    strings.Builder
	onEvent func(event, data string)
}

func (p *sseParser) feed(b []byte) {
	p.buf = append(p.buf, b...)
	for {
		i := bytes.IndexByte(p.buf, '\n')
		if i < 0 {
			if len(p.buf) > 16<<20 { // a line over 16 MiB is not SSE: drop it
				p.buf = p.buf[:0]
			}
			return
		}
		line := strings.TrimSuffix(string(p.buf[:i]), "\r")
		p.buf = p.buf[i+1:]
		p.line(line)
	}
}

func (p *sseParser) line(line string) {
	switch {
	case line == "":
		if p.data.Len() > 0 || p.event != "" {
			p.onEvent(p.event, p.data.String())
		}
		p.event = ""
		p.data.Reset()
	case strings.HasPrefix(line, ":"):
	case strings.HasPrefix(line, "event:"):
		p.event = strings.TrimSpace(line[len("event:"):])
	case strings.HasPrefix(line, "data:"):
		if p.data.Len() > 0 {
			p.data.WriteByte('\n')
		}
		p.data.WriteString(strings.TrimPrefix(line[len("data:"):], " "))
	}
}

func (p *sseParser) close() {
	if len(p.buf) > 0 {
		p.line(strings.TrimSuffix(string(p.buf), "\r"))
		p.buf = nil
	}
	p.line("")
}

// streamMeter reads the metering events of a passed-through stream.
type streamMeter struct {
	adapter string
	dialect string
	usage   Usage
	text    strings.Builder
	model   string
	sawEnd  bool
	errMsg  string
}

func (m *streamMeter) event(event, data string) {
	if data == "" || data == "[DONE]" {
		if data == "[DONE]" {
			m.sawEnd = true
		}
		return
	}
	switch m.adapter {
	case AdapterAnthropic:
		var e struct {
			Type    string `json:"type"`
			Message *struct {
				Model string          `json:"model"`
				Usage json.RawMessage `json:"usage"`
			} `json:"message"`
			Delta *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
			Usage json.RawMessage `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &e) != nil {
			return
		}
		switch e.Type {
		case "message_start":
			if e.Message != nil {
				m.model = e.Message.Model
				if len(e.Message.Usage) > 0 {
					m.usage = NormaliseAnthropic(e.Message.Usage)
				}
			}
		case "content_block_delta":
			if e.Delta != nil && e.Delta.Type == "text_delta" {
				m.text.WriteString(e.Delta.Text)
			}
		case "message_delta":
			if len(e.Usage) > 0 {
				m.usage = mergeAnthropic(m.usage, e.Usage)
			}
		case "message_stop":
			m.sawEnd = true
		case "error":
			if e.Error != nil {
				m.errMsg = e.Error.Message
			}
		}
	case AdapterOpenAIResponses:
		var e struct {
			Type     string `json:"type"`
			Delta    string `json:"delta"`
			Response *struct {
				Model string          `json:"model"`
				Usage json.RawMessage `json:"usage"`
			} `json:"response"`
		}
		if json.Unmarshal([]byte(data), &e) != nil {
			return
		}
		switch e.Type {
		case "response.output_text.delta":
			m.text.WriteString(e.Delta)
		case "response.completed", "response.incomplete", "response.failed":
			m.sawEnd = true
			if e.Response != nil {
				m.model = e.Response.Model
				if len(e.Response.Usage) > 0 && string(e.Response.Usage) != "null" {
					m.usage = NormaliseOpenAIResponses(e.Response.Usage)
				}
			}
		}
	default: // chat completions and aggregator
		var e struct {
			Model   string `json:"model"`
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage json.RawMessage `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &e) != nil {
			return
		}
		if e.Model != "" {
			m.model = e.Model
		}
		for _, c := range e.Choices {
			m.text.WriteString(c.Delta.Content)
		}
		if len(e.Usage) > 0 && string(e.Usage) != "null" {
			m.usage = NormaliseOpenAIChat(e.Usage, m.dialect)
		}
	}
}

// bodyUsage reads usage from a non-streaming response body.
func bodyUsage(adapter, dialect string, body []byte) (Usage, string, string) {
	var b struct {
		Model   string          `json:"model"`
		Usage   json.RawMessage `json:"usage"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Choices []struct {
			Message struct {
				Content *string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		OutputText string `json:"output_text"`
		Output     []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if json.Unmarshal(body, &b) != nil {
		return Usage{Source: UsagePartial}, "", ""
	}
	var text strings.Builder
	var u Usage
	switch adapter {
	case AdapterAnthropic:
		u = NormaliseAnthropic(b.Usage)
		for _, c := range b.Content {
			if c.Type == "text" {
				text.WriteString(c.Text)
			}
		}
	case AdapterOpenAIResponses:
		u = NormaliseOpenAIResponses(b.Usage)
		for _, o := range b.Output {
			for _, c := range o.Content {
				if c.Type == "output_text" {
					text.WriteString(c.Text)
				}
			}
		}
	default:
		u = NormaliseOpenAIChat(b.Usage, dialect)
		for _, c := range b.Choices {
			if c.Message.Content != nil {
				text.WriteString(*c.Message.Content)
			}
		}
	}
	if len(b.Usage) == 0 || string(b.Usage) == "null" {
		u = Usage{Source: UsageEstimate}
	}
	return u, b.Model, text.String()
}
