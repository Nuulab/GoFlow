package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

func sortStrings(s []string) { slices.Sort(s) }

// Log writes the hooks' JSON lines to files in Dir (for example
// /work/.factory/logs, or /tmp/factory/logs when the worktree is read-only). A nil Log
// discards everything. Errors are swallowed: a logger never affects a run.
type Log struct {
	Dir string
	mu  sync.Mutex
}

// NewLog returns a Log writing to dir, falling back to fallback when dir
// cannot be created.
func NewLog(dir, fallback string) *Log {
	if err := os.MkdirAll(dir, 0o755); err != nil && fallback != "" {
		if os.MkdirAll(fallback, 0o755) == nil {
			dir = fallback
		}
	}
	return &Log{Dir: dir}
}

// Write appends one JSON line with a time stamp to file.
func (l *Log) Write(file string, v map[string]any) {
	if l == nil || l.Dir == "" {
		return
	}
	line := map[string]any{"time": time.Now().UTC().Format(time.RFC3339Nano)}
	for k, x := range v {
		line[k] = x
	}
	data, err := json.Marshal(line)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(filepath.Join(l.Dir, file), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
	_ = f.Close()
}

// Mirror writes v to file (replacing it), for people debugging a run.
func (l *Log) Mirror(file string, v any) {
	if l == nil || l.Dir == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = WriteJSONAtomic(filepath.Join(l.Dir, file), v, 0o644)
}

// Files lists the log files written so far.
func (l *Log) Files() []string {
	if l == nil || l.Dir == "" {
		return nil
	}
	m, _ := filepath.Glob(filepath.Join(l.Dir, "*.jsonl"))
	return m
}

// Budget is the job's budget for the nudge (zero fields are not checked).
type Budget struct {
	Tokens   int64
	Turns    int
	Duration time.Duration
}

// ToolLog is the PostToolUse logger. It never blocks. It writes tools.jsonl,
// sets the markers from successful calls only, and returns the 90% budget
// nudge once per session.
type ToolLog struct {
	State *State
	Log   *Log
	// Tool names that set markers (the local tools and their MCP forms).
	HandoffTools []string // submit_handoff, mcp__factory__post_handoff
	BlockedTools []string // report_blocked, mcp__factory__report_blocked
	DisputeTools []string // mcp__factory__dispute_finding
	ReplyTools   []string // mcp__factory__reply_review_thread
	PushTools    []string // mcp__factory__request_push
	Budget       Budget
	Now          func() time.Time
}

// NewToolLog returns a ToolLog with the factory's tool names.
func NewToolLog(st *State, log *Log, b Budget) *ToolLog {
	return &ToolLog{State: st, Log: log, Budget: b,
		HandoffTools: []string{"submit_handoff", "mcp__factory__post_handoff"},
		BlockedTools: []string{"report_blocked", "mcp__factory__report_blocked"},
		DisputeTools: []string{"mcp__factory__dispute_finding"},
		ReplyTools:   []string{"mcp__factory__reply_review_thread"},
		PushTools:    []string{"mcp__factory__request_push"},
	}
}

// PostToolUse implements PostToolHook.
func (t *ToolLog) PostToolUse(_ context.Context, call ToolCall, out string, err error) string {
	t.Log.Write("tools.jsonl", map[string]any{"session": call.SessionID, "tool": call.Tool,
		"summary": Summarize(call), "error": err != nil, "response_bytes": len(out)})
	if t.State == nil {
		return ""
	}
	var in map[string]any
	_ = json.Unmarshal(call.Input, &in)
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	t.State.UpdateMarkers(func(m *Markers) {
		m.ToolCalls++
		if err != nil {
			m.ToolErrors++
		}
	})
	if err == nil {
		switch {
		case slices.Contains(t.HandoffTools, call.Tool):
			end := ""
			if h, ok := in["handoff"].(map[string]any); ok {
				end = str(h, "end_reason")
			} else {
				end = str(in, "end_reason")
			}
			t.State.UpdateMarkers(func(m *Markers) { m.Handoff, m.HandoffEnd, m.HandoffAt = true, end, t.now() })
		case slices.Contains(t.BlockedTools, call.Tool):
			t.State.UpdateMarkers(func(m *Markers) {
				m.Blocked, m.BlockedWhy, m.BlockedCat = true, str(in, "reason"), str(in, "category")
			})
		case slices.Contains(t.DisputeTools, call.Tool):
			if k := str(in, "finding_key"); k != "" {
				t.State.UpdateMarkers(func(m *Markers) { m.Disputes = append(m.Disputes, k) })
			}
		case slices.Contains(t.ReplyTools, call.Tool):
			if k := str(in, "thread_id"); k != "" {
				t.State.UpdateMarkers(func(m *Markers) { m.Replies = append(m.Replies, k) })
			}
		}
	}
	if slices.Contains(t.PushTools, call.Tool) {
		res := "ok"
		if err != nil {
			res = "error"
		}
		var o map[string]any
		_ = json.Unmarshal([]byte(out), &o)
		t.State.UpdateMarkers(func(m *Markers) {
			m.Pushes = append(m.Pushes, Push{Result: res, HeadSHA: str(o, "head_sha"), At: t.now()})
		})
	}
	return t.nudge()
}

func (t *ToolLog) now() time.Time {
	if t.Now != nil {
		return t.Now().UTC()
	}
	return time.Now().UTC()
}

// nudge returns the one budget warning when any measure reaches 90%.
func (t *ToolLog) nudge() string {
	if t.State.Markers().BudgetNudge {
		return ""
	}
	u := t.State.Usage()
	var what []string
	if t.Budget.Tokens > 0 && float64(u.Total()) >= 0.9*float64(t.Budget.Tokens) {
		what = append(what, "tokens")
	}
	if t.Budget.Turns > 0 && float64(u.Turns) >= 0.9*float64(t.Budget.Turns) {
		what = append(what, "turns")
	}
	if t.Budget.Duration > 0 && !u.Started.IsZero() && float64(t.now().Sub(u.Started)) >= 0.9*float64(t.Budget.Duration) {
		what = append(what, "minutes")
	}
	if len(what) == 0 {
		return ""
	}
	t.State.UpdateMarkers(func(m *Markers) { m.BudgetNudge = true })
	return fmt.Sprintf("You have used 90%% of your %s. Finish the smallest useful unit, commit, and post your handoff.", strings.Join(what, ", "))
}
