package server

import (
	"encoding/json"
	"strconv"
	"time"
)

// A computer's desk node (CONTRACT.md 4b): ycode's remote desktop runs on a second node of the same machine, of the
// yremote model. The host, in an account already, asks for a claim code for it (claim_new) and the desk node logs in
// with that: it is billed to the account like the rest, and stays the host's: one each, out of the lists and of
// max_hosts, gone from the account when the host is.

const (
	kindDesk  = "desk"
	deskModel = "yremote"
)

var claimNewPerNode = rate{6, 10 * time.Second}

// deskAllowed: whether r may be the desk node of the computer host, acct's still
func deskAllowed(st *State, r *NodeRec, host uint64, acct string) bool {
	h := st.Nodes[strconv.FormatUint(host, 10)]
	return r != nil && h != nil && h.Owner == acct && h.Kind != kindDesk && r.Number != host && r.Model == deskModel
}

// dropDesks: (in store.Do) the desk nodes of the computer host leave their account: no owner, share codes void, their
// login ended, their connections closed
func (s *Server) dropDesks(st *State, host uint64) {
	var nums []uint64
	for _, r := range st.Nodes {
		if r.Kind != kindDesk || r.Of != host || r.Owner == "" {
			continue
		}
		if a := st.Accounts[r.Owner]; a != nil {
			delete(a.Terminals, nodeFP(r))
		}
		r.Owner, r.OwnerOp, r.Kind, r.Of = "", "", "", 0
		s.dropShares(st, strconv.FormatUint(r.Number, 10))
		nums = append(nums, r.Number)
	}
	if len(nums) == 0 {
		return
	}
	go s.closeWhere(func(c *Conn) bool { // (not under the store's lock)
		for _, n := range nums {
			if c.role == "node" && c.number == n {
				return true
			}
		}
		return false
	}, "its computer left the account")
}

// claim_new: a claim code for the account this host is in, for its own desk node: only the node of that number, which
// proves it is by its key, can use it (whoever else sees the code has nothing)
func (s *Server) onClaimNew(c *Conn, m *Msg) {
	if c.role != "node" {
		c.fail(m, "forbidden", "")
		return
	}
	var d struct {
		Kind   string `json:"kind"`
		Number string `json:"number"`
	}
	json.Unmarshal(m.Data, &d)
	if d.Kind != kindDesk {
		c.fail(m, "bad_request", "kind")
		return
	}
	node, err := strconv.ParseUint(d.Number, 10, 64)
	if err != nil || node == 0 {
		c.fail(m, "bad_request", "number")
		return
	}
	owner := ""
	s.store.Do(func(st *State) bool {
		if r := st.Nodes[strconv.FormatUint(c.number, 10)]; r != nil && r.Kind != kindDesk {
			owner = r.Owner
		}
		return false
	})
	if owner == "" || c.account != owner {
		c.fail(m, "unauthenticated", "need_account")
		return
	}
	if !s.lim.allow("claimnew:"+strconv.FormatUint(c.number, 10), claimNewPerNode) {
		c.fail(m, "rate_limited", "")
		return
	}
	code, exp := s.makeClaimFor(owner, c.number, node)
	c.reply(m, obj{"code": code, "expires": exp})
}
