package server

import "time"

// The scheduler of a call's rounds (nat-traversal.md 9, signaling.md
// "punch_result 与重试"): a pure function from the call's schedule and one
// event to the new schedule and what to do: start a round now, after a wait,
// merge a candidate into the round running, or nothing. The nodes only run
// the rounds they get; every rule of when the next one comes is here.

const (
	roundsCounted   = 10               // failed rounds a call gets; then it stays on the relay
	roundsUncounted = 14               // rounds let go (busy), without candidates or while a side was silent; then the same
	noCandsWait     = 2 * time.Second  // a side without candidates: punch_request again after this
	busyWaitMax     = 2 * time.Second  // a busy caller's round again after min(ends_in_ms, this)
	pressureGap     = 15 * time.Second // a caller's hard-side rounds this far apart under port pressure (punchhard.go)
	punchReqGap     = 2 * time.Second  // punch_request to the callee at most this often (one at a time)
	resultGrace     = 10 * time.Second // a round with no result this long after its timeout failed
)

// the backoff after failed rounds whose next plan is the same: 10 s, 30 s, 1 min, 2 min, then every 3 min
var punchBackoff = []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 3 * time.Minute}

// why a call's rounds stopped ("" they go on)
const (
	stopNone       = ""
	stopP2P        = "p2p"         // punched: until path_lost
	stopNoStrategy = "no_strategy" // skip sent: until a network change
	stopDeferred   = "deferred"    // a strategy with no executor yet (none now): until a network or profile change
	stopWS         = "ws"          // a side on the WS relay: until udp_back
	stopRounds     = "rounds"      // 10 failed (or 14 uncounted): for good
	stopSecure     = "secure"      // connect_mode secure on a side: never
)

type evKind int

const (
	evAccept      evKind = iota // the call accepted (pake: handshake_done)
	evRoundFailed               // a round ended without a path (both reported, or its timeout + 10 s)
	evEarly                     // an early failure (the round goes on)
	evNewSrflx                  // a side's R came or moved (the relay saw it)
	evCallerBusy                // the caller's hard side runs another round on this platform (EndsIn), or is in its pressure gap (Pressure): not sent now
	evBusy                      // punch_result busy: the caller let the round go
	evNoCands                   // a side has no candidates: not sent now
	evCands                     // ... it told them (its first profile, punch_update profile)
	evPunched                   // a direct path
	evPathLost                  // punch_update path_lost
	evNetwork                   // punch_update network (or a profile that changes the plan)
	evNoStrategy                // the plan is skip: no_strategy
	evDeferred                  // the plan's strategy is not executed here (step 4)
	evWS                        // a side moved to the WS relay
	evUDPBack                   // both sides on UDP relays again
	evPeerSilent                // punch_update peer_silent (Side)
	evPeerBack                  // punch_update peer_back (Side)
	evStarted                   // a round was sent (Counted: does it count)
)

type schedEvent struct {
	Kind        evKind
	Side        int           // peer_silent / peer_back
	PlanChanged bool          // round failed / early: the next plan differs (7.1, 7.3, 7.8)
	S2B         bool          // the failed round was S2B (each one is new)
	EndsIn      time.Duration // busy: ends_in_ms; caller busy: what is left of the other round or of the gap
	Pressure    bool          // caller busy: the gap of port pressure (EndsIn whole, not at most 2 s)
}

// schedule: the call's punching state the events move
type schedule struct {
	Counted   int     // failed rounds counted
	Uncounted int     // rounds not counted (busy, no candidates, silent)
	Backoff   int     // the next backoff's index
	Running   bool    // a round sent and not over
	Stop      string  // stop* ("" none)
	NoCands   bool    // the round waits for a side's candidates (evNoCands)
	Silent    [2]bool // a side heard nothing of the other (peer_silent)
	Hard      bool    // a busy round came: the caller's later rounds count as hard
	// TestBackoff: tests (a test_one_host platform, the caller's test_backoff_ms): every backoff this long
	TestBackoff time.Duration
}

// action: what the event asks for. Start: a round at Wait from now (0 at once); Merge: the new srflx into the
// round running (punch_info cand); Stop: no round until another event (st.Stop says why)
type action struct {
	Start bool
	Wait  time.Duration
	Merge bool
}

func (st *schedule) backoff() time.Duration {
	i := st.Backoff
	if i >= len(punchBackoff) {
		i = len(punchBackoff) - 1
	}
	st.Backoff++
	if st.TestBackoff > 0 {
		return st.TestBackoff
	}
	return punchBackoff[i]
}

func (st *schedule) silent() bool { return st.Silent[0] || st.Silent[1] }

// uncount: a round that does not count; past roundsUncounted the call stops
func (st *schedule) uncount() bool {
	st.Uncounted++
	if st.Uncounted > roundsUncounted {
		st.Stop = stopRounds
		return false
	}
	return true
}

// restartable: the stops a network change (or path_lost, peer_back) lifts
func restartable(s string) bool {
	return s == stopNone || s == stopNoStrategy || s == stopDeferred
}

// next: the schedule after ev, and what to do
func (st schedule) next(ev schedEvent) (schedule, action) {
	none := action{}
	now := action{Start: true}
	if st.Stop == stopSecure {
		return st, none
	}
	switch ev.Kind {
	case evAccept:
		if st.Stop != stopNone {
			return st, none
		}
		return st, now
	case evStarted:
		st.Running, st.NoCands = true, false
		return st, none
	case evRoundFailed:
		st.Running = false
		if st.Stop != stopNone {
			return st, none
		}
		if st.silent() { // a side heard nothing: not counted, no backoff, no round until peer_back
			st.uncount()
			return st, none
		}
		st.Counted++
		if st.Counted >= roundsCounted {
			st.Stop = stopRounds
			return st, none
		}
		if ev.PlanChanged || ev.S2B {
			return st, now
		}
		return st, action{Start: true, Wait: st.backoff()}
	case evEarly:
		if st.Stop != stopNone || st.silent() || !ev.PlanChanged {
			return st, none // the round goes on to its end
		}
		// the next plan differs: it replaces this round now (this one counts as failed)
		st.Running = false
		st.Counted++
		if st.Counted >= roundsCounted {
			st.Stop = stopRounds
			return st, none
		}
		return st, now
	case evNewSrflx:
		if st.Stop != stopNone || st.silent() {
			return st, none
		}
		if st.Running {
			return st, action{Merge: true}
		}
		return st, now // waiting out a backoff: now
	case evCallerBusy:
		if !st.uncount() {
			return st, none
		}
		w := ev.EndsIn
		switch {
		case ev.Pressure && w > 0 && w <= pressureKeep:
		case w <= 0 || w > busyWaitMax:
			w = busyWaitMax
		}
		return st, action{Start: true, Wait: w}
	case evBusy:
		st.Running = false
		st.Hard = true
		if !st.uncount() {
			return st, none
		}
		// the pressure gap is the caller's, not this call's: the next planning checks it (evCallerBusy)
		w := ev.EndsIn
		if w <= 0 || w > busyWaitMax {
			w = busyWaitMax
		}
		return st, action{Start: true, Wait: w}
	case evNoCands:
		if st.Stop != stopNone || !st.uncount() {
			return st, none
		}
		st.NoCands = true
		return st, action{Start: true, Wait: noCandsWait}
	case evCands:
		// a call made before its NAT was measured (the nodes' login_nat_wait 0) has no candidates at first: once,
		// at the profile, not at the end of the 2 s
		if !st.NoCands || st.Stop != stopNone || st.Running || st.silent() {
			return st, none
		}
		st.NoCands = false
		return st, now
	case evPunched:
		st.Running = false
		if st.Stop == stopRounds || st.Stop == stopWS {
			return st, none
		}
		st.Stop = stopP2P
		st.Backoff = 0
		return st, none
	case evPathLost:
		if st.Stop != stopP2P {
			return st, none
		}
		st.Stop, st.Backoff = stopNone, 0
		if st.Running || st.silent() {
			return st, none
		}
		return st, now
	case evNetwork:
		if !restartable(st.Stop) {
			return st, none
		}
		st.Stop, st.Backoff = stopNone, 0
		if st.Running || st.silent() {
			return st, none
		}
		return st, now
	case evNoStrategy:
		st.Running = false
		st.Stop = stopNoStrategy
		return st, none
	case evDeferred:
		st.Running = false
		st.Stop = stopDeferred
		return st, none
	case evWS:
		st.Running = false
		if st.Stop != stopRounds {
			st.Stop = stopWS
		}
		return st, none
	case evUDPBack:
		if st.Stop != stopWS && st.Stop != stopP2P {
			return st, none
		}
		st.Stop, st.Backoff = stopNone, 0
		if st.Running || st.silent() {
			return st, none
		}
		return st, now
	case evPeerSilent:
		st.Silent[ev.Side&1] = true
		return st, none
	case evPeerBack:
		was := st.silent()
		st.Silent[ev.Side&1] = false
		if !was || st.silent() || !restartable(st.Stop) {
			return st, none
		}
		st.Backoff = 0
		if st.Running {
			return st, none
		}
		return st, now
	}
	return st, none
}
