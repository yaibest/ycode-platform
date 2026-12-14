package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"strconv"
	"strings"
	"sync"
	"time"

	"ycode-platform/internal/npf"
)

// The human check (ycode platform.md "注册设置"): proof of work, no third party. The platform signs a challenge
// (random salt, expiry, difficulty); the browser finds a nonce whose SHA-256 over "challenge:nonce" starts with that
// many zero bits (a second or so in a worker) and sends both. A challenge is good for 5 minutes, once.

const (
	powBits     = 18 // about 260 000 hashes on average
	powTTL      = 5 * time.Minute
	powUsedMax  = 100000 // spent challenges remembered (until they expire); past it, new ones are refused
	loginFailsN = 3      // failed web logins from an address before it needs the check
)

type powState struct {
	mu     sync.Mutex
	secret [32]byte
	used   map[string]int64    // spent challenges, by their text, until when
	fails  map[string][2]int64 // failed logins by address: count, last
}

func newPow() *powState {
	p := &powState{used: map[string]int64{}, fails: map[string][2]int64{}}
	npf.Random(p.secret[:])
	return p
}

func (p *powState) sign(body string) string {
	m := hmac.New(sha256.New, p.secret[:])
	m.Write([]byte(body))
	return npf.B64(m.Sum(nil)[:16])
}

// challenge: a new one (its text and difficulty)
func (p *powState) challenge() (string, int) {
	var salt [12]byte
	npf.Random(salt[:])
	body := npf.B64(salt[:]) + "." + strconv.FormatInt(time.Now().Add(powTTL).Unix(), 10) + "." + strconv.Itoa(powBits)
	return body + "." + p.sign(body), powBits
}

func leadingZeros(h []byte) int {
	n := 0
	for _, b := range h {
		if b == 0 {
			n += 8
			continue
		}
		for b&0x80 == 0 {
			n++
			b <<= 1
		}
		break
	}
	return n
}

// check: a solved challenge (spent now); false when wrong, expired or used
func (p *powState) check(ch, nonce string) bool {
	parts := strings.Split(ch, ".")
	if len(parts) != 4 || len(nonce) == 0 || len(nonce) > 20 {
		return false
	}
	body := strings.Join(parts[:3], ".")
	if !hmac.Equal([]byte(p.sign(body)), []byte(parts[3])) {
		return false
	}
	exp, _ := strconv.ParseInt(parts[1], 10, 64)
	bits, _ := strconv.Atoi(parts[2])
	now := time.Now().Unix()
	if exp < now || bits < powBits {
		return false
	}
	h := sha256.Sum256([]byte(ch + ":" + nonce))
	if leadingZeros(h[:]) < bits {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, spent := p.used[ch]; spent || len(p.used) >= powUsedMax {
		return false
	}
	p.used[ch] = exp
	return true
}

func (p *powState) failed(ip string) {
	p.mu.Lock()
	f := p.fails[ip]
	if time.Now().Unix()-f[1] > 3600 {
		f[0] = 0
	}
	p.fails[ip] = [2]int64{f[0] + 1, time.Now().Unix()}
	p.mu.Unlock()
}

func (p *powState) needed(ip string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	f := p.fails[ip]
	return f[0] >= loginFailsN && time.Now().Unix()-f[1] <= 3600
}

func (p *powState) cleared(ip string) { p.mu.Lock(); delete(p.fails, ip); p.mu.Unlock() }

// sweep: spent challenges past their time, old failures
func (p *powState) sweep() {
	now := time.Now().Unix()
	p.mu.Lock()
	for k, exp := range p.used {
		if exp < now {
			delete(p.used, k)
		}
	}
	for k, f := range p.fails {
		if now-f[1] > 3600 {
			delete(p.fails, k)
		}
	}
	p.mu.Unlock()
}
