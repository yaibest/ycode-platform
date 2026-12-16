package server

import (
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"ycode-platform/internal/npf"
)

// Calls (signaling.md "呼叫与端到端连接"): the caller's call, the callee's
// incoming and its answer, the handshake carried, the relays allocated
// before the incoming goes (the caller's in the call's reply), the ends.
// No hole punching yet: no punch_start, so both sides stay on the relay.

const (
	incomingWait = 20 * time.Second
	setupLimit   = 30 * time.Second
	hsMax        = 8   // handshake messages carried per call before handshake_done
	hsBytes      = 512 // each
	switchesMax  = 2   // relay_switch reallocations before call_established
	endedKeep    = 10 * time.Minute
	callsPerNode = 256 // calls at once per identity
)

const (
	csSetup = iota
	csAccepted
	csEnded
)

type party struct {
	node   uint64   // a node's number
	key    [32]byte // a client's key (node 0)
	ip     string
	app    string
	natUDP bool
}

type Call struct {
	mu          sync.Mutex
	id          string // base64url of the 16 bytes
	auth        string
	share       bool
	state       int
	a, b        party // caller, callee
	alloc       [2]*Alloc
	hs          int
	hsDone      bool
	established bool
	switches    int
	start       time.Time
	endedAt     time.Time
	rec         CallRecord
}

func (s *Server) partyConn(p *party) *Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.node != 0 {
		return s.nodes[p.node]
	}
	return s.clients[p.key]
}

func partyOf(c *Conn) party {
	p := party{ip: c.ip, natUDP: true}
	if c.role == "node" {
		p.node = c.number
	} else {
		p.key = c.key
	}
	if c.appName != "" {
		p.app = c.appName + " " + c.appVer
	}
	return p
}

func (p *party) is(c *Conn) bool {
	if p.node != 0 {
		return c.role == "node" && c.number == p.node
	}
	return c.role == "client" && c.key == p.key
}

func (p *party) String() string {
	if p.node != 0 {
		return strconv.FormatUint(p.node, 10)
	}
	return "client:" + strconv.FormatUint(npf.FP(p.key[:]), 10)
}

type callData struct {
	CallID string          `json:"call_id"`
	Callee string          `json:"callee"`
	Auth   string          `json:"auth"`
	Hs     string          `json:"hs"`
	Cpace  string          `json:"cpace"`
	Grant  string          `json:"grant"`
	Ident  string          `json:"ident"`
	Tcert  string          `json:"tcert"`
	Share  bool            `json:"share"`
	Nat    json.RawMessage `json:"nat"`
}

// the profile passed on: what the other side may see of it (no pub_proof, no pm)
func natOut(raw json.RawMessage) (json.RawMessage, bool) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return json.RawMessage(`{"udp":true}`), true
	}
	delete(m, "pub_proof")
	delete(m, "pm")
	udp, ok := m["udp"].(bool)
	if !ok {
		udp = true
	}
	b, _ := json.Marshal(m)
	return b, udp
}

func (s *Server) onCall(c *Conn, m *Msg) {
	var d callData
	if json.Unmarshal(m.Data, &d) != nil {
		c.fail(m, "bad_request", "data")
		return
	}
	cid, err := npf.UnB64N(d.CallID, 16)
	hs, err2 := npf.UnB64(d.Hs)
	if err != nil || err2 != nil || len(hs) == 0 || len(hs) > hsBytes {
		c.fail(m, "bad_request", "call_id")
		return
	}
	if d.Auth != "ik" && d.Auth != "pake" && d.Auth != "grant" {
		c.fail(m, "bad_request", "auth")
		return
	}
	if d.Share && d.Auth != "pake" {
		c.fail(m, "bad_request", "share")
		return
	}
	if d.Auth == "grant" {
		c.fail(m, "unavailable", "") // no hosted trust: the platform signs no grants
		return
	}
	if d.Auth == "pake" {
		if _, err := npf.UnB64N(d.Cpace, 32); err != nil {
			c.fail(m, "bad_request", "cpace")
			return
		}
	}
	if !s.lim.allow("call:"+strconv.FormatUint(c.fp, 10), callsPerConn) {
		c.fail(m, "rate_limited", "")
		return
	}
	num := npf.ParseNumber(d.Callee)
	callee := (*Conn)(nil)
	calleeUDP := true
	if num != 0 {
		s.mu.Lock()
		if callee = s.nodes[num]; callee != nil {
			calleeUDP = callee.natUDP
		}
		s.mu.Unlock()
	}
	if callee == nil || callee == c {
		c.fail(m, "unavailable", "") // not there, offline: the same answer (security.md 6)
		return
	}
	id := npf.B64(cid)
	natA, udpA := natOut(d.Nat)
	k := &Call{id: id, auth: d.Auth, share: d.Share, a: partyOf(c), b: partyOf(callee), start: time.Now()}
	k.a.natUDP = udpA
	k.b.natUDP = calleeUDP
	k.rec = CallRecord{CallID: id, Start: nowS(), Caller: k.a.String(), CallerIP: c.ip, CallerApp: k.a.app,
		Callee: k.b.String(), CalleeIP: callee.ip, Auth: d.Auth, Result: "calling"}
	s.mu.Lock()
	if _, dup := s.calls[id]; dup {
		s.mu.Unlock()
		c.fail(m, "conflict", "")
		return
	}
	s.calls[id] = k
	s.mu.Unlock()

	// relays for both sides now: the caller binds while the callee answers; on the callee owner's plan (plans.go).
	// No relay means no path in this version (no hole punching yet): a used-up quota refuses the call
	terms := s.relayPolicy(num)
	if !terms.allow && terms.reason == "quota" {
		s.mu.Lock()
		delete(s.calls, id)
		s.mu.Unlock()
		c.fail(m, "quota", "")
		return
	}
	if terms.allow {
		sel := &nodeSel{level: terms.level, pref: terms.pref}
		if rep := s.probes.get(num); rep != nil {
			sel.rtt = map[string]int{}
			for _, x := range rep.Results {
				sel.rtt[x.ID] = x.RTT
			}
		}
		k.alloc[0], k.alloc[1] = s.relay.allocPair(k, k.a.natUDP, k.b.natUDP, sel)
		if terms.billTo != "" {
			s.prefMissed(terms.billTo, sel.missed)
		}
		s.relay.setTerms(terms, k.alloc[0], k.alloc[1])
		k.rec.Relays = append(k.rec.Relays, k.alloc[0].mode+"/"+k.alloc[1].mode)
		if k.alloc[0] != nil && k.alloc[0].node != nil {
			k.rec.Node = k.alloc[0].node.id
		}
		k.rec.BillTo = terms.billTo
	}
	rep := obj{}
	if k.alloc[0] != nil {
		rep["relay"] = s.relay.describe(k.alloc[0])
	}
	c.reply(m, rep)

	caller := obj{"kind": "client", "id": strconv.FormatUint(c.fp, 10), "anonymous": c.account == "",
		"paired_by_server": false, "hosted": false}
	if c.role == "node" {
		caller["kind"] = "node"
		caller["id"] = strconv.FormatUint(c.number, 10)
	}
	if c.appName != "" {
		caller["app"] = obj{"name": c.appName, "ver": c.appVer}
	}
	inc := obj{"call_id": id, "caller": caller, "auth": d.Auth, "hs": d.Hs, "nat": natA, "cand": []any{}}
	if d.Auth == "pake" {
		inc["cpace"] = d.Cpace
		if d.Ident != "" {
			inc["ident"] = d.Ident
		}
	}
	if k.alloc[1] != nil {
		inc["relay"] = s.relay.describe(k.alloc[1])
	}
	s.logf("call %s: %s -> %s (%s%s), relay %s", id, k.a.String(), k.b.String(), d.Auth,
		map[bool]string{true: ", share code", false: ""}[d.Share], k.rec.Relays)
	callee.request("incoming", inc, incomingWait, func(r *Msg) { s.answered(k, r) })
}

type incomingReply struct {
	Hs    string          `json:"hs"`
	Cpace string          `json:"cpace"`
	Nat   json.RawMessage `json:"nat"`
}

// the callee's answer to incoming (nil: none in 20 s, or it went)
func (s *Server) answered(k *Call, r *Msg) {
	caller := s.partyConn(&k.a)
	if r == nil || r.Status != "ok" {
		code := "timeout"
		if r != nil {
			code = r.Error
			if code == "" {
				code = "unavailable"
			}
		}
		if caller != nil {
			caller.event("call_rejected", obj{"call_id": k.id, "error": code})
		}
		s.endCall(k, code, "callee", true)
		return
	}
	var d incomingReply
	json.Unmarshal(r.Data, &d)
	if _, err := npf.UnB64(d.Hs); err != nil || d.Hs == "" {
		if caller != nil {
			caller.event("call_rejected", obj{"call_id": k.id, "error": "bad_request"})
		}
		s.endCall(k, "bad_request", "callee", true)
		return
	}
	natB, udpB := natOut(d.Nat)
	k.mu.Lock()
	if k.state != csSetup {
		k.mu.Unlock()
		return
	}
	k.state = csAccepted
	k.b.natUDP = udpB
	k.rec.Accepted = nowS()
	k.rec.Result = "accepted"
	k.mu.Unlock()
	s.relay.accepted(k)
	acc := obj{"call_id": k.id, "hs": d.Hs, "nat": natB, "cand": []any{}}
	if d.Cpace != "" {
		acc["cpace"] = d.Cpace
	}
	if k.alloc[0] != nil {
		acc["relay"] = s.relay.describe(k.alloc[0])
	}
	if caller == nil {
		s.endCall(k, "transport_lost", "caller", true)
		if callee := s.partyConn(&k.b); callee != nil {
			callee.event("call_ended", obj{"call_id": k.id, "reason": "transport_lost"})
		}
		return
	}
	caller.event("call_accepted", acc)
	s.logf("call %s: accepted", k.id)
}

// the call of a message (a call_id of a call this connection is a party to): the call and its side (0 caller)
func (s *Server) callOf(c *Conn, raw json.RawMessage) (*Call, int, map[string]any) {
	var d map[string]any
	if json.Unmarshal(raw, &d) != nil {
		return nil, 0, nil
	}
	id, _ := d["call_id"].(string)
	s.mu.Lock()
	k := s.calls[id]
	s.mu.Unlock()
	if k == nil {
		return nil, 0, d
	}
	if k.a.is(c) {
		return k, 0, d
	}
	if k.b.is(c) {
		return k, 1, d
	}
	return nil, 0, d
}

func (s *Server) other(k *Call, side int) *Conn {
	if side == 0 {
		return s.partyConn(&k.b)
	}
	return s.partyConn(&k.a)
}

func (s *Server) onHandshake(c *Conn, m *Msg) {
	k, side, d := s.callOf(c, m.Data)
	if k == nil || side != 0 {
		return
	}
	msg, _ := d["msg"].(string)
	b, err := npf.UnB64(msg)
	k.mu.Lock()
	ok := err == nil && len(b) > 0 && len(b) <= hsBytes && k.hs < hsMax && !k.hsDone && k.state != csEnded
	k.hs++
	k.mu.Unlock()
	if !ok {
		return
	}
	if to := s.other(k, 0); to != nil {
		to.event("handshake", obj{"call_id": k.id, "step": 3, "msg": msg})
	}
}

func (s *Server) onHandshakeDone(c *Conn, m *Msg) {
	if k, side, _ := s.callOf(c, m.Data); k != nil && side == 1 {
		k.mu.Lock()
		k.hsDone = true
		k.mu.Unlock()
	}
}

func (s *Server) onCallEstablished(c *Conn, m *Msg) {
	if k, side, _ := s.callOf(c, m.Data); k != nil && side == 1 {
		k.mu.Lock()
		was := k.established
		k.established = true
		k.mu.Unlock()
		if !was {
			s.logf("call %s: established", k.id)
		}
	}
}

func (s *Server) onCallEnd(c *Conn, m *Msg) {
	k, side, d := s.callOf(c, m.Data)
	c.reply(m, nil)
	if k == nil {
		return
	}
	reason, _ := d["reason"].(string)
	if len(reason) > 31 || reason == "" {
		reason = "closed"
	}
	by := map[int]string{0: "caller", 1: "callee"}[side]
	if peer, _ := d["peer"].(bool); peer {
		by = map[int]string{0: "callee", 1: "caller"}[side]
	}
	if s.endCall(k, reason, by, false) {
		if to := s.other(k, side); to != nil {
			to.event("call_ended", obj{"call_id": k.id, "reason": reason})
		}
	}
}

// endCall: the call over (its allocations go), recorded once; true the first time
func (s *Server) endCall(k *Call, reason, by string, rejected bool) bool {
	k.mu.Lock()
	if k.state == csEnded {
		k.mu.Unlock()
		return false
	}
	k.state = csEnded
	k.endedAt = time.Now()
	if rejected {
		k.rec.Result = reason
	} else {
		k.rec.End = nowS()
		k.rec.EndReason = reason
		k.rec.EndedBy = by
	}
	al := k.alloc
	k.mu.Unlock()
	for i := 0; i < 2; i++ {
		if a := al[i]; a != nil {
			up := s.relay.release(a)
			if i == 0 {
				k.rec.Up += up
			} else {
				k.rec.Down += up
			}
		}
	}
	s.store.Record(&k.rec)
	s.countRelayed(k.rec.Up + k.rec.Down)
	s.logf("call %s: ended (%s, by %s), relayed %d/%d bytes", k.id, reason, by, k.rec.Up, k.rec.Down)
	return true
}

type switchData struct {
	CallID      string          `json:"call_id"`
	Mode        string          `json:"mode"`
	Unreachable bool            `json:"unreachable"`
	Nat         json.RawMessage `json:"nat"`
}

// relay_switch: the sender's side moves to the WS relay (its UDP relay is
// unreachable) or back to UDP; the other side keeps its allocation.
// Both sides get the new pair (signaling.md "中转方式的选择").
func (s *Server) onRelaySwitch(c *Conn, m *Msg) {
	k, side, _ := s.callOf(c, m.Data)
	if k == nil {
		return
	}
	var d switchData
	json.Unmarshal(m.Data, &d)
	if !s.lim.allow("switch:"+k.id, rate{6, 30 * time.Second}) {
		return
	}
	k.mu.Lock()
	if k.state != csAccepted || k.alloc[side] == nil {
		k.mu.Unlock()
		return
	}
	cur := k.alloc[side]
	want := cur.mode
	switch {
	case d.Unreachable:
		want = "" // one server: nowhere else to allocate; the allocation is sent again
	case d.Mode == "ws":
		want = "ws"
	case d.Mode == "udp" && s.relay.hasUDP():
		want = "udp"
	}
	realloc := want != "" && want != cur.mode
	if realloc && !k.established && k.switches >= switchesMax {
		k.mu.Unlock()
		return
	}
	if realloc {
		k.switches++
	}
	k.mu.Unlock()
	if realloc {
		other := k.alloc[1-side]
		na := s.relay.allocNear(k, side, want == "udp", other)
		s.relay.replace(cur, na, other)
		k.mu.Lock()
		k.alloc[side] = na
		k.rec.Relays = append(k.rec.Relays, map[int]string{0: "caller:", 1: "callee:"}[side]+na.mode)
		k.mu.Unlock()
		s.logf("call %s: %s side to the %s relay", k.id, map[int]string{0: "caller", 1: "callee"}[side], na.mode)
	}
	for i := 0; i < 2; i++ {
		var to *Conn
		if i == 0 {
			to = s.partyConn(&k.a)
		} else {
			to = s.partyConn(&k.b)
		}
		if to != nil && k.alloc[i] != nil && (realloc || i == side) {
			to.event("relay_switch", obj{"call_id": k.id, "relay": s.relay.describe(k.alloc[i])})
		}
	}
}

func (s *Server) onRelayRelease(c *Conn, m *Msg) {
	k, side, _ := s.callOf(c, m.Data)
	if k == nil || side != 0 {
		return
	}
	for i := 0; i < 2; i++ {
		if a := k.alloc[i]; a != nil {
			s.relay.release(a)
		}
	}
}

func (s *Server) onNatReport(c *Conn, m *Msg) {
	var d struct {
		Nat json.RawMessage `json:"nat"`
	}
	if json.Unmarshal(m.Data, &d) == nil && len(d.Nat) > 0 && len(d.Nat) <= jsonMax {
		_, udp := natOut(d.Nat)
		ip, seen := s.pubSeen(c, d.Nat)
		s.mu.Lock() // (read by the callers' goroutines)
		c.nat, c.natUDP, c.pubIP, c.pubSeen = d.Nat, udp, ip, seen
		s.mu.Unlock()
	}
}

func (s *Server) onPunchUpdate(c *Conn, m *Msg) {
	if k, side, d := s.callOf(c, m.Data); k != nil {
		if raw, err := json.Marshal(d["nat"]); err == nil {
			_, udp := natOut(raw)
			k.mu.Lock()
			if side == 0 {
				k.a.natUDP = udp
			} else {
				k.b.natUDP = udp
			}
			k.mu.Unlock()
		}
	}
}

// a party's connection went: a call not accepted yet ends (an established
// one goes on over its relay: the nodes report call_end after the next login)
func (s *Server) callsConnGone(c *Conn) {
	s.mu.Lock()
	var mine []*Call
	for _, k := range s.calls {
		if k.a.is(c) || k.b.is(c) {
			mine = append(mine, k)
		}
	}
	s.mu.Unlock()
	for _, k := range mine {
		k.mu.Lock()
		setup := k.state == csSetup
		k.mu.Unlock()
		if !setup || s.partyConn(&k.a) != nil && s.partyConn(&k.b) != nil {
			continue
		}
		if k.a.is(c) {
			if to := s.partyConn(&k.b); to != nil {
				to.event("call_ended", obj{"call_id": k.id, "reason": "transport_lost"})
			}
		} else if to := s.partyConn(&k.a); to != nil {
			to.event("call_rejected", obj{"call_id": k.id, "error": "unavailable"})
		}
		s.endCall(k, "transport_lost", "server", true)
	}
}

// the calls' clock: setups that took too long, ended calls forgotten after
// endedKeep, live ones whose relay went idle (both allocations freed)
func (s *Server) callsSweep() {
	now := time.Now()
	s.mu.Lock()
	var all []*Call
	for _, k := range s.calls {
		all = append(all, k)
	}
	s.mu.Unlock()
	for _, k := range all {
		k.mu.Lock()
		st, ended := k.state, k.endedAt
		k.mu.Unlock()
		switch {
		case st == csEnded && now.Sub(ended) > endedKeep:
			s.mu.Lock()
			delete(s.calls, k.id)
			s.mu.Unlock()
		case st == csSetup && now.Sub(k.start) > setupLimit:
			if to := s.partyConn(&k.a); to != nil {
				to.event("call_rejected", obj{"call_id": k.id, "error": "timeout"})
			}
			s.endCall(k, "timeout", "server", true)
		case st == csAccepted && s.relay.idle(k):
			s.endCall(k, "idle", "server", false)
		}
	}
}
