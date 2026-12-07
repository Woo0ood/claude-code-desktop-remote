package auth

import (
	"net/netip"
	"sync"
	"time"
)

const (
	maxWrongTries     = 10
	lockDuration      = 5 * time.Minute
	maxGlobalFailures = 256
	maxTrackedSources = 1024
)

type failedAttempts struct {
	count    int
	inFlight int
	resetAt  time.Time
}

func (a *failedAttempts) expire(now time.Time) {
	if !now.Before(a.resetAt) {
		a.count = 0
		a.resetAt = time.Time{}
	}
}

// Limiter shares consecutive failure counts across pairing methods. Its zero value is ready to use.
type Limiter struct {
	mu        sync.Mutex
	sources   map[string]failedAttempts
	nextSweep time.Time
	global    failedAttempts
}

// attempt reserves failure capacity before running the credential check outside the lock.
func (l *Limiter) attempt(from string, clock func() time.Time, clearOnSuccess bool, check func() (bool, error)) (Result, error) {
	from = limiterKey(from)
	if !l.reserve(from, clock) {
		return Locked, nil
	}
	var failed, clear bool
	defer func() { l.record(from, clock, failed, clear) }()

	ok, err := check()
	if err != nil {
		return Bad, err
	}
	if ok {
		clear = clearOnSuccess
		return OK, nil
	}
	failed = true
	return Bad, nil
}

func (l *Limiter) reserve(from string, clock func() time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := clock()
	l.global.expire(now)
	if l.global.count+l.global.inFlight >= maxGlobalFailures {
		return false
	}
	if l.sources == nil {
		l.sources = make(map[string]failedAttempts)
	}
	if !now.Before(l.nextSweep) {
		for source, entry := range l.sources {
			if entry.inFlight == 0 && !now.Before(entry.resetAt) {
				delete(l.sources, source)
			}
		}
		l.nextSweep = now.Add(lockDuration)
	}
	entry, tracked := l.sources[from]
	entry.expire(now)
	if entry.count+entry.inFlight >= maxWrongTries || !tracked && len(l.sources) >= maxTrackedSources {
		return false
	}
	entry.inFlight++
	l.sources[from] = entry
	l.global.inFlight++
	return true
}

func (l *Limiter) record(from string, clock func() time.Time, failed, clear bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := clock()
	l.global.expire(now)
	l.global.inFlight--
	entry := l.sources[from]
	entry.expire(now)
	entry.inFlight--
	if failed {
		if l.global.count == 0 {
			l.global.resetAt = now.Add(lockDuration)
		}
		l.global.count++
		entry.count++
		entry.resetAt = now.Add(lockDuration)
	} else if clear {
		entry.count = 0
		entry.resetAt = time.Time{}
	}
	if entry.count == 0 && entry.inFlight == 0 {
		delete(l.sources, from)
	} else {
		l.sources[from] = entry
	}
}

func limiterKey(source string) string {
	addr, err := netip.ParseAddr(source)
	if err != nil {
		return source
	}
	addr = addr.WithZone("").Unmap()
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}
