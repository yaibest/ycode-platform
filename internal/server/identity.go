package server

import (
	"bytes"
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"time"

	"ycode-platform/internal/npf"
)

// Login, the welcome, enrolment with the model credential (signaling.md
// "接入与服务器列表", security.md 5.2-5.4).

const (
	nodeCertDays   = 365
	clientCertDays = 30
	renewBefore    = 30 * 86400
	pingS          = 25
	acctVersion    = 2
	replacedClose  = 200 * time.Millisecond
	cloneWindow    = time.Hour
	cloneMax       = 10 // replacements in an hour: the number frozen (security.md 5.4)
	cloneFreeze    = time.Hour
	offlineWait    = 5 * 60 // s: a lost identity's number taken by a new key only after this (5.3)
)

func splitHostPort(a string) (string, int, error) {
	h, p, err := net.SplitHostPort(a)
	if err != nil {
		return "", 0, err
	}
	n, err := strconv.Atoi(p)
	return h, n, err
}

func okAppName(s string) bool {
	if len(s) < 1 || len(s) > 32 {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func okAppVer(s string) bool {
	if len(s) < 1 || len(s) > 32 {
		return false
	}
	for _, c := range []byte(s) {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}

type loginData struct {
	Role        string `json:"role"`
	Number      string `json:"number"`
	Renew       bool   `json:"renew"`
	Cert        string `json:"cert"`
	AccountCert string `json:"account_cert"`
	Logout      *struct {
		Account string `json:"account"`
		Lid     string `json:"lid"`
	} `json:"logout"`
	Model string `json:"model"`
	Fw    string `json:"fw"`
	App   *struct {
		Name string `json:"name"`
		Ver  string `json:"ver"`
	} `json:"app"`
	SlSerial   int64           `json:"sl_serial"`
	Host       json.RawMessage `json:"host"`
	HostDigest string          `json:"host_digest"`
}

// refuse a login or an enrolment: the error, then the close (1000)
func (c *Conn) refuse(m *Msg, code, why string) {
	c.fail(m, code, why)
	c.closeLater(300*time.Millisecond, "refused")
}

func (s *Server) onLogin(c *Conn, m *Msg) {
	if c.loggedIn {
		c.fail(m, "conflict", "logged_in")
		return
	}
	var d loginData
	if json.Unmarshal(m.Data, &d) != nil {
		c.refuse(m, "bad_request", "data")
		return
	}
	if d.App != nil {
		if !okAppName(d.App.Name) || !okAppVer(d.App.Ver) {
			c.refuse(m, "bad_request", "app")
			return
		}
		c.appName, c.appVer = d.App.Name, d.App.Ver
	}
	if d.Logout != nil {
		s.settleLogout(c.key, d.Logout.Account, d.Logout.Lid)
	}
	w := obj{"time": nowMs(), "server_id": s.keys.ServerID, "ping_s": pingS,
		"client_id": strconv.FormatUint(c.fp, 10), "acct": acctVersion}
	switch d.Role {
	case "node":
		num := npf.ParseNumber(d.Number)
		key := strconv.FormatUint(num, 10)
		var rec NodeRec
		found, refused := false, ""
		retry := false
		s.store.Do(func(st *State) bool {
			r := st.Nodes[key]
			if r == nil || num == 0 || r.DhPub != b64key(c.key) {
				refused = "unauthenticated"
				return false
			}
			if r.Disabled != "" {
				refused = "forbidden"
				return false
			}
			if r.FrozenTill > nowS() {
				refused = "forbidden:clone"
				return false
			}
			found = true
			changed := false
			if len(d.Host) > 0 && d.Host[0] == '{' {
				dg := npf.KDF(nil, d.Host)
				r.HostDigest = npf.B64(dg[:12])
				r.Host = clip(string(d.Host), 512)
				changed = true
			} else if d.HostDigest != "" && d.HostDigest != r.HostDigest {
				retry = true
				return false
			}
			if r.LastSeen != nowS() {
				r.LastSeen = nowS()
				changed = true
			}
			rec = *r
			return changed
		})
		if retry {
			if c.hostAsked {
				c.refuse(m, "bad_request", "host_digest")
				return
			}
			c.hostAsked = true
			c.fail(m, "host_required", "")
			return
		}
		if !found {
			if i := strings.IndexByte(refused, ':'); i > 0 {
				c.refuse(m, refused[:i], refused[i+1:])
			} else {
				c.refuse(m, refused, "")
			}
			return
		}
		if !s.cloneCheck(num) {
			c.refuse(m, "forbidden", "clone")
			return
		}
		c.role, c.number = "node", num
		if d.AccountCert != "" {
			if acct, lid := s.sessionOf(c, d.AccountCert); acct != "" {
				// a node's session: its account is the owner, or becomes it when there is none
				ok := false
				s.store.Do(func(st *State) bool {
					r := st.Nodes[key]
					if r.Owner == "" {
						r.Owner, r.OwnerOp = acct, npf.B64(lid)
						rec = *r
						ok = true
						return true
					}
					ok = r.Owner == acct
					return false
				})
				if ok {
					c.account, c.lid = acct, lid
				}
			}
		}
		if d.Renew || rec.CertUntil-nowS() < renewBefore {
			if cert := s.issueNodeCert(num, rec.KeyGen, rec.Vendor, rec.Product, c.key); cert != nil {
				w["cert"] = npf.B64(cert)
			}
		}
		if rec.Owner != "" || c.account != "" {
			s.store.Do(func(st *State) bool {
				r := st.Nodes[key]
				w["owner"] = r.Owner
				w["owner_op"] = r.OwnerOp
				return false
			})
		}
	case "client", "":
		c.role = "client"
		if d.Cert != "" {
			if acct, lid := s.sessionOf(c, d.Cert); acct != "" {
				c.account, c.lid = acct, lid
			}
		}
	default:
		c.refuse(m, "bad_request", "role")
		return
	}
	if c.account != "" {
		s.sessionInto(c, w)
		cert := s.issueClientCert(c, c.account, c.lid)
		if c.role == "node" {
			w["account_cert"] = npf.B64(cert)
		} else {
			w["cert"] = npf.B64(cert)
		}
	}
	if s.keys.ListSerial > d.SlSerial {
		w["server_list"] = s.keys.ServerList
	}
	// in the routing table; the identity's connection before is replaced
	s.mu.Lock()
	var old *Conn
	if c.role == "node" {
		old = s.nodes[c.number]
		s.nodes[c.number] = c
	} else {
		old = s.clients[c.key]
		s.clients[c.key] = c
	}
	c.loggedIn = true
	s.mu.Unlock()
	if s.relay.nat != nil { // (after the routing table: a change of E3 from now on finds c; probee3.go)
		s.keysInto(c, c.ticketID(), w)
		s.keysAtLogin(c, time.Now())
	}
	if old != nil && old != c {
		old.event("replaced", nil)
		old.closeLater(replacedClose, "replaced")
	}
	c.send(&Msg{Type: "login", ReplyTo: m.ID, Status: "ok"}, w)
	c.startRTT()
	who := "client " + strconv.FormatUint(c.fp, 10)
	if c.role == "node" {
		who = "node " + strconv.FormatUint(c.number, 10)
	}
	s.logf("login: %s from %s (%s %s)%s", who, c.ip, c.appName, c.appVer, map[bool]string{true: " account " + c.account, false: ""}[c.account != ""])
	if s.cfg.Redirect != 0 {
		c.event("redirect", obj{"server_id": s.cfg.Redirect, "reason": "maintenance", "within_s": 0})
	}
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// cloneCheck counts a number's logins that replaced another in the last
// hour; more than cloneMax freezes it (security.md 5.4). False: frozen.
func (s *Server) cloneCheck(num uint64) bool {
	s.mu.Lock()
	old := s.nodes[num]
	if old == nil {
		s.mu.Unlock()
		return true
	}
	now := time.Now().UnixMilli()
	var keep []int64
	for _, t := range s.replace[num] {
		if now-t < cloneWindow.Milliseconds() {
			keep = append(keep, t)
		}
	}
	keep = append(keep, now)
	s.replace[num] = keep
	s.mu.Unlock()
	if len(keep) <= cloneMax {
		return true
	}
	s.logf("clone: number %d replaced %d times within an hour: frozen for %v", num, len(keep), cloneFreeze)
	s.store.Do(func(st *State) bool {
		if r := st.Nodes[strconv.FormatUint(num, 10)]; r != nil {
			r.FrozenTill = nowS() + int64(cloneFreeze.Seconds())
			return true
		}
		return false
	})
	old.close("clone")
	return false
}

func (s *Server) issueNodeCert(num uint64, keyGen, vendor, product uint32, dh [32]byte) []byte {
	now := nowS()
	until := now + nodeCertDays*86400
	var serial [8]byte
	npf.Random(serial[:])
	c := &npf.Cert{Type: npf.CertNode, Serial: npf.LE64(serial[:]), Subject: num, NotBefore: uint32(now - 3600),
		NotAfter: uint32(until), KeyGen: keyGen, Vendor: vendor, Product: product}
	c.DhPub = dh
	leaf := c.Sign(s.keys.IssuerSK())
	s.store.Do(func(st *State) bool {
		if r := st.Nodes[strconv.FormatUint(num, 10)]; r != nil {
			r.CertUntil = until
			return true
		}
		return false
	})
	return append(append([]byte{}, s.keys.IssuerCertBytes()...), leaf...)
}

// ---- enrolment (security.md 5.2, 5.3) ----

type enrollData struct {
	ModelChain string `json:"model_chain"`
	Serial     string `json:"serial"`
	Hw         []struct {
		K string `json:"k"`
		H string `json:"h"`
	} `json:"hw"`
	SignPub string `json:"sign_pub"`
	SigV    string `json:"sig_v"`
	SigD    string `json:"sig_d"`
	Model   string `json:"model"`
	Fw      string `json:"fw"`
}

func okHwKind(k string) bool {
	if len(k) < 1 || len(k) > 15 {
		return false
	}
	for _, c := range []byte(k) {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// hwMatch: more than half of the record's items are among the new ones
func hwMatch(rec, got []HwItem) bool {
	if len(rec) == 0 {
		return false
	}
	n := 0
	for _, r := range rec {
		for _, g := range got {
			if r.K == g.K && r.H == g.H {
				n++
				break
			}
		}
	}
	return n*2 > len(rec)
}

func (s *Server) onEnroll(c *Conn, m *Msg) {
	code, why := s.enroll(c, m)
	if code != "" {
		s.logf("enroll: refused %s (%s) from %s", code, why, c.ip)
		c.refuse(m, code, why)
	}
}

func (s *Server) enroll(c *Conn, m *Msg) (string, string) {
	if c.enrolled {
		return "conflict", "enrolled"
	}
	var d enrollData
	if json.Unmarshal(m.Data, &d) != nil {
		return "bad_request", "data"
	}
	chain, err := npf.UnB64(d.ModelChain)
	if err != nil {
		return "unauthenticated", "bad_chain"
	}
	signPub, err1 := npf.UnB64N(d.SignPub, 32)
	sigV, err2 := npf.UnB64N(d.SigV, 64)
	sigD, err3 := npf.UnB64N(d.SigD, 64)
	if err1 != nil || err2 != nil || err3 != nil || len(d.Serial) < 1 || len(d.Serial) > 64 || len(d.Hw) < 1 || len(d.Hw) > 8 {
		return "bad_request", "fields"
	}
	var kinds []string
	var hashes [][]byte
	var items []HwItem
	for i, h := range d.Hw {
		hb, err := npf.UnB64N(h.H, 16)
		if err != nil || !okHwKind(h.K) || (i > 0 && h.K <= d.Hw[i-1].K) {
			return "bad_request", "hw"
		}
		kinds = append(kinds, h.K)
		hashes = append(hashes, hb)
		items = append(items, HwItem{K: h.K, H: h.H})
	}
	// the chain: vendor certificate by the platform's vendor issuer, model
	// certificate by the vendor's (validity periods not looked at, 4.1)
	vc, n1, err := npf.ParseCert(chain)
	if err != nil {
		return "unauthenticated", "bad_chain"
	}
	mc, n2, err := npf.ParseCert(chain[n1:])
	if err != nil || n1+n2 != len(chain) || vc.Type != npf.CertVendor || mc.Type != npf.CertModel {
		return "unauthenticated", "bad_chain"
	}
	vi, _, err := npf.ParseCert(s.keys.VendorIssuerCertBytes())
	root := s.keys.RootPub()
	if err != nil || !vi.CheckSig(root[:]) || vi.Perms&(1<<npf.CertVendor) == 0 || !vc.CheckSig(vi.SignPub[:]) ||
		vc.Perms&(1<<npf.CertModel) == 0 || !mc.CheckSig(vc.SignPub[:]) || mc.Vendor != vc.Vendor {
		return "unauthenticated", "bad_chain"
	}
	// the registration: a model of ours, this very certificate
	var model *Model
	for i := range s.keys.Models {
		mb, _ := npf.UnB64(s.keys.Models[i].Cert)
		if bytes.Equal(mb, mc.Raw) {
			model = &s.keys.Models[i]
		}
	}
	if model == nil {
		return "forbidden", "unbound"
	}
	if model.Disabled {
		return "forbidden", "disabled"
	}
	hwfp := npf.HwFP(kinds, hashes)
	t := append([]byte{}, c.hash[:]...)
	t = append(t, byte(len(d.Serial)))
	t = append(t, d.Serial...)
	t = append(t, hwfp[:]...)
	t = append(t, signPub...)
	if !npf.Verify2(sigV, mc.SignPub[:], "npf-enroll-v1", t) || !npf.Verify2(sigD, signPub, "npf-enroll-v1", t) {
		return "unauthenticated", "bad_sig"
	}
	serialKey := strconv.FormatUint(uint64(mc.Vendor), 10) + "/" + strconv.FormatUint(uint64(mc.Product), 10) + "/" + d.Serial
	// rate limits: per serial, per hardware fingerprint, per source IP
	// (the same key enrolling again is not counted: it gets its number)
	known := false
	dh0 := b64key(c.key)
	s.store.Do(func(st *State) bool {
		for _, r := range st.Nodes {
			known = known || r.DhPub == dh0
		}
		return false
	})
	if !known && !s.lim.allow("enroll-serial:"+serialKey, enrollPerSerial) || !s.lim.allow("enroll-hw:"+npf.B64(hwfp[:]), enrollPerHw) ||
		(!isLoopback(c.ip) && !s.lim.allow("enroll-ip:"+c.ip, enrollPerIP)) {
		return "rate_limited", "rate"
	}
	var num uint64
	var keyGen uint32
	var code, why string
	dh := b64key(c.key)
	s.store.Do(func(st *State) bool {
		// the same key again: its number, not counted
		for _, r := range st.Nodes {
			if r.DhPub == dh {
				num, keyGen = r.Number, r.KeyGen
				return false
			}
		}
		var same *NodeRec
		for _, r := range st.Nodes {
			if r.Vendor == mc.Vendor && r.Product == mc.Product && r.Serial == d.Serial && r.Disabled == "" {
				same = r
				break
			}
		}
		if same != nil {
			if !hwMatch(same.Hw, items) {
				code, why = "conflict", "conflict"
				return false
			}
			s.mu.Lock()
			online := s.nodes[same.Number] != nil
			s.mu.Unlock()
			if online {
				code, why = "forbidden", "clone"
				return false
			}
			if nowS()-same.LastSeen < offlineWait {
				code, why = "rate_limited", "wait"
				return false
			}
			// the number to the new key (key_gen + 1); the old certificate goes with the old key
			same.DhPub, same.SignPub = dh, npf.B64(signPub)
			same.KeyGen++
			same.Hw = items
			same.CertUntil = 0
			same.LastSeen = nowS()
			num, keyGen = same.Number, same.KeyGen
			s.logf("enroll: number %d moves to a new key (serial %q, key_gen %d)", num, d.Serial, keyGen)
			return true
		}
		if model.Quota > 0 && st.Enrolled[model.Name] >= model.Quota {
			code, why = "rate_limited", "quota"
			return false
		}
		for {
			num = npf.NewNumber()
			if st.Nodes[strconv.FormatUint(num, 10)] == nil {
				break
			}
		}
		keyGen = 1
		st.Nodes[strconv.FormatUint(num, 10)] = &NodeRec{Number: num, DhPub: dh, SignPub: npf.B64(signPub), Model: model.Name,
			Vendor: mc.Vendor, Product: mc.Product, Serial: d.Serial, Hw: items, KeyGen: 1, Enrolled: nowS(), LastSeen: nowS()}
		st.Enrolled[model.Name]++
		s.logf("enroll: number %d for serial %q (model %s) from %s", num, d.Serial, model.Name, c.ip)
		return true
	})
	if code != "" {
		return code, why
	}
	c.enrolled = true
	cert := s.issueNodeCert(num, keyGen, mc.Vendor, mc.Product, c.key)
	c.reply(m, obj{"number": strconv.FormatUint(num, 10), "cert": npf.B64(cert), "key_gen": keyGen})
	return "", ""
}
