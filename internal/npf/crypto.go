// Package npf holds libnpf's wire formats as the platform sees them: the
// key derivations, the Noise handshakes, the certificates and signed blobs,
// the SIV sealing of the UDP packets, the model credential. Every function
// here is byte for byte what libnpf 0.9.28 (src/crypto) computes; the tests
// check it against the vectors libnpf ships (tests/unit/vectors_go.h).
package npf

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"

	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/curve25519"
)

// KDF is BLAKE2b-256 of a | b, keyed with key when key is not empty
// (npf_kdf2).
func KDF(key []byte, parts ...[]byte) [32]byte {
	h, err := blake2b.New256(key)
	if err != nil {
		panic(err)
	}
	for _, p := range parts {
		h.Write(p)
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// Hash2 is BLAKE2b-512 of a | b (npf_hash2).
func Hash2(a, b []byte) [64]byte {
	h, _ := blake2b.New512(nil)
	h.Write(a)
	h.Write(b)
	var out [64]byte
	copy(out[:], h.Sum(nil))
	return out
}

// HMACBlake2b is HMAC with BLAKE2b-512 (block 128), npf_hmac_blake2b.
func HMACBlake2b(key, data []byte) [64]byte {
	var k [128]byte
	if len(key) > 128 {
		s := blake2b.Sum512(key)
		copy(k[:], s[:])
	} else {
		copy(k[:], key)
	}
	var pad [128]byte
	for i := range pad {
		pad[i] = k[i] ^ 0x36
	}
	inner := Hash2(pad[:], data)
	for i := range pad {
		pad[i] = k[i] ^ 0x5c
	}
	return Hash2(pad[:], inner[:])
}

// Identity is one seed's two keys (security.md 3.1).
type Identity struct {
	Seed    [32]byte
	SignSK  ed25519.PrivateKey
	SignPub [32]byte
	DhSK    [32]byte
	DhPub   [32]byte
}

func IdentityFromSeed(seed []byte) *Identity {
	id := &Identity{}
	copy(id.Seed[:], seed)
	s := KDF(id.Seed[:], []byte("npf sign v1"))
	id.SignSK = ed25519.NewKeyFromSeed(s[:])
	copy(id.SignPub[:], id.SignSK.Public().(ed25519.PublicKey))
	id.DhSK = KDF(id.Seed[:], []byte("npf dh v1"))
	pub, err := curve25519.X25519(id.DhSK[:], curve25519.Basepoint)
	if err != nil {
		panic(err)
	}
	copy(id.DhPub[:], pub)
	return id
}

// NewIdentity makes a random one.
func NewIdentity() *Identity {
	var s [32]byte
	Random(s[:])
	return IdentityFromSeed(s[:])
}

func Random(b []byte) {
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
}

func X25519Pub(sk []byte) [32]byte {
	pub, err := curve25519.X25519(sk, curve25519.Basepoint)
	if err != nil {
		panic(err)
	}
	var out [32]byte
	copy(out[:], pub)
	return out
}

// X25519 refuses an all-zero shared secret (npf_x25519).
func X25519(sk, pk []byte) ([]byte, error) {
	return curve25519.X25519(sk, pk)
}

func Sign2(sk ed25519.PrivateKey, domain string, msg []byte) []byte {
	b := make([]byte, 0, len(domain)+len(msg))
	b = append(b, domain...)
	b = append(b, msg...)
	return ed25519.Sign(sk, b)
}

func Verify2(sig []byte, pub []byte, domain string, msg []byte) bool {
	if len(sig) != 64 || len(pub) != 32 {
		return false
	}
	b := make([]byte, 0, len(domain)+len(msg))
	b = append(b, domain...)
	b = append(b, msg...)
	return ed25519.Verify(ed25519.PublicKey(pub), b, sig)
}

// FP is a key's fingerprint: BLAKE2b-256(dh_pub)[0..7] little-endian (npf_fp,
// client_id, issuer_key_id's low 32 bits).
func FP(dhPub []byte) uint64 {
	h := blake2b.Sum256(dhPub)
	return binary.LittleEndian.Uint64(h[:8])
}

// AEADSeal is ChaCha20-Poly1305 (IETF): ciphertext | tag.
func AEADSeal(key, nonce, ad, in []byte) []byte {
	a, err := chacha20poly1305.New(key)
	if err != nil {
		panic(err)
	}
	return a.Seal(nil, nonce, in, ad)
}

func AEADOpen(key, nonce, ad, in []byte) ([]byte, error) {
	a, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	return a.Open(nil, nonce, in, ad)
}

var b64 = base64.RawURLEncoding.Strict()

// B64 is base64url without padding (the JSON binary fields).
func B64(b []byte) string { return b64.EncodeToString(b) }

// UnB64 decodes strictly: no padding, the tail's spare bits zero.
func UnB64(s string) ([]byte, error) { return b64.DecodeString(s) }

// UnB64N decodes and checks the length.
func UnB64N(s string, n int) ([]byte, error) {
	b, err := UnB64(s)
	if err != nil {
		return nil, err
	}
	if len(b) != n {
		return nil, errors.New("bad length")
	}
	return b, nil
}

func LE16(b []byte) uint16 { return binary.LittleEndian.Uint16(b) }
func LE32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }
func LE64(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }

func PutLE16(b []byte, v uint16) { binary.LittleEndian.PutUint16(b, v) }
func PutLE32(b []byte, v uint32) { binary.LittleEndian.PutUint32(b, v) }
func PutLE64(b []byte, v uint64) { binary.LittleEndian.PutUint64(b, v) }
