package server

import (
	"encoding/json"
	"testing"
	"time"

	"ycode-platform/internal/npf"
)

func TestDeskNode(t *testing.T) {
	p := newPlat(t, nil)
	uid, _ := AddAccount(p.dir, "owner", "", "password1", false)
	set := func(num, model string) {
		p.s.store.Do(func(st *State) bool { st.Nodes[num].Model = model; return true })
	}
	node := func(num string) NodeRec {
		var r NodeRec
		p.s.store.Do(func(st *State) bool { r = *st.Nodes[num]; return false })
		return r
	}
	mk := func(serial, model string) (*tclient, *npf.Identity, string) {
		id := npf.NewIdentity()
		c := p.dial(id)
		num := dataOf(p.enroll(c, enrollOpts{serial: serial, hw: []string{serial + "b", serial + "d", serial + "m"}}))["number"].(string)
		p.login(c, num, nil)
		set(num, model)
		return c, id, num
	}
	login := func(c *tclient, id *npf.Identity, name, pw string) *Msg {
		return c.reply(c.reqApp("account_login", obj{"login": name, "password": pw, "sign_pub": npf.B64(id.SignPub[:]),
			"key_sig": npf.B64(npf.Sign2(id.SignSK, "npf-client-key-v1", c.hash[:]))}, true), nil)
	}
	ask := func(c *tclient, num string) *Msg {
		return c.reply(c.reqApp("claim_new", obj{"kind": "desk", "number": num}, true), nil)
	}
	code := func(c *tclient, num string) string {
		t.Helper()
		r := ask(c, num)
		if r.Status != "ok" {
			t.Fatalf("claim_new: %+v", r)
		}
		return dataOf(r)["code"].(string)
	}
	host, hid, hnum := mk("h1", "ycode")
	desk, did, dnum := mk("d1", "yremote")
	other, oid, onum := mk("o1", "ycode")
	if r := ask(host, dnum); r.Error != "unauthenticated" {
		t.Fatalf("no owner: %+v", r)
	}
	if r := login(host, hid, "owner", "password1"); r.Status != "ok" {
		t.Fatalf("host login %+v", r)
	}
	if r := host.reply(host.reqApp("claim_new", obj{}, true), nil); r.Error != "bad_request" {
		t.Fatalf("no kind: %+v", r)
	}
	if r := ask(host, ""); r.Error != "bad_request" {
		t.Fatalf("no number: %+v", r)
	}
	// only a yremote node, another one than the host; the code is gone whatever came of it
	cd := code(host, onum)
	if r := login(other, oid, claimLogin, cd); r.Error != "forbidden" || node(onum).Owner != "" {
		t.Fatalf("a computer by a desk's code: %+v", r)
	}
	if r := login(desk, did, claimLogin, cd); r.Status == "ok" {
		t.Fatal("a code used twice")
	}
	if r := login(host, hid, claimLogin, code(host, hnum)); r.Error != "forbidden" || node(hnum).Kind != "" {
		t.Fatalf("the host its own desk: %+v", r)
	}
	if r := login(desk, did, claimLogin, code(host, "999")); r.Error != "forbidden" || node(dnum).Owner != "" {
		t.Fatalf("another node's code: %+v", r)
	}
	// one live a host: the earlier code is void
	old := code(host, dnum)
	cd = code(host, dnum)
	if r := login(desk, did, claimLogin, old); r.Status == "ok" {
		t.Fatal("an earlier code taken")
	}
	// taken, with max_hosts full already
	p.s.store.Do(func(st *State) bool {
		for i := range st.Plans {
			st.Plans[i].MaxHosts = 1
		}
		return true
	})
	if r := login(desk, did, claimLogin, cd); r.Status != "ok" {
		t.Fatalf("desk login: %+v", r)
	}
	if r := node(dnum); r.Owner != uid || r.Kind != kindDesk || r.Of == 0 {
		t.Fatalf("desk %+v", r)
	}
	if r := ask(desk, dnum); r.Error != "unauthenticated" {
		t.Fatalf("a desk asks for one: %+v", r)
	}
	var page struct {
		Devices []struct {
			ID string `json:"device_id"`
		}
	}
	json.Unmarshal(host.reply(host.reqApp("device_list", obj{}, true), nil).Data, &page)
	if len(page.Devices) != 1 || page.Devices[0].ID != hnum {
		t.Fatalf("listed: %+v", page)
	}
	// another desk node of the same host: the last one leaves the account
	_, d2id, d2num := mk("d2", "yremote")
	d2 := p.dial(d2id)
	p.login(d2, d2num, nil)
	if r := login(d2, d2id, claimLogin, code(host, d2num)); r.Status != "ok" {
		t.Fatalf("second desk: %+v", r)
	}
	if node(dnum).Owner != "" || node(d2num).Owner != uid {
		t.Fatal("two desks of a host")
	}
	// the host out of the account: its desk too, its login ended
	n := node(hnum).Number
	if !p.s.removeDevice(uid, n) || node(d2num).Owner != "" || node(d2num).Kind != "" {
		t.Fatalf("host removed, desk %+v", node(d2num))
	}
	p.s.store.Do(func(st *State) bool {
		if len(st.Accounts[uid].Terminals) != 0 {
			t.Fatalf("terminals left %v", st.Accounts[uid].Terminals)
		}
		return false
	})
	for i := 0; i < 50; i++ {
		if _, on := p.s.onlineNode(node(d2num).Number); !on {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the desk's connection still there")
}
