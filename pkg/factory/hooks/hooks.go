package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/tools"
	"github.com/nuulab/goflow/pkg/trace"
)

// ToolCall is one tool invocation as the hooks see it.
type ToolCall struct {
	// Tool is the registered tool name ("run_command", "write_file",
	// "mcp__factory__post_handoff").
	Tool string `json:"tool"`
	// Input is the tool's JSON input as the model sent it.
	Input json.RawMessage `json:"input"`
	// SessionID names the agent session.
	SessionID string `json:"session_id,omitempty"`
}

// Decision is a PreToolUse verdict. The zero Decision allows.
type Decision struct {
	Deny   bool   `json:"deny"`
	Rule   string `json:"rule,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// Allow is the allowing Decision.
var Allow = Decision{}

// Deny returns a denying Decision.
func Deny(rule, format string, a ...any) Decision {
	return Decision{Deny: true, Rule: rule, Reason: fmt.Sprintf(format, a...)}
}

// PreToolHook runs before a tool. The first deny wins. An enforcing hook must
// fail closed: on an internal error it returns a deny, never an allow.
type PreToolHook interface {
	Name() string
	PreToolUse(ctx context.Context, call ToolCall) Decision
}

// PostToolHook runs after a tool. It never blocks; it may return text that
// the agent host adds to the model's next turn (the budget nudge).
type PostToolHook interface {
	PostToolUse(ctx context.Context, call ToolCall, output string, err error) (additionalContext string)
}

// ErrDenied matches every *DeniedError.
var ErrDenied = errors.New("hooks: tool call denied")

// DeniedError is what a wrapped tool returns when a PreToolUse hook denies
// it. Its message is the reason the model sees.
type DeniedError struct {
	Hook string
	Decision
}

func (e *DeniedError) Error() string {
	return fmt.Sprintf("denied by %s (%s): %s", e.Hook, e.Rule, e.Reason)
}

// Is makes errors.Is(err, ErrDenied) work.
func (e *DeniedError) Is(target error) bool { return target == ErrDenied }

// Set is a session's hooks.
type Set struct {
	Pre  []PreToolHook
	Post []PostToolHook
	// State is the session's in-memory hook state (shared with StopGate,
	// ToolLog and the handoff writer).
	State *State
	// Log receives one JSON line per decision (optional).
	Log *Log
	// OnDecision is called for every deny (optional; the agent host turns
	// it into an event).
	OnDecision func(call ToolCall, hook string, d Decision)

	mu      sync.Mutex
	pending []string
}

// Wrap returns a copy of t whose Execute runs the hooks around the tool.
func (s *Set) Wrap(t *tools.Tool) *tools.Tool {
	inner := t.Execute
	w := *t
	w.Execute = func(ctx context.Context, input string) (string, error) {
		call := ToolCall{Tool: t.Name, Input: json.RawMessage(nonEmptyJSON(input))}
		if s.State != nil {
			call.SessionID = s.State.SessionID()
		}
		if d, hook := s.PreToolUse(ctx, call); d.Deny {
			return "", &DeniedError{Hook: hook, Decision: d}
		}
		out, err := inner(ctx, input)
		s.PostToolUse(ctx, call, out, err)
		return out, err
	}
	return &w
}

// WrapRegistry returns a new registry with every tool of reg wrapped.
func (s *Set) WrapRegistry(reg *tools.Registry) (*tools.Registry, error) {
	out := tools.NewRegistry()
	for _, t := range reg.List() {
		if err := out.Register(s.Wrap(t)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// PreToolUse runs the PreToolUse hooks in order and returns the first deny
// with the hook's name. A panicking hook denies (fail closed).
func (s *Set) PreToolUse(ctx context.Context, call ToolCall) (Decision, string) {
	for _, h := range s.Pre {
		d := safePre(ctx, h, call)
		if d.Deny {
			s.Log.Write("pre_tool.jsonl", map[string]any{"tool": call.Tool, "hook": h.Name(), "decision": "deny",
				"rule": d.Rule, "reason": d.Reason, "summary": Summarize(call)})
			if sp := trace.FromContext(ctx); sp != nil {
				sp.AddEvent("hook.deny", map[string]any{"hook": h.Name(), "rule": d.Rule})
			}
			if s.OnDecision != nil {
				s.OnDecision(call, h.Name(), d)
			}
			return d, h.Name()
		}
	}
	return Allow, ""
}

func safePre(ctx context.Context, h PreToolHook, call ToolCall) (d Decision) {
	defer func() {
		if r := recover(); r != nil {
			d = Deny("internal_error", "the %s hook failed: %v", h.Name(), r)
		}
	}()
	return h.PreToolUse(ctx, call)
}

// PostToolUse runs the PostToolUse hooks; their extra context is queued for
// TakeContext. A panicking post hook is ignored.
func (s *Set) PostToolUse(ctx context.Context, call ToolCall, out string, err error) {
	for _, h := range s.Post {
		func() {
			defer func() { _ = recover() }()
			if extra := h.PostToolUse(ctx, call, out, err); extra != "" {
				s.mu.Lock()
				s.pending = append(s.pending, extra)
				s.mu.Unlock()
			}
		}()
	}
}

// TakeContext returns and clears the extra context post hooks queued.
func (s *Set) TakeContext() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending
	s.pending = nil
	return p
}

func nonEmptyJSON(s string) string {
	if strings.TrimSpace(s) == "" {
		return "{}"
	}
	if !json.Valid([]byte(s)) {
		b, _ := json.Marshal(s)
		return string(b)
	}
	return s
}

// Summarize is a short, secret-free description of a call for logs: the path
// for file tools, the first 500 characters of a command, otherwise the input's
// key names. Never the response.
func Summarize(call ToolCall) string {
	var m map[string]any
	if json.Unmarshal(call.Input, &m) != nil {
		var s string
		if json.Unmarshal(call.Input, &s) == nil {
			return clip(s, 500)
		}
		return ""
	}
	for _, k := range []string{"path", "file_path", "directory", "dir"} {
		if v, ok := m[k].(string); ok {
			return k + "=" + clip(v, 500)
		}
	}
	if v, ok := m["command"].(string); ok {
		return clip(v, 500)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortStrings(keys)
	return "keys=" + strings.Join(keys, ",")
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

/* ───────────────────────── state ───────────────────────── */

// Markers are set by ToolLog from successful tool calls only.
type Markers struct {
	// Handoff is set after a successful handoff post: its end_reason.
	Handoff     bool      `json:"handoff"`
	HandoffEnd  string    `json:"handoff_end_reason,omitempty"`
	HandoffAt   time.Time `json:"handoff_at,omitzero"`
	Blocked     bool      `json:"blocked"`
	BlockedWhy  string    `json:"blocked_reason,omitempty"`
	BlockedCat  string    `json:"blocked_category,omitempty"`
	Disputes    []string  `json:"disputes,omitempty"`
	Replies     []string  `json:"replies,omitempty"`
	Pushes      []Push    `json:"pushes,omitempty"`
	ToolErrors  int       `json:"tool_errors"`
	ToolCalls   int       `json:"tool_calls"`
	BudgetNudge bool      `json:"budget_nudge"`
}

// Push records one push request.
type Push struct {
	Result  string    `json:"result"`
	HeadSHA string    `json:"head_sha,omitempty"`
	At      time.Time `json:"at"`
}

// PushCheck is the latest push_check result the runner forwarded.
type PushCheck struct {
	HeadSHA string        `json:"head_sha"`
	Result  string        `json:"result"` // pass, fail
	Checks  []CheckResult `json:"checks,omitempty"`
}

// StopState is the stop hook's memory.
type StopState struct {
	Attempts        int    `json:"attempts"`
	Consecutive     int    `json:"consecutive"`
	SameCount       int    `json:"same_count"`
	LastFingerprint string `json:"last_fingerprint,omitempty"`
	HandoffNags     int    `json:"handoff_nags"`
	InternalErrors  int    `json:"internal_errors"`
	Outcome         string `json:"outcome,omitempty"`
	LastReport      *Report
}

// Usage is what the session has used so far.
type Usage struct {
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	Turns        int       `json:"turns"`
	Started      time.Time `json:"started"`
}

// Total is input plus output tokens.
func (u Usage) Total() int64 { return u.InputTokens + u.OutputTokens }

// State is one session's hook state. It is safe for concurrent use.
type State struct {
	mu        sync.Mutex
	sessionID string
	markers   Markers
	stop      StopState
	pushCheck *PushCheck
	usage     Usage
	handoff   *Handoff // the agent's own handoff (from its handoff tool)
	draft     *Handoff // the stop hook's draft Blocked handoff
}

// NewState returns an empty state for a session.
func NewState(sessionID string) *State {
	return &State{sessionID: sessionID, usage: Usage{Started: time.Now()}}
}

// SessionID returns the session id.
func (s *State) SessionID() string { s.mu.Lock(); defer s.mu.Unlock(); return s.sessionID }

// Markers returns a copy of the markers.
func (s *State) Markers() Markers {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.markers
	m.Disputes = append([]string(nil), m.Disputes...)
	m.Replies = append([]string(nil), m.Replies...)
	m.Pushes = append([]Push(nil), m.Pushes...)
	return m
}

// UpdateMarkers changes the markers under the lock.
func (s *State) UpdateMarkers(fn func(*Markers)) { s.mu.Lock(); fn(&s.markers); s.mu.Unlock() }

// Stop returns a copy of the stop state.
func (s *State) Stop() StopState { s.mu.Lock(); defer s.mu.Unlock(); return s.stop }

// SetPushCheck records the latest push_check result (forwarded by the runner).
func (s *State) SetPushCheck(pc *PushCheck) { s.mu.Lock(); s.pushCheck = pc; s.mu.Unlock() }

// PushCheck returns the latest push_check result, or nil.
func (s *State) PushCheck() *PushCheck { s.mu.Lock(); defer s.mu.Unlock(); return s.pushCheck }

// AddUsage adds one model turn's usage.
func (s *State) AddUsage(input, output int64) {
	s.mu.Lock()
	s.usage.InputTokens += input
	s.usage.OutputTokens += output
	s.usage.Turns++
	s.mu.Unlock()
}

// Usage returns the usage so far.
func (s *State) Usage() Usage { s.mu.Lock(); defer s.mu.Unlock(); return s.usage }

// SetHandoff stores the agent's own handoff and sets the handoff marker.
func (s *State) SetHandoff(h *Handoff) {
	s.mu.Lock()
	s.handoff = h
	s.markers.Handoff, s.markers.HandoffEnd, s.markers.HandoffAt = true, h.EndReason, time.Now().UTC()
	s.mu.Unlock()
}

// Handoff returns the agent's own handoff, or nil.
func (s *State) Handoff() *Handoff { s.mu.Lock(); defer s.mu.Unlock(); return s.handoff }

// Draft returns the stop hook's draft Blocked handoff, or nil.
func (s *State) Draft() *Handoff { s.mu.Lock(); defer s.mu.Unlock(); return s.draft }

func (s *State) setDraft(h *Handoff) { s.mu.Lock(); s.draft = h; s.mu.Unlock() }

func (s *State) withStop(fn func(*StopState)) { s.mu.Lock(); fn(&s.stop); s.mu.Unlock() }

// Snapshot is the state mirrored to /work/.factory/stop_state.json for people
// debugging a run. The hooks never read it back.
func (s *State) Snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]any{"session_id": s.sessionID, "markers": s.markers, "stop": s.stop,
		"push_check": s.pushCheck, "usage": s.usage}
}
