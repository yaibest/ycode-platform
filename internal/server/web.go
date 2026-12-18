package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"ycode-platform/internal/npf"
	webapp "ycode-platform/web"
)

// The web pages (ycode docs/design/remote/platform.md "网页"): a React app
// (web/, built into the binary) and its JSON API at /api. Sessions are a
// random token in an HttpOnly cookie, kept as its SHA-256 in state.json;
// every POST carries the session's CSRF value in X-CSRF and a same-site
// Origin. Errors are {"error": key}; the app translates the key.

const (
	cookieSession = "ycp_s"
	sessIdle      = 14 * 24 * time.Hour // a session not used this long ends
	sessMax       = 30 * 24 * time.Hour // nor one older than this
	adminFresh    = 12 * time.Hour      // the console wants a login this recent
	sessPerAcct   = 20                  // an account's web sessions; past them the oldest goes
	bodyMax       = 64 << 10            // a request's JSON
)

var (
	webLoginPerIP    = rate{10, 6 * time.Second} // 10 a minute
	webLoginPerLogin = rate{10, 6 * time.Second}
	webSignupPerIP   = rate{5, 12 * time.Minute} // 5 an hour
)

type web struct {
	s    *Server
	dist fs.FS
	gh   ghStates // logins with GitHub under way (github.go)
}

// req is one API request's context
type req struct {
	w      http.ResponseWriter
	r      *http.Request
	sessID string // the session's key (hash hex), "" none
	sess   WebSession
	acct   AccountRec // a copy; ID "" when not logged in
}

func (q *req) in() bool   { return q.acct.ID != "" }
func (q *req) ip() string { return remoteIP(q.r) }

func newWeb(s *Server) *web { return &web{s: s, dist: webapp.Dist()} }

func (w *web) routes(mux *http.ServeMux) {
	mux.Handle("/", w.headers(http.HandlerFunc(w.app)))
	h := func(p string, fn func(*req)) {
		mux.Handle(p, w.headers(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { w.serve(rw, r, fn) })))
	}
	// the users' (web_user.go)
	h("GET /api/me", w.me)
	h("POST /api/login", w.login)
	h("POST /api/logout", w.logout)
	h("GET /api/invite", w.inviteCheck)
	h("POST /api/signup", w.signup)
	h("GET /api/account", w.user(w.account))
	h("GET /api/account/list/{kind}", w.user(w.accountList))
	h("POST /api/account/devices/{num}/rename", w.user(w.deviceRename))
	h("POST /api/account/devices/{num}/remove", w.user(w.deviceRemove))
	h("POST /api/account/shares/{loc}/delete", w.user(w.shareDelete))
	h("POST /api/account/terminals/{fp}/signout", w.user(w.terminalSignout))
	h("POST /api/account/sessions/{id}/signout", w.user(w.sessionSignout))
	h("POST /api/account/password", w.user(w.password))
	h("POST /api/account/profile", w.user(w.profile))
	// the console (web_admin.go)
	h("GET /api/admin/stats", w.admin(w.adminStats))
	h("GET /api/admin/calls", w.admin(w.adminCalls))
	h("GET /api/admin/devices", w.admin(w.adminDevices))
	h("GET /api/admin/devices/{num}", w.admin(w.adminDevice))
	h("POST /api/admin/devices/{num}/{op}", w.admin(w.adminDeviceOp))
	h("GET /api/admin/accounts", w.admin(w.adminAccounts))
	h("POST /api/admin/accounts", w.admin(w.adminAccountNew))
	h("GET /api/admin/accounts/{id}", w.admin(w.adminAccount))
	h("POST /api/admin/accounts/{id}/{op}", w.admin(w.adminAccountOp))
	h("GET /api/admin/invites", w.admin(w.adminInvites))
	h("POST /api/admin/invites", w.admin(w.adminInviteNew))
	h("POST /api/admin/invites/{id}/revoke", w.admin(w.adminInviteRevoke))
	h("GET /api/admin/settings", w.admin(w.adminSettings))
	h("POST /api/admin/settings", w.admin(w.adminSettingsPost))
	h("POST /api/admin/settings/punch", w.admin(w.adminPunchSettings))
	h("POST /api/admin/local-relay", w.admin(w.adminLocalRelay))
	h("GET /api/admin/punch", w.admin(w.adminPunch))
	h("GET /api/admin/audit", w.admin(w.adminAudit))
	w.moreRoutes(h)
	w.linkRoutes(h)
	w.regionRoutes(h)
	w.groupRoutes(h)
	w.nodeRoutes(h)
	w.githubRoutes(h)
	mux.Handle("/api/", w.headers(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		jsonErr(rw, http.StatusNotFound, "err_not_found")
	})))
}

// headers: what every response says about itself
func (w *web) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h := rw.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; worker-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(rw, r)
	})
}

// app: the built files; any other path is the app's own route (index.html)
func (w *web) app(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(rw, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if p != "" && p != "index.html" {
		if f, err := w.dist.Open(p); err == nil {
			st, _ := f.Stat()
			f.Close()
			if st != nil && !st.IsDir() {
				if strings.HasPrefix(p, "assets/") { // (content-hashed names)
					rw.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFileFS(rw, r, w.dist, p)
				return
			}
		}
		if strings.HasPrefix(p, "assets/") || path.Ext(p) != "" {
			http.NotFound(rw, r)
			return
		}
	}
	b, err := fs.ReadFile(w.dist, "index.html")
	if err != nil {
		http.Error(rw, "the web app is not built", http.StatusNotFound)
		return
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-cache")
	rw.Write(b)
}

func (w *web) serve(rw http.ResponseWriter, r *http.Request, fn func(*req)) {
	q := &req{w: rw, r: r}
	w.session(q)
	if r.Method == http.MethodPost {
		if !w.sameOrigin(r) {
			jsonErr(rw, http.StatusForbidden, "err_origin")
			return
		}
		if q.in() && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF")), []byte(q.sess.CSRF)) != 1 {
			jsonErr(rw, http.StatusForbidden, "err_csrf")
			return
		}
		r.Body = http.MaxBytesReader(rw, r.Body, bodyMax)
	}
	fn(q)
}

// sameOrigin: a POST's Origin (or, without one, its Referer) is this site; a request with neither is not a
// browser's cross-site one (the CSRF value decides for a session)
func (w *web) sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		o = r.Header.Get("Referer")
		if o == "" {
			return true
		}
	}
	u, err := url.Parse(o)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

func (w *web) user(fn func(*req)) func(*req) {
	return func(q *req) {
		if !q.in() {
			jsonErr(q.w, http.StatusUnauthorized, "err_login")
			return
		}
		fn(q)
	}
}

func (w *web) admin(fn func(*req)) func(*req) {
	return func(q *req) {
		switch {
		case !q.in():
			jsonErr(q.w, http.StatusUnauthorized, "err_login")
		case !q.acct.Admin:
			jsonErr(q.w, http.StatusForbidden, "err_not_admin")
		case time.Since(time.Unix(q.sess.Created, 0)) > adminFresh:
			jsonErr(q.w, http.StatusUnauthorized, "err_reauth")
		default:
			fn(q)
		}
	}
}

// ---- JSON ----

func jsonOut(rw http.ResponseWriter, status int, v any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.Header().Set("Cache-Control", "no-store")
	rw.WriteHeader(status)
	json.NewEncoder(rw).Encode(v)
}

func jsonErr(rw http.ResponseWriter, status int, key string) { jsonOut(rw, status, obj{"error": key}) }

func (q *req) ok(v any) {
	if v == nil {
		v = obj{"ok": true}
	}
	jsonOut(q.w, http.StatusOK, v)
}

func (q *req) fail(status int, key string) { jsonErr(q.w, status, key) }

// body: the request's JSON into v; false (answered) when it is not
func (q *req) body(v any) bool {
	if err := json.NewDecoder(q.r.Body).Decode(v); err != nil {
		q.fail(http.StatusBadRequest, "err_bad_request")
		return false
	}
	return true
}

// ---- sessions ----

func hashToken(tok string) string { h := sha256.Sum256([]byte(tok)); return hex.EncodeToString(h[:]) }

// session: the request's session and account, when its cookie names a live one
func (w *web) session(q *req) {
	c, err := q.r.Cookie(cookieSession)
	if err != nil || len(c.Value) < 20 || len(c.Value) > 100 {
		return
	}
	id := hashToken(c.Value)
	now := nowS()
	w.s.store.Do(func(st *State) bool {
		ss := st.WebSessions[id]
		if ss == nil {
			return false
		}
		if now-ss.Last > int64(sessIdle.Seconds()) || now-ss.Created > int64(sessMax.Seconds()) {
			delete(st.WebSessions, id)
			return true
		}
		a := st.Accounts[ss.Account]
		if a == nil || a.Disabled != "" {
			delete(st.WebSessions, id)
			return true
		}
		q.sessID, q.sess, q.acct = id, *ss, *a
		if now-ss.Last >= 60 { // (written at most once a minute)
			ss.Last = now
			return true
		}
		return false
	})
}

func (w *web) secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// startSession: logged in: a new session (the oldest of the account's past sessPerAcct goes); its CSRF value
func (w *web) startSession(q *req, acct string) string {
	var b [32]byte
	npf.Random(b[:])
	tok := npf.B64(b[:])
	var c [16]byte
	npf.Random(c[:])
	csrf := npf.B64(c[:])
	now := nowS()
	id := hashToken(tok)
	w.s.store.Do(func(st *State) bool {
		if q.sessID != "" {
			delete(st.WebSessions, q.sessID)
		}
		var mine []string
		for h, s := range st.WebSessions {
			if s.Account == acct {
				mine = append(mine, h)
			}
		}
		for len(mine) >= sessPerAcct {
			old := 0
			for i := range mine {
				if st.WebSessions[mine[i]].Last < st.WebSessions[mine[old]].Last {
					old = i
				}
			}
			delete(st.WebSessions, mine[old])
			mine = append(mine[:old], mine[old+1:]...)
		}
		st.WebSessions[id] = &WebSession{Account: acct, Created: now, Last: now, IP: q.ip(), UA: clip(q.r.UserAgent(), 160), CSRF: csrf}
		return true
	})
	http.SetCookie(q.w, &http.Cookie{Name: cookieSession, Value: tok, Path: "/", HttpOnly: true, Secure: w.secure(q.r),
		SameSite: http.SameSiteLaxMode, MaxAge: int(sessMax.Seconds())})
	return csrf
}

func (w *web) endSession(q *req) {
	if q.sessID != "" {
		id := q.sessID
		w.s.store.Do(func(st *State) bool { delete(st.WebSessions, id); return true })
	}
	http.SetCookie(q.w, &http.Cookie{Name: cookieSession, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: w.secure(q.r)})
}

func (w *web) signupMode() string {
	m := ""
	w.s.store.Do(func(st *State) bool { m = st.Settings.Signup; return false })
	if m == "" {
		m = w.s.cfg.Signup
	}
	if m != "off" && m != "open" {
		m = "invite"
	}
	return m
}

// platformLink: the ycode://platform/... link ycode imports
func (w *web) platformLink() string {
	c, err := w.s.keys.Config()
	if err != nil {
		return ""
	}
	b, _ := json.Marshal(c)
	return "ycode://platform/" + npf.B64(b)
}
