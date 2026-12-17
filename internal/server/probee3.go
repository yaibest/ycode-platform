package server

import (
	"context"
	"math/rand/v2"
	"net"
	"slices"
	"sort"
	"strings"
	"time"
)

// E3 from relay servers (ycode platform.md PN2; nat-traversal.md 4.1, 4.2; signaling.md "probe"):
//   - eligible: a relay server connected and alive (stats within nodeDead), not disabled in the console, whose UDP
//     relay address (resolved to IPv4 when it connects) is on an IP other than E1's and E2's. No E2: no E3 (libnpf
//     reads the endpoints by position).
//   - a connection's E3: the eligible list sorted by relay server id, the entry ticketID mod its length (a node's
//     number, a client's id): connections spread over the relay servers, each stable while the list is unchanged.
//     The tests' --test-probe-e3, when set, is every connection's E3 instead.
//   - the list is made again at each sweep (5 s: a relay server whose stats stopped) and when a relay server
//     connects or goes. When it changed, each online connection whose endpoints changed gets a probe event at a
//     random moment within probePushSpread; libnpf measures again when its endpoints changed.
//   - relay servers get only the day keys (PN2: never probe_master or ticket_secret), sealed on the node connection:
//     at connect and in the first sweep of each UTC day, today's and tomorrow's. From then on a relay server holds
//     yesterday's (kept from before), today's and tomorrow's: what natProbe.open tries.

// probePushSpread: the probe event's spread after a change of the list (signaling.md: 30 s; tests make it short
// before New, which copies it into Server.e3Spread)
var probePushSpread = 30 * time.Second

// e3Max: relay servers on the eligible list; past it the rest (by id) are not E3. The probe pushes are bounded by
// the connections: one timer per connection at most (Conn.probeTimer; a second change before it fires is carried
// by the same push, which reads the endpoints when it fires and is not sent when they are what the connection has)
const e3Max = 256

// e3Cand: a relay server as the choice of E3 sees it
type e3Cand struct {
	id, addr         string // addr: its UDP relay address, IPv4:port ("" none)
	online, disabled bool
}

// e3Eligible: the E3 addresses of the relay servers that may be E3 (online, enabled, an IPv4 other than base), by id
func e3Eligible(cands []e3Cand, base net.IP) []string {
	sort.Slice(cands, func(i, j int) bool { return cands[i].id < cands[j].id })
	var out []string
	for _, c := range cands {
		if !c.online || c.disabled || c.addr == "" || len(out) >= e3Max {
			continue
		}
		h, _, err := net.SplitHostPort(c.addr)
		ip := net.ParseIP(h)
		if err != nil || ip == nil || ip.To4() == nil || ip.Equal(base) {
			continue
		}
		out = append(out, c.addr)
	}
	return out
}

// e3Pick: the E3 of the connection whose ticket names id ("" none)
func e3Pick(list []string, id uint64) string {
	if len(list) == 0 {
		return ""
	}
	return list[id%uint64(len(list))]
}

// probeAddrOf: a relay server's E3, from the UDP relay addresses it said: the first that is (or resolves to) an IPv4
// address with a port ("" none)
func probeAddrOf(udp []string) string {
	for _, a := range udp {
		h, p, err := net.SplitHostPort(a)
		if err != nil || p == "0" || p == "" {
			continue
		}
		ip := net.ParseIP(h)
		if ip == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", h)
			cancel()
			if err == nil && len(ips) > 0 {
				ip = ips[0]
			}
		}
		if ip4 := ip.To4(); ip4 != nil && !ip4.IsUnspecified() {
			return net.JoinHostPort(ip4.String(), p)
		}
	}
	return ""
}

// e3Cands: the relay servers now
func (s *Server) e3Cands() []e3Cand {
	r := s.relay
	r.mu.Lock()
	ns := make([]*nodeConn, 0, len(r.nodes))
	for _, n := range r.nodes {
		ns = append(ns, n)
	}
	r.mu.Unlock()
	if len(ns) == 0 {
		return nil
	}
	off := map[string]bool{}
	s.store.Do(func(st *State) bool {
		for _, n := range ns {
			if x := st.RelayNodes[n.id]; x == nil || x.Disabled {
				off[n.id] = true
			}
		}
		return false
	})
	out := make([]e3Cand, 0, len(ns))
	for _, n := range ns {
		out = append(out, e3Cand{id: n.id, addr: n.probeAddr, online: n.alive(), disabled: off[n.id]})
	}
	return out
}

// e3Refresh: the eligible list made again; changed, the connections whose endpoints changed get a probe push
func (s *Server) e3Refresh() {
	var list []string
	if base := s.probeIP(); base != nil && s.probePort != 0 {
		list = e3Eligible(s.e3Cands(), base)
	}
	s.e3mu.Lock()
	same := slices.Equal(list, s.e3List)
	if !same {
		s.e3List = list
	}
	s.e3mu.Unlock()
	if same {
		return
	}
	s.logf("NAT probe: E3 from %d relay servers %v", len(list), list)
	// (the list first, then the connections: one that logs in after this copy computes its welcome with the new list)
	s.mu.Lock()
	conns := make([]*Conn, 0, len(s.nodes)+len(s.clients))
	for _, c := range s.nodes {
		conns = append(conns, c)
	}
	for _, c := range s.clients {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	s.e3mu.Lock()
	for _, c := range conns {
		if !c.probeSet || c.probeTimer != nil || strings.Join(s.probeForLocked(c.ticketID()), " ") == c.probeSent {
			continue
		}
		c.probeTimer = time.AfterFunc(time.Duration(rand.Int64N(int64(s.e3Spread)+1)), func() { s.probePush(c) })
	}
	s.e3mu.Unlock()
}

// probePush: the probe event, with the endpoints c has now (none sent when they are what it was last given)
func (s *Server) probePush(c *Conn) {
	s.e3mu.Lock()
	if c.probeTimer == nil { // (gone: probeGone)
		s.e3mu.Unlock()
		return
	}
	c.probeTimer = nil
	eps := s.probeForLocked(c.ticketID())
	j := strings.Join(eps, " ")
	send := j != c.probeSent && len(eps) > 0
	if send {
		c.probeSent = j
	}
	s.e3mu.Unlock()
	if send {
		c.event("probe", obj{"probe": eps})
	}
}

// probeGone: c left the routing table; its push, if one is waiting, is not sent
func (s *Server) probeGone(c *Conn) {
	s.e3mu.Lock()
	if c.probeTimer != nil {
		c.probeTimer.Stop()
		c.probeTimer = nil
	}
	c.probeSet = false
	s.e3mu.Unlock()
}

// e3All: every relay server's E3 now (platformIPs: never a candidate passed on)
func (s *Server) e3All() []string {
	s.e3mu.Lock()
	defer s.e3mu.Unlock()
	return append([]string(nil), s.e3List...)
}

// ---- the day keys to the relay servers ----

// relayKeysPush (the sweep; a relay server's connect): today's and tomorrow's probe_key to each relay server that
// has not had them today
func (s *Server) relayKeysPush(now time.Time) {
	if s.relay.nat == nil {
		return
	}
	day := now.Unix() / 86400
	r := s.relay
	r.mu.Lock()
	ns := make([]*nodeConn, 0, len(r.nodes))
	for _, n := range r.nodes {
		ns = append(ns, n)
	}
	r.mu.Unlock()
	for _, n := range ns {
		n.mu.Lock()
		due := n.keysDay < day
		if due {
			n.keysDay = day
		}
		n.mu.Unlock()
		if due {
			n.send(obj{"t": "probe_keys", "keys": r.nat.dayKeysOf(day)})
		}
	}
}
