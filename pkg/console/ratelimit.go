package console

import (
	"sync"
	"time"
)

// limiter counts failed sign-ins per client IP in fixed windows that start at
// the first failure. Once an IP reaches max failures it is blocked until its
// window ends, even for the correct password.
type limiter struct {
	mu         sync.Mutex
	max        int
	window     time.Duration
	maxEntries int
	entries    map[string]*attemptWindow
	nextPrune  time.Time
}

type attemptWindow struct {
	start    time.Time
	failures int
}

func newLimiter(max int, window time.Duration, maxEntries int) *limiter {
	return &limiter{
		max:        max,
		window:     window,
		maxEntries: maxEntries,
		entries:    make(map[string]*attemptWindow),
	}
}

// blocked reports whether ip is currently rate limited and, if so, how long
// until it may try again.
func (l *limiter) blocked(ip string, now time.Time) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked(now, false)
	e, ok := l.entries[ip]
	if !ok {
		return 0, false
	}
	end := e.start.Add(l.window)
	if !now.Before(end) {
		delete(l.entries, ip)
		return 0, false
	}
	if e.failures >= l.max {
		return end.Sub(now), true
	}
	return 0, false
}

// fail records a failed attempt from ip. It reports whether ip is now over
// the limit (and for how long), which is only the case when more than max
// failures land in one window, e.g. from concurrent requests.
func (l *limiter) fail(ip string, now time.Time) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[ip]
	if ok && !now.Before(e.start.Add(l.window)) {
		ok = false
	}
	if !ok {
		if _, exists := l.entries[ip]; !exists && len(l.entries) >= l.maxEntries {
			l.pruneLocked(now, true)
			if len(l.entries) >= l.maxEntries {
				l.evictOldestLocked()
			}
		}
		e = &attemptWindow{start: now}
		l.entries[ip] = e
	}
	e.failures++
	if e.failures > l.max {
		return e.start.Add(l.window).Sub(now), true
	}
	return 0, false
}

// reset forgets ip's failures after a successful sign-in.
func (l *limiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, ip)
}

// pruneLocked drops expired windows. Unless forced it runs at most once per
// minute, keeping the per-attempt cost low.
func (l *limiter) pruneLocked(now time.Time, force bool) {
	if !force && now.Before(l.nextPrune) {
		return
	}
	l.nextPrune = now.Add(time.Minute)
	for ip, e := range l.entries {
		if !now.Before(e.start.Add(l.window)) {
			delete(l.entries, ip)
		}
	}
}

// evictOldestLocked drops the window that started first, to make room when
// the tracked-IP cap is reached.
func (l *limiter) evictOldestLocked() {
	var (
		oldestIP string
		oldest   time.Time
		found    bool
	)
	for ip, e := range l.entries {
		if !found || e.start.Before(oldest) {
			oldestIP, oldest, found = ip, e.start, true
		}
	}
	delete(l.entries, oldestIP)
}

// len returns the number of tracked IPs (for tests).
func (l *limiter) len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}
