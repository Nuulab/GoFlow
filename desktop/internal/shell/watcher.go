package shell

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/factory"
)

// Notifier shows a native notification.
type Notifier interface {
	Notify(id, title, body string) error
}

// NotifierFunc adapts a function to Notifier.
type NotifierFunc func(id, title, body string) error

func (f NotifierFunc) Notify(id, title, body string) error { return f(id, title, body) }

// Watcher follows the factory's event stream and raises a notification for
// every "needs you" item: a t3 review waiting for a person, a blocked mission,
// a mission whose changes were requested.
type Watcher struct {
	Session  *Session
	Notifier Notifier
	// Client streams events; it must have no overall timeout.
	Client *http.Client
	// Retry is the wait before reconnecting (default 5s, doubling to 1m).
	Retry time.Duration

	mu   sync.Mutex
	seen map[string]bool
}

// Run streams until ctx ends, reconnecting after errors.
func (w *Watcher) Run(ctx context.Context) {
	wait := w.Retry
	if wait <= 0 {
		wait = 5 * time.Second
	}
	for ctx.Err() == nil {
		err := w.stream(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			wait = w.Retry
			if wait <= 0 {
				wait = 5 * time.Second
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if wait < time.Minute {
			wait *= 2
		}
	}
}

func (w *Watcher) stream(ctx context.Context) error {
	server, token, err := w.Session.credentials()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/api/factory/v1/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	client := w.Client
	if client == nil {
		client = &http.Client{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("events: %s", resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		if rest, ok := strings.CutPrefix(line, "data:"); ok {
			data.WriteString(strings.TrimPrefix(rest, " "))
			continue
		}
		if line != "" || data.Len() == 0 {
			continue
		}
		var e factory.Event
		if json.Unmarshal([]byte(data.String()), &e) == nil {
			w.handle(e)
		}
		data.Reset()
	}
	return sc.Err()
}

// handle turns one event into at most one notification.
func (w *Watcher) handle(e factory.Event) {
	raw, _ := json.Marshal(e.Data)
	var id, title, body string
	switch e.Type {
	case factory.EventApprovalRequested:
		var a factory.Approval
		if json.Unmarshal(raw, &a) != nil || a.Status != factory.ApprovalPending {
			return
		}
		id = "approval:" + a.ID
		title = "Review needed"
		body = fmt.Sprintf("A t3 mission waits for one person's review of its receipt and diff (head %s).", shortHead(a.HeadSHA))
	case factory.EventMissionUpdated:
		var m factory.Mission
		if json.Unmarshal(raw, &m) != nil {
			return
		}
		switch m.Status {
		case factory.MissionBlocked:
			id = "blocked:" + m.ID + ":" + m.BlockedReason
			title = m.Key + " is blocked"
			body = m.BlockedReason
		case factory.MissionChangesRequested:
			id = "changes:" + m.ID + ":" + m.UpdatedAt.String()
			title = m.Key + ": changes requested"
			body = "Retry it once the change is clear."
		default:
			return
		}
	default:
		return
	}
	w.mu.Lock()
	if w.seen == nil {
		w.seen = map[string]bool{}
	}
	dup := w.seen[id]
	w.seen[id] = true
	w.mu.Unlock()
	if !dup && w.Notifier != nil {
		_ = w.Notifier.Notify(id, title, body)
	}
}

func shortHead(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
