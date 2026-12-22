package server

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// The users' API: who is logged in, log in, sign up, the account (its
// computers and their share codes, the computers it is logged in on, its web
// sessions, its password and profile).

type meUser struct {
	ID    string `json:"id"`
	Login string `json:"login"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Admin bool   `json:"admin"`
	Fresh bool   `json:"fresh"` // logged in recently enough for the console
	// its GitHub login ("" none linked), whether it has a password
	GitHub      string `json:"github"`
	HasPassword bool   `json:"has_password"`
}

func (w *web) me(q *req) {
	x := w.s.settings()
	out := obj{"platform": obj{"name": w.s.keys.Name, "link": w.platformLink()}, "signup": w.signupMode(), "user": nil, "csrf": "",
		"email_wanted": emailWanted(x), "email_verify": x.EmailVerify && mailReady(x.SMTP), "reset": mailReady(x.SMTP),
		"captcha_signup": x.Captcha, "captcha_login": w.s.pow.needed(q.ip()), "domains": x.Domains, "contact": x.Contact,
		"auth": obj{"password_login": !x.PasswordOff, "password_signup": !x.PasswordSignOff, "github": githubReady(x)}}
	if q.in() {
		out["user"] = meUser{ID: q.acct.ID, Login: q.acct.Login, Name: q.acct.Name, Email: q.acct.Email, Admin: q.acct.Admin,
			Fresh: nowS()-q.sess.Created < int64(adminFresh.Seconds()), GitHub: q.acct.GitHubLogin, HasPassword: q.acct.PwHash != ""}
		out["csrf"] = q.sess.CSRF
	}
	q.ok(out)
}

func (w *web) login(q *req) {
	var d struct {
		Login, Password string
		Pow             *powIn `json:"pow"`
	}
	if !q.body(&d) {
		return
	}
	if w.s.settings().PasswordOff {
		q.fail(http.StatusForbidden, "err_password_off")
		return
	}
	login := strings.TrimSpace(d.Login)
	if !w.s.lim.allow("weblogin-ip:"+q.ip(), webLoginPerIP) || !w.s.lim.allow("weblogin:"+strings.ToLower(login), webLoginPerLogin) {
		q.fail(http.StatusTooManyRequests, "err_rate")
		return
	}
	if !w.powOK(q, w.s.pow.needed(q.ip()), d.Pow) { // (after loginFailsN failures from this address)
		return
	}
	var acct *AccountRec
	w.s.store.Do(func(st *State) bool {
		if id := loginAccount(st, login); id != "" {
			c := *st.Accounts[id]
			acct = &c
		}
		return false
	})
	if acct == nil || !checkPassword(acct.PwHash, d.Password) {
		w.s.pow.failed(q.ip())
		q.fail(http.StatusUnauthorized, "err_credentials")
		return
	}
	w.s.pow.cleared(q.ip())
	switch {
	case acct.Disabled != "":
		q.fail(http.StatusForbidden, "err_disabled")
		return
	case acct.Pending:
		q.fail(http.StatusForbidden, "err_pending")
		return
	case acct.Email != "" && !acct.Verified && w.s.verifyRequired():
		q.fail(http.StatusForbidden, "err_unverified")
		return
	}
	csrf := w.startSession(q, acct.ID)
	q.ok(obj{"csrf": csrf})
}

func (w *web) logout(q *req) {
	w.endSession(q)
	q.ok(nil)
}

// invite: the invite a token names, when it can still be used (its key)
func (w *web) invite(tok string) (string, bool) {
	if tok == "" || len(tok) > 100 {
		return "", false
	}
	h, ok := hashToken(tok), false
	w.s.store.Do(func(st *State) bool {
		inv := st.Invites[h]
		ok = inv != nil && inv.Left > 0 && (inv.Expires == 0 || inv.Expires > nowS())
		return false
	})
	return h, ok
}

func (w *web) inviteCheck(q *req) {
	_, ok := w.invite(q.r.URL.Query().Get("code"))
	q.ok(obj{"valid": ok, "signup": w.signupMode()})
}

func (w *web) signup(q *req) {
	var d struct {
		Invite, Login, Name, Email, Password string
		Pow                                  *powIn `json:"pow"`
	}
	if !q.body(&d) {
		return
	}
	mode := w.signupMode()
	x := w.s.settings()
	if mode == "off" {
		q.fail(http.StatusForbidden, "err_signup_off")
		return
	}
	if x.PasswordSignOff { // (GitHub's sign-up only)
		q.fail(http.StatusForbidden, "err_password_signup_off")
		return
	}
	if !w.s.lim.allow("websignup-ip:"+q.ip(), webSignupPerIP) {
		q.fail(http.StatusTooManyRequests, "err_rate")
		return
	}
	if !w.powOK(q, x.Captcha, d.Pow) {
		return
	}
	d.Email = strings.TrimSpace(d.Email)
	if emailWanted(x) && !okEmail(d.Email) || d.Email != "" && !okEmail(d.Email) {
		q.fail(http.StatusBadRequest, "err_email")
		return
	}
	if !domainOK(d.Email, x.Domains) {
		q.fail(http.StatusForbidden, "err_domain")
		return
	}
	emailTaken := false
	w.s.store.Do(func(st *State) bool {
		for _, a := range st.Accounts {
			if d.Email != "" && strings.EqualFold(a.Email, d.Email) {
				emailTaken = true
			}
		}
		return false
	})
	if emailTaken {
		q.fail(http.StatusConflict, "err_email_taken")
		return
	}
	invKey, ok := w.invite(d.Invite)
	if mode == "invite" && !ok {
		q.fail(http.StatusForbidden, "err_invite")
		return
	}
	var id string
	var err error
	w.s.store.Do(func(st *State) bool {
		if mode == "invite" {
			inv := st.Invites[invKey]
			if inv == nil || inv.Left <= 0 {
				err = errInviteGone
				return false
			}
			if id, err = newAccount(st, d.Login, d.Name, d.Email, d.Password, false); err != nil {
				return false
			}
			inv.Left--
			inv.Used++
			return true
		}
		id, err = newAccount(st, d.Login, d.Name, d.Email, d.Password, false)
		return err == nil
	})
	switch err {
	case nil:
	case errLoginTaken:
		q.fail(http.StatusConflict, "err_login_taken")
		return
	case errLoginBad:
		q.fail(http.StatusBadRequest, "err_login_bad")
		return
	case errPwShort:
		q.fail(http.StatusBadRequest, "err_pw_short")
		return
	default:
		q.fail(http.StatusForbidden, "err_invite")
		return
	}
	verify := x.EmailVerify && mailReady(x.SMTP)
	w.s.store.Do(func(st *State) bool { newcomer(st, id, x); return true })
	w.s.logf("web: account %s signed up (%s)", id, mode)
	if verify {
		if err := w.s.mailLink("verify", id, w.base(q), langOf(q.r)); err != nil {
			w.s.logf("web: verification mail to account %s: %v", id, err)
		}
		q.ok(obj{"verify_sent": true, "pending": x.Approval})
		return
	}
	if x.Approval {
		q.ok(obj{"pending": true})
		return
	}
	csrf := w.startSession(q, id)
	q.ok(obj{"csrf": csrf})
}

// newcomer: a new account's starting state (approval, the default plan; under the store's lock)
func newcomer(st *State, id string, x Settings) {
	if a := st.Accounts[id]; a != nil {
		a.Pending = x.Approval
		if x.DefaultLevel > 0 && st.Plans[strconv.Itoa(x.DefaultLevel)] != nil {
			a.Level, a.LevelStart = x.DefaultLevel, nowS()
			st.SubLog = appendSub(st.SubLog, SubRec{At: nowS(), Acct: id, Level: x.DefaultLevel, Start: nowS(), Source: "signup"})
		}
	}
}

// ---- the account ----

type shareRow struct {
	Locator string `json:"locator"`
	Expires int64  `json:"expires"`
	Uses    int    `json:"uses"`
}

type devRow struct {
	Number   uint64     `json:"number"`
	Name     string     `json:"name"`
	Host     string     `json:"host"`
	Model    string     `json:"model"`
	Enrolled int64      `json:"enrolled"`
	LastSeen int64      `json:"last_seen"`
	Online   bool       `json:"online"`
	Since    int64      `json:"since,omitempty"`
	IP       string     `json:"ip,omitempty"`
	Shares   []shareRow `json:"shares"`
}

type termRow struct {
	FP     string `json:"fp"`
	What   string `json:"what"`
	Number uint64 `json:"number"` // the node it is, 0 a client (a phone, a console)
	Online bool   `json:"online"`
}

type sessRow struct {
	ID      string `json:"id"` // the hash's first 12 hex
	Current bool   `json:"current"`
	Created int64  `json:"created"`
	Last    int64  `json:"last"`
	IP      string `json:"ip"`
	UA      string `json:"ua"`
}

func hostName(r *NodeRec) string {
	var h struct {
		Hostname string `json:"hostname"`
	}
	jsonUnmarshal([]byte(r.Host), &h)
	return h.Hostname
}

// mine: the account's computers, their share codes, its terminals and web sessions
func (w *web) mine(acct, current string) ([]devRow, []termRow, []sessRow) {
	devs, terms, sess := []devRow{}, []termRow{}, []sessRow{}
	w.s.store.Do(func(st *State) bool {
		for _, r := range sortedNodes(st, func(r *NodeRec) bool { return r.Owner == acct && r.Kind != kindDesk }) { // (a desk node goes with its computer)
			d := devRow{Number: r.Number, Name: r.Name, Host: hostName(&r), Model: r.Model, Enrolled: r.Enrolled, LastSeen: r.LastSeen, Shares: []shareRow{}}
			for _, sh := range st.Shares {
				if sh.Node == strconv.FormatUint(r.Number, 10) && (sh.Expires == 0 || sh.Expires > nowS()) {
					d.Shares = append(d.Shares, shareRow{sh.Locator, sh.Expires, sh.Uses})
				}
			}
			sort.Slice(d.Shares, func(i, j int) bool { return d.Shares[i].Expires < d.Shares[j].Expires })
			devs = append(devs, d)
		}
		if a := st.Accounts[acct]; a != nil {
			for fp := range a.Terminals {
				t, desk := termRow{FP: fp}, false
				for _, r := range st.Nodes {
					if nodeFP(r) == fp {
						desk = r.Kind == kindDesk
						t.Number, t.What = r.Number, r.Name
						if t.What == "" {
							t.What = hostName(r)
						}
					}
				}
				if !desk {
					terms = append(terms, t)
				}
			}
		}
		for h, s := range st.WebSessions {
			if s.Account == acct {
				sess = append(sess, sessRow{ID: h[:12], Current: h == current, Created: s.Created, Last: s.Last, IP: s.IP, UA: s.UA})
			}
		}
		return false
	})
	for i := range devs {
		if o, ok := w.s.onlineNode(devs[i].Number); ok {
			devs[i].Online, devs[i].Since, devs[i].IP = true, o.Since.Unix(), o.IP
		}
	}
	w.s.mu.Lock()
	for i := range terms {
		n, _ := strconv.ParseUint(terms[i].FP, 10, 64)
		for _, c := range w.s.nodes {
			terms[i].Online = terms[i].Online || c.fp == n
		}
		for _, c := range w.s.clients {
			terms[i].Online = terms[i].Online || c.fp == n
		}
	}
	w.s.mu.Unlock()
	sort.Slice(terms, func(i, j int) bool { return terms[i].What > terms[j].What })
	sort.Slice(sess, func(i, j int) bool { return sess[i].Last > sess[j].Last })
	return devs, terms, sess
}

// accountSummaryMax: the devices, terminals and sessions GET /api/account carries at most (the overview; the whole
// lists page by page: GET /api/account/list/{kind})
const accountSummaryMax = 50

func (w *web) account(q *req) {
	devs, terms, sess := w.mine(q.acct.ID, q.sessID)
	online, shares := 0, 0
	for _, d := range devs {
		if d.Online {
			online++
		}
		shares += len(d.Shares)
	}
	counts := obj{"devices": len(devs), "online": online, "shares": shares, "terminals": len(terms), "sessions": len(sess)}
	q.ok(obj{"devices": devs[:min(len(devs), accountSummaryMax)], "terminals": terms[:min(len(terms), accountSummaryMax)],
		"sessions": sess[:min(len(sess), accountSummaryMax)], "counts": counts, "plan": w.s.planData(q.acct.ID)})
}

// GET /api/account/list/{kind}: the account's computers (devices), their share codes (shares), where it is logged in
// (terminals) and its web sessions (sessions), paged (docs/web.md)
func (w *web) accountList(q *req) {
	devs, terms, sess := w.mine(q.acct.ID, q.sessID)
	switch q.r.PathValue("kind") {
	case "devices":
		q.ok(paged(q, devs, nil))
	case "shares":
		type row struct {
			shareRow
			Number uint64 `json:"number"`
			Name   string `json:"name"`
		}
		rows := []row{}
		for _, d := range devs {
			for _, s := range d.Shares {
				rows = append(rows, row{shareRow: s, Number: d.Number, Name: map[bool]string{true: d.Name, false: d.Host}[d.Name != ""]})
			}
		}
		q.ok(paged(q, rows, nil))
	case "terminals":
		q.ok(paged(q, terms, nil))
	case "sessions":
		q.ok(paged(q, sess, nil))
	default:
		q.fail(http.StatusNotFound, "err_not_found")
	}
}

func pathNum(q *req, k string) uint64 { n, _ := strconv.ParseUint(q.r.PathValue(k), 10, 64); return n }

func (w *web) deviceRename(q *req) {
	var d struct{ Name string }
	if !q.body(&d) {
		return
	}
	if !w.s.renameDevice(q.acct.ID, pathNum(q, "num"), d.Name) {
		q.fail(http.StatusBadRequest, "err_name")
		return
	}
	q.ok(nil)
}

func (w *web) deviceRemove(q *req) {
	if !w.s.removeDevice(q.acct.ID, pathNum(q, "num")) {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	q.ok(nil)
}

func (w *web) shareDelete(q *req) {
	if !w.s.deleteShare(q.acct.ID, q.r.PathValue("loc")) {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	q.ok(nil)
}

func (w *web) terminalSignout(q *req) {
	if !w.s.signOutTerminal(q.acct.ID, q.r.PathValue("fp")) {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	q.ok(nil)
}

func (w *web) sessionSignout(q *req) {
	which := q.r.PathValue("id") // a session's first 12 hex, or "others"
	acct, cur := q.acct.ID, q.sessID
	w.s.store.Do(func(st *State) bool {
		for h, s := range st.WebSessions {
			if s.Account == acct && h != cur && (which == "others" || (len(which) == 12 && strings.HasPrefix(h, which))) {
				delete(st.WebSessions, h)
			}
		}
		return true
	})
	q.ok(nil)
}

func (w *web) password(q *req) {
	var d struct{ Old, New string }
	if !q.body(&d) {
		return
	}
	if q.acct.PwHash != "" && !checkPassword(q.acct.PwHash, d.Old) { // (none yet, made by GitHub: its first one)
		q.fail(http.StatusForbidden, "err_old_pw")
		return
	}
	if err := w.s.setPassword(q.acct.ID, d.New); err != nil {
		q.fail(http.StatusBadRequest, "err_pw_short")
		return
	}
	w.s.endAccountSessions(q.acct.ID, q.sessID)
	q.ok(nil)
}

func (w *web) profile(q *req) {
	var d struct{ Name, Email string }
	if !q.body(&d) {
		return
	}
	name, email, acct := clip(strings.TrimSpace(d.Name), 64), clip(strings.TrimSpace(d.Email), 128), q.acct.ID
	w.s.store.Do(func(st *State) bool {
		if a := st.Accounts[acct]; a != nil {
			if name != "" {
				a.Name = name
			}
			a.Email = email
			return true
		}
		return false
	})
	q.ok(nil)
}
