package server

import (
	"encoding/json"
	"net"
	"strconv"
)

// The addresses of hole punching (security.md 11.1, nat-traversal.md 4.5,
// signaling.md "平台对地址的检查"): what a side's candidates may be at all,
// which of them go to the other side of this call, and its srflx where the
// relay saw it bind (R). Pure functions over the sides' views.

const (
	candsMax = 16 // a side's candidates kept (signaling.md: at most 16); past it the rest are dropped
)

// cand: one candidate as the wire has it ({"t", "a"})
type cand struct {
	T string `json:"t"`
	A string `json:"a"`
}

var candTypes = map[string]bool{"host6": true, "mapped": true, "host4": true, "srflx": true, "pred": true}

// addrView: what the platform knows of one side for the checks
type addrView struct {
	Seen []net.IP // IPs the platform saw it from: signaling, its relay binds (R), its spare's, a proven pub_ip
	// OneHost: tests only (security.md 11.1 test_one_host): loopback is a LAN address and counts as seen
	OneHost bool
}

func isCGNAT(ip net.IP) bool {
	v := ip.To4()
	return v != nil && v[0] == 100 && v[1]&0xc0 == 64
}

// ipEntryOK: an address that can be the other side's at all (the entry check): not unspecified, 0/8, loopback
// (but in tests), link-local, multicast, 240/4 or the broadcast; IPv6 global unicast (2000::/3) only
func ipEntryOK(ip net.IP, oneHost bool) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return oneHost
	}
	if v := ip.To4(); v != nil {
		return v[0] != 0 && v[0] < 224 && !ip.IsLinkLocalUnicast()
	}
	return ip[0]&0xe0 == 0x20 // 2000::/3
}

// parseCandAddr: "1.2.3.4:5678" or "[2408::1]:5678" with a port 1..65535
func parseCandAddr(s string) (net.IP, int, bool) {
	h, p, err := net.SplitHostPort(s)
	if err != nil || len(s) > 64 {
		return nil, 0, false
	}
	ip := net.ParseIP(h)
	port, err := strconv.Atoi(p)
	if ip == nil || err != nil || port < 1 || port > 65535 {
		return nil, 0, false
	}
	if v := ip.To4(); v != nil {
		ip = v
	}
	return ip, port, true
}

// parseCands: a side's cand array through the entry check: known types, addresses that can be the side's,
// at most candsMax, duplicates once
func parseCands(raw json.RawMessage, oneHost bool) []cand {
	var in []cand
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return nil
	}
	var out []cand
	seen := map[string]bool{}
	for _, c := range in {
		if len(out) >= candsMax {
			break
		}
		ip, port, ok := parseCandAddr(c.A)
		if !ok || !candTypes[c.T] || !ipEntryOK(ip, oneHost) || (c.T == "host6") != (ip.To4() == nil) {
			continue
		}
		a := net.JoinHostPort(ip.String(), strconv.Itoa(port))
		if !seen[a] {
			seen[a] = true
			out = append(out, cand{c.T, a})
		}
	}
	return out
}

func (v *addrView) sees(ip net.IP) bool {
	for _, s := range v.Seen {
		if s.Equal(ip) && (!s.IsLoopback() || v.OneHost) {
			return true
		}
	}
	return false
}

// sameLAN: the two sides share a seen IP (one NAT, one LAN): their private candidates may go to each other.
// Loopback counts only in tests (both on the platform's host otherwise prove nothing)
func sameLAN(a, b *addrView) bool {
	for _, x := range a.Seen {
		if (!x.IsLoopback() || a.OneHost) && b.sees(x) {
			return true
		}
	}
	return false
}

func isPrivate4(ip net.IP) bool {
	return ip.To4() != nil && (ip.IsPrivate() || isCGNAT(ip))
}

// forwardCands: the candidates of a side (own) the other side (peer) may get in this call (security.md 11.1):
//   - an IP the platform saw own at: any type (its own address);
//   - private and CGNAT IPv4 (and loopback in tests): only when the sides share a seen IP (same LAN);
//   - other public IPv4, and the platform's own IPs (probe, relays): never;
//   - global IPv6: as the entry check left it (it cannot be verified: signaling is IPv4).
func forwardCands(cs []cand, own, peer *addrView, platform []net.IP) []cand {
	lan := sameLAN(own, peer)
	out := []cand{}
	for _, c := range cs {
		ip, _, ok := parseCandAddr(c.A)
		if !ok {
			continue
		}
		switch {
		case ip.To4() == nil:
			if !ip.IsLoopback() || own.OneHost {
				out = append(out, c)
			}
		case own.sees(ip):
			out = append(out, c)
		case ipIn(ip, platform):
		case isPrivate4(ip) || ip.IsLoopback() && own.OneHost:
			if lan {
				out = append(out, c)
			}
		case own.OneHost && c.T != "host4":
			// tests: the stand-in public addresses of a NAT lab are not seen from loopback (test_one_host)
			out = append(out, c)
		}
	}
	return out
}

func ipIn(ip net.IP, l []net.IP) bool {
	for _, x := range l {
		if x.Equal(ip) {
			return true
		}
	}
	return false
}

// withR: a side's candidates and pub_ip with its srflx where the relay saw it bind (nat-traversal.md 4.5):
// EIM or open: srflx is R (replaced, or added); ADM / APDM / UNKNOWN: R's IP with each srflx's own port, not when
// ip_varies. pub_ip R's IP (not with ip_varies on a hard side)
func withR(cs []cand, p natProfile, r *net.UDPAddr) ([]cand, string) {
	if r == nil || r.IP.To4() == nil {
		return cs, p.PubIP
	}
	ip := r.IP.To4()
	easy := p.Map == "EIM" || p.Open
	if !easy && p.IPVaries {
		return cs, p.PubIP
	}
	out := make([]cand, 0, len(cs)+1)
	had := false
	for _, c := range cs {
		if c.T == "srflx" {
			_, port, _ := parseCandAddr(c.A)
			if easy {
				port = r.Port
			}
			c.A = net.JoinHostPort(ip.String(), strconv.Itoa(port))
			if had && easy {
				continue
			}
			had = true
		}
		out = append(out, c)
	}
	if !had && easy {
		out = append(out, cand{"srflx", r.String()})
		if len(out) > candsMax {
			out = out[:candsMax]
		}
	}
	return out, ip.String()
}

// srflxOf: the first srflx (the one punch_info{cand} compares)
func srflxOf(cs []cand) string {
	for _, c := range cs {
		if c.T == "srflx" {
			return c.A
		}
	}
	return ""
}
