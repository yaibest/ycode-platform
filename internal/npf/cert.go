package npf

import (
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"strings"
)

// Certificates (security.md 3.2, libnpf src/crypto/cert.c):
//
//	cert = ver(1)=1 | type(1) | issuer_key_id(4) | serial(8) | subject(8)
//	     | not_before(4) | not_after(4) | ext_len(2) | ext | sign_pub(32) | dh_pub(32) | sig(64)
//	sig  = Ed25519(issuer, "npf-cert-v1" | everything before sig)

const (
	CertIntermediate = 1
	CertModel        = 2
	CertNode         = 3
	CertClient       = 5
	CertVendor       = 6

	PermServerList = 1 << 8
	PermGrant      = 1 << 9
	PermUpdate     = 1 << 10

	CertMax = 512
)

const (
	extKeyGen  = 1
	extVendor  = 2
	extProduct = 3
	extAccount = 4
	extPerms   = 5
	extHosted  = 6
	extQuota   = 7
	extRate    = 8
	extFlags   = 9
	extReg     = 10
	extLid     = 11
)

type Cert struct {
	Type      int
	IssuerKey uint32
	Serial    uint64
	Subject   uint64
	NotBefore uint32
	NotAfter  uint32
	KeyGen    uint32
	Vendor    uint32
	Product   uint32
	Account   uint64
	Perms     uint16
	Hosted    bool
	Quota     uint32
	Rate      uint16
	Flags     uint8
	Reg       uint64
	Lid       []byte // 16 bytes or nil
	SignPub   [32]byte
	DhPub     [32]byte
	Sig       [64]byte
	Raw       []byte

	has map[int]bool
}

// IssuerKeyID: BLAKE2b-256(issuer sign_pub)[0..3] (npf_fp's low 32 bits).
func IssuerKeyID(pub []byte) uint32 { return uint32(FP(pub)) }

func putExt(b []byte, t int, v []byte) []byte {
	b = append(b, byte(t), byte(len(v)))
	return append(b, v...)
}

func u16(v uint16) []byte { b := make([]byte, 2); PutLE16(b, v); return b }
func u32(v uint32) []byte { b := make([]byte, 4); PutLE32(b, v); return b }
func u64(v uint64) []byte { b := make([]byte, 8); PutLE64(b, v); return b }

// Sign encodes c, signed by the issuer's key, and returns the bytes (also
// in c.Raw). Extensions are written when non-zero (KeyGen, Vendor,
// Product, Account, Perms, Hosted, Quota, Rate, Flags, Reg, Lid).
func (c *Cert) Sign(issuer ed25519.PrivateKey) []byte {
	var ext []byte
	if c.KeyGen != 0 {
		ext = putExt(ext, extKeyGen, u32(c.KeyGen))
	}
	if c.Vendor != 0 {
		ext = putExt(ext, extVendor, u32(c.Vendor))
	}
	if c.Product != 0 {
		ext = putExt(ext, extProduct, u32(c.Product))
	}
	if c.Account != 0 {
		ext = putExt(ext, extAccount, u64(c.Account))
	}
	if c.Perms != 0 {
		ext = putExt(ext, extPerms, u16(c.Perms))
	}
	if c.Hosted {
		ext = putExt(ext, extHosted, []byte{1})
	}
	if c.Quota != 0 {
		ext = putExt(ext, extQuota, u32(c.Quota))
	}
	if c.Rate != 0 {
		ext = putExt(ext, extRate, u16(c.Rate))
	}
	if c.Flags != 0 {
		ext = putExt(ext, extFlags, []byte{c.Flags})
	}
	if c.Reg != 0 {
		ext = putExt(ext, extReg, u64(c.Reg))
	}
	if len(c.Lid) == 16 {
		ext = putExt(ext, extLid, c.Lid)
	}
	pub := issuer.Public().(ed25519.PublicKey)
	c.IssuerKey = IssuerKeyID(pub)
	b := make([]byte, 32, 32+len(ext)+128)
	b[0] = 1
	b[1] = byte(c.Type)
	PutLE32(b[2:], c.IssuerKey)
	PutLE64(b[6:], c.Serial)
	PutLE64(b[14:], c.Subject)
	PutLE32(b[22:], c.NotBefore)
	PutLE32(b[26:], c.NotAfter)
	PutLE16(b[30:], uint16(len(ext)))
	b = append(b, ext...)
	b = append(b, c.SignPub[:]...)
	b = append(b, c.DhPub[:]...)
	sig := Sign2(issuer, "npf-cert-v1", b)
	copy(c.Sig[:], sig)
	b = append(b, sig...)
	c.Raw = b
	return b
}

// ParseCert parses one certificate at the start of b (no signature
// check): the certificate and the bytes it takes.
func ParseCert(b []byte) (*Cert, int, error) {
	if len(b) < 32+128 || b[0] != 1 {
		return nil, 0, errors.New("cert: short or version")
	}
	el := int(LE16(b[30:]))
	n := 32 + el + 128
	if n > len(b) || n > CertMax {
		return nil, 0, errors.New("cert: length")
	}
	c := &Cert{
		Type:      int(b[1]),
		IssuerKey: LE32(b[2:]),
		Serial:    LE64(b[6:]),
		Subject:   LE64(b[14:]),
		NotBefore: LE32(b[22:]),
		NotAfter:  LE32(b[26:]),
		has:       map[int]bool{},
	}
	e := b[32 : 32+el]
	for len(e) > 0 {
		if len(e) < 2 || len(e)-2 < int(e[1]) {
			return nil, 0, errors.New("cert: extension")
		}
		t, l, v := int(e[0]), int(e[1]), e[2:2+int(e[1])]
		ok := true
		switch {
		case t == extKeyGen && l == 4:
			c.KeyGen = LE32(v)
		case t == extVendor && l == 4:
			c.Vendor = LE32(v)
		case t == extProduct && l == 4:
			c.Product = LE32(v)
		case t == extAccount && l == 8:
			c.Account = LE64(v)
		case t == extPerms && l == 2:
			c.Perms = LE16(v)
		case t == extHosted && l == 1:
			c.Hosted = v[0] != 0
		case t <= 6:
			return nil, 0, errors.New("cert: known extension of a wrong length")
		case t == extQuota && l == 4:
			c.Quota = LE32(v)
		case t == extRate && l == 2:
			c.Rate = LE16(v)
		case t == extFlags && l == 1:
			c.Flags = v[0]
		case t == extReg && l == 8:
			c.Reg = LE64(v)
		case t == extLid && l == 16:
			c.Lid = append([]byte{}, v...)
		default:
			ok = false // unknown (or of another length): skipped, as libnpf does
		}
		if ok {
			c.has[t] = true
		}
		e = e[2+l:]
	}
	p := 32 + el
	copy(c.SignPub[:], b[p:])
	copy(c.DhPub[:], b[p+32:])
	copy(c.Sig[:], b[p+64:])
	c.Raw = append([]byte{}, b[:n]...)
	return c, n, nil
}

// CheckSig: signed by issuerPub (its key id matching).
func (c *Cert) CheckSig(issuerPub []byte) bool {
	if IssuerKeyID(issuerPub) != c.IssuerKey {
		return false
	}
	return Verify2(c.Sig[:], issuerPub, "npf-cert-v1", c.Raw[:len(c.Raw)-64])
}

// ValidAt: now (Unix s) in its period; 0 skips the check.
func (c *Cert) ValidAt(now int64) bool {
	return now == 0 || (now >= int64(c.NotBefore) && now <= int64(c.NotAfter))
}

// VerifyChain parses "inter | leaf" as npf_cert_chain_parse does.
func VerifyChain(roots [][32]byte, b []byte, now int64) (inter, leaf *Cert, err error) {
	inter, n1, err := ParseCert(b)
	if err != nil {
		return nil, nil, err
	}
	leaf, n2, err := ParseCert(b[n1:])
	if err != nil {
		return nil, nil, err
	}
	if n1+n2 != len(b) || leaf.Type >= 16 {
		return nil, nil, errors.New("chain: length")
	}
	if err := verifyInter(roots, inter, uint16(1)<<leaf.Type, now); err != nil {
		return nil, nil, err
	}
	if !leaf.CheckSig(inter.SignPub[:]) || !leaf.ValidAt(now) {
		return nil, nil, errors.New("chain: leaf signature or validity")
	}
	return inter, leaf, nil
}

func verifyInter(roots [][32]byte, inter *Cert, perm uint16, now int64) error {
	ok := false
	for _, r := range roots {
		if inter.CheckSig(r[:]) {
			ok = true
			break
		}
	}
	if !ok || inter.Type != CertIntermediate || inter.Perms&perm == 0 || !inter.ValidAt(now) {
		return errors.New("chain: intermediate")
	}
	return nil
}

// Signed blobs (the server list, update manifests):
//
//	ver(1)=1 | flags(1) | inter_len(2) | inter | payload_len(4) | payload | sig(64)
func SignBlob(inter []byte, signer ed25519.PrivateKey, perm uint16, payload []byte) []byte {
	dom := blobDomain(perm)
	b := []byte{1, 0, 0, 0}
	PutLE16(b[2:], uint16(len(inter)))
	b = append(b, inter...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(payload)))
	b = append(b, payload...)
	return append(b, Sign2(signer, dom, payload)...)
}

func blobDomain(perm uint16) string {
	switch perm {
	case PermServerList:
		return "npf-serverlist-v1"
	case PermUpdate:
		return "npf-update-v1"
	}
	return ""
}

// VerifyBlob as npf_signed_verify: the payload.
func VerifyBlob(roots [][32]byte, perm uint16, blob []byte) ([]byte, error) {
	dom := blobDomain(perm)
	if dom == "" || len(blob) < 8+64 || blob[0] != 1 {
		return nil, errors.New("blob: format")
	}
	il := int(LE16(blob[2:]))
	if 4+il+4 > len(blob) {
		return nil, errors.New("blob: length")
	}
	inter, n, err := ParseCert(blob[4 : 4+il])
	if err != nil || n != il {
		return nil, errors.New("blob: intermediate")
	}
	if err := verifyInter(roots, inter, perm, 0); err != nil {
		return nil, err
	}
	pl := int(LE32(blob[4+il:]))
	p := 8 + il
	if pl > len(blob) || p+pl+64 != len(blob) {
		return nil, errors.New("blob: payload length")
	}
	if !Verify2(blob[p+pl:], inter.SignPub[:], dom, blob[p:p+pl]) {
		return nil, errors.New("blob: signature")
	}
	return blob[p : p+pl], nil
}

// The model credential (security.md 4.1):
//
//	"NPFV2." + base64url(vendor cert | model cert | model_seed(32) | chk(4)),
//	chk = BLAKE2b-256(everything before)[0..3]
func ModelCredential(vendorCert, modelCert, modelSeed []byte) string {
	b := append(append(append([]byte{}, vendorCert...), modelCert...), modelSeed...)
	h := KDF(nil, b)
	b = append(b, h[:4]...)
	return "NPFV2." + B64(b)
}

// ParseModelCredential: the two certificates and the model's seed.
func ParseModelCredential(s string) (vendor, model *Cert, seed []byte, err error) {
	if !strings.HasPrefix(s, "NPFV2.") {
		return nil, nil, nil, errors.New("not NPFV2")
	}
	b, err := UnB64(s[6:])
	if err != nil || len(b) <= 36 {
		return nil, nil, nil, errors.New("model credential: encoding")
	}
	h := KDF(nil, b[:len(b)-4])
	if string(h[:4]) != string(b[len(b)-4:]) {
		return nil, nil, nil, errors.New("model credential: checksum")
	}
	vendor, n1, err := ParseCert(b[:len(b)-36])
	if err != nil {
		return nil, nil, nil, err
	}
	model, n2, err := ParseCert(b[n1 : len(b)-36])
	if err != nil {
		return nil, nil, nil, err
	}
	if n1+n2+36 != len(b) || vendor.Type != CertVendor || model.Type != CertModel {
		return nil, nil, nil, errors.New("model credential: certificates")
	}
	return vendor, model, append([]byte{}, b[len(b)-36:len(b)-4]...), nil
}

// HwFP: the platform's fingerprint of an enrolment's items, in the order
// sent: BLAKE2b-256("npf-hw-v2" | per item len(k)(1) | k | h(16)).
func HwFP(kinds []string, hashes [][]byte) [32]byte {
	b := []byte("npf-hw-v2")
	for i, k := range kinds {
		b = append(b, byte(len(k)))
		b = append(b, k...)
		b = append(b, hashes[i]...)
	}
	return KDF(nil, b)
}

var damm = [10][10]byte{
	{0, 3, 1, 7, 5, 9, 8, 6, 4, 2}, {7, 0, 9, 2, 1, 5, 4, 8, 6, 3}, {4, 2, 0, 6, 8, 7, 1, 3, 5, 9},
	{1, 7, 5, 0, 9, 8, 3, 4, 2, 6}, {6, 1, 2, 3, 0, 4, 5, 9, 7, 8}, {3, 6, 7, 4, 2, 0, 9, 5, 8, 1},
	{5, 8, 6, 9, 7, 2, 0, 1, 3, 4}, {8, 9, 4, 5, 3, 6, 2, 0, 1, 7}, {9, 4, 3, 8, 6, 1, 7, 2, 0, 5},
	{2, 5, 8, 1, 4, 3, 6, 7, 9, 0}}

// DammDigit: the check digit of the digits of v.
func DammDigit(v uint64) uint64 {
	s := []byte{}
	for x := v; x > 0; x /= 10 {
		s = append([]byte{byte('0' + x%10)}, s...)
	}
	in := byte(0)
	for _, c := range s {
		in = damm[in][c-'0']
	}
	return uint64(in)
}

// ParseNumber: a device number (9 digits, Damm), 0 when not one.
func ParseNumber(s string) uint64 {
	var v uint64
	digits := 0
	in := byte(0)
	for _, c := range []byte(s) {
		if c == ' ' || c == '-' {
			continue
		}
		if c < '0' || c > '9' {
			return 0
		}
		in = damm[in][c-'0']
		v = v*10 + uint64(c-'0')
		digits++
	}
	if digits == 9 && in == 0 && v >= 100000000 {
		return v
	}
	return 0
}

// NewNumber: 8 random digits (the first 1..9) and the Damm check digit.
func NewNumber() uint64 {
	var b [8]byte
	Random(b[:])
	v := 10000000 + LE64(b[:])%90000000
	return v*10 + DammDigit(v)
}
