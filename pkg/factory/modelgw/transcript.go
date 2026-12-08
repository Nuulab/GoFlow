package modelgw

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"
)

// Transcript is the record of one call: what the client sent (after
// policy), what went upstream, what came back and what the client got.
// Headers are never kept, so no key, run token or Authorization value is in
// a transcript; bodies are kept as sent (and any provider key the gateway
// holds is redacted if an upstream echoes it).
type Transcript struct {
	ID         string    `json:"id"`
	RequestID  string    `json:"request_id"`
	Time       time.Time `json:"time"`
	Endpoint   string    `json:"endpoint"`
	Mode       string    `json:"mode"` // passthrough or translated
	Route      string    `json:"route"`
	Provider   string    `json:"provider"`
	Model      string    `json:"model"`
	Stream     bool      `json:"stream"`
	Team       string    `json:"team,omitempty"`
	Project    string    `json:"project,omitempty"`
	Mission    string    `json:"mission,omitempty"`
	Run        string    `json:"run,omitempty"`
	Job        string    `json:"job,omitempty"`
	Hire       string    `json:"hire,omitempty"`
	TokenID    string    `json:"token_id,omitempty"`
	Status     string    `json:"status"`
	ErrorCode  string    `json:"error_code,omitempty"`
	HTTPStatus int       `json:"http_status"`

	Request          Body `json:"request"`
	UpstreamRequest  Body `json:"upstream_request"`
	UpstreamResponse Body `json:"upstream_response"`
	Response         Body `json:"response"`

	Usage          Usage `json:"usage"`
	WeightedTokens int64 `json:"weighted_tokens"`
}

// Body is a captured body: JSON kept as JSON, anything else (an SSE
// stream) as text. Truncated marks a body cut at the capture limit.
type Body struct {
	JSON      json.RawMessage `json:"json,omitempty"`
	Text      string          `json:"text,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
}

func captureBody(b []byte, truncated bool) Body {
	if len(b) == 0 {
		return Body{Truncated: truncated}
	}
	if !truncated && json.Valid(b) {
		return Body{JSON: append(json.RawMessage(nil), b...)}
	}
	return Body{Text: strings.ToValidUTF8(string(b), "�"), Truncated: truncated}
}

// TranscriptSink stores transcripts, ideally in a write-once object store;
// implement this interface for yours.
type TranscriptSink interface {
	Write(ctx context.Context, t *Transcript) (ref string, err error)
}

// JSONLSink appends one transcript per line to a file (mode 0600).
type JSONLSink struct {
	mu   sync.Mutex
	Path string
}

// NewJSONLSink returns a sink appending to path.
func NewJSONLSink(path string) *JSONLSink { return &JSONLSink{Path: path} }

func (s *JSONLSink) Write(ctx context.Context, t *Transcript) (string, error) {
	line, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return "", err
	}
	return "jsonl:" + s.Path + "#" + t.ID, nil
}

// MemorySink keeps transcripts in memory (tests, embedding).
type MemorySink struct {
	mu          sync.Mutex
	Transcripts []*Transcript
}

func (s *MemorySink) Write(ctx context.Context, t *Transcript) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Transcripts = append(s.Transcripts, t)
	return "memory:" + t.ID, nil
}

// All returns a copy of the stored transcripts.
func (s *MemorySink) All() []*Transcript {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*Transcript(nil), s.Transcripts...)
}

// limitedBuffer captures up to max bytes.
type limitedBuffer struct {
	b         []byte
	max       int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	room := l.max - len(l.b)
	if room <= 0 {
		if len(p) > 0 {
			l.truncated = true
		}
		return len(p), nil
	}
	if len(p) > room {
		l.b = append(l.b, p[:room]...)
		l.truncated = true
		return len(p), nil
	}
	l.b = append(l.b, p...)
	return len(p), nil
}

// redactor replaces every provider key the gateway holds with [redacted].
type redactor struct {
	mu   sync.RWMutex
	keys []string
}

func (r *redactor) set(keys []string) {
	var ks []string
	for _, k := range keys {
		if len(k) >= 8 {
			ks = append(ks, k)
		}
	}
	r.mu.Lock()
	r.keys = ks
	r.mu.Unlock()
}

func (r *redactor) string(s string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, k := range r.keys {
		if strings.Contains(s, k) {
			s = strings.ReplaceAll(s, k, "[redacted]")
		}
	}
	return s
}

func (r *redactor) bytes(b []byte) []byte {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, k := range r.keys {
		if strings.Contains(string(b), k) {
			b = []byte(strings.ReplaceAll(string(b), k, "[redacted]"))
		}
	}
	return b
}
