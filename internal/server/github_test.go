package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Logging in with GitHub: a fake GitHub (its token and API), sign-up by the rules, logging in again, linking, and
// the password's login and sign-up turned off.

type fakeGH struct {
	users map[string]ghFakeUser // by code (and by token: "tok-" + code)
}

type ghFakeUser struct {
	ID    int64
	Login string
	Email string
}

func newFakeGH(t *testing.T) *fakeGH {
	f := &fakeGH{users: map[string]ghFakeUser{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("client_secret") != "sec" || r.Form.Get("client_id") != "cid" {
			json.NewEncoder(w).Encode(obj{"error": "bad_client"})
			return
		}
		if _, ok := f.users[r.Form.Get("code")]; !ok {
			json.NewEncoder(w).Encode(obj{"error": "bad_verification_code"})
			return
		}
		json.NewEncoder(w).Encode(obj{"access_token": "tok-" + r.Form.Get("code")})
	})
	user := func(r *http.Request) (ghFakeUser, bool) {
		u, ok := f.users[strings.TrimPrefix(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), "tok-")]
		return u, ok
	}
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(r)
		if !ok {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(obj{"id": u.ID, "login": u.Login, "name": ""})
	})
	mux.HandleFunc("GET /user/emails", func(w http.ResponseWriter, r *http.Request) {
		u, _ := user(r)
		json.NewEncoder(w).Encode([]obj{{"email": "other@x.org", "primary": false, "verified": true}, {"email": u.Email, "primary": true, "verified": true}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	oa, ot, oapi := githubAuthorize, githubToken, githubAPI
	githubAuthorize, githubToken, githubAPI = srv.URL+"/authorize", srv.URL+"/token", srv.URL
	t.Cleanup(func() { githubAuthorize, githubToken, githubAPI = oa, ot, oapi })
	return f
}

// github: through GitHub with the code (start, then the callback as GitHub sends the browser); where it lands
func (w *webc) github(mode, code, invite string) string {
	st, out := w.do("POST", "/api/auth/github/start", obj{"mode": mode, "invite": invite}, nil)
	if st != 200 {
		return "start:" + errKey(out)
	}
	u, _ := url.Parse(out["url"].(string))
	if u.Query().Get("client_id") != "cid" || !strings.HasSuffix(u.Query().Get("redirect_uri"), ghCallbackURL) {
		w.t.Fatalf("GitHub's address: %s", u)
	}
	prev := w.c.CheckRedirect
	w.c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer func() { w.c.CheckRedirect = prev }()
	r, err := w.c.Get(w.base + ghCallbackURL + "?code=" + code + "&state=" + url.QueryEscape(u.Query().Get("state")))
	if err != nil {
		w.t.Fatal(err)
	}
	r.Body.Close()
	return r.Header.Get("Location")
}

func (w *webc) refreshCSRF() map[string]any {
	_, me := w.do("GET", "/api/me", nil, nil)
	w.csrf, _ = me["csrf"].(string)
	return me
}

func TestGitHubLogin(t *testing.T) {
	gh := newFakeGH(t)
	gh.users["c1"] = ghFakeUser{1001, "octo", "octo@example.com"}
	gh.users["c2"] = ghFakeUser{1002, "admin", "boss@example.com"}
	gh.users["c3"] = ghFakeUser{1003, "taken", "user@example.com"}
	gh.users["c4"] = ghFakeUser{1004, "inv", "inv@example.com"}
	p := newPlat(t, nil)
	if _, err := AddAccount(p.dir, "admin", "", "adminpass1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := AddAccount(p.dir, "user", "", "userpass1", false); err != nil {
		t.Fatal(err)
	}
	p.s.store.Do(func(st *State) bool {
		for _, a := range st.Accounts {
			if a.Login == "user" {
				a.Email = "user@example.com"
			}
		}
		return true
	})

	u := p.web()
	if got := u.github("login", "c1", ""); got != "start:err_github_off" {
		t.Fatalf("GitHub not set up: %s", got)
	}
	p.s.store.Do(func(st *State) bool {
		st.Settings.GitHub = GitHubConf{On: true, ClientID: "cid", Secret: "sec"}
		st.Settings.Signup = "open"
		return true
	})

	// sign up, then log in again: the same account
	if got := u.github("login", "c1", ""); got != "/app" {
		t.Fatalf("sign-up with GitHub: %s", got)
	}
	me := u.refreshCSRF()
	usr, _ := me["user"].(map[string]any)
	if usr == nil || usr["login"] != "octo" || usr["github"] != "octo" || usr["has_password"] != false || usr["email"] != "octo@example.com" {
		t.Fatalf("the new account: %v", me["user"])
	}
	id := usr["id"]
	u2 := p.web()
	if got := u2.github("login", "c1", ""); got != "/app" {
		t.Fatalf("log in with GitHub: %s", got)
	}
	if usr, _ := u2.refreshCSRF()["user"].(map[string]any); usr == nil || usr["id"] != id {
		t.Fatalf("logged in again as: %v", usr)
	}

	// an e-mail another account has is not linked by itself
	if got := p.web().github("login", "c3", ""); got != "/login?error=err_github_email_taken" {
		t.Fatalf("the e-mail taken: %s", got)
	}
	// the state is the browser's: another browser's callback is refused
	a, b := p.web(), p.web()
	_, out := a.do("POST", "/api/auth/github/start", obj{"mode": "login"}, nil)
	st := ""
	if s, ok := out["url"].(string); ok {
		x, _ := url.Parse(s)
		st = x.Query().Get("state")
	}
	b.c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if r, err := b.c.Get(b.base + ghCallbackURL + "?code=c4&state=" + url.QueryEscape(st)); err != nil || r.Header.Get("Location") != "/login?error=err_github_state" {
		t.Fatalf("another browser's state: %v %v", err, r.Header.Get("Location"))
	}

	// sign-up by invitation: no invite, then one
	p.s.store.Do(func(st *State) bool { st.Settings.Signup = "invite"; return true })
	if got := p.web().github("login", "c4", ""); got != "/login?error=err_github_no_account" {
		t.Fatalf("invite mode, no invite: %s", got)
	}
	inv := "invite-code-for-github-1234"
	p.s.store.Do(func(st *State) bool {
		st.Invites[hashToken(inv)] = &InviteRec{ID: "x", Created: nowS(), Left: 1}
		return true
	})
	if got := p.web().github("login", "c4", inv); got != "/app" {
		t.Fatalf("invite mode with an invite: %s", got)
	}

	// the admin: turning the password's login off wants its own GitHub linked
	ad := p.web()
	if st := ad.login("admin", "adminpass1"); st != 200 {
		t.Fatalf("admin login: %d", st)
	}
	off := obj{"github_on": true, "client_id": "cid", "password_login_off": true, "password_signup_off": true}
	if st, out := ad.do("POST", "/api/admin/settings/auth", off, nil); st != 400 || errKey(out) != "err_github_link_first" {
		t.Fatalf("password login off unlinked: %d %v", st, out)
	}
	if got := ad.github("link", "c2", ""); got != "/app/security?github=linked" {
		t.Fatalf("link: %s", got)
	}
	if got := p.web().github("link", "c2", ""); got != "start:err_login" {
		t.Fatalf("link without a login: %s", got)
	}
	if st, out := ad.do("POST", "/api/admin/settings/auth", off, nil); st != 200 {
		t.Fatalf("password login off: %d %v", st, out)
	}
	if st, out := ad.do("GET", "/api/admin/settings", nil, nil); st != 200 || out["password_login_off"] != true || out["github"].(map[string]any)["has_secret"] != true {
		t.Fatalf("settings: %d %v", st, out)
	}

	// now only GitHub
	if st, out := p.web().do("POST", "/api/login", obj{"login": "user", "password": "userpass1"}, nil); st != 403 || errKey(out) != "err_password_off" {
		t.Fatalf("password login when off: %d %v", st, out)
	}
	if st, out := p.web().do("POST", "/api/signup", obj{"invite": inv, "login": "newbie", "password": "newbiepass1"}, nil); st != 403 || errKey(out) != "err_password_signup_off" {
		t.Fatalf("password sign-up when off: %d %v", st, out)
	}
	if st, out := ad.do("POST", "/api/account/github/unlink", obj{}, nil); st != 409 || errKey(out) != "err_github_needed" {
		t.Fatalf("unlink when GitHub is the only way: %d %v", st, out)
	}
	if got := p.web().github("login", "c2", ""); got != "/app" {
		t.Fatalf("the admin with GitHub: %s", got)
	}
	if st, out := ad.do("POST", "/api/admin/settings/auth", obj{"github_on": false, "password_login_off": true}, nil); st != 400 || errKey(out) != "err_github_off" {
		t.Fatalf("GitHub off with the password's login off: %d %v", st, out)
	}
}

func TestGHLoginName(t *testing.T) {
	st := &State{Accounts: map[string]*AccountRec{"1": {Login: "octo"}, "2": {Login: "octo-gh"}}}
	if l := ghLogin(st, "octo"); l != "octo-gh2" {
		t.Fatalf("a taken login: %s", l)
	}
	if l := ghLogin(st, "ab"); l != "gh-ab" {
		t.Fatalf("a short login: %s", l)
	}
}
