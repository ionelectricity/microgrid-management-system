package auth

import (
	"sync"
	"time"
)

// Limiter throttles failed logins. Each key (a client address, a user name)
// may fail MaxFailures times within Window; then it is locked for Lockout,
// doubling with every further lockout up to MaxLockout.
type Limiter struct {
	mu          sync.Mutex
	entries     map[string]*limitEntry
	maxFailures int
	window      time.Duration
	lockout     time.Duration
	maxLockout  time.Duration
	now         func() time.Time
}

type limitEntry struct {
	failures    []time.Time
	lockedUntil time.Time
	lockouts    int
	lastSeen    time.Time
}

// NewLimiter returns a limiter.
func NewLimiter(maxFailures int, window, lockout, maxLockout time.Duration) *Limiter {
	return &Limiter{
		entries: map[string]*limitEntry{}, maxFailures: maxFailures,
		window: window, lockout: lockout, maxLockout: maxLockout, now: time.Now,
	}
}

// Check returns how long the caller must wait if any key is locked.
func (l *Limiter) Check(keys ...string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	var wait time.Duration
	for _, k := range keys {
		if e, ok := l.entries[k]; ok && e.lockedUntil.After(now) {
			wait = max(wait, e.lockedUntil.Sub(now))
		}
	}
	return wait
}

// Fail records a failed attempt for every key.
func (l *Limiter) Fail(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.entries) > 10000 {
		l.purgeLocked(now)
	}
	for _, k := range keys {
		e, ok := l.entries[k]
		if !ok {
			e = &limitEntry{}
			l.entries[k] = e
		}
		e.lastSeen = now
		kept := e.failures[:0]
		for _, t := range e.failures {
			if now.Sub(t) < l.window {
				kept = append(kept, t)
			}
		}
		e.failures = append(kept, now)
		if len(e.failures) >= l.maxFailures {
			d := l.lockout << min(e.lockouts, 16)
			if d > l.maxLockout || d <= 0 {
				d = l.maxLockout
			}
			e.lockedUntil = now.Add(d)
			e.lockouts++
			e.failures = e.failures[:0]
		}
	}
}

// Succeed forgets the failures of a key after a successful login.
func (l *Limiter) Succeed(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range keys {
		delete(l.entries, k)
	}
}

func (l *Limiter) purgeLocked(now time.Time) {
	for k, e := range l.entries {
		if e.lockedUntil.Before(now) && now.Sub(e.lastSeen) > l.window+l.maxLockout {
			delete(l.entries, k)
		}
	}
}
