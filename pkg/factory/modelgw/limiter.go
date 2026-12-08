package modelgw

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	// ErrQueueTimeout is a call that waited longer than the queue allows.
	ErrQueueTimeout = errors.New("queue_timeout")
	// ErrTokenConcurrency is a run token with too many calls in flight.
	ErrTokenConcurrency = errors.New("token_concurrency")
)

// Slot identifies who a call counts against.
type Slot struct {
	Team     string
	Route    string
	Token    string
	Priority int // 0, 1 or 2; lower is served first
}

// Limiter bounds in-flight upstream calls per team and per route, and
// orders waiting calls with a priority queue: three classes, first in first
// out within a class, and aging (a call that has waited Aging moves up one
// class, so class 2 never starves). Calls per run token are capped without
// queueing.
type Limiter struct {
	mu        sync.Mutex
	teamMax   int
	tokenMax  int
	routeMax  map[string]int
	aging     time.Duration
	maxWait   time.Duration
	team      map[string]int
	route     map[string]int
	token     map[string]int
	waiters   []*waiter
	seq       uint64
	now       func() time.Time
	teamLimit func(team string) int
}

type waiter struct {
	slot  Slot
	since time.Time
	seq   uint64
	ready chan struct{}
	done  bool
}

// LimiterConfig configures a Limiter.
type LimiterConfig struct {
	TeamMaxInFlight  int            // per team (default 8)
	TokenMaxInFlight int            // per run token (default 4)
	RouteMaxInFlight map[string]int // per route (0 or missing: no route cap)
	Aging            time.Duration  // default 60 s
	MaxWait          time.Duration  // default 900 s
	// TeamLimit overrides TeamMaxInFlight per team (a workspace cap); 0 keeps it.
	TeamLimit func(team string) int
}

// NewLimiter returns a Limiter.
func NewLimiter(c LimiterConfig) *Limiter {
	if c.TeamMaxInFlight <= 0 {
		c.TeamMaxInFlight = 8
	}
	if c.TokenMaxInFlight <= 0 {
		c.TokenMaxInFlight = 4
	}
	if c.Aging <= 0 {
		c.Aging = 60 * time.Second
	}
	if c.MaxWait <= 0 {
		c.MaxWait = 900 * time.Second
	}
	rm := map[string]int{}
	for k, v := range c.RouteMaxInFlight {
		rm[k] = v
	}
	return &Limiter{teamMax: c.TeamMaxInFlight, tokenMax: c.TokenMaxInFlight, routeMax: rm, aging: c.Aging, maxWait: c.MaxWait,
		team: map[string]int{}, route: map[string]int{}, token: map[string]int{}, now: time.Now, teamLimit: c.TeamLimit}
}

func (l *Limiter) teamCap(team string) int {
	if l.teamLimit != nil {
		if v := l.teamLimit(team); v > 0 {
			return v
		}
	}
	return l.teamMax
}

func (l *Limiter) free(s Slot) bool {
	if l.team[s.Team] >= l.teamCap(s.Team) {
		return false
	}
	if max := l.routeMax[s.Route]; max > 0 && l.route[s.Route] >= max {
		return false
	}
	return true
}

func (l *Limiter) take(s Slot) {
	l.team[s.Team]++
	l.route[s.Route]++
}

// Acquire waits for a team and route slot. It returns a release func (call
// it exactly once), the time spent queued, and ErrTokenConcurrency,
// ErrQueueTimeout or the context's error.
func (l *Limiter) Acquire(ctx context.Context, s Slot) (func(), time.Duration, error) {
	l.mu.Lock()
	if s.Token != "" && l.token[s.Token] >= l.tokenMax {
		l.mu.Unlock()
		return nil, 0, ErrTokenConcurrency
	}
	l.token[s.Token]++
	start := l.now()
	if len(l.waiters) == 0 && l.free(s) {
		l.take(s)
		l.mu.Unlock()
		return l.releaser(s), 0, nil
	}
	l.seq++
	w := &waiter{slot: s, since: start, seq: l.seq, ready: make(chan struct{})}
	l.waiters = append(l.waiters, w)
	l.dispatchLocked()
	l.mu.Unlock()

	timer := time.NewTimer(l.maxWait)
	defer timer.Stop()
	var err error
	select {
	case <-w.ready:
		return l.releaser(s), l.now().Sub(start), nil
	case <-timer.C:
		err = ErrQueueTimeout
	case <-ctx.Done():
		err = ctx.Err()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if w.done { // dispatched while we were giving up: hand the slot back
		l.releaseLocked(s)
	} else {
		l.removeLocked(w)
	}
	l.token[s.Token]--
	if l.token[s.Token] <= 0 {
		delete(l.token, s.Token)
	}
	l.dispatchLocked()
	return nil, l.now().Sub(start), err
}

func (l *Limiter) releaser(s Slot) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.releaseLocked(s)
			l.token[s.Token]--
			if l.token[s.Token] <= 0 {
				delete(l.token, s.Token)
			}
			l.dispatchLocked()
		})
	}
}

func (l *Limiter) releaseLocked(s Slot) {
	l.team[s.Team]--
	if l.team[s.Team] <= 0 {
		delete(l.team, s.Team)
	}
	l.route[s.Route]--
	if l.route[s.Route] <= 0 {
		delete(l.route, s.Route)
	}
}

func (l *Limiter) removeLocked(w *waiter) {
	for i, x := range l.waiters {
		if x == w {
			l.waiters = append(l.waiters[:i], l.waiters[i+1:]...)
			return
		}
	}
}

// class is a waiter's effective priority class after aging.
func (l *Limiter) class(w *waiter, now time.Time) int {
	c := w.slot.Priority - int(now.Sub(w.since)/l.aging)
	if c < 0 {
		c = 0
	}
	return c
}

// dispatchLocked hands free slots to waiters in priority order. A waiter
// whose team or route is full is skipped, so one busy route does not hold
// up calls on another.
func (l *Limiter) dispatchLocked() {
	if len(l.waiters) == 0 {
		return
	}
	now := l.now()
	sort.SliceStable(l.waiters, func(i, j int) bool {
		ci, cj := l.class(l.waiters[i], now), l.class(l.waiters[j], now)
		if ci != cj {
			return ci < cj
		}
		return l.waiters[i].seq < l.waiters[j].seq
	})
	kept := l.waiters[:0]
	for _, w := range l.waiters {
		if l.free(w.slot) {
			l.take(w.slot)
			w.done = true
			close(w.ready)
			continue
		}
		kept = append(kept, w)
	}
	l.waiters = kept
}

// Headroom is a snapshot for operators.
type Headroom struct {
	InFlightByTeam  map[string]int `json:"in_flight_by_team"`
	InFlightByRoute map[string]int `json:"in_flight_by_route"`
	QueuedByClass   [3]int         `json:"queued_by_class"`
}

// Snapshot returns the current in-flight counts and queue depth.
func (l *Limiter) Snapshot() Headroom {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := Headroom{InFlightByTeam: map[string]int{}, InFlightByRoute: map[string]int{}}
	for k, v := range l.team {
		h.InFlightByTeam[k] = v
	}
	for k, v := range l.route {
		h.InFlightByRoute[k] = v
	}
	now := l.now()
	for _, w := range l.waiters {
		h.QueuedByClass[min(l.class(w, now), 2)]++
	}
	return h
}
