package server

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"ycode-platform/internal/npf"
)

// ---- each strategy's numbers (signaling.md punch_start's table, nat-traversal.md 7.3–7.6, section 8) ----

func TestPunchParams(t *testing.T) {
	eim := side("EIM", "RANDOM", "APDF")
	rnd := func(f string) *planSide { return side("APDM", "RANDOM", f) }
	blk := func(lo, hi int, f string) *planSide {
		s := side("APDM", "BLOCK", f)
		s.Nat.Block = []int{lo, hi}
		return s
	}
	seq := func(d, pred int) *planSide {
		s := side("APDM", "SEQUENTIAL", "APDF")
		s.Nat.Delta, s.Pred = d, pred
		return s
	}
	learned := rnd("APDF")
	learned.Learned = []int{40000, 41000}
	leadA := side("EIM", "RANDOM", "APDF")
	leadA.Nat.Lead = true
	type sp = sidePar
	cases := []struct {
		name    string
		a, b    *planSide
		h       planHistory
		strat   string
		want    [2]sidePar
		timeout int
		synced  bool
		guessed bool
	}{
		{"S1", eim, eim, planHistory{}, "S1", [2]sp{{Side: "easy"}, {Side: "easy"}}, 8000, false, false},
		{"S1 with lead: synced", leadA, eim, planHistory{}, "S1", [2]sp{{Side: "easy"}, {Side: "easy"}}, 8000, true, false},
		{"S3 at a random NAT: every port, 256 sockets", eim, rnd("APDF"), planHistory{}, "S3",
			[2]sp{{Side: "easy", M: 2000, PPS: 200}, {Side: "hard", N: 256, Early: true}}, 11650, true, false},
		{"S3 at a block: the block widened, 1/8 of it", eim, blk(20000, 20511, "APDF"), planHistory{}, "S3",
			[2]sp{{Side: "easy", M: 2000, PPS: 200, Range: []int{19744, 20767}}, {Side: "hard", N: 128, Early: true}}, 11650, true, true},
		{"S3 at a small block: at least 16 sockets", eim, blk(30000, 30009, "APDF"), planHistory{}, "S3",
			[2]sp{{Side: "easy", M: 2000, PPS: 200, Range: []int{29744, 30265}}, {Side: "hard", N: 65, Early: true}}, 11650, true, true},
		{"S3 at a block wrapping past 65535", eim, blk(65400, 1100, "APDF"), planHistory{}, "S3",
			[2]sp{{Side: "easy", M: 2000, PPS: 200, Range: []int{65144, 1356}}, {Side: "hard", N: 218, Early: true}}, 11650, true, true},
		{"S3, the guessed block missed: every port", eim, blk(20000, 20511, "APDF"), planHistory{RangeMissed: true}, "S3",
			[2]sp{{Side: "easy", M: 2000, PPS: 200}, {Side: "hard", N: 128, Early: true}}, 11650, true, false},
		{"S3, a range seen: kept after a miss", eim, learned, planHistory{RangeMissed: true}, "S3",
			[2]sp{{Side: "easy", M: 2000, PPS: 200, Range: []int{40000, 41000}}, {Side: "hard", N: 256, Early: true}}, 11650, true, false},
		{"S2: pred's range, the hard side's step and sockets", eim, seq(2, 30000), planHistory{}, "S2",
			[2]sp{{Side: "easy", M: 2000, PPS: 200, Range: []int{30000, 32048}, PeerDelta: 2, PeerN: 256},
				{Side: "hard", N: 256, Early: true}}, 11650, true, true},
		{"S2 without pred: every port before q0", eim, seq(1, 0), planHistory{}, "S2",
			[2]sp{{Side: "easy", M: 2000, PPS: 200, PeerDelta: 1, PeerN: 256}, {Side: "hard", N: 256, Early: true}}, 11650, true, false},
		{"S2 failed: S3 over every port", eim, seq(2, 30000), planHistory{S2Failed: true, RangeMissed: true}, "S3",
			[2]sp{{Side: "easy", M: 2000, PPS: 200}, {Side: "hard", N: 256, Early: true}}, 11650, true, false},
		{"S4: the callee receives with 256 sockets", rnd("APDF"), rnd("ADF"), planHistory{}, "S4",
			[2]sp{{Side: "easy", M: 2000, PPS: 200}, {Side: "hard", N: 256, Early: true}}, 11650, true, false},
		{"S4, the sprayer a block of 200: at most 100 probes", blk(10000, 10199, "APDF"), rnd("ADF"), planHistory{}, "S4",
			[2]sp{{Side: "easy", M: 100, PPS: 200}, {Side: "hard", N: 256, Early: true}}, 2150, true, false},
		{"S2B: each the other's step", seq(1, 0), seq(3, 0), planHistory{}, "S2B",
			[2]sp{{Side: "easy", PeerDelta: 3}, {Side: "easy", PeerDelta: 1}}, 12000, true, false},
	}
	for _, c := range cases {
		p := planRound(c.a, c.b, false, c.h)
		r := p.Par
		if p.Strategy != c.strat || !reflect.DeepEqual(r.S, c.want) || r.TimeoutMs != c.timeout || r.Synced != c.synced ||
			r.Guessed != c.guessed {
			t.Errorf("%s: %s %+v", c.name, p.Strategy, r)
		}
		if p.Strategy == "S2B" && (r.Window != 32 || r.Passes != 4 || r.Window*r.Passes+r.Passes+1 > 133) {
			t.Errorf("%s: window %d passes %d", c.name, r.Window, r.Passes)
		}
		for i, s := range r.S { // section 8
			if s.N > 256 || s.M > 2000 || s.PPS > 200 || s.N < 0 || s.M < 0 {
				t.Errorf("%s: side %d over the limits: %+v", c.name, i, s)
			}
		}
		// the timeout: 150 ms + M / rate + 1.5 s for the sprays (7.4)
		if h := r.hardSide(); h >= 0 {
			e := r.S[1-h]
			if want := 150 + (e.M*1000+e.PPS-1)/e.PPS + 1500; r.TimeoutMs != want {
				t.Errorf("%s: timeout %d, want %d", c.name, r.TimeoutMs, want)
			}
		}
	}
	// the limits hold whatever the numbers came to
	r := limited(roundPar{S: [2]sidePar{{N: 1000, M: 9000, PPS: 900}, {N: -1, M: -5}}, Window: 128, Passes: 8})
	if r.S[0].N != 256 || r.S[0].M != 2000 || r.S[0].PPS != 200 || r.S[1].N != 0 || r.S[1].M != 0 || r.Window != 32 || r.Passes != 4 {
		t.Errorf("limited: %+v", r)
	}
}

// punch_start as each side reads it (libnpf src/node/msgs.h M_PUNCH_START: the ranges; call_punch.c: which side
// reads which field)
func TestPunchStartWire(t *testing.T) {
	type wire struct {
		Strategy  string `json:"strategy"`
		Side      string `json:"side"`
		Range     []int  `json:"range"`
		MTotal    *int   `json:"m_total"`
		PPS       *int   `json:"pps"`
		NSockets  *int   `json:"n_sockets"`
		Timeout   int    `json:"timeout_ms"`
		PeerDelta *int   `json:"peer_delta"`
		Window    *int   `json:"window"`
		Passes    *int   `json:"passes"`
		PeerN     *int   `json:"peer_n"`
		StartAt   *int64 `json:"start_at"`
		Peer      struct {
			PubIP string `json:"pub_ip"`
		} `json:"peer"`
	}
	in := func(v *int, lo, hi int) bool { return v == nil || *v >= lo && *v <= hi }
	eim := side("EIM", "RANDOM", "APDF")
	blk := side("APDM", "BLOCK", "APDF")
	blk.Nat.Block = []int{20000, 20511}
	sq := side("APDM", "SEQUENTIAL", "APDF")
	sq.Nat.Delta, sq.Pred = 2, 30000
	adf := side("APDM", "RANDOM", "ADF")
	for _, c := range []struct {
		a, b *planSide
		s    string
	}{{eim, eim, "S1"}, {eim, blk, "S3"}, {eim, sq, "S2"}, {side("APDM", "RANDOM", "APDF"), adf, "S4"}, {sq, sq, "S2B"}} {
		p := planRound(c.a, c.b, false, planHistory{})
		const at = int64(1791100000300)
		var w [2]wire
		for i := 0; i < 2; i++ {
			b, _ := json.Marshal(startMsg("c", 1, "id", "key", p, i, nil, "198.51.100.7", at))
			if err := json.Unmarshal(b, &w[i]); err != nil {
				t.Fatal(err)
			}
			x := w[i]
			if x.Strategy != c.s || !in(x.MTotal, 0, 4000) || !in(x.PPS, 1, 1000) || !in(x.NSockets, 0, 256) ||
				x.Timeout < 1000 || x.Timeout > 600000 || !in(x.PeerDelta, -64, 64) || !in(x.Window, 1, 128) ||
				!in(x.Passes, 1, 8) || !in(x.PeerN, 1, 256) || x.Range != nil && (len(x.Range) != 2 || x.Range[0] < 1 ||
				x.Range[1] < 1 || x.Range[0] > 65535 || x.Range[1] > 65535) {
				t.Errorf("%s side %d: %s", c.s, i, b)
			}
		}
		switch c.s {
		case "S1":
			if w[0].StartAt != nil || w[0].MTotal != nil || w[0].NSockets != nil {
				t.Errorf("S1: %+v", w[0])
			}
		case "S2", "S3", "S4":
			h, e := p.Par.hardSide(), 1-p.Par.hardSide()
			if w[h].Side != "hard" || w[e].Side != "easy" || w[h].NSockets == nil || w[e].MTotal == nil || w[h].MTotal != nil ||
				w[e].NSockets != nil || w[h].StartAt == nil || w[e].StartAt == nil || *w[h].StartAt != at-100 || *w[e].StartAt != at {
				t.Errorf("%s: %+v / %+v", c.s, w[h], w[e])
			}
			if c.s == "S2" && (w[e].PeerN == nil || *w[e].PeerN != 256 || *w[e].PeerDelta != 2 || w[h].PeerN != nil) {
				t.Errorf("S2: %+v", w[e])
			}
			if c.s == "S3" && (w[e].Range == nil || w[e].Range[0] != 19744) {
				t.Errorf("S3's range: %+v", w[e])
			}
		case "S2B":
			if w[0].Window == nil || *w[0].Window != 32 || *w[0].Passes != 4 || *w[0].PeerDelta != 2 || w[0].StartAt == nil ||
				*w[1].StartAt != at || w[0].MTotal != nil || w[0].NSockets != nil {
				t.Errorf("S2B: %+v", w[0])
			}
		}
	}
}

// ---- 7.8: the ranges seen ----

func TestLearnRange(t *testing.T) {
	rnd := natProfile{Map: "APDM", Alloc: "RANDOM"}
	blk := natProfile{Map: "APDM", Alloc: "BLOCK", Block: []int{20000, 20511}}
	cases := []struct {
		name string
		seen []int
		nat  natProfile
		want []int
	}{
		{"two within 4096: that range widened", []int{45986, 45987}, rnd, []int{45730, 46243}},
		{"several, some twice", []int{40100, 40050, 40100, 41000}, rnd, []int{39794, 41256}},
		{"wider than 4096: nothing", []int{22489, 45986}, rnd, nil},
		{"one, random: nothing", []int{22489}, rnd, nil},
		{"one inside the measured block: nothing", []int{20300}, blk, nil},
		{"one outside the measured block: 512 around it", []int{30000}, blk, []int{29488, 30511}},
		{"two across 65535", []int{65500, 1500}, rnd, []int{65244, 1756}},
		{"none valid", []int{0, 70000, -3}, rnd, nil},
	}
	for _, c := range cases {
		if got := learnRange(c.seen, c.nat); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPunchLearnedTable(t *testing.T) {
	var pt punchTables
	now := time.Now()
	n := natProfile{Map: "APDM", Alloc: "RANDOM"}
	k := learnKey(n, "198.51.100.1", "203.0.113.2")
	if k != "198.51.100.1|APDM|RANDOM>203.0.113.2" || learnKey(n, "", "x") != "" {
		t.Fatalf("key %q", k)
	}
	pt.learn(k, []int{1, 2}, now)
	if r := pt.learnedRange(k, now.Add(23*time.Hour)); !reflect.DeepEqual(r, []int{1, 2}) {
		t.Errorf("within the day: %v", r)
	}
	if r := pt.learnedRange(learnKey(n, "198.51.100.1", "203.0.113.3"), now); r != nil {
		t.Errorf("another peer: %v", r)
	}
	if r := pt.learnedRange(k, now.Add(25*time.Hour)); r != nil {
		t.Errorf("after a day: %v", r)
	}
	// bounded: the oldest goes
	for i := 0; i < learnedMax+10; i++ {
		pt.learn(learnKey(n, "198.51.100.1", "10.0."+itoa(i/250)+"."+itoa(i%250)), []int{i + 1, i + 2}, now.Add(time.Duration(i)*time.Millisecond))
	}
	if _, l := pt.sizes(); l != learnedMax {
		t.Errorf("learned %d", l)
	}
	if pt.learnedRange(learnKey(n, "198.51.100.1", "10.0.0.0"), now) != nil {
		t.Errorf("the oldest kept")
	}
}

// ---- the caller's hard-side rounds (section 8: one at a time; 15 s apart under pressure) ----

func TestPunchHardTable(t *testing.T) {
	var pt punchTables
	now := time.Now()
	if _, busy, _ := pt.hardCheck("c1", "k1", now); busy {
		t.Fatal("unknown caller busy")
	}
	pt.hardBegin("c1", "k1", 2, now.Add(11*time.Second), now)
	if _, busy, _ := pt.hardCheck("c1", "k1", now); busy {
		t.Errorf("its own call busy")
	}
	w, busy, gap := pt.hardCheck("c1", "k2", now.Add(time.Second))
	if !busy || gap || w != 10*time.Second {
		t.Errorf("another call: %v %v %v", w, busy, gap)
	}
	if _, busy, _ := pt.hardCheck("c2", "k2", now); busy {
		t.Errorf("another caller busy")
	}
	if _, busy, _ := pt.hardCheck("c1", "k2", now.Add(12*time.Second)); busy {
		t.Errorf("past its timeout still busy")
	}
	// the round ends: the waiting call is woken (no pressure)
	k2 := &Call{id: "k2"}
	pt.hardWait("c1", k2, now)
	woke := make(chan *Call, 4)
	pt.hardEnd("c1", "k1", 1, now, func(k *Call) { woke <- k }) // another round's end: nothing
	pt.hardEnd("c1", "k1", 2, now.Add(2*time.Second), func(k *Call) { woke <- k })
	select {
	case k := <-woke:
		if k != k2 {
			t.Errorf("woke %v", k)
		}
	case <-time.After(time.Second):
		t.Errorf("not woken")
	}
	if _, busy, _ := pt.hardCheck("c1", "k2", now.Add(2*time.Second)); busy {
		t.Errorf("busy after its end")
	}
	// pressure: 15 s after the last end, per caller (any call of it)
	pt.hardPressure("c1", -1, 0, 0, now.Add(3*time.Second))
	w, busy, gap = pt.hardCheck("c1", "k3", now.Add(5*time.Second))
	if !busy || !gap || w != 12*time.Second {
		t.Errorf("the gap: %v %v %v", w, busy, gap)
	}
	if _, busy, _ := pt.hardCheck("c1", "k3", now.Add(18*time.Second)); busy {
		t.Errorf("past the gap")
	}
	// a busy round's other punch: the gap from its end; the tests' gap
	pt.hardPressure("c1", -1, 6*time.Second, 2*time.Second, now.Add(20*time.Second))
	if w, busy, gap := pt.hardCheck("c1", "k3", now.Add(21*time.Second)); !busy || !gap || w != 7*time.Second {
		t.Errorf("busy's gap: %v %v %v", w, busy, gap)
	}
	// pressure counts 10 minutes
	if _, busy, _ := pt.hardCheck("c1", "k3", now.Add(20*time.Second+pressureKeep+time.Second)); busy {
		t.Errorf("old pressure")
	}
	// waiters bounded, the table bounded
	for i := 0; i < hardWaitMax+5; i++ {
		pt.hardWait("c9", &Call{}, now)
	}
	if n := len(pt.hard["c9"].waiters); n != hardWaitMax {
		t.Errorf("waiters %d", n)
	}
	for i := 0; i < hardMax+5; i++ {
		pt.hardBegin("x"+itoa(i), "k", 1, now.Add(time.Minute), now)
	}
	if h, _ := pt.sizes(); h != hardMax {
		t.Errorf("callers %d", h)
	}
}

// ---- the brute-force switch (PN6) ----

func TestPunchBruteOff(t *testing.T) {
	off := func(s *planSide) *planSide { s.NoBrute = true; return s }
	eim := func() *planSide { return side("EIM", "RANDOM", "APDF") }
	seq := func() *planSide { s := side("APDM", "SEQUENTIAL", "APDF"); s.Nat.Delta = 1; return s }
	cases := []struct {
		name  string
		a, b  *planSide
		strat string
		skip  string
	}{
		{"S3 skipped (the caller's account)", off(eim()), side("APDM", "RANDOM", "APDF"), "", "no_strategy"},
		{"S3 skipped (the callee's)", eim(), off(side("APDM", "RANDOM", "APDF")), "", "no_strategy"},
		{"S4 skipped", side("APDM", "RANDOM", "APDF"), off(side("APDM", "RANDOM", "ADF")), "", "no_strategy"},
		{"S2 runs (a prediction, not brute force)", off(eim()), seq(), "S2", ""},
		{"S2B runs", off(seq()), seq(), "S2B", ""},
		{"S1 runs", off(eim()), eim(), "S1", ""},
		{"S1 by filtering runs", off(side("EIM", "RANDOM", "EIF")), side("APDM", "RANDOM", "APDF"), "S1", ""},
	}
	for _, c := range cases {
		if p := planRound(c.a, c.b, false, planHistory{}); p.Strategy != c.strat || p.Skip != c.skip {
			t.Errorf("%s: %+v", c.name, p)
		}
	}
	// S2 failed with brute force off: no S3, the relay
	if p := planRound(off(eim()), seq(), false, planHistory{S2Failed: true}); p.Skip != "no_strategy" {
		t.Errorf("S2 failed, off: %+v", p)
	}
	// IPv6 on both still runs (S0)
	a, b := off(eim()), side("APDM", "RANDOM", "APDF")
	a.Host6, b.Host6 = true, true
	if p := planRound(a, b, false, planHistory{}); p.Strategy != "S0" {
		t.Errorf("off, IPv6: %+v", p)
	}
}

// ---- the rounds over the signaling ----

// callNode: another call from client cl to a node enrolled on p (natA the caller's, natB the callee's), accepted
func callNode(t *testing.T, p *testPlat, cl *tclient, serial string, natA, natB obj, candA, candB []cand) *punchPair {
	pp := &punchPair{p: p, cl: cl, natA: natA, natB: natB, candA: candA, candB: candB}
	pp.node = p.dial(npf.NewIdentity())
	num := dataOf(p.enroll(pp.node, enrollOpts{serial: serial, hw: []string{"m"}}))["number"].(string)
	p.login(pp.node, num, nil)
	cid := make([]byte, 16)
	npf.Random(cid)
	pp.id = npf.B64(cid)
	if r := cl.reply(cl.req("call", obj{"call_id": pp.id, "callee": num, "auth": "ik", "hs": npf.B64([]byte{1}),
		"nat": natA, "cand": candA}), nil); r == nil || r.Status != "ok" {
		t.Fatalf("call: %+v", r)
	}
	inc := pp.node.await("incoming", 3*time.Second, nil, nil)
	if inc == nil {
		t.Fatal("no incoming")
	}
	pp.node.answer(inc, obj{"hs": npf.B64([]byte{2}), "nat": natB, "cand": candB})
	return pp
}

type startFull struct {
	startData
	Range    []int  `json:"range"`
	MTotal   int    `json:"m_total"`
	PPS      int    `json:"pps"`
	NSockets int    `json:"n_sockets"`
	PeerN    int    `json:"peer_n"`
	Delta    int    `json:"peer_delta"`
	Window   int    `json:"window"`
	Stop     bool   `json:"stop"`
	Port     int    `json:"port"`
	CallID   string `json:"call_id"`
}

func fullOf(t *testing.T, m *Msg) startFull {
	t.Helper()
	if m == nil {
		t.Fatal("no message")
	}
	var d startFull
	json.Unmarshal(m.Data, &d)
	return d
}

// pastHost4: both seen at 127.0.0.1 (test_one_host) share a public IP: round 1 is the host4 S1; both fail it, the
// callee answers punch_request, the table's round comes
func (pp *punchPair) pastHost4(t *testing.T) (startFull, startFull) {
	t.Helper()
	a := fullOf(t, pp.cl.awaitCall("punch_start", pp.id, 3*time.Second))
	if a.Strategy != "S1" || a.Round != 1 {
		t.Fatalf("host4 round: %+v", a)
	}
	pp.node.await("punch_start", 3*time.Second, nil, nil)
	pp.cl.event("punch_result", obj{"call_id": pp.id, "round": 1, "ok": false})
	pp.node.event("punch_result", obj{"call_id": pp.id, "round": 1, "ok": false})
	b := fullOf(t, pp.node.await("punch_start", 5*time.Second, pp.natB, pp.candB)) // (it answers punch_request first)
	return fullOf(t, pp.cl.awaitCall("punch_start", pp.id, 5*time.Second)), b
}

// awaitCall: the next event of typ for call id (other calls' skipped)
func (c *tclient) awaitCall(typ, id string, d time.Duration) *Msg {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		m := c.await(typ, time.Until(end), nil, nil)
		if m == nil {
			return nil
		}
		var x struct {
			CallID string `json:"call_id"`
		}
		json.Unmarshal(m.Data, &x)
		if x.CallID == id {
			return m
		}
	}
	return nil
}

// S4 (UNKNOWN mappings count as hard, ADF both: the callee receives): after the host4 round, the sprayer's and the
// receiver's numbers; the receiver's start 100 ms before; their probes recorded
func TestPunchRoundsS4(t *testing.T) {
	unk := obj{"udp": true, "map": "UNKNOWN", "alloc": "PRESERVE", "filter": "ADF", "pub_ip": "127.0.0.1"}
	pp := punchCall(t, true, unk, unk, []cand{{"srflx", "127.0.0.1:4000"}}, []cand{{"srflx", "127.0.0.1:5000"}})
	a, b := pp.pastHost4(t)
	if a.Strategy != "S4" || a.Side != "easy" || a.MTotal != 2000 || a.PPS != 200 || a.NSockets != 0 || a.Timeout != 11650 ||
		a.Peer.PubIP != "127.0.0.1" || a.StartAt == nil {
		t.Fatalf("the sprayer: %+v", a)
	}
	if b.Strategy != "S4" || b.Side != "hard" || b.NSockets != 256 || b.MTotal != 0 || b.StartAt == nil || *b.StartAt != *a.StartAt-100 ||
		b.Round != 2 || len(b.Peer.Cand) == 0 {
		t.Fatalf("the receiver: %+v", b)
	}
	if d := *a.StartAt - nowMs(); d < 100 || d > 1500 {
		t.Errorf("start_at in %d ms", d)
	}
	pp.cl.event("punch_result", obj{"call_id": pp.id, "round": 2, "ok": true, "elapsed_ms": 900, "probes_sent": 431,
		"path": obj{"local": "1.1.1.1:1", "peer": "127.0.0.1:5000"}})
	pp.node.event("punch_result", obj{"call_id": pp.id, "round": 2, "ok": true, "elapsed_ms": 880, "probes_sent": 512,
		"path": obj{"local": "1.1.1.1:1", "peer": "127.0.0.1:4000"}})
	time.Sleep(200 * time.Millisecond)
	r := pp.record()
	if len(r.Rounds) != 2 || r.Rounds[1].S != "S4" || r.Rounds[1].R != "ok" || r.Rounds[1].Hard != "b" || r.Rounds[1].Sock != 256 ||
		r.Rounds[1].M != 2000 || !reflect.DeepEqual(r.Rounds[1].Sent, []int{431, 512}) {
		t.Fatalf("record: %+v", r.Rounds)
	}
}

// S3 with the seen ports (7.8): a failed round whose results saw two of the hard side's ports: the next round at
// once (the plan changed), sprayed at that range; a guessed block that missed is not sprayed again
func TestPunchRoundsSeen(t *testing.T) {
	eim := obj{"udp": true, "map": "EIM", "alloc": "PRESERVE", "filter": "APDF", "pub_ip": "127.0.0.1"}
	blk := obj{"udp": true, "map": "APDM", "alloc": "BLOCK", "block": []int{20000, 20511}, "filter": "APDF", "pub_ip": "127.0.0.1"}
	pp := punchCall(t, true, eim, blk, []cand{{"srflx", "127.0.0.1:4000"}}, []cand{{"srflx", "127.0.0.1:5000"}})
	a, b := pp.pastHost4(t)
	if a.Strategy != "S3" || !reflect.DeepEqual(a.Range, []int{19744, 20767}) || b.Side != "hard" || b.NSockets != 128 {
		t.Fatalf("S3 at the block: %+v / %+v", a, b)
	}
	t0 := time.Now()
	pp.cl.event("punch_result", obj{"call_id": pp.id, "round": 2, "ok": false, "seen": []int{31000, 31007}})
	pp.node.event("punch_result", obj{"call_id": pp.id, "round": 2, "ok": false})
	pp.node.await("punch_start", 5*time.Second, pp.natB, pp.candB)
	a3 := fullOf(t, pp.cl.await("punch_start", 5*time.Second, nil, nil))
	if a3.Round != 3 || a3.Strategy != "S3" || !reflect.DeepEqual(a3.Range, []int{30744, 31263}) {
		t.Fatalf("after seen: %+v", a3)
	}
	if time.Since(t0) > 4*time.Second {
		t.Errorf("not at once: %v", time.Since(t0))
	}
	// the next call between the same public addresses starts with it (the platform's memory, a day)
	pp.p.s.mu.Lock()
	k := pp.p.s.calls[pp.id]
	pp.p.s.mu.Unlock()
	k.mu.Lock()
	learned := k.pu.sides[1].learned
	k.mu.Unlock()
	if !reflect.DeepEqual(learned, []int{30744, 31263}) ||
		pp.p.s.pt.learnedRange("127.0.0.1|APDM|BLOCK>127.0.0.1", time.Now()) == nil {
		t.Errorf("learned %v", learned)
	}
}

// the caller's hard side, one round at a time on this platform: a second call's round waits for the first's end;
// a busy round stops the callee (punch_info stop) and comes again
func TestPunchRoundsCallerBusy(t *testing.T) {
	hard := obj{"udp": true, "map": "APDM", "alloc": "RANDOM", "filter": "APDF", "pub_ip": "127.0.0.1"}
	eim := obj{"udp": true, "map": "EIM", "alloc": "PRESERVE", "filter": "APDF", "pub_ip": "127.0.0.1"}
	p := newPlat(t, func(c *Config) { c.TestOneHost = true })
	cl := p.dial(npf.NewIdentity())
	cl.reply(cl.req("login", obj{"role": "client"}), nil)
	ca, cb := []cand{{"srflx", "127.0.0.1:4000"}}, []cand{{"srflx", "127.0.0.1:5000"}}
	c1 := callNode(t, p, cl, "s1", hard, eim, ca, cb)
	a1, b1 := c1.pastHost4(t)
	if a1.Side != "hard" || a1.Strategy != "S3" || b1.Side != "easy" {
		t.Fatalf("call 1: %+v / %+v", a1, b1)
	}
	c2 := callNode(t, p, cl, "s2", hard, eim, ca, cb)
	if m := c2.cl.awaitCall("punch_start", c2.id, 3*time.Second); m == nil || fullOf(t, m).Strategy != "S1" {
		t.Fatalf("call 2's host4 round: %v", m)
	}
	c2.node.await("punch_start", 3*time.Second, nil, nil)
	cl.event("punch_result", obj{"call_id": c2.id, "round": 1, "ok": false})
	c2.node.event("punch_result", obj{"call_id": c2.id, "round": 1, "ok": false})
	// call 1's hard round still runs: call 2's S3 waits (its punch_requests answered meanwhile) until call 1's round
	// ends, 3.5 s from now; then it comes (a read that times out ends a test connection: the end is sent meanwhile)
	t1 := time.Now().Add(3500 * time.Millisecond)
	done := make(chan bool)
	go func() {
		time.Sleep(time.Until(t1))
		cl.event("punch_result", obj{"call_id": c1.id, "round": 2, "ok": true, "elapsed_ms": 500, "path": obj{"peer": "127.0.0.1:5000"}})
		c1.node.event("punch_result", obj{"call_id": c1.id, "round": 2, "ok": true, "elapsed_ms": 500, "path": obj{"peer": "127.0.0.1:4000"}})
		close(done)
	}()
	b2 := fullOf(t, c2.node.await("punch_start", 9*time.Second, eim, cb))
	<-done
	if time.Now().Before(t1) || time.Since(t1) > 3*time.Second {
		t.Errorf("call 2's round %v after call 1's end", time.Since(t1))
	}
	if b2.Round != 2 || b2.Strategy != "S3" || b2.Side != "easy" {
		t.Fatalf("call 2's S3: %+v", b2)
	}
	// the caller lets it go (its node holds another punch): the callee stops, the round comes again, not counted
	cl.event("punch_result", obj{"call_id": c2.id, "round": 2, "ok": false, "busy": true, "ends_in_ms": 300})
	st := fullOf(t, c2.node.await("punch_info", 3*time.Second, eim, cb))
	if !st.Stop || st.Round != 2 {
		t.Fatalf("punch_info stop: %+v", st)
	}
	if b3 := fullOf(t, c2.node.await("punch_start", 6*time.Second, eim, cb)); b3.Round != 3 || b3.Strategy != "S3" {
		t.Fatalf("after busy: %+v", b3)
	}
	r := c2.record()
	p.s.mu.Lock()
	k := p.s.calls[c2.id]
	p.s.mu.Unlock()
	k.mu.Lock()
	counted := k.pu.sched.Counted
	k.mu.Unlock()
	if r.Rounds[1].R != "busy" || counted != 1 { // (the host4 round counts; busy not)
		t.Errorf("busy: %+v, counted %d", r.Rounds, counted)
	}
}

// the brute-force switch: the platform's setting, then an account's
func TestPunchRoundsBruteOff(t *testing.T) {
	eim := obj{"udp": true, "map": "EIM", "alloc": "PRESERVE", "filter": "APDF", "pub_ip": "127.0.0.1"}
	rnd := obj{"udp": true, "map": "APDM", "alloc": "RANDOM", "filter": "APDF", "pub_ip": "127.0.0.1"}
	pp := punchCall(t, true, eim, rnd, []cand{{"srflx", "127.0.0.1:4000"}}, []cand{{"srflx", "127.0.0.1:5000"}})
	pp.p.s.store.Do(func(st *State) bool { st.Settings.BruteOff = true; return true })
	a, b := pp.pastHost4(t)
	if a.Skip != "no_strategy" || b.Skip != "no_strategy" || a.Round != 2 {
		t.Fatalf("brute force off: %+v / %+v", a, b)
	}
	if r := pp.record(); r.Punch != "brute_off" || r.Rounds[1].S != "skip:no_strategy" {
		t.Fatalf("record: %+v", r)
	}
	// on again, an account's off: the callee's owner
	pp.p.s.store.Do(func(st *State) bool {
		st.Settings.BruteOff = false
		st.Accounts["acct1"] = &AccountRec{ID: "acct1", Login: "o@example.com", BruteOff: true}
		for _, n := range st.Nodes {
			n.Owner = "acct1"
		}
		return true
	})
	pp.p.s.mu.Lock()
	k := pp.p.s.calls[pp.id]
	pp.p.s.mu.Unlock()
	if nb := pp.p.s.noBrute(k); nb != [2]bool{false, true} {
		t.Errorf("the owner's switch: %v", nb)
	}
	pp.p.s.store.Do(func(st *State) bool { st.Accounts["acct1"].BruteOff = false; return true })
	if nb := pp.p.s.noBrute(k); nb != [2]bool{} {
		t.Errorf("on: %v", nb)
	}
}
