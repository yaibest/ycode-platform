package server

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"ycode-platform/internal/npf"
)

// the NAT probe server (natprobe.go): the envelope, lengths, keys of the day,
// the time window, tickets, rate limits; on E1 mixed with the relay's packets

type probeT struct {
	t    *testing.T
	p    *natProbe
	sent []sentPkt
}

type sentPkt struct {
	to *net.UDPAddr
	b  []byte
}

func newProbeT(t *testing.T) *probeT {
	return &probeT{t: t, p: newNatProbe(bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{9}, 32))}
}

func (pt *probeT) keys(day int64) *npf.SivKeys {
	k := npf.ProbeKey(pt.p.master, uint32(day))
	return npf.SivDerive(k[:], npf.LabelProbe)
}

func (pt *probeT) ticket(id uint64) []byte {
	return npf.Ticket(pt.p.secret, id, uint32(time.Now().Add(time.Hour).Unix()))
}

func today() int64 { return time.Now().Unix() / 86400 }

// req: a request of n bytes as libnpf seals it
func probeReq(t *testing.T, k *npf.SivKeys, typ int, txid, body []byte, ts uint32, n int) []byte {
	w, err := k.PktSeal(npf.DirReq, typ, txid, ts, body, n)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func nowTs() uint32 { return uint32(time.Now().UnixMilli()) }

var testSrc = &net.UDPAddr{IP: net.IPv4(198, 51, 100, 7).To4(), Port: 40000}

func (pt *probeT) in(src *net.UDPAddr, b []byte) bool {
	pt.sent = nil
	return pt.p.input(&udpFrom{addr: src}, b, func(f *udpFrom, w []byte) {
		pt.sent = append(pt.sent, sentPkt{f.addr, w})
	})
}

func TestProbeBindReq(t *testing.T) {
	pt := newProbeT(t)
	k := pt.keys(today())
	txid := []byte("txid-0123456")
	for _, n := range []int{npf.ProbeReqMin, 150, npf.ProbeReqMax} {
		ts := nowTs()
		if !pt.in(testSrc, probeReq(t, k, npf.PktBindReq, txid, pt.ticket(868151056), ts, n)) || len(pt.sent) != 1 {
			t.Fatalf("%d bytes: not answered", n)
		}
		w := pt.sent[0].b
		if len(w) > n || len(w) < npf.SivTag+npf.PktHdr+35 || pt.sent[0].to != testSrc {
			t.Fatalf("answer of %d bytes to a request of %d", len(w), n)
		}
		p, err := k.PktOpen(npf.DirResp, w)
		if err != nil || p.Type != npf.PktBindResp || !bytes.Equal(p.Txid[:], txid) || p.TsMs != ts {
			t.Fatalf("BIND_RESP: %v %+v", err, p)
		}
		r, err := npf.ParseBindResp(p.Body)
		if err != nil || !r.Addr.IP.Equal(testSrc.IP) || r.Addr.Port != testSrc.Port || r.Proof == nil {
			t.Fatalf("BIND_RESP body: %v %+v", err, r)
		}
		if d := int64(r.SrvMs) - time.Now().UnixMilli(); d > 1000 || d < -1000 {
			t.Fatal("srv_time_ms")
		}
		if !npf.ProofCheck(pt.p.secret, r.Proof, 868151056, testSrc.IP, nowS()) ||
			npf.ProofCheck(pt.p.secret, r.Proof, 868151056, testSrc.IP, nowS()+int64(proofLife/time.Second)+1) {
			t.Fatal("the proof: not this id and IP for 10 minutes")
		}
	}
}

// the keys: today's and yesterday's open, others not; outside [96, 200] nothing is tried
func TestProbeKeysAndLengths(t *testing.T) {
	pt := newProbeT(t)
	tk := pt.ticket(5)
	txid := make([]byte, 12)
	for _, c := range []struct {
		day int64
		ok  bool
	}{{today(), true}, {today() - 1, true}, {today() - 2, false}, {today() + 2, false}} {
		if pt.in(testSrc, probeReq(t, pt.keys(c.day), npf.PktBindReq, txid, tk, nowTs(), 120)) != c.ok || (len(pt.sent) == 1) != c.ok {
			t.Fatalf("day %+d: answered %v", c.day-today(), len(pt.sent) == 1)
		}
	}
	k := pt.keys(today())
	for _, n := range []int{npf.ProbeReqMin - 1, npf.ProbeReqMax + 1} {
		w, err := k.PktSeal(npf.DirReq, npf.PktBindReq, txid, nowTs(), tk, n)
		if err != nil {
			t.Fatal(err)
		}
		before := pt.p.stats
		if pt.in(testSrc, w) || len(pt.sent) != 0 || pt.p.stats != before {
			t.Fatalf("%d bytes tried", n)
		}
	}
	// a response (the other direction) reflected back: not opened
	w, _ := k.PktSeal(npf.DirResp, npf.PktBindReq, txid, nowTs(), tk, 120)
	if pt.in(testSrc, w) || len(pt.sent) != 0 {
		t.Fatal("a packet of the response direction answered")
	}
}

func TestProbeWindowAndTicket(t *testing.T) {
	pt := newProbeT(t)
	k := pt.keys(today())
	txid := make([]byte, 12)
	for _, c := range []struct {
		off time.Duration
		ok  bool
	}{{0, true}, {59 * time.Second, true}, {-59 * time.Second, true}, {61 * time.Second, false}, {-61 * time.Second, false}} {
		ts := uint32(time.Now().Add(c.off).UnixMilli())
		pt.in(testSrc, probeReq(t, k, npf.PktBindReq, txid, pt.ticket(1), ts, 120))
		if (len(pt.sent) == 1) != c.ok {
			t.Fatalf("ts %v: answered %v", c.off, len(pt.sent) == 1)
		}
	}
	other := newNatProbe(pt.p.master, bytes.Repeat([]byte{1}, 32))
	for name, tk := range map[string][]byte{
		"expired":      npf.Ticket(pt.p.secret, 1, uint32(time.Now().Unix()-1)),
		"other secret": npf.Ticket(other.secret, 1, uint32(time.Now().Add(time.Hour).Unix())),
		"short":        pt.ticket(1)[:20],
	} {
		pt.in(testSrc, probeReq(t, k, npf.PktBindReq, txid, tk, nowTs(), 120))
		if len(pt.sent) != 0 {
			t.Fatalf("ticket %s answered", name)
		}
	}
	// another type under the probe key (a punch packet's numbers): dropped
	pt.in(testSrc, probeReq(t, k, 3, txid, pt.ticket(1), nowTs(), 120))
	if len(pt.sent) != 0 {
		t.Fatal("type 3 answered")
	}
}

func bounceBody(tk []byte, ip net.IP, port int, txid []byte) []byte {
	b := append(append([]byte{}, tk...), 4, byte(port), byte(port>>8))
	return append(append(b, ip.To4()...), txid...)
}

func TestProbeBounce(t *testing.T) {
	pt := newProbeT(t)
	k := pt.keys(today())
	txid, txid2 := []byte("request-txid"), []byte("bounce-txid2")
	for _, n := range []int{96, 97, 140, 200} {
		ts := nowTs()
		pt.in(testSrc, probeReq(t, k, npf.PktBounceReq, txid, bounceBody(pt.ticket(3), testSrc.IP, 40017, txid2), ts, n))
		if len(pt.sent) != 2 {
			t.Fatalf("%d bytes: %d packets", n, len(pt.sent))
		}
		if l := len(pt.sent[0].b) + len(pt.sent[1].b); l > n || len(pt.sent[0].b) < probeRespMin || len(pt.sent[1].b) < probeRespMin {
			t.Fatalf("%d bytes answered with %d and %d", n, len(pt.sent[0].b), len(pt.sent[1].b))
		}
		ack, err1 := k.PktOpen(npf.DirResp, pt.sent[0].b)
		bo, err2 := k.PktOpen(npf.DirResp, pt.sent[1].b)
		if err1 != nil || err2 != nil || !bytes.Equal(ack.Txid[:], txid) || !bytes.Equal(bo.Txid[:], txid2) || ack.TsMs != ts {
			t.Fatal("the two packets")
		}
		ra, _ := npf.ParseBindResp(ack.Body)
		rb, _ := npf.ParseBindResp(bo.Body)
		if ra.Proof != nil || rb.Proof != nil || ra.Addr.Port != testSrc.Port || rb.Addr.Port != 40017 ||
			pt.sent[0].to != testSrc || pt.sent[1].to.Port != 40017 || !pt.sent[1].to.IP.Equal(testSrc.IP) {
			t.Fatalf("addresses or proofs: %+v %+v", ra, rb)
		}
	}
	// a target at another IP: nothing sent (no reflection to third parties)
	pt.in(testSrc, probeReq(t, k, npf.PktBounceReq, txid, bounceBody(pt.ticket(3), net.IPv4(203, 0, 113, 1), 40017, txid2), nowTs(), 140))
	if len(pt.sent) != 0 {
		t.Fatal("bounced to another IP")
	}
	// a short target
	pt.in(testSrc, probeReq(t, k, npf.PktBounceReq, txid, bounceBody(pt.ticket(3), testSrc.IP, 40017, txid2)[:40], nowTs(), 140))
	if len(pt.sent) != 0 {
		t.Fatal("a short bounce answered")
	}
}

// 20 a second per ticket id (a burst of 40), 200 per IP (a burst of 400)
func TestProbeRate(t *testing.T) {
	pt := newProbeT(t)
	k := pt.keys(today())
	txid := make([]byte, 12)
	one := probeReq(t, k, npf.PktBindReq, txid, pt.ticket(11), nowTs(), 100)
	n := 0
	for i := 0; i < 60; i++ {
		if pt.in(testSrc, one); len(pt.sent) == 1 {
			n++
		}
	}
	if n < 40 || n > 42 {
		t.Fatalf("one id: %d answered of 60", n)
	}
	// many ids from one IP: the IP's bucket (its 60 tokens already spent above: 400 - 60 left)
	n = 0
	for i := 0; i < 500; i++ {
		if pt.in(testSrc, probeReq(t, k, npf.PktBindReq, txid, pt.ticket(uint64(1000+i)), nowTs(), 100)); len(pt.sent) == 1 {
			n++
		}
	}
	if n < 340 || n > 345 {
		t.Fatalf("one IP: %d answered of 500", n)
	}
	// another IP is not limited by that one
	if pt.in(&net.UDPAddr{IP: net.IPv4(198, 51, 100, 8), Port: 1}, probeReq(t, k, npf.PktBindReq, txid, pt.ticket(99), nowTs(), 100)); len(pt.sent) != 1 {
		t.Fatal("another IP limited")
	}
	// the tables are bounded: a new IP past probeTable is dropped until the sweep forgets the full buckets
	pt.p.mu.Lock()
	for i := len(pt.p.byIP); i < probeTable; i++ {
		pt.p.byIP["fill-"+strconv.Itoa(i)] = &bucket{tokens: probePerIP.burst, at: time.Now(), r: probePerIP}
	}
	pt.p.mu.Unlock()
	fresh := &net.UDPAddr{IP: net.IPv4(198, 51, 100, 9), Port: 1}
	if pt.in(fresh, probeReq(t, k, npf.PktBindReq, txid, pt.ticket(100), nowTs(), 100)); len(pt.sent) != 0 {
		t.Fatal("a new IP past the table's bound answered")
	}
	pt.p.sweep()
	if pt.in(fresh, probeReq(t, k, npf.PktBindReq, txid, pt.ticket(100), nowTs(), 100)); len(pt.sent) != 1 {
		t.Fatal("not answered after the sweep")
	}
}

// E1 is the relay's socket: RELAY_BIND, RELAY_DATA (both of a probe's length), probes and noise mixed on it;
// the relay takes its packets, the probe server its own, the noise nobody's
func TestProbeRelayDemux(t *testing.T) {
	p := newPlat(t, func(c *Config) { c.ProbeUDP = "127.0.0.1:0" })
	r := p.s.relay
	a := r.newAlloc("udp", func(a *Alloc) { a.accepted = true })
	b := r.newAlloc("udp", func(a *Alloc) { a.accepted = true })
	r.pair(a, b)
	gone := r.newAlloc("udp", func(a *Alloc) { a.accepted = true })
	r.release(gone) // its packets now claimed by nobody
	conn, err := net.DialUDP("udp4", nil, p.udp)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	src := conn.LocalAddr().(*net.UDPAddr)
	k := npf.SivDerive(func() []byte { x := npf.ProbeKey(r.nat.master, uint32(today())); return x[:] }(), npf.LabelProbe)
	tk := npf.Ticket(r.nat.secret, 42, uint32(time.Now().Add(time.Hour).Unix()))
	kseq := uint64(time.Now().UnixMilli()) << 10
	bind := func(al *Alloc, n int) []byte {
		body := make([]byte, 21)
		kseq++
		npf.PutLE64(body[8:], kseq)
		txid := make([]byte, 12)
		npf.Random(txid)
		w, _ := al.siv.PktSeal(npf.DirReq, pktRelayBind, txid, nowTs(), body, n-4)
		return append(append([]byte{}, al.id[:4]...), w...)
	}
	data := func(al *Alloc, seq uint32, n int) []byte {
		w := make([]byte, n)
		npf.Random(w[npf.RDataHdr:])
		al.rd.Seal(npf.DirReq, al.id[:3], seq, w)
		return w
	}
	probes, binds, datas := 0, 0, 0
	for i := 0; i < 30; i++ {
		var w []byte
		switch i % 5 {
		case 0:
			w, binds = bind(a, 96+i*3), binds+1
		case 1:
			w, datas = data(a, uint32(i), 96+i*3), datas+1
		case 2:
			w, probes = probeReq(t, k, npf.PktBindReq, []byte("probe-txid-"+string(rune('a'+i%26))), tk, nowTs(), 96+i*3), probes+1
		case 3:
			w = make([]byte, 96+i*3) // noise of a probe's length
			npf.Random(w)
		case 4:
			if i%2 == 0 {
				w = bind(gone, 120)
			} else {
				w = data(gone, uint32(i), 120)
			}
		}
		if _, err := conn.Write(w); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	acks, answers := 0, 0
	buf := make([]byte, 2048)
	for {
		conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, err := conn.Read(buf)
		if err != nil {
			break
		}
		if pk, err := a.siv.PktOpen(npf.DirResp, buf[:n]); err == nil && pk.Type == pktRelayBindAck {
			acks++
		} else if pk, err := k.PktOpen(npf.DirResp, buf[:n]); err == nil && pk.Type == npf.PktBindResp {
			rr, _ := npf.ParseBindResp(pk.Body)
			if rr == nil || rr.Addr.Port != src.Port || rr.Proof == nil {
				t.Fatal("a probe's answer")
			}
			answers++
		} else {
			t.Fatalf("a packet of %d bytes that is neither's", n)
		}
	}
	r.mu.Lock()
	q := b.queueBytes
	r.mu.Unlock()
	r.nat.mu.Lock()
	st := r.nat.stats
	r.nat.mu.Unlock()
	// every bind answered (a challenge each; a datagram from an address not bound gets one too), every datagram
	// forwarded to b's queue, every probe answered
	if acks < binds || acks > binds+datas || answers != probes || st.Answered != probes || q == 0 {
		t.Fatalf("binds %d acks %d, probes %d answers %d (stats %+v), b's queue %d", binds, acks, probes, answers, st, q)
	}
	// tried as probes and dropped: the noise and the released allocation's packets, never the relay's own
	if st.Dropped != 6+6 {
		t.Fatalf("dropped %d, want 12 (6 noise, 6 of a released allocation)", st.Dropped)
	}

	// E2: its own socket, probes only; the answer from E2's address
	if p.s.probePort == 0 {
		t.Fatal("no E2")
	}
	c2, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: p.s.probePort})
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	c2.Write(probeReq(t, k, npf.PktBindReq, []byte("e2-txid-0123"), tk, nowTs(), 130))
	c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := c2.Read(buf)
	if err != nil {
		t.Fatal("E2 did not answer")
	}
	if pk, err := k.PktOpen(npf.DirResp, buf[:n]); err != nil || string(pk.Txid[:]) != "e2-txid-0123" || n > 130 {
		t.Fatal("E2's answer")
	}
	if eps := p.s.probeEndpoints(); len(eps) != 2 || eps[0] != p.k.RelayUDP[0] || eps[1] != "127.0.0.1:"+strconv.Itoa(p.s.probePort) {
		t.Fatalf("endpoints %v", eps)
	}
	// the YCPROBE1 latency probe still answered on E1
	conn.Write(append([]byte(probeMagic), make([]byte, 8)...))
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, err := conn.Read(buf); err != nil || n != probeLen || string(buf[:7]) != probeReply {
		t.Fatal("YCPROBE1 not answered")
	}
}

// the welcome carries the ticket (for the node's number), today's and tomorrow's keys and E1, E2; a nat_report's
// pub_proof makes its pub_ip seen
func TestWelcomeProbe(t *testing.T) {
	p := newPlat(t, func(c *Config) { c.ProbeUDP = "127.0.0.1:0" })
	c := p.dial(npf.NewIdentity())
	r := p.enroll(c, enrollOpts{serial: "hw-probe", hw: []string{"board"}})
	if r == nil || r.Status != "ok" {
		t.Fatalf("enroll: %+v", r)
	}
	num := dataOf(r)["number"].(string)
	c2 := c
	w, _ := p.login(c2, num, nil)
	if w == nil || w.Status != "ok" {
		t.Fatalf("login: %+v", w)
	}
	d := dataOf(w)
	tk, err := npf.UnB64N(d["ticket"].(string), npf.TicketLen)
	if err != nil {
		t.Fatal("ticket")
	}
	id, ok := npf.TicketCheck(p.s.relay.nat.secret, tk, nowS())
	if !ok || strconv.FormatUint(id, 10) != num {
		t.Fatalf("the ticket's id %d, the number %s", id, num)
	}
	if exp := int64(d["ticket_expires"].(float64)); exp < nowS()+86000 || exp > nowS()+86401 {
		t.Fatal("ticket_expires")
	}
	ks := d["probe_keys"].([]any)
	if len(ks) != 2 {
		t.Fatal("probe_keys")
	}
	for i, x := range ks {
		m := x.(map[string]any)
		want := npf.ProbeKey(p.s.relay.nat.master, uint32(today()+int64(i)))
		if int64(m["day"].(float64)) != today()+int64(i) || m["key"] != npf.B64(want[:]) {
			t.Fatalf("probe_keys[%d] %v", i, m)
		}
	}
	eps := d["probe"].([]any)
	if len(eps) != 2 || eps[0] != p.k.RelayUDP[0] {
		t.Fatalf("probe %v", eps)
	}
	// nat_report: a proof for this number at pub_ip
	ip := net.IPv4(203, 0, 113, 50)
	proof := npf.Proof(p.s.relay.nat.secret, id, ip, uint32(nowS()+600))
	report := func(pubIP string, pr []byte) {
		c2.event("nat_report", obj{"nat": obj{"udp": true, "map": "EIM", "pub_ip": pubIP, "pub_proof": npf.B64(pr)}})
		time.Sleep(150 * time.Millisecond)
	}
	report("203.0.113.50", proof)
	p.s.mu.Lock()
	sc := p.s.nodes[id]
	gotIP, gotSeen := sc.pubIP, sc.pubSeen
	p.s.mu.Unlock()
	if gotIP != "203.0.113.50" || !gotSeen {
		t.Fatalf("pub_ip %q seen %v", gotIP, gotSeen)
	}
	report("203.0.113.51", proof) // another IP: not proven
	p.s.mu.Lock()
	gotSeen = sc.pubSeen
	p.s.mu.Unlock()
	if gotSeen {
		t.Fatal("a proof of another IP taken")
	}
	report("203.0.113.50", npf.Proof(p.s.relay.nat.secret, id+1, ip, uint32(nowS()+600))) // another id
	p.s.mu.Lock()
	gotSeen = sc.pubSeen
	p.s.mu.Unlock()
	if gotSeen {
		t.Fatal("another id's proof taken")
	}
}

// keys: pushed in the last UTC hour, once a day, at each connection's own second; with the endpoints
func TestKeysPush(t *testing.T) {
	p := newPlat(t, func(c *Config) { c.ProbeUDP = "127.0.0.1:0" })
	c := p.dial(npf.NewIdentity())
	if r := c.reply(c.req("login", obj{"role": "client", "sl_serial": 0}), nil); r == nil || r.Status != "ok" {
		t.Fatal("login")
	}
	var sc *Conn
	p.s.mu.Lock()
	for _, x := range p.s.clients {
		sc = x
	}
	sc.keysDay, sc.keysAt = 0, 600
	p.s.mu.Unlock()
	day := today() + 1
	base := time.Unix(day*86400+23*3600, 0)   // 23:00 UTC of a day to come
	p.s.keysPush(base.Add(-time.Minute))      // 22:59: not yet
	p.s.keysPush(base.Add(599 * time.Second)) // before its second
	p.s.mu.Lock()
	if sc.keysDay != 0 {
		t.Fatal("pushed before its second")
	}
	p.s.mu.Unlock()
	p.s.keysPush(base.Add(600 * time.Second))
	p.s.keysPush(base.Add(700 * time.Second)) // once a day
	var keys []*Msg
	for {
		m := c.nextWithin(500 * time.Millisecond)
		if m == nil {
			break
		}
		if m.Type == "keys" {
			keys = append(keys, m)
		}
	}
	if len(keys) != 1 {
		t.Fatalf("%d keys events", len(keys))
	}
	d := dataOf(keys[0])
	if d["ticket"] == nil || len(d["probe_keys"].([]any)) != 2 || len(d["probe"].([]any)) != 2 {
		t.Fatalf("keys: %v", d)
	}
}

// event: a message without an id (nat_report)
func (c *tclient) event(typ string, data any) {
	d, _ := json.Marshal(data)
	b, _ := json.Marshal(Msg{V: 1, Type: typ, Data: d})
	ct, _ := c.tx.Encrypt(nil, b)
	c.ws.WriteMessage(websocket.BinaryMessage, ct)
}

// nextWithin: the next message within d (nil: none)
func (c *tclient) nextWithin(d time.Duration) *Msg {
	c.ws.SetReadDeadline(time.Now().Add(d))
	_, b, err := c.ws.ReadMessage()
	if err != nil {
		return nil
	}
	p, err := c.rx.Decrypt(nil, b)
	if err != nil {
		c.t.Fatal("decrypt")
	}
	var m Msg
	json.Unmarshal(p, &m)
	return &m
}

// a keys.json from before the NAT probe gets probe_master and ticket_secret on load, saved; later loads keep them
func TestKeysProbeSecrets(t *testing.T) {
	dir := t.TempDir()
	k, err := GenerateKeys("t", "ws://127.0.0.1:1/sig", "ws://127.0.0.1:1/relay", nil)
	if err != nil || k.ProbeMaster == "" || k.TicketSecret == "" {
		t.Fatal("new keys without the probe's secrets")
	}
	k.ProbeMaster, k.TicketSecret = "", ""
	if err := k.Save(dir); err != nil {
		t.Fatal(err)
	}
	k1, err := LoadKeys(dir)
	if err != nil || k1.ProbeMaster == "" || k1.TicketSecret == "" || k1.ProbeMaster == k1.TicketSecret {
		t.Fatal("not added on load")
	}
	k2, err := LoadKeys(dir)
	if err != nil || k2.ProbeMaster != k1.ProbeMaster || k2.TicketSecret != k1.TicketSecret {
		t.Fatal("not saved")
	}
	if fi, err := os.Stat(filepath.Join(dir, "keys.json")); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("keys.json not 0600")
	}
}
