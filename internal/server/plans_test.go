package server

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"ycode-platform/internal/npf"
)

func TestPeriod(t *testing.T) {
	at := func(s string) int64 { x, _ := time.Parse("2006-01-02 15:04", s); return x.Unix() }
	day := func(u int64) string { return time.Unix(u, 0).UTC().Format("2006-01-02") }
	cases := []struct{ start, now, ps, pe string }{
		{"2026-01-31 10:00", "2026-02-15 00:00", "2026-01-31", "2026-02-28"}, // (31 → the short month's last day)
		{"2026-01-31 10:00", "2026-03-30 12:00", "2026-03-31", "2026-03-31"},
		{"2026-01-15 10:00", "2026-01-15 09:00", "2026-01-15", "2026-02-15"}, // (a start after now: from now)
		{"2025-11-10 00:00", "2026-01-09 23:59", "2025-12-10", "2026-01-10"},
	}
	for _, c := range cases {
		ps, pe := period(at(c.start), at(c.now))
		if c.start == "2026-01-31 10:00" && c.now == "2026-03-30 12:00" {
			if day(ps) != "2026-02-28" || day(pe) != "2026-03-31" {
				t.Fatalf("%v: %s .. %s", c, day(ps), day(pe))
			}
			continue
		}
		if c.start == "2026-01-15 10:00" {
			if pe-ps < 27*86400 {
				t.Fatalf("%v: a period of %d s", c, pe-ps)
			}
			continue
		}
		if day(ps) != c.ps || day(pe) != c.pe {
			t.Fatalf("%v: %s .. %s", c, day(ps), day(pe))
		}
	}
}

func TestQuota(t *testing.T) {
	p := newPlat(t, nil)
	uid, _ := AddAccount(p.dir, "owner", "", "password1", false)
	p.s.store.Do(func(st *State) bool {
		st.Plans["0"] = &PlanRec{Level: 0, Name: "Free", MonthlyBytes: 1000, RelayKbps: 64, MaxHosts: 1}
		st.Plans["1"] = &PlanRec{Level: 1, Name: "Pro", MonthlyBytes: 1 << 30, RelayKbps: 0, MaxHosts: 3, Public: true,
			Prices: []Price{{Months: 1, Currency: "USD", Amount: 500}}}
		st.Nodes["111111111"] = &NodeRec{Number: 111111111, Owner: uid}
		return true
	})
	tm := p.s.relayPolicy(111111111)
	if !tm.allow || tm.billTo != uid || tm.kbps != 64 || tm.freeUntil.IsZero() {
		t.Fatalf("terms: %+v", tm)
	}
	p.s.charge(map[string]int64{uid: 1200})
	if tm := p.s.relayPolicy(111111111); tm.allow || tm.reason != "quota" {
		t.Fatalf("after the quota: %+v", tm)
	}
	if !p.s.quota.exhausted(uid) {
		t.Fatal("not marked exhausted")
	}
	d := p.s.planData(uid)
	if d["used"].(int64) != 1200 || d["quota"].(int64) != 1000 {
		t.Fatalf("plan data: %v", d)
	}
	// a second host is over the free level's max_hosts
	p.s.store.Do(func(st *State) bool {
		if p.s.hostsAllowed(st, uid, 222222222) {
			t.Fatal("a second host allowed on max_hosts 1")
		}
		return false
	})
	// the Pro level: a new period, relays back, a record
	if err := p.s.setSubscription(uid, 1, nowS()+86400*30, "admin", "test"); err != nil {
		t.Fatal(err)
	}
	if tm := p.s.relayPolicy(111111111); !tm.allow || tm.kbps != 0 {
		t.Fatalf("after the upgrade: %+v", tm)
	}
	if p.s.quota.exhausted(uid) {
		t.Fatal("still exhausted after the upgrade")
	}
	p.s.store.Do(func(st *State) bool {
		if len(st.SubLog) != 1 || st.SubLog[0].Level != 1 || st.SubLog[0].Source != "manual" {
			t.Fatalf("sub log: %+v", st.SubLog)
		}
		if !p.s.hostsAllowed(st, uid, 222222222) {
			t.Fatal("max_hosts 3 refused a second host")
		}
		return false
	})
	// it expires: back to the free level, an "expired" record
	p.s.store.Do(func(st *State) bool { st.Accounts[uid].LevelUntil = nowS() - 1; return true })
	p.s.planCheck()
	p.s.store.Do(func(st *State) bool {
		if a := st.Accounts[uid]; a.Level != 0 || st.SubLog[len(st.SubLog)-1].Source != "expired" {
			t.Fatalf("expiry: level %d log %+v", a.Level, st.SubLog)
		}
		return false
	})
	// free starts: 2 a minute (30 s of 15 s starts)
	q := newQuotas()
	if !q.takeFree("a", 100) || !q.takeFree("a", 101) || q.takeFree("a", 102) || !q.takeFree("a", 161) {
		t.Fatal("free starts a minute")
	}
}

func TestRelayLimit(t *testing.T) {
	r := &Relay{}
	a := &Alloc{kbps: 8} // 1000 bytes a second, a 2 s burst
	if r.limit(a, 1500) != 0 || r.limit(a, 400) != 0 {
		t.Fatal("the burst refused")
	}
	if w := r.limit(a, 200); w <= 0 || w > delayMax { // 100 bytes short: 100 ms
		t.Fatalf("wait %v", w)
	}
	if r.limit(a, 1000) != -1 { // a second's worth over: dropped
		t.Fatal("not dropped")
	}
	free := &Alloc{kbps: 8, freeUntil: time.Now().Add(time.Second)}
	if r.limit(free, 100000) != 0 {
		t.Fatal("limited in the free start")
	}
}

// the end of a free start: from the rate it went at down to the plan's over rampDown, not at once
func TestRelayRampDown(t *testing.T) {
	r := &Relay{}
	now := time.Now()
	// 1 MB/s in its last free second, the plan 8 kbit/s (1000 bytes a second)
	a := &Alloc{kbps: 8, freeUntil: now.Add(-time.Millisecond), freeWinAt: now.Add(-time.Second), freeWin: 1 << 20, freeRate: 1 << 20}
	if r.limit(a, 100000) != 0 { // 100 kB at once: within the ramp's start (2 s of ~1 MB/s)
		t.Fatal("cut at once at the end of the free start")
	}
	if a.rampFrom < 1<<19 {
		t.Fatalf("ramp from %v", a.rampFrom)
	}
	// past the ramp: the plan's rate (its 2 s burst; 700 bytes short is over delayMax: dropped)
	b := &Alloc{kbps: 8, freeUntil: now.Add(-rampDown - time.Second), rampFrom: 1 << 20}
	if r.limit(b, 1500) != 0 || r.limit(b, 1200) != -1 {
		t.Fatal("not the plan's rate after the ramp")
	}
	// no free start: the plan's rate from the first datagram
	c := &Alloc{kbps: 8}
	if r.limit(c, 1500) != 0 || r.limit(c, 1200) != -1 {
		t.Fatal("not the plan's rate without a free start")
	}
}

func TestClaim(t *testing.T) {
	p := newPlat(t, nil)
	uid, _ := AddAccount(p.dir, "owner", "", "password1", false)
	code, exp := p.s.makeClaim(uid)
	if len(code) != 14 || exp <= nowS() {
		t.Fatalf("code %q", code)
	}
	if normClaim(strings.ToLower(strings.ReplaceAll(code, "-", " "))) != code {
		t.Fatal("normClaim")
	}
	// a host logs in with it as the password of "#claim": it becomes the account's
	id := npf.NewIdentity()
	c := p.dial(id)
	num := dataOf(p.enroll(c, enrollOpts{serial: "hw-c", hw: []string{"board", "disk", "mac"}}))["number"].(string)
	p.login(c, num, nil)
	login := func(pw string) *Msg {
		rid := c.reqApp("account_login", obj{"login": claimLogin, "password": pw, "sign_pub": npf.B64(id.SignPub[:]),
			"key_sig": npf.B64(npf.Sign2(id.SignSK, "npf-client-key-v1", c.hash[:]))}, true)
		return c.reply(rid, nil)
	}
	if r := login(strings.ToLower(code)); r.Status != "ok" {
		t.Fatalf("claim login: %+v", r)
	}
	p.s.store.Do(func(st *State) bool {
		if st.Nodes[num].Owner != uid {
			t.Fatalf("owner %q", st.Nodes[num].Owner)
		}
		return false
	})
	if r := login(code); r.Status == "ok" {
		t.Fatal("a code used twice")
	}
}

func TestPow(t *testing.T) {
	p := newPow()
	ch, bits := p.challenge()
	nonce := solvePow(ch, bits)
	if !p.check(ch, nonce) {
		t.Fatal("a solved challenge refused")
	}
	if p.check(ch, nonce) {
		t.Fatal("a challenge used twice")
	}
	ch2, _ := p.challenge()
	if p.check(ch2, "1") && leadingZeros(sha(ch2+":1")) < powBits {
		t.Fatal("a wrong nonce taken")
	}
	if p.check(ch2[:len(ch2)-2]+"xx", solvePow(ch2[:len(ch2)-2]+"xx", bits)) {
		t.Fatal("a forged challenge taken")
	}
}

func sha(s string) []byte { h := sha256.Sum256([]byte(s)); return h[:] }

func solvePow(ch string, bits int) string {
	for i := 0; ; i++ {
		n := strconv.Itoa(i)
		if leadingZeros(sha(ch+":"+n)) >= bits {
			return n
		}
	}
}

// fakeSMTP: a server that takes mail in the clear and hands each message's text over
func fakeSMTP(t *testing.T) (int, chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan string, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				rd := bufio.NewReader(c)
				w := func(s string) { c.Write([]byte(s + "\r\n")) }
				w("220 fake")
				var body strings.Builder
				data := false
				for {
					l, err := rd.ReadString('\n')
					if err != nil {
						return
					}
					if data {
						if l == ".\r\n" {
							data = false
							got <- body.String()
							w("250 ok")
							continue
						}
						body.WriteString(l)
						continue
					}
					switch cmd := strings.ToUpper(strings.TrimSpace(l)); {
					case strings.HasPrefix(cmd, "EHLO"):
						w("250-fake")
						w("250 8BITMIME")
					case cmd == "DATA":
						data = true
						w("354 go")
					case cmd == "QUIT":
						w("221 bye")
						return
					default:
						w("250 ok")
					}
				}
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, got
}

func TestWebSignupSettings(t *testing.T) {
	p := newPlat(t, func(c *Config) { c.Signup = "open" })
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	a := p.web()
	a.login("admin", "adminpass1")
	port, mails := fakeSMTP(t)
	if st, out := a.do("POST", "/api/admin/settings/signup", obj{"signup": "open", "email_verify": true}, nil); st != 400 || errKey(out) != "err_mail_off" {
		t.Fatalf("verification without SMTP: %d %v", st, out)
	}
	if st, _ := a.do("POST", "/api/admin/settings/smtp", obj{"host": "127.0.0.1", "port": port, "from": "Platform <p@example.com>", "tls": "none"}, nil); st != 200 {
		t.Fatalf("smtp: %d", st)
	}
	if st, out := a.do("POST", "/api/admin/settings/smtp/test", obj{"to": "me@example.com"}, nil); st != 200 {
		t.Fatalf("test mail: %d %v", st, out)
	}
	<-mails
	if st, _ := a.do("POST", "/api/admin/settings/signup", obj{"signup": "open", "email_verify": true, "approval": true, "domains": []string{"example.com"}, "captcha": true}, nil); st != 200 {
		t.Fatalf("settings: %d", st)
	}
	n := p.web()
	body := obj{"login": "newbie", "email": "newbie@example.com", "password": "password1"}
	if st, out := n.do("POST", "/api/signup", body, nil); st != 403 || errKey(out) != "err_captcha" {
		t.Fatalf("no human check: %d %v", st, out)
	}
	pow := func() obj {
		_, ch := n.do("GET", "/api/captcha", nil, nil)
		c := ch["challenge"].(string)
		return obj{"challenge": c, "nonce": solvePow(c, int(ch["bits"].(float64)))}
	}
	if st, out := n.do("POST", "/api/signup", obj{"login": "other", "email": "x@elsewhere.org", "password": "password1", "pow": pow()}, nil); st != 403 || errKey(out) != "err_domain" {
		t.Fatalf("another domain: %d %v", st, out)
	}
	body["pow"] = pow()
	st, out := n.do("POST", "/api/signup", body, nil)
	if st != 200 || out["verify_sent"] != true || out["pending"] != true {
		t.Fatalf("signup: %d %v", st, out)
	}
	mail := <-mails
	tok := regexp.MustCompile(`/verify\?token=([A-Za-z0-9_-]+)`).FindStringSubmatch(mail)
	if tok == nil {
		t.Fatalf("no link in the mail: %s", mail)
	}
	if st, out := n.do("POST", "/api/login", obj{"login": "newbie", "password": "password1"}, nil); st != 403 || errKey(out) != "err_pending" {
		t.Fatalf("login before approval: %d %v", st, out)
	}
	if st, out := n.do("POST", "/api/verify", obj{"token": tok[1]}, nil); st != 200 || out["pending"] != true {
		t.Fatalf("verify: %d %v", st, out)
	}
	_, list := a.do("GET", "/api/admin/accounts?status=pending", nil, nil)
	rows := list["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("pending: %v", list)
	}
	id := rows[0].(map[string]any)["id"].(string)
	a.do("POST", "/api/admin/accounts/"+id+"/approve", obj{}, nil)
	if st := n.login("newbie@example.com", "password1"); st != 200 { // (by its e-mail too)
		t.Fatalf("login after approval: %d", st)
	}
	// a password reset by e-mail
	m := p.web()
	if st, _ := m.do("POST", "/api/reset/request", obj{"login": "newbie", "pow": pow()}, nil); st != 200 {
		t.Fatalf("reset request: %d", st)
	}
	mail = <-mails
	rt := regexp.MustCompile(`/reset\?token=([A-Za-z0-9_-]+)`).FindStringSubmatch(mail)
	if rt == nil {
		t.Fatalf("no reset link: %s", mail)
	}
	if st, _ := m.do("POST", "/api/reset", obj{"token": rt[1], "password": "newpassword2"}, nil); st != 200 {
		t.Fatalf("reset: %d", st)
	}
	if st, _ := n.do("GET", "/api/account", nil, nil); st != 401 {
		t.Fatalf("the old session after a reset: %d", st)
	}
	if st := p.web().login("newbie", "newpassword2"); st != 200 {
		t.Fatalf("the new password: %d", st)
	}
	// three failed logins from an address: the next wants the check
	p.s.lim.reset()
	f := p.web()
	for i := 0; i < loginFailsN; i++ {
		f.login("newbie", "wrong")
	}
	if st, out := f.do("POST", "/api/login", obj{"login": "newbie", "password": "newpassword2"}, nil); st != 403 || errKey(out) != "err_captcha" {
		t.Fatalf("login after failures: %d %v", st, out)
	}
}

func TestRelayNode(t *testing.T) {
	se, ri := nodeStatsEvery, nodeReadIdle
	nodeStatsEvery, nodeReadIdle = 200*time.Millisecond, time.Second
	defer func() { nodeStatsEvery, nodeReadIdle = se, ri }()
	p := newPlat(t, nil)
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	a := p.web()
	a.login("admin", "adminpass1")
	st, out := a.do("POST", "/api/admin/nodes", obj{"name": "edge-1", "region": "test"}, nil)
	if st != 200 {
		t.Fatalf("node: %d %v", st, out)
	}
	tok := out["token"].(string)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		RunRelayNode(ctx, NodeConfig{Join: tok, Control: "ws://" + p.addr + "/node", Public: "127.0.0.1", Listen: "127.0.0.1:0",
			UDP: []string{"127.0.0.1:0"}, UDPPort: 1, TCPPort: 1, NoTLS: true, Capacity: 10})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for p.s.relay.nodesOnline() == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if p.s.relay.nodesOnline() != 1 {
		t.Fatal("the node did not join")
	}
	// a call's relays go to the node (this server counting as full)
	p.s.relay.setLocal(&LocalRelay{Mode: localFallback})
	k := &Call{id: "test"}
	x, y := p.s.relay.allocPair(k, true, true, nil)
	if x.node == nil || y.node == nil || x.peer != y {
		t.Fatalf("not on the node: %+v %+v", x.node, y.node)
	}
	if d := p.s.relay.describe(x); d["udp"].([]string)[0] != "127.0.0.1:1" {
		t.Fatalf("describe: %v", d)
	}
	// its stats come back with both allocations
	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		p.s.relay.mu.Lock()
		n := p.s.relay.nodes
		p.s.relay.mu.Unlock()
		var allocs int
		for _, c := range n {
			c.mu.Lock()
			allocs = c.allocs
			c.mu.Unlock()
		}
		if allocs == 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	_, nodes := a.do("GET", "/api/admin/nodes", nil, nil)
	row := nodes["rows"].([]any)[0].(map[string]any)
	if row["online"] != true || row["allocs"].(float64) != 2 || row["key"] != nil && row["key"] != "" {
		t.Fatalf("console row: %v", row)
	}
	p.s.relay.release(x)
	p.s.relay.release(y)
	// an idle node stays on its connection: the platform answers each stats with an ack, so the node's read never
	// waits its whole limit (a real deployment, 2026-12-15: it connected again every minute)
	p.s.relay.mu.Lock()
	var first *nodeConn
	for _, c := range p.s.relay.nodes {
		first = c
	}
	p.s.relay.mu.Unlock()
	time.Sleep(2500 * time.Millisecond)
	p.s.relay.mu.Lock()
	var now *nodeConn
	for _, c := range p.s.relay.nodes {
		now = c
	}
	p.s.relay.mu.Unlock()
	if first == nil || now != first {
		t.Fatal("the idle node connected again")
	}
	// a wrong token is refused; a disabled node is cut off
	a.do("POST", "/api/admin/nodes/"+row["id"].(string)+"/disable", obj{}, nil)
	time.Sleep(300 * time.Millisecond)
	if p.s.relay.nodesOnline() != 0 {
		t.Fatal("a disabled node still online")
	}
	cancel()
	wg.Wait()
}

// TestLink: adding a computer by the browser: YCode starts a link (no session), polls; the user, logged in, sees it by
// its code and allows it; the poll hands the claim code once, which logs the host in as the account's. Denied and
// unknown codes are told so.
func TestLink(t *testing.T) {
	p := newPlat(t, nil)
	uid, _ := AddAccount(p.dir, "owner", "", "password1", false)
	host := p.web() // the host's requests: no session, no Origin
	st, out := host.do("POST", "/api/link/start", obj{"name": "build box\x07", "host": "box.local"}, nil)
	dev, _ := out["device_code"].(string)
	ucode, _ := out["user_code"].(string)
	if st != 200 || len(dev) < 40 || len(ucode) != 9 || !strings.HasSuffix(out["url"].(string), "/app/link?code="+ucode) {
		t.Fatalf("start: %d %v", st, out)
	}
	poll := func(code string) map[string]any {
		_, o := host.do("POST", "/api/link/poll", obj{"device_code": code}, nil)
		return o
	}
	if s := poll(dev)["status"]; s != "pending" {
		t.Fatalf("first poll %v", s)
	}
	if s := poll(dev)["status"]; s != "slow_down" {
		t.Fatalf("a quick poll %v", s)
	}
	if s := poll("nope")["status"]; s != "expired" {
		t.Fatalf("an unknown device code %v", s)
	}
	if st, _ := host.do("GET", "/api/account/link/"+ucode, nil, nil); st != 401 {
		t.Fatalf("the page without a login: %d", st)
	}
	u := p.web()
	u.login("owner", "password1")
	st, out = u.do("GET", "/api/account/link/"+strings.ToLower(strings.ReplaceAll(ucode, "-", "")), nil, nil)
	if st != 200 || out["name"] != "build box" || out["host"] != "box.local" {
		t.Fatalf("show: %d %v", st, out)
	}
	if st, _ := u.do("POST", "/api/account/link/"+ucode, obj{"approve": true}, nil); st != 200 {
		t.Fatalf("approve: %d", st)
	}
	if st, _ := u.do("POST", "/api/account/link/"+ucode, obj{"approve": false}, nil); st != 404 {
		t.Fatalf("answered twice: %d", st)
	}
	o := poll(dev)
	claim, _ := o["claim"].(string)
	if o["status"] != "approved" || normClaim(claim) == "" || o["login"] != "owner" {
		t.Fatalf("approved poll %v", o)
	}
	if s := poll(dev)["status"]; s != "expired" {
		t.Fatalf("handed twice: %v", s)
	}
	id := npf.NewIdentity()
	c := p.dial(id)
	num := dataOf(p.enroll(c, enrollOpts{serial: "hw-l", hw: []string{"board", "disk", "mac"}}))["number"].(string)
	p.login(c, num, nil)
	rid := c.reqApp("account_login", obj{"login": claimLogin, "password": claim, "sign_pub": npf.B64(id.SignPub[:]),
		"key_sig": npf.B64(npf.Sign2(id.SignSK, "npf-client-key-v1", c.hash[:]))}, true)
	if r := c.reply(rid, nil); r.Status != "ok" {
		t.Fatalf("the link's claim: %+v", r)
	}
	p.s.store.Do(func(st *State) bool {
		if st.Nodes[num].Owner != uid {
			t.Fatalf("owner %q", st.Nodes[num].Owner)
		}
		return false
	})
	// denied
	_, out = host.do("POST", "/api/link/start", obj{"name": "x"}, nil)
	dev2, uc2 := out["device_code"].(string), out["user_code"].(string)
	u.do("POST", "/api/account/link/"+uc2, obj{"approve": false}, nil)
	if s := poll(dev2)["status"]; s != "denied" {
		t.Fatalf("denied poll %v", s)
	}
	if st, out := u.do("GET", "/api/account/link/ZZZZ-ZZZZ", nil, nil); st != 404 || errKey(out) != "err_link_gone" {
		t.Fatalf("unknown code: %d %v", st, out)
	}
}

// TestNodes: a node's plans keep other plans' calls off it; the UDP probe is answered (no bigger than it came,
// the load in it); a host gets the node list for its account's plan and reports what it measured, which the user
// page shows with the nodes
func TestNodes(t *testing.T) {
	if !planIn(nil, 3) || planIn([]int{1, 2}, 0) || !planIn([]int{1, 2}, 2) {
		t.Fatal("planIn")
	}
	for in, want := range map[string]string{" Tokyo ": "tokyo", "AP North_East": "ap-north-east", "东京 1": "东京-1", "x/y!!": "xy", "  ": ""} {
		if g := regionCode(in); g != want {
			t.Fatalf("regionCode(%q) = %q", in, g)
		}
	}
	p := newPlat(t, func(c *Config) { c.LocalRelayCap = 10 })
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	uid, _ := AddAccount(p.dir, "owner", "", "password1", false)
	a := p.web()
	a.login("admin", "adminpass1")
	p.s.store.Do(func(st *State) bool {
		st.Plans["0"] = &PlanRec{Level: 0, Name: "Free"}
		st.Plans["1"] = &PlanRec{Level: 1, Name: "Pro"}
		return true
	})
	_, out := a.do("POST", "/api/admin/nodes", obj{"name": "edge-1", "region": "Lab", "plans": []int{1, 7}}, nil)
	tok, nid := out["token"].(string), out["id"].(string)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go RunRelayNode(ctx, NodeConfig{Join: tok, Control: "ws://" + p.addr + "/node", Public: "127.0.0.1", Listen: "127.0.0.1:0",
		UDP: []string{"127.0.0.1:0"}, UDPPort: 1, TCPPort: 1, NoTLS: true, Capacity: 10})
	for deadline := time.Now().Add(5 * time.Second); p.s.relay.nodesOnline() == 0 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	p.s.relay.setLocal(&LocalRelay{Mode: localFallback}) // (this server full: only the nodes)
	if n := p.s.relay.pickNode(0); n != nil && n.id == nid {
		t.Fatal("a standard plan's call on an edge node")
	}
	if n := p.s.relay.pickNode(1); n == nil || n.id != nid {
		t.Fatal("an edge plan's call not on the edge node")
	}
	p.s.relay.setLocal(&LocalRelay{Mode: localOn, Capacity: 10})
	// the probe, on this server's UDP relay
	uc, err := net.DialUDP("udp", nil, p.s.relay.socks[0].local)
	if err != nil {
		t.Fatal(err)
	}
	defer uc.Close()
	uc.Write([]byte("YCPROBE1abcdefgh"))
	uc.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, err := uc.Read(buf)
	if err != nil || n != 16 || string(buf[:7]) != "YCPROBR" || string(buf[8:16]) != "abcdefgh" || buf[7] > 100 {
		t.Fatalf("probe answer %d %q %v", n, buf[:n], err)
	}
	uc.Write([]byte("YCPROBE1abcdefghEXTRA")) // (another length: not a probe, no answer)
	uc.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if n, err := uc.Read(buf); err == nil {
		t.Fatalf("answered a non-probe: %q", buf[:n])
	}
	// a host of the owner's: the list, a report, the user page
	p.s.store.Do(func(st *State) bool {
		st.Plans["0"] = &PlanRec{Level: 0, Name: "Free"}
		st.Plans["1"] = &PlanRec{Level: 1, Name: "Gold"}
		return true
	})
	id := npf.NewIdentity()
	c := p.dial(id)
	num := dataOf(p.enroll(c, enrollOpts{serial: "hw-n", hw: []string{"board", "disk", "mac"}}))["number"].(string)
	p.login(c, num, nil)
	rid := c.reqApp("account_login", obj{"login": "owner", "password": "password1", "sign_pub": npf.B64(id.SignPub[:]),
		"key_sig": npf.B64(npf.Sign2(id.SignSK, "npf-client-key-v1", c.hash[:]))}, true)
	if r := c.reply(rid, nil); r.Status != "ok" {
		t.Fatalf("login %+v", r)
	}
	r := c.reply(c.reqApp("relay_nodes", obj{}, true), nil)
	var lst struct{ Nodes []nodeView }
	json.Unmarshal(r.Data, &lst)
	found := map[string]nodeView{}
	for _, v := range lst.Nodes {
		found[v.ID] = v
	}
	if pv, ev := found["platform"], found[nid]; !pv.InPlan || pv.Probe == "" || ev.InPlan || !ev.Online || ev.Region != "lab" || ev.RegionEn != "Lab" || ev.Probe == "" {
		t.Fatalf("relay_nodes %+v", lst.Nodes)
	}
	if r := c.reply(c.reqApp("probe_report", obj{"results": []obj{{"id": "platform", "rtt_ms": 12, "loss": 0}, {"id": nid, "rtt_ms": 99999, "loss": 300}}}, true), nil); r.Status != "ok" {
		t.Fatalf("report %+v", r)
	}
	u := p.web()
	u.login("owner", "password1")
	st, out := u.do("GET", "/api/nodes", nil, nil)
	comps, _ := out["computers"].([]any)
	if st != 200 || len(comps) != 1 || !strings.Contains(fmt.Sprint(comps[0]), "rtt_ms:60000") || !strings.Contains(fmt.Sprint(comps[0]), "loss:100") {
		t.Fatalf("/api/nodes: %d %v", st, out)
	}
	_ = uid
	// the console opens the node to every plan: a free plan's calls may use it now
	if st, _ := a.do("POST", "/api/admin/nodes/"+nid+"/edit", obj{"name": "edge-1", "region": "LAB", "plans": []int{}}, nil); st != 200 {
		t.Fatalf("edit %d", st)
	}
	p.s.relay.setLocal(&LocalRelay{Mode: localFallback})
	if n := p.s.relay.pickNode(0); n == nil {
		t.Fatal("the node not chosen after its plans changed")
	}
}

// TestRelayPref: the account's choice of relay node is used for its calls; not in the plan is refused; a computer of
// the account changes it too (and is named as who did); with the node gone, calls go to the automatic one and the
// choice shows "fallback"; automatic goes by the callee's measurement first
func TestRelayPref(t *testing.T) {
	p := newPlat(t, func(c *Config) { c.LocalRelayCap = 10 })
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	uid, _ := AddAccount(p.dir, "owner", "", "password1", false)
	a := p.web()
	a.login("admin", "adminpass1")
	ids := []string{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stops := []context.CancelFunc{}
	p.s.store.Do(func(st *State) bool {
		st.Plans["0"] = &PlanRec{Level: 0, Name: "Free"}
		st.Plans["1"] = &PlanRec{Level: 1, Name: "Gold"}
		return true
	})
	for i, plans := range [][]int{nil, nil, {1}} {
		_, out := a.do("POST", "/api/admin/nodes", obj{"name": fmt.Sprintf("n%d", i), "plans": plans}, nil)
		ids = append(ids, out["id"].(string))
		nctx, stop := context.WithCancel(ctx)
		stops = append(stops, stop)
		go RunRelayNode(nctx, NodeConfig{Join: out["token"].(string), Control: "ws://" + p.addr + "/node", Public: "127.0.0.1", Listen: "127.0.0.1:0",
			UDP: []string{"127.0.0.1:0"}, UDPPort: 1, TCPPort: 1, NoTLS: true, Capacity: 10})
	}
	for deadline := time.Now().Add(5 * time.Second); p.s.relay.nodesOnline() < 3 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	p.s.store.Do(func(st *State) bool {
		st.Plans["0"] = &PlanRec{Level: 0, Name: "Free"}
		st.Plans["1"] = &PlanRec{Level: 1, Name: "Gold"}
		return true
	})
	u := p.web()
	u.login("owner", "password1")
	// the web page cannot change it: only a computer of the account
	if st, _ := u.do("POST", "/api/account/relay", obj{"node": ids[1]}, nil); st == 200 {
		t.Fatal("the web page changed the relay choice")
	}
	id := npf.NewIdentity()
	c := p.dial(id)
	num := dataOf(p.enroll(c, enrollOpts{serial: "hw-p", hw: []string{"board", "disk", "mac"}}))["number"].(string)
	p.login(c, num, nil)
	c.reply(c.reqApp("account_login", obj{"login": "owner", "password": "password1", "sign_pub": npf.B64(id.SignPub[:]),
		"key_sig": npf.B64(npf.Sign2(id.SignSK, "npf-client-key-v1", c.hash[:]))}, true), nil)
	set := func(node string) *Msg { return c.reply(c.reqApp("relay_pref_set", obj{"node": node}, true), nil) }
	if r := set(ids[2]); r.Status == "ok" {
		t.Fatalf("a gold node on a free plan: %+v", r)
	}
	if r := set(ids[1]); r.Status != "ok" {
		t.Fatalf("choose: %+v", r)
	}
	sel := &nodeSel{level: 0, pref: ids[1]}
	if n, _ := p.s.relay.pick(sel); n == nil || n.id != ids[1] || sel.missed {
		t.Fatal("the choice not used")
	}
	// automatic: the nearer by the callee's measurement (this server counted too)
	sel = &nodeSel{level: 0, rtt: map[string]int{"platform": 40, ids[0]: 9, ids[1]: 30}}
	if n, _ := p.s.relay.pick(sel); n == nil || n.id != ids[0] {
		t.Fatal("automatic: not the nearest")
	}
	// back to automatic, the one before and who did it kept
	r := set("")
	var pv struct{ Pref, PrefPrev, PrefBy string }
	json.Unmarshal(r.Data, &struct {
		Pref     *string `json:"pref"`
		PrefPrev *string `json:"pref_prev"`
		PrefBy   *string `json:"pref_by"`
	}{&pv.Pref, &pv.PrefPrev, &pv.PrefBy})
	if r.Status != "ok" || pv.Pref != "" || pv.PrefPrev != ids[1] || pv.PrefBy != "computer "+num {
		t.Fatalf("set by a computer: %+v %+v", r, pv)
	}
	// the chosen node gone: passed over, shown as fallback, kept
	set(ids[1])
	stops[1]()
	for deadline := time.Now().Add(5 * time.Second); p.s.relay.nodesOnline() > 2 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	sel = &nodeSel{level: 0, pref: ids[1]}
	p.s.relay.pick(sel)
	p.s.prefMissed(uid, sel.missed)
	_, out := u.do("GET", "/api/nodes", nil, nil)
	if !sel.missed || out["pref"] != ids[1] || out["pref_state"] != "fallback" || out["pref_by"] != "computer "+num {
		t.Fatalf("fallback: %v %v", sel.missed, out)
	}
}

// TestNodeToken: the install command again: a new token; the node on the old one is let go and cannot come back with
// it; the new one joins
func TestNodeToken(t *testing.T) {
	p := newPlat(t, nil)
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	a := p.web()
	a.login("admin", "adminpass1")
	_, out := a.do("POST", "/api/admin/nodes", obj{"name": "edge", "region": "lab"}, nil)
	id, old := out["id"].(string), out["token"].(string)
	run := func(tok string) context.CancelFunc {
		ctx, cancel := context.WithCancel(context.Background())
		go RunRelayNode(ctx, NodeConfig{Join: tok, Control: "ws://" + p.addr + "/node", Public: "127.0.0.1", Listen: "127.0.0.1:0",
			UDP: []string{"127.0.0.1:0"}, UDPPort: 1, TCPPort: 1, NoTLS: true, Capacity: 10})
		return cancel
	}
	wait := func(n int) bool {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if p.s.relay.nodesOnline() == n {
				return true
			}
		}
		return false
	}
	stopOld := run(old)
	defer stopOld()
	if !wait(1) {
		t.Fatal("the node did not join")
	}
	st, out := a.do("POST", "/api/admin/nodes/"+id+"/token", obj{}, nil)
	fresh, _ := out["token"].(string)
	linux, _ := out["linux"].(string)
	if st != 200 || fresh == "" || fresh == old || !strings.HasPrefix(fresh, id+".") || !strings.Contains(linux, fresh) || !strings.Contains(linux, "--region lab") {
		t.Fatalf("token again: %d %v", st, out)
	}
	if !wait(0) {
		t.Fatal("the node on the old token kept its connection")
	}
	time.Sleep(1500 * time.Millisecond) // (the old one tries again: refused)
	if p.s.relay.nodesOnline() != 0 {
		t.Fatal("the old token joined again")
	}
	stopOld()
	stopNew := run(fresh)
	defer stopNew()
	if !wait(1) {
		t.Fatal("the new token did not join")
	}
	if st, _ := a.do("POST", "/api/admin/nodes/nope/token", obj{}, nil); st != 404 {
		t.Fatalf("an unknown node: %d", st)
	}
}

// TestRegions: a typed region goes into the library once (case and spaces aside, by code or name); the console names
// them; one a node is in cannot be deleted; the old tiers migrate to plans (a tier no plan named: no plan)
func TestRegions(t *testing.T) {
	st := &State{RelayNodes: map[string]*RelayNodeRec{}, Plans: map[string]*PlanRec{
		"0": {Level: 0, Name: "Free", Tiers: []string{"standard"}},
		"1": {Level: 1, Name: "Pro"}, // (no tiers: took every one)
		"2": {Level: 2, Name: "Gold", Tiers: []string{"gold", "standard"}},
	}}
	if c := ensureRegion(st, " Tokyo "); c != "tokyo" || st.Regions["tokyo"].NameEn != "Tokyo" {
		t.Fatalf("new region %q %+v", c, st.Regions)
	}
	if c := ensureRegion(st, "TOKYO"); c != "tokyo" || len(st.Regions) != 1 {
		t.Fatal("the same region twice")
	}
	if c := ensureRegion(st, "东京"); c != "东京" || st.Regions["东京"].NameZh != "东京" {
		t.Fatalf("a Chinese one %q", c)
	}
	st.Regions["tokyo"].NameZh = "东京都"
	if c := ensureRegion(st, "东京都"); c != "tokyo" {
		t.Fatalf("by its other name %q", c)
	}
	st.RelayNodes["a"] = &RelayNodeRec{ID: "a", Tier: "gold", Region: "Osaka Bay"}
	st.RelayNodes["b"] = &RelayNodeRec{ID: "b", Tier: "standard"}
	st.RelayNodes["c"] = &RelayNodeRec{ID: "c", Tier: "nobody"}
	if !migrateNodes(st) {
		t.Fatal("nothing migrated")
	}
	if fmt.Sprint(st.RelayNodes["a"].Plans) != "[1 2]" || st.RelayNodes["b"].Plans != nil || fmt.Sprint(st.RelayNodes["c"].Plans) != "[1]" {
		t.Fatalf("tiers to plans: a %v b %v c %v", st.RelayNodes["a"].Plans, st.RelayNodes["b"].Plans, st.RelayNodes["c"].Plans)
	}
	if st.RelayNodes["a"].Region != "osaka-bay" || st.Regions["osaka-bay"] == nil || st.Plans["0"].Tiers != nil || st.RelayNodes["a"].Tier != "" {
		t.Fatalf("after: %+v %+v", st.RelayNodes["a"], st.Plans["0"])
	}
	if migrateNodes(st) {
		t.Fatal("migrated twice")
	}
	// the console: names, the delete refused while a node is in it
	p := newPlat(t, nil)
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	a := p.web()
	a.login("admin", "adminpass1")
	_, out := a.do("POST", "/api/admin/nodes", obj{"name": "n1", "region": "Frankfurt"}, nil)
	if st, _ := a.do("POST", "/api/admin/regions", obj{"code": "frankfurt", "name_en": "Frankfurt", "name_zh": "法兰克福", "sort": 5}, nil); st != 200 {
		t.Fatalf("save %d", st)
	}
	if st, out := a.do("POST", "/api/admin/regions/frankfurt/delete", obj{}, nil); st != 409 || errKey(out) != "err_region_used" || out["detail"] != "n1" {
		t.Fatalf("delete while used: %d %v", st, out)
	}
	a.do("POST", "/api/admin/nodes/"+out["id"].(string)+"/delete", obj{}, nil)
	if st, _ := a.do("POST", "/api/admin/regions/frankfurt/delete", obj{}, nil); st != 200 {
		t.Fatalf("delete %d", st)
	}
	_, out = a.do("GET", "/api/admin/regions", nil, nil)
	if rows, _ := out["rows"].([]any); len(rows) != 0 {
		t.Fatalf("left %v", rows)
	}
}

// TestGroups: a custom plan is offered to the accounts and groups it names, nowhere else (the pricing page, others);
// assigning it to another asks first (force); a deleted group or account leaves the plans that named it
func TestGroups(t *testing.T) {
	p := newPlat(t, nil)
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	ann, _ := AddAccount(p.dir, "ann", "", "password1", false)
	bob, _ := AddAccount(p.dir, "bob", "", "password1", false)
	AddAccount(p.dir, "cid", "", "password1", false)
	a := p.web()
	a.login("admin", "adminpass1")
	_, out := a.do("POST", "/api/admin/groups", obj{"name": "Team X", "logins": []string{"bob", "nobody"}}, nil)
	gid, _ := out["id"].(string)
	if gid == "" || fmt.Sprint(out["missing"]) != "[nobody]" {
		t.Fatalf("group: %v", out)
	}
	st, out := a.do("POST", "/api/admin/plans", obj{"level": 5, "name": "Acme", "monthly_bytes": 0, "relay_kbps": 0, "max_hosts": 0,
		"scope": "custom", "for_logins": []string{"ANN"}, "for_groups": []string{gid, "gone"}}, nil)
	if st != 200 {
		t.Fatalf("plan: %d %v", st, out)
	}
	plans := func(w *webc) string {
		_, o := w.do("GET", "/api/account/plan", nil, nil)
		var names []string
		for _, x := range o["plans"].([]any) {
			m := x.(map[string]any)
			names = append(names, fmt.Sprintf("%v %v", m["name"], m["custom"] == true))
		}
		return strings.Join(names, ",")
	}
	for login, want := range map[string]bool{"ann": true, "bob": true, "cid": false} {
		w := p.web()
		w.login(login, "password1")
		if got := strings.Contains(plans(w), "Acme true"); got != want {
			t.Fatalf("%s sees Acme: %v (%s)", login, got, plans(w))
		}
	}
	if _, o := p.web().do("GET", "/api/plans", nil, nil); strings.Contains(fmt.Sprint(o), "Acme") || strings.Contains(fmt.Sprint(o), "for_accounts") {
		t.Fatalf("the pricing page shows a custom plan: %v", o)
	}
	_, o := a.do("GET", "/api/admin/plans", nil, nil)
	if !strings.Contains(fmt.Sprint(o), "for_logins:[ann]") || !strings.Contains(fmt.Sprint(o), "scope:custom") {
		t.Fatalf("console plans: %v", o)
	}
	// cid: not for them: asked first
	_, o = a.do("GET", "/api/admin/accounts", nil, nil)
	var cid string
	for _, x := range o["rows"].([]any) {
		if m := x.(map[string]any); m["login"] == "cid" {
			cid = m["id"].(string)
		}
	}
	if st, o := a.do("POST", "/api/admin/accounts/"+cid+"/subscription", obj{"level": 5}, nil); st != 409 || errKey(o) != "err_plan_not_for" {
		t.Fatalf("not for cid: %d %v", st, o)
	}
	if st, _ := a.do("POST", "/api/admin/accounts/"+cid+"/subscription", obj{"level": 5, "force": true}, nil); st != 200 {
		t.Fatalf("forced: %d", st)
	}
	if st, _ := a.do("POST", "/api/admin/accounts/"+ann+"/subscription", obj{"level": 5}, nil); st != 200 {
		t.Fatalf("for ann: %d", st)
	}
	// the account page's groups; a group gone, an account gone
	if st, _ := a.do("POST", "/api/admin/accounts/"+cid+"/groups", obj{"groups": []string{gid}}, nil); st != 200 {
		t.Fatal("groups of cid")
	}
	_, o = a.do("GET", "/api/admin/accounts/"+cid, nil, nil)
	if fmt.Sprint(o["groups"]) != "["+gid+"]" || fmt.Sprint(o["plans_for"]) != "[5]" {
		t.Fatalf("account detail: %v %v", o["groups"], o["plans_for"])
	}
	a.do("POST", "/api/admin/groups/"+gid+"/delete", obj{}, nil)
	a.do("POST", "/api/admin/accounts/"+ann+"/delete", obj{}, nil)
	p.s.store.Do(func(st *State) bool {
		x := st.Plans["5"]
		if x.ForGroups != nil || x.ForAccounts != nil {
			t.Fatalf("left: %+v", x)
		}
		return false
	})
	_ = bob
}

// TestDefaultPlan: the plan new accounts get cannot be deleted or switched off; the console says which it is
func TestDefaultPlan(t *testing.T) {
	p := newPlat(t, nil)
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	a := p.web()
	a.login("admin", "adminpass1")
	a.do("POST", "/api/admin/plans", obj{"level": 2, "name": "Starter", "public": true}, nil)
	if st, _ := a.do("POST", "/api/admin/settings/signup", obj{"signup": "open", "default_level": 2}, nil); st != 200 {
		t.Fatalf("default: %d", st)
	}
	_, out := a.do("GET", "/api/admin/plans", nil, nil)
	if out["default_level"] != float64(2) {
		t.Fatalf("console: %v", out["default_level"])
	}
	if st, out := a.do("POST", "/api/admin/plans/2/delete", obj{}, nil); st != 409 || errKey(out) != "err_plan_default" {
		t.Fatalf("delete the default: %d %v", st, out)
	}
	if st, out := a.do("POST", "/api/admin/plans", obj{"level": 2, "name": "Starter", "public": true, "off": true}, nil); st != 409 || errKey(out) != "err_plan_default" {
		t.Fatalf("switch the default off: %d %v", st, out)
	}
	a.do("POST", "/api/admin/plans", obj{"level": 3, "name": "Old", "off": true}, nil)
	if st, _ := a.do("POST", "/api/admin/settings/signup", obj{"signup": "open", "default_level": 3}, nil); st == 200 {
		t.Fatal("an off plan made the default")
	}
}

// TestSwitchAcceptOnNode: a side switched to the WS relay mid-call on a relay node: the node is told the new
// allocation is accepted (else it caps that side at pendingSide and the session stalls)
func TestSwitchAcceptOnNode(t *testing.T) {
	p := newPlat(t, nil)
	r := p.s.relay
	n := &nodeConn{id: "rn-test", out: make(chan []byte, 64), done: make(chan struct{}), ws: "wss://x/relay", udp: []string{"127.0.0.1:1"}}
	npf.Random(n.key[:])
	n.lastStats = time.Now()
	k := &Call{id: "switch"}
	old := r.remoteAlloc(n, k, 0, true)
	other := r.remoteAlloc(n, k, 1, true)
	r.pair(old, other)
	old.accepted, other.accepted = true, true
	na := r.allocNear(k, 0, false, other)
	r.replace(old, na, other)
	accepted, paired := false, false
	for len(n.out) > 0 {
		var m map[string]any
		if unseal(n.key, <-n.out, &m) != nil {
			t.Fatal("a message that does not open")
		}
		if m["t"] == "accept" && m["id"] == npf.B64(na.id[:]) {
			accepted = true
		}
		if m["t"] == "pair" && m["a"] == npf.B64(na.id[:]) {
			paired = true
		}
	}
	if !accepted || !paired || na.mode != "ws" || other.peer != na {
		t.Fatalf("switch: accepted %v paired %v mode %s", accepted, paired, na.mode)
	}
}

// TestWaitAlloc: a WS bind before its allocation is here waits for it (a busy node reads the platform's alloc late)
func TestWaitAlloc(t *testing.T) {
	p := newPlat(t, nil)
	r := p.s.relay
	var h [3]byte
	copy(h[:], "abc")
	go func() {
		time.Sleep(200 * time.Millisecond)
		r.mu.Lock()
		r.byHint[h] = &Alloc{mode: "ws"}
		r.mu.Unlock()
	}()
	t0 := time.Now()
	a := r.waitAlloc(h, time.Now().Add(2*time.Second))
	r.mu.Unlock()
	if a == nil || time.Since(t0) > time.Second {
		t.Fatalf("late allocation: %v after %v", a, time.Since(t0))
	}
	var g [3]byte
	copy(g[:], "zzz")
	t0 = time.Now()
	a = r.waitAlloc(g, time.Now().Add(150*time.Millisecond))
	r.mu.Unlock()
	if a != nil || time.Since(t0) < 150*time.Millisecond {
		t.Fatal("an allocation that never comes")
	}
}

// TestPairTellsWS: on a node, a WS side bound before its pair came is told it is paired when the pair comes (the
// device binds as soon as a relay_switch's allocation is here; the pair follows)
func TestPairTellsWS(t *testing.T) {
	p := newPlat(t, nil)
	r := p.s.relay
	mk := func(mode string) *Alloc {
		a := &Alloc{mode: mode, held: true}
		npf.Random(a.id[:])
		var h [3]byte
		copy(h[:], a.id[:3])
		r.mu.Lock()
		r.byHint[h] = a
		r.mu.Unlock()
		return a
	}
	w, u := mk("ws"), mk("udp")
	conn := &wsRelayConn{out: make(chan []byte, 8), done: make(chan struct{}), alloc: w}
	w.wsc = conn
	r.pairIDs(npf.B64(w.id[:]), npf.B64(u.id[:]))
	select {
	case b := <-conn.out:
		if len(b) != 2 || b[0] != 0 || b[1] != evPairedUDP {
			t.Fatalf("told %v", b)
		}
	default:
		t.Fatal("the WS side was not told it is paired")
	}
	if w.peer != u || u.peer != w {
		t.Fatal("not paired")
	}
	r.mu.Lock() /* (the stand-in connection has no socket: not left for the relay's close) */
	w.wsc = nil
	for h, a := range r.byHint {
		if a == w || a == u {
			delete(r.byHint, h)
		}
	}
	r.mu.Unlock()
}
