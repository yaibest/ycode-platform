package server

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"ycode-platform/internal/npf"
)

// ---- the scheduler: one case per row of nat-traversal.md 9's table ----

func TestPunchSchedule(t *testing.T) {
	run := schedule{Running: true}
	wait := func(n int) schedule { return schedule{Backoff: n} }
	cases := []struct {
		name   string
		st     schedule
		ev     schedEvent
		act    action
		stop   string
		check  func(schedule) bool
		reason string
	}{
		{name: "accept: at once", st: schedule{}, ev: schedEvent{Kind: evAccept}, act: action{Start: true}},
		{name: "round failed, same plan: backoff 10 s", st: run, ev: schedEvent{Kind: evRoundFailed},
			act: action{Start: true, Wait: 10 * time.Second}, check: func(s schedule) bool { return s.Counted == 1 && !s.Running }},
		{name: "round failed, the backoff's fourth: 2 min", st: schedule{Running: true, Backoff: 3}, ev: schedEvent{Kind: evRoundFailed},
			act: action{Start: true, Wait: 2 * time.Minute}},
		{name: "round failed, past the steps: every 3 min", st: schedule{Running: true, Backoff: 9}, ev: schedEvent{Kind: evRoundFailed},
			act: action{Start: true, Wait: 3 * time.Minute}},
		{name: "round failed, the plan changed: at once", st: run, ev: schedEvent{Kind: evRoundFailed, PlanChanged: true},
			act: action{Start: true}, check: func(s schedule) bool { return s.Backoff == 0 && s.Counted == 1 }},
		{name: "round failed, S2B: at once", st: run, ev: schedEvent{Kind: evRoundFailed, S2B: true}, act: action{Start: true}},
		{name: "early failure, the plan changed: replaces the round now", st: run, ev: schedEvent{Kind: evEarly, PlanChanged: true},
			act: action{Start: true}, check: func(s schedule) bool { return s.Counted == 1 }},
		{name: "early failure, the same plan: the round goes on", st: run, ev: schedEvent{Kind: evEarly},
			check: func(s schedule) bool { return s.Running && s.Counted == 0 }},
		{name: "new srflx while a round runs: merged", st: run, ev: schedEvent{Kind: evNewSrflx}, act: action{Merge: true}},
		{name: "new srflx in the backoff: at once", st: wait(2), ev: schedEvent{Kind: evNewSrflx}, act: action{Start: true}},
		{name: "the caller's hard side busy here: 2 s, not counted", st: schedule{}, ev: schedEvent{Kind: evCallerBusy},
			act: action{Start: true, Wait: 2 * time.Second}, check: func(s schedule) bool { return s.Counted == 0 && s.Uncounted == 1 }},
		{name: "busy: min(ends_in, 2 s), hard from now", st: run, ev: schedEvent{Kind: evBusy, EndsIn: 700 * time.Millisecond},
			act: action{Start: true, Wait: 700 * time.Millisecond}, check: func(s schedule) bool { return s.Hard && s.Uncounted == 1 && s.Counted == 0 }},
		{name: "busy with pressure: 2 s (the gap is the caller's: checked at the planning)", st: run,
			ev: schedEvent{Kind: evBusy, EndsIn: 9 * time.Second, Pressure: true}, act: action{Start: true, Wait: 2 * time.Second}},
		{name: "the caller's other round ends in 700 ms: then", st: schedule{}, ev: schedEvent{Kind: evCallerBusy, EndsIn: 700 * time.Millisecond},
			act: action{Start: true, Wait: 700 * time.Millisecond}},
		{name: "the caller in its pressure gap, 12 s left: 12 s, not counted", st: schedule{},
			ev: schedEvent{Kind: evCallerBusy, EndsIn: 12 * time.Second, Pressure: true}, act: action{Start: true, Wait: 12 * time.Second},
			check: func(s schedule) bool { return s.Counted == 0 && s.Uncounted == 1 }},
		{name: "tests' backoff (test_backoff_ms)", st: schedule{Running: true, Backoff: 2, TestBackoff: time.Second},
			ev: schedEvent{Kind: evRoundFailed}, act: action{Start: true, Wait: time.Second}},
		{name: "no candidates yet: 2 s, not counted", st: schedule{}, ev: schedEvent{Kind: evNoCands},
			act: action{Start: true, Wait: 2 * time.Second}, check: func(s schedule) bool { return s.Uncounted == 1 }},
		{name: "the candidates come in those 2 s: at once, that once", st: schedule{NoCands: true, Uncounted: 1}, ev: schedEvent{Kind: evCands},
			act: action{Start: true}, check: func(s schedule) bool { return !s.NoCands && s.Uncounted == 1 }},
		{name: "a profile in the backoff: no round for it", st: wait(2), ev: schedEvent{Kind: evCands}},
		{name: "a profile while a round runs: nothing", st: schedule{Running: true, NoCands: true}, ev: schedEvent{Kind: evCands}},
		{name: "the candidates of one, the other silent: nothing", st: schedule{NoCands: true, Silent: [2]bool{false, true}},
			ev: schedEvent{Kind: evCands}, check: func(s schedule) bool { return s.NoCands }},
		{name: "a round sent: waits for no candidates", st: schedule{NoCands: true}, ev: schedEvent{Kind: evStarted},
			check: func(s schedule) bool { return s.Running && !s.NoCands }},
		{name: "punched: no more rounds", st: run, ev: schedEvent{Kind: evPunched}, stop: stopP2P},
		{name: "path_lost after punched: at once, backoff from the start", st: schedule{Stop: stopP2P, Backoff: 3},
			ev: schedEvent{Kind: evPathLost}, act: action{Start: true}, check: func(s schedule) bool { return s.Backoff == 0 }},
		{name: "network: backoff from the start, at once", st: wait(4), ev: schedEvent{Kind: evNetwork}, act: action{Start: true},
			check: func(s schedule) bool { return s.Backoff == 0 }},
		{name: "network while a round runs: no new one", st: schedule{Running: true, Backoff: 2}, ev: schedEvent{Kind: evNetwork},
			check: func(s schedule) bool { return s.Backoff == 0 }},
		{name: "network after no_strategy: planned again", st: schedule{Stop: stopNoStrategy}, ev: schedEvent{Kind: evNetwork},
			act: action{Start: true}},
		{name: "network after deferred: planned again", st: schedule{Stop: stopDeferred}, ev: schedEvent{Kind: evNetwork},
			act: action{Start: true}},
		{name: "no strategy: stops", st: schedule{}, ev: schedEvent{Kind: evNoStrategy}, stop: stopNoStrategy},
		{name: "deferred (a strategy without an executor): stops", st: schedule{}, ev: schedEvent{Kind: evDeferred}, stop: stopDeferred},
		{name: "moved to the WS relay: stops", st: wait(1), ev: schedEvent{Kind: evWS}, stop: stopWS},
		{name: "new srflx on the WS relay: nothing", st: schedule{Stop: stopWS}, ev: schedEvent{Kind: evNewSrflx}, stop: stopWS},
		{name: "udp_back: at once", st: schedule{Stop: stopWS}, ev: schedEvent{Kind: evUDPBack}, act: action{Start: true}},
		{name: "udp_back after a direct path: at once too", st: schedule{Stop: stopP2P}, ev: schedEvent{Kind: evUDPBack}, act: action{Start: true}},
		{name: "peer_silent: no more rounds", st: wait(1), ev: schedEvent{Kind: evPeerSilent, Side: 1},
			check: func(s schedule) bool { return s.Silent[1] }},
		{name: "a failure while silent: not counted, no backoff", st: schedule{Running: true, Silent: [2]bool{true, false}, Backoff: 1},
			ev: schedEvent{Kind: evRoundFailed}, check: func(s schedule) bool { return s.Counted == 0 && s.Uncounted == 1 && s.Backoff == 1 }},
		{name: "new srflx while silent: nothing", st: schedule{Silent: [2]bool{false, true}}, ev: schedEvent{Kind: evNewSrflx}},
		{name: "peer_back: backoff from the start, at once", st: schedule{Silent: [2]bool{true, false}, Backoff: 3},
			ev: schedEvent{Kind: evPeerBack, Side: 0}, act: action{Start: true}, check: func(s schedule) bool { return s.Backoff == 0 }},
		{name: "peer_back of one, the other still silent: nothing", st: schedule{Silent: [2]bool{true, true}},
			ev: schedEvent{Kind: evPeerBack, Side: 0}, check: func(s schedule) bool { return s.Silent[1] && !s.Silent[0] }},
		{name: "the tenth failed round: stops for good", st: schedule{Running: true, Counted: 9}, ev: schedEvent{Kind: evRoundFailed},
			stop: stopRounds},
		{name: "the fifteenth uncounted: stops for good", st: schedule{Uncounted: 14}, ev: schedEvent{Kind: evNoCands}, stop: stopRounds},
		{name: "after the rounds: a network change does not start again", st: schedule{Stop: stopRounds}, ev: schedEvent{Kind: evNetwork},
			stop: stopRounds},
		{name: "secure: never", st: schedule{Stop: stopSecure}, ev: schedEvent{Kind: evAccept}, stop: stopSecure},
	}
	for _, c := range cases {
		st, act := c.st.next(c.ev)
		if act != c.act {
			t.Errorf("%s: action %+v, want %+v", c.name, act, c.act)
		}
		if st.Stop != c.stop {
			t.Errorf("%s: stop %q, want %q", c.name, st.Stop, c.stop)
		}
		if c.check != nil && !c.check(st) {
			t.Errorf("%s: schedule %+v", c.name, st)
		}
	}
}

// ten rounds that fail with the same plan: 10, 30, 60, 120, then 180 s apart, then no more
func TestPunchScheduleBackoffRun(t *testing.T) {
	st := schedule{}
	var waits []time.Duration
	for i := 0; i < 12; i++ {
		st, _ = st.next(schedEvent{Kind: evStarted})
		var a action
		st, a = st.next(schedEvent{Kind: evRoundFailed})
		if !a.Start {
			break
		}
		waits = append(waits, a.Wait)
	}
	want := []time.Duration{10, 30, 60, 120, 180, 180, 180, 180, 180}
	if len(waits) != len(want) || st.Stop != stopRounds {
		t.Fatalf("waits %v, stop %q", waits, st.Stop)
	}
	for i := range want {
		if waits[i] != want[i]*time.Second {
			t.Fatalf("waits %v", waits)
		}
	}
}

// ---- the planner: one case per cell of 7.1 ----

func side(m, alloc, filter string) *planSide {
	return &planSide{Nat: natProfile{UDP: true, Map: m, Alloc: alloc, Filter: filter}, PubOK: true, Cands: 1}
}

func TestPunchPlanTable(t *testing.T) {
	open := func() *planSide { s := side("EIM", "PRESERVE", "EIF"); s.Nat.Open = true; return s }
	mapped := func() *planSide { s := side("APDM", "RANDOM", "APDF"); s.Mapped = true; return s }
	eim := func(f string) *planSide { return side("EIM", "RANDOM", f) }
	seq := func(f string) *planSide { s := side("APDM", "SEQUENTIAL", f); s.Nat.Delta = 1; return s }
	blk := func(f string) *planSide { return side("ADM", "BLOCK", f) }
	rnd := func(f string) *planSide { return side("APDM", "RANDOM", f) }
	unk := func(f string) *planSide { return side("UNKNOWN", "PRESERVE", f) }
	blkN := func(f string, n int) *planSide {
		s := side("APDM", "BLOCK", f)
		s.Nat.Block = []int{20000, 20000 + n - 1}
		return s
	}
	cases := []struct {
		name     string
		a, b     *planSide
		strategy string // S1 (S0)
		spray    string // a spraying strategy (S2, S3, S4, S2B)
		skip     string
		easy     int // the easy side (S2 / S3 / S4's sprayer), -1 none
		byFilter bool
	}{
		// the open / mapped row: direct (S1's executor), the other side active
		{"open x open", open(), open(), "S1", "", "", -1, false},
		{"open x eim", open(), eim("APDF"), "S1", "", "", -1, false},
		{"open x seq", open(), seq("APDF"), "S1", "", "", -1, false},
		{"mapped x block", mapped(), blk("APDF"), "S1", "", "", -1, false},
		{"random x open (lower triangle)", rnd("APDF"), open(), "S1", "", "", -1, false},
		// EIM row
		{"eim x eim", eim("APDF"), eim("APDF"), "S1", "", "", -1, false},
		{"eim(APDF) x seq: S2", eim("APDF"), seq("APDF"), "", "S2", "", 0, false},
		{"eim(APDF) x block: S3", eim("APDF"), blk("APDF"), "", "S3", "", 0, false},
		{"eim(APDF) x random: S3", eim("APDF"), rnd("APDF"), "", "S3", "", 0, false},
		{"random x eim(APDF): S3, b easy", rnd("APDF"), eim("APDF"), "", "S3", "", 1, false},
		// S1 by filtering
		{"eim(EIF) x seq: S1 by filter", eim("EIF"), seq("APDF"), "S1", "", "", -1, true},
		{"eim(ADF) x random: S1 by filter", eim("ADF"), rnd("APDF"), "S1", "", "", -1, true},
		{"eim(ADF) x block: S1 by filter", eim("ADF"), blk("APDF"), "S1", "", "", -1, true},
		// both hard
		{"seq x seq (APDF): S2B", seq("APDF"), seq("APDF"), "", "S2B", "", -1, false},
		{"seq(ADF) x seq: S4", seq("ADF"), seq("APDF"), "", "S4", "", 1, false},
		{"seq x block (APDF): relay", seq("APDF"), blk("APDF"), "", "", "no_strategy", -1, false},
		{"seq x random (APDF): relay", seq("APDF"), rnd("APDF"), "", "", "no_strategy", -1, false},
		{"block x block (APDF): relay", blk("APDF"), blk("APDF"), "", "", "no_strategy", -1, false},
		{"block(ADF) x random: S4", blk("ADF"), rnd("APDF"), "", "S4", "", 1, false},
		{"block x random (APDF): relay", blk("APDF"), rnd("APDF"), "", "", "no_strategy", -1, false},
		{"random x random (APDF): relay", rnd("APDF"), rnd("APDF"), "", "", "no_strategy", -1, false},
		{"random x random(ADF): S4, a sprays", rnd("APDF"), rnd("ADF"), "", "S4", "", 0, false},
		{"random(EIF) x random: S1 by filter", rnd("EIF"), rnd("APDF"), "S1", "", "", -1, true},
		{"random x random, filter unknown: S1", rnd("UNKNOWN"), rnd("APDF"), "S1", "", "", -1, false},
		// UNKNOWN mapping counts as hard (ADM/APDM random)
		{"unknown x unknown (ADF): S4, the callee receives", unk("ADF"), unk("ADF"), "", "S4", "", 0, false},
		// S4 with both able to receive: the smaller port block receives (7.5)
		{"block(ADF, 512) x block(ADF, 2048): a receives", blkN("ADF", 512), blkN("ADF", 2048), "", "S4", "", 1, false},
		{"block(ADF, 2048) x block(ADF, 512): b receives", blkN("ADF", 2048), blkN("ADF", 512), "", "S4", "", 0, false},
		{"random(ADF) x block(ADF): the block receives", rnd("ADF"), blkN("ADF", 512), "", "S4", "", 0, false},
		{"seq(ADF) x random(ADF): the callee receives", seq("ADF"), rnd("ADF"), "", "S4", "", 0, false},
		{"unknown x unknown (APDF): relay", unk("APDF"), unk("APDF"), "", "", "no_strategy", -1, false},
		{"eim(APDF) x unknown: S3", eim("APDF"), unk("APDF"), "", "S3", "", 0, false},
	}
	for _, c := range cases {
		p := planRound(c.a, c.b, false, planHistory{})
		if p.Strategy != c.strategy+c.spray || p.Deferred != "" || p.Skip != c.skip || p.ByFilter != c.byFilter ||
			(c.spray != "" && c.spray != "S2B" && p.Easy != c.easy) {
			t.Errorf("%s: %+v", c.name, p)
		}
		// every cell runs (no deferred strategy left)
		if p.Strategy != "" && !punchExecutes(p.Strategy) {
			t.Errorf("%s: %s not executed", c.name, p.Strategy)
		}
	}
}

func TestPunchPlanRules(t *testing.T) {
	// S1 by filtering failed: the table's own strategy
	p := planRound(side("EIM", "RANDOM", "ADF"), side("APDM", "RANDOM", "APDF"), false, planHistory{FilterS1Failed: true})
	if p.Strategy != "S3" || p.Easy != 0 {
		t.Errorf("after S1 by filter failed: %+v", p)
	}
	// ADF easy side with ip_varies on the hard side: not by filter
	h := side("APDM", "RANDOM", "APDF")
	h.Nat.IPVaries = true
	if p := planRound(side("EIM", "RANDOM", "ADF"), h, false, planHistory{}); p.ByFilter || p.Strategy != "S3" {
		t.Errorf("ADF x ip_varies: %+v", p)
	}
	// a busy round: the caller's later rounds count as hard
	a := side("EIM", "RANDOM", "APDF")
	a.HardAfter = true
	if p := planRound(a, side("EIM", "RANDOM", "APDF"), false, planHistory{}); p.Strategy != "S3" || p.Easy != 1 {
		t.Errorf("hard after busy: %+v", p)
	}
	// S0: both have host6, IPv4 deferred: an IPv6 round
	a, b := side("APDM", "RANDOM", "APDF"), side("APDM", "RANDOM", "APDF")
	a.Host6, b.Host6 = true, true
	if p := planRound(a, b, false, planHistory{}); p.Strategy != "S0" || !p.IPv6 || p.Skip != "" {
		t.Errorf("S0 over no_strategy: %+v", p)
	}
	a2, b2 := side("EIM", "RANDOM", "APDF"), side("EIM", "RANDOM", "APDF")
	a2.Host6, b2.Host6 = true, true
	if p := planRound(a2, b2, false, planHistory{}); p.Strategy != "S1" || !p.IPv6 {
		t.Errorf("S0 with S1: %+v", p)
	}
	if p := planRound(a2, side("EIM", "RANDOM", "APDF"), false, planHistory{}); p.IPv6 {
		t.Errorf("one side's host6: no S0 %+v", p)
	}
	// the same public IP: host4 first (an S1 round), even where the table skips; once failed, the table's strategy
	if p := planRound(side("APDM", "RANDOM", "ADF"), side("APDM", "RANDOM", "APDF"), true, planHistory{}); p.Strategy != "S1" || !p.Host4 {
		t.Errorf("same IP: %+v", p)
	}
	if p := planRound(side("APDM", "RANDOM", "APDF"), side("APDM", "RANDOM", "APDF"), true, planHistory{}); p.Strategy != "S1" || !p.Host4 || p.Skip != "" {
		t.Errorf("same IP, the table skips: %+v", p)
	}
	if p := planRound(side("APDM", "RANDOM", "ADF"), side("APDM", "RANDOM", "APDF"), true, planHistory{Host4Failed: true}); p.Strategy != "S4" || p.Host4 {
		t.Errorf("same IP after host4 failed: %+v", p)
	}
	if p := planRound(side("EIM", "RANDOM", "APDF"), side("EIM", "RANDOM", "APDF"), true, planHistory{}); p.Strategy != "S1" || !p.Host4 {
		t.Errorf("same IP, S1: %+v", p)
	}
	// unverified pub_ip and a spraying strategy: S1 only
	u := side("APDM", "RANDOM", "APDF")
	u.PubOK = false
	if p := planRound(side("EIM", "RANDOM", "APDF"), u, false, planHistory{}); p.Strategy != "S1" || !p.Unverify {
		t.Errorf("unverified: %+v", p)
	}
	// lead: start_at for S1
	l := side("EIM", "RANDOM", "APDF")
	l.Nat.Lead = true
	if p := planRound(l, side("EIM", "RANDOM", "APDF"), false, planHistory{}); !p.Lead {
		t.Errorf("lead: %+v", p)
	}
	// the plan's key: S1 by filter and the table's strategy differ
	k1 := planRound(side("EIM", "RANDOM", "ADF"), side("APDM", "RANDOM", "APDF"), false, planHistory{}).key()
	k2 := planRound(side("EIM", "RANDOM", "ADF"), side("APDM", "RANDOM", "APDF"), false, planHistory{FilterS1Failed: true}).key()
	if k1 == k2 {
		t.Errorf("keys equal: %q", k1)
	}
}

func TestParseNat(t *testing.T) {
	p := parseNat(json.RawMessage(`{"udp":true,"map":"eim","alloc":"BLOCK","block":[1,2],"filter":"","pub_ip":"1.2.3.4","lead":true}`))
	if p.Map != "EIM" || p.Filter != "UNKNOWN" || len(p.Block) != 2 || !p.Lead || !p.UDP {
		t.Errorf("%+v", p)
	}
	if p := parseNat(json.RawMessage(`{"map":"EIM"}`)); !p.UDP {
		t.Errorf("udp absent: %+v", p)
	}
	if p := parseNat(json.RawMessage(`{"udp":false}`)); p.UDP || p.Map != "UNKNOWN" {
		t.Errorf("udp false: %+v", p)
	}
	if p := parseNat(json.RawMessage(`[1]`)); !p.UDP || p.Map != "UNKNOWN" {
		t.Errorf("broken: %+v", p)
	}
	if p := parseNat(json.RawMessage(`{"secure":true,"udp":true}`)); !p.Secure {
		t.Errorf("secure: %+v", p)
	}
}

// ---- the candidate checks (security.md 11.1) ----

func ips(s ...string) []net.IP {
	var out []net.IP
	for _, x := range s {
		out = append(out, net.ParseIP(x))
	}
	return out
}

func TestCandEntry(t *testing.T) {
	raw := json.RawMessage(`[
		{"t":"srflx","a":"198.51.100.7:4000"},
		{"t":"host4","a":"192.168.1.2:4000"},
		{"t":"host6","a":"[2408::1]:4000"},
		{"t":"host4","a":"127.0.0.1:4000"},
		{"t":"host4","a":"0.1.2.3:4000"},
		{"t":"host4","a":"169.254.1.1:4000"},
		{"t":"host4","a":"224.0.0.1:4000"},
		{"t":"host4","a":"240.0.0.1:4000"},
		{"t":"host4","a":"255.255.255.255:4000"},
		{"t":"host6","a":"[fe80::1]:4000"},
		{"t":"host6","a":"[::1]:4000"},
		{"t":"host6","a":"[fc00::1]:4000"},
		{"t":"host4","a":"10.0.0.1:0"},
		{"t":"host4","a":"10.0.0.1:70000"},
		{"t":"bogus","a":"10.0.0.1:1"},
		{"t":"host6","a":"10.0.0.2:1"},
		{"t":"host4","a":"nonsense"},
		{"t":"srflx","a":"198.51.100.7:4000"},
		{"t":"pred","a":"198.51.100.7:4002"},
		{"t":"mapped","a":"203.0.113.9:5000"}]`)
	got := parseCands(raw, false)
	want := []string{"198.51.100.7:4000", "192.168.1.2:4000", "[2408::1]:4000", "198.51.100.7:4002", "203.0.113.9:5000"}
	if len(got) != len(want) {
		t.Fatalf("entry: %v", got)
	}
	for i := range want {
		if got[i].A != want[i] {
			t.Fatalf("entry: %v", got)
		}
	}
	// tests: loopback kept
	if got := parseCands(json.RawMessage(`[{"t":"host4","a":"127.0.0.1:4000"},{"t":"host6","a":"[::1]:4"}]`), true); len(got) != 2 {
		t.Errorf("one host: %v", got)
	}
	// at most 16
	var many []cand
	for i := 1; i <= 20; i++ {
		many = append(many, cand{"host4", "10.0.0." + itoa(i) + ":1"})
	}
	b, _ := json.Marshal(many)
	if got := parseCands(b, false); len(got) != candsMax {
		t.Errorf("max: %d", len(got))
	}
}

func TestCandForward(t *testing.T) {
	cs := []cand{
		{"srflx", "198.51.100.7:4000"}, // seen (its R)
		{"host4", "192.168.1.2:4000"},  // private: only on the same LAN
		{"host4", "100.64.0.9:4000"},   // CGNAT: the same
		{"host6", "[2408::1]:4000"},    // global IPv6: passed
		{"srflx", "203.0.113.50:4000"}, // public, not seen: never
		{"mapped", "198.51.100.7:5000"},
		{"host4", "38.22.92.78:4000"}, // the platform's own
	}
	plat := ips("38.22.92.78")
	own := &addrView{Seen: ips("198.51.100.7")}
	other := &addrView{Seen: ips("203.0.113.1")}
	got := forwardCands(cs, own, other, plat)
	want := map[string]bool{"198.51.100.7:4000": true, "[2408::1]:4000": true, "198.51.100.7:5000": true}
	if len(got) != len(want) {
		t.Fatalf("other LAN: %v", got)
	}
	for _, c := range got {
		if !want[c.A] {
			t.Fatalf("other LAN: %v", got)
		}
	}
	// the same LAN (a seen IP shared): private and CGNAT too
	lan := &addrView{Seen: ips("203.0.113.1", "198.51.100.7")}
	if got := forwardCands(cs, own, lan, plat); len(got) != 5 {
		t.Errorf("same LAN: %v", got)
	}
	// the platform's own IP when it is the side's seen one (a client on the server): passed
	host := &addrView{Seen: ips("38.22.92.78")}
	if got := forwardCands([]cand{{"host4", "38.22.92.78:4000"}}, host, other, plat); len(got) != 1 {
		t.Errorf("own platform IP: %v", got)
	}
	// loopback seen proves nothing without the test switch; with it, a LAN
	lo := &addrView{Seen: ips("127.0.0.1")}
	if sameLAN(lo, &addrView{Seen: ips("127.0.0.1")}) {
		t.Errorf("loopback counted as one LAN")
	}
	if got := forwardCands([]cand{{"host4", "192.168.1.2:1"}}, lo, &addrView{Seen: ips("127.0.0.1")}, nil); len(got) != 0 {
		t.Errorf("loopback LAN: %v", got)
	}
	lo1 := &addrView{Seen: ips("127.0.0.1"), OneHost: true}
	got = forwardCands([]cand{{"srflx", "127.0.0.1:4000"}, {"host4", "192.168.1.2:1"}, {"srflx", "198.51.100.9:2"}},
		lo1, &addrView{Seen: ips("127.0.0.1"), OneHost: true}, ips("127.0.0.1"))
	if len(got) != 3 {
		t.Errorf("one host: %v", got)
	}
}

func TestWithR(t *testing.T) {
	r := &net.UDPAddr{IP: net.ParseIP("198.51.100.7"), Port: 36485}
	cs := []cand{{"host4", "192.168.1.2:4000"}, {"srflx", "198.51.100.1:4000"}}
	got, pub := withR(cs, natProfile{Map: "EIM"}, r)
	if srflxOf(got) != "198.51.100.7:36485" || pub != "198.51.100.7" || len(got) != 2 {
		t.Errorf("EIM: %v %s", got, pub)
	}
	got, pub = withR(cs[:1], natProfile{Map: "EIM"}, r)
	if srflxOf(got) != "198.51.100.7:36485" || len(got) != 2 {
		t.Errorf("EIM, none reported: %v %s", got, pub)
	}
	got, pub = withR(cs, natProfile{Map: "APDM"}, r)
	if srflxOf(got) != "198.51.100.7:4000" || pub != "198.51.100.7" {
		t.Errorf("APDM: %v %s", got, pub)
	}
	got, pub = withR(cs, natProfile{Map: "APDM", IPVaries: true, PubIP: "1.1.1.1"}, r)
	if srflxOf(got) != "198.51.100.1:4000" || pub != "1.1.1.1" {
		t.Errorf("ip_varies: %v %s", got, pub)
	}
	if got, pub = withR(cs, natProfile{Map: "EIM", PubIP: "1.1.1.1"}, nil); pub != "1.1.1.1" || len(got) != 2 {
		t.Errorf("no R: %v %s", got, pub)
	}
}

// ---- the rounds over the signaling (a client calls a node; both played here) ----

func (c *tclient) answer(m *Msg, data any) {
	d, _ := json.Marshal(data)
	b, _ := json.Marshal(Msg{V: 1, Type: m.Type, ReplyTo: m.ID, Status: "ok", Data: d})
	ct, _ := c.tx.Encrypt(nil, b)
	c.ws.WriteMessage(websocket.BinaryMessage, ct)
}

// await: the next message of type typ within d, answering punch_request with nat and cand on the way
func (c *tclient) await(typ string, d time.Duration, nat, cands any) *Msg {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		m := c.nextWithin(time.Until(end))
		if m == nil {
			return nil
		}
		if m.Type == "punch_request" && typ != "punch_request" {
			c.answer(m, obj{"nat": nat, "cand": cands})
			continue
		}
		if m.Type == typ && m.ReplyTo == "" {
			return m
		}
	}
	return nil
}

type punchPair struct {
	p          *testPlat
	node, cl   *tclient
	id         string
	natA, natB obj
	candA      []cand
	candB      []cand
}

// punchCall: a call from a client to a node with these profiles and candidates, accepted (ik)
func punchCall(t *testing.T, oneHost bool, natA, natB obj, candA, candB []cand) *punchPair {
	p := newPlat(t, func(c *Config) { c.TestOneHost = oneHost })
	pp := &punchPair{p: p, natA: natA, natB: natB, candA: candA, candB: candB}
	pp.node = p.dial(npf.NewIdentity())
	num := dataOf(p.enroll(pp.node, enrollOpts{serial: "s", hw: []string{"m"}}))["number"].(string)
	p.login(pp.node, num, nil)
	pp.cl = p.dial(npf.NewIdentity())
	pp.cl.reply(pp.cl.req("login", obj{"role": "client"}), nil)
	cid := make([]byte, 16)
	npf.Random(cid)
	pp.id = npf.B64(cid)
	if r := pp.cl.reply(pp.cl.req("call", obj{"call_id": pp.id, "callee": num, "auth": "ik", "hs": npf.B64([]byte{1}),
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

func (pp *punchPair) record() CallRecord {
	pp.p.s.mu.Lock()
	k := pp.p.s.calls[pp.id]
	pp.p.s.mu.Unlock()
	k.mu.Lock()
	defer k.mu.Unlock()
	r := k.rec
	r.Rounds = append([]RoundRecord{}, k.rec.Rounds...)
	return r
}

type startData struct {
	Round    int    `json:"round"`
	PunchID  string `json:"punch_id"`
	PunchKey string `json:"punch_key"`
	Strategy string `json:"strategy"`
	Side     string `json:"side"`
	Skip     string `json:"skip"`
	StartAt  *int64 `json:"start_at"`
	Timeout  int    `json:"timeout_ms"`
	Peer     struct {
		Cand  []cand `json:"cand"`
		PubIP string `json:"pub_ip"`
	} `json:"peer"`
}

func startOf(t *testing.T, m *Msg) startData {
	if m == nil {
		t.Fatal("no punch_start")
	}
	var d startData
	json.Unmarshal(m.Data, &d)
	return d
}

func TestPunchRoundsS1(t *testing.T) {
	eim := obj{"udp": true, "map": "EIM", "alloc": "PRESERVE", "filter": "APDF", "pub_ip": "198.51.100.1"}
	eimB := obj{"udp": true, "map": "EIM", "alloc": "PRESERVE", "filter": "APDF", "pub_ip": "198.51.100.2", "lead": true}
	pp := punchCall(t, true, eim, eimB,
		[]cand{{"srflx", "198.51.100.1:4000"}, {"host4", "10.1.1.1:4000"}, {"host4", "169.254.3.3:4000"}},
		[]cand{{"srflx", "198.51.100.2:5000"}, {"host4", "10.2.2.2:5000"}})
	acc := pp.cl.await("call_accepted", 3*time.Second, nil, nil)
	if acc == nil {
		t.Fatal("no call_accepted")
	}
	var ad struct {
		Cand []cand `json:"cand"`
	}
	json.Unmarshal(acc.Data, &ad)
	// test_one_host: both seen at 127.0.0.1 are one LAN (host4 goes), public candidates need not be seen
	if len(ad.Cand) != 2 || ad.Cand[0].A != "198.51.100.2:5000" || ad.Cand[1].A != "10.2.2.2:5000" {
		t.Fatalf("call_accepted cand: %+v", ad.Cand)
	}
	a := startOf(t, pp.cl.await("punch_start", 3*time.Second, nil, nil))
	b := startOf(t, pp.node.await("punch_start", 3*time.Second, nil, nil))
	if a.Round != 1 || a.Strategy != "S1" || a.Side != "easy" || a.PunchKey != b.PunchKey || a.PunchID != b.PunchID ||
		len(a.PunchKey) != 43 || len(a.PunchID) != 11 || a.Timeout != 8000 {
		t.Fatalf("punch_start: %+v / %+v", a, b)
	}
	if a.StartAt == nil || b.StartAt == nil { // the callee has lead: S1 starts at start_at
		t.Fatalf("lead: no start_at: %+v", a)
	}
	// (the link-local one dropped at the entry)
	if len(b.Peer.Cand) != 2 || b.Peer.Cand[0].A != "198.51.100.1:4000" || len(a.Peer.Cand) != 2 {
		t.Fatalf("peer.cand: %+v / %+v", a.Peer.Cand, b.Peer.Cand)
	}
	if a.Peer.PubIP != "" { // not a seen IP (no proof, no R): not given
		t.Fatalf("peer.pub_ip unverified given: %q", a.Peer.PubIP)
	}
	// an early failure with the same plan next: nothing; then the caller's ok
	pp.cl.event("punch_result", obj{"call_id": pp.id, "round": 1, "ok": false, "early": true})
	pp.node.event("punch_result", obj{"call_id": pp.id, "round": 1, "ok": true, "elapsed_ms": 240,
		"path": obj{"local": "10.2.2.2:5000", "peer": "198.51.100.1:4000"}, "seen": []int{4000}})
	time.Sleep(200 * time.Millisecond)
	r := pp.record()
	if r.P2PAt == 0 || r.P2P != "198.51.100.1:4000" || len(r.Rounds) != 1 || r.Rounds[0].R != "ok" || r.Rounds[0].S != "S1+h" ||
		r.Punch != stopP2P {
		t.Fatalf("record: %+v", r)
	}
	// path_lost: a round at once (the callee asked first)
	pp.cl.event("punch_update", obj{"call_id": pp.id, "why": "path_lost", "nat": eim, "cand": pp.candA})
	if b2 := startOf(t, pp.node.await("punch_start", 5*time.Second, eimB, pp.candB)); b2.Round != 2 || b2.Strategy != "S1" {
		t.Fatalf("after path_lost: %+v", b2)
	}
	// punch_info: only round and port go on
	pp.node.event("punch_info", obj{"call_id": pp.id, "round": 2, "port": 20517, "cand": obj{"t": "srflx", "a": "1.2.3.4:5"}})
	m := pp.cl.await("punch_info", 3*time.Second, nil, nil)
	var pi map[string]any
	if m != nil {
		json.Unmarshal(m.Data, &pi)
	}
	if m == nil || pi["port"].(float64) != 20517 || pi["cand"] != nil {
		t.Fatalf("punch_info: %+v", pi)
	}
}

// a call made before the caller's NAT was measured (login_nat_wait 0): no candidates, the round waits 2 s for them; the
// profile brings it at once
func TestPunchProfile(t *testing.T) {
	eim := obj{"udp": true, "map": "EIM", "alloc": "PRESERVE", "filter": "APDF", "pub_ip": "198.51.100.1"}
	eimB := obj{"udp": true, "map": "EIM", "alloc": "PRESERVE", "filter": "APDF", "pub_ip": "198.51.100.2"}
	candA := []cand{{"srflx", "198.51.100.1:4000"}}
	pp := punchCall(t, true, nil, eimB, nil, []cand{{"srflx", "198.51.100.2:5000"}})
	if pp.cl.await("call_accepted", 3*time.Second, nil, nil) == nil {
		t.Fatal("no call_accepted")
	}
	if m := pp.cl.await("punch_start", 300*time.Millisecond, nil, nil); m != nil {
		t.Fatalf("a round without candidates: %s", m.Data)
	}
	at := time.Now()
	pp.cl.event("punch_update", obj{"call_id": pp.id, "why": "profile", "nat": eim, "cand": candA})
	b := startOf(t, pp.node.await("punch_start", 3*time.Second, eimB, pp.candB))
	if d := time.Since(at); d > time.Second || b.Round != 1 || b.Strategy != "S1" || len(b.Peer.Cand) != 1 || b.Peer.Cand[0].A != "198.51.100.1:4000" {
		t.Fatalf("after the profile, %v: %+v", d, b)
	}
}

// both APDF, random ports, not one LAN (loopback without the test switch proves none): skip no_strategy
func TestPunchRoundsNoStrategy(t *testing.T) {
	hard := obj{"udp": true, "map": "APDM", "alloc": "RANDOM", "filter": "APDF", "pub_ip": "198.51.100.9"}
	pp := punchCall(t, false, hard, hard, []cand{{"srflx", "198.51.100.9:4000"}}, []cand{{"srflx", "198.51.100.9:5000"}})
	a := startOf(t, pp.cl.await("punch_start", 3*time.Second, nil, nil))
	if a.Skip != "no_strategy" || a.Round != 1 {
		t.Fatalf("punch_start: %+v", a)
	}
	if b := startOf(t, pp.node.await("punch_start", 3*time.Second, nil, nil)); b.Skip != "no_strategy" {
		t.Fatalf("callee's punch_start: %+v", b)
	}
	if r := pp.record(); r.Punch != stopNoStrategy || len(r.Rounds) != 1 || r.Rounds[0].S != "skip:no_strategy" {
		t.Fatalf("record: %+v", r)
	}
	// a network change plans again (the same: skip again, round 2)
	pp.node.event("punch_update", obj{"call_id": pp.id, "why": "network", "nat": hard, "cand": []cand{{"srflx", "198.51.100.9:5000"}}})
	if m := pp.node.await("punch_request", 3*time.Second, nil, nil); m == nil {
		t.Fatal("no punch_request")
	} else {
		pp.node.answer(m, obj{"nat": hard, "cand": []cand{{"srflx", "198.51.100.9:5000"}}})
	}
	if a2 := startOf(t, pp.cl.await("punch_start", 3*time.Second, nil, nil)); a2.Round != 2 || a2.Skip != "no_strategy" {
		t.Fatalf("after network: %+v", a2)
	}
}
