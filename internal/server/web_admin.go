package server

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"ycode-platform/internal/npf"
)

// The console's API (/api/admin): an account with Admin, logged in within
// adminFresh. Every change is written to audit.jsonl.

// Lists (docs/web.md "lists"): paged on the server, never all at once. ?p= the page (1...), ?n= its size (20, 50 or
// 100: anything else is 20), ?sort= a key the list knows ("-" before it: descending). The answer: rows, page, size,
// total, pages, more.
const (
	pageSizeDef = 20
	pageSizeMax = 100
)

func (w *web) did(q *req, what, target string) { w.s.audit(q.acct.ID, what, target, q.ip()) }

func pageOf(q *req) int {
	p, _ := strconv.Atoi(q.r.URL.Query().Get("p"))
	if p < 1 {
		p = 1
	}
	return p
}

func sizeOf(q *req) int {
	switch n, _ := strconv.Atoi(q.r.URL.Query().Get("n")); n {
	case 20, 50, 100:
		return n
	}
	return pageSizeDef
}

// sortOf: the sort key asked for when it is one of keys (else def), and whether descending
func sortOf(q *req, def string, keys ...string) (string, bool) {
	s := q.r.URL.Query().Get("sort")
	desc := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for _, k := range keys {
		if s == k {
			return s, desc
		}
	}
	return strings.TrimPrefix(def, "-"), strings.HasPrefix(def, "-")
}

// paged: the list's page as the answer (the page past the end: the last one)
func paged[T any](q *req, all []T, extra obj) obj {
	n := sizeOf(q)
	if n > pageSizeMax {
		n = pageSizeMax
	}
	pages := (len(all) + n - 1) / n
	if pages < 1 {
		pages = 1
	}
	p := pageOf(q)
	if p > pages {
		p = pages
	}
	from := (p - 1) * n
	to := min(from+n, len(all))
	rows := all[from:to]
	if rows == nil {
		rows = []T{}
	}
	out := obj{"rows": rows, "page": p, "size": n, "total": len(all), "pages": pages, "more": to < len(all)}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func (w *web) adminStats(q *req) { q.ok(w.s.stats()) }

func (w *web) adminCalls(q *req) {
	f := strings.TrimSpace(q.r.URL.Query().Get("q"))
	all := w.s.recentCalls(f, 1000)
	if all == nil {
		all = []CallRecord{}
	}
	if n, _ := strconv.Atoi(q.r.URL.Query().Get("limit")); n > 0 && n < len(all) {
		all = all[:n]
	}
	q.ok(paged(q, all, nil))
}

// ---- devices ----

type adminDev struct {
	Number     uint64 `json:"number"`
	Name       string `json:"name"`
	Host       string `json:"host"`
	Model      string `json:"model"`
	Serial     string `json:"serial"`
	KeyGen     uint32 `json:"key_gen"`
	Enrolled   int64  `json:"enrolled"`
	LastSeen   int64  `json:"last_seen"`
	CertUntil  int64  `json:"cert_until"`
	Owner      string `json:"owner"`
	OwnerLogin string `json:"owner_login"`
	Disabled   string `json:"disabled"`
	FrozenTill int64  `json:"frozen_till"`
	Online     bool   `json:"online"`
	Kind       string `json:"kind"` // "desk": the desk node of the computer Of (desk.go)
	Of         uint64 `json:"of"`
}

func devOf(st *State, r *NodeRec) adminDev {
	d := adminDev{Number: r.Number, Name: r.Name, Host: hostName(r), Model: r.Model, Serial: r.Serial, KeyGen: r.KeyGen,
		Enrolled: r.Enrolled, LastSeen: r.LastSeen, CertUntil: r.CertUntil, Owner: r.Owner, Disabled: r.Disabled, FrozenTill: r.FrozenTill, Kind: r.Kind, Of: r.Of}
	if a := st.Accounts[r.Owner]; a != nil {
		d.OwnerLogin = a.Login
	}
	return d
}

func (w *web) adminDevices(q *req) {
	f := strings.TrimSpace(q.r.URL.Query().Get("q"))
	fl := strings.ToLower(f)
	all := []adminDev{}
	w.s.store.Do(func(st *State) bool {
		for _, r := range sortedNodes(st, nil) {
			d := devOf(st, &r)
			if f != "" && !strings.Contains(strconv.FormatUint(r.Number, 10), f) && !strings.Contains(strings.ToLower(r.Name), fl) &&
				!strings.Contains(strings.ToLower(d.Host), fl) && !strings.Contains(strings.ToLower(d.OwnerLogin), fl) {
				continue
			}
			all = append(all, d)
		}
		return false
	})
	res := paged(q, all, nil)
	rows := res["rows"].([]adminDev)
	for i := range rows {
		_, rows[i].Online = w.s.onlineNode(rows[i].Number)
	}
	q.ok(res)
}

func (w *web) adminDevice(q *req) {
	num := pathNum(q, "num")
	var d *adminDev
	shares := []shareRow{}
	w.s.store.Do(func(st *State) bool {
		r := st.Nodes[strconv.FormatUint(num, 10)]
		if r == nil {
			return false
		}
		x := devOf(st, r)
		d = &x
		for _, sh := range st.Shares {
			if sh.Node == strconv.FormatUint(num, 10) {
				shares = append(shares, shareRow{sh.Locator, sh.Expires, sh.Uses})
			}
		}
		return false
	})
	if d == nil {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	o, on := w.s.onlineNode(num)
	d.Online = on
	live := obj(nil)
	if on {
		live = obj{"ip": o.IP, "since": o.Since.Unix(), "app": o.App}
		if len(o.Nat) > 0 {
			n, _ := natOut(o.Nat)
			live["nat"], live["pub_proven"] = n, o.Pub
		}
	}
	calls := w.s.recentCalls(strconv.FormatUint(num, 10), 20)
	if calls == nil {
		calls = []CallRecord{}
	}
	q.ok(obj{"device": d, "live": live, "shares": shares, "calls": calls})
}

func (w *web) adminDeviceOp(q *req) {
	num := pathNum(q, "num")
	op := q.r.PathValue("op")
	var d struct{ Why, Name string }
	q.body(&d) // (optional: empty bodies are fine)
	ok := false
	switch op {
	case "disable":
		why := strings.TrimSpace(d.Why)
		if why == "" {
			why = "disabled by the operator"
		}
		ok = w.s.setNodeDisabled(num, clip(why, 200))
	case "enable":
		ok = w.s.setNodeDisabled(num, "")
	case "unfreeze":
		ok = w.s.unfreezeNode(num)
	case "clear-owner":
		ok = w.s.clearOwner(num)
	case "rename":
		ok = w.s.renameDevice("", num, d.Name)
	default:
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	if !ok {
		q.fail(http.StatusConflict, "err_nothing")
		return
	}
	w.did(q, "device_"+op, strconv.FormatUint(num, 10))
	q.ok(nil)
}

// ---- accounts ----

type adminAcct struct {
	ID         string `json:"id"`
	Login      string `json:"login"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	Created    int64  `json:"created"`
	Admin      bool   `json:"admin"`
	Disabled   string `json:"disabled"`
	Verified   bool   `json:"verified"`
	Pending    bool   `json:"pending"`
	Level      int    `json:"level"`
	PlanName   string `json:"plan"`
	LevelUntil int64  `json:"level_until"`
	Devices    int    `json:"devices"`
	Terminals  int    `json:"terminals"`
	BruteOff   bool   `json:"brute_off"`
	GitHub     string `json:"github"`
}

func acctOf(st *State, a *AccountRec, devices int) adminAcct {
	p, _ := planOf(st, a, nowS())
	return adminAcct{ID: a.ID, Login: a.Login, Name: a.Name, Email: a.Email, Created: a.Created, Admin: a.Admin, Disabled: a.Disabled,
		Verified: a.Verified, Pending: a.Pending, Level: p.Level, PlanName: p.Name, LevelUntil: a.LevelUntil, Devices: devices, Terminals: len(a.Terminals),
		BruteOff: a.BruteOff, GitHub: a.GitHubLogin}
}

func (w *web) adminAccounts(q *req) {
	f := strings.ToLower(strings.TrimSpace(q.r.URL.Query().Get("q")))
	status := q.r.URL.Query().Get("status") // pending, disabled, admin, unverified, or all
	all := []adminAcct{}
	w.s.store.Do(func(st *State) bool {
		count := map[string]int{}
		for _, r := range st.Nodes {
			if r.Owner != "" {
				count[r.Owner]++
			}
		}
		for _, a := range st.Accounts {
			if f != "" && !strings.Contains(strings.ToLower(a.Login), f) && !strings.Contains(strings.ToLower(a.Name), f) &&
				!strings.Contains(strings.ToLower(a.Email), f) && !strings.Contains(strings.ToLower(a.GitHubLogin), f) && a.ID != f {
				continue
			}
			if status == "pending" && !a.Pending || status == "disabled" && a.Disabled == "" || status == "admin" && !a.Admin ||
				status == "unverified" && (a.Verified || a.Email == "") {
				continue
			}
			all = append(all, acctOf(st, a, count[a.ID]))
		}
		return false
	})
	sort.Slice(all, func(i, j int) bool { // (newest first; the same second by login: a stable order across pages)
		if all[i].Created != all[j].Created {
			return all[i].Created > all[j].Created
		}
		return all[i].Login < all[j].Login
	})
	pending := 0
	w.s.store.Do(func(st *State) bool {
		for _, a := range st.Accounts {
			if a.Pending {
				pending++
			}
		}
		return false
	})
	q.ok(paged(q, all, obj{"pending": pending}))
}

func (w *web) adminAccountNew(q *req) {
	var d struct {
		Login, Name, Email, Password string
		Admin                        bool
	}
	if !q.body(&d) {
		return
	}
	var id string
	var err error
	w.s.store.Do(func(st *State) bool {
		id, err = newAccount(st, d.Login, d.Name, d.Email, d.Password, d.Admin)
		return err == nil
	})
	switch err {
	case nil:
		w.did(q, "account_new", id)
		q.ok(obj{"id": id})
	case errLoginTaken:
		q.fail(http.StatusConflict, "err_login_taken")
	case errLoginBad:
		q.fail(http.StatusBadRequest, "err_login_bad")
	default:
		q.fail(http.StatusBadRequest, "err_pw_short")
	}
}

func (w *web) adminAccount(q *req) {
	id := q.r.PathValue("id")
	var a *adminAcct
	w.s.store.Do(func(st *State) bool {
		if x := st.Accounts[id]; x != nil {
			n := 0
			for _, r := range st.Nodes {
				if r.Owner == id {
					n++
				}
			}
			c := acctOf(st, x, n)
			a = &c
		}
		return false
	})
	if a == nil {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	devs, terms, sess := w.mine(id, "")
	subs := []SubRec{}
	var hist []UsagePeriod
	w.s.store.Do(func(st *State) bool {
		for i := len(st.SubLog) - 1; i >= 0 && len(subs) < 50; i-- {
			if st.SubLog[i].Acct == id {
				subs = append(subs, st.SubLog[i])
			}
		}
		if u, _ := usageOf(st, id, nowS()); u != nil {
			hist = u.Hist
		}
		return false
	})
	if hist == nil {
		hist = []UsagePeriod{}
	}
	groups, plansForAcct := []string{}, []int{}
	w.s.store.Do(func(st *State) bool {
		groups = groupsOf(st, id)
		for _, p := range st.Plans {
			if planScope(p) == scopeCustom && planFor(st, p, id) {
				plansForAcct = append(plansForAcct, p.Level)
			}
		}
		sort.Ints(plansForAcct)
		return false
	})
	q.ok(obj{"account": a, "devices": devs, "terminals": terms, "sessions": sess, "self": id == q.acct.ID,
		"plan": w.s.planData(id), "subs": subs, "history": hist, "groups": groups, "plans_for": plansForAcct})
}

func (w *web) adminAccountOp(q *req) {
	id := q.r.PathValue("id")
	op := q.r.PathValue("op")
	var d struct{ Why string }
	q.body(&d)
	self := id == q.acct.ID
	if self && (op == "disable" || op == "unadmin" || op == "delete") {
		q.fail(http.StatusConflict, "err_self")
		return
	}
	ok := false
	var out any
	switch op {
	case "disable":
		why := strings.TrimSpace(d.Why)
		if why == "" {
			why = "disabled by the operator"
		}
		ok = w.s.disableAccount(id, clip(why, 200))
	case "enable":
		ok = w.s.disableAccount(id, "")
	case "admin", "unadmin":
		w.s.store.Do(func(st *State) bool {
			if a := st.Accounts[id]; a != nil {
				a.Admin, ok = op == "admin", true
			}
			return ok
		})
	case "reset-password": // a temporary one, in this answer only
		var b [12]byte
		npf.Random(b[:])
		pw := npf.B64(b[:])
		w.s.store.Do(func(st *State) bool { ok = st.Accounts[id] != nil; return false })
		if ok && w.s.setPassword(id, pw) == nil {
			w.s.endAccountSessions(id, "")
			out = obj{"password": pw}
		}
	case "delete", "reject":
		ok = w.s.deleteAccount(id)
	case "brute-off", "brute-on": // brute-force punching (S3, S4) for this account's calls (PN6)
		w.s.store.Do(func(st *State) bool {
			if a := st.Accounts[id]; a != nil {
				a.BruteOff, ok = op == "brute-off", true
			}
			return ok
		})
	case "approve", "verify":
		w.s.store.Do(func(st *State) bool {
			if a := st.Accounts[id]; a != nil {
				if op == "approve" {
					a.Pending = false
				} else {
					a.Verified = true
				}
				ok = true
			}
			return ok
		})
	default:
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	if !ok {
		q.fail(http.StatusConflict, "err_nothing")
		return
	}
	w.did(q, "account_"+op, id)
	q.ok(out)
}

// ---- invites ----

type inviteRow struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
	Expires int64  `json:"expires"`
	Left    int    `json:"left"`
	Used    int    `json:"used"`
	By      string `json:"by"`
	Note    string `json:"note"`
	Expired bool   `json:"expired"`
}

func (w *web) adminInvites(q *req) {
	rows := []inviteRow{}
	w.s.store.Do(func(st *State) bool {
		for _, inv := range st.Invites {
			r := inviteRow{ID: inv.ID, Created: inv.Created, Expires: inv.Expires, Left: inv.Left, Used: inv.Used, Note: inv.Note,
				Expired: inv.Expires != 0 && inv.Expires <= nowS()}
			if a := st.Accounts[inv.By]; a != nil {
				r.By = a.Login
			}
			rows = append(rows, r)
		}
		return false
	})
	sort.Slice(rows, func(i, j int) bool { return rows[i].Created > rows[j].Created })
	q.ok(paged(q, rows, obj{"signup": w.signupMode()}))
}

func (w *web) adminInviteNew(q *req) {
	var d struct {
		Uses, Days int
		Note       string
	}
	if !q.body(&d) {
		return
	}
	if d.Uses < 1 || d.Uses > 1000 {
		d.Uses = 1
	}
	if d.Days < 0 || d.Days > 365 {
		d.Days = 7
	}
	var b [18]byte
	npf.Random(b[:])
	tok := npf.B64(b[:])
	h := hashToken(tok)
	inv := &InviteRec{ID: h[:8], Created: nowS(), Left: d.Uses, By: q.acct.ID, Note: clip(strings.TrimSpace(d.Note), 80)}
	if d.Days > 0 {
		inv.Expires = nowS() + int64(d.Days)*86400
	}
	w.s.store.Do(func(st *State) bool { st.Invites[h] = inv; return true })
	w.did(q, "invite_new", inv.ID)
	scheme := "https"
	if !w.secure(q.r) {
		scheme = "http"
	}
	q.ok(obj{"id": inv.ID, "link": scheme + "://" + q.r.Host + "/signup?invite=" + tok}) // (the token: in this answer only)
}

func (w *web) adminInviteRevoke(q *req) {
	id := q.r.PathValue("id")
	ok := false
	w.s.store.Do(func(st *State) bool {
		for h, inv := range st.Invites {
			if inv.ID == id {
				delete(st.Invites, h)
				ok = true
			}
		}
		return ok
	})
	if !ok {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	w.did(q, "invite_revoke", id)
	q.ok(nil)
}

// ---- settings, audit ----

func (w *web) adminSettings(q *req) {
	k := w.s.keys
	x := w.s.settings()
	smtp := obj{"host": x.SMTP.Host, "port": x.SMTP.Port, "user": x.SMTP.User, "from": x.SMTP.From, "tls": x.SMTP.TLS, "has_pass": x.SMTP.Pass != "",
		"ready": mailReady(x.SMTP)}
	q.ok(obj{"signup": w.signupMode(), "link": w.platformLink(), "name": k.Name, "url": k.URL, "relay_ws": k.RelayWS,
		"relay_udp": k.RelayUDP, "serial": k.ListSerial, "server_key": b64key(k.ServerPub()),
		"share_needs_owner": w.s.cfg.ShareNeedsOwner, "relay_needs_owner": w.s.cfg.RelayNeedsOwner,
		"email_verify": x.EmailVerify, "approval": x.Approval, "domains": x.Domains, "default_level": x.DefaultLevel,
		"captcha": x.Captcha, "contact": x.Contact, "smtp": smtp, "brute_off": x.BruteOff,
		"github": obj{"on": x.GitHub.On, "client_id": x.GitHub.ClientID, "has_secret": x.GitHub.Secret != "", "ready": githubReady(x),
			"callback": w.base(q) + ghCallbackURL},
		"password_login_off": x.PasswordOff, "password_signup_off": x.PasswordSignOff, "self_github": q.acct.GitHubLogin})
}

// adminPunchSettings: brute-force punching (S3, S4) for the whole platform (design PN6)
func (w *web) adminPunchSettings(q *req) {
	var d struct {
		BruteOff bool `json:"brute_off"`
	}
	if !q.body(&d) {
		return
	}
	w.s.store.Do(func(st *State) bool { st.Settings.BruteOff = d.BruteOff; return true })
	w.did(q, "settings_punch", map[bool]string{true: "brute_off", false: "brute_on"}[d.BruteOff])
	q.ok(nil)
}

func (w *web) adminSettingsPost(q *req) {
	var d struct{ Signup string }
	if !q.body(&d) {
		return
	}
	if d.Signup != "off" && d.Signup != "invite" && d.Signup != "open" {
		q.fail(http.StatusBadRequest, "err_bad_request")
		return
	}
	w.s.store.Do(func(st *State) bool { st.Settings.Signup = d.Signup; return true })
	w.did(q, "settings_signup", d.Signup)
	q.ok(nil)
}

type auditRow struct {
	auditRec
	WhoLogin string `json:"who_login"`
}

// adminAudit: the audit log's recent part (the file's tail: auditMax at most), newest first, ?q= in who, what or
// target, paged
const auditMax = 5000

func (w *web) adminAudit(q *req) {
	f := strings.ToLower(strings.TrimSpace(q.r.URL.Query().Get("q")))
	recs := w.s.recentAudit(auditMax)
	rows := make([]auditRow, 0, len(recs))
	w.s.store.Do(func(st *State) bool {
		for _, r := range recs {
			x := auditRow{auditRec: r}
			if a := st.Accounts[r.Who]; a != nil {
				x.WhoLogin = a.Login
			}
			if f != "" && !strings.Contains(strings.ToLower(x.WhoLogin+" "+r.What+" "+r.Target+" "+r.IP), f) {
				continue
			}
			rows = append(rows, x)
		}
		return false
	})
	q.ok(paged(q, rows, nil))
}
