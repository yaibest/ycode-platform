package server

import (
	"strconv"
	"sync"
	"time"
)

// What the rounds share across calls (nat-traversal.md 7.8, 8): a caller's hard-side rounds on this platform, one at
// a time and 15 s apart under port pressure; the port ranges NATs showed toward a peer, kept a day. Each table has a
// mutex of its own, a leaf: taken with a call's k.mu held, never the other way round, nothing called under it.

const (
	hardMax       = 4096             // callers tracked; at the bound the idle ones go first, then a new caller is not tracked (its node still holds its own one-at-a-time)
	hardWaitMax   = 16               // calls a caller's running round wakes when it ends; past it they wait their 2 s
	pressureKeep  = 10 * time.Minute // a caller's sign of port pressure counts this long (libnpf PRESSURE_KEEP_MS)
	hardIdleKeep  = 15 * time.Minute // a caller's record without a round or pressure this long is dropped
	learnedMax    = 4096             // ranges kept; at the bound the oldest is dropped
	learnedKeep   = 24 * time.Hour   // 7.8: a day
	hardEarlyMs   = 100              // the hard side of S2 / S3 / S4 starts this much before start_at (9)
	syncMarginMs  = 100              // start_at: now + the larger one-way delay + this (nat-traversal.md 9)
	oneWayUnknown = 150              // ms, a one-way delay not measured yet (signaling.md start_at)
	oneWayMax     = 1000             // ms, a measured one-way delay counts at most this
)

type hardRec struct {
	call     string    // the call whose round runs ("" none)
	round    int       //
	until    time.Time // it runs until then (its start + timeout), unless it ended before
	lastEnd  time.Time // the caller's last hard-side round ended then (here, or as its node said: hard_ago_ms)
	pressure time.Time // the caller's last sign of port pressure (punch_result pressure)
	gap      time.Duration
	waiters  []*Call // calls waiting for the round to end (bounded: hardWaitMax)
	touched  time.Time
}

type punchTables struct {
	hmu     sync.Mutex
	hard    map[string]*hardRec // by the caller's identity (party.ident)
	lmu     sync.Mutex
	learned map[string]learnRec // by "pub IP|mapping|allocation>peer pub IP"
}

type learnRec struct {
	r  []int
	at time.Time
}

// hardCheck: whether the caller (who) may start a hard-side round of call now; else how long to wait and whether
// it is the pressure gap (not another round)
func (t *punchTables) hardCheck(who, call string, now time.Time) (time.Duration, bool, bool) {
	t.hmu.Lock()
	defer t.hmu.Unlock()
	h := t.hard[who]
	if h == nil {
		return 0, false, false
	}
	if h.call != "" && h.call != call && now.Before(h.until) {
		return h.until.Sub(now), true, false
	}
	if !h.pressure.IsZero() && now.Sub(h.pressure) < pressureKeep && !h.lastEnd.IsZero() {
		if w := h.gap - now.Sub(h.lastEnd); w > 0 {
			return w, true, true
		}
	}
	return 0, false, false
}

// rec: the caller's record, made (h.hmu held); nil at the bound
func (t *punchTables) rec(who string, now time.Time) *hardRec {
	if t.hard == nil {
		t.hard = map[string]*hardRec{}
	}
	h := t.hard[who]
	if h == nil {
		if len(t.hard) >= hardMax {
			for k, x := range t.hard {
				if (x.call == "" || now.After(x.until)) && now.Sub(x.touched) > hardIdleKeep && now.Sub(x.pressure) > pressureKeep {
					delete(t.hard, k)
				}
			}
			if len(t.hard) >= hardMax {
				return nil
			}
		}
		h = &hardRec{gap: pressureGap}
		t.hard[who] = h
	}
	h.touched = now
	return h
}

// hardBegin: the caller's hard-side round of call runs until then
func (t *punchTables) hardBegin(who, call string, round int, until, now time.Time) {
	t.hmu.Lock()
	defer t.hmu.Unlock()
	if h := t.rec(who, now); h != nil {
		h.call, h.round, h.until = call, round, until
	}
}

// hardEnd: that round ended; the calls waiting for it are woken (wake, outside the lock, each on its own goroutine),
// unless the pressure gap holds them anyway
func (t *punchTables) hardEnd(who, call string, round int, now time.Time, wake func(*Call)) {
	t.hmu.Lock()
	h := t.hard[who]
	if h == nil || h.call != call || h.round != round {
		t.hmu.Unlock()
		return
	}
	h.call, h.until, h.lastEnd = "", time.Time{}, now
	var ws []*Call
	if h.pressure.IsZero() || now.Sub(h.pressure) >= pressureKeep {
		ws, h.waiters = h.waiters, nil
	}
	t.hmu.Unlock()
	for _, k := range ws {
		go wake(k)
	}
}

// hardWait: call k waits for the caller's round running (woken when it ends)
func (t *punchTables) hardWait(who string, k *Call, now time.Time) {
	t.hmu.Lock()
	defer t.hmu.Unlock()
	h := t.rec(who, now)
	if h == nil || len(h.waiters) >= hardWaitMax {
		return
	}
	for _, x := range h.waiters {
		if x == k {
			return
		}
	}
	h.waiters = append(h.waiters, k)
}

// hardPressure: the caller's node said its NAT is short of ports (punch_result pressure, hard_ago_ms; endsIn: a
// busy round's other punch still holding the ports that long); gap: the tests' test_gap_ms (0 the default)
func (t *punchTables) hardPressure(who string, agoMs int64, endsIn, gap time.Duration, now time.Time) {
	t.hmu.Lock()
	defer t.hmu.Unlock()
	h := t.rec(who, now)
	if h == nil {
		return
	}
	h.pressure = now
	if gap > 0 {
		h.gap = gap
	}
	if agoMs >= 0 && agoMs < int64(pressureKeep/time.Millisecond) {
		if at := now.Add(-time.Duration(agoMs) * time.Millisecond); at.After(h.lastEnd) {
			h.lastEnd = at
		}
	}
	if endsIn > 0 {
		if at := now.Add(endsIn); at.After(h.lastEnd) {
			h.lastEnd = at
		}
	}
}

// learnKey: 7.8's key: the NAT (its public IP, mapping, allocation) toward a peer's public IP
func learnKey(n natProfile, pub, peerPub string) string {
	if pub == "" || peerPub == "" {
		return ""
	}
	return pub + "|" + n.Map + "|" + n.Alloc + ">" + peerPub
}

func (t *punchTables) learn(key string, r []int, now time.Time) {
	if key == "" || r == nil {
		return
	}
	t.lmu.Lock()
	defer t.lmu.Unlock()
	if t.learned == nil {
		t.learned = map[string]learnRec{}
	}
	if _, ok := t.learned[key]; !ok && len(t.learned) >= learnedMax {
		old, at := "", now
		for k, x := range t.learned {
			if x.at.Before(at) {
				old, at = k, x.at
			}
		}
		delete(t.learned, old)
	}
	t.learned[key] = learnRec{r: append([]int(nil), r...), at: now}
}

func (t *punchTables) learnedRange(key string, now time.Time) []int {
	if key == "" {
		return nil
	}
	t.lmu.Lock()
	defer t.lmu.Unlock()
	x, ok := t.learned[key]
	if !ok {
		return nil
	}
	if now.Sub(x.at) > learnedKeep {
		delete(t.learned, key)
		return nil
	}
	return x.r
}

func (t *punchTables) sizes() (int, int) {
	t.hmu.Lock()
	h := len(t.hard)
	t.hmu.Unlock()
	t.lmu.Lock()
	defer t.lmu.Unlock()
	return h, len(t.learned)
}

// noBrute: brute force off for the platform or the accounts of the call's sides (PN6): the caller's (a node's owner,
// or the account its client logged in with), the callee's owner. Read before k.mu (the store's lock is not taken
// under a call's)
func (s *Server) noBrute(k *Call) [2]bool {
	acct := [2]string{}
	if c := s.partyConn(&k.a); c != nil && k.a.node == 0 {
		s.mu.Lock()
		acct[0] = c.account
		s.mu.Unlock()
	}
	var out [2]bool
	s.store.Do(func(st *State) bool {
		for i, p := range []*party{&k.a, &k.b} {
			if p.node != 0 {
				if r := st.Nodes[strconv.FormatUint(p.node, 10)]; r != nil {
					acct[i] = r.Owner
				}
			}
			a := st.Accounts[acct[i]]
			out[i] = st.Settings.BruteOff || a != nil && a.BruteOff
		}
		return false
	})
	return out
}
