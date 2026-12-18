package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPunchStats(t *testing.T) {
	now := int64(2_000_000_000)
	recs := []CallRecord{ // newest first, as recentCalls gives them
		{Start: now - 10, Accepted: now - 10, Rounds: []RoundRecord{{N: 1, S: "S1+h", R: "ok", Ms: 30}}, P2PAt: now - 10, P2PMs: 120, Punch: "p2p"},
		{Start: now - 20, Accepted: now - 20, Rounds: []RoundRecord{{N: 1, S: "S1", R: "early"}, {N: 2, S: "S3", R: "ok", Ms: 2700}}, P2PAt: now - 16, Punch: "path_lost"},
		{Start: now - 30, Accepted: now - 30, Rounds: []RoundRecord{{N: 1, S: "S1", R: "timeout"}}},
		{Start: now - 40, Accepted: now - 40, Punch: "deferred:S2"},
		{Start: now - 50, Accepted: now - 50, Rounds: []RoundRecord{{N: 1, S: "skip:no_strategy", R: "sent"}}, Punch: "no_strategy"},
		{Start: now - 60, Result: "rejected"},
		{Start: now - 90000, Accepted: now - 90000, Rounds: []RoundRecord{{N: 1, S: "S1", R: "ok", Ms: 9}}, P2PAt: now - 90000},
	}
	o := punchStats(recs, now-86400)
	if o.Calls != 6 || o.Accepted != 5 || o.Punched != 3 || o.Direct != 2 || o.Lost != 1 || o.Cut {
		t.Fatalf("counts: %+v", o)
	}
	if o.Timed != 1 || o.P50 != 120 || o.P95 != 120 { // (p2p_ms 120; the one without p2p_ms: not timed)
		t.Fatalf("times: %+v", o)
	}
	if o.NoPunch["deferred:S2"] != 1 || o.NoPunch["no_strategy"] != 1 || len(o.NoPunch) != 2 {
		t.Fatalf("no punch: %v", o.NoPunch)
	}
	want := []punchStrat{{S: "S1", Tried: 3, OK: 1, P50: 30}, {S: "S3", Tried: 1, OK: 1, P50: 2700}}
	if len(o.Strats) != 2 || o.Strats[0] != want[0] || o.Strats[1] != want[1] {
		t.Fatalf("strategies: %+v", o.Strats)
	}
	if o.From != now-90000 {
		t.Fatalf("from: %d", o.From)
	}
	// the records read do not reach back to the window's start: cut
	if c := punchStats(recs[:3], now-86400); !c.Cut || c.Accepted != 3 {
		t.Fatalf("cut: %+v", c)
	}
	if e := punchStats(nil, now-86400); e.Cut || e.P50 != 0 || e.Strats == nil {
		t.Fatalf("empty: %+v", e)
	}
	if pctl([]int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 95) != 10 || pctl([]int64{1, 2, 3, 4}, 50) != 2 {
		t.Fatal("pctl")
	}
}

// the console's page: the records on disk, the settings' switch, admins only
func TestPunchStatsAPI(t *testing.T) {
	p := newPlat(t, nil)
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	now := nowS()
	var b strings.Builder
	for _, r := range []CallRecord{
		{CallID: "a", Start: now - 5, Accepted: now - 5, Rounds: []RoundRecord{{N: 1, S: "S1", R: "ok", Ms: 40}}, P2PAt: now - 5, P2PMs: 60, Punch: "p2p"},
		{CallID: "b", Start: now - 3, Accepted: now - 3, Punch: "deferred:S4"},
	} {
		j, _ := json.Marshal(r)
		b.Write(append(j, '\n'))
	}
	f, err := os.OpenFile(filepath.Join(p.dir, "calls.jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(b.String())
	f.Close()
	a := p.web()
	if st, _ := a.do("GET", "/api/admin/punch", nil, nil); st == 200 {
		t.Fatal("not logged in: answered")
	}
	a.login("admin", "adminpass1")
	a.do("POST", "/api/admin/settings/punch", obj{"brute_off": true}, nil)
	st, out := a.do("GET", "/api/admin/punch?days=7", nil, nil)
	if st != 200 || out["days"] != float64(7) || out["accepted"] != float64(2) || out["direct"] != float64(1) || out["p50_ms"] != float64(60) ||
		out["brute_off"] != true || out["no_punch"].(map[string]any)["deferred:S4"] != float64(1) {
		t.Fatalf("punch: %d %v", st, out)
	}
	if _, out := a.do("GET", "/api/admin/punch?days=9", nil, nil); out["days"] != float64(1) {
		t.Fatalf("days: %v", out["days"])
	}
}
