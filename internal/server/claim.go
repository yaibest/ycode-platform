package server

import (
	"strings"
	"time"

	"ycode-platform/internal/npf"
)

// Claim codes (ycode platform.md "用户添加电脑"): a user makes one on the web page, the host types it in YCode, which
// logs in with it as a one-time password (account_login with login "#claim"): the host becomes the account's, no
// password typed there. 12 characters of a 31-letter alphabet (no 0 O 1 I L), 15 minutes, one use, kept hashed.

const (
	claimLogin   = "#claim"
	claimTTL     = 15 * time.Minute
	claimPerAcct = 5 // live codes an account may have; a sixth replaces the oldest
	claimAlpha   = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
)

var claimPerIP = rate{10, 6 * time.Second} // tries of a code from one address: 10 a minute

type ClaimRec struct {
	Account string `json:"account"`
	Created int64  `json:"created"`
	Expires int64  `json:"expires"`
	Desk    uint64 `json:"desk,omitempty"` // claim_new's (desk.go): only for the desk node of this computer; 0 a user's code
	For     uint64 `json:"for,omitempty"`  // ... and only that node's number
}

// TokenRec: an e-mail link's token (mail.go): kind verify or reset
type TokenRec struct {
	Kind    string `json:"kind"`
	Account string `json:"account"`
	Expires int64  `json:"expires"`
}

func newClaimCode() string {
	var b [12]byte
	npf.Random(b[:])
	out := make([]byte, 0, 14)
	for i, x := range b {
		if i == 4 || i == 8 {
			out = append(out, '-')
		}
		out = append(out, claimAlpha[int(x)%len(claimAlpha)])
	}
	return string(out)
}

// normClaim: a typed code as made (case, spaces and dashes forgiven)
func normClaim(c string) string {
	c = strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(c)))
	if len(c) != 12 {
		return ""
	}
	for _, r := range c {
		if !strings.ContainsRune(claimAlpha, r) {
			return ""
		}
	}
	return c[:4] + "-" + c[4:8] + "-" + c[8:]
}

// makeClaim: a new code for the account (shown once; only its hash is kept)
func (s *Server) makeClaim(acct string) (string, int64) { return s.makeClaimFor(acct, 0, 0) }

// makeClaimFor: desk is the computer whose desk node (node) it is for (desk.go), 0 a user's own. A desk's codes do not count
// among the user's (and one a computer: a new one replaces the last)
func (s *Server) makeClaimFor(acct string, desk, node uint64) (string, int64) {
	code := newClaimCode()
	now := nowS()
	exp := now + int64(claimTTL.Seconds())
	s.store.Do(func(st *State) bool {
		var mine []string
		for h, c := range st.Claims {
			if c.Account == acct && c.Desk == desk {
				mine = append(mine, h)
			}
		}
		most := claimPerAcct
		if desk != 0 {
			most = 1
		}
		for len(mine) >= most {
			old := 0
			for i := range mine {
				if st.Claims[mine[i]].Created < st.Claims[mine[old]].Created {
					old = i
				}
			}
			delete(st.Claims, mine[old])
			mine = append(mine[:old], mine[old+1:]...)
		}
		st.Claims[hashToken(code)] = &ClaimRec{Account: acct, Created: now, Expires: exp, Desk: desk, For: node}
		return true
	})
	return code, exp
}

// takeClaim: what a code stands for (its account, and for a desk's code the computer and the node), consumed (no
// Account: unknown, expired)
func (s *Server) takeClaim(code string) (got ClaimRec) {
	code = normClaim(code)
	if code == "" {
		return
	}
	h := hashToken(code)
	s.store.Do(func(st *State) bool {
		c := st.Claims[h]
		if c == nil {
			return false
		}
		delete(st.Claims, h)
		if c.Expires > nowS() {
			got = *c
		}
		return true
	})
	return
}

// tokensSweep: claims and e-mail tokens past their time go (once a minute)
func (s *Server) tokensSweep() {
	now := nowS()
	s.store.Do(func(st *State) bool {
		n := 0
		for h, c := range st.Claims {
			if c.Expires <= now {
				delete(st.Claims, h)
				n++
			}
		}
		for h, t := range st.Tokens {
			if t.Expires <= now {
				delete(st.Tokens, h)
				n++
			}
		}
		return n > 0
	})
}
