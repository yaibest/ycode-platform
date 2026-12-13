package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/net/ipv4"

	"ycode-platform/internal/npf"
)

// The relays (data-channel.md 9, 10): each side of a call has its own
// allocation (relay_id, alloc_key); the UDP relay binds an allocation to
// the address that echoes its cookie, the WS relay to the connection whose
// first message is its bind; the two are bridged when the sides differ.
// Only AnLiu datagrams pass; they are end-to-end sealed already.

const (
	pktRelayBind    = 7
	pktRelayBindAck = 8
	pktRelayPing    = 10

	bindWindowMs   = 60000
	allocIdle      = 120 * time.Second
	queueSide      = 64 << 10 // bytes waiting for a side not bound yet
	queueTotal     = 16 << 20
	queueAge       = 5 * time.Second
	pendingSide    = 64 << 10 // bytes a side may send before the accept
	challengeEvery = 500 * time.Millisecond
	ackMin         = 12 + 20 + 36 // a BIND_ACK, IPv4, unpadded: 68
	ackMax         = 96
	wsQueue        = 1024
	dgramMax       = 1200
	spareT         = 25 // s: the keepalive a spare's ack tells (no learning yet)

	evPaired    = 1
	evPairedUDP = 2
	evPeerGone  = 3
	wsAnl       = 3
)

type udpSock struct {
	pc    *ipv4.PacketConn
	raw   net.PacketConn
	local *net.UDPAddr // what it is bound to (unspecified: each reply from the packet's destination)
}

type udpFrom struct {
	addr *net.UDPAddr
	sock *udpSock
	dst  net.IP // the local address it came to (unspecified sockets)
}

type Alloc struct {
	id    [8]byte
	key   [32]byte
	siv   *npf.SivKeys
	rd    *npf.RDataKeys
	mode  string // udp, ws
	call  *Call
	side  int
	peer  *Alloc
	spare bool
	owner string // a spare's identity
	gone  bool

	// UDP
	cur      *udpFrom
	kseq     uint64
	binds    bucket
	win      uint64 // replay window: the highest seq and the 64 below it
	winTop   uint32
	winInit  bool
	txSeq    uint32
	lastChal time.Time

	// WS
	wsc *wsRelayConn

	queue      [][]byte
	queueBytes int
	queueAt    time.Time
	sentBefore int // bytes this side sent before the accept
	accepted   bool
	lastRx     time.Time
	bytes      int64 // AnLiu bytes this side sent through the relay
}

type Relay struct {
	s      *Server
	mu     sync.Mutex
	byHint map[[3]byte]*Alloc
	socks  []*udpSock
	secret [32]byte
	queued int
}

func newRelay(s *Server) *Relay {
	r := &Relay{s: s, byHint: map[[3]byte]*Alloc{}}
	npf.Random(r.secret[:])
	return r
}

func (r *Relay) hasUDP() bool { return len(r.socks) > 0 && len(r.s.keys.RelayUDP) > 0 }

func (r *Relay) listenUDP(addr string) error {
	pc, err := net.ListenPacket("udp4", addr)
	if err != nil {
		return err
	}
	us := &udpSock{raw: pc, pc: ipv4.NewPacketConn(pc), local: pc.LocalAddr().(*net.UDPAddr)}
	if us.local.IP.IsUnspecified() {
		if err := us.pc.SetControlMessage(ipv4.FlagDst, true); err != nil {
			r.s.logf("relay: %s: no per-packet source address (%v): replies go from the default address", addr, err)
		}
	}
	r.socks = append(r.socks, us)
	go r.readUDP(us)
	return nil
}

func (r *Relay) close() {
	for _, us := range r.socks {
		us.raw.Close()
	}
	r.mu.Lock()
	for _, a := range r.byHint {
		if a.wsc != nil {
			a.wsc.close()
		}
	}
	r.mu.Unlock()
}

func (r *Relay) readUDP(us *udpSock) {
	buf := make([]byte, 2048)
	for {
		n, cm, from, err := us.pc.ReadFrom(buf)
		if err != nil {
			return
		}
		ua, ok := from.(*net.UDPAddr)
		if !ok || n > 1500 {
			continue
		}
		f := &udpFrom{addr: ua, sock: us}
		if cm != nil && cm.Dst != nil {
			f.dst = cm.Dst
		}
		r.input(f, append([]byte{}, buf[:n]...))
	}
}

func (r *Relay) sendUDP(to *udpFrom, b []byte) {
	if to.dst != nil {
		to.sock.pc.WriteTo(b, &ipv4.ControlMessage{Src: to.dst}, to.addr)
		return
	}
	to.sock.raw.WriteTo(b, to.addr)
}

func sameAddr(a, b *net.UDPAddr) bool {
	return a != nil && b != nil && a.Port == b.Port && a.IP.Equal(b.IP)
}

// ---- allocations ----

// newAlloc makes an allocation, init fills it in, and only then is it
// published (the UDP reader finds it by its hint)
func (r *Relay) newAlloc(mode string, init func(*Alloc)) *Alloc {
	a := &Alloc{mode: mode, lastRx: time.Now(), binds: bucket{tokens: 8, at: time.Now(), r: rate{8, 250 * time.Millisecond}}}
	npf.Random(a.key[:])
	a.siv = npf.SivDerive(a.key[:], npf.LabelRelay)
	a.rd = npf.RDataDerive(a.key[:])
	if init != nil {
		init(a)
	}
	r.mu.Lock()
	for {
		npf.Random(a.id[:])
		var h [3]byte
		copy(h[:], a.id[:3])
		if r.byHint[h] == nil {
			r.byHint[h] = a
			break
		}
	}
	r.mu.Unlock()
	return a
}

// alloc a call's side: UDP when that side's UDP works and we have a UDP relay
func (r *Relay) alloc(k *Call, side int, udp bool) *Alloc {
	mode := "ws"
	if udp && r.hasUDP() {
		mode = "udp"
	}
	return r.newAlloc(mode, func(a *Alloc) { a.call, a.side = k, side })
}

func (r *Relay) pair(a, b *Alloc) {
	if a != nil && b != nil {
		r.mu.Lock()
		a.peer, b.peer = b, a
		r.mu.Unlock()
	}
}

// replace old by na opposite other (a relay_switch)
func (r *Relay) replace(old, na, other *Alloc) {
	r.mu.Lock()
	na.accepted = old.accepted
	if other != nil {
		other.peer = na
		na.peer = other
	}
	r.mu.Unlock()
	r.release(old)
	r.mu.Lock()
	w := other != nil && other.wsc != nil
	r.mu.Unlock()
	if w && na.mode == "udp" {
		// the WS side hears the peer is on UDP now (paired again)
		other.wsc.ctl(evPairedUDP)
	}
}

func (r *Relay) describe(a *Alloc) obj {
	d := obj{"mode": a.mode, "relay_id": npf.B64(a.id[:]), "alloc_key": npf.B64(a.key[:]),
		"expires": nowS() + 3600}
	if a.mode == "udp" {
		d["udp"] = r.s.keys.RelayUDP
	} else {
		d["ws"] = r.s.keys.RelayWS
	}
	if a.spare {
		d["spare"] = true
	}
	return d
}

// accepted: billing from now (nothing to bill yet: one free tier); what
// waited before the accept stays capped
func (r *Relay) accepted(k *Call) {
	r.mu.Lock()
	for _, a := range k.alloc {
		if a != nil {
			a.accepted = true
		}
	}
	r.mu.Unlock()
}

// release frees an allocation; the bytes its side sent
func (r *Relay) release(a *Alloc) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.gone {
		return a.bytes
	}
	a.gone = true
	var h [3]byte
	copy(h[:], a.id[:3])
	if r.byHint[h] == a {
		delete(r.byHint, h)
	}
	r.queued -= a.queueBytes
	a.queue, a.queueBytes = nil, 0
	if a.wsc != nil {
		go a.wsc.close()
		a.wsc = nil
	}
	return a.bytes
}

// idle: both of a call's allocations heard nothing for allocIdle (freed)
func (r *Relay) idle(k *Call) bool {
	k.mu.Lock()
	al := k.alloc
	k.mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, a := range al {
		if a == nil || a.gone || (a.wsc == nil && time.Since(a.lastRx) > allocIdle) {
			n++
		}
	}
	return n == 2 && (al[0] != nil || al[1] != nil)
}

func (r *Relay) sweep() {
	r.mu.Lock()
	var old []*Alloc
	for _, a := range r.byHint {
		if a.wsc == nil && time.Since(a.lastRx) > allocIdle && (a.call == nil || a.spare) {
			old = append(old, a)
		}
		if a.queueBytes > 0 && time.Since(a.queueAt) > queueAge {
			r.queued -= a.queueBytes
			a.queue, a.queueBytes = nil, 0
		}
	}
	r.mu.Unlock()
	for _, a := range old {
		r.release(a)
	}
}

// ---- the UDP relay ----

func (r *Relay) cookie(id [8]byte, from *net.UDPAddr, epoch int64) [8]byte {
	m := hmac.New(sha256.New, r.secret[:])
	m.Write(id[:])
	ip := from.IP.To16()
	m.Write(ip)
	var b [10]byte
	npf.PutLE16(b[:], uint16(from.Port))
	npf.PutLE64(b[2:], uint64(epoch))
	m.Write(b[:])
	var c [8]byte
	copy(c[:], m.Sum(nil))
	return c
}

func (r *Relay) cookieOK(a *Alloc, from *net.UDPAddr, c []byte) bool {
	e := time.Now().Unix() / 60
	for _, ep := range []int64{e, e - 1} {
		k := r.cookie(a.id, from, ep)
		if hmac.Equal(k[:], c) {
			return true
		}
	}
	return false
}

func (r *Relay) input(f *udpFrom, b []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// RELAY_DATA first: the masked hint finds the allocation, one SipHash checks it
	if h := npf.RDataHint(b); h != nil {
		var k [3]byte
		copy(k[:], h)
		if a := r.byHint[k]; a != nil && a.mode == "udp" {
			if seq, ok := a.rd.Open(npf.DirReq, h, b); ok {
				r.data(a, seq, b, f)
				return
			}
		}
	}
	// a control packet: hint(4) in the clear
	if len(b) < 4+npf.SivTag+npf.PktHdr {
		return
	}
	var k [3]byte
	copy(k[:], b[:3])
	a := r.byHint[k]
	if a == nil || a.id[3] != b[3] || a.mode != "udp" {
		return
	}
	p, err := a.siv.PktOpen(npf.DirReq, b[4:])
	if err != nil || p.Type != pktRelayBind {
		return
	}
	r.bind(a, p, f, len(b))
}

func (r *Relay) ack(a *Alloc, to *udpFrom, txid []byte, ts uint32, state int, kseq uint64, flags int, wireLen int) {
	body := make([]byte, 36)
	body[0] = 4
	npf.PutLE16(body[1:], uint16(to.addr.Port))
	copy(body[3:7], to.addr.IP.To4())
	npf.PutLE64(body[7:], uint64(nowMs()))
	body[15] = byte(state)
	c := r.cookie(a.id, to.addr, time.Now().Unix()/60)
	copy(body[16:24], c[:])
	npf.PutLE64(body[24:], kseq)
	body[32] = byte(flags)
	t := 0
	if a.spare {
		t = spareT
	}
	npf.PutLE16(body[33:], uint16(t))
	body[35] = 0
	w, err := a.siv.PktSeal(npf.DirResp, pktRelayBindAck, txid, ts, body, wireLen)
	if err == nil {
		r.sendUDP(to, w)
	}
}

// RELAY_BIND (9.3 rule 2): ts_ms within 60 s, kseq above the last taken,
// 8 at once then 4 a second; the source becomes the side's address when it
// is it already or the cookie is its own
func (r *Relay) bind(a *Alloc, p *npf.Pkt, f *udpFrom, reqLen int) {
	if len(p.Body) < 21 {
		return
	}
	d := int64(int32(uint32(nowMs()) - p.TsMs))
	if d > bindWindowMs || d < -bindWindowMs {
		return
	}
	kseq := npf.LE64(p.Body[8:])
	if kseq <= a.kseq {
		return
	}
	now := time.Now()
	a.binds.tokens += float64(now.Sub(a.binds.at)) / float64(a.binds.r.per)
	if a.binds.tokens > a.binds.r.burst {
		a.binds.tokens = a.binds.r.burst
	}
	a.binds.at = now
	if a.binds.tokens < 1 {
		return
	}
	a.binds.tokens--
	a.kseq = kseq
	a.lastRx = now
	flags := int(p.Body[16])
	isCur := a.cur != nil && sameAddr(a.cur.addr, f.addr)
	if flags&1 != 0 && isCur {
		return // a spare's pong from its address: no answer (not amplifying)
	}
	state, out := 0, 0
	if isCur || r.cookieOK(a, f.addr, p.Body[:8]) {
		if !isCur {
			out = 2 // MOVED
		}
		a.cur = f
		state = 1
	}
	n := ackMax
	if reqLen < n {
		n = reqLen
	}
	if n < ackMin {
		n = ackMin
	}
	wl := ackMin + int(randN(uint32(n-ackMin+1)))
	r.debugf("%x bind from %v state %d kseq %d", a.id[:3], f.addr, state, kseq)
	r.ack(a, f, p.Txid[:], p.TsMs, state, kseq, out, wl)
	if state == 1 {
		r.flush(a)
	}
}

func randN(n uint32) uint32 {
	if n <= 1 {
		return 0
	}
	var b [4]byte
	npf.Random(b[:])
	return npf.LE32(b[:]) % n
}

// the 64-packet replay window (RFC 1982 order)
func (a *Alloc) fresh(seq uint32) bool {
	if !a.winInit {
		a.winInit, a.winTop, a.win = true, seq, 1
		return true
	}
	d := int32(seq - a.winTop)
	if d > 0 {
		if d >= 64 {
			a.win = 1
		} else {
			a.win = a.win<<uint(d) | 1
		}
		a.winTop = seq
		return true
	}
	back := uint32(-d)
	if back >= 64 || a.win&(1<<back) != 0 {
		return false
	}
	a.win |= 1 << back
	return true
}

func (r *Relay) data(a *Alloc, seq uint32, b []byte, f *udpFrom) {
	if !a.fresh(seq) {
		return
	}
	a.lastRx = time.Now()
	if a.cur == nil || !sameAddr(a.cur.addr, f.addr) {
		// forwarded, but the address not moved: a challenge (no amplification)
		if time.Since(a.lastChal) >= challengeEvery && len(b) >= ackMin {
			a.lastChal = time.Now()
			r.ack(a, f, make([]byte, 12), 0, 0, 0, 0, ackMin)
		}
	}
	r.forward(a, b[npf.RDataHdr:])
}

// forward one AnLiu datagram from a to its peer (locked)
var relayDebug = os.Getenv("YCODE_PLATFORM_DEBUG") != ""

func (r *Relay) debugf(f string, v ...any) {
	if relayDebug {
		r.s.logf("relay: "+f, v...)
	}
}

func (r *Relay) forward(a *Alloc, dg []byte) {
	if len(dg) < npf.RDataAtag || len(dg) > dgramMax+16 {
		return
	}
	b := a.peer
	if b == nil || b.gone {
		return
	}
	if !a.accepted {
		if a.sentBefore+len(dg) > pendingSide {
			return
		}
		a.sentBefore += len(dg)
	}
	a.bytes += int64(len(dg))
	r.debugf("%x %s side %d -> %x %s (%d bytes) cur=%v wsc=%v", a.id[:3], a.mode, a.side, b.id[:3], b.mode, len(dg), b.cur != nil, b.wsc != nil)
	r.deliver(b, dg)
}

// deliver to b: its WS connection, its UDP address, or its queue
func (r *Relay) deliver(b *Alloc, dg []byte) {
	if b.mode == "ws" {
		if b.wsc != nil {
			b.wsc.anl(dg)
			return
		}
	} else if b.cur != nil {
		w := make([]byte, npf.RDataHdr+len(dg))
		copy(w[npf.RDataHdr:], dg)
		b.rd.Seal(npf.DirResp, b.id[:3], b.txSeq, w)
		b.txSeq++
		r.sendUDP(b.cur, w)
		return
	}
	if b.queueBytes+len(dg) > queueSide || r.queued+len(dg) > queueTotal {
		return
	}
	if len(b.queue) == 0 {
		b.queueAt = time.Now()
	}
	b.queue = append(b.queue, append([]byte{}, dg...))
	b.queueBytes += len(dg)
	r.queued += len(dg)
}

// flush b's queue now that it is bound (locked)
func (r *Relay) flush(b *Alloc) {
	q := b.queue
	r.queued -= b.queueBytes
	b.queue, b.queueBytes = nil, 0
	if len(q) > 0 && time.Since(b.queueAt) > queueAge {
		return
	}
	for _, dg := range q {
		r.deliver(b, dg)
	}
}

// ---- the WS relay ----

type wsRelayConn struct {
	ws    *websocket.Conn
	out   chan []byte
	once  sync.Once
	done  chan struct{}
	alloc *Alloc
}

func (w *wsRelayConn) close() {
	w.once.Do(func() {
		close(w.done)
		w.ws.Close()
	})
}

func (w *wsRelayConn) put(b []byte) {
	select {
	case w.out <- b:
	case <-w.done:
	default: // full: dropped (AnLiu sends it again)
	}
}

func (w *wsRelayConn) ctl(ev byte) { w.put([]byte{0, ev}) }

func (w *wsRelayConn) anl(dg []byte) {
	b := make([]byte, 1+len(dg))
	b[0] = wsAnl
	copy(b[1:], dg)
	w.put(b)
}

func (w *wsRelayConn) writer() {
	for {
		select {
		case b := <-w.out:
			w.ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if w.ws.WriteMessage(websocket.BinaryMessage, b) != nil {
				w.close()
				return
			}
		case <-w.done:
			return
		}
	}
}

// peerBound: whether this WS side is paired now, and whether over UDP. A
// peer on the UDP relay pairs at once, bound or not (data-channel.md 10.1:
// the datagrams wait on the relay until it binds); a WS peer once it is
// connected
func peerBound(b *Alloc) (bool, bool) {
	if b == nil || b.gone {
		return false, false
	}
	if b.mode == "ws" {
		return b.wsc != nil, false
	}
	return true, true
}

func (r *Relay) serveWS(rw http.ResponseWriter, req *http.Request) {
	ws, err := upgrader.Upgrade(rw, req, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(dgramMax + 64)
	ws.SetReadDeadline(time.Now().Add(20 * time.Second))
	mt, b, err := ws.ReadMessage()
	refuse := func() {
		ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4003, "bind"), time.Now().Add(time.Second))
		ws.Close()
	}
	if err != nil || mt != websocket.BinaryMessage || len(b) < 1+8+npf.SivTag+npf.PktHdr+21 || len(b) > 1+8+196 || b[0] != 0 {
		refuse()
		return
	}
	var h [3]byte
	copy(h[:], b[1:4])
	r.mu.Lock()
	a := r.byHint[h]
	ok := a != nil && a.mode == "ws" && string(a.id[:]) == string(b[1:9])
	var p *npf.Pkt
	if ok {
		p, err = a.siv.PktOpen(npf.DirReq, b[9:])
		ok = err == nil && p.Type == pktRelayBind && len(p.Body) >= 21
	}
	if ok {
		d := int64(int32(uint32(nowMs()) - p.TsMs))
		kseq := npf.LE64(p.Body[8:])
		ok = d <= bindWindowMs && d >= -bindWindowMs && kseq > a.kseq
		if ok {
			a.kseq = kseq
		}
	}
	if !ok {
		r.mu.Unlock()
		refuse()
		return
	}
	w := &wsRelayConn{ws: ws, out: make(chan []byte, wsQueue), done: make(chan struct{}), alloc: a}
	old := a.wsc
	a.wsc = w
	a.lastRx = time.Now()
	bound, udp := peerBound(a.peer)
	if bound {
		if udp {
			w.ctl(evPairedUDP)
		} else {
			w.ctl(evPaired)
			a.peer.wsc.ctl(evPaired)
		}
	}
	r.flush(a)
	r.mu.Unlock()
	if old != nil {
		old.close()
	}
	ws.SetPingHandler(func(d string) error {
		ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		return ws.WriteControl(websocket.PongMessage, []byte(d), time.Now().Add(5*time.Second))
	})
	go w.writer()
	defer func() {
		w.close()
		r.mu.Lock()
		if a.wsc == w {
			a.wsc = nil
			if bp := a.peer; bp != nil && bp.wsc != nil && !bp.gone {
				bp.wsc.ctl(evPeerGone)
			}
		}
		r.mu.Unlock()
	}()
	for {
		ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		mt, b, err := ws.ReadMessage()
		if err != nil || mt != websocket.BinaryMessage || len(b) < 2 || len(b) > 1+dgramMax || b[0] != wsAnl {
			return
		}
		r.mu.Lock()
		if a.gone || a.wsc != w {
			r.mu.Unlock()
			return
		}
		a.lastRx = time.Now()
		r.forward(a, b[1:])
		r.mu.Unlock()
	}
}

// ---- spare allocations (home_open, data-channel.md 9.4) ----

func (s *Server) identityOf(c *Conn) string {
	if c.role == "node" {
		return "n" + strconv.FormatUint(c.number, 10)
	}
	return "c" + strconv.FormatUint(c.fp, 10)
}

// home_open: a spare UDP allocation the node binds now; calls do not take
// it yet (a call gets a new allocation: the node binds that one), so it
// only keeps the node's NAT mapping warm. Resume keeps the one it had.
func (s *Server) onHomeOpen(c *Conn, m *Msg) {
	r := s.relay
	if !r.hasUDP() {
		c.fail(m, "unavailable", "")
		return
	}
	if !s.lim.allow("home:"+s.identityOf(c), homePerConn) {
		c.fail(m, "rate_limited", "")
		return
	}
	var d struct {
		Resume string `json:"resume"`
	}
	_ = jsonUnmarshal(m.Data, &d)
	who := s.identityOf(c)
	r.mu.Lock()
	var mine []*Alloc
	for _, a := range r.byHint {
		if a.spare && a.owner == who && !a.gone {
			mine = append(mine, a)
			if d.Resume != "" && npf.B64(a.id[:]) == d.Resume {
				r.mu.Unlock()
				c.reply(m, obj{"relay_id": d.Resume, "resumed": true, "time": nowMs()})
				return
			}
		}
	}
	r.mu.Unlock()
	for len(mine) >= 2 { // at most 2 an identity: the oldest goes
		r.release(mine[0])
		mine = mine[1:]
	}
	a := r.newAlloc("udp", func(a *Alloc) { a.spare, a.owner = true, who })
	c.reply(m, obj{"relay": r.describe(a), "time": nowMs()})
}

func (s *Server) onHomeClose(c *Conn, m *Msg) {
	var d struct {
		RelayID string `json:"relay_id"`
	}
	_ = jsonUnmarshal(m.Data, &d)
	who := s.identityOf(c)
	r := s.relay
	r.mu.Lock()
	var hit *Alloc
	for _, a := range r.byHint {
		if a.spare && a.owner == who && npf.B64(a.id[:]) == d.RelayID {
			hit = a
		}
	}
	r.mu.Unlock()
	if hit != nil {
		r.release(hit)
	}
	c.reply(m, nil)
}
