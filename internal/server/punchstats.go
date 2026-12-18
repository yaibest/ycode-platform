package server

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The console's hole punching page (ycode platform.md PN7): GET /api/admin/punch?days=1|7|30.
//   - from the call records (calls.jsonl, its last tailMax bytes, newest first): of the calls accepted in the window,
//     how many punched (a round other than skip), how many went direct, the time from accepted to the first direct
//     path (p2p_ms; records from before it are not timed), P50 and P95; each strategy's rounds and
//     wins; why the calls that did not punch did not (the record's punch: deferred:<s>, no_udp, ws_relay...; "" none
//     recorded: a call over before its first round, or a record from before the reasons); the
//     direct paths lost later (punch path_lost). from: the oldest record read; cut: the window reached past the
//     records read (the numbers cover from..now only).
//   - the NAT profiles of the connections online now (nodes and clients): counts by mapping, allocation, filter,
//     UDP or not, and pub_ip proven.

type punchStrat struct {
	S     string `json:"s"`
	Tried int    `json:"tried"`
	OK    int    `json:"ok"`
	P50   int64  `json:"p50_ms"` // of its wins' ms (the winning side's elapsed)
}

type punchStatsOut struct {
	Days      int            `json:"days"`
	From      int64          `json:"from"`
	Cut       bool           `json:"cut"`
	Calls     int            `json:"calls"`    // started in the window
	Accepted  int            `json:"accepted"` // of them
	Punched   int            `json:"punched"`  // accepted with a round other than skip
	Direct    int            `json:"direct"`   // accepted that went direct
	Lost      int            `json:"lost"`     // direct, later lost (path_lost)
	Timed     int            `json:"timed"`    // direct with a time
	P50       int64          `json:"p50_ms"`
	P95       int64          `json:"p95_ms"`
	Strats    []punchStrat   `json:"strategies"`
	NoPunch   map[string]int `json:"no_punch"` // accepted without a round tried: the record's punch ("" none)
	Online    int            `json:"online"`   // connections online
	Profiled  int            `json:"profiled"` // of them with a profile
	UDP       int            `json:"udp"`
	Proven    int            `json:"proven"`
	ByMap     map[string]int `json:"map"`
	ByAlloc   map[string]int `json:"alloc"`
	ByFilter  map[string]int `json:"filter"`
	BruteOff  bool           `json:"brute_off"`
	Generated int64          `json:"generated"`
}

// pctl: the p-th percentile (nearest rank) of sorted v; 0 for none
func pctl(v []int64, p int) int64 {
	if len(v) == 0 {
		return 0
	}
	i := (p*len(v) + 99) / 100
	if i < 1 {
		i = 1
	}
	return v[i-1]
}

// stratKey: a round's strategy without the host4 mark ("S1+h": S1); skip rounds as "skip"
func stratKey(s string) string {
	if strings.HasPrefix(s, "skip") {
		return "skip"
	}
	if i := strings.IndexByte(s, '+'); i > 0 {
		return s[:i]
	}
	return s
}

// punchStats: the record part over recs (newest first), the calls started at since or later
func punchStats(recs []CallRecord, since int64) punchStatsOut {
	o := punchStatsOut{NoPunch: map[string]int{}, Strats: []punchStrat{}}
	var times []int64
	type acc struct {
		tried, ok int
		ms        []int64
	}
	by := map[string]*acc{}
	for _, r := range recs {
		if o.From == 0 || r.Start < o.From {
			o.From = r.Start
		}
		if r.Start < since {
			continue
		}
		o.Calls++
		if r.Accepted == 0 {
			continue
		}
		o.Accepted++
		tried := false
		for _, rd := range r.Rounds {
			k := stratKey(rd.S)
			if k == "skip" {
				continue
			}
			tried = true
			a := by[k]
			if a == nil {
				a = &acc{}
				by[k] = a
			}
			a.tried++
			if rd.R == "ok" {
				a.ok++
				a.ms = append(a.ms, int64(rd.Ms))
			}
		}
		if tried {
			o.Punched++
		} else {
			o.NoPunch[clip(r.Punch, 40)]++
		}
		if r.P2PAt == 0 {
			continue
		}
		o.Direct++
		if r.Punch == "path_lost" {
			o.Lost++
		}
		if r.P2PMs > 0 { // (records from before p2p_ms: whole seconds only, not timed)
			times = append(times, r.P2PMs)
		}
	}
	o.Cut = len(recs) > 0 && o.From > since
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	o.Timed, o.P50, o.P95 = len(times), pctl(times, 50), pctl(times, 95)
	for k, a := range by {
		sort.Slice(a.ms, func(i, j int) bool { return a.ms[i] < a.ms[j] })
		o.Strats = append(o.Strats, punchStrat{S: k, Tried: a.tried, OK: a.ok, P50: pctl(a.ms, 50)})
	}
	sort.Slice(o.Strats, func(i, j int) bool { return o.Strats[i].S < o.Strats[j].S })
	return o
}

// profiles: the online connections' NAT profiles counted into o
func (s *Server) profiles(o *punchStatsOut) {
	o.ByMap, o.ByAlloc, o.ByFilter = map[string]int{}, map[string]int{}, map[string]int{}
	var raws []json.RawMessage
	var proven []bool
	s.mu.Lock()
	for _, c := range s.nodes {
		raws, proven = append(raws, c.nat), append(proven, c.pubSeen)
	}
	for _, c := range s.clients {
		raws, proven = append(raws, c.nat), append(proven, c.pubSeen)
	}
	s.mu.Unlock()
	o.Online = len(raws)
	for i, raw := range raws {
		if len(raw) == 0 {
			continue
		}
		o.Profiled++
		p := parseNat(raw)
		if !p.UDP {
			o.ByMap["no_udp"]++
			continue
		}
		o.UDP++
		if proven[i] {
			o.Proven++
		}
		o.ByMap[orUnknown(p.Map)]++
		o.ByAlloc[orUnknown(p.Alloc)]++
		o.ByFilter[orUnknown(p.Filter)]++
	}
}

func orUnknown(s string) string {
	if s == "" {
		return "UNKNOWN"
	}
	return clip(s, 16)
}

func (w *web) adminPunch(q *req) {
	days, _ := strconv.Atoi(q.r.URL.Query().Get("days"))
	switch days {
	case 1, 7, 30:
	default:
		days = 1
	}
	now := time.Now()
	o := punchStats(w.s.recentCalls("", 1<<20), now.Unix()-int64(days)*86400)
	o.Days, o.Generated = days, now.Unix()
	w.s.profiles(&o)
	w.s.store.Do(func(st *State) bool { o.BruteOff = st.Settings.BruteOff; return false })
	q.ok(o)
}
