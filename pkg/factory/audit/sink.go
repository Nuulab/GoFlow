package audit

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Sink stores chained events and checkpoints. It must keep events in the
// order they were appended and never change one. Log serialises writes
// within one process; a sink shared by several processes must serialise
// Append per chain itself (for example with a per-chain database lock).
type Sink interface {
	// Append stores e, already chained.
	Append(ctx context.Context, e Event) error
	// Head returns the newest event of a chain; ok is false for a chain
	// with no event.
	Head(ctx context.Context, chainKey string) (e Event, ok bool, err error)
	// Events returns a chain's events with ChainSeq >= fromSeq, in order.
	Events(ctx context.Context, chainKey string, fromSeq uint64) ([]Event, error)
	// Chains lists the chain keys, sorted.
	Chains(ctx context.Context) ([]string, error)
	// AppendCheckpoint stores a signed checkpoint.
	AppendCheckpoint(ctx context.Context, c Checkpoint) error
	// Checkpoints returns a chain's checkpoints, oldest first.
	Checkpoints(ctx context.Context, chainKey string) ([]Checkpoint, error)
}

/* ───────────────────────── memory ───────────────────────── */

// MemorySink keeps everything in memory. It is safe for concurrent use.
type MemorySink struct {
	mu     sync.RWMutex
	events map[string][]Event
	cps    map[string][]Checkpoint
}

// NewMemorySink returns an empty memory sink.
func NewMemorySink() *MemorySink {
	return &MemorySink{events: map[string][]Event{}, cps: map[string][]Checkpoint{}}
}

func (m *MemorySink) Append(_ context.Context, e Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events[e.ChainKey] = append(m.events[e.ChainKey], e)
	return nil
}

func (m *MemorySink) Head(_ context.Context, chainKey string) (Event, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ev := m.events[chainKey]
	if len(ev) == 0 {
		return Event{}, false, nil
	}
	return ev[len(ev)-1], true, nil
}

func (m *MemorySink) Events(_ context.Context, chainKey string, fromSeq uint64) ([]Event, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Event
	for _, e := range m.events[chainKey] {
		if e.ChainSeq >= fromSeq {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *MemorySink) Chains(context.Context) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return sortedKeys(m.events), nil
}

func (m *MemorySink) AppendCheckpoint(_ context.Context, c Checkpoint) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cps[c.ChainKey] = append(m.cps[c.ChainKey], c)
	return nil
}

func (m *MemorySink) Checkpoints(_ context.Context, chainKey string) ([]Checkpoint, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]Checkpoint(nil), m.cps[chainKey]...), nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

/* ───────────────────────── JSON Lines files ───────────────────────── */

// FileSink appends events to <dir>/events.jsonl and checkpoints to
// <dir>/checkpoints.jsonl (mode 0600), one JSON object per line. It keeps
// only each chain's head in memory and scans the file to read events.
type FileSink struct {
	dir string
	// Sync makes every append fsync the file before it returns.
	Sync bool

	mu    sync.Mutex
	heads map[string]Event
}

// Event and checkpoint file names inside a FileSink directory.
const (
	EventsFile      = "events.jsonl"
	CheckpointsFile = "checkpoints.jsonl"
)

// OpenFileSink opens (creating when needed) a file sink in dir and reads
// the chains' heads.
func OpenFileSink(dir string) (*FileSink, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &FileSink{dir: dir, heads: map[string]Event{}}
	err := s.scan(EventsFile, func(raw []byte) error {
		e, err := decodeEvent(raw)
		if err != nil {
			return err
		}
		s.heads[e.ChainKey] = e
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Dir returns the sink's directory.
func (s *FileSink) Dir() string { return s.dir }

func (s *FileSink) appendLine(name string, v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, name), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	if s.Sync {
		if err := f.Sync(); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}

func (s *FileSink) scan(name string, fn func(raw []byte) error) error {
	f, err := os.Open(filepath.Join(s.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return scanLines(f, fn)
}

func scanLines(r io.Reader, fn func(raw []byte) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	n := 0
	for sc.Scan() {
		n++
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		if err := fn(raw); err != nil {
			return fmt.Errorf("audit: line %d: %w", n, err)
		}
	}
	return sc.Err()
}

func (s *FileSink) Append(_ context.Context, e Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.appendLine(EventsFile, e); err != nil {
		return err
	}
	s.heads[e.ChainKey] = e
	return nil
}

func (s *FileSink) Head(_ context.Context, chainKey string) (Event, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.heads[chainKey]
	return e, ok, nil
}

func (s *FileSink) Events(_ context.Context, chainKey string, fromSeq uint64) ([]Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Event
	err := s.scan(EventsFile, func(raw []byte) error {
		e, err := decodeEvent(raw)
		if err != nil {
			return err
		}
		if e.ChainKey == chainKey && e.ChainSeq >= fromSeq {
			out = append(out, e)
		}
		return nil
	})
	return out, err
}

func (s *FileSink) Chains(context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sortedKeys(s.heads), nil
}

func (s *FileSink) AppendCheckpoint(_ context.Context, c Checkpoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendLine(CheckpointsFile, c)
}

func (s *FileSink) Checkpoints(_ context.Context, chainKey string) ([]Checkpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Checkpoint
	err := s.scan(CheckpointsFile, func(raw []byte) error {
		var c Checkpoint
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		if c.ChainKey == chainKey {
			out = append(out, c)
		}
		return nil
	})
	return out, err
}
