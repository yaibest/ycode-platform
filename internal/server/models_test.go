package server

import (
	"encoding/json"
	"testing"

	"ycode-platform/internal/npf"
)

// TestModels: the platform issues the yremote model's credential at its start, keeps it, and gives each model's config
func TestModels(t *testing.T) {
	p := newPlat(t, nil)
	if !p.s.keys.HasModel("ycode") || !p.s.keys.HasModel("yremote") {
		t.Fatalf("models: %+v", p.s.keys.Models)
	}
	k, err := LoadKeys(p.dir) // (kept in keys.json)
	if err != nil || !k.HasModel("yremote") {
		t.Fatalf("not saved: %v", err)
	}
	if a, _ := k.EnsureModel("yremote"); a {
		t.Fatal("issued twice")
	}
	c, err := p.s.keys.ConfigFor("yremote")
	if err != nil || c.Model != "yremote" || c.ModelCred == "" {
		t.Fatalf("config: %+v %v", c, err)
	}
	y, _ := p.s.keys.ConfigFor("ycode")
	if y.ModelCred == c.ModelCred || y.Model != "ycode" {
		t.Fatal("the two models share a credential")
	}
	if _, err := p.s.keys.ConfigFor("other"); err == nil {
		t.Fatal("a config for an unknown model")
	}
	var ps []uint32
	for _, m := range p.s.keys.Models {
		ps = append(ps, m.ProductID)
	}
	if len(ps) != 2 || ps[0] == ps[1] {
		t.Fatalf("product ids %v", ps)
	}
}

// TestModelTerms: a yremote host's relay rate and quota are its model's on the plan, a ycode host's the plan's own;
// each model's bytes count on its own quota
func TestModelTerms(t *testing.T) {
	p := newPlat(t, nil)
	uid, _ := AddAccount(p.dir, "owner", "", "password1", false)
	p.s.store.Do(func(st *State) bool {
		st.Plans["0"] = &PlanRec{Level: 0, Name: "Free", MonthlyBytes: 1000, RelayKbps: 128,
			Models: map[string]ModelTerms{"yremote": {MonthlyBytes: 5000, RelayKbps: 3000}}}
		st.Nodes["111111111"] = &NodeRec{Number: 111111111, Owner: uid, Model: "ycode"}
		st.Nodes["222222222"] = &NodeRec{Number: 222222222, Owner: uid, Model: "yremote"}
		st.Nodes["333333333"] = &NodeRec{Number: 333333333, Model: "yremote"} // (no owner)
		return true
	})
	yc, yr := p.s.relayPolicy(111111111), p.s.relayPolicy(222222222)
	if yc.kbps != 128 || yc.key != uid || yr.kbps != 3000 || yr.key != billKey(uid, "yremote") || yr.billTo != uid {
		t.Fatalf("terms: ycode %+v yremote %+v", yc, yr)
	}
	if n := p.s.relayPolicy(333333333); n.kbps != 3000 || n.billTo != "" {
		t.Fatalf("no owner: %+v", n)
	}
	// ycode's quota used up: yremote still relays; then yremote's
	p.s.charge(map[string]int64{uid: 1200})
	if tm := p.s.relayPolicy(111111111); tm.allow {
		t.Fatalf("ycode after its quota: %+v", tm)
	}
	if tm := p.s.relayPolicy(222222222); !tm.allow {
		t.Fatalf("yremote stopped by ycode's quota: %+v", tm)
	}
	p.s.charge(map[string]int64{billKey(uid, "yremote"): 5200})
	if tm := p.s.relayPolicy(222222222); tm.allow || tm.reason != "quota" {
		t.Fatalf("yremote after its quota: %+v", tm)
	}
	p.s.store.Do(func(st *State) bool {
		u := st.Usage[uid]
		if u.Cur.Used != 6400 || u.Cur.ByModel["yremote"] != 5200 || u.State != "exhausted" || u.States["yremote"] != "exhausted" {
			t.Fatalf("usage %+v", u)
		}
		return false
	})
	// a model with no terms on the plan counts on the plan's own quota
	p.s.store.Do(func(st *State) bool {
		st.Plans["0"].Models = nil
		return true
	})
	if tm := p.s.relayPolicy(222222222); tm.kbps != 128 || tm.key != uid {
		t.Fatalf("no terms of its own: %+v", tm)
	}
}

// TestModelTermsMigration: an operator's free level gets yremote's default terms once
func TestModelTermsMigration(t *testing.T) {
	st := &State{Plans: map[string]*PlanRec{"0": {Level: 0, Name: "Free", MonthlyBytes: 1, RelayKbps: 2}}}
	if !migrateModelTerms(st) || st.Plans["0"].Models["yremote"].RelayKbps != 3000 {
		t.Fatalf("not migrated: %+v", st.Plans["0"])
	}
	delete(st.Plans["0"].Models, "yremote")
	if migrateModelTerms(st) || len(st.Plans["0"].Models) != 0 {
		t.Fatal("migrated twice")
	}
	if fp := freePlan(); fp.Models["yremote"].MonthlyBytes != 10<<30 {
		t.Fatalf("free plan %+v", fp)
	}
}

// TestDeviceList: a logged-in connection lists its account's computers (by number, a page at a time, by model); no
// account: unauthenticated
func TestDeviceList(t *testing.T) {
	p := newPlat(t, nil)
	uid, _ := AddAccount(p.dir, "owner", "", "password1", false)
	id := npf.NewIdentity()
	c := p.dial(id)
	num := dataOf(p.enroll(c, enrollOpts{serial: "hw-d", hw: []string{"board", "disk", "mac"}}))["number"].(string)
	p.login(c, num, nil)
	if r := c.reply(c.reqApp("device_list", obj{}, true), nil); r.Status != "error" || r.Error != "unauthenticated" {
		t.Fatalf("no account: %+v", r)
	}
	rid := c.reqApp("account_login", obj{"login": "owner", "password": "password1", "sign_pub": npf.B64(id.SignPub[:]),
		"key_sig": npf.B64(npf.Sign2(id.SignSK, "npf-client-key-v1", c.hash[:]))}, true)
	if r := c.reply(rid, nil); r.Status != "ok" {
		t.Fatalf("login %+v", r)
	}
	p.s.store.Do(func(st *State) bool { // (two more of the account's, one of another's)
		st.Nodes["100000001"] = &NodeRec{Number: 100000001, Owner: uid, Model: "yremote", Name: "home"}
		st.Nodes["100000002"] = &NodeRec{Number: 100000002, Owner: uid, Model: "yremote", Name: "office"}
		st.Nodes["100000003"] = &NodeRec{Number: 100000003, Owner: "someone", Model: "yremote"}
		return true
	})
	type row struct {
		ID     string `json:"device_id"`
		Name   string `json:"name"`
		Model  string `json:"model"`
		Role   string `json:"role"`
		Online bool   `json:"online"`
	}
	var page struct {
		Devices  []row
		Complete bool
		Next     string `json:"next_cursor"`
	}
	r := c.reply(c.reqApp("device_list", obj{"limit": 2}, true), nil)
	json.Unmarshal(r.Data, &page)
	if r.Status != "ok" || len(page.Devices) != 2 || page.Complete || page.Next != "100000002" || page.Devices[0].Name != "home" {
		t.Fatalf("page 1: %+v %s", page, r.Data)
	}
	page.Devices = nil
	r = c.reply(c.reqApp("device_list", obj{"limit": 2, "cursor": "100000002"}, true), nil)
	json.Unmarshal(r.Data, &page)
	if len(page.Devices) != 1 || !page.Complete || page.Devices[0].ID != num || !page.Devices[0].Online || page.Devices[0].Role != "owner" {
		t.Fatalf("page 2: %+v %s", page, r.Data)
	}
	page.Devices = nil
	r = c.reply(c.reqApp("device_list", obj{"model": "yremote"}, true), nil)
	json.Unmarshal(r.Data, &page)
	if len(page.Devices) != 2 {
		t.Fatalf("by model: %s", r.Data)
	}
}
