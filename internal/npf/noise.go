package npf

import (
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"math"
)

// The Noise handshakes of libnpf (src/crypto/noise.c, Noise rev 34):
// 25519, ChaChaPoly, BLAKE2b. The platform answers XK (the signaling's);
// the others are here for the cross-language vectors.

const (
	NoiseXK = iota
	NoiseIK
	NoiseXXpsk3
	NoiseNNpsk0
)

const (
	tE = iota + 1
	tS
	tEE
	tES
	tSE
	tSS
	tPSK
)

type pattern struct {
	name  string
	preRS bool
	msgs  [][]int
	psk   bool
}

var patterns = []pattern{
	NoiseXK:     {"Noise_XK_25519_ChaChaPoly_BLAKE2b", true, [][]int{{tE, tES}, {tE, tEE}, {tS, tSE}}, false},
	NoiseIK:     {"Noise_IK_25519_ChaChaPoly_BLAKE2b", true, [][]int{{tE, tES, tS, tSS}, {tE, tEE, tSE}}, false},
	NoiseXXpsk3: {"Noise_XXpsk3_25519_ChaChaPoly_BLAKE2b", false, [][]int{{tE}, {tE, tEE, tS, tES}, {tS, tSE, tPSK}}, true},
	NoiseNNpsk0: {"Noise_NNpsk0_25519_ChaChaPoly_BLAKE2b", false, [][]int{{tPSK, tE}, {tE, tEE}}, true},
}

// CipherState is one direction's transport key.
type CipherState struct {
	K      [32]byte
	N      uint64
	HasKey bool
}

func nonce(n uint64) []byte {
	var b [12]byte
	binary.LittleEndian.PutUint64(b[4:], n)
	return b[:]
}

func (c *CipherState) Encrypt(ad, in []byte) ([]byte, error) {
	if c.N == math.MaxUint64 {
		return nil, errors.New("nonce exhausted")
	}
	out := AEADSeal(c.K[:], nonce(c.N), ad, in)
	c.N++
	return out, nil
}

func (c *CipherState) Decrypt(ad, in []byte) ([]byte, error) {
	if c.N == math.MaxUint64 || len(in) < 16 {
		return nil, errors.New("bad message")
	}
	out, err := AEADOpen(c.K[:], nonce(c.N), ad, in)
	if err != nil {
		return nil, err
	}
	c.N++
	return out, nil
}

// Handshake is one side's handshake state.
type Handshake struct {
	pat       *pattern
	initiator bool
	step      int
	done      bool
	h, ck     [64]byte
	cs        CipherState
	sSK, sPub [32]byte
	eSK, ePub [32]byte
	rs, re    [32]byte
	hasRS     bool
	psk       [32]byte
	hasPSK    bool
	fixedE    bool
}

// NewHandshake: sSK this side's static key (nil only for NN), rs the
// responder's static key known beforehand (initiator of XK and IK).
func NewHandshake(pat int, initiator bool, prologue []byte, sSK []byte, rs []byte, psk []byte) (*Handshake, error) {
	if pat < 0 || pat >= len(patterns) {
		return nil, errors.New("pattern")
	}
	p := &patterns[pat]
	hs := &Handshake{pat: p, initiator: initiator}
	copy(hs.h[:], p.name)
	hs.ck = hs.h
	hs.mixHash(prologue)
	if (sSK == nil && pat != NoiseNNpsk0) || (p.preRS && initiator && rs == nil) {
		return nil, errors.New("keys")
	}
	if sSK != nil {
		copy(hs.sSK[:], sSK)
		hs.sPub = X25519Pub(hs.sSK[:])
	}
	if rs != nil {
		copy(hs.rs[:], rs)
		hs.hasRS = true
	}
	if psk != nil {
		copy(hs.psk[:], psk)
		hs.hasPSK = true
	}
	if p.preRS {
		if initiator {
			hs.mixHash(hs.rs[:])
		} else {
			hs.mixHash(hs.sPub[:])
		}
	}
	return hs, nil
}

// FixEphemeral: tests (the vectors' fixed ephemerals).
func (hs *Handshake) FixEphemeral(e []byte) {
	copy(hs.eSK[:], e)
	hs.fixedE = true
}

func (hs *Handshake) mixHash(d []byte) {
	hs.h = Hash2(hs.h[:], d)
}

func hkdf(ck []byte, ikm []byte, n int) (o1, o2, o3 [64]byte) {
	temp := HMACBlake2b(ck, ikm)
	o1 = HMACBlake2b(temp[:], []byte{1})
	b := append(append([]byte{}, o1[:]...), 2)
	o2 = HMACBlake2b(temp[:], b)
	if n == 3 {
		b = append(append([]byte{}, o2[:]...), 3)
		o3 = HMACBlake2b(temp[:], b)
	}
	return
}

func (hs *Handshake) mixKey(ikm []byte, withHash bool) {
	if withHash {
		ck, th, k := hkdf(hs.ck[:], ikm, 3)
		hs.mixHash(th[:])
		hs.ck = ck
		copy(hs.cs.K[:], k[:32])
	} else {
		ck, k, _ := hkdf(hs.ck[:], ikm, 2)
		hs.ck = ck
		copy(hs.cs.K[:], k[:32])
	}
	hs.cs.N = 0
	hs.cs.HasKey = true
}

func (hs *Handshake) encHash(in []byte) ([]byte, error) {
	if !hs.cs.HasKey {
		out := append([]byte{}, in...)
		hs.mixHash(out)
		return out, nil
	}
	out, err := hs.cs.Encrypt(hs.h[:], in)
	if err != nil {
		return nil, err
	}
	hs.mixHash(out)
	return out, nil
}

func (hs *Handshake) decHash(in []byte) ([]byte, error) {
	if !hs.cs.HasKey {
		hs.mixHash(in)
		return append([]byte{}, in...), nil
	}
	h := hs.h
	hs.mixHash(in)
	return hs.cs.Decrypt(h[:], in)
}

func (hs *Handshake) myTurn() bool {
	return !hs.done && ((hs.step%2 == 0) == hs.initiator)
}

func (hs *Handshake) mixE(pub []byte) {
	hs.mixHash(pub)
	if hs.pat.psk {
		hs.mixKey(pub, false)
	}
}

func (hs *Handshake) token(t int) error {
	var sk, pk []byte
	ini := hs.initiator
	switch t {
	case tPSK:
		if !hs.hasPSK {
			return errors.New("no psk")
		}
		hs.mixKey(hs.psk[:], true)
		return nil
	case tEE:
		sk, pk = hs.eSK[:], hs.re[:]
	case tES:
		if ini {
			sk, pk = hs.eSK[:], hs.rs[:]
		} else {
			sk, pk = hs.sSK[:], hs.re[:]
		}
	case tSE:
		if ini {
			sk, pk = hs.sSK[:], hs.re[:]
		} else {
			sk, pk = hs.eSK[:], hs.rs[:]
		}
	case tSS:
		sk, pk = hs.sSK[:], hs.rs[:]
	default:
		return errors.New("token")
	}
	shared, err := X25519(sk, pk)
	if err != nil {
		return err
	}
	var zero [32]byte
	if subtle.ConstantTimeCompare(shared, zero[:]) == 1 {
		return errors.New("low order point")
	}
	hs.mixKey(shared, false)
	return nil
}

// Write the next handshake message with payload.
func (hs *Handshake) Write(payload []byte) ([]byte, error) {
	if !hs.myTurn() || hs.step >= len(hs.pat.msgs) {
		return nil, errors.New("not our turn")
	}
	var out []byte
	for _, t := range hs.pat.msgs[hs.step] {
		switch t {
		case tE:
			if !hs.fixedE {
				Random(hs.eSK[:])
			}
			hs.ePub = X25519Pub(hs.eSK[:])
			out = append(out, hs.ePub[:]...)
			hs.mixE(hs.ePub[:])
		case tS:
			c, err := hs.encHash(hs.sPub[:])
			if err != nil {
				return nil, err
			}
			out = append(out, c...)
		default:
			if err := hs.token(t); err != nil {
				return nil, err
			}
		}
	}
	c, err := hs.encHash(payload)
	if err != nil {
		return nil, err
	}
	out = append(out, c...)
	hs.step++
	hs.done = hs.step == len(hs.pat.msgs)
	return out, nil
}

// Read the peer's next message: its payload.
func (hs *Handshake) Read(msg []byte) ([]byte, error) {
	if hs.done || hs.myTurn() || hs.step >= len(hs.pat.msgs) {
		return nil, errors.New("not their turn")
	}
	o := 0
	for _, t := range hs.pat.msgs[hs.step] {
		switch t {
		case tE:
			if o+32 > len(msg) {
				return nil, errors.New("short")
			}
			copy(hs.re[:], msg[o:o+32])
			hs.mixE(hs.re[:])
			o += 32
		case tS:
			need := 32
			if hs.cs.HasKey {
				need += 16
			}
			if o+need > len(msg) {
				return nil, errors.New("short")
			}
			p, err := hs.decHash(msg[o : o+need])
			if err != nil || len(p) != 32 {
				return nil, errors.New("static key")
			}
			copy(hs.rs[:], p)
			hs.hasRS = true
			o += need
		default:
			if err := hs.token(t); err != nil {
				return nil, err
			}
		}
	}
	rest := msg[o:]
	if hs.cs.HasKey && len(rest) < 16 {
		return nil, errors.New("short")
	}
	p, err := hs.decHash(rest)
	if err != nil {
		return nil, err
	}
	hs.step++
	hs.done = hs.step == len(hs.pat.msgs)
	return p, nil
}

func (hs *Handshake) Done() bool { return hs.done }

// RemoteStatic: the peer's static key once read.
func (hs *Handshake) RemoteStatic() []byte {
	if !hs.hasRS {
		return nil
	}
	return append([]byte{}, hs.rs[:]...)
}

// Split: the transport keys k1 (initiator to responder), k2, and the
// handshake hash. tx, rx are this side's.
func (hs *Handshake) Split() (tx, rx *CipherState, k1, k2 [32]byte, h [64]byte, err error) {
	if !hs.done {
		err = errors.New("not done")
		return
	}
	t1, t2, _ := hkdf(hs.ck[:], nil, 2)
	copy(k1[:], t1[:32])
	copy(k2[:], t2[:32])
	h = hs.h
	a := &CipherState{K: k1, HasKey: true}
	b := &CipherState{K: k2, HasKey: true}
	if hs.initiator {
		tx, rx = a, b
	} else {
		tx, rx = b, a
	}
	return
}
