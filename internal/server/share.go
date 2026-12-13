package server

import (
	"encoding/json"
	"strconv"

	"ycode-platform/internal/npf"
)

// Share codes (signaling.md "分享码"): XXXX-XXXX-XXXX, the first group the
// locator the platform gives out and resolves to the node; the rest a PAKE
// secret between the node and the caller only. The platform keeps the
// locator, the node, its owner, expiry and uses (the node counts).

const (
	shareABC      = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
	sharesPerNode = 16
	shareTTLMax   = 2592000
	shareTTLDef   = 86400
)

func newLocator() string {
	var b [4]byte
	npf.Random(b[:])
	out := make([]byte, 4)
	for i := range out {
		out[i] = shareABC[int(b[i])%len(shareABC)]
	}
	return string(out)
}

// dropShares: a node's locators go (owner changed or gone); locked by Do
func (s *Server) dropShares(st *State, node string) {
	for l, r := range st.Shares {
		if r.Node == node {
			delete(st.Shares, l)
		}
	}
}

func (s *Server) onShareNew(c *Conn, m *Msg) {
	if c.role != "node" {
		c.fail(m, "forbidden", "")
		return
	}
	var d struct {
		TTL  *int64 `json:"ttl_s"`
		Uses *int   `json:"uses"`
	}
	json.Unmarshal(m.Data, &d)
	ttl, uses := int64(shareTTLDef), 1
	if d.TTL != nil {
		ttl = *d.TTL
	}
	if d.Uses != nil {
		uses = *d.Uses
	}
	if ttl < 1 || ttl > shareTTLMax || uses < 1 || uses > 100 {
		c.fail(m, "bad_request", "")
		return
	}
	node := strconv.FormatUint(c.number, 10)
	var loc, code string
	var exp int64
	s.store.Do(func(st *State) bool {
		r := st.Nodes[node]
		if r == nil {
			code = "forbidden"
			return false
		}
		if s.cfg.ShareNeedsOwner && r.Owner == "" {
			code = "no_owner"
			return false
		}
		n := 0
		for _, sh := range st.Shares {
			if sh.Node == node && sh.Expires > nowS() {
				n++
			}
		}
		if n >= sharesPerNode {
			code = "rate_limited"
			return false
		}
		for {
			loc = newLocator()
			if old := st.Shares[loc]; old == nil || old.Expires <= nowS() {
				break
			}
		}
		exp = nowS() + ttl
		st.Shares[loc] = &ShareRec{Locator: loc, Node: node, Owner: r.Owner, Expires: exp, Uses: uses}
		return true
	})
	if code != "" {
		c.fail(m, code, "")
		return
	}
	c.reply(m, obj{"locator": loc, "expires": exp})
}

func (s *Server) onShareDel(c *Conn, m *Msg) {
	var d struct {
		Locator string `json:"locator"`
	}
	json.Unmarshal(m.Data, &d)
	node := strconv.FormatUint(c.number, 10)
	s.store.Do(func(st *State) bool {
		if r := st.Shares[d.Locator]; r != nil && r.Node == node {
			delete(st.Shares, d.Locator)
			return true
		}
		return false
	})
	c.reply(m, nil)
}

func (s *Server) onShareSync(c *Conn, m *Msg) {
	var d struct {
		Locators []string `json:"locators"`
	}
	json.Unmarshal(m.Data, &d)
	node := strconv.FormatUint(c.number, 10)
	keep := map[string]bool{}
	for _, l := range d.Locators {
		keep[l] = true
	}
	var kept []string
	s.store.Do(func(st *State) bool {
		ch := false
		for l, r := range st.Shares {
			if r.Node != node {
				continue
			}
			if !keep[l] || r.Expires <= nowS() {
				delete(st.Shares, l)
				ch = true
			} else {
				kept = append(kept, l)
			}
		}
		return ch
	})
	if kept == nil {
		kept = []string{}
	}
	c.reply(m, obj{"locators": kept})
}

// share_resolve: the locator's node; unknown, expired and an owner that
// changed alike not_found (and the same work: a node record read each time)
func (s *Server) onShareResolve(c *Conn, m *Msg) {
	if !s.lim.allow("resolve-c:"+strconv.FormatUint(c.fp, 10), resolvePerConn) ||
		(!isLoopback(c.ip) && !s.lim.allow("resolve-ip:"+c.ip, resolvePerIP)) {
		c.fail(m, "rate_limited", "")
		return
	}
	var d struct {
		Locator string `json:"locator"`
	}
	json.Unmarshal(m.Data, &d)
	node := ""
	s.store.Do(func(st *State) bool {
		r := st.Shares[d.Locator]
		key := "0"
		if r != nil {
			key = r.Node
		}
		n := st.Nodes[key]
		if r != nil && n != nil && r.Expires > nowS() && n.Owner == r.Owner && (n.Owner != "" || !s.cfg.ShareNeedsOwner) {
			node = r.Node
		}
		return false
	})
	if node == "" {
		c.fail(m, "not_found", "")
		return
	}
	c.reply(m, obj{"node": node})
}
