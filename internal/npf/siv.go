package npf

import (
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"math/bits"

	"golang.org/x/crypto/chacha20"
)

// The SIV sealing of the UDP control packets (nat-traversal.md 6.2,
// libnpf src/crypto/siv.c): per-direction keys from one ChaCha20 block
// under a 12-byte label, tag = SipHash-2-4-128(k_mac[dir], P)[0..11], P
// encrypted with ChaCha20(k_enc[dir], nonce = tag).

const (
	SivTag = 12

	LabelRelay = "NPF-RELAY-v1"
	LabelRData = "NPF-RDATA-v2"
	LabelProbe = "NPF-PROBE-v1"
	LabelSigHS = "NPF-SIGHS-v1"

	DirReq  = 0
	DirResp = 1

	PktHdr = 20 // type(1) | flags(1) | body_len(2) | txid(12) | ts_ms(4)
)

type SivKeys struct {
	Enc [2][32]byte
	Mac [2][16]byte
}

func chacha(key, nonce []byte, counter uint32, dst, src []byte) {
	c, err := chacha20.NewUnauthenticatedCipher(key, nonce)
	if err != nil {
		panic(err)
	}
	c.SetCounter(counter)
	c.XORKeyStream(dst, src)
}

func SivDerive(key []byte, label string) *SivKeys {
	k := &SivKeys{}
	for dir := 0; dir < 2; dir++ {
		var blk [64]byte
		chacha(key, []byte(label), uint32(dir), blk[:], blk[:])
		copy(k.Enc[dir][:], blk[:32])
		copy(k.Mac[dir][:], blk[32:48])
	}
	return k
}

type sip struct{ v0, v1, v2, v3 uint64 }

func (s *sip) round() {
	s.v0 += s.v1
	s.v1 = bits.RotateLeft64(s.v1, 13)
	s.v1 ^= s.v0
	s.v0 = bits.RotateLeft64(s.v0, 32)
	s.v2 += s.v3
	s.v3 = bits.RotateLeft64(s.v3, 16)
	s.v3 ^= s.v2
	s.v0 += s.v3
	s.v3 = bits.RotateLeft64(s.v3, 21)
	s.v3 ^= s.v0
	s.v2 += s.v1
	s.v1 = bits.RotateLeft64(s.v1, 17)
	s.v1 ^= s.v2
	s.v2 = bits.RotateLeft64(s.v2, 32)
}

func sipInit(key []byte) sip {
	k0, k1 := binary.LittleEndian.Uint64(key), binary.LittleEndian.Uint64(key[8:])
	return sip{0x736f6d6570736575 ^ k0, 0x646f72616e646f6d ^ k1, 0x6c7967656e657261 ^ k0, 0x7465646279746573 ^ k1}
}

func (s *sip) absorb(in []byte, fin uint64) {
	b := uint64(len(in)) << 56
	for len(in) >= 8 {
		m := binary.LittleEndian.Uint64(in)
		s.v3 ^= m
		s.round()
		s.round()
		s.v0 ^= m
		in = in[8:]
	}
	for i := len(in) - 1; i >= 0; i-- {
		b |= uint64(in[i]) << (8 * uint(i))
	}
	s.v3 ^= b
	s.round()
	s.round()
	s.v0 ^= b
	s.v2 ^= fin
	s.round()
	s.round()
	s.round()
	s.round()
}

func SipHash128(key, in []byte) [16]byte {
	s := sipInit(key)
	s.v1 ^= 0xee
	s.absorb(in, 0xee)
	var out [16]byte
	binary.LittleEndian.PutUint64(out[:], s.v0^s.v1^s.v2^s.v3)
	s.v1 ^= 0xdd
	s.round()
	s.round()
	s.round()
	s.round()
	binary.LittleEndian.PutUint64(out[8:], s.v0^s.v1^s.v2^s.v3)
	return out
}

func SipHash64(key, in []byte) uint64 {
	s := sipInit(key)
	s.absorb(in, 0xff)
	return s.v0 ^ s.v1 ^ s.v2 ^ s.v3
}

// SivSeal: buf = tag slot (12) | P; sealed in place.
func (k *SivKeys) Seal(dir int, buf []byte) {
	p := buf[SivTag:]
	tag := SipHash128(k.Mac[dir][:], p)
	copy(buf, tag[:SivTag])
	chacha(k.Enc[dir][:], buf[:SivTag], 0, p, p)
}

// Open: P, or an error when it does not authenticate.
func (k *SivKeys) Open(dir int, in []byte) ([]byte, error) {
	if len(in) < SivTag {
		return nil, errors.New("short")
	}
	p := make([]byte, len(in)-SivTag)
	chacha(k.Enc[dir][:], in[:SivTag], 0, p, in[SivTag:])
	tag := SipHash128(k.Mac[dir][:], p)
	if subtle.ConstantTimeCompare(tag[:SivTag], in[:SivTag]) != 1 {
		return nil, errors.New("auth")
	}
	return p, nil
}

// Pkt is an opened control packet's header and body.
type Pkt struct {
	Type  int
	Flags int
	Txid  [12]byte
	TsMs  uint32
	Body  []byte
}

// PktSeal: a packet of exactly wireLen bytes (padded with zeros before the
// encryption, as npf_pkt_seal).
func (k *SivKeys) PktSeal(dir, typ int, txid []byte, ts uint32, body []byte, wireLen int) ([]byte, error) {
	if wireLen > 1500 || wireLen < SivTag+PktHdr+len(body) || len(body) > 0xffff {
		return nil, errors.New("packet length")
	}
	w := make([]byte, wireLen)
	p := w[SivTag:]
	p[0] = byte(typ)
	p[1] = 0
	PutLE16(p[2:], uint16(len(body)))
	copy(p[4:16], txid)
	PutLE32(p[16:], ts)
	copy(p[PktHdr:], body)
	k.Seal(dir, w)
	return w, nil
}

func (k *SivKeys) PktOpen(dir int, in []byte) (*Pkt, error) {
	if len(in) > 1500 {
		return nil, errors.New("long")
	}
	p, err := k.Open(dir, in)
	if err != nil {
		return nil, err
	}
	if len(p) < PktHdr {
		return nil, errors.New("short")
	}
	bl := int(LE16(p[2:]))
	if PktHdr+bl > len(p) {
		return nil, errors.New("body length")
	}
	pk := &Pkt{Type: int(p[0]), Flags: int(p[1]), TsMs: LE32(p[16:]), Body: p[PktHdr : PktHdr+bl]}
	copy(pk.Txid[:], p[4:16])
	return pk, nil
}

// RELAY_DATA (data-channel.md 9.2, libnpf src/node/relay_data.c).

const (
	RDataHdr  = 16
	RDataAtag = 12
	RDataTF   = 9 << 4
)

type RDataKeys struct {
	Tag, Mask [2][16]byte
}

func RDataDerive(allocKey []byte) *RDataKeys {
	t := SivDerive(allocKey, LabelRData)
	k := &RDataKeys{}
	for dir := 0; dir < 2; dir++ {
		copy(k.Tag[dir][:], t.Enc[dir][:16])
		copy(k.Mask[dir][:], t.Enc[dir][16:32])
	}
	return k
}

func hmOf(tag []byte) []byte { return tag[1+(tag[0]&3):] }

func (k *RDataKeys) mac(dir int, hint []byte, tf byte, seq uint32, dg []byte) uint64 {
	var in [3 + 1 + 4 + 2 + RDataAtag]byte
	copy(in[:3], hint)
	in[3] = tf
	PutLE32(in[4:], seq)
	in[8] = byte(len(dg))
	in[9] = byte(len(dg) >> 8)
	copy(in[10:], dg[:RDataAtag])
	return SipHash64(k.Tag[dir][:], in[:])
}

// Seal writes the header of w (RDataHdr bytes, the datagram after it).
func (k *RDataKeys) Seal(dir int, hint []byte, seq uint32, w []byte) {
	dg := w[RDataHdr:]
	t := k.mac(dir, hint, RDataTF, seq, dg)
	binary.LittleEndian.PutUint64(w, t)
	m := SipHash64(k.Mask[dir][:], w[:8])
	hm := hmOf(w)
	for i := 0; i < 3; i++ {
		w[8+i] = hint[i] ^ hm[i]
	}
	w[11] = byte(RDataTF ^ byte(m))
	PutLE32(w[12:], seq^uint32(m>>8))
}

// RDataHint: the unmasked hint (no key needed), nil when too short.
func RDataHint(w []byte) []byte {
	if len(w) < RDataHdr+RDataAtag {
		return nil
	}
	hm := hmOf(w)
	return []byte{w[8] ^ hm[0], w[9] ^ hm[1], w[10] ^ hm[2]}
}

// Open verifies a RELAY_DATA of dir: its seq.
func (k *RDataKeys) Open(dir int, hint, w []byte) (uint32, bool) {
	if len(w) < RDataHdr+RDataAtag || len(w)-RDataHdr > 0xffff {
		return 0, false
	}
	m := SipHash64(k.Mask[dir][:], w[:8])
	tf := w[11] ^ byte(m)
	if tf != RDataTF {
		return 0, false
	}
	seq := LE32(w[12:]) ^ uint32(m>>8)
	t := k.mac(dir, hint, tf, seq, w[RDataHdr:])
	var tb [8]byte
	binary.LittleEndian.PutUint64(tb[:], t)
	return seq, subtle.ConstantTimeCompare(tb[:], w[:8]) == 1
}
