package server

import (
	"encoding/json"
	"math/rand/v2"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/ipv4"

	"ycode-platform/internal/npf"
)

// NAT probing (nat-traversal.md 4.1, 4.2, 6.4; ycode platform.md PN1, PN3, PN4):
//   - E1 is the UDP relay's first public address: the relay's own socket, a packet the relay does not claim (its
//     RELAY_DATA and control packets authenticate under an allocation's key) and of a probe's length is tried as a
//     probe. E2 is the same IP on --probe-udp (a socket of its own, probes only). E3 is a relay server's UDP relay
//     port on another public IP (probee3.go; the tests' --test-probe-e3 when set); without one the mapping of a node
//     whose M1 = M2 stays UNKNOWN (libnpf: treated as a hard side).
//   - a relay server answers on its UDP relay ports with this same code in its relay mode (PN2: no secrets there):
//     its day keys come from the platform over the node connection (today's and tomorrow's probe_key, never
//     probe_master or ticket_secret), so it checks the envelope, the time window and the length but not the ticket
//     (any 28 bytes), limits by source IP only (no id it could trust), and its BIND_RESP carries no address proof
//     (libnpf keeps only E1's: natprobe.c takes has_proof from txs[0]).
//   - a request opens under the day's probe_key (today's, yesterday's; tomorrow's in the last minute of a day: a
//     clock a little ahead), carries a ticket we signed, a ts_ms within 60 s; anything else is dropped unanswered.
//   - BIND_REQ: a BIND_RESP with the source address, our time and the address proof, at most the request's length.
//     BOUNCE_REQ: one BIND_RESP to the source (no proof) and one to the target, which must be at the source's IP,
//     the two together at most the request's length; both from the socket the request came in on.
//   - the welcome and the keys event carry the ticket (24 h), today's and tomorrow's probe_key and the endpoints;
//     keys is pushed to every connection once a day, in the hour before UTC midnight, each at its own minute.

const (
	ticketLife     = 24 * time.Hour
	proofLife      = 10 * time.Minute
	probeWindowMs  = 60000
	probeRespMin   = npf.SivTag + npf.PktHdr + 15 // a BIND_RESP of IPv4 without a proof: 47
	probeTable     = 20000                        // ids and IPs counted at once (each); past it a new one is dropped until the sweep
	probeKeysKept  = 4                            // day keys cached (derived; on a relay server: given); past it the farthest day goes
	keysPushWindow = 3500                         // s: the keys event's spread in the last hour of a UTC day
)

var (
	probePerID = rate{40, 50 * time.Millisecond} // 20 a second, a burst of 40 (nat-traversal.md 4.1)
	probePerIP = rate{400, 5 * time.Millisecond} // 200 a second, a burst of 400
)

type natProbe struct {
	master, secret []byte // nil on a relay server (relay)
	relay          bool   // a relay server's: keys given (setDayKeys), tickets not checked, no proof, no per-id limit

	mu    sync.Mutex // guards the rest (the UDP readers' goroutines, the sweep)
	keys  map[uint32]*npf.SivKeys
	byID  map[uint64]*bucket
	byIP  map[string]*bucket
	stats probeStats
}

// probeStats: what the probe server did (tests; counted, never reset)
type probeStats struct {
	Answered, Bounced, Dropped, Limited int
}

func newNatProbe(master, secret []byte) *natProbe {
	return &natProbe{master: master, secret: secret, keys: map[uint32]*npf.SivKeys{}, byID: map[uint64]*bucket{},
		byIP: map[string]*bucket{}}
}

// newRelayProbe: a relay server's probe; it answers nothing until setDayKeys
func newRelayProbe() *natProbe {
	return &natProbe{relay: true, keys: map[uint32]*npf.SivKeys{}, byID: map[uint64]*bucket{}, byIP: map[string]*bucket{}}
}

// setDayKeys (a relay server): the day keys the platform sent; the probeKeysKept latest days are kept (the oldest
// goes: yesterday's stays while today's and tomorrow's come, for a device a little behind)
func (p *natProbe) setDayKeys(ks []dayKey) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, x := range ks {
		kb, err := npf.UnB64N(x.Key, 32)
		if err != nil || x.Day <= 0 || x.Day > 1<<32-1 {
			continue
		}
		p.keys[uint32(x.Day)] = npf.SivDerive(kb, npf.LabelProbe)
		n++
	}
	for len(p.keys) > probeKeysKept {
		var lo uint32 = 1<<32 - 1
		for d := range p.keys {
			lo = min(lo, d)
		}
		delete(p.keys, lo)
	}
	return n
}

// dayKeys: the SIV keys of a day, nil when a relay server has none for it (locked)
func (p *natProbe) dayKeys(day uint32) *npf.SivKeys {
	if k := p.keys[day]; k != nil || p.relay {
		return k
	}
	if len(p.keys) >= probeKeysKept {
		for d := range p.keys {
			if d+1 < day || d > day+1 {
				delete(p.keys, d)
			}
		}
	}
	pk := npf.ProbeKey(p.master, day)
	k := npf.SivDerive(pk[:], npf.LabelProbe)
	if len(p.keys) < probeKeysKept {
		p.keys[day] = k
	}
	return k
}

// take one token of key's bucket in m (locked); false over the rate, or a new key with the table full
func take[K comparable](m map[K]*bucket, key K, r rate, now time.Time) bool {
	b := m[key]
	if b == nil {
		if len(m) >= probeTable {
			return false
		}
		b = &bucket{tokens: r.burst, at: now, r: r}
		m[key] = b
	}
	b.tokens = min(b.tokens+float64(now.Sub(b.at))/float64(b.r.per), b.r.burst)
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (p *natProbe) sweep() {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for k, b := range p.byID {
		if b.tokens+float64(now.Sub(b.at))/float64(b.r.per) >= b.r.burst {
			delete(p.byID, k)
		}
	}
	for k, b := range p.byIP {
		if b.tokens+float64(now.Sub(b.at))/float64(b.r.per) >= b.r.burst {
			delete(p.byIP, k)
		}
	}
}

func (p *natProbe) drop(limited bool) {
	if limited {
		p.stats.Limited++
	} else {
		p.stats.Dropped++
	}
}

// open: the request, its keys and the ticket's id; nil when it is not one of ours (locked)
func (p *natProbe) open(b []byte, now time.Time) (*npf.Pkt, *npf.SivKeys, uint64) {
	day := uint32(now.Unix() / 86400)
	days := []uint32{day, day - 1}
	if now.Unix()%86400 >= 86400-probeWindowMs/1000 {
		days = append(days, day+1)
	}
	for _, d := range days {
		k := p.dayKeys(d)
		if k == nil {
			continue
		}
		pk, err := k.PktOpen(npf.DirReq, b)
		if err != nil {
			continue
		}
		if pk.Type != npf.PktBindReq && pk.Type != npf.PktBounceReq || len(pk.Body) < npf.TicketLen {
			return nil, nil, 0
		}
		if dt := int64(int32(uint32(now.UnixMilli()) - pk.TsMs)); dt > probeWindowMs || dt < -probeWindowMs {
			return nil, nil, 0
		}
		if p.relay { // (PN2: a relay server cannot check a ticket; the per-IP limit is all it has)
			return pk, k, 0
		}
		id, ok := npf.TicketCheck(p.secret, pk.Body[:npf.TicketLen], now.Unix())
		if !ok {
			return nil, nil, 0
		}
		return pk, k, id
	}
	return nil, nil, 0
}

// input: true when b was a probe server's request (answered, or dropped once it opened); false when it is not
// one (not of a probe's length, or not authenticated: the caller drops it)
func (p *natProbe) input(f *udpFrom, b []byte, send func(*udpFrom, []byte)) bool {
	if len(b) < npf.ProbeReqMin || len(b) > npf.ProbeReqMax {
		return false
	}
	now := time.Now()
	p.mu.Lock()
	pk, k, id := p.open(b, now)
	if pk == nil {
		p.drop(false)
		p.mu.Unlock()
		return false
	}
	if !take(p.byIP, f.addr.IP.String(), probePerIP, now) || !p.relay && !take(p.byID, id, probePerID, now) {
		p.drop(true)
		p.mu.Unlock()
		return true
	}
	var out [][]byte
	var to []*udpFrom
	srv := uint64(now.UnixMilli())
	switch pk.Type {
	case npf.PktBindReq:
		var proof []byte
		if !p.relay {
			proof = npf.Proof(p.secret, id, f.addr.IP, uint32(now.Add(proofLife).Unix()))
		}
		body := npf.BindRespBody(f.addr, srv, proof)
		lo := npf.SivTag + npf.PktHdr + len(body)
		if w, err := k.PktSeal(npf.DirResp, npf.PktBindResp, pk.Txid[:], pk.TsMs, body, lo+int(randN(uint32(len(b)-lo+1)))); err == nil {
			out, to = append(out, w), append(to, f)
			p.stats.Answered++
		}
	case npf.PktBounceReq:
		t := pk.Body[npf.TicketLen:]
		src := f.addr.IP.To4()
		if len(t) < npf.BounceTarget || t[0] != 4 || src == nil || !net.IP(t[3:7]).Equal(src) || npf.LE16(t[1:]) == 0 {
			p.drop(false)
			break
		}
		target := &udpFrom{addr: &net.UDPAddr{IP: net.IP(append([]byte{}, t[3:7]...)), Port: int(npf.LE16(t[1:]))},
			sock: f.sock, dst: f.dst}
		// the acknowledgement in [47, len - 47], the bounce in [47, len - the acknowledgement]
		la := probeRespMin + int(randN(uint32(len(b)-2*probeRespMin+1)))
		lb := probeRespMin + int(randN(uint32(len(b)-la-probeRespMin+1)))
		a, err1 := k.PktSeal(npf.DirResp, npf.PktBindResp, pk.Txid[:], pk.TsMs, npf.BindRespBody(f.addr, srv, nil), la)
		c, err2 := k.PktSeal(npf.DirResp, npf.PktBindResp, t[7:19], pk.TsMs, npf.BindRespBody(target.addr, srv, nil), lb)
		if err1 == nil && err2 == nil {
			out, to = append(out, a, c), append(to, f, target)
			p.stats.Bounced++
		}
	}
	p.mu.Unlock()
	for i, w := range out {
		send(to[i], w)
	}
	return true
}

// ---- E2: a socket of its own ----

func (r *Relay) listenProbe(addr string) (*net.UDPAddr, error) {
	pc, err := net.ListenPacket("udp4", addr)
	if err != nil {
		return nil, err
	}
	us := &udpSock{raw: pc, pc: ipv4.NewPacketConn(pc), local: pc.LocalAddr().(*net.UDPAddr)}
	if us.local.IP.IsUnspecified() {
		us.pc.SetControlMessage(ipv4.FlagDst, true)
	}
	r.probeSocks = append(r.probeSocks, us)
	go func() {
		buf := make([]byte, 2048)
		for {
			n, cm, from, err := us.pc.ReadFrom(buf)
			if err != nil {
				return
			}
			ua, ok := from.(*net.UDPAddr)
			if !ok {
				continue
			}
			f := &udpFrom{addr: ua, sock: us}
			if cm != nil && cm.Dst != nil {
				f.dst = cm.Dst
			}
			r.nat.input(f, buf[:n], r.sendUDP)
		}
	}()
	return us.local, nil
}

// ---- the welcome, the keys event ----

// probeIP: E1's and E2's IP (the UDP relay's first public address), nil without a UDP relay or a probe
func (s *Server) probeIP() net.IP {
	if s.relay.nat == nil || !s.relay.hasUDP() {
		return nil
	}
	h, _, err := net.SplitHostPort(s.keys.RelayUDP[0])
	if ip := net.ParseIP(h); err == nil && ip != nil && ip.To4() != nil {
		return ip.To4()
	}
	return nil
}

// probeBase: E1 (the UDP relay's first public address), E2 (its IP, the probe port) and the tests' E3
// (--test-probe-e3: it wins over the relay servers' when set); none without a UDP relay
func (s *Server) probeBase() (eps []string, testE3 bool) {
	ip := s.probeIP()
	if ip == nil {
		return nil, false
	}
	h := ip.String()
	eps = []string{s.keys.RelayUDP[0]}
	if s.probePort != 0 {
		eps = append(eps, net.JoinHostPort(h, strconv.Itoa(s.probePort)))
		if s.probeE3 != 0 { // tests: E3 on this host
			h3 := h
			if s.probeE3IP != "" { // (the NAT lab's second public IP: E3 then tells EIM from ADM, EIF from ADF)
				h3 = s.probeE3IP
			}
			eps = append(eps, net.JoinHostPort(h3, strconv.Itoa(s.probeE3)))
			testE3 = true
		}
	}
	return eps, testE3
}

// probeFor: the endpoints of the connection whose ticket names id: E1, E2 and E3 (the tests' or a relay server's,
// probee3.go), locked (s.e3mu)
func (s *Server) probeForLocked(id uint64) []string {
	eps, testE3 := s.probeBase()
	if len(eps) == 2 && !testE3 {
		if e3 := e3Pick(s.e3List, id); e3 != "" {
			eps = append(eps, e3)
		}
	}
	return eps
}

// probeEndpoints: E1, E2 and the tests' E3 (the log; platformIPs adds the relay servers')
func (s *Server) probeEndpoints() []string {
	eps, _ := s.probeBase()
	return eps
}

// ticketID: the id a connection's ticket names (signaling.md: the node's number, else the client id)
func (c *Conn) ticketID() uint64 {
	if c.role == "node" && c.number != 0 {
		return c.number
	}
	return c.fp
}

type dayKey struct {
	Day int64  `json:"day"`
	Key string `json:"key"`
}

// keysInto puts the ticket of c (for id), the probe keys and c's endpoints into a welcome or a keys event; the
// endpoints are what c has now (probee3.go pushes probe when they change)
func (s *Server) keysInto(c *Conn, id uint64, w obj) {
	now := time.Now()
	exp := now.Add(ticketLife).Unix()
	w["ticket"] = npf.B64(npf.Ticket(s.relay.nat.secret, id, uint32(exp)))
	w["ticket_expires"] = exp
	ks := s.relay.nat.dayKeysOf(now.Unix() / 86400)
	w["probe_keys"] = ks
	s.e3mu.Lock()
	eps := s.probeForLocked(id)
	c.probeSent, c.probeSet = strings.Join(eps, " "), true
	s.e3mu.Unlock()
	if len(eps) > 0 {
		w["probe"] = eps // (libnpf takes the endpoints from keys too: without them it would stop probing)
	}
}

// dayKeysOf: the probe keys of day and the next (welcome, keys; and what a relay server gets: probee3.go)
func (p *natProbe) dayKeysOf(day int64) []dayKey {
	ks := make([]dayKey, 2)
	for i := range ks {
		k := npf.ProbeKey(p.master, uint32(day+int64(i)))
		ks[i] = dayKey{day + int64(i), npf.B64(k[:])}
	}
	return ks
}

// keysPush (the sweep, every 5 s): in the last hour of a UTC day, each connection at its own second of it
func (s *Server) keysPush(now time.Time) {
	if s.relay.nat == nil || now.UTC().Hour() != 23 {
		return
	}
	day, sec := now.Unix()/86400, int(now.Unix()%3600)
	type push struct {
		c  *Conn
		id uint64
	}
	var due []push
	each := func(c *Conn) {
		if c.keysDay < day && sec >= c.keysAt {
			c.keysDay = day
			due = append(due, push{c, c.ticketID()})
		}
	}
	s.mu.Lock()
	for _, c := range s.nodes {
		each(c)
	}
	for _, c := range s.clients {
		each(c)
	}
	s.mu.Unlock()
	for _, p := range due {
		w := obj{}
		s.keysInto(p.c, p.id, w)
		p.c.event("keys", w)
	}
}

// keysAtLogin: the connection's second in the push hour; one logging in within that hour has today's push
// already (its welcome)
func (s *Server) keysAtLogin(c *Conn, now time.Time) {
	s.mu.Lock()
	c.keysAt = rand.IntN(keysPushWindow)
	if now.UTC().Hour() == 23 {
		c.keysDay = now.Unix() / 86400
	}
	s.mu.Unlock()
}

// ---- nat_report: the profile kept, pub_ip seen when its proof checks ----

type natSeen struct {
	PubIP    string `json:"pub_ip"`
	PubProof string `json:"pub_proof"`
}

// pubSeen: pub_ip and whether its proof proves it for this connection (its node number or client id)
func (s *Server) pubSeen(c *Conn, nat json.RawMessage) (string, bool) {
	var d natSeen
	if json.Unmarshal(nat, &d) != nil || s.relay.nat == nil {
		return "", false
	}
	ip := net.ParseIP(d.PubIP)
	proof, err := npf.UnB64N(d.PubProof, npf.ProofLen)
	if ip == nil || err != nil {
		return d.PubIP, false
	}
	now := nowS()
	sec := s.relay.nat.secret
	ok := npf.ProofCheck(sec, proof, c.fp, ip, now) || c.number != 0 && npf.ProofCheck(sec, proof, c.number, ip, now)
	return ip.String(), ok
}
