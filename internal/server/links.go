package server

import (
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"time"

	"ycode-platform/internal/npf"
)

// Adding a computer by the browser (ycode platform.md "用户添加电脑"): YCode on the host asks for a link
// (POST /api/link/start, no session: it is not a browser), opens the page it is given in the browser, where the user,
// logged in, sees which computer asks and allows it; meanwhile YCode polls (POST /api/link/poll) and, allowed, is
// handed a claim code (claim.go) that it logs in with as before. The device code is the poller's secret (only its
// hash kept); the user code is what the page and the host both show, to compare. In memory only: a restart drops the
// links waiting (YCode says so and the user asks again).

const (
	linkTTL      = 10 * time.Minute
	linkInterval = 3    // seconds between polls the host is told
	linkMax      = 2000 // links waiting at once; past it a new one is refused (err_busy)
)

var (
	linkPerIP   = rate{10, 6 * time.Minute} // links started from one address: 10, then one per 6 minutes
	linkPollMin = 2 * time.Second           // a poll sooner than this after the last: "slow_down"
)

type linkReq struct {
	UserCode string
	Name     string // what the host says it is (shown, not trusted)
	Host     string
	IP       string
	Created  int64
	Expires  int64
	Account  string // the account that allowed it
	Login    string
	Claim    string // the code handed to the poller once
	Denied   bool
	lastPoll time.Time
}

type links struct {
	mu     sync.Mutex          // guards byDev and byUser (the HTTP handlers' goroutines)
	byDev  map[string]*linkReq // the device code's hash
	byUser map[string]string   // user code -> the device code's hash
}

func newLinks() *links { return &links{byDev: map[string]*linkReq{}, byUser: map[string]string{}} }

func newUserCode() string { // XXXX-XXXX of the claim alphabet
	var b [8]byte
	npf.Random(b[:])
	out := make([]byte, 0, 9)
	for i, x := range b {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, claimAlpha[int(x)%len(claimAlpha)])
	}
	return string(out)
}

func normUserCode(c string) string {
	c = strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(c)))
	if len(c) != 8 {
		return ""
	}
	for _, r := range c {
		if !strings.ContainsRune(claimAlpha, r) {
			return ""
		}
	}
	return c[:4] + "-" + c[4:]
}

// sweep: expired links gone (each minute, server.go)
func (l *links) sweep() {
	now := nowS()
	l.mu.Lock()
	defer l.mu.Unlock()
	for h, x := range l.byDev {
		if x.Expires < now {
			delete(l.byUser, x.UserCode)
			delete(l.byDev, h)
		}
	}
}

// clipText: shown text from outside: no control characters, at most n runes
func clipText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len([]rune(s)) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

func (w *web) linkStart(q *req) {
	var d struct {
		Name string `json:"name"`
		Host string `json:"host"`
	}
	if !q.body(&d) {
		return
	}
	if !w.s.lim.allow("link:"+q.ip(), linkPerIP) {
		q.fail(http.StatusTooManyRequests, "err_rate")
		return
	}
	var dev [32]byte
	npf.Random(dev[:])
	devCode := base64.RawURLEncoding.EncodeToString(dev[:])
	now := nowS()
	x := &linkReq{Name: clipText(d.Name, 64), Host: clipText(d.Host, 64), IP: q.ip(), Created: now, Expires: now + int64(linkTTL.Seconds())}
	l := w.s.links
	l.mu.Lock()
	if len(l.byDev) >= linkMax {
		l.mu.Unlock()
		q.fail(http.StatusServiceUnavailable, "err_busy")
		return
	}
	for {
		x.UserCode = newUserCode()
		if _, taken := l.byUser[x.UserCode]; !taken {
			break
		}
	}
	h := hashToken(devCode)
	l.byDev[h] = x
	l.byUser[x.UserCode] = h
	l.mu.Unlock()
	q.ok(obj{"device_code": devCode, "user_code": x.UserCode, "url": w.base(q) + "/app/link?code=" + x.UserCode,
		"expires_in": int(linkTTL.Seconds()), "interval": linkInterval})
}

// linkPoll: pending, slow_down, approved (with the claim code, handed once), denied, expired
func (w *web) linkPoll(q *req) {
	var d struct {
		DeviceCode string `json:"device_code"`
	}
	if !q.body(&d) {
		return
	}
	l := w.s.links
	h := hashToken(d.DeviceCode)
	l.mu.Lock()
	defer l.mu.Unlock()
	x := l.byDev[h]
	switch {
	case x == nil || x.Expires < nowS():
		q.ok(obj{"status": "expired"})
	case x.Denied:
		delete(l.byUser, x.UserCode)
		delete(l.byDev, h)
		q.ok(obj{"status": "denied"})
	case x.Claim != "":
		delete(l.byUser, x.UserCode)
		delete(l.byDev, h)
		q.ok(obj{"status": "approved", "claim": x.Claim, "login": x.Login})
	case time.Since(x.lastPoll) < linkPollMin:
		q.ok(obj{"status": "slow_down"})
	default:
		x.lastPoll = time.Now()
		q.ok(obj{"status": "pending"})
	}
}

// the page's: which computer asks (the user compares the code with the one YCode shows)
func (w *web) linkShow(q *req) {
	code := normUserCode(q.r.PathValue("code"))
	l := w.s.links
	l.mu.Lock()
	x := l.byDev[l.byUser[code]]
	var out obj
	if x != nil && x.Expires >= nowS() && !x.Denied && x.Claim == "" {
		out = obj{"user_code": x.UserCode, "name": x.Name, "host": x.Host, "ip": x.IP, "created": x.Created, "expires": x.Expires}
	}
	l.mu.Unlock()
	if out == nil {
		q.fail(http.StatusNotFound, "err_link_gone")
		return
	}
	q.ok(out)
}

func (w *web) linkAnswer(q *req) {
	var d struct {
		Approve bool `json:"approve"`
	}
	if !q.body(&d) {
		return
	}
	code := normUserCode(q.r.PathValue("code"))
	if d.Approve {
		allowed := true
		w.s.store.Do(func(st *State) bool { allowed = w.s.hostsAllowed(st, q.acct.ID, 0); return false })
		if !allowed {
			q.fail(http.StatusConflict, "err_plan_limit")
			return
		}
	}
	var claim string
	if d.Approve {
		claim, _ = w.s.makeClaim(q.acct.ID) // (outside the links' lock: the store's own)
	}
	l := w.s.links
	l.mu.Lock()
	x := l.byDev[l.byUser[code]]
	ok := x != nil && x.Expires >= nowS() && !x.Denied && x.Claim == ""
	if ok {
		if d.Approve {
			x.Claim, x.Account, x.Login = claim, q.acct.ID, q.acct.Login
		} else {
			x.Denied = true
		}
	}
	l.mu.Unlock()
	if !ok {
		q.fail(http.StatusNotFound, "err_link_gone")
		return
	}
	q.ok(obj{"ok": true})
}

func (w *web) linkRoutes(h func(string, func(*req))) {
	h("POST /api/link/start", w.linkStart)
	h("POST /api/link/poll", w.linkPoll)
	h("GET /api/account/link/{code}", w.user(w.linkShow))
	h("POST /api/account/link/{code}", w.user(w.linkAnswer))
}
