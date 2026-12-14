package server

import (
	"sync"
	"time"
)

// Rate limits: token buckets by key, in memory (a restart forgets them:
// acceptable for one server; the numbers are in limits below).

type rate struct {
	burst float64
	per   time.Duration // one token back every per
}

var (
	enrollPerSerial = rate{5, 12 * time.Minute} // 5 at once, 5 an hour
	enrollPerHw     = rate{5, 12 * time.Minute}
	enrollPerIP     = rate{30, 2 * time.Minute} // 30 at once, 30 an hour
	resolvePerConn  = rate{5, 6 * time.Second}  // share_resolve: 10 a minute, a burst of 5
	resolvePerIP    = rate{10, 6 * time.Second}
	loginPerAccount = rate{5, 3 * time.Minute} // account_login: 5 a quarter of an hour
	callsPerConn    = rate{20, 3 * time.Second}
	homePerConn     = rate{6, 10 * time.Second} // home_open: 6 a minute
)

type bucket struct {
	tokens float64
	at     time.Time
	r      rate
}

type limits struct {
	mu sync.Mutex
	b  map[string]*bucket
}

func newLimits() *limits { return &limits{b: map[string]*bucket{}} }

func (l *limits) allow(key string, r rate) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b := l.b[key]
	if b == nil {
		b = &bucket{tokens: r.burst, at: now, r: r}
		l.b[key] = b
	}
	b.tokens += float64(now.Sub(b.at)) / float64(r.per)
	if b.tokens > r.burst {
		b.tokens = r.burst
	}
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// sweep drops the full buckets (nothing to remember)
func (l *limits) sweep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for k, b := range l.b {
		if b.tokens+float64(now.Sub(b.at))/float64(b.r.per) >= b.r.burst {
			delete(l.b, k)
		}
	}
}

// reset forgets every bucket (tests)
func (l *limits) reset() { l.mu.Lock(); l.b = map[string]*bucket{}; l.mu.Unlock() }
