package server

import (
	"context"
	"testing"
	"time"
)

// this server's own relay: on, fallback, off; its plans and capacity; nothing may take a call; the console's API
func TestLocalRelay(t *testing.T) {
	p := newPlat(t, func(c *Config) { c.LocalRelayCap = 4 })
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	a := p.web()
	a.login("admin", "adminpass1")
	r := p.s.relay
	if l, _ := r.localNow(); l.Mode != localOn || l.Capacity != 4 {
		t.Fatalf("from --relay-capacity: %+v", l)
	}
	p.s.store.Do(func(st *State) bool {
		st.Plans["1"] = &PlanRec{Level: 1, Name: "Pro"}
		st.Plans["2"] = &PlanRec{Level: 2, Name: "Team"}
		return true
	})
	// no relay server: on takes the call here
	k := &Call{id: "t1"}
	if x, y := r.allocPair(k, true, true, nil); x == nil || x.node != nil || y.peer != x {
		t.Fatal("on, alone: not here")
	}
	_, out := a.do("POST", "/api/admin/nodes", obj{"name": "edge", "region": "lab"}, nil)
	tok, nid := out["token"].(string), out["id"].(string)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go RunRelayNode(ctx, NodeConfig{Join: tok, Control: "ws://" + p.addr + "/node", Public: "127.0.0.1", Listen: "127.0.0.1:0",
		UDP: []string{"127.0.0.1:0"}, UDPPort: 1, TCPPort: 1, NoTLS: true, Capacity: 10})
	for deadline := time.Now().Add(5 * time.Second); r.nodesOnline() == 0 && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	r.mu.Lock()
	node := r.nodes[nid]
	r.mu.Unlock()
	if node == nil {
		t.Fatal("the relay server did not join")
	}
	full := func(on bool) {
		node.mu.Lock()
		node.allocs = map[bool]int{true: node.capacity, false: 0}[on]
		node.mu.Unlock()
	}
	where := func(level int) string {
		n, ok := r.pick(&nodeSel{level: level})
		switch {
		case !ok:
			return "none"
		case n == nil:
			return "here"
		}
		return n.id
	}
	// on, this server's 2 allocations of 4 (load 0.5) against an empty relay server: the server
	if w := where(0); w != nid {
		t.Fatalf("on, the emptier: %s", w)
	}
	// the relay server full: here; this server full too (4 of 4): none
	full(true)
	if w := where(0); w != "here" {
		t.Fatalf("on, the relay server full: %s", w)
	}
	r.allocPair(&Call{id: "t2"}, true, true, nil)
	if w := where(0); w != "none" {
		t.Fatalf("on, both full: %s", w)
	}
	if x, y := r.allocPair(&Call{id: "t3"}, true, true, nil); x != nil || y != nil {
		t.Fatal("both full: allocations made")
	}
	// fallback: never a choice, the last resort; with no limit
	set := func(body obj) (int, map[string]any) { return a.do("POST", "/api/admin/local-relay", body, nil) }
	if st, out := set(obj{"mode": "fallback", "capacity": 0, "plans": []int{1, 9}, "region": "Home"}); st != 200 ||
		out["mode"] != "fallback" || len(out["plans"].([]any)) != 1 || out["region"] != "home" || out["set"] != true {
		t.Fatalf("fallback: %d %v", st, out)
	}
	if w := where(1); w != "here" {
		t.Fatalf("fallback, the relay server full: %s", w)
	}
	if w := where(0); w != "none" { // (level 0 is not in its plans)
		t.Fatalf("fallback, not in its plans: %s", w)
	}
	full(false)
	if w := where(1); w != nid {
		t.Fatalf("fallback, the relay server with room: %s", w)
	}
	if n, ok := r.pick(&nodeSel{level: 1, pref: "platform"}); !ok || n == nil {
		t.Fatal("fallback: the account's choice of this server taken")
	}
	// off: never, even with nothing else
	if st, _ := set(obj{"mode": "off"}); st != 200 {
		t.Fatal("off")
	}
	full(true)
	if w := where(1); w != "none" {
		t.Fatalf("off: %s", w)
	}
	// on with plans: a level outside them is not here
	set(obj{"mode": "on", "capacity": 100, "plans": []int{2}})
	if where(2) != "here" || where(1) != "none" {
		t.Fatalf("on, plans [2]: %s %s", where(2), where(1))
	}
	// the users' list and the account's choice: this server only when on, in the plan by its plans
	views := func(level int) *nodeView {
		for _, v := range p.s.nodeList(level) {
			if v.ID == "platform" {
				return &v
			}
		}
		return nil
	}
	if v := views(2); v == nil || !v.InPlan {
		t.Fatalf("on: the users' list: %+v", v)
	}
	if v := views(1); v == nil || v.InPlan {
		t.Fatalf("on, not in its plans: %+v", v)
	}
	set(obj{"mode": "fallback"})
	if v := views(2); v != nil {
		t.Fatalf("fallback: in the users' list: %+v", v)
	}
	// the console: bad settings refused; the region in use; reset to --relay-capacity
	for _, bad := range []obj{{"mode": "maybe"}, {"mode": "on", "capacity": 0}, {"mode": "on", "capacity": -1}} {
		if st, _ := set(bad); st != 400 {
			t.Fatalf("%v: %d", bad, st)
		}
	}
	set(obj{"mode": "on", "capacity": 8, "region": "home"})
	if st, out := a.do("POST", "/api/admin/regions/home/delete", obj{}, nil); st != 409 || errKey(out) != "err_region_used" {
		t.Fatalf("its region deleted: %d %v", st, out)
	}
	_, nodes := a.do("GET", "/api/admin/nodes", nil, nil)
	if l := nodes["local"].(map[string]any); l["mode"] != "on" || l["capacity"] != float64(8) || l["default_capacity"] != float64(4) {
		t.Fatalf("the console's row: %v", l)
	}
	if st, out := set(obj{"reset": true}); st != 200 || out["mode"] != "on" || out["capacity"] != float64(4) || out["set"] != false {
		t.Fatalf("reset: %d %v", st, out)
	}
	// kept across a restart: the setting is in state.json
	set(obj{"mode": "off"})
	p.s.store.Do(func(st *State) bool {
		if st.Settings.LocalRelay == nil || st.Settings.LocalRelay.Mode != "off" {
			t.Fatalf("stored: %+v", st.Settings.LocalRelay)
		}
		return false
	})
	// --relay-capacity 0: fallback with no limit, as before the setting
	if l := localDefault(0); l.Mode != localFallback || l.Capacity != 0 {
		t.Fatalf("default 0: %+v", l)
	}
}
