package agenthost

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// Event kinds the host writes.
const (
	EventSessionStart = "session_start"
	EventStep         = "step"
	EventToolDenied   = "tool_denied"
	EventStop         = "stop"
	EventNudge        = "nudge"
	EventBlocked      = "blocked"
	EventHandoff      = "handoff"
	EventSessionEnd   = "session_end"
	EventError        = "error"
)

// Message kinds the runner sends on the socket.
const (
	MsgPushCheck = "push_check" // data: hooks.PushCheck
	MsgSignal    = "signal"     // data: {"signal": "wall_clock"|"fired"|"stop"}
)

// Event is one line of the event stream.
type Event struct {
	Seq  int64     `json:"seq"`
	Time time.Time `json:"time"`
	Run  string    `json:"run,omitempty"`
	Kind string    `json:"kind"`
	Data any       `json:"data,omitempty"`
}

// Message is one line the runner sends to the host.
type Message struct {
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data,omitempty"`
}

// EventStream writes JSON lines. It is safe for concurrent use; write
// errors are remembered, not returned (the session goes on without a
// listener).
type EventStream struct {
	mu   sync.Mutex
	w    io.Writer
	c    io.Closer
	conn net.Conn
	seq  int64
	run  string
	err  error
}

// OpenEvents connects to cfg.Socket, or appends to cfg.File, or discards.
func OpenEvents(cfg EventsConfig, run string) (*EventStream, error) {
	es := &EventStream{run: run, w: io.Discard}
	switch {
	case cfg.Socket != "":
		conn, err := net.DialTimeout("unix", cfg.Socket, 10*time.Second)
		if err != nil {
			return nil, err
		}
		es.w, es.c, es.conn = conn, conn, conn
	case cfg.File != "":
		f, err := os.OpenFile(cfg.File, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, err
		}
		es.w, es.c = f, f
	}
	return es, nil
}

// NewEventStream writes to w (tests).
func NewEventStream(w io.Writer, run string) *EventStream { return &EventStream{w: w, run: run} }

// Emit writes one event.
func (e *EventStream) Emit(kind string, data any) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seq++
	b, err := json.Marshal(Event{Seq: e.seq, Time: time.Now().UTC(), Run: e.run, Kind: kind, Data: data})
	if err != nil {
		return
	}
	if _, err := e.w.Write(append(b, '\n')); err != nil && e.err == nil {
		e.err = err
	}
}

// Listen reads the runner's messages from the socket until it closes and
// calls fn for each. It returns at once for a file or no stream.
func (e *EventStream) Listen(fn func(Message)) {
	if e == nil || e.conn == nil {
		return
	}
	sc := bufio.NewScanner(e.conn)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var m Message
		if json.Unmarshal(sc.Bytes(), &m) == nil && m.Kind != "" {
			fn(m)
		}
	}
}

// Close closes the stream (half-closing a socket for writes first, so the
// runner sees EOF after the last event).
func (e *EventStream) Close() error {
	if e == nil || e.c == nil {
		return nil
	}
	if uc, ok := e.conn.(*net.UnixConn); ok {
		_ = uc.CloseWrite()
		_ = uc.SetReadDeadline(time.Now().Add(2 * time.Second))
	}
	return e.c.Close()
}
