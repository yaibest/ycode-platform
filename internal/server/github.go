package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"ycode-platform/internal/npf"
)

// Logging in with GitHub (an OAuth app the operator makes; the console's Registration page): the web page asks
// POST /api/auth/github/start for GitHub's address, GitHub sends the browser back to /api/auth/github/callback,
// which logs in the account linked to that GitHub user, or makes one by the sign-up's rules (off, invite, open;
// the e-mail domains; approval; the default plan), or links it to the account logged in (Security). The state is
// kept here for ghStateTTL and bound to the browser by a cookie. The password's sign-up form and its login can be
// turned off (Settings.PasswordSignOff, PasswordOff): then GitHub is the only way in; YCode logs in with a claim
// code from the web page. Turning the password's login off wants GitHub ready and linked to the admin doing it.

var (
	githubAuthorize = "https://github.com/login/oauth/authorize"
	githubToken     = "https://github.com/login/oauth/access_token"
	githubAPI       = "https://api.github.com"
	githubHTTP      = &http.Client{Timeout: 15 * time.Second}
)

const (
	cookieGitHub  = "ycp_gh"
	ghStateTTL    = 10 * time.Minute
	ghStatesMax   = 10000
	ghCallbackURL = "/api/auth/github/callback"
	ghBodyMax     = 1 << 20
)

func githubReady(x Settings) bool {
	return x.GitHub.On && x.GitHub.ClientID != "" && x.GitHub.Secret != ""
}

// ghState: one login with GitHub under way
type ghState struct {
	mode     string // login (or sign up), link
	acct     string // link: the account logged in
	invite   string
	next     string
	redirect string // the redirect_uri GitHub was given (the token's exchange repeats it)
	exp      time.Time
}

type ghStates struct {
	mu sync.Mutex
	m  map[string]ghState
}

func (g *ghStates) put(tok string, s ghState) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.m == nil {
		g.m = map[string]ghState{}
	}
	now := time.Now()
	for k, v := range g.m {
		if now.After(v.exp) {
			delete(g.m, k)
		}
	}
	if len(g.m) >= ghStatesMax {
		return false
	}
	g.m[tok] = s
	return true
}

func (g *ghStates) take(tok string) (ghState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, ok := g.m[tok]
	delete(g.m, tok)
	return s, ok && time.Now().Before(s.exp)
}

func (w *web) githubRoutes(h func(string, func(*req))) {
	h("POST /api/auth/github/start", w.githubStart)
	h("GET "+ghCallbackURL, w.githubCallback)
	h("POST /api/account/github/unlink", w.user(w.githubUnlink))
	h("POST /api/admin/settings/auth", w.admin(w.adminAuthSettings))
}

func (w *web) githubStart(q *req) {
	var d struct{ Mode, Invite, Next string }
	if !q.body(&d) {
		return
	}
	x := w.s.settings()
	if !githubReady(x) {
		q.fail(http.StatusNotFound, "err_github_off")
		return
	}
	if !w.s.lim.allow("github-ip:"+q.ip(), webLoginPerIP) {
		q.fail(http.StatusTooManyRequests, "err_rate")
		return
	}
	st := ghState{mode: "login", invite: clip(d.Invite, 100), next: safeNext(d.Next), redirect: w.base(q) + ghCallbackURL,
		exp: time.Now().Add(ghStateTTL)}
	if d.Mode == "link" {
		if !q.in() {
			q.fail(http.StatusUnauthorized, "err_login")
			return
		}
		st.mode, st.acct = "link", q.acct.ID
	}
	var b [24]byte
	npf.Random(b[:])
	tok := npf.B64(b[:])
	if !w.gh.put(tok, st) {
		q.fail(http.StatusTooManyRequests, "err_rate")
		return
	}
	http.SetCookie(q.w, &http.Cookie{Name: cookieGitHub, Value: tok, Path: "/api/auth/github", HttpOnly: true, Secure: w.secure(q.r),
		SameSite: http.SameSiteLaxMode, MaxAge: int(ghStateTTL.Seconds())})
	v := url.Values{"client_id": {x.GitHub.ClientID}, "redirect_uri": {st.redirect}, "state": {tok}, "scope": {"read:user user:email"}}
	q.ok(obj{"url": githubAuthorize + "?" + v.Encode()})
}

// safeNext: a path on this site to land on after logging in (else /app)
func safeNext(n string) string {
	if strings.HasPrefix(n, "/") && !strings.HasPrefix(n, "//") && !strings.HasPrefix(n, "/\\") && len(n) <= 300 {
		return n
	}
	return "/app"
}

func (w *web) githubCallback(q *req) {
	v := q.r.URL.Query()
	tok := v.Get("state")
	st, ok := w.gh.take(tok)
	http.SetCookie(q.w, &http.Cookie{Name: cookieGitHub, Value: "", Path: "/api/auth/github", MaxAge: -1, HttpOnly: true, Secure: w.secure(q.r)})
	back := func(path string) { http.Redirect(q.w, q.r, path, http.StatusSeeOther) }
	fail := func(key string) {
		if st.mode == "link" {
			back("/app/security?error=" + key)
			return
		}
		back("/login?error=" + key)
	}
	c, err := q.r.Cookie(cookieGitHub)
	if !ok || err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(tok)) != 1 {
		fail("err_github_state")
		return
	}
	if v.Get("error") != "" { // (the user said no on GitHub)
		fail("err_github_denied")
		return
	}
	x := w.s.settings()
	if !githubReady(x) {
		fail("err_github_off")
		return
	}
	if !w.s.lim.allow("weblogin-ip:"+q.ip(), webLoginPerIP) {
		fail("err_rate")
		return
	}
	u, err := githubUser(x.GitHub, v.Get("code"), st.redirect)
	if err != nil {
		w.s.logf("web: GitHub login: %v", err)
		fail("err_github_failed")
		return
	}
	if st.mode == "link" {
		w.githubLink(q, st, u, fail, back)
		return
	}
	w.githubLogin(q, st, u, x, fail, back)
}

// githubLink: the GitHub user to the account that asked (unless another account has it)
func (w *web) githubLink(q *req, st ghState, u ghUser, fail, back func(string)) {
	if !q.in() || q.acct.ID != st.acct {
		fail("err_login")
		return
	}
	taken := false
	w.s.store.Do(func(s *State) bool {
		for _, a := range s.Accounts {
			if a.GitHubID == u.ID && a.ID != st.acct {
				taken = true
				return false
			}
		}
		if a := s.Accounts[st.acct]; a != nil {
			a.GitHubID, a.GitHubLogin = u.ID, u.Login
			return true
		}
		return false
	})
	if taken {
		fail("err_github_taken")
		return
	}
	w.s.logf("web: account %s linked GitHub %s", st.acct, u.Login)
	back("/app/security?github=linked")
}

// githubLogin: the account linked to the GitHub user logs in; none: one is made when the sign-up allows it
func (w *web) githubLogin(q *req, st ghState, u ghUser, x Settings, fail, back func(string)) {
	var acct *AccountRec
	w.s.store.Do(func(s *State) bool {
		for _, a := range s.Accounts {
			if a.GitHubID == u.ID {
				changed := a.GitHubLogin != u.Login // (renamed on GitHub)
				a.GitHubLogin = u.Login
				c := *a
				acct = &c
				return changed
			}
		}
		return false
	})
	if acct != nil {
		switch {
		case acct.Disabled != "":
			fail("err_disabled")
		case acct.Pending:
			fail("err_pending")
		default:
			w.startSession(q, acct.ID)
			back(st.next)
		}
		return
	}
	mode := w.signupMode()
	if mode == "off" {
		fail("err_github_no_account")
		return
	}
	if !w.s.lim.allow("websignup-ip:"+q.ip(), webSignupPerIP) {
		fail("err_rate")
		return
	}
	if !domainOK(u.Email, x.Domains) {
		fail("err_domain")
		return
	}
	invKey, invOK := w.invite(st.invite)
	if mode == "invite" && !invOK {
		fail(map[bool]string{true: "err_github_no_account", false: "err_invite"}[st.invite == ""])
		return
	}
	var id, bad string
	w.s.store.Do(func(s *State) bool {
		for _, a := range s.Accounts {
			if u.Email != "" && strings.EqualFold(a.Email, u.Email) {
				bad = "err_github_email_taken" // (not linked by itself: its owner logs in and links GitHub)
				return false
			}
		}
		var inv *InviteRec
		if mode == "invite" {
			if inv = s.Invites[invKey]; inv == nil || inv.Left <= 0 {
				bad = "err_invite"
				return false
			}
		}
		var err error
		if id, err = makeAccount(s, ghLogin(s, u.Login), u.Name, u.Email, "", false); err != nil {
			bad = "err_github_failed"
			return false
		}
		a := s.Accounts[id]
		a.GitHubID, a.GitHubLogin, a.Verified = u.ID, u.Login, u.Email != ""
		newcomer(s, id, x)
		if inv != nil {
			inv.Left--
			inv.Used++
		}
		return true
	})
	if bad != "" {
		fail(bad)
		return
	}
	w.s.logf("web: account %s signed up with GitHub %s (%s)", id, u.Login, mode)
	if x.Approval {
		fail("err_pending")
		return
	}
	w.startSession(q, id)
	back("/app")
}

// ghLogin: a free login name for a GitHub user's new account (its GitHub login, else with -gh, -gh2… after it)
func ghLogin(st *State, gh string) string {
	base := gh
	if len(base) < 3 {
		base = "gh-" + base
	}
	for i := 1; ; i++ {
		l := base
		if i == 2 {
			l = base + "-gh"
		} else if i > 2 {
			l = base + "-gh" + strconv.Itoa(i-1)
		}
		if !loginTaken(st, l) {
			return l
		}
	}
}

func (w *web) githubUnlink(q *req) {
	if q.acct.PwHash == "" || w.s.settings().PasswordOff { // (GitHub is its only way in)
		q.fail(http.StatusConflict, "err_github_needed")
		return
	}
	acct := q.acct.ID
	w.s.store.Do(func(st *State) bool {
		if a := st.Accounts[acct]; a != nil && a.GitHubID != "" {
			a.GitHubID, a.GitHubLogin = "", ""
			return true
		}
		return false
	})
	q.ok(nil)
}

func (w *web) adminAuthSettings(q *req) {
	var d struct {
		GitHubOn          bool   `json:"github_on"`
		ClientID          string `json:"client_id"`
		Secret            string `json:"secret"` // "" keep the saved one
		PasswordLoginOff  bool   `json:"password_login_off"`
		PasswordSignupOff bool   `json:"password_signup_off"`
	}
	if !q.body(&d) {
		return
	}
	d.ClientID, d.Secret = strings.TrimSpace(d.ClientID), strings.TrimSpace(d.Secret)
	if len(d.ClientID) > 100 || len(d.Secret) > 200 || strings.ContainsAny(d.ClientID+d.Secret, " \t\r\n") {
		q.fail(http.StatusBadRequest, "err_bad_request")
		return
	}
	bad := ""
	w.s.store.Do(func(st *State) bool {
		gh := st.Settings.GitHub
		gh.On, gh.ClientID = d.GitHubOn, d.ClientID
		if d.Secret != "" {
			gh.Secret = d.Secret
		}
		x := st.Settings
		x.GitHub = gh
		if d.PasswordLoginOff && !githubReady(x) {
			bad = "err_github_off" // (no way in left)
			return false
		}
		if a := st.Accounts[q.acct.ID]; d.PasswordLoginOff && (a == nil || a.GitHubID == "") {
			bad = "err_github_link_first" // (the admin itself locked out)
			return false
		}
		st.Settings.GitHub, st.Settings.PasswordOff, st.Settings.PasswordSignOff = gh, d.PasswordLoginOff, d.PasswordSignupOff
		return true
	})
	if bad != "" {
		q.fail(http.StatusBadRequest, bad)
		return
	}
	w.did(q, "settings_auth", fmt.Sprintf("github=%v password_login=%v password_signup=%v", d.GitHubOn, !d.PasswordLoginOff, !d.PasswordSignupOff))
	q.ok(nil)
}

// ---- GitHub's API ----

// ghUser: who logged in on GitHub; Email its primary verified address ("" none)
type ghUser struct {
	ID, Login, Name, Email string
}

func githubUser(cf GitHubConf, code, redirect string) (ghUser, error) {
	if code == "" || len(code) > 200 {
		return ghUser{}, errors.New("no code")
	}
	form := url.Values{"client_id": {cf.ClientID}, "client_secret": {cf.Secret}, "code": {code}, "redirect_uri": {redirect}}
	r, _ := http.NewRequest(http.MethodPost, githubToken, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	var tk struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Desc        string `json:"error_description"`
	}
	if err := ghDo(r, &tk); err != nil {
		return ghUser{}, fmt.Errorf("the token: %w", err)
	}
	if tk.AccessToken == "" {
		return ghUser{}, fmt.Errorf("the token: %s %s", tk.Error, tk.Desc)
	}
	api := func(path string, v any) error {
		r, _ := http.NewRequest(http.MethodGet, githubAPI+path, nil)
		r.Header.Set("Authorization", "Bearer "+tk.AccessToken)
		r.Header.Set("Accept", "application/vnd.github+json")
		return ghDo(r, v)
	}
	var me struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := api("/user", &me); err != nil {
		return ghUser{}, fmt.Errorf("the user: %w", err)
	}
	if me.ID <= 0 || me.Login == "" {
		return ghUser{}, errors.New("the user: no id")
	}
	u := ghUser{ID: strconv.FormatInt(me.ID, 10), Login: clip(me.Login, 64), Name: clip(strings.TrimSpace(me.Name), 64)}
	var ems []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if api("/user/emails", &ems) == nil { // (none: an account without an e-mail)
		for _, e := range ems {
			if e.Verified && okEmail(e.Email) && (u.Email == "" || e.Primary) {
				u.Email = clip(e.Email, 128)
			}
		}
	}
	return u, nil
}

func ghDo(r *http.Request, v any) error {
	r.Header.Set("User-Agent", "ycode-platform")
	resp, err := githubHTTP.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, ghBodyMax))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", resp.Status, clip(string(b), 200))
	}
	return json.Unmarshal(b, v)
}
