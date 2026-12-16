package server

import (
	"encoding/json"
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"time"

	"golang.org/x/net/ipv4"

	"ycode-platform/internal/npf"
)

// NAT probing (nat-traversal.md 4.1, 4.2, 6.4; ycode platform.md PN1, PN3, PN4):
//   - E1 is the UDP relay's first public address: the relay's own socket, a packet the relay does not claim (its
//     RELAY_DATA and control packets authenticate under an allocation's key) and of a probe's length is tried as a
//     probe. E2 is the same IP on --probe-udp (a socket of its own, probes only). No E3 yet (but the tests' --test-probe-e3): the mapping of a node
//     whose M1 = M2 stays UNKNOWN (libnpf: treated as a hard side).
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
	probeKeysKept  = 4                            // derived day keys cached
	keysPushWindow = 3500                         // s: the keys event's spread in the last hour of a UTC day
)

var (
	probePerID = rate{40, 50 * time.Millisecond} // 20 a second, a burst of 40 (nat-traversal.md 4.1)
	probePerIP = rate{400, 5 * time.Millisecond} // 200 a second, a burst of 400
)

type natProbe struct {
	master, secret []byte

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

// dayKeys: the SIV keys of a day (locked)
func (p *natProbe) dayKeys(day uint32) *npf.SivKeys {
	if k := p.keys[day]; k != nil {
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
	if !take(p.byIP, f.addr.IP.String(), probePerIP, now) || !take(p.byID, id, probePerID, now) {
		p.drop(true)
		p.mu.Unlock()
		return true
	}
	var out [][]byte
	var to []*udpFrom
	srv := uint64(now.UnixMilli())
	switch pk.Type {
	case npf.PktBindReq:
		proof := npf.Proof(p.secret, id, f.addr.IP, uint32(now.Add(proofLife).Unix()))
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

// probeEndpoints: E1 (the UDP relay's first public address) and E2 (its IP, the probe port); none without a UDP relay
func (s *Server) probeEndpoints() []string {
	if s.relay.nat == nil || !s.relay.hasUDP() {
		return nil
	}
	h, _, err := net.SplitHostPort(s.keys.RelayUDP[0])
	if ip := net.ParseIP(h); err != nil || ip == nil || ip.To4() == nil {
		return nil
	}
	eps := []string{s.keys.RelayUDP[0]}
	if s.probePort != 0 {
		eps = append(eps, net.JoinHostPort(h, strconv.Itoa(s.probePort)))
		if s.probeE3 != 0 { // tests: E3 on this host (relay nodes give it otherwise: step 2)
			h3 := h
			if s.probeE3IP != "" { // (the NAT lab's second public IP: E3 then tells EIM from ADM, EIF from ADF)
				h3 = s.probeE3IP
			}
			eps = append(eps, net.JoinHostPort(h3, strconv.Itoa(s.probeE3)))
		}
	}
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

// keysInto puts the ticket of id, the probe keys and the endpoints into a welcome or a keys event
func (s *Server) keysInto(id uint64, w obj) {
	now := time.Now()
	exp := now.Add(ticketLife).Unix()
	w["ticket"] = npf.B64(npf.Ticket(s.relay.nat.secret, id, uint32(exp)))
	w["ticket_expires"] = exp
	day := now.Unix() / 86400
	ks := make([]dayKey, 2)
	for i := range ks {
		k := npf.ProbeKey(s.relay.nat.master, uint32(day+int64(i)))
		ks[i] = dayKey{day + int64(i), npf.B64(k[:])}
	}
	w["probe_keys"] = ks
	if eps := s.probeEndpoints(); len(eps) > 0 {
		w["probe"] = eps // (libnpf takes the endpoints from keys too: without them it would stop probing)
	}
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
		s.keysInto(p.id, w)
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
