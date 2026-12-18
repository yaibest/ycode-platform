package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Relay nodes by plan, and how far they are (ycode platform.md "中转节点：按套餐、探测、切换"):
//   - a node names the plan levels that may use it (none: every plan); a call's relays go only to the nodes of the plan
//     of the account it is billed to (the callee's owner). This server's own relay is every plan's.
//   - a host asks for the nodes (app request relay_nodes: its account's plan says which are in it) and probes them:
//     a 16-byte UDP packet "YCPROBE1"+nonce to a node's relay port is answered with "YCPROBR" | load | nonce, never
//     more bytes than it came with, at most probeRate a second from one address (the rest dropped).
//   - the host reports what it measured (probe_report); the user page shows each computer's (GET /api/nodes).

const (
	probeLen       = 16
	probeMagic     = "YCPROBE1"
	probeReply     = "YCPROBR"
	probeIPs       = 10000 // addresses counted at once; past it a new address's probes are dropped until the next minute
	probeReports   = 64    // results kept a computer (nodes); the rest of a report dropped
	probeReportAge = 7 * 24 * time.Hour
)

var probeRate = rate{40, 50 * time.Millisecond} // 40 at once, then 20 a second, from one address

// planIn: whether a node with these plan levels may take a call on this level (none: every plan)
func planIn(plans []int, level int) bool {
	if len(plans) == 0 {
		return true
	}
	for _, l := range plans {
		if l == level {
			return true
		}
	}
	return false
}

// levelOf: an account's plan level ("" no account: the free one, 0)
func levelOf(st *State, acct string) int {
	if acct == "" {
		return 0
	}
	_, p := usageOf(st, acct, nowS())
	return p.Level
}

// ---- the probe (on the platform's relay and on every relay node: both are a Relay) ----

type probeLimit struct {
	mu   sync.Mutex // guards per (the UDP readers' goroutines)
	per  map[string]*bucket
	from time.Time
}

func (p *probeLimit) allow(ip string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if p.per == nil || now.Sub(p.from) > time.Minute {
		p.per, p.from = map[string]*bucket{}, now
	}
	b := p.per[ip]
	if b == nil {
		if len(p.per) >= probeIPs {
			return false
		}
		b = &bucket{tokens: probeRate.burst, at: now, r: probeRate}
		p.per[ip] = b
	}
	b.tokens = min(b.tokens+float64(now.Sub(b.at))/float64(b.r.per), b.r.burst)
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// probe: true when b was a probe (answered, or dropped over the rate)
func (r *Relay) probe(f *udpFrom, b []byte) bool {
	if len(b) != probeLen || string(b[:8]) != probeMagic {
		return false
	}
	if !r.probes.allow(f.addr.IP.String()) {
		return true
	}
	r.mu.Lock()
	load := 0
	if c := r.probeCap; c > 0 {
		load = len(r.byHint) * 100 / c
	}
	r.mu.Unlock()
	if load > 100 {
		load = 100
	}
	out := make([]byte, probeLen)
	copy(out, probeReply)
	out[7] = byte(load)
	copy(out[8:], b[8:])
	r.sendUDP(f, out)
	return true
}

// ---- the list, for a host (relay_nodes) and for the user page ----

type nodeView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Region   string `json:"region,omitempty"`
	RegionEn string `json:"region_en,omitempty"` // the region's names (regions.go), for the page's language
	RegionZh string `json:"region_zh,omitempty"`
	InPlan   bool   `json:"in_plan"`
	Online   bool   `json:"online"`
	Load     int    `json:"load"`            // percent of its capacity
	Probe    string `json:"probe,omitempty"` // its UDP relay address (IP:port), the probe goes there
}

// nodeList: every node not disabled (online ones first), this server's relay among them ("platform") when it relays
func (s *Server) nodeList(level int) []nodeView {
	r := s.relay
	r.mu.Lock()
	conns := map[string]*nodeConn{}
	for id, n := range r.nodes {
		conns[id] = n
	}
	l, allocs := r.localSnap()
	r.mu.Unlock()
	var out []nodeView
	if r.hasLocal() && l.Mode == localOn && l.Capacity > 0 { // (a choice only when on: fallback is not one)
		v := nodeView{ID: "platform", Name: s.keys.Name, Region: l.Region, InPlan: planIn(l.Plans, level), Online: true,
			Load: min(allocs*100/l.Capacity, 100)}
		if u := s.relayUDP(); len(u) > 0 {
			v.Probe = u[0]
		}
		out = append(out, v)
	}
	s.store.Do(func(st *State) bool {
		for _, x := range st.RelayNodes {
			if x.Disabled {
				continue
			}
			v := nodeView{ID: x.ID, Name: x.Name, Region: x.Region, InPlan: planIn(x.Plans, level)}
			if rg := st.Regions[x.Region]; rg != nil {
				v.RegionEn, v.RegionZh = rg.NameEn, rg.NameZh
			}
			if n := conns[x.ID]; n != nil && n.alive() {
				n.mu.Lock()
				v.Online, v.Load = true, n.allocs*100/max(n.capacity, 1)
				n.mu.Unlock()
				if len(n.udp) > 0 {
					v.Probe = n.udp[0]
				}
			}
			out = append(out, v)
		}
		return false
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (s *Server) onRelayNodes(c *Conn, m *Msg) {
	level := 0
	var pv obj
	s.store.Do(func(st *State) bool {
		owner := ""
		if r := st.Nodes[strconv.FormatUint(c.number, 10)]; r != nil {
			owner = r.Owner
		}
		level = levelOf(st, owner)
		pv = s.prefView(st, owner)
		return false
	})
	pv["nodes"] = s.nodeList(level)
	c.reply(m, pv)
}

// ---- what hosts measured ----

type probeResult struct {
	ID   string `json:"id"`
	RTT  int    `json:"rtt_ms"` // median; -1: no answer
	Loss int    `json:"loss"`   // percent
}

type probeReport struct {
	At      int64         `json:"at"`
	Results []probeResult `json:"results"`
}

type probeStore struct {
	mu  sync.Mutex // guards by (the connections' goroutines)
	by  map[uint64]*probeReport
	age time.Duration
}

func (p *probeStore) put(num uint64, rs []probeResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.by == nil {
		p.by = map[uint64]*probeReport{}
	}
	now := time.Now()
	for k, v := range p.by { // (old reports go: a computer not heard from in a week)
		if now.Sub(time.Unix(v.At, 0)) > probeReportAge {
			delete(p.by, k)
		}
	}
	if len(rs) > probeReports {
		rs = rs[:probeReports]
	}
	p.by[num] = &probeReport{At: now.Unix(), Results: rs}
}

func (p *probeStore) get(num uint64) *probeReport {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.by[num]; r != nil {
		c := *r
		return &c
	}
	return nil
}

func (s *Server) onProbeReport(c *Conn, m *Msg) {
	var d struct {
		Results []probeResult `json:"results"`
	}
	if json.Unmarshal(m.Data, &d) != nil || c.number == 0 {
		c.fail(m, "bad_request", "")
		return
	}
	for i := range d.Results {
		d.Results[i].ID = clipText(d.Results[i].ID, 40)
		d.Results[i].RTT = min(max(d.Results[i].RTT, -1), 60000)
		d.Results[i].Loss = min(max(d.Results[i].Loss, 0), 100)
	}
	s.probes.put(c.number, d.Results)
	c.reply(m, obj{"ok": true})
}

// GET /api/nodes: the nodes the user's plan includes and the others, with what each of their computers measured
func (w *web) userNodes(q *req) {
	level := 0
	var nums []uint64
	var pv obj
	names := map[uint64]string{}
	w.s.store.Do(func(st *State) bool {
		level = levelOf(st, q.acct.ID)
		pv = w.s.prefView(st, q.acct.ID)
		for k, r := range st.Nodes {
			if r.Owner == q.acct.ID {
				if n, err := strconv.ParseUint(k, 10, 64); err == nil {
					nums = append(nums, n)
					names[n] = r.Name
				}
			}
		}
		return false
	})
	sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
	var computers []obj
	for _, n := range nums {
		if rep := w.s.probes.get(n); rep != nil {
			computers = append(computers, obj{"number": n, "name": names[n], "at": rep.At, "results": rep.Results})
		}
	}
	pv["nodes"], pv["computers"] = w.s.nodeList(level), computers
	q.ok(pv)
}

// POST /api/admin/nodes/{id}/edit {name, region, plans}: a region not in the library goes into it (regions.go)
func (w *web) adminNodeEdit(q *req) {
	var d struct {
		Name, Region string
		Plans        []int
	}
	if !q.body(&d) {
		return
	}
	id := q.r.PathValue("id")
	ok := false
	var plans []int
	w.s.store.Do(func(st *State) bool {
		x := st.RelayNodes[id]
		if x == nil {
			return false
		}
		if n := clip(strings.TrimSpace(d.Name), 60); n != "" {
			x.Name = n
		}
		x.Region = ensureRegion(st, d.Region)
		x.Plans = cleanPlans(st, d.Plans)
		plans, ok = x.Plans, true
		return true
	})
	if !ok {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	r := w.s.relay // (a connected node's plans follow at once)
	r.mu.Lock()
	if n := r.nodes[id]; n != nil {
		n.plans = append([]int(nil), plans...)
	}
	r.mu.Unlock()
	w.did(q, "node_edit", id)
	q.ok(obj{"ok": true})
}

// cleanPlans: the levels that are plans, each once, in order (none: every plan)
func cleanPlans(st *State, ls []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, l := range ls {
		if !seen[l] && st.Plans[strconv.Itoa(l)] != nil && len(out) < 100 {
			seen[l] = true
			out = append(out, l)
		}
	}
	sort.Ints(out)
	return out
}

// ---- the choice: an account's relay node (ycode platform.md "切换节点"; docs/design "其他客户端自动跟随") ----
// Kept on the platform, so every computer of the account follows it from the next call on (the platform picks the
// relays). Who may change it: only a computer of the account (app request relay_pref_set, over its authenticated
// signaling): the web page shows it and cannot change it (a stolen web session must not redirect the account). The others see who changed it and when (relay_nodes,
// GET /api/nodes), and can undo it (the previous choice is kept). A choice that cannot take a call (offline, full,
// no longer in the plan) is passed over for the automatic one and shown as such (pref_state fallback); it is kept.

type prefState struct {
	mu     sync.Mutex // guards missed (the calls' goroutines)
	missed map[string]bool
}

func (s *Server) prefMissed(acct string, missed bool) {
	s.prefs.mu.Lock()
	defer s.prefs.mu.Unlock()
	if s.prefs.missed == nil {
		s.prefs.missed = map[string]bool{}
	}
	if missed {
		s.prefs.missed[acct] = true
	} else {
		delete(s.prefs.missed, acct)
	}
}

func (s *Server) prefFallback(acct string) bool {
	s.prefs.mu.Lock()
	defer s.prefs.mu.Unlock()
	return s.prefs.missed[acct]
}

var errPrefNode = errors.New("not_found")
var errPrefPlan = errors.New("not_in_plan")

// setRelayPref: node "" automatic, "platform" this server's relay, else a node's id; by: who (shown to the others)
func (s *Server) setRelayPref(acct, node, by string) error {
	var err error
	s.store.Do(func(st *State) bool {
		a := st.Accounts[acct]
		if a == nil {
			err = errNoAccount
			return false
		}
		if node != "" {
			if node != "platform" {
				x := st.RelayNodes[node]
				if x == nil || x.Disabled {
					err = errPrefNode
					return false
				}
				if !planIn(x.Plans, levelOf(st, acct)) {
					err = errPrefPlan
					return false
				}
			} else if l, _ := s.relay.localNow(); !s.relay.hasLocal() || l.Mode != localOn {
				err = errPrefNode
				return false
			} else if !planIn(l.Plans, levelOf(st, acct)) {
				err = errPrefPlan
				return false
			}
		}
		if a.RelayPref == node {
			return false
		}
		a.RelayPrefPrev, a.RelayPref, a.RelayPrefBy, a.RelayPrefAt = a.RelayPref, node, clipText(by, 80), nowS()
		return true
	})
	if err == nil {
		s.prefMissed(acct, false)
		s.logf("relay choice: account %s -> %q (by %s)", acct, node, by)
	}
	return err
}

// prefView: the account's choice as shown to its computers and its web page
func (s *Server) prefView(st *State, acct string) obj {
	a := st.Accounts[acct]
	if a == nil {
		return obj{"pref": ""}
	}
	name := ""
	switch {
	case a.RelayPref == "platform":
		name = s.keys.Name
	case a.RelayPref != "":
		if x := st.RelayNodes[a.RelayPref]; x != nil {
			name = x.Name
		}
	}
	state := "ok"
	if a.RelayPref != "" && s.prefFallback(acct) {
		state = "fallback"
	}
	return obj{"pref": a.RelayPref, "pref_name": name, "pref_prev": a.RelayPrefPrev, "pref_by": a.RelayPrefBy, "pref_at": a.RelayPrefAt, "pref_state": state}
}

func (s *Server) onRelayPrefSet(c *Conn, m *Msg) {
	var d struct {
		Node string `json:"node"`
	}
	json.Unmarshal(m.Data, &d)
	owner := ""
	s.store.Do(func(st *State) bool {
		if r := st.Nodes[strconv.FormatUint(c.number, 10)]; r != nil {
			owner = r.Owner
		}
		return false
	})
	if owner == "" {
		c.fail(m, "unauthorized", "this computer is in no account")
		return
	}
	if err := s.setRelayPref(owner, clipText(d.Node, 40), "computer "+strconv.FormatUint(c.number, 10)); err != nil {
		c.fail(m, err.Error(), "")
		return
	}
	s.onRelayNodes(c, m)
}
