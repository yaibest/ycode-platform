package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"ycode-platform/internal/npf"
)

// E3 from relay servers (probee3.go): the choice, the probe pushes, a relay server's probe answers without the
// platform's secrets, its day keys

func TestE3Eligible(t *testing.T) {
	base := net.IPv4(203, 0, 113, 1).To4()
	cands := []e3Cand{
		{id: "rn05", addr: "198.51.100.5:3478", online: true},
		{id: "rn01", addr: "198.51.100.1:3478", online: true},
		{id: "rn02", addr: "203.0.113.1:3478", online: true},                  // the platform's IP: no
		{id: "rn03", addr: "198.51.100.3:3478", online: false},                // offline: no
		{id: "rn04", addr: "198.51.100.4:3478", online: true, disabled: true}, // disabled: no
		{id: "rn06", addr: "", online: true},                                  // no UDP: no
		{id: "rn07", addr: "[2001:db8::7]:3478", online: true},                // IPv6 (libnpf's probe is IPv4): no
		{id: "rn08", addr: "relay.example:3478", online: true},                // a name not resolved: no
	}
	got := e3Eligible(cands, base)
	if fmt.Sprint(got) != "[198.51.100.1:3478 198.51.100.5:3478]" {
		t.Fatalf("eligible %v", got)
	}
	// spread: by the connection's id over the list, stable while it is unchanged
	n := map[string]int{}
	for id := uint64(1000); id < 1100; id++ {
		a := e3Pick(got, id)
		if a != e3Pick(got, id) || a != e3Pick(e3Eligible(cands, base), id) {
			t.Fatal("not stable")
		}
		n[a]++
	}
	if n["198.51.100.1:3478"] != 50 || n["198.51.100.5:3478"] != 50 {
		t.Fatalf("spread %v", n)
	}
	if e3Pick(nil, 7) != "" {
		t.Fatal("E3 from no list")
	}
	// the list's bound
	var many []e3Cand
	for i := 0; i < e3Max+10; i++ {
		many = append(many, e3Cand{id: fmt.Sprintf("rn%04d", i), addr: fmt.Sprintf("198.51.%d.%d:3478", i/250, i%250+1), online: true})
	}
	if l := e3Eligible(many, base); len(l) != e3Max {
		t.Fatalf("%d eligible", len(l))
	}
	if probeAddrOf([]string{"localhost:3478"}) != "127.0.0.1:3478" || probeAddrOf([]string{"198.51.100.1:0", "198.51.100.2:9"}) != "198.51.100.2:9" {
		t.Fatal("probeAddrOf")
	}
}

// a relay server's probe: nothing until it has keys; then any ticket bytes, the envelope, the window and the
// length checked, the per-IP limit, no proof
func TestRelayProbe(t *testing.T) {
	master := bytes.Repeat([]byte{7}, 32)
	p := newRelayProbe()
	pt := &probeT{t: t, p: p}
	key := func(day int64) *npf.SivKeys {
		k := npf.ProbeKey(master, uint32(day))
		return npf.SivDerive(k[:], npf.LabelProbe)
	}
	give := func(days ...int64) {
		var ks []dayKey
		for _, d := range days {
			k := npf.ProbeKey(master, uint32(d))
			ks = append(ks, dayKey{d, npf.B64(k[:])})
		}
		p.setDayKeys(ks)
	}
	txid := []byte("txid-0123456")
	junk := bytes.Repeat([]byte{0xA5}, npf.TicketLen) // (not a ticket anyone signed)
	if pt.in(testSrc, probeReq(t, key(today()), npf.PktBindReq, txid, junk, nowTs(), 120)) || len(pt.sent) != 0 {
		t.Fatal("answered without keys")
	}
	give(today()-1, today())
	give(today(), today()+1) // (the platform's next: yesterday's kept)
	for _, c := range []struct {
		day int64
		ok  bool
	}{{today(), true}, {today() - 1, true}, {today() + 1, false}, {today() - 2, false}} {
		if pt.in(testSrc, probeReq(t, key(c.day), npf.PktBindReq, txid, junk, nowTs(), 120)) != c.ok || (len(pt.sent) == 1) != c.ok {
			t.Fatalf("day %+d: answered %v", c.day-today(), len(pt.sent) == 1)
		}
	}
	k := key(today())
	for _, n := range []int{npf.ProbeReqMin, 150, npf.ProbeReqMax} {
		ts := nowTs()
		if !pt.in(testSrc, probeReq(t, k, npf.PktBindReq, txid, junk, ts, n)) || len(pt.sent) != 1 {
			t.Fatalf("%d bytes: not answered", n)
		}
		w := pt.sent[0].b
		pk, err := k.PktOpen(npf.DirResp, w)
		if err != nil || len(w) > n || pk.Type != npf.PktBindResp || !bytes.Equal(pk.Txid[:], txid) || pk.TsMs != ts {
			t.Fatalf("BIND_RESP of %d for %d: %v", len(w), n, err)
		}
		r, err := npf.ParseBindResp(pk.Body)
		if err != nil || !r.Addr.IP.Equal(testSrc.IP) || r.Addr.Port != testSrc.Port || r.Proof != nil {
			t.Fatalf("BIND_RESP body: %v %+v (a relay server gives no proof)", err, r)
		}
	}
	// what it does check: the length, the window, the type, a short ticket, another key
	for name, w := range map[string][]byte{
		"95 bytes":   mustSeal(t, k, npf.PktBindReq, txid, junk, nowTs(), npf.ProbeReqMin-1),
		"201 bytes":  mustSeal(t, k, npf.PktBindReq, txid, junk, nowTs(), npf.ProbeReqMax+1),
		"ts -61 s":   probeReq(t, k, npf.PktBindReq, txid, junk, uint32(time.Now().Add(-61*time.Second).UnixMilli()), 120),
		"type 3":     probeReq(t, k, 3, txid, junk, nowTs(), 120),
		"short":      probeReq(t, k, npf.PktBindReq, txid, junk[:20], nowTs(), 120),
		"other key":  probeReq(t, npf.SivDerive(bytes.Repeat([]byte{1}, 32), npf.LabelProbe), npf.PktBindReq, txid, junk, nowTs(), 120),
		"other dir":  mustSealDir(t, k, npf.DirResp, npf.PktBindReq, txid, junk, nowTs(), 120),
		"random 120": bytes.Repeat([]byte{3}, 120),
	} {
		if pt.in(testSrc, w); len(pt.sent) != 0 {
			t.Fatalf("%s answered", name)
		}
	}
	// BOUNCE_REQ (E3's filter test, 4.2): answered as on the platform, no proof, the target at the source's IP only
	pt.in(testSrc, probeReq(t, k, npf.PktBounceReq, txid, bounceBody(junk, testSrc.IP, 40017, []byte("bounce-txid2")), nowTs(), 140))
	if len(pt.sent) != 2 || len(pt.sent[0].b)+len(pt.sent[1].b) > 140 || pt.sent[1].to.Port != 40017 {
		t.Fatalf("bounce: %d packets", len(pt.sent))
	}
	pt.in(testSrc, probeReq(t, k, npf.PktBounceReq, txid, bounceBody(junk, net.IPv4(203, 0, 113, 9), 40017, []byte("bounce-txid2")), nowTs(), 140))
	if len(pt.sent) != 0 {
		t.Fatal("bounced to another IP")
	}
	// the per-IP limit (a burst of 400; one ticket's id is not trusted, so not limited by it: more than 40 pass)
	p.mu.Lock()
	p.byIP = map[string]*bucket{}
	p.mu.Unlock()
	one := probeReq(t, k, npf.PktBindReq, txid, junk, nowTs(), 100)
	n := 0
	for i := 0; i < 500; i++ {
		if pt.in(testSrc, one); len(pt.sent) == 1 {
			n++
		}
	}
	if n < 400 || n > 403 || p.stats.Limited < 90 {
		t.Fatalf("one IP: %d answered of 500 (limited %d)", n, p.stats.Limited)
	}
	if pt.in(&net.UDPAddr{IP: net.IPv4(198, 51, 100, 8), Port: 1}, one); len(pt.sent) != 1 {
		t.Fatal("another IP limited")
	}
	// the day keys kept: the latest probeKeysKept
	give(today()+2, today()+3, today()+4)
	p.mu.Lock()
	_, old := p.keys[uint32(today()-1)]
	nk := len(p.keys)
	p.mu.Unlock()
	if nk != probeKeysKept || old {
		t.Fatalf("%d day keys kept (yesterday's %v)", nk, old)
	}
}

func mustSeal(t *testing.T, k *npf.SivKeys, typ int, txid, body []byte, ts uint32, n int) []byte {
	return mustSealDir(t, k, npf.DirReq, typ, txid, body, ts, n)
}

func mustSealDir(t *testing.T, k *npf.SivKeys, dir, typ int, txid, body []byte, ts uint32, n int) []byte {
	w, err := k.PktSeal(dir, typ, txid, ts, body, n)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// ---- with a platform and real relay servers ----

func freeUDP(t *testing.T) int {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	pc.Close()
	return port
}

// relayT: a relay server joined to p, advertising public (an IP other than the platform's 127.0.0.1: it is E3)
// while it listens on 127.0.0.1:port
type relayT struct {
	id     string
	port   int
	r      *Relay
	cancel context.CancelFunc
	done   chan struct{}
}

func (p *testPlat) relayServer(public string) *relayT {
	var idb [6]byte
	npf.Random(idb[:])
	id := "rn" + hex.EncodeToString(idb[:])
	tok, hash, key := newNodeToken(id)
	p.s.store.Do(func(st *State) bool {
		st.RelayNodes[id] = &RelayNodeRec{ID: id, Name: id, Hash: hash, Key: key, Created: nowS()}
		return true
	})
	rt := &relayT{id: id, port: freeUDP(p.t), done: make(chan struct{})}
	got := make(chan *Relay, 1)
	ctx, cancel := context.WithCancel(context.Background())
	rt.cancel = cancel
	go func() {
		defer close(rt.done)
		RunRelayNode(ctx, NodeConfig{Join: tok, Control: "ws://" + p.addr + "/node", Public: public, Listen: "127.0.0.1:0",
			UDP: []string{"127.0.0.1:" + strconv.Itoa(rt.port)}, UDPPort: rt.port, TCPPort: 1, NoTLS: true, Capacity: 10,
			Log: p.s.log, onRelay: func(r *Relay) { got <- r }})
	}()
	rt.r = <-got
	p.t.Cleanup(func() { cancel(); <-rt.done })
	// (onRelay comes before the control connection joins: wait for the join, a slow machine's retry included)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		p.s.relay.mu.Lock()
		n := p.s.relay.nodes[id]
		p.s.relay.mu.Unlock()
		if n != nil {
			break
		}
		if time.Now().After(end) {
			p.t.Fatalf("relay server %s did not join", id)
		}
	}
	return rt
}

func (rt *relayT) stop() { rt.cancel(); <-rt.done }

// dayKeys: the days a relay server holds keys of
func (rt *relayT) days() map[int64]bool {
	rt.r.nat.mu.Lock()
	defer rt.r.nat.mu.Unlock()
	out := map[int64]bool{}
	for d := range rt.r.nat.keys {
		out[int64(d)] = true
	}
	return out
}

func (p *testPlat) clientLogin() (*tclient, []any) {
	c := p.dial(npf.NewIdentity())
	r := c.reply(c.req("login", obj{"role": "client", "sl_serial": 0}), nil)
	if r == nil || r.Status != "ok" {
		p.t.Fatal("login")
	}
	eps, _ := dataOf(r)["probe"].([]any)
	return c, eps
}

// probes: the client's probe events, read in the background (a read that times out breaks the connection)
func (c *tclient) probes() chan []any {
	ch := make(chan []any, 16)
	go func() {
		defer close(ch)
		for {
			m := c.nextWithin(time.Minute)
			if m == nil {
				return
			}
			if m.Type == "probe" {
				eps, _ := dataOf(m)["probe"].([]any)
				if eps == nil {
					eps = []any{}
				}
				ch <- eps
			}
		}
	}()
	return ch
}

// within: the next from ch within d, nil none
func within(ch chan []any, d time.Duration) []any {
	select {
	case x := <-ch:
		return x
	case <-time.After(d):
		return nil
	}
}

func shortSpread(t *testing.T, d time.Duration) {
	old := probePushSpread
	probePushSpread = d
	t.Cleanup(func() { probePushSpread = old })
}

func TestE3RelayServer(t *testing.T) {
	shortSpread(t, 300*time.Millisecond)
	p := newPlat(t, func(c *Config) { c.ProbeUDP = "127.0.0.1:0" })
	c1, eps := p.clientLogin()
	q1 := c1.probes()
	if len(eps) != 2 {
		t.Fatalf("welcome without relay servers: %v", eps)
	}
	same := p.relayServer("127.0.0.1") // (on the platform's IP: never E3)
	rt := p.relayServer("127.0.0.2")
	e3 := "127.0.0.2:" + strconv.Itoa(rt.port)
	if got := within(q1, 3*time.Second); len(got) != 3 || got[0] != eps[0] || got[1] != eps[1] || got[2] != e3 {
		t.Fatalf("probe push on join: %v", got)
	}
	if got := within(q1, 500*time.Millisecond); got != nil {
		t.Fatalf("a second push: %v", got)
	}
	_, eps2 := p.clientLogin()
	if len(eps2) != 3 || eps2[2] != e3 {
		t.Fatalf("welcome with a relay server: %v", eps2)
	}
	ips := fmt.Sprint(p.s.platformIPs())
	if !bytes.Contains([]byte(ips), []byte("127.0.0.2")) {
		t.Fatalf("E3 not among the platform's IPs: %s", ips)
	}
	// its day keys came: today's and tomorrow's only (it was never sent the secrets: the platform has no way to)
	for end := time.Now().Add(3 * time.Second); len(rt.days()) < 2 && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if d := rt.days(); len(d) != 2 || !d[today()] || !d[today()+1] || rt.r.nat.master != nil || rt.r.nat.secret != nil {
		t.Fatalf("relay server's keys: %v", d)
	}
	// it answers a probe on its UDP port as E3: any ticket bytes, no proof
	uc, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: rt.port})
	if err != nil {
		t.Fatal(err)
	}
	defer uc.Close()
	pk := npf.ProbeKey(p.s.relay.nat.master, uint32(today()))
	k := npf.SivDerive(pk[:], npf.LabelProbe)
	txid := []byte("e3-txid-0001")
	uc.Write(probeReq(t, k, npf.PktBindReq, txid, bytes.Repeat([]byte{1}, npf.TicketLen), nowTs(), 130))
	uc.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, err := uc.Read(buf)
	if err != nil || n > 130 {
		t.Fatalf("E3's answer: %d bytes, %v", n, err)
	}
	resp, err := k.PktOpen(npf.DirResp, buf[:n])
	if err != nil || !bytes.Equal(resp.Txid[:], txid) {
		t.Fatal("E3's answer does not open")
	}
	br, err := npf.ParseBindResp(resp.Body)
	if err != nil || br.Proof != nil || br.Addr.Port != uc.LocalAddr().(*net.UDPAddr).Port {
		t.Fatalf("E3's BIND_RESP %+v %v", br, err)
	}
	// the refresh: the first sweep of the next day sends that day's and the one after, once
	p.s.relayKeysPush(time.Now().Add(24 * time.Hour))
	for end := time.Now().Add(3 * time.Second); !rt.days()[today()+2] && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if d := rt.days(); len(d) != 3 || !d[today()] || !d[today()+1] || !d[today()+2] {
		t.Fatalf("after the refresh: %v", d)
	}
	p.s.relay.mu.Lock()
	nc := p.s.relay.nodes[rt.id]
	p.s.relay.mu.Unlock()
	nc.mu.Lock()
	kd := nc.keysDay
	nc.mu.Unlock()
	if kd != today()+1 {
		t.Fatalf("keysDay %d", kd-today())
	}
	// disabled in the console (here: the record; adminNodeOp also ends its connection): not E3
	p.s.store.Do(func(st *State) bool { st.RelayNodes[rt.id].Disabled = true; return true })
	p.s.e3Refresh()
	if got := within(q1, 3*time.Second); len(got) != 2 {
		t.Fatalf("probe push on disable: %v", got)
	}
	p.s.store.Do(func(st *State) bool { st.RelayNodes[rt.id].Disabled = false; return true })
	p.s.e3Refresh()
	if got := within(q1, 3*time.Second); len(got) != 3 || got[2] != e3 {
		t.Fatalf("probe push on enable: %v", got)
	}
	// offline
	rt.stop()
	if got := within(q1, 3*time.Second); len(got) != 2 {
		t.Fatalf("probe push on leave: %v", got)
	}
	_ = same
}

// the pushes: each affected connection once, at its own moment within the spread; a change undone before they
// fire sends none; one timer per connection
func TestE3PushSpread(t *testing.T) {
	spread := 800 * time.Millisecond
	shortSpread(t, spread)
	p := newPlat(t, func(c *Config) { c.ProbeUDP = "127.0.0.1:0" })
	var cs []chan []any
	for i := 0; i < 6; i++ {
		c, _ := p.clientLogin()
		cs = append(cs, c.probes())
	}
	t0 := time.Now()
	rt := p.relayServer("127.0.0.2")
	type got struct {
		at  time.Duration
		eps []any
	}
	res := make(chan got, len(cs))
	for _, c := range cs {
		go func(c chan []any) {
			eps := within(c, spread+time.Second)
			res <- got{time.Since(t0), eps}
		}(c)
	}
	var lo, hi time.Duration = time.Hour, 0
	for range cs {
		g := <-res
		if len(g.eps) != 3 {
			t.Fatalf("push %v at %v", g.eps, g.at)
		}
		lo, hi = min(lo, g.at), max(hi, g.at)
	}
	if hi > spread+700*time.Millisecond || hi-lo < 10*time.Millisecond {
		t.Fatalf("pushes from %v to %v (spread %v)", lo, hi, spread)
	}
	// a change and its undoing before the pushes fire: one timer each, none sent (the endpoints are what they had).
	// (The spread long here: the timers fire below, by hand, after the undoing)
	p.s.e3mu.Lock()
	p.s.e3Spread = time.Hour
	p.s.e3mu.Unlock()
	p.s.store.Do(func(st *State) bool { st.RelayNodes[rt.id].Disabled = true; return true })
	p.s.e3Refresh()
	p.s.store.Do(func(st *State) bool { st.RelayNodes[rt.id].Disabled = false; return true })
	p.s.e3Refresh()
	p.s.e3Refresh()
	timers := 0
	p.s.mu.Lock()
	conns := make([]*Conn, 0)
	for _, c := range p.s.clients {
		conns = append(conns, c)
	}
	p.s.mu.Unlock()
	p.s.e3mu.Lock()
	for _, c := range conns {
		if c.probeTimer != nil {
			timers++
		}
	}
	p.s.e3mu.Unlock()
	if timers != len(cs) {
		t.Fatalf("%d timers for %d connections", timers, len(cs))
	}
	for _, c := range conns {
		p.s.probePush(c)
	}
	for _, c := range cs {
		go func(c chan []any) { res <- got{0, within(c, 500*time.Millisecond)} }(c)
	}
	for range cs {
		if g := <-res; g.eps != nil {
			t.Fatalf("a push for an undone change: %v", g.eps)
		}
	}
}

// the tests' --test-probe-e3 wins over the relay servers' when it is set
func TestE3TestFlagFirst(t *testing.T) {
	shortSpread(t, 100*time.Millisecond)
	p := newPlat(t, func(c *Config) { c.ProbeUDP = "127.0.0.1:0"; c.TestProbeE3 = "127.0.0.1:0" })
	p.relayServer("127.0.0.2")
	for end := time.Now().Add(3 * time.Second); len(p.s.e3All()) == 0 && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if len(p.s.e3All()) != 1 {
		t.Fatal("the relay server not eligible")
	}
	_, eps := p.clientLogin()
	if len(eps) != 3 || eps[2] != "127.0.0.1:"+strconv.Itoa(p.s.probeE3) {
		t.Fatalf("welcome %v", eps)
	}
}
