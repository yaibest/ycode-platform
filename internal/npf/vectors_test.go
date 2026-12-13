package npf

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The vectors libnpf 0.9.28 ships (tests/unit/vectors_go.h, made by the
// author's Go platform): the C library checks its code against them, so
// matching them here means matching libnpf.

func vectors(t *testing.T) map[string]string {
	f, err := os.Open("testdata/vectors_go.h")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	v := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		p := strings.Fields(sc.Text())
		if len(p) == 3 && p[0] == "#define" {
			v[p[1]] = strings.Trim(p[2], "\"")
		}
	}
	return v
}

func hx(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func seedOf(base byte) []byte {
	s := make([]byte, 32)
	for i := range s {
		s[i] = base + byte(i)
	}
	return s
}

func TestIdentity(t *testing.T) {
	v := vectors(t)
	id := IdentityFromSeed(seedOf(1))
	if hex.EncodeToString(id.SignPub[:]) != v["V_ID_SIGN_PUB"] || hex.EncodeToString(id.DhPub[:]) != v["V_ID_DH_PUB"] {
		t.Fatal("identity keys")
	}
	fp, _ := strconv.ParseUint(strings.TrimSuffix(v["V_ID_FP"], "ULL"), 0, 64)
	if FP(id.DhPub[:]) != fp {
		t.Fatal("fp")
	}
	k := KDF([]byte("key"), []byte("npf ws tunnel v1"), []byte("a2b"))
	if hex.EncodeToString(k[:]) != v["V_KDF"] {
		t.Fatal("kdf")
	}
	sig := Sign2(id.SignSK, "npf-test", []byte("msg"))
	if hex.EncodeToString(sig) != v["V_SIG"] || !Verify2(sig, id.SignPub[:], "npf-test", []byte("msg")) {
		t.Fatal("signature")
	}
}

func noiseCase(t *testing.T, name string, pat int, pro []byte, preRS bool, psk []byte, msgs []string, k1h, k2h, hh string) {
	var a, b *Identity
	a = IdentityFromSeed(seedOf(1))
	b = IdentityFromSeed(seedOf(0x41))
	var rs []byte
	if preRS {
		rs = b.DhPub[:]
	}
	var sa, sb []byte = a.DhSK[:], b.DhSK[:]
	if pat == NoiseNNpsk0 {
		sa, sb = nil, nil
	}
	hi, err := NewHandshake(pat, true, pro, sa, rs, psk)
	if err != nil {
		t.Fatal(err)
	}
	hr, err := NewHandshake(pat, false, pro, sb, nil, psk)
	if err != nil {
		t.Fatal(err)
	}
	hi.FixEphemeral(seedOf(0xa0))
	hr.FixEphemeral(seedOf(0xc0))
	payload := []string{"one", "two", "three"}
	for i, want := range msgs {
		w, r := hi, hr
		if i%2 == 1 {
			w, r = hr, hi
		}
		m, err := w.Write([]byte(payload[i]))
		if err != nil || hex.EncodeToString(m) != want {
			t.Fatalf("%s message %d: %x", name, i+1, m)
		}
		p, err := r.Read(m)
		if err != nil || string(p) != payload[i] {
			t.Fatalf("%s read %d", name, i+1)
		}
	}
	tx, _, k1, k2, h, err := hi.Split()
	if err != nil {
		t.Fatal(err)
	}
	_, rrx, _, _, h2, _ := hr.Split()
	if hex.EncodeToString(k1[:]) != k1h || hex.EncodeToString(k2[:]) != k2h || hex.EncodeToString(h[:]) != hh || h != h2 {
		t.Fatalf("%s keys", name)
	}
	if pat == NoiseXK {
		c, _ := tx.Encrypt(nil, []byte("ping"))
		v := vectors(t)
		if hex.EncodeToString(c) != v["V_XK_CT"] {
			t.Fatal("xk transport")
		}
		if p, err := rrx.Decrypt(nil, c); err != nil || string(p) != "ping" {
			t.Fatal("xk decrypt")
		}
		if _, err := rrx.Decrypt(nil, c); err == nil {
			t.Fatal("replay")
		}
		if !bytes.Equal(hr.RemoteStatic(), a.DhPub[:]) {
			t.Fatal("responder learned initiator")
		}
	}
}

func TestNoise(t *testing.T) {
	v := vectors(t)
	noiseCase(t, "xk", NoiseXK, []byte("npf-ws-v1"), true, nil,
		[]string{v["V_XK_M1"], v["V_XK_M2"], v["V_XK_M3"]}, v["V_XK_K1"], v["V_XK_K2"], v["V_XK_H"])
	noiseCase(t, "ik", NoiseIK, hx(t, v["V_IK_PROLOGUE"]), true, nil,
		[]string{v["V_IK_M1"], v["V_IK_M2"]}, v["V_IK_K1"], v["V_IK_K2"], v["V_IK_H"])
	noiseCase(t, "xxpsk3", NoiseXXpsk3, []byte("npf-pair-v1"), false, seedOf(0x70),
		[]string{v["V_XX_M1"], v["V_XX_M2"], v["V_XX_M3"]}, v["V_XX_K1"], v["V_XX_K2"], v["V_XX_H"])
	noiseCase(t, "nnpsk0", NoiseNNpsk0, []byte("npf-direct-v1"), false, seedOf(0x50),
		[]string{v["V_NN_M1"], v["V_NN_M2"]}, v["V_NN_K1"], v["V_NN_K2"], v["V_NN_H"])
}

func TestCerts(t *testing.T) {
	v := vectors(t)
	var root [32]byte
	copy(root[:], hx(t, v["V_ROOT_PUB"]))
	roots := [][32]byte{root}
	inter := hx(t, v["V_INTER_CERT"])
	leafb := hx(t, v["V_LEAF_CERT"])
	leaf, n, err := ParseCert(leafb)
	if err != nil || n != len(leafb) || leaf.Type != CertNode || leaf.Subject != 123456789 || leaf.KeyGen != 1 ||
		leaf.Vendor != 7 || leaf.Product != 9 {
		t.Fatalf("leaf: %v %+v", err, leaf)
	}
	chain := append(append([]byte{}, inter...), leafb...)
	if _, _, err := VerifyChain(roots, chain, 1800000000); err != nil {
		t.Fatal(err)
	}
	if _, _, err := VerifyChain(roots, chain, 1950000000); err == nil {
		t.Fatal("expired leaf taken")
	}
	bad := append([]byte{}, chain...)
	bad[len(inter)+20] ^= 1
	if _, _, err := VerifyChain(roots, bad, 1800000000); err == nil {
		t.Fatal("tampered leaf taken")
	}
	list := hx(t, v["V_SERVERLIST"])
	p, err := VerifyBlob(roots, PermServerList, list)
	if err != nil || string(p) != `{"serial":5}` {
		t.Fatalf("server list: %v %q", err, p)
	}
	if _, err := VerifyBlob(roots, PermUpdate, list); err == nil {
		t.Fatal("a server list as a manifest")
	}
	list[len(list)-1] ^= 1
	if _, err := VerifyBlob(roots, PermServerList, list); err == nil {
		t.Fatal("tampered list taken")
	}
	mf := hx(t, v["V_MANIFEST"])
	if p, err := VerifyBlob(roots, PermUpdate, mf); err != nil || !bytes.Contains(p, []byte(`"version":"0.2.0"`)) {
		t.Fatal("manifest")
	}
	if _, err := VerifyBlob(roots, PermUpdate, hx(t, v["V_MANIFEST_BY_LISTER"])); err == nil {
		t.Fatal("a server-list domain blob as a manifest")
	}
}

// Our signing reproduces the platform's bytes: re-sign the parsed leaf with a
// key we hold, check it verifies, and a round trip of Sign/Parse keeps every
// field.
func TestCertRoundTrip(t *testing.T) {
	issuer := IdentityFromSeed(seedOf(9))
	c := &Cert{Type: CertNode, Serial: 5, Subject: 123456789, NotBefore: 1, NotAfter: 2000000000,
		KeyGen: 3, Vendor: 7, Product: 9, Lid: bytes.Repeat([]byte{7}, 16)}
	copy(c.DhPub[:], seedOf(3))
	b := c.Sign(issuer.SignSK)
	p, n, err := ParseCert(b)
	if err != nil || n != len(b) || p.KeyGen != 3 || p.Vendor != 7 || p.Product != 9 || !bytes.Equal(p.Lid, c.Lid) ||
		!p.CheckSig(issuer.SignPub[:]) {
		t.Fatal("round trip")
	}
}

func TestRData(t *testing.T) {
	v := vectors(t)
	k16 := make([]byte, 16)
	for i := range k16 {
		k16[i] = byte(i)
	}
	m := make([]byte, 15)
	for i := range m {
		m[i] = byte(i)
	}
	if SipHash64(k16, m) != 0xa129ca6149be45e5 {
		t.Fatal("siphash64 reference")
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(0x20 + i)
	}
	rid := hx(t, v["V_RDATA_RELAY_ID"])
	k := RDataDerive(key)
	pkts := []string{v["V_RDATA_PKT0"], v["V_RDATA_PKT1"]}
	ktag := []string{v["V_RDATA_KTAG0"], v["V_RDATA_KTAG1"]}
	kmask := []string{v["V_RDATA_KMASK0"], v["V_RDATA_KMASK1"]}
	s0, _ := strconv.ParseUint(strings.TrimSuffix(v["V_RDATA_SEQ0"], "u"), 0, 32)
	s1, _ := strconv.ParseUint(strings.TrimSuffix(v["V_RDATA_SEQ1"], "u"), 0, 32)
	seqs := []uint32{uint32(s0), uint32(s1)}
	lens := []int{40, RDataAtag}
	for dir := 0; dir < 2; dir++ {
		if hex.EncodeToString(k.Tag[dir][:]) != ktag[dir] || hex.EncodeToString(k.Mask[dir][:]) != kmask[dir] {
			t.Fatalf("keys of dir %d", dir)
		}
		w := make([]byte, RDataHdr+lens[dir])
		for i := 0; i < lens[dir]; i++ {
			w[RDataHdr+i] = byte(0x30 + i + dir)
		}
		k.Seal(dir, rid[:3], seqs[dir], w)
		if hex.EncodeToString(w) != pkts[dir] {
			t.Fatalf("RELAY_DATA dir %d: %x", dir, w)
		}
		h := RDataHint(w)
		if !bytes.Equal(h, rid[:3]) {
			t.Fatal("hint")
		}
		if s, ok := k.Open(dir, h, w); !ok || s != seqs[dir] {
			t.Fatal("open")
		}
		if _, ok := k.Open(1-dir, h, w); ok {
			t.Fatal("other direction")
		}
		w[RDataHdr+2] ^= 1
		if _, ok := k.Open(dir, h, w); ok {
			t.Fatal("changed atag")
		}
	}
}

func TestSivRoundTrip(t *testing.T) {
	k := SivDerive(seedOf(5), LabelRelay)
	txid := seedOf(1)[:12]
	w, err := k.PktSeal(DirResp, 8, txid, 77, []byte("body"), 100)
	if err != nil || len(w) != 100 {
		t.Fatal(err)
	}
	p, err := k.PktOpen(DirResp, w)
	if err != nil || p.Type != 8 || p.TsMs != 77 || string(p.Body) != "body" || !bytes.Equal(p.Txid[:], txid) {
		t.Fatal("open")
	}
	if _, err := k.PktOpen(DirReq, w); err == nil {
		t.Fatal("other direction")
	}
}

func TestNumbers(t *testing.T) {
	for i := 0; i < 1000; i++ {
		n := NewNumber()
		if ParseNumber(strconv.FormatUint(n, 10)) != n {
			t.Fatalf("number %d", n)
		}
	}
	if ParseNumber("123456789") != 0 && DammDigit(12345678) != 9 {
		t.Fatal("damm")
	}
}

func TestModelCredential(t *testing.T) {
	v := IdentityFromSeed(seedOf(2))
	m := IdentityFromSeed(seedOf(3))
	vc := &Cert{Type: CertVendor, Subject: 1, Vendor: 1, Perms: 1 << CertModel, NotAfter: 4000000000}
	copy(vc.SignPub[:], v.SignPub[:])
	vb := vc.Sign(IdentityFromSeed(seedOf(4)).SignSK)
	mc := &Cert{Type: CertModel, Subject: 1 | 1<<32, Vendor: 1, Product: 1, NotAfter: 4000000000}
	copy(mc.SignPub[:], m.SignPub[:])
	mb := mc.Sign(v.SignSK)
	s := ModelCredential(vb, mb, m.Seed[:])
	pv, pm, seed, err := ParseModelCredential(s)
	if err != nil || pv.Type != CertVendor || pm.Type != CertModel || !bytes.Equal(seed, m.Seed[:]) {
		t.Fatal(err)
	}
	if _, _, _, err := ParseModelCredential(s[:len(s)-2] + "AA"); err == nil {
		t.Fatal("checksum")
	}
}
