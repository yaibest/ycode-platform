package npf

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net"
)

// The address probe (nat-traversal.md 6.4, libnpf src/ice/bind.c and
// natprobe.c): BIND_REQ / BOUNCE_REQ from a node, BIND_RESP from a probe
// server, each a whole-packet SIV under the day's probe_key (LabelProbe).
//
//	ticket    = id(8) | expire(4) | HMAC-SHA256(ticket_secret, id | expire)[0..15]
//	proof     = expire(4) | HMAC-SHA256(ticket_secret, "npf-addr-proof-v1" | id(8) | ip(16) | expire)[0..15]
//	probe_key = HMAC-SHA256(probe_master, "npf-probe-key-v1" | day(4))
//
// Integers little-endian, IP addresses in network order; ids are node
// numbers or client ids, ip the IPv4-mapped form of an IPv4 address.

const (
	PktBindReq   = 1
	PktBindResp  = 2
	PktBounceReq = 7

	ProbeReqMin  = 96  // BIND_REQ and BOUNCE_REQ on the wire; others are not opened
	ProbeReqMax  = 200 // (libnpf NPF_BIND_REQ_MIN, _MAX)
	TicketLen    = 28
	ProofLen     = 20
	BounceTarget = 1 + 2 + 4 + 12 // after the ticket: family 4 | port | addr | txid
)

// ProbeKey is the day's probe_key (day: Unix seconds / 86400).
func ProbeKey(master []byte, day uint32) [32]byte {
	m := hmac.New(sha256.New, master)
	m.Write([]byte("npf-probe-key-v1"))
	var d [4]byte
	PutLE32(d[:], day)
	m.Write(d[:])
	var k [32]byte
	copy(k[:], m.Sum(nil))
	return k
}

func ticketMac(secret []byte, idExp []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write(idExp)
	return m.Sum(nil)[:16]
}

// Ticket issues the ticket of id valid until expire (Unix seconds).
func Ticket(secret []byte, id uint64, expire uint32) []byte {
	t := make([]byte, TicketLen)
	PutLE64(t, id)
	PutLE32(t[8:], expire)
	copy(t[12:], ticketMac(secret, t[:12]))
	return t
}

// TicketCheck: the ticket's id when its mac is right and it has not expired at now.
func TicketCheck(secret, t []byte, now int64) (uint64, bool) {
	if len(t) < TicketLen || subtle.ConstantTimeCompare(ticketMac(secret, t[:12]), t[12:TicketLen]) != 1 {
		return 0, false
	}
	if int64(LE32(t[8:])) <= now {
		return 0, false
	}
	return LE64(t), true
}

func proofMac(secret []byte, id uint64, ip net.IP, expire []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("npf-addr-proof-v1"))
	var b [8]byte
	PutLE64(b[:], id)
	m.Write(b[:])
	m.Write(ip.To16())
	m.Write(expire)
	return m.Sum(nil)[:16]
}

// Proof: that id's request came from ip (the answer went there), valid until expire.
func Proof(secret []byte, id uint64, ip net.IP, expire uint32) []byte {
	p := make([]byte, ProofLen)
	PutLE32(p, expire)
	copy(p[4:], proofMac(secret, id, ip, p[:4]))
	return p
}

// ProofCheck: p proves id at ip and has not expired at now.
func ProofCheck(secret, p []byte, id uint64, ip net.IP, now int64) bool {
	if len(p) != ProofLen || ip.To16() == nil || int64(LE32(p)) <= now {
		return false
	}
	return subtle.ConstantTimeCompare(proofMac(secret, id, ip, p[:4]), p[4:]) == 1
}

// BindRespBody: family(1) | port(2) | addr(4 or 16) | srv_time_ms(8) [| proof(20)].
func BindRespBody(addr *net.UDPAddr, srvMs uint64, proof []byte) []byte {
	ip, fam := addr.IP.To4(), byte(4)
	if ip == nil {
		ip, fam = addr.IP.To16(), 6
	}
	b := make([]byte, 0, 3+len(ip)+8+len(proof))
	b = append(b, fam, byte(addr.Port), byte(addr.Port>>8))
	b = append(b, ip...)
	var t [8]byte
	PutLE64(t[:], srvMs)
	b = append(b, t[:]...)
	return append(b, proof...)
}

// BindResp is a parsed BIND_RESP body (as npf_bind_resp_parse).
type BindResp struct {
	Addr  *net.UDPAddr
	SrvMs uint64
	Proof []byte // nil: none
}

func ParseBindResp(b []byte) (*BindResp, error) {
	if len(b) < 1 || (b[0] != 4 && b[0] != 6) {
		return nil, errors.New("family")
	}
	al := 4
	if b[0] == 6 {
		al = 16
	}
	if len(b) < 3+al+8 {
		return nil, errors.New("short")
	}
	r := &BindResp{Addr: &net.UDPAddr{IP: net.IP(append([]byte{}, b[3:3+al]...)), Port: int(LE16(b[1:]))},
		SrvMs: LE64(b[3+al:])}
	if len(b) >= 3+al+8+ProofLen {
		r.Proof = append([]byte{}, b[3+al+8:3+al+8+ProofLen]...)
	}
	return r, nil
}
