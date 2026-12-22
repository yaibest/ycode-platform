package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"

	"ycode-platform/internal/npf"
)

// The minimal accounts (ycode platform.md "账户（最小）"): an account is a
// login name and a password made by the operator (ycode-platform account
// add); logging in on a node makes the account its owner; every terminal
// counts as approved; no account keys, no recovery codes.

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

func hashPassword(pw string) string {
	var salt [16]byte
	npf.Random(salt[:])
	h := argon2.IDKey([]byte(pw), salt[:], 3, 64*1024, 1, 32)
	return "argon2id$" + npf.B64(salt[:]) + "$" + npf.B64(h)
}

func checkPassword(stored, pw string) bool {
	p := strings.Split(stored, "$")
	if len(p) != 3 || p[0] != "argon2id" {
		return false
	}
	salt, err1 := npf.UnB64(p[1])
	want, err2 := npf.UnB64(p[2])
	if err1 != nil || err2 != nil {
		return false
	}
	h := argon2.IDKey([]byte(pw), salt, 3, 64*1024, 1, 32)
	return subtle.ConstantTimeCompare(h, want) == 1
}

var (
	errLoginTaken = errors.New("that login exists")
	errLoginBad   = errors.New("a login of 3 to 64 characters, no spaces")
	errPwShort    = errors.New("a password of 8 characters at least")
	errInviteGone = errors.New("the invite is used up")
	errNoAccount  = errors.New("no such account")
	errNoPlan     = errors.New("no such plan")
)

func okLogin(l string) bool {
	return len(l) >= 3 && len(l) <= 64 && !strings.ContainsAny(l, " \t\r\n\x00")
}

// newAccount adds one to st (under the store's lock); its id
func newAccount(st *State, login, name, email, password string, admin bool) (string, error) {
	if len(password) < 8 {
		return "", errPwShort
	}
	return makeAccount(st, login, name, email, hashPassword(password), admin)
}

// loginTaken: an account has that login (any case)
func loginTaken(st *State, login string) bool {
	for _, a := range st.Accounts {
		if strings.EqualFold(a.Login, login) {
			return true
		}
	}
	return false
}

// makeAccount: newAccount with the password's hash ("" none: an account made by GitHub)
func makeAccount(st *State, login, name, email, pwHash string, admin bool) (string, error) {
	login = strings.TrimSpace(login)
	if !okLogin(login) {
		return "", errLoginBad
	}
	for _, a := range st.Accounts {
		if strings.EqualFold(a.Login, login) {
			return "", errLoginTaken
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = login
		if i := strings.IndexByte(login, '@'); i > 0 {
			name = login[:i]
		}
	}
	var id string
	for {
		var b [8]byte
		npf.Random(b[:])
		v := npf.LE64(b[:]) % 1000000000000
		if v < 1000 {
			continue
		}
		id = strconv.FormatUint(v, 10)
		if st.Accounts[id] == nil {
			break
		}
	}
	st.Accounts[id] = &AccountRec{ID: id, Login: login, Name: clip(name, 64), Email: clip(strings.TrimSpace(email), 128),
		PwHash: pwHash, Created: nowS(), Terminals: map[string]string{}, Admin: admin}
	return id, nil
}

// AddAccount: the operator's command (ycode-platform account add).
func AddAccount(dir, login, name, password string, admin bool) (string, error) {
	st, err := OpenStore(dir)
	if err != nil {
		return "", err
	}
	var id string
	err2 := st.Do(func(s *State) bool {
		id, err = newAccount(s, login, name, "", password, admin)
		return err == nil
	})
	if err == nil {
		err = err2
	}
	return id, err
}

// SetAdmin: the operator's command (ycode-platform account admin LOGIN on|off).
func SetAdmin(dir, login string, on bool) error {
	st, err := OpenStore(dir)
	if err != nil {
		return err
	}
	found := false
	err = st.Do(func(s *State) bool {
		for _, a := range s.Accounts {
			if strings.EqualFold(a.Login, login) {
				a.Admin, found = on, true
			}
		}
		return found
	})
	if err == nil && !found {
		err = errors.New("no such login")
	}
	return err
}

func maskLogin(l string) string {
	if i := strings.IndexByte(l, '@'); i > 0 {
		k := 2
		if i < k {
			k = i
		}
		return l[:k] + "***" + l[i:]
	}
	if len(l) > 4 {
		return l[:2] + "****" + l[len(l)-2:]
	}
	return l
}

// sessionOf: the account session a presented client certificate (its leaf
// only) still stands for: signed by our issuer, this connection's key, not
// expired, its login the terminal's current one.
func (s *Server) sessionOf(c *Conn, certB64 string) (string, []byte) {
	b, err := npf.UnB64(certB64)
	if err != nil {
		return "", nil
	}
	if ic, n, err := npf.ParseCert(b); err == nil && n < len(b) && ic.Type == npf.CertIntermediate {
		b = b[n:] // the whole chain sent: the leaf of it
	}
	leaf, n, err := npf.ParseCert(b)
	ip := s.keys.IssuerPub()
	if err != nil || n != len(b) || leaf.Type != npf.CertClient || !leaf.CheckSig(ip[:]) || leaf.DhPub != c.key ||
		!leaf.ValidAt(nowS()) || len(leaf.Lid) != 16 {
		return "", nil
	}
	acct := strconv.FormatUint(leaf.Account, 10)
	ok := false
	s.store.Do(func(st *State) bool {
		a := st.Accounts[acct]
		ok = a != nil && a.Terminals[strconv.FormatUint(c.fp, 10)] == npf.B64(leaf.Lid)
		return false
	})
	if !ok {
		return "", nil
	}
	c.signPub = leaf.SignPub
	return acct, leaf.Lid
}

// the session's state (signaling.md "终端"): approved, no account key
func (s *Server) sessionInto(c *Conn, w obj) {
	w["account_id"] = c.account
	w["lid"] = npf.B64(c.lid)
	w["gen"] = 1
	w["kgen"] = 0
	w["approved"] = true
	w["primary"] = false
	w["has_primary"] = false
	w["establish"] = false
	w["escrow"] = obj{"ver": 0}
}

func (s *Server) issueClientCert(c *Conn, acct string, lid []byte) []byte {
	id, _ := strconv.ParseUint(acct, 10, 64)
	now := nowS()
	var serial [8]byte
	npf.Random(serial[:])
	ct := &npf.Cert{Type: npf.CertClient, Serial: npf.LE64(serial[:]), Subject: c.fp, NotBefore: uint32(now - 3600),
		NotAfter: uint32(now + clientCertDays*86400), Account: id, Lid: lid}
	ct.SignPub = c.signPub
	ct.DhPub = c.key
	leaf := ct.Sign(s.keys.IssuerSK())
	return append(append([]byte{}, s.keys.IssuerCertBytes()...), leaf...)
}

func (s *Server) accountData(c *Conn) obj {
	d := obj{}
	s.store.Do(func(st *State) bool {
		if a := st.Accounts[c.account]; a != nil {
			d["account_id"] = a.ID
			d["name"] = a.Name
			d["email"] = a.Login
			d["login_methods"] = []string{"password"}
		}
		return false
	})
	if c.account != "" {
		d["plan"] = s.planData(c.account)
	}
	s.sessionInto(c, d)
	return d
}

type loginReq struct {
	Login    string `json:"login"`
	Password string `json:"password"`
	SignPub  string `json:"sign_pub"`
	KeySig   string `json:"key_sig"`
	Takeover bool   `json:"takeover"`
}

func (s *Server) onAccountLogin(c *Conn, m *Msg) {
	var d loginReq
	if json.Unmarshal(m.Data, &d) != nil || d.Login == "" {
		c.fail(m, "bad_request", "login")
		return
	}
	sp, err1 := npf.UnB64N(d.SignPub, 32)
	ks, err2 := npf.UnB64N(d.KeySig, 64)
	if err1 != nil || err2 != nil || !npf.Verify2(ks, sp, "npf-client-key-v1", c.hash[:]) {
		c.fail(m, "bad_request", "key_sig")
		return
	}
	var acct *AccountRec
	desk, deskNode := uint64(0), uint64(0) // a desk's claim code (desk.go): the computer it is of, the node it is for
	if d.Login == claimLogin {             // a claim code from the web page as a one-time password (claim.go)
		if !s.lim.allow("claim:"+c.ip, claimPerIP) {
			c.fail(m, "rate_limited", "credentials")
			return
		}
		cl := s.takeClaim(d.Password)
		desk, deskNode = cl.Desk, cl.For
		s.store.Do(func(st *State) bool {
			if a := st.Accounts[cl.Account]; a != nil {
				x := *a
				acct = &x
			}
			return false
		})
		if acct == nil || acct.Disabled != "" || acct.Pending {
			c.fail(m, "unauthenticated", "credentials")
			return
		}
	} else {
		if s.settings().PasswordOff { // (only GitHub on the web: YCode logs in with a claim code from there)
			c.fail(m, "unauthenticated", "password_off")
			return
		}
		if !s.lim.allow("login:"+strings.ToLower(d.Login), loginPerAccount) {
			c.fail(m, "rate_limited", "credentials")
			return
		}
		s.store.Do(func(st *State) bool {
			for _, a := range st.Accounts {
				if strings.EqualFold(a.Login, d.Login) {
					x := *a
					acct = &x
				}
			}
			return false
		})
		if acct == nil || !checkPassword(acct.PwHash, d.Password) || acct.Disabled != "" || acct.Pending || (acct.Email != "" && !acct.Verified && s.verifyRequired()) {
			c.fail(m, "unauthenticated", "credentials")
			return
		}
	}
	lid := make([]byte, 16)
	npf.Random(lid)
	owned, limited, noDesk := "", false, false
	s.store.Do(func(st *State) bool {
		a := st.Accounts[acct.ID]
		if a == nil {
			return false
		}
		if c.role == "node" {
			r := st.Nodes[strconv.FormatUint(c.number, 10)]
			if desk != 0 && (deskNode != c.number || !deskAllowed(st, r, desk, a.ID)) {
				noDesk = true
				return false
			}
			if r != nil && r.Owner != "" && r.Owner != a.ID && !d.Takeover {
				owned = r.Owner
				return false
			}
			if r != nil && desk == 0 && (r.Owner != a.ID || r.Kind == kindDesk) && !s.hostsAllowed(st, a.ID, c.number) { // its plan's max_hosts
				limited = true
				return false
			}
			if r != nil {
				if r.Owner != a.ID {
					s.dropDesks(st, r.Number) // (another account's now: its desk node was the last one's)
				}
				r.Kind, r.Of = "", 0
				if desk != 0 {
					s.dropDesks(st, desk) // (one a computer: an earlier desk node of it leaves the account)
					r.Kind, r.Of = kindDesk, desk
				}
				r.Owner, r.OwnerOp = a.ID, npf.B64(lid)
			}
		}
		if desk != 0 && c.role != "node" {
			noDesk = true
			return false
		}
		if a.Terminals == nil {
			a.Terminals = map[string]string{}
		}
		a.Terminals[strconv.FormatUint(c.fp, 10)] = npf.B64(lid)
		return true
	})
	if noDesk {
		c.fail(m, "forbidden", "desk")
		return
	}
	if owned != "" {
		c.fail(m, "device_owned", "")
		return
	}
	if limited {
		c.fail(m, "plan_limit", "max_hosts")
		return
	}
	copy(c.signPub[:], sp)
	c.account, c.lid = acct.ID, lid
	ev := obj{}
	s.sessionInto(c, ev)
	ev["account_cert"] = npf.B64(s.issueClientCert(c, c.account, lid))
	if c.role == "node" {
		ev["owner"] = c.account
		ev["owner_op"] = npf.B64(lid)
	}
	c.event("account", ev)
	c.reply(m, s.accountData(c))
	s.logf("account %s logged in on %s", acct.ID, s.identityOf(c))
}

func (s *Server) onAccountGet(c *Conn, m *Msg) {
	if c.account == "" {
		c.fail(m, "unauthenticated", "")
		return
	}
	c.reply(m, s.accountData(c))
}

// a logout settled: the terminal's login lid of account ends; the owners it made go
func (s *Server) settleLogout(key [32]byte, account, lidB64 string) bool {
	fp := strconv.FormatUint(npf.FP(key[:]), 10)
	done := false
	s.store.Do(func(st *State) bool {
		a := st.Accounts[account]
		if a == nil || a.Terminals[fp] != lidB64 {
			return false
		}
		delete(a.Terminals, fp)
		for _, r := range st.Nodes {
			if r.Owner == account && r.OwnerOp == lidB64 {
				r.Owner, r.OwnerOp = "", ""
				s.dropShares(st, strconv.FormatUint(r.Number, 10))
				s.dropDesks(st, r.Number)
			}
		}
		done = true
		return true
	})
	return done
}

func (s *Server) onAccountLogout(c *Conn, m *Msg) {
	var d struct {
		Account string `json:"account"`
		Lid     string `json:"lid"`
	}
	json.Unmarshal(m.Data, &d)
	if d.Account == "" && c.account != "" {
		d.Account, d.Lid = c.account, npf.B64(c.lid)
	}
	s.settleLogout(c.key, d.Account, d.Lid)
	if c.account != "" && c.account == d.Account {
		c.account, c.lid = "", nil
		c.event("account", obj{})
	}
	c.reply(m, nil)
}

// owner_reset: the device forgot its owner; the platform does when it is
// the one named by that very login (or no operation known)
func (s *Server) onOwnerReset(c *Conn, m *Msg) {
	if c.role != "node" {
		c.fail(m, "forbidden", "")
		return
	}
	var d struct {
		Account string `json:"account"`
		Op      string `json:"op"`
	}
	if json.Unmarshal(m.Data, &d) != nil || d.Account == "" || d.Account == "0" {
		c.fail(m, "bad_request", "account")
		return
	}
	s.store.Do(func(st *State) bool {
		r := st.Nodes[strconv.FormatUint(c.number, 10)]
		if r == nil || r.Owner != d.Account || (d.Op != "" && r.OwnerOp != "" && d.Op != r.OwnerOp) {
			return false
		}
		r.Owner, r.OwnerOp = "", ""
		s.dropShares(st, strconv.FormatUint(c.number, 10))
		s.dropDesks(st, c.number)
		s.logf("owner_reset: node %d has no owner now", c.number)
		return true
	})
	c.reply(m, nil)
}

func (s *Server) onListNames(c *Conn, m *Msg) {
	var d struct {
		Accounts []string `json:"accounts"`
	}
	json.Unmarshal(m.Data, &d)
	names := obj{}
	s.store.Do(func(st *State) bool {
		r := st.Nodes[strconv.FormatUint(c.number, 10)]
		for _, id := range d.Accounts {
			if a := st.Accounts[id]; a != nil && r != nil && r.Owner == id {
				names[id] = maskLogin(a.Login)
			}
		}
		return false
	})
	c.reply(m, obj{"names": names})
}

func (s *Server) onNodeName(c *Conn, m *Msg) {
	if c.role != "node" {
		c.fail(m, "unauthenticated", "")
		return
	}
	var d struct {
		Name *string `json:"name"`
	}
	json.Unmarshal(m.Data, &d)
	if d.Name != nil && (len(*d.Name) > 128 || strings.ContainsAny(*d.Name, "\n\x00")) {
		c.fail(m, "bad_request", "name")
		return
	}
	name, host := "", ""
	s.store.Do(func(st *State) bool {
		r := st.Nodes[strconv.FormatUint(c.number, 10)]
		if r == nil {
			return false
		}
		var h struct {
			Hostname string `json:"hostname"`
		}
		json.Unmarshal([]byte(r.Host), &h)
		host = h.Hostname
		if d.Name != nil {
			r.Name = strings.TrimSpace(*d.Name)
		}
		name = r.Name
		return d.Name != nil
	})
	c.reply(m, obj{"name": name, "hostname": host})
}

// onApp: an application's request (npf_request; "app": true). The
// platform's own requests only; libnpf's signaling types are refused.
func (s *Server) onApp(c *Conn, m *Msg) {
	switch m.Type {
	case "account_login":
		s.onAccountLogin(c, m)
	case "account_get":
		s.onAccountGet(c, m)
	case "account_logout":
		s.onAccountLogout(c, m)
	case "share_resolve":
		s.onShareResolve(c, m)
	case "relay_nodes":
		s.onRelayNodes(c, m)
	case "probe_report":
		s.onProbeReport(c, m)
	case "relay_pref_set":
		s.onRelayPrefSet(c, m)
	case "auth_providers":
		c.reply(m, obj{"providers": []string{}})
	case "device_list":
		s.onDeviceList(c, m)
	case "claim_new":
		s.onClaimNew(c, m)
	case "plan_list":
		s.onPlanList(c, m)
	case "terminal_list":
		c.reply(m, obj{"ver": 1, "terminals": []any{}})
	default:
		c.fail(m, "unsupported_type", "")
	}
}

// device_list (libnpf signaling.md "device_list"): the logged-in account's computers, by number, a page at a time
// (limit 20 by default, 50 at most; cursor: the last number of the page before). Each: device_id, name, model,
// online, last_seen, role (owner: a computer it owns). model (an extension): only that model's (YRemote lists its own).
const (
	deviceListDefault = 20
	deviceListMax     = 50
)

func (s *Server) onDeviceList(c *Conn, m *Msg) {
	if c.account == "" {
		c.fail(m, "unauthenticated", "need_account")
		return
	}
	var d struct {
		Limit  int    `json:"limit"`
		Cursor string `json:"cursor"`
		Model  string `json:"model"`
	}
	json.Unmarshal(m.Data, &d)
	if d.Limit <= 0 {
		d.Limit = deviceListDefault
	}
	if d.Limit > deviceListMax {
		d.Limit = deviceListMax
	}
	after, _ := strconv.ParseUint(d.Cursor, 10, 64)
	type row struct {
		ID       string `json:"device_id"`
		Name     string `json:"name"`
		Model    string `json:"model"`
		Role     string `json:"role"`
		Online   bool   `json:"online"`
		LastSeen int64  `json:"last_seen"`
	}
	var rows []row
	more := false
	s.store.Do(func(st *State) bool {
		ns := sortedNodes(st, func(r *NodeRec) bool {
			return r.Owner == c.account && r.Number > after && r.Kind != kindDesk && r.Disabled == "" && (d.Model == "" || r.Model == d.Model)
		})
		sort.Slice(ns, func(i, j int) bool { return ns[i].Number < ns[j].Number }) // (the cursor is by number)
		for _, r := range ns {
			if len(rows) == d.Limit {
				more = true
				break
			}
			name := r.Name
			if name == "" {
				name = hostName(&r)
			}
			rows = append(rows, row{ID: strconv.FormatUint(r.Number, 10), Name: name, Model: r.Model, Role: "owner", LastSeen: r.LastSeen})
		}
		return false
	})
	for i := range rows {
		n, _ := strconv.ParseUint(rows[i].ID, 10, 64)
		_, rows[i].Online = s.onlineNode(n)
	}
	if rows == nil {
		rows = []row{}
	}
	out := obj{"devices": rows, "complete": !more}
	if more {
		out["next_cursor"] = rows[len(rows)-1].ID
	}
	c.reply(m, out)
}
