package server

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"ycode-platform/internal/npf"
)

// What the web pages do to the platform (web.go): each change goes through
// the store and, where a connection is affected, ends it, so the node or the
// client learns the new state at its next login as libnpf expects
// (signaling.md "设备的所有者是登录的账户", "删除与解绑").

// countRelayed adds a finished call's relayed bytes to today's count.
func (s *Server) countRelayed(n int64) {
	day := time.Now().UTC().Format("2006-01-02")
	s.mu.Lock()
	if s.relayDay != day {
		s.relayDay, s.relayedDay = day, 0
	}
	s.relayedDay += n
	s.mu.Unlock()
}

type liveStats struct {
	Pending      int   `json:"pending"`   // accounts waiting for approval
	Paid         int   `json:"paid"`      // accounts on a level above 0
	Exhausted    int   `json:"exhausted"` // accounts whose quota is used up now
	RelayNodes   int   `json:"relay_nodes"`
	Nodes        int   `json:"nodes"`
	Clients      int   `json:"clients"`
	Calls        int   `json:"calls"`
	Allocs       int   `json:"allocs"`
	RelayedToday int64 `json:"relayed_today"`
	Enrolled     int   `json:"enrolled"`
	Accounts     int   `json:"accounts"`
}

func (s *Server) stats() liveStats {
	var st liveStats
	day := time.Now().UTC().Format("2006-01-02")
	s.mu.Lock()
	st.Nodes, st.Clients, st.Calls = len(s.nodes), len(s.clients), len(s.calls)
	if s.relayDay == day {
		st.RelayedToday = s.relayedDay
	}
	s.mu.Unlock()
	s.relay.mu.Lock()
	st.Allocs = len(s.relay.byHint)
	s.relay.mu.Unlock()
	now := nowS()
	s.store.Do(func(x *State) bool {
		st.Enrolled, st.Accounts = len(x.Nodes), len(x.Accounts)
		for _, a := range x.Accounts {
			if a.Pending {
				st.Pending++
			}
			if a.Level > 0 && (a.LevelUntil == 0 || a.LevelUntil > now) {
				st.Paid++
			}
		}
		return false
	})
	s.quota.mu.Lock()
	st.Exhausted = len(s.quota.ex)
	s.quota.mu.Unlock()
	st.RelayNodes = s.nodesOnline()
	return st
}

type online struct {
	IP    string
	Since time.Time
	App   string
	Nat   json.RawMessage // the last nat_report's profile (nil: none yet)
	Pub   bool            // its pub_ip proven by a probe's proof
}

// onlineNode: the node's connection now, if any
func (s *Server) onlineNode(num uint64) (online, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.nodes[num]
	if c == nil {
		return online{}, false
	}
	return online{IP: c.ip, Since: c.since, App: strings.TrimSpace(c.appName + " " + c.appVer), Nat: c.nat, Pub: c.pubSeen}, true
}

// closeWhere ends the logged-in connections fn picks (after the lock: close writes)
func (s *Server) closeWhere(fn func(c *Conn) bool, why string) int {
	var cs []*Conn
	s.mu.Lock()
	for _, c := range s.nodes {
		if fn(c) {
			cs = append(cs, c)
		}
	}
	for _, c := range s.clients {
		if fn(c) {
			cs = append(cs, c)
		}
	}
	s.mu.Unlock()
	for _, c := range cs {
		c.close(why)
	}
	return len(cs)
}

// nodeFP: the key fingerprint of a node record (its terminal's key in an account)
func nodeFP(r *NodeRec) string {
	b, err := npf.UnB64(r.DhPub)
	if err != nil || len(b) != 32 {
		return ""
	}
	return strconv.FormatUint(npf.FP(b), 10)
}

// removeDevice: the owner takes a computer out of its account: no owner, its
// share codes void, the account's terminal on it ended, its connection closed
// (it logs in again without an owner and drops the account's data).
func (s *Server) removeDevice(acct string, num uint64) bool {
	key := strconv.FormatUint(num, 10)
	done, fp := false, ""
	s.store.Do(func(st *State) bool {
		r := st.Nodes[key]
		if r == nil || r.Owner != acct {
			return false
		}
		r.Owner, r.OwnerOp = "", ""
		s.dropShares(st, key)
		s.dropDesks(st, num)
		fp = nodeFP(r)
		if a := st.Accounts[acct]; a != nil && fp != "" {
			delete(a.Terminals, fp)
		}
		done = true
		return true
	})
	if done {
		s.closeWhere(func(c *Conn) bool { return c.role == "node" && c.number == num }, "removed from its account")
		s.logf("web: node %d removed from account %s", num, acct)
	}
	return done
}

// signOutTerminal: as that computer's own account_logout: the terminal goes,
// the nodes its login made the account own have no owner, its connections end.
func (s *Server) signOutTerminal(acct, fp string) bool {
	done := false
	s.store.Do(func(st *State) bool {
		a := st.Accounts[acct]
		if a == nil {
			return false
		}
		lid, ok := a.Terminals[fp]
		if !ok {
			return false
		}
		delete(a.Terminals, fp)
		for _, r := range st.Nodes {
			if r.Owner == acct && (r.OwnerOp == lid || nodeFP(r) == fp) {
				r.Owner, r.OwnerOp = "", ""
				s.dropShares(st, strconv.FormatUint(r.Number, 10))
				s.dropDesks(st, r.Number)
			}
		}
		done = true
		return true
	})
	if done {
		n, _ := strconv.ParseUint(fp, 10, 64)
		s.closeWhere(func(c *Conn) bool { return c.fp == n }, "signed out from the web")
		s.logf("web: terminal %s of account %s signed out", fp, acct)
	}
	return done
}

// renameDevice: as node_name
func (s *Server) renameDevice(acct string, num uint64, name string) bool {
	name = strings.TrimSpace(name)
	if len(name) > 128 || strings.ContainsAny(name, "\n\r\x00") {
		return false
	}
	done := false
	s.store.Do(func(st *State) bool {
		r := st.Nodes[strconv.FormatUint(num, 10)]
		if r == nil || (acct != "" && r.Owner != acct) {
			return false
		}
		r.Name, done = name, true
		return true
	})
	return done
}

// deleteShare: as share_del, by the owner of the share's node
func (s *Server) deleteShare(acct, locator string) bool {
	done := false
	s.store.Do(func(st *State) bool {
		r := st.Shares[locator]
		if r == nil {
			return false
		}
		if n := st.Nodes[r.Node]; acct != "" && (n == nil || n.Owner != acct) {
			return false
		}
		delete(st.Shares, locator)
		done = true
		return true
	})
	return done
}

// setNodeDisabled: refused at login while disabled; its connection ends now
func (s *Server) setNodeDisabled(num uint64, why string) bool {
	done := false
	s.store.Do(func(st *State) bool {
		r := st.Nodes[strconv.FormatUint(num, 10)]
		if r == nil {
			return false
		}
		r.Disabled, done = why, true
		return true
	})
	if done && why != "" {
		s.closeWhere(func(c *Conn) bool { return c.role == "node" && c.number == num }, "disabled")
	}
	return done
}

func (s *Server) unfreezeNode(num uint64) bool {
	done := false
	s.store.Do(func(st *State) bool {
		r := st.Nodes[strconv.FormatUint(num, 10)]
		if r == nil || r.FrozenTill == 0 {
			return false
		}
		r.FrozenTill, done = 0, true
		return true
	})
	s.mu.Lock()
	delete(s.replace, num)
	s.mu.Unlock()
	return done
}

// clearOwner: the console's: the node has no owner (its terminal for that account ends)
func (s *Server) clearOwner(num uint64) bool {
	owner := ""
	s.store.Do(func(st *State) bool {
		if r := st.Nodes[strconv.FormatUint(num, 10)]; r != nil {
			owner = r.Owner
		}
		return false
	})
	return owner != "" && s.removeDevice(owner, num)
}

// endAccount: the account's sessions everywhere: web sessions, terminals, connections
func (s *Server) endAccountSessions(acct string, keepWeb string) {
	s.store.Do(func(st *State) bool {
		for h, w := range st.WebSessions {
			if w.Account == acct && h != keepWeb {
				delete(st.WebSessions, h)
			}
		}
		return true
	})
}

func (s *Server) disableAccount(acct, why string) bool {
	done := false
	s.store.Do(func(st *State) bool {
		a := st.Accounts[acct]
		if a == nil {
			return false
		}
		a.Disabled, done = why, true
		if why != "" {
			for h, w := range st.WebSessions {
				if w.Account == acct {
					delete(st.WebSessions, h)
				}
			}
		}
		return true
	})
	if done && why != "" {
		s.closeWhere(func(c *Conn) bool { return c.account == acct }, "account disabled")
	}
	return done
}

// deleteAccount: its nodes have no owner (their share codes void), then it goes
func (s *Server) deleteAccount(acct string) bool {
	done := false
	var nums []uint64
	s.store.Do(func(st *State) bool {
		if st.Accounts[acct] == nil {
			return false
		}
		for k, r := range st.Nodes {
			if r.Owner == acct {
				r.Owner, r.OwnerOp = "", ""
				s.dropShares(st, k)
				nums = append(nums, r.Number)
			}
		}
		for h, w := range st.WebSessions {
			if w.Account == acct {
				delete(st.WebSessions, h)
			}
		}
		dropAccountEverywhere(st, acct)
		delete(st.Accounts, acct)
		done = true
		return true
	})
	if done {
		s.closeWhere(func(c *Conn) bool {
			if c.account == acct {
				return true
			}
			for _, n := range nums {
				if c.role == "node" && c.number == n {
					return true
				}
			}
			return false
		}, "account deleted")
	}
	return done
}

func (s *Server) setPassword(acct, pw string) error {
	if len(pw) < 8 {
		return errPwShort
	}
	h := hashPassword(pw)
	s.store.Do(func(st *State) bool {
		if a := st.Accounts[acct]; a != nil {
			a.PwHash = h
			return true
		}
		return false
	})
	return nil
}

// ---- files: call records and the audit, read from their ends ----

const tailMax = 2 << 20 // the last bytes of a record file read for a page

// tailLines: the file's last lines (at most tailMax bytes), newest first
func tailLines(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil
	}
	start := fi.Size() - tailMax
	if start < 0 {
		start = 0
	}
	f.Seek(start, io.SeekStart)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var lines []string
	first := start > 0
	for sc.Scan() {
		if first { // (a partial line where the read began)
			first = false
			continue
		}
		if t := strings.TrimSpace(sc.Text()); t != "" {
			lines = append(lines, t)
		}
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return lines
}

func (s *Server) recentCalls(filter string, max int) []CallRecord {
	var out []CallRecord
	for _, l := range tailLines(filepath.Join(s.cfg.Data, "calls.jsonl")) {
		var r CallRecord
		if json.Unmarshal([]byte(l), &r) != nil {
			continue
		}
		if filter != "" && !strings.Contains(r.Caller, filter) && !strings.Contains(r.Callee, filter) {
			continue
		}
		out = append(out, r)
		if len(out) >= max {
			break
		}
	}
	return out
}

type auditRec struct {
	At     int64  `json:"at"`
	Who    string `json:"who"`
	What   string `json:"what"`
	Target string `json:"target,omitempty"`
	IP     string `json:"ip"`
}

func (s *Server) audit(who, what, target, ip string) {
	if s.store.Shut() {
		return
	}
	b, _ := json.Marshal(auditRec{At: nowS(), Who: who, What: what, Target: target, IP: ip})
	f, err := os.OpenFile(filepath.Join(s.cfg.Data, "audit.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		s.logf("audit: %v", err)
		return
	}
	f.Write(append(b, '\n'))
	f.Close()
}

func (s *Server) recentAudit(max int) []auditRec {
	var out []auditRec
	for _, l := range tailLines(filepath.Join(s.cfg.Data, "audit.jsonl")) {
		var r auditRec
		if json.Unmarshal([]byte(l), &r) == nil {
			out = append(out, r)
		}
		if len(out) >= max {
			break
		}
	}
	return out
}

// sortedNodes: the store's nodes as values, the ones seen last first
func sortedNodes(st *State, keep func(*NodeRec) bool) []NodeRec {
	var out []NodeRec
	for _, r := range st.Nodes {
		if keep == nil || keep(r) {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastSeen != out[j].LastSeen {
			return out[i].LastSeen > out[j].LastSeen
		}
		return out[i].Number < out[j].Number
	})
	return out
}
