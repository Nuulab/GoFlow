// Package notify sends GoFlow Factory's "needs you" notifications: an
// approval waiting, a blocked work order, an escalation, a parked delivery.
// A Notifier is one channel; Fanout sends one message to several, at most
// once per (event, channel).
//
// It provides email by SMTP submission with STARTTLS required (the
// build-host path; Amazon SES is left to an SMTP endpoint or a custom
// Notifier), Slack and Microsoft Teams incoming webhooks (Teams through a
// Workflows webhook posting an Adaptive Card), idempotency per (event,
// channel), Slack's 429 Retry-After honoured, and quiet hours that hold everything but high and critical items. A
// message carries the item's title, its key and a link, never a
// description, a diff or code.
//
// The package does not depend on the factory root.
package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Severity orders messages; high and critical go through quiet hours.
type Severity string

const (
	SeverityInfo     Severity = "info"
	SeverityNormal   Severity = "normal"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

// Message is one notification.
type Message struct {
	// EventID makes the send idempotent per channel (Fanout).
	EventID  string   `json:"event_id,omitempty"`
	Kind     string   `json:"kind"`
	Severity Severity `json:"severity,omitempty"`
	Subject  string   `json:"subject"` // email subject, card title
	Text     string   `json:"text"`    // plain-text body
	Title    string   `json:"title,omitempty"`
	Key      string   `json:"key,omitempty"`
	URL      string   `json:"url,omitempty"` // the item in the console
	// To overrides an email Notifier's recipients for this message.
	To []string `json:"to,omitempty"`
}

// Notifier is one channel.
type Notifier interface {
	Name() string
	Notify(ctx context.Context, m Message) error
}

// RetryableError carries a wait the sender asked for (Slack 429).
type RetryableError struct {
	Channel    string
	Status     int
	RetryAfter time.Duration
	Err        error
}

func (e *RetryableError) Error() string {
	return fmt.Sprintf("notify %s: retry after %s: %v", e.Channel, e.RetryAfter, e.Err)
}
func (e *RetryableError) Unwrap() error { return e.Err }

// Deduper records which (event, channel) pairs were sent.
type Deduper interface {
	// Claim returns true the first time key is claimed.
	Claim(ctx context.Context, key string) (bool, error)
	// Release forgets a claim whose send failed, so a retry sends.
	Release(ctx context.Context, key string) error
}

// MemoryDedupe is an in-process Deduper (use a database row in production:
// one unique row per event, person and channel).
type MemoryDedupe struct {
	mu   sync.Mutex
	seen map[string]bool
}

// NewMemoryDedupe returns an empty MemoryDedupe.
func NewMemoryDedupe() *MemoryDedupe { return &MemoryDedupe{seen: map[string]bool{}} }

func (d *MemoryDedupe) Claim(_ context.Context, key string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.seen[key] {
		return false, nil
	}
	d.seen[key] = true
	return true, nil
}

func (d *MemoryDedupe) Release(_ context.Context, key string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.seen, key)
	return nil
}

// QuietHours hold non-urgent messages between Start and End (local clock of
// Location; End may be before Start to span midnight).
type QuietHours struct {
	Start, End time.Duration // since midnight, e.g. 22h and 7h
	Location   *time.Location
}

// Active reports whether t is inside the quiet hours.
func (q QuietHours) Active(t time.Time) bool {
	if q.Start == q.End {
		return false
	}
	loc := q.Location
	if loc == nil {
		loc = time.UTC
	}
	t = t.In(loc)
	d := time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second
	if q.Start < q.End {
		return d >= q.Start && d < q.End
	}
	return d >= q.Start || d < q.End
}

// ErrQuietHours is returned for a message held by quiet hours: requeue it
// for after End (or fold it into a digest).
var ErrQuietHours = errors.New("notify: held for quiet hours")

// Fanout sends a message to every Notifier that Route allows, concurrently,
// at most once per (EventID, channel).
type Fanout struct {
	Notifiers []Notifier
	// Dedupe makes sends idempotent; nil sends every time.
	Dedupe Deduper
	// Route decides whether a channel gets a message (the project's
	// notification routing); nil sends to all.
	Route func(m Message, channel string) bool
	// Quiet holds info and normal messages; high and critical go through.
	Quiet *QuietHours
	// Timeout bounds each channel's send (default 30 s).
	Timeout time.Duration
	Now     func() time.Time
}

// Name is "fanout".
func (f *Fanout) Name() string { return "fanout" }

// Notify sends m; the error joins every channel's failure.
func (f *Fanout) Notify(ctx context.Context, m Message) error {
	now := time.Now
	if f.Now != nil {
		now = f.Now
	}
	if f.Quiet != nil && m.Severity != SeverityHigh && m.Severity != SeverityCritical && f.Quiet.Active(now()) {
		return ErrQuietHours
	}
	timeout := f.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, n := range f.Notifiers {
		if f.Route != nil && !f.Route(m, n.Name()) {
			continue
		}
		wg.Add(1)
		go func(n Notifier) {
			defer wg.Done()
			err := f.sendOne(ctx, n, m, timeout)
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s: %w", n.Name(), err))
				mu.Unlock()
			}
		}(n)
	}
	wg.Wait()
	return errors.Join(errs...)
}

func (f *Fanout) sendOne(ctx context.Context, n Notifier, m Message, timeout time.Duration) error {
	key := ""
	if f.Dedupe != nil && m.EventID != "" {
		key = m.EventID + ":" + n.Name()
		first, err := f.Dedupe.Claim(ctx, key)
		if err != nil {
			return err
		}
		if !first {
			return nil
		}
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := n.Notify(cctx, m)
	if err != nil && key != "" {
		_ = f.Dedupe.Release(ctx, key)
	}
	return err
}

// Recorder is a Notifier that records messages, for tests.
type Recorder struct {
	Channel string
	mu      sync.Mutex
	Sent    []Message
	Err     error // returned by Notify when set
}

func (r *Recorder) Name() string {
	if r.Channel == "" {
		return "recorder"
	}
	return r.Channel
}

func (r *Recorder) Notify(_ context.Context, m Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Err != nil {
		return r.Err
	}
	r.Sent = append(r.Sent, m)
	return nil
}

// Messages returns a copy of what was sent.
func (r *Recorder) Messages() []Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Message(nil), r.Sent...)
}

// oneLine removes CR and LF (header and card safety).
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\r", " ", "\n", " ").Replace(s)), " ")
}
