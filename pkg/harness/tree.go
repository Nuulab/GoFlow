package harness

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/core"
)

// EntryKind classifies a node in the session tree.
type EntryKind string

const (
	EntryMessage     EntryKind = "message"
	EntryCompaction  EntryKind = "compaction"
	EntryModelSwitch EntryKind = "model_switch"
	EntryLabel       EntryKind = "label"
)

// Entry is one immutable node in a tree-structured JSONL session.
type Entry struct {
	ID         string            `json:"id"`
	ParentID   string            `json:"parent_id,omitempty"`
	Kind       EntryKind         `json:"kind"`
	Timestamp  time.Time         `json:"timestamp"`
	Message    *core.ChatMessage `json:"message,omitempty"`
	Model      string            `json:"model,omitempty"`
	Usage      *core.Usage       `json:"usage,omitempty"`
	Summary    string            `json:"summary,omitempty"`
	KeepRecent int               `json:"keep_recent,omitempty"`
	Label      string            `json:"label,omitempty"`
}

// TreeSession stores conversation history as an append-only tree persisted to JSONL.
// Branching moves the active LeafID to any existing entry without deleting history.
type TreeSession struct {
	mu       sync.RWMutex
	id       string
	path     string
	leafID   string
	entries  []Entry
	byID     map[string]int
	children map[string][]string
}

// OpenTreeSession loads an existing JSONL session from path, or creates a new one.
// Passing an empty path creates a fast in-memory session.
func OpenTreeSession(path string) (*TreeSession, error) {
	ts := &TreeSession{
		id:       newEntryID("ses"),
		path:     path,
		byID:     make(map[string]int),
		children: make(map[string][]string),
	}
	if path == "" {
		return ts, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return ts, nil
	}
	if err != nil {
		return nil, fmt.Errorf("harness: open session %s: %w", path, err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e Entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("harness: parse session %s: %w", path, err)
		}
		ts.indexLocked(e)
		ts.leafID = e.ID
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("harness: read session %s: %w", path, err)
	}
	return ts, nil
}

func (ts *TreeSession) indexLocked(e Entry) {
	idx := len(ts.entries)
	ts.entries = append(ts.entries, e)
	ts.byID[e.ID] = idx
	ts.children[e.ParentID] = append(ts.children[e.ParentID], e.ID)
}

// ID returns the session identifier.
func (ts *TreeSession) ID() string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.id
}

// Path returns the JSONL backing file path (empty for in-memory sessions).
func (ts *TreeSession) Path() string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.path
}

// LeafID returns the active branch tip ID (empty when the session has no entries).
func (ts *TreeSession) LeafID() string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.leafID
}

// Append adds a new entry as a child of the current LeafID, persists it if backed
// by a JSONL file, and advances LeafID.
func (ts *TreeSession) Append(e Entry) (Entry, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	if e.ID == "" {
		e.ID = newEntryID("e")
	}
	if e.ParentID == "" {
		e.ParentID = ts.leafID
	}
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	if ts.path != "" {
		if err := os.MkdirAll(filepath.Dir(ts.path), 0o755); err != nil {
			return Entry{}, fmt.Errorf("harness: create session dir: %w", err)
		}
		f, err := os.OpenFile(ts.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return Entry{}, fmt.Errorf("harness: open session for append: %w", err)
		}
		raw, err := json.Marshal(e)
		if err != nil {
			_ = f.Close()
			return Entry{}, fmt.Errorf("harness: marshal entry: %w", err)
		}
		raw = append(raw, '\n')
		_, werr := f.Write(raw)
		cerr := f.Close()
		if werr != nil {
			return Entry{}, fmt.Errorf("harness: write entry: %w", werr)
		}
		if cerr != nil {
			return Entry{}, fmt.Errorf("harness: close session file: %w", cerr)
		}
	}
	ts.indexLocked(e)
	ts.leafID = e.ID
	return e, nil
}

// AppendMessage appends a ChatMessage to the active branch.
func (ts *TreeSession) AppendMessage(msg core.ChatMessage, model string, usage *core.Usage) (Entry, error) {
	cp := msg
	return ts.Append(Entry{
		Kind:    EntryMessage,
		Message: &cp,
		Model:   model,
		Usage:   usage,
	})
}

// Branch moves the active leaf pointer to targetID (exact ID, unique prefix, or label).
// Passing "root" resets the leaf to empty so the next message starts a brand-new root branch.
func (ts *TreeSession) Branch(target string) (Entry, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	target = strings.TrimSpace(target)
	if target == "" {
		return Entry{}, errors.New("harness: branch target is required")
	}
	if target == "root" {
		ts.leafID = ""
		return Entry{}, nil
	}
	// Exact ID match.
	if idx, ok := ts.byID[target]; ok {
		ts.leafID = ts.entries[idx].ID
		return ts.entries[idx], nil
	}
	// Label match (newest first).
	for i := len(ts.entries) - 1; i >= 0; i-- {
		if ts.entries[i].Label != "" && strings.EqualFold(ts.entries[i].Label, target) {
			ts.leafID = ts.entries[i].ID
			return ts.entries[i], nil
		}
	}
	// Unique prefix match.
	var matches []int
	for i, e := range ts.entries {
		if strings.HasPrefix(e.ID, target) {
			matches = append(matches, i)
		}
	}
	if len(matches) == 1 {
		e := ts.entries[matches[0]]
		ts.leafID = e.ID
		return e, nil
	}
	if len(matches) > 1 {
		return Entry{}, fmt.Errorf("harness: ambiguous branch prefix %q (%d matches)", target, len(matches))
	}
	return Entry{}, fmt.Errorf("harness: branch target %q not found", target)
}

// Entries returns a snapshot copy of all entries in insertion order.
func (ts *TreeSession) Entries() []Entry {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	out := make([]Entry, len(ts.entries))
	copy(out, ts.entries)
	return out
}

// ActivePath returns entries from the root down to the current LeafID.
func (ts *TreeSession) ActivePath() []Entry {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.pathToLocked(ts.leafID)
}

func (ts *TreeSession) pathToLocked(leaf string) []Entry {
	if leaf == "" {
		return nil
	}
	var rev []Entry
	cur := leaf
	seen := make(map[string]bool)
	for cur != "" && !seen[cur] {
		seen[cur] = true
		idx, ok := ts.byID[cur]
		if !ok {
			break
		}
		e := ts.entries[idx]
		rev = append(rev, e)
		cur = e.ParentID
	}
	// Reverse to root -> leaf order.
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// Messages builds the prompt message slice for the active branch, honoring the
// most recent compaction entry along the path so compacted context stays small.
func (ts *TreeSession) Messages() []core.ChatMessage {
	ts.mu.RLock()
	defer ts.mu.RUnlock()

	path := ts.pathToLocked(ts.leafID)
	if len(path) == 0 {
		return nil
	}

	// Find the most recent compaction node on this path.
	compIdx := -1
	for i := len(path) - 1; i >= 0; i-- {
		if path[i].Kind == EntryCompaction {
			compIdx = i
			break
		}
	}

	var msgs []core.ChatMessage
	if compIdx >= 0 {
		c := path[compIdx]
		msgs = append(msgs, core.ChatMessage{
			Role:    core.RoleUser,
			Content: "[Compacted earlier conversation summary]\n" + c.Summary,
		})
		if c.KeepRecent > 0 {
			var prior []core.ChatMessage
			for i := 0; i < compIdx; i++ {
				if path[i].Kind == EntryMessage && path[i].Message != nil {
					prior = append(prior, *path[i].Message)
				}
			}
			if len(prior) > c.KeepRecent {
				prior = prior[len(prior)-c.KeepRecent:]
			}
			msgs = append(msgs, prior...)
		}
		for i := compIdx + 1; i < len(path); i++ {
			if path[i].Kind == EntryMessage && path[i].Message != nil {
				msgs = append(msgs, *path[i].Message)
			}
		}
		return msgs
	}

	for _, e := range path {
		if e.Kind == EntryMessage && e.Message != nil {
			msgs = append(msgs, *e.Message)
		}
	}
	return msgs
}

// TotalUsage sums token usage recorded across the active path.
func (ts *TreeSession) TotalUsage() core.Usage {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	var total core.Usage
	for _, e := range ts.pathToLocked(ts.leafID) {
		if e.Usage != nil {
			total = total.Add(*e.Usage)
		}
	}
	return total
}

// EstimatedContextTokens approximates token count for the active Messages slice (~4 chars/token).
func (ts *TreeSession) EstimatedContextTokens() int {
	msgs := ts.Messages()
	chars := 0
	for _, m := range msgs {
		chars += len(m.Content) + 16
		for _, tc := range m.ToolCalls {
			chars += len(tc.Name) + len(tc.Arguments) + 12
		}
	}
	return chars / 4
}

// RenderTree renders the full session tree in a human-readable ASCII/Unicode outline.
func (ts *TreeSession) RenderTree() string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()

	if len(ts.entries) == 0 {
		return "(empty session)"
	}
	var b strings.Builder
	var walk func(parentID, prefix string)
	walk = func(parentID, prefix string) {
		kids := ts.children[parentID]
		for i, id := range kids {
			last := i == len(kids)-1
			branch := "├─ "
			nextPrefix := prefix + "│  "
			if last {
				branch = "└─ "
				nextPrefix = prefix + "   "
			}
			e := ts.entries[ts.byID[id]]
			marker := " "
			if id == ts.leafID {
				marker = "*"
			}
			fmt.Fprintf(&b, "%s%s%s %s %s\n", prefix, branch, marker, e.ID, summarizeEntry(e))
			walk(id, nextPrefix)
		}
	}
	walk("", "")
	return strings.TrimRight(b.String(), "\n")
}

func summarizeEntry(e Entry) string {
	switch e.Kind {
	case EntryCompaction:
		return fmt.Sprintf("[compact keep=%d] %s", e.KeepRecent, clipOneLine(e.Summary, 60))
	case EntryModelSwitch:
		return fmt.Sprintf("[model -> %s]", e.Model)
	case EntryLabel:
		return fmt.Sprintf("[label: %s]", e.Label)
	case EntryMessage:
		if e.Message == nil {
			return "[message]"
		}
		role := string(e.Message.Role)
		if len(e.Message.ToolCalls) > 0 && strings.TrimSpace(e.Message.Content) == "" {
			names := make([]string, len(e.Message.ToolCalls))
			for i, tc := range e.Message.ToolCalls {
				names[i] = tc.Name
			}
			return fmt.Sprintf("%s: calls(%s)", role, strings.Join(names, ", "))
		}
		if e.Message.Role == core.RoleTool && e.Message.ToolName != "" {
			return fmt.Sprintf("tool(%s): %s", e.Message.ToolName, clipOneLine(e.Message.Content, 56))
		}
		return fmt.Sprintf("%s: %s", role, clipOneLine(e.Message.Content, 60))
	default:
		return string(e.Kind)
	}
}

func clipOneLine(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
	if len(s) <= max {
		return s
	}
	if max <= 1 {
		return s[:max]
	}
	return s[:max-1] + "…"
}

func newEntryID(prefix string) string {
	var buf [4]byte
	_, _ = rand.Read(buf[:])
	return prefix + "_" + hex.EncodeToString(buf[:])
}
