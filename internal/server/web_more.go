package server

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The API of the sign-up settings (e-mail verification, password reset, domains, approval, the human check), plans
// and subscriptions, and claim codes (ycode platform.md "网页").

func (w *web) moreRoutes(h func(string, func(*req))) {
	h("GET /api/captcha", w.captcha)
	h("POST /api/verify", w.verify)
	h("POST /api/verify/resend", w.verifyResend)
	h("POST /api/reset/request", w.resetRequest)
	h("POST /api/reset", w.resetPassword)
	h("GET /api/plans", w.publicPlans)
	h("GET /api/account/plan", w.user(w.accountPlan))
	h("POST /api/account/claims", w.user(w.newClaim))
	h("GET /api/admin/plans", w.admin(w.adminPlans))
	h("POST /api/admin/plans", w.admin(w.adminPlanSave))
	h("POST /api/admin/plans/{level}/delete", w.admin(w.adminPlanDelete))
	h("POST /api/admin/accounts/{id}/subscription", w.admin(w.adminSubscription))
	h("GET /api/admin/subscriptions", w.admin(w.adminSubLog))
	h("POST /api/admin/settings/signup", w.admin(w.adminSignupSettings))
	h("POST /api/admin/settings/smtp", w.admin(w.adminSMTP))
	h("POST /api/admin/settings/smtp/test", w.admin(w.adminSMTPTest))
}

// base: the site's address as the browser sees it (for links in mail)
func (w *web) base(q *req) string {
	if o := q.r.Header.Get("Origin"); strings.HasPrefix(o, "http") {
		return strings.TrimSuffix(o, "/")
	}
	scheme := "https"
	if !w.secure(q.r) {
		scheme = "http"
	}
	return scheme + "://" + q.r.Host
}

func langOf(r *http.Request) string {
	if l := r.Header.Get("X-Lang"); l == "zh" || l == "en" {
		return l
	}
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "zh") {
		return "zh"
	}
	return "en"
}

// ---- the human check ----

type powIn struct {
	Challenge string `json:"challenge"`
	Nonce     string `json:"nonce"`
}

func (w *web) captcha(q *req) {
	ch, bits := w.s.pow.challenge()
	q.ok(obj{"challenge": ch, "bits": bits})
}

// powOK: when the check is wanted, the request carries a solved one (else answered: err_captcha)
func (w *web) powOK(q *req, wanted bool, p *powIn) bool {
	if !wanted {
		return true
	}
	if p == nil || !w.s.pow.check(p.Challenge, p.Nonce) {
		q.fail(http.StatusForbidden, "err_captcha")
		return false
	}
	return true
}

// ---- sign-up's checks ----

func domainOK(email string, domains []string) bool {
	if len(domains) == 0 {
		return true
	}
	at := strings.LastIndexByte(email, '@')
	if at < 0 {
		return false
	}
	d := strings.ToLower(email[at+1:])
	for _, x := range domains {
		x = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(x), "@"))
		if x != "" && (d == x || strings.HasSuffix(d, "."+x)) {
			return true
		}
	}
	return false
}

// emailWanted: sign-up asks for an e-mail address (it is verified, or the domains are limited)
func emailWanted(x Settings) bool { return (x.EmailVerify && mailReady(x.SMTP)) || len(x.Domains) > 0 }

// ---- verification, reset ----

func (w *web) verify(q *req) {
	var d struct{ Token string }
	if !q.body(&d) {
		return
	}
	acct := w.s.takeToken("verify", d.Token)
	if acct == "" {
		q.fail(http.StatusBadRequest, "err_token")
		return
	}
	pending := false
	w.s.store.Do(func(st *State) bool {
		if a := st.Accounts[acct]; a != nil {
			a.Verified, pending = true, a.Pending
			return true
		}
		return false
	})
	if pending {
		q.ok(obj{"pending": true})
		return
	}
	q.ok(obj{"csrf": w.startSession(q, acct)})
}

// loginAccount: the account a login name or e-mail names ("" none)
func loginAccount(st *State, login string) string {
	login = strings.TrimSpace(login)
	for _, a := range st.Accounts {
		if strings.EqualFold(a.Login, login) || (a.Email != "" && strings.EqualFold(a.Email, login)) {
			return a.ID
		}
	}
	return ""
}

func (w *web) verifyResend(q *req) {
	var d struct {
		Login string `json:"login"`
		Pow   *powIn `json:"pow"`
	}
	if !q.body(&d) || !w.powOK(q, w.s.settings().Captcha, d.Pow) {
		return
	}
	acct := ""
	w.s.store.Do(func(st *State) bool {
		if id := loginAccount(st, d.Login); id != "" && !st.Accounts[id].Verified {
			acct = id
		}
		return false
	})
	if acct != "" {
		if err := w.s.mailLink("verify", acct, w.base(q), langOf(q.r)); err != nil && err != errRate {
			w.s.logf("web: verification mail to account %s: %v", acct, err)
		}
	}
	q.ok(nil) // (the same answer whether or not there is such an account)
}

func (w *web) resetRequest(q *req) {
	var d struct {
		Login string `json:"login"`
		Pow   *powIn `json:"pow"`
	}
	if !q.body(&d) || !w.powOK(q, w.s.settings().Captcha, d.Pow) {
		return
	}
	if w.s.settings().PasswordOff {
		q.fail(http.StatusForbidden, "err_password_off")
		return
	}
	if !mailReady(w.s.settings().SMTP) {
		q.fail(http.StatusServiceUnavailable, "err_mail_off")
		return
	}
	acct := ""
	w.s.store.Do(func(st *State) bool { acct = loginAccount(st, d.Login); return false })
	if acct != "" {
		if err := w.s.mailLink("reset", acct, w.base(q), langOf(q.r)); err != nil && err != errRate {
			w.s.logf("web: reset mail to account %s: %v", acct, err)
		}
	}
	q.ok(nil)
}

func (w *web) resetPassword(q *req) {
	var d struct{ Token, Password string }
	if !q.body(&d) {
		return
	}
	if len(d.Password) < 8 {
		q.fail(http.StatusBadRequest, "err_pw_short")
		return
	}
	acct := w.s.takeToken("reset", d.Token)
	if acct == "" {
		q.fail(http.StatusBadRequest, "err_token")
		return
	}
	w.s.setPassword(acct, d.Password)
	w.s.endAccountSessions(acct, "")
	w.s.store.Do(func(st *State) bool { // (the link came to its e-mail: it is confirmed)
		if a := st.Accounts[acct]; a != nil && !a.Verified {
			a.Verified = true
			return true
		}
		return false
	})
	q.ok(nil)
}

// ---- plans ----

type planOut struct {
	PlanRec
	Accounts  int      `json:"accounts,omitempty"`   // (the console's: accounts on it now)
	ForLogins []string `json:"for_logins,omitempty"` // a custom plan's accounts by login (groups.go)
}

func (w *web) publicPlans(q *req) {
	var out []planView
	w.s.store.Do(func(st *State) bool { out = plansFor(st, "", -1); return false })
	q.ok(obj{"plans": out, "contact": w.s.settings().Contact, "pay": false})
}

func (w *web) accountPlan(q *req) {
	acct := q.acct.ID
	var plans []planView
	var hist []UsagePeriod
	var subs []SubRec
	w.s.store.Do(func(st *State) bool {
		a := st.Accounts[acct]
		mine, _ := planOf(st, a, nowS())
		plans = plansFor(st, acct, mine.Level)
		if u, _ := usageOf(st, acct, nowS()); u != nil {
			hist = u.Hist
		}
		for i := len(st.SubLog) - 1; i >= 0 && len(subs) < 20; i-- {
			if st.SubLog[i].Acct == acct {
				r := st.SubLog[i]
				r.By = "" // (who in the console: not the user's business)
				subs = append(subs, r)
			}
		}
		return false
	})
	if hist == nil {
		hist = []UsagePeriod{}
	}
	if subs == nil {
		subs = []SubRec{}
	}
	hosts := 0
	w.s.store.Do(func(st *State) bool {
		for _, r := range st.Nodes {
			if r.Owner == acct && r.Kind != kindDesk {
				hosts++
			}
		}
		return false
	})
	q.ok(obj{"plan": w.s.planData(acct), "plans": plans, "history": hist, "subs": subs, "contact": w.s.settings().Contact,
		"pay": false, "hosts": hosts})
}

func (w *web) adminPlans(q *req) {
	var out []planOut
	w.s.store.Do(func(st *State) bool {
		count := map[int]int{}
		now := nowS()
		for _, a := range st.Accounts {
			p, _ := planOf(st, a, now)
			count[p.Level]++
		}
		seen0 := false
		for _, p := range st.Plans {
			if p.Level == 0 {
				seen0 = true
			}
			x := planOut{PlanRec: *p, Accounts: count[p.Level], ForLogins: forLogins(st, p)}
			x.Scope = planScope(p)
			out = append(out, x)
		}
		if !seen0 {
			out = append(out, planOut{PlanRec: freePlan(), Accounts: count[0]})
		}
		return false
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Level < out[j].Level })
	q.ok(obj{"plans": out, "default_level": w.s.settings().DefaultLevel})
}

func (w *web) adminPlanSave(q *req) {
	var d struct {
		PlanRec
		ForLogins []string `json:"for_logins"`
	}
	if !q.body(&d) {
		return
	}
	p := d.PlanRec
	p.Name = clip(strings.TrimSpace(p.Name), 40)
	p.Desc = clip(strings.TrimSpace(p.Desc), 300)
	p.Tiers = nil
	if p.Level < 0 || p.Level > 99 || p.Name == "" || p.MonthlyBytes < 0 || p.RelayKbps < 0 || p.MaxHosts < 0 || len(p.Prices) > 12 {
		q.fail(http.StatusBadRequest, "err_bad_request")
		return
	}
	for i := range p.Prices {
		x := &p.Prices[i]
		x.Currency = strings.ToUpper(clip(strings.TrimSpace(x.Currency), 3))
		if x.Months < 1 || x.Months > 120 || x.Amount < 0 || len(x.Currency) != 3 {
			q.fail(http.StatusBadRequest, "err_bad_request")
			return
		}
	}
	if p.Level == 0 {
		p.Off = false // (the free level is always there)
		p.Prices = nil
	}
	if p.Off && p.Level != 0 && p.Level == w.s.settings().DefaultLevel {
		q.fail(http.StatusConflict, "err_plan_default") // (new accounts get it: it cannot be off)
		return
	}
	if len(p.Models) > modelTermsMax {
		q.fail(http.StatusBadRequest, "err_bad_request")
		return
	}
	for m, t := range p.Models {
		if m == "" || len(m) > 32 || t.MonthlyBytes < 0 || t.RelayKbps < 0 {
			q.fail(http.StatusBadRequest, "err_bad_request")
			return
		}
	}
	var missing []string
	w.s.store.Do(func(st *State) bool {
		if p.Models == nil { // (a form without them: the per-model terms kept)
			if old := st.Plans[strconv.Itoa(p.Level)]; old != nil {
				p.Models = old.Models
			}
		}
		missing = planScopeSave(st, &p, d.ForLogins)
		st.Plans[strconv.Itoa(p.Level)] = &p
		return true
	})
	w.did(q, "plan_save", strconv.Itoa(p.Level))
	if missing == nil {
		missing = []string{}
	}
	q.ok(obj{"ok": true, "missing": missing})
}

func (w *web) adminPlanDelete(q *req) {
	level := q.r.PathValue("level")
	n, _ := strconv.Atoi(level)
	if n == 0 {
		q.fail(http.StatusConflict, "err_free_plan")
		return
	}
	if n == w.s.settings().DefaultLevel {
		q.fail(http.StatusConflict, "err_plan_default") // (new accounts get it: set another first)
		return
	}
	busy, ok := false, false
	w.s.store.Do(func(st *State) bool {
		for _, a := range st.Accounts {
			if a.Level == n && (a.LevelUntil == 0 || a.LevelUntil > nowS()) {
				busy = true
				return false
			}
		}
		if st.Plans[level] != nil {
			delete(st.Plans, level)
			ok = true
		}
		return ok
	})
	if busy {
		q.fail(http.StatusConflict, "err_plan_busy")
		return
	}
	if !ok {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	w.did(q, "plan_delete", level)
	q.ok(nil)
}

func (w *web) adminSubscription(q *req) {
	var d struct {
		Level int    `json:"level"`
		Until int64  `json:"until"`
		Note  string `json:"note"`
		Force bool   `json:"force"` // a custom plan for others: given anyway
	}
	if !q.body(&d) {
		return
	}
	id := q.r.PathValue("id")
	notFor := false
	w.s.store.Do(func(st *State) bool {
		if p := st.Plans[strconv.Itoa(d.Level)]; p != nil && planScope(p) == scopeCustom && !planFor(st, p, id) {
			notFor = true
		}
		return false
	})
	if notFor && !d.Force {
		q.fail(http.StatusConflict, "err_plan_not_for")
		return
	}
	if d.Until != 0 && d.Until <= nowS() {
		q.fail(http.StatusBadRequest, "err_until")
		return
	}
	switch err := w.s.setSubscription(id, d.Level, d.Until, q.acct.ID, d.Note); err {
	case nil:
		w.did(q, "subscription", id+" level "+strconv.Itoa(d.Level))
		q.ok(nil)
	case errNoPlan:
		q.fail(http.StatusBadRequest, "err_no_plan")
	default:
		q.fail(http.StatusNotFound, "err_not_found")
	}
}

func (w *web) adminSubLog(q *req) {
	type row struct {
		SubRec
		Login   string `json:"login"`
		ByLogin string `json:"by_login"`
	}
	rows := []row{}
	f := strings.ToLower(strings.TrimSpace(q.r.URL.Query().Get("q")))
	w.s.store.Do(func(st *State) bool {
		for i := len(st.SubLog) - 1; i >= 0; i-- { // (the log keeps subLogMax: plans.go)
			r := row{SubRec: st.SubLog[i]}
			if a := st.Accounts[r.Acct]; a != nil {
				r.Login = a.Login
			}
			if a := st.Accounts[r.By]; a != nil {
				r.ByLogin = a.Login
			}
			if f != "" && !strings.Contains(strings.ToLower(r.Login+" "+r.Note+" "+r.Source), f) {
				continue
			}
			rows = append(rows, r)
		}
		return false
	})
	q.ok(paged(q, rows, nil))
}

// ---- claim codes ----

func (w *web) newClaim(q *req) {
	allowed := true
	w.s.store.Do(func(st *State) bool { allowed = w.s.hostsAllowed(st, q.acct.ID, 0); return false })
	if !allowed {
		q.fail(http.StatusConflict, "err_plan_limit")
		return
	}
	if !w.s.lim.allow("claimnew:"+q.acct.ID, rate{5, 12 * time.Minute}) {
		q.fail(http.StatusTooManyRequests, "err_rate")
		return
	}
	code, exp := w.s.makeClaim(q.acct.ID)
	q.ok(obj{"code": code, "expires": exp})
}

// ---- the console's settings ----

func (w *web) adminSignupSettings(q *req) {
	var d struct {
		Signup       string   `json:"signup"`
		EmailVerify  bool     `json:"email_verify"`
		Approval     bool     `json:"approval"`
		Domains      []string `json:"domains"`
		DefaultLevel int      `json:"default_level"`
		Captcha      bool     `json:"captcha"`
		Contact      string   `json:"contact"`
	}
	if !q.body(&d) {
		return
	}
	if d.Signup != "off" && d.Signup != "invite" && d.Signup != "open" || len(d.Domains) > 50 {
		q.fail(http.StatusBadRequest, "err_bad_request")
		return
	}
	var doms []string
	for _, x := range d.Domains {
		x = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(x), "@"))
		if x != "" && len(x) <= 100 && !strings.ContainsAny(x, " /@") {
			doms = append(doms, x)
		}
	}
	bad := ""
	w.s.store.Do(func(st *State) bool {
		if d.EmailVerify && !mailReady(st.Settings.SMTP) {
			bad = "err_mail_off"
			return false
		}
		if d.DefaultLevel != 0 && (st.Plans[strconv.Itoa(d.DefaultLevel)] == nil || st.Plans[strconv.Itoa(d.DefaultLevel)].Off) {
			bad = "err_no_plan"
			return false
		}
		x := &st.Settings
		x.Signup, x.EmailVerify, x.Approval, x.Domains, x.DefaultLevel, x.Captcha = d.Signup, d.EmailVerify, d.Approval, doms, d.DefaultLevel, d.Captcha
		x.Contact = clip(strings.TrimSpace(d.Contact), 300)
		return true
	})
	if bad != "" {
		q.fail(http.StatusBadRequest, bad)
		return
	}
	w.did(q, "settings_signup", d.Signup)
	q.ok(nil)
}

func (w *web) adminSMTP(q *req) {
	var d SMTPConf
	if !q.body(&d) {
		return
	}
	d.Host, d.From, d.User = strings.TrimSpace(d.Host), strings.TrimSpace(d.From), strings.TrimSpace(d.User)
	if d.TLS != "" && d.TLS != "starttls" && d.TLS != "tls" && d.TLS != "none" || d.Port < 0 || d.Port > 65535 || len(d.Host) > 200 || len(d.From) > 200 {
		q.fail(http.StatusBadRequest, "err_bad_request")
		return
	}
	w.s.store.Do(func(st *State) bool {
		if d.Pass == "" { // (empty: keep the one there)
			d.Pass = st.Settings.SMTP.Pass
		}
		st.Settings.SMTP = d
		if !mailReady(d) {
			st.Settings.EmailVerify = false
		}
		return true
	})
	w.did(q, "settings_smtp", d.Host)
	q.ok(nil)
}

func (w *web) adminSMTPTest(q *req) {
	var d struct{ To string }
	if !q.body(&d) {
		return
	}
	name := w.s.keys.Name
	lang := langOf(q.r)
	if err := w.s.sendMail(strings.TrimSpace(d.To), fmt.Sprintf(mailT(lang, "test_subject"), name), fmt.Sprintf(mailT(lang, "test_body"), name)); err != nil {
		jsonOut(q.w, http.StatusBadGateway, obj{"error": "err_mail_failed", "detail": clip(err.Error(), 300)})
		return
	}
	q.ok(nil)
}
