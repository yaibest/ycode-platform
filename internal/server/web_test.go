package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
)

// The web API: sessions, CSRF and Origin, the console's guard, sign-up by invitation, the account's actions.

type webc struct {
	t    *testing.T
	base string
	c    *http.Client
	csrf string
}

func (p *testPlat) web() *webc {
	jar, _ := cookiejar.New(nil)
	return &webc{t: p.t, base: "http://" + p.addr, c: &http.Client{Jar: jar}}
}

// do: a request; the status and the decoded body
func (w *webc) do(method, path string, body any, hdr map[string]string) (int, map[string]any) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, w.base+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if w.csrf != "" {
		req.Header.Set("X-CSRF", w.csrf)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	r, err := w.c.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer r.Body.Close()
	out := map[string]any{}
	json.NewDecoder(r.Body).Decode(&out)
	return r.StatusCode, out
}

func (w *webc) login(login, pw string) int {
	st, out := w.do("POST", "/api/login", obj{"login": login, "password": pw}, nil)
	if s, ok := out["csrf"].(string); ok {
		w.csrf = s
	}
	return st
}

func errKey(out map[string]any) string { s, _ := out["error"].(string); return s }

func TestWebLoginAndGuards(t *testing.T) {
	p := newPlat(t, nil)
	if _, err := AddAccount(p.dir, "admin", "", "adminpass1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := AddAccount(p.dir, "user", "", "userpass1", false); err != nil {
		t.Fatal(err)
	}
	u := p.web()
	if st, out := u.do("GET", "/api/account", nil, nil); st != 401 || errKey(out) != "err_login" {
		t.Fatalf("account without a login: %d %v", st, out)
	}
	if st := u.login("user", "wrong-password"); st != 401 {
		t.Fatalf("a wrong password: %d", st)
	}
	if st := u.login("USER", "userpass1"); st != 200 || u.csrf == "" { // (the login name in any case)
		t.Fatalf("login: %d csrf %q", st, u.csrf)
	}
	if st, out := u.do("GET", "/api/me", nil, nil); st != 200 || out["user"] == nil || out["csrf"] != u.csrf {
		t.Fatalf("me: %d %v", st, out)
	}
	if st, out := u.do("GET", "/api/admin/stats", nil, nil); st != 403 || errKey(out) != "err_not_admin" {
		t.Fatalf("console for a user: %d %v", st, out)
	}
	// a POST without the session's CSRF value, or from another site, is refused
	saved := u.csrf
	u.csrf = ""
	if st, out := u.do("POST", "/api/account/profile", obj{"name": "x"}, nil); st != 403 || errKey(out) != "err_csrf" {
		t.Fatalf("no csrf: %d %v", st, out)
	}
	u.csrf = saved
	if st, out := u.do("POST", "/api/account/profile", obj{"name": "x"}, map[string]string{"Origin": "https://evil.example"}); st != 403 || errKey(out) != "err_origin" {
		t.Fatalf("another origin: %d %v", st, out)
	}
	if st, _ := u.do("POST", "/api/account/profile", obj{"name": "Renamed", "email": "u@example.com"}, nil); st != 200 {
		t.Fatalf("profile: %d", st)
	}
	a := p.web()
	if st := a.login("admin", "adminpass1"); st != 200 {
		t.Fatalf("admin login: %d", st)
	}
	if st, out := a.do("GET", "/api/admin/stats", nil, nil); st != 200 || out["accounts"].(float64) != 2 {
		t.Fatalf("stats: %d %v", st, out)
	}
	// the admin cannot disable, demote or delete itself
	_, me := a.do("GET", "/api/me", nil, nil)
	self := me["user"].(map[string]any)["id"].(string)
	if st, out := a.do("POST", "/api/admin/accounts/"+self+"/disable", obj{}, nil); st != 409 || errKey(out) != "err_self" {
		t.Fatalf("disable self: %d %v", st, out)
	}
	// logout ends the session
	a.do("POST", "/api/logout", obj{}, nil)
	if st, _ := a.do("GET", "/api/admin/stats", nil, nil); st != 401 {
		t.Fatalf("after logout: %d", st)
	}
}

func TestWebSignupInvite(t *testing.T) {
	p := newPlat(t, nil) // (signup "" : invite)
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	a := p.web()
	a.login("admin", "adminpass1")
	n := p.web()
	if st, out := n.do("POST", "/api/signup", obj{"login": "new1", "password": "password1"}, nil); st != 403 || errKey(out) != "err_invite" {
		t.Fatalf("signup without an invite: %d %v", st, out)
	}
	st, out := a.do("POST", "/api/admin/invites", obj{"uses": 1, "days": 1}, nil)
	if st != 200 {
		t.Fatalf("invite: %d %v", st, out)
	}
	link := out["link"].(string)
	code := link[strings.Index(link, "invite=")+7:]
	if st, out := n.do("GET", "/api/invite?code="+code, nil, nil); st != 200 || out["valid"] != true {
		t.Fatalf("invite check: %d %v", st, out)
	}
	if st, out := n.do("POST", "/api/signup", obj{"invite": code, "login": "new1", "password": "short"}, nil); st != 400 || errKey(out) != "err_pw_short" {
		t.Fatalf("short password: %d %v", st, out)
	}
	st, out = n.do("POST", "/api/signup", obj{"invite": code, "login": "new1", "name": "X", "password": "password1"}, nil)
	if st != 200 || out["csrf"] == nil {
		t.Fatalf("signup: %d %v", st, out)
	}
	n.csrf = out["csrf"].(string)
	if st, _ := n.do("GET", "/api/account", nil, nil); st != 200 {
		t.Fatalf("logged in after signup: %d", st)
	}
	// used up: a second one with the same code is refused
	m := p.web()
	if st, out := m.do("POST", "/api/signup", obj{"invite": code, "login": "new2", "password": "password1"}, nil); st != 403 {
		t.Fatalf("invite reused: %d %v", st, out)
	}
	// sign-up off, then open
	a.do("POST", "/api/admin/settings", obj{"signup": "off"}, nil)
	if st, out := m.do("POST", "/api/signup", obj{"login": "new3", "password": "password1"}, nil); st != 403 || errKey(out) != "err_signup_off" {
		t.Fatalf("signup off: %d %v", st, out)
	}
	a.do("POST", "/api/admin/settings", obj{"signup": "open"}, nil)
	if st, out := m.do("POST", "/api/signup", obj{"login": "new3", "password": "password1"}, nil); st != 200 {
		t.Fatalf("signup open: %d %v", st, out)
	}
	p.s.lim.reset() // (sign-up is 5 an hour from one address: this test made as many)
	if st, out := p.web().do("POST", "/api/signup", obj{"login": "NEW3", "password": "password1"}, nil); st != 409 || errKey(out) != "err_login_taken" {
		t.Fatalf("login taken: %d %v", st, out)
	}
}

func TestWebAccountActions(t *testing.T) {
	p := newPlat(t, nil)
	AddAccount(p.dir, "admin", "", "adminpass1", true)
	uid, _ := AddAccount(p.dir, "user", "", "userpass1", false)
	// a node the user owns (as if it logged in there), with a share code
	p.s.store.Do(func(st *State) bool {
		st.Nodes["123456789"] = &NodeRec{Number: 123456789, Owner: uid, OwnerOp: "op", Name: "box"}
		st.Shares["ABCD"] = &ShareRec{Locator: "ABCD", Node: "123456789", Owner: uid, Expires: nowS() + 3600, Uses: 1}
		return true
	})
	u := p.web()
	u.login("user", "userpass1")
	_, acct := u.do("GET", "/api/account", nil, nil)
	if devs := acct["devices"].([]any); len(devs) != 1 || len(devs[0].(map[string]any)["shares"].([]any)) != 1 {
		t.Fatalf("account: %v", acct)
	}
	if st, _ := u.do("POST", "/api/account/devices/123456789/rename", obj{"name": "my box"}, nil); st != 200 {
		t.Fatalf("rename: %d", st)
	}
	if st, _ := u.do("POST", "/api/account/devices/123456789/remove", obj{}, nil); st != 200 {
		t.Fatalf("remove: %d", st)
	}
	p.s.store.Do(func(st *State) bool {
		if r := st.Nodes["123456789"]; r.Owner != "" || r.Name != "my box" || st.Shares["ABCD"] != nil {
			t.Fatalf("after remove: owner %q name %q share %v", r.Owner, r.Name, st.Shares["ABCD"])
		}
		return false
	})
	// another account cannot touch a node it does not own
	p.s.store.Do(func(st *State) bool { st.Nodes["123456789"].Owner = "999"; return true })
	if st, _ := u.do("POST", "/api/account/devices/123456789/remove", obj{}, nil); st != 404 {
		t.Fatalf("remove another's: %d", st)
	}
	// the admin resets the user's password: a temporary one, the user's sessions end
	a := p.web()
	a.login("admin", "adminpass1")
	st, out := a.do("POST", "/api/admin/accounts/"+uid+"/reset-password", obj{}, nil)
	pw, _ := out["password"].(string)
	if st != 200 || len(pw) < 12 {
		t.Fatalf("reset: %d %v", st, out)
	}
	if st, _ := u.do("GET", "/api/account", nil, nil); st != 401 {
		t.Fatalf("the user's session after a reset: %d", st)
	}
	if st := p.web().login("user", pw); st != 200 {
		t.Fatalf("the temporary password: %d", st)
	}
	// disabled: refused at login
	a.do("POST", "/api/admin/accounts/"+uid+"/disable", obj{"why": "test"}, nil)
	if st := p.web().login("user", pw); st != 403 {
		t.Fatalf("a disabled account's login: %d", st)
	}
	_, audit := a.do("GET", "/api/admin/audit", nil, nil)
	if rows := audit["rows"].([]any); len(rows) < 2 {
		t.Fatalf("audit: %v", audit)
	}
}

func TestWebApp(t *testing.T) {
	p := newPlat(t, nil)
	for _, path := range []string{"/", "/login", "/admin/devices/1"} { // (the app's own routes: index.html)
		r, err := http.Get("http://" + p.addr + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != 200 || !strings.Contains(string(b), "<html") || r.Header.Get("Content-Security-Policy") == "" {
			t.Fatalf("%s: %d csp %q", path, r.StatusCode, r.Header.Get("Content-Security-Policy"))
		}
	}
	r, _ := http.Get("http://" + p.addr + "/assets/nothing.js")
	if r.StatusCode != 404 {
		t.Fatalf("a missing asset: %d", r.StatusCode)
	}
	r.Body.Close()
	r, _ = http.Get("http://" + p.addr + "/api/nothing")
	if r.StatusCode != 404 {
		t.Fatalf("an unknown API path: %d", r.StatusCode)
	}
	r.Body.Close()
}

// TestPaged: a list's page by ?p= and ?n= (20, 50, 100; else 20), the total and the page count; past the end: the
// last page; a sort key only from those the list knows
func TestPaged(t *testing.T) {
	all := make([]int, 45)
	for i := range all {
		all[i] = i
	}
	get := func(qs string) obj {
		r, _ := http.NewRequest("GET", "/x?"+qs, nil)
		return paged(&req{r: r}, all, obj{"extra": 1})
	}
	o := get("")
	if o["size"] != 20 || o["total"] != 45 || o["pages"] != 3 || o["page"] != 1 || len(o["rows"].([]int)) != 20 || o["more"] != true || o["extra"] != 1 {
		t.Fatalf("default %v", o)
	}
	if o := get("p=3&n=20"); len(o["rows"].([]int)) != 5 || o["rows"].([]int)[0] != 40 || o["more"] != false {
		t.Fatalf("last page %v", o)
	}
	if o := get("p=9&n=50"); o["page"] != 1 || o["size"] != 50 || len(o["rows"].([]int)) != 45 {
		t.Fatalf("past the end %v", o)
	}
	if o := get("n=7"); o["size"] != 20 {
		t.Fatalf("an odd size %v", o)
	}
	if o := paged(&req{r: httptestReq("")}, []int{}, nil); o["pages"] != 1 || len(o["rows"].([]int)) != 0 {
		t.Fatalf("empty %v", o)
	}
	r, _ := http.NewRequest("GET", "/x?sort=-created", nil)
	if k, desc := sortOf(&req{r: r}, "name", "name", "created"); k != "created" || !desc {
		t.Fatalf("sort %s %v", k, desc)
	}
	r, _ = http.NewRequest("GET", "/x?sort=evil", nil)
	if k, desc := sortOf(&req{r: r}, "-created", "name", "created"); k != "created" || !desc {
		t.Fatalf("an unknown sort key %s %v", k, desc)
	}
}

func httptestReq(qs string) *http.Request { r, _ := http.NewRequest("GET", "/x?"+qs, nil); return r }

// TestAccountLists: the account's lists page by page; /api/account carries the counts (and the lists capped)
func TestAccountLists(t *testing.T) {
	p := newPlat(t, nil)
	AddAccount(p.dir, "user", "", "userpass1", false)
	u := p.web()
	u.login("user", "userpass1")
	u2 := p.web()
	u2.login("user", "userpass1")
	_, o := u.do("GET", "/api/account/list/sessions", nil, nil)
	if o["total"] != float64(2) || o["pages"] != float64(1) {
		t.Fatalf("sessions: %v", o)
	}
	if _, o := u.do("GET", "/api/account/list/devices?n=50", nil, nil); o["total"] != float64(0) || o["size"] != float64(50) {
		t.Fatalf("devices: %v", o)
	}
	if st, _ := u.do("GET", "/api/account/list/nope", nil, nil); st != 404 {
		t.Fatalf("an unknown list: %d", st)
	}
	_, o = u.do("GET", "/api/account", nil, nil)
	if c, _ := o["counts"].(map[string]any); c == nil || c["sessions"] != float64(2) || c["devices"] != float64(0) {
		t.Fatalf("counts: %v", o["counts"])
	}
}
