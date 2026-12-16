package server

import (
	"encoding/json"
	"net"
	"strconv"
	"time"

	"ycode-platform/internal/npf"
)

// Hole punching for a call (ycode platform.md PN4's second half, PN5;
// nat-traversal.md 4.5, 7, 9; signaling.md punch_start ... punch_info): the
// sides' profiles and candidates as they come (call, the incoming answer,
// punch_update, punch_request's answers, the relay's R), the planner
// (punchplan.go) and the scheduler (punchsched.go) driven by one timer per
// call, the rounds sent, their results recorded. A call whose plan is not run
// here (S2, S3, S4, S2B: step 4), or that fails every round, stays on the
// relay exactly as before.

const (
	roundsKept      = 32               // rounds in a call's record; past it the rest are not recorded (RoundsCut)
	seenKept        = 16               // ports of a side's seen (punch_result) kept for step 4; past it the first 16
	punchReqTimeout = 5 * time.Second  // punch_request's answer; none: the round goes with what we have
	s1TimeoutMs     = 8000             // S1's round (7.2)
	startLeadMs     = 300              // start_at for S1 with lead: two unknown one-way delays (150 ms) and the margin
	directLostKeep  = 10 * time.Minute // a direct call both of whose sides are gone this long ends
)

var punchMsgRate = rate{16, 250 * time.Millisecond} // punch_result / punch_update / punch_info a call: 4 a second

// RoundRecord: one round in the call record (compact)
type RoundRecord struct {
	N    int    `json:"n"`
	S    string `json:"s"`              // S0, S1 (+h host4), skip:no_strategy
	R    string `json:"r"`              // sent, ok, fail, early, busy, timeout
	Ms   int    `json:"ms,omitempty"`   // the winning side's elapsed_ms
	Path string `json:"path,omitempty"` // ok: the direct path's peer address (as the reporting side saw it)
}

type punchSide struct {
	nat      natProfile
	raw      json.RawMessage
	cands    []cand       // after the entry check
	r        *net.UDPAddr // where the relay saw the call's allocation of this side bind (R)
	proven   bool         // its pub_ip proven by a probe's proof for this side's connection
	gotFinal bool         // this round's final result came
	seen     []int        // ports it saw of the other side (step 4)
	natCheck bool         // nat_check sent (once a call)
	srflx    string       // the srflx the round running gave the other side of it
}

type punchState struct {
	sched   schedule
	hist    planHistory
	sides   [2]punchSide
	round   int
	cur     plan
	started time.Time
	timer   *time.Timer // the one timer of the call's punching (next round, or the round's deadline)
	gen     int         // its generation: a fire of an older one does nothing
	reqOut  bool        // punch_request in flight
	reqGo   bool        // a round came due while it was: its answer plans the round whatever the timer did since
	reqAt   time.Time
	begun   bool // the first round asked for (accept)
	lostAt  time.Time
	logged  map[string]bool // log lines said once a call (bounded: a few keys)
}

func (k *Call) direct() bool { return k.pu.sched.Stop == stopP2P }

// punchInit: the caller's side at the call (locked by nobody yet)
func (s *Server) punchInit(k *Call, nat, cands json.RawMessage, c *Conn) {
	k.pu.logged = map[string]bool{}
	s.punchSideSet(k, 0, nat, cands, c)
}

// punchSideSet: a side's profile and candidates (k.mu held, or the call not shared yet); conn its connection
func (s *Server) punchSideSet(k *Call, side int, nat, cands json.RawMessage, c *Conn) {
	ps := &k.pu.sides[side]
	if len(nat) > 0 && len(nat) <= jsonMax {
		ps.raw = nat
		ps.nat = parseNat(nat)
		ps.proven = false
		if c != nil {
			_, ps.proven = s.pubSeen(c, nat)
		}
		if ps.nat.Secure {
			k.pu.sched.Stop = stopSecure
		}
	}
	if cands != nil {
		ps.cands = parseCands(cands, s.cfg.TestOneHost)
	}
}

// view: what the address checks know of a side (k.mu held)
func (s *Server) punchView(k *Call, side int) addrView {
	v := addrView{OneHost: s.cfg.TestOneHost}
	p := &k.a
	if side == 1 {
		p = &k.b
	}
	if ip := net.ParseIP(p.ip); ip != nil {
		v.Seen = append(v.Seen, ip)
	}
	ps := &k.pu.sides[side]
	if ps.r != nil {
		v.Seen = append(v.Seen, ps.r.IP)
	}
	if r := s.relay.spareR(p.ident()); r != nil {
		v.Seen = append(v.Seen, r.IP)
	}
	if ip := net.ParseIP(ps.nat.PubIP); ip != nil && ps.proven {
		v.Seen = append(v.Seen, ip)
	}
	return v
}

func (p *party) ident() string {
	if p.node != 0 {
		return "n" + strconv.FormatUint(p.node, 10)
	}
	return "c" + strconv.FormatUint(npf.FP(p.key[:]), 10)
}

// platformIPs: the platform's own (its relay and probe addresses): never a candidate passed on
func (s *Server) platformIPs() []net.IP {
	var out []net.IP
	for _, a := range append(append([]string{}, s.keys.RelayUDP...), s.probeEndpoints()...) {
		if h, _, err := net.SplitHostPort(a); err == nil {
			if ip := net.ParseIP(h); ip != nil {
				out = append(out, ip)
			}
		}
	}
	return out
}

// sideOut: what side's peer gets of it: its candidates through the per-call filter with R in them, its pub_ip when
// verified, and the planner's view (k.mu held)
func (s *Server) sideOut(k *Call, side int, views [2]addrView, plat []net.IP) ([]cand, string, planSide) {
	ps := &k.pu.sides[side]
	cs, pub := withR(ps.cands, ps.nat, ps.r)
	if ip := net.ParseIP(pub); ip == nil || !ipEntryOK(ip, s.cfg.TestOneHost) {
		pub = ""
	}
	out := forwardCands(cs, &views[side], &views[1-side], plat)
	v := planSide{Nat: ps.nat, Cands: len(out), PubIP: pub, HardAfter: side == 0 && k.pu.sched.Hard}
	if ip := net.ParseIP(pub); ip != nil && views[side].sees(ip) {
		v.PubOK = true
	} else {
		pub = ""
	}
	for _, c := range out {
		v.Mapped = v.Mapped || c.T == "mapped"
		v.Host6 = v.Host6 || c.T == "host6"
	}
	return out, pub, v
}

// candsFor: the candidates of side's peer that side gets (incoming, call_accepted)
func (s *Server) candsFor(k *Call, side int) []cand {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.pu.sched.Stop == stopSecure {
		return []cand{}
	}
	views := [2]addrView{s.punchView(k, 0), s.punchView(k, 1)}
	out, _, _ := s.sideOut(k, 1-side, views, s.platformIPs())
	return out
}

// planNow: the next round's plan from what is known (k.mu held)
func (s *Server) planNow(k *Call, h planHistory) (plan, [2][]cand, [2]string, [2]planSide) {
	views := [2]addrView{s.punchView(k, 0), s.punchView(k, 1)}
	plat := s.platformIPs()
	var cs [2][]cand
	var pub [2]string
	var ps [2]planSide
	for i := 0; i < 2; i++ {
		cs[i], pub[i], ps[i] = s.sideOut(k, i, views, plat)
	}
	same := ps[0].PubOK && ps[1].PubOK && ps[0].PubIP == ps[1].PubIP || sameLAN(&views[0], &views[1])
	return planRound(&ps[0], &ps[1], same, h), cs, pub, ps
}

// ---- the scheduler's events ----

// punchEvent: one event into the call's schedule and what it says (the timer); side: whose (new srflx)
func (s *Server) punchEvent(k *Call, ev schedEvent, side int) {
	k.mu.Lock()
	if k.state != csAccepted {
		k.mu.Unlock()
		return
	}
	st, act := k.pu.sched.next(ev)
	k.pu.sched = st
	var info obj
	if act.Merge && k.pu.round > 0 {
		ps := &k.pu.sides[side]
		views := [2]addrView{s.punchView(k, 0), s.punchView(k, 1)}
		cs, _, _ := s.sideOut(k, side, views, s.platformIPs())
		if sx := srflxOf(cs); sx != "" && sx != ps.srflx {
			ps.srflx = sx
			info = obj{"call_id": k.id, "round": k.pu.round, "cand": cand{"srflx", sx}}
		}
	}
	if act.Start {
		s.punchArm(k, act.Wait, func() { s.punchGo(k) })
	}
	k.mu.Unlock()
	if info != nil {
		if to := s.other(k, side); to != nil {
			to.event("punch_info", info)
		}
	}
}

// punchArm: the call's one timer to fn after d (k.mu held); the one before is cancelled
func (s *Server) punchArm(k *Call, d time.Duration, fn func()) {
	if k.pu.timer != nil {
		k.pu.timer.Stop()
	}
	k.pu.gen++
	gen := k.pu.gen
	k.pu.timer = time.AfterFunc(d, func() {
		k.mu.Lock()
		ok := k.pu.gen == gen && k.state == csAccepted
		k.mu.Unlock()
		if ok {
			fn()
		}
	})
}

// punchStop: the call ended (k.mu held)
func (k *Call) punchStop() {
	if k.pu.timer != nil {
		k.pu.timer.Stop()
	}
	k.pu.gen++
}

// punchBegin: the call accepted (ik, grant) or the pairing's handshake checked out (pake): the first round
func (s *Server) punchBegin(k *Call) {
	k.mu.Lock()
	if k.pu.begun || k.state != csAccepted {
		k.mu.Unlock()
		return
	}
	k.pu.begun = true
	k.mu.Unlock()
	s.punchEvent(k, schedEvent{Kind: evAccept}, 0)
}

// punchGo: a round is due: the callee's fresh profile first (not for the first round), then the plan
func (s *Server) punchGo(k *Call) {
	k.mu.Lock()
	first := k.pu.round == 0
	if !first && !k.pu.reqOut {
		if wait := punchReqGap - time.Since(k.pu.reqAt); wait > 0 {
			s.punchArm(k, wait, func() { s.punchGo(k) })
			k.mu.Unlock()
			return
		}
		k.pu.reqOut, k.pu.reqAt = true, time.Now()
		gen := k.pu.gen
		k.mu.Unlock()
		callee := s.partyConn(&k.b)
		if callee == nil {
			s.punchRound(k, gen, nil)
			return
		}
		callee.request("punch_request", obj{"call_id": k.id}, punchReqTimeout, func(r *Msg) { s.punchRound(k, gen, r) })
		return
	}
	gen := k.pu.gen
	if !first {
		k.pu.reqGo = true // a punch_request in flight: its answer plans the round
		k.mu.Unlock()
		return
	}
	k.mu.Unlock()
	s.punchRound(k, gen, nil)
}

// punchRound: the callee's answer to punch_request (nil none), then the round planned and sent
func (s *Server) punchRound(k *Call, gen int, r *Msg) {
	k.mu.Lock()
	k.pu.reqOut = false
	due := k.pu.gen == gen || k.pu.reqGo
	k.pu.reqGo = false
	if k.state == csAccepted && r != nil && r.Status == "ok" {
		var d struct {
			Nat  json.RawMessage `json:"nat"`
			Cand json.RawMessage `json:"cand"`
		}
		if json.Unmarshal(r.Data, &d) == nil {
			s.punchSideSet(k, 1, d.Nat, d.Cand, s.partyConnLocked(&k.b))
		}
	}
	if k.state != csAccepted || !due { // (a newer timer plans the round)
		k.mu.Unlock()
		return
	}
	if k.pu.timer != nil {
		k.pu.timer.Stop() // this answer plans it now
	}
	if k.pu.sched.Stop != stopNone {
		k.mu.Unlock()
		return
	}
	// no punching where a side has no UDP or is on the WS relay (signaling.md "中转方式的选择")
	for i := 0; i < 2; i++ {
		if !k.pu.sides[i].nat.UDP || !k.udpOf(i) || s.relay.liveMode(k.alloc[i]) == "ws" {
			k.pu.sched, _ = k.pu.sched.next(schedEvent{Kind: evWS})
			k.mu.Unlock()
			s.logOnce(k, "ws", "call %s: no punching (a side without UDP or on the WS relay)", k.id)
			return
		}
	}
	p, cs, pub, ps := s.planNow(k, k.pu.hist)
	var nc []int
	for i := 0; i < 2; i++ {
		if !ps[i].PubOK && ps[i].PubIP == "" && k.pu.sides[i].nat.PubIP != "" && !k.pu.sides[i].natCheck {
			if ip := net.ParseIP(k.pu.sides[i].nat.PubIP); ip != nil && ipEntryOK(ip, s.cfg.TestOneHost) {
				k.pu.sides[i].natCheck = true
				nc = append(nc, i)
			}
		}
	}
	switch {
	case p.Skip != "":
		k.pu.round++
		n := k.pu.round
		k.pu.cur = p
		k.pu.sched, _ = k.pu.sched.next(schedEvent{Kind: evNoStrategy})
		k.addRound(RoundRecord{N: n, S: "skip:" + p.Skip, R: "sent"})
		k.rec.Punch = stopNoStrategy
		k.mu.Unlock()
		for i := 0; i < 2; i++ {
			if to := s.sideConn(k, i); to != nil {
				to.event("punch_start", obj{"call_id": k.id, "round": n, "skip": p.Skip})
			}
		}
		s.logf("call %s: punching: no strategy (%s): the session stays on the relay", k.id, p.Why)
		s.giveUp(k)
		return
	case p.Strategy == "":
		k.pu.sched, _ = k.pu.sched.next(schedEvent{Kind: evDeferred})
		k.rec.Punch = "deferred:" + p.Deferred
		k.mu.Unlock()
		s.logOnce(k, "deferred:"+p.Deferred, "call %s: punching deferred: %s (%s; not in this version): the session stays on the relay",
			k.id, p.Deferred, p.Why)
		s.giveUp(k)
		return
	}
	// S1 needs candidates on both sides (S0: IPv6 ones)
	for i := 0; i < 2; i++ {
		if !hasUsable(cs[i], p.Strategy == "S0") {
			var act action
			k.pu.sched, act = k.pu.sched.next(schedEvent{Kind: evNoCands})
			if act.Start {
				s.punchArm(k, act.Wait, func() { s.punchGo(k) })
			}
			stop := k.pu.sched.Stop
			if stop == stopRounds {
				k.rec.Punch = stopRounds
			}
			k.mu.Unlock()
			s.logOnce(k, "nocands", "call %s: punching: %s has no candidates to probe yet: asked again in 2 s", k.id,
				map[int]string{0: "the caller", 1: "the callee"}[i])
			s.natChecks(k, nc)
			if stop == stopRounds {
				s.giveUp(k)
			}
			return
		}
	}
	if p.Strategy == "S0" { // IPv4 has nothing to run: only the IPv6 candidates
		for i := range cs {
			cs[i] = only6(cs[i])
		}
	}
	k.pu.round++
	n := k.pu.round
	k.pu.cur = p
	k.pu.started = time.Now()
	for i := 0; i < 2; i++ {
		k.pu.sides[i].gotFinal = false
		k.pu.sides[i].srflx = srflxOf(cs[i])
	}
	var id [8]byte
	var key [32]byte
	npf.Random(id[:])
	npf.Random(key[:])
	k.pu.sched, _ = k.pu.sched.next(schedEvent{Kind: evStarted})
	name := p.Strategy
	if p.Host4 {
		name += "+h"
	}
	k.addRound(RoundRecord{N: n, S: name, R: "sent"})
	s.punchArm(k, time.Duration(s1TimeoutMs)*time.Millisecond+resultGrace, func() { s.punchTimeout(k, n) })
	msgs := [2]obj{}
	for i := 0; i < 2; i++ {
		m := obj{"call_id": k.id, "round": n, "punch_id": npf.B64(id[:]), "punch_key": npf.B64(key[:]),
			"strategy": p.Strategy, "side": "easy", "peer": obj{"cand": cs[1-i], "pub_ip": pub[1-i]},
			"timeout_ms": s1TimeoutMs}
		if p.Lead {
			m["start_at"] = nowMs() + startLeadMs
		}
		msgs[i] = m
	}
	k.mu.Unlock()
	for i := 0; i < 2; i++ {
		if to := s.sideConn(k, i); to != nil {
			to.event("punch_start", msgs[i])
		}
	}
	s.logf("call %s: punch round %d %s (%s), candidates %d / %d", k.id, n, name, p.Why, len(cs[0]), len(cs[1]))
	s.natChecks(k, nc)
}

func hasUsable(cs []cand, v6 bool) bool {
	for _, c := range cs {
		if !v6 || c.T == "host6" {
			return true
		}
	}
	return false
}

func only6(cs []cand) []cand {
	out := []cand{}
	for _, c := range cs {
		if c.T == "host6" {
			out = append(out, c)
		}
	}
	return out
}

// natChecks: nat_check to the sides whose pub_ip was not seen (once a call each, signaling.md)
func (s *Server) natChecks(k *Call, sides []int) {
	for _, i := range sides {
		if to := s.sideConn(k, i); to != nil {
			to.event("nat_check", obj{"call_id": k.id})
		}
	}
}

func (s *Server) sideConn(k *Call, side int) *Conn {
	if side == 0 {
		return s.partyConn(&k.a)
	}
	return s.partyConn(&k.b)
}

// partyConnLocked: partyConn (s.mu only: k.mu may be held; the order is k.mu, then s.mu)
func (s *Server) partyConnLocked(p *party) *Conn { return s.partyConn(p) }

// udpOf: whether side's UDP works as the call knows it (party.natUDP; k.mu held)
func (k *Call) udpOf(side int) bool {
	if side == 0 {
		return k.a.natUDP
	}
	return k.b.natUDP
}

func (s *Server) logOnce(k *Call, key, f string, a ...any) {
	k.mu.Lock()
	said := k.pu.logged[key]
	if !said && len(k.pu.logged) < 8 {
		k.pu.logged[key] = true
	}
	k.mu.Unlock()
	if !said {
		s.logf(f, a...)
	}
}

// addRound: a round into the record (k.mu held), at most roundsKept
func (k *Call) addRound(r RoundRecord) {
	if len(k.rec.Rounds) >= roundsKept {
		k.rec.RoundsCut = true
		return
	}
	k.rec.Rounds = append(k.rec.Rounds, r)
}

// setRound: the result of round n in the record (k.mu held)
func (k *Call) setRound(n int, res string, ms int, path string) {
	for i := len(k.rec.Rounds) - 1; i >= 0; i-- {
		if r := &k.rec.Rounds[i]; r.N == n {
			if r.R == "ok" {
				return
			}
			r.R, r.Ms, r.Path = res, ms, path
			return
		}
	}
}

// giveUp: punching stopped for good on a call with no relay (an anonymous caller, D6): no path, the call ends
func (s *Server) giveUp(k *Call) {
	k.mu.Lock()
	stop := k.pu.sched.Stop
	relay := false
	for _, a := range k.alloc {
		relay = relay || s.relay.liveMode(a) != ""
	}
	k.mu.Unlock()
	if relay || (stop != stopNoStrategy && stop != stopRounds && stop != stopDeferred) {
		return
	}
	if s.endCall(k, "no_path", "server", false) {
		for i := 0; i < 2; i++ {
			if to := s.sideConn(k, i); to != nil {
				to.event("call_ended", obj{"call_id": k.id, "reason": "no_path"})
			}
		}
	}
}

// punchTimeout: round n had no final result from both sides by its timeout + 10 s: failed
func (s *Server) punchTimeout(k *Call, n int) {
	k.mu.Lock()
	if k.pu.round != n || !k.pu.sched.Running {
		k.mu.Unlock()
		return
	}
	k.setRound(n, "timeout", 0, "")
	k.mu.Unlock()
	s.roundFailed(k)
}

// roundFailed: the round running ended without a path: the history, whether the next plan differs, the event
func (s *Server) roundFailed(k *Call) {
	k.mu.Lock()
	cur := k.pu.cur
	if cur.ByFilter {
		k.pu.hist.FilterS1Failed = true
	}
	if cur.Host4 {
		k.pu.hist.Host4Failed = true
	}
	next, _, _, _ := s.planNow(k, k.pu.hist)
	ev := schedEvent{Kind: evRoundFailed, PlanChanged: next.key() != cur.key(), S2B: cur.Strategy == "S2B"}
	k.mu.Unlock()
	s.punchEvent(k, ev, 0)
	k.mu.Lock()
	stop := k.pu.sched.Stop
	if stop == stopRounds {
		k.rec.Punch = stopRounds
	}
	k.mu.Unlock()
	if stop == stopRounds {
		s.logf("call %s: punching: %d rounds failed: the session stays on the relay", k.id, roundsCounted)
		s.giveUp(k)
	}
}

// ---- the nodes' messages ----

type punchResult struct {
	Round     int   `json:"round"`
	OK        bool  `json:"ok"`
	Early     bool  `json:"early"`
	Busy      bool  `json:"busy"`
	EndsInMs  int64 `json:"ends_in_ms"`
	Pressure  bool  `json:"pressure"`
	HardAgoMs int64 `json:"hard_ago_ms"`
	ElapsedMs int   `json:"elapsed_ms"`
	Seen      []int `json:"seen"`
	Path      struct {
		Local string `json:"local"`
		Peer  string `json:"peer"`
	} `json:"path"`
}

func (s *Server) onPunchResult(c *Conn, m *Msg) {
	k, side, _ := s.callOf(c, m.Data)
	if k == nil || !s.lim.allow("punch:"+k.id, punchMsgRate) {
		return
	}
	var d punchResult
	if json.Unmarshal(m.Data, &d) != nil {
		return
	}
	k.mu.Lock()
	if k.state != csAccepted || d.Round != k.pu.round || d.Round == 0 {
		k.mu.Unlock()
		return
	}
	ps := &k.pu.sides[side]
	if len(d.Seen) > 0 && len(ps.seen) < seenKept {
		for _, p := range d.Seen {
			if p >= 1 && p <= 65535 && len(ps.seen) < seenKept {
				ps.seen = append(ps.seen, p)
			}
		}
	}
	n := d.Round
	switch {
	case d.OK:
		path := clip(d.Path.Peer, 64)
		k.setRound(n, "ok", d.ElapsedMs, path)
		first := k.rec.P2PAt == 0
		if first {
			k.rec.P2PAt = nowS()
		}
		if side == 0 { // the caller's peer: the callee's address on the direct path
			k.rec.P2P = path
		} else if k.rec.P2P == "" {
			k.rec.P2P = path
		}
		k.rec.Punch = stopP2P
		k.punchStop()
		strat := k.pu.cur.Strategy
		k.mu.Unlock()
		s.punchEvent(k, schedEvent{Kind: evPunched}, side)
		if first {
			s.logf("call %s: direct path (round %d %s, %d ms, %s)", k.id, n, strat, d.ElapsedMs, path)
		}
	case d.Busy && side == 0:
		k.setRound(n, "busy", 0, "")
		k.mu.Unlock()
		if to := s.other(k, 0); to != nil {
			to.event("punch_info", obj{"call_id": k.id, "round": n, "stop": true})
		}
		s.punchEvent(k, schedEvent{Kind: evBusy, EndsIn: time.Duration(d.EndsInMs) * time.Millisecond, Pressure: d.Pressure}, 0)
	case d.Early:
		cur := k.pu.cur
		h := k.pu.hist
		h.FilterS1Failed = h.FilterS1Failed || cur.ByFilter
		h.Host4Failed = h.Host4Failed || cur.Host4
		next, _, _, _ := s.planNow(k, h)
		changed := next.key() != cur.key()
		if changed {
			k.pu.hist = h
			k.setRound(n, "early", 0, "")
		}
		k.mu.Unlock()
		if changed {
			s.punchEvent(k, schedEvent{Kind: evEarly, PlanChanged: true}, side)
		}
	default:
		ps.gotFinal = true
		done := k.pu.sides[0].gotFinal && k.pu.sides[1].gotFinal && k.pu.sched.Running
		if done {
			k.setRound(n, "fail", 0, "")
		}
		k.mu.Unlock()
		if done {
			s.roundFailed(k)
		}
	}
}

type punchUpdate struct {
	Why  string          `json:"why"`
	Nat  json.RawMessage `json:"nat"`
	Cand json.RawMessage `json:"cand"`
}

func (s *Server) onPunchUpdate(c *Conn, m *Msg) {
	k, side, _ := s.callOf(c, m.Data)
	if k == nil || !s.lim.allow("punch:"+k.id, punchMsgRate) {
		return
	}
	var d punchUpdate
	if json.Unmarshal(m.Data, &d) != nil {
		return
	}
	k.mu.Lock()
	if k.state != csAccepted || k.pu.sched.Stop == stopSecure {
		k.mu.Unlock()
		return
	}
	if len(d.Nat) > 0 {
		_, udp := natOut(d.Nat)
		if side == 0 {
			k.a.natUDP = udp
		} else {
			k.b.natUDP = udp
		}
	}
	before, _, _, _ := s.planNow(k, k.pu.hist)
	s.punchSideSet(k, side, d.Nat, d.Cand, c)
	after, _, _, _ := s.planNow(k, k.pu.hist)
	stop := k.pu.sched.Stop
	k.mu.Unlock()
	switch d.Why {
	case "network":
		s.punchEvent(k, schedEvent{Kind: evNetwork}, side)
	case "profile":
		// the node's first profile: the next round uses it; a call stopped by the plan plans again when it changed
		if stop == stopDeferred && before.key() != after.key() {
			s.punchEvent(k, schedEvent{Kind: evNetwork}, side)
		}
	case "path_lost":
		k.mu.Lock()
		k.rec.Punch = "path_lost"
		k.mu.Unlock()
		s.punchEvent(k, schedEvent{Kind: evPathLost}, side)
	case "peer_silent":
		s.punchEvent(k, schedEvent{Kind: evPeerSilent, Side: side}, side)
	case "peer_back":
		s.punchEvent(k, schedEvent{Kind: evPeerBack, Side: side}, side)
	}
}

// onPunchInfo: only {round, port} goes on, made again (S2, S2B: step 4); anything else is dropped (security.md 11.1)
func (s *Server) onPunchInfo(c *Conn, m *Msg) {
	k, side, _ := s.callOf(c, m.Data)
	if k == nil || !s.lim.allow("punch:"+k.id, punchMsgRate) {
		return
	}
	var d struct {
		Round *int `json:"round"`
		Port  *int `json:"port"`
	}
	json.Unmarshal(m.Data, &d)
	k.mu.Lock()
	ok := k.state == csAccepted && d.Round != nil && d.Port != nil && *d.Round >= 0 && *d.Round <= 1000 &&
		*d.Round == k.pu.round && *d.Port >= 1 && *d.Port <= 65535
	k.mu.Unlock()
	if !ok {
		s.logOnce(k, "info", "call %s: a punch_info dropped (only round and port are passed on)", k.id)
		return
	}
	if to := s.other(k, side); to != nil {
		to.event("punch_info", obj{"call_id": k.id, "round": *d.Round, "port": *d.Port})
	}
}

// onRelayBound: the relay saw a call's allocation bind from a new address (its R, nat-traversal.md 4.5)
func (s *Server) onRelayBound(k *Call, side int, addr *net.UDPAddr) {
	k.mu.Lock()
	ps := &k.pu.sides[side]
	same := ps.r != nil && ps.r.IP.Equal(addr.IP) && ps.r.Port == addr.Port
	ps.r = addr
	// the other side gets it only when it changes what this side's srflx was in the round (an EIM or open side)
	easy := ps.nat.Map == "EIM" || ps.nat.Open
	changed := !same && easy && k.pu.round > 0 && ps.srflx != addr.String() && k.state == csAccepted
	k.mu.Unlock()
	if changed {
		s.punchEvent(k, schedEvent{Kind: evNewSrflx}, side)
	}
}

// punchWS: a side moved to the WS relay (relay_switch); back on UDP on both: udp_back
func (s *Server) punchRelayMode(k *Call) {
	k.mu.Lock()
	ws := false
	for _, a := range k.alloc {
		ws = ws || s.relay.liveMode(a) == "ws"
	}
	stop := k.pu.sched.Stop
	begun := k.pu.begun
	k.mu.Unlock()
	if !begun {
		return
	}
	if ws {
		s.punchEvent(k, schedEvent{Kind: evWS}, 0)
	} else if stop == stopWS {
		s.punchEvent(k, schedEvent{Kind: evUDPBack}, 0)
	}
}

// liveMode: an allocation's mode, "" when there is none or it was released (r.mu: k.mu may be held)
func (r *Relay) liveMode(a *Alloc) string {
	if a == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.gone {
		return ""
	}
	return a.mode
}

// spareR: where the identity's fresh spare allocation was seen bound (its R), nil none
func (r *Relay) spareR(who string) *net.UDPAddr {
	r.mu.Lock()
	defer r.mu.Unlock()
	var best *Alloc
	for _, a := range r.byHint { // (spares are few against calls: no index of their own)
		if a.spare && a.owner == who && !a.gone && a.cur != nil && time.Since(a.lastRx) < allocIdle && (best == nil || a.lastRx.After(best.lastRx)) {
			best = a
		}
	}
	if best == nil {
		return nil
	}
	ad := *best.cur.addr
	return &ad
}
