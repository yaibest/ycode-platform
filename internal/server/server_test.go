package server

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"ycode-platform/internal/npf"
)

// A platform on 127.0.0.1 and a client speaking libnpf's side of the
// protocol (the Noise XK initiator, the envelopes, enrol's signatures), for
// what the e2e test with the real libnpf does not reach: the refusals.

type testPlat struct {
	t    *testing.T
	s    *Server
	k    *Keys
	dir  string
	addr string
	udp  *net.UDPAddr
}

func newPlat(t *testing.T, mod func(*Config)) *testPlat {
	dir := t.TempDir()
	k, err := GenerateKeys("test", "ws://127.0.0.1:1/sig", "ws://127.0.0.1:1/relay", []string{"127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	k.SignList()
	if err := k.Save(dir); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Data: dir, Listen: "127.0.0.1:0", NoTLS: true, UDPListen: []string{"127.0.0.1:0"},
		ShareNeedsOwner: true, Log: log.New(io.Discard, "", 0)}
	if testing.Verbose() {
		cfg.Log = log.Default()
	}
	if mod != nil {
		mod(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	p := &testPlat{t: t, s: s, k: s.keys, dir: dir, addr: s.Addr().String()}
	p.udp = s.relay.socks[0].local
	return p
}

type tclient struct {
	t    *testing.T
	ws   *websocket.Conn
	tx   *npf.CipherState
	rx   *npf.CipherState
	hash [64]byte
	id   *npf.Identity
	seq  int
}

func (p *testPlat) dial(id *npf.Identity) *tclient {
	return dialSig(p.t, websocket.DefaultDialer, "ws://"+p.addr+"/sig", p.k.ServerPub(), id)
}

// dialSig: a connection to the platform at url whose Noise key is sp
func dialSig(t *testing.T, d *websocket.Dialer, url string, sp [32]byte, id *npf.Identity) *tclient {
	t.Helper()
	ws, _, err := d.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	hs, _ := npf.NewHandshake(npf.NoiseXK, true, []byte("npf-ws-v1"), id.DhSK[:], sp[:], nil)
	m1, _ := hs.Write(nil)
	ws.WriteMessage(websocket.BinaryMessage, m1)
	_, m2, err := ws.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hs.Read(m2); err != nil {
		t.Fatal("server authentication", err)
	}
	m3, _ := hs.Write(nil)
	ws.WriteMessage(websocket.BinaryMessage, m3)
	tx, rx, _, _, h, _ := hs.Split()
	return &tclient{t: t, ws: ws, tx: tx, rx: rx, hash: h, id: id}
}

func (c *tclient) req(typ string, data any) string { return c.reqApp(typ, data, false) }

// reqApp: a request, an application's (npf_request: "app": true) when app
func (c *tclient) reqApp(typ string, data any, app bool) string {
	c.seq++
	id := "r" + strconv.Itoa(c.seq)
	d, _ := json.Marshal(data)
	b, _ := json.Marshal(Msg{V: 1, Type: typ, ID: id, App: app, Data: d})
	ct, _ := c.tx.Encrypt(nil, b)
	c.ws.WriteMessage(websocket.BinaryMessage, ct)
	return id
}

// next message (nil: the connection closed or nothing in 3 s)
func (c *tclient) next() *Msg {
	c.ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, b, err := c.ws.ReadMessage()
	if err != nil {
		return nil
	}
	p, err := c.rx.Decrypt(nil, b)
	if err != nil {
		c.t.Fatal("decrypt")
	}
	var m Msg
	json.Unmarshal(p, &m)
	return &m
}

// the reply to id, skipping events (kept in evs)
func (c *tclient) reply(id string, evs *[]*Msg) *Msg {
	for {
		m := c.next()
		if m == nil || m.ReplyTo == id {
			return m
		}
		if evs != nil {
			*evs = append(*evs, m)
		}
	}
}

type enrollOpts struct {
	serial string
	hw     []string // item kinds; each item's hash from its kind
	badSig bool
	model  string // "" ycode
}

func (p *testPlat) enroll(c *tclient, o enrollOpts) *Msg {
	if o.model == "" {
		o.model = "ycode"
	}
	cred, _ := p.k.ModelCred(o.model)
	return c.enroll(cred, o)
}

// enroll with a model's credential (o.model its name)
func (c *tclient) enroll(cred string, o enrollOpts) *Msg {
	vc, mc, seed, err := npf.ParseModelCredential(cred)
	if err != nil {
		c.t.Fatal(err)
	}
	mid := npf.IdentityFromSeed(seed)
	var kinds []string
	var hashes [][]byte
	var hw []obj
	for _, k := range o.hw {
		h := npf.KDF(seed, []byte("npf hwfp v2"), []byte(k+"\x00value-"+k))
		kinds = append(kinds, k)
		hashes = append(hashes, h[:16])
		hw = append(hw, obj{"k": k, "h": npf.B64(h[:16])})
	}
	fp := npf.HwFP(kinds, hashes)
	t := append([]byte{}, c.hash[:]...)
	t = append(t, byte(len(o.serial)))
	t = append(t, o.serial...)
	t = append(t, fp[:]...)
	t = append(t, c.id.SignPub[:]...)
	sv := npf.Sign2(mid.SignSK, "npf-enroll-v1", t)
	sd := npf.Sign2(c.id.SignSK, "npf-enroll-v1", t)
	if o.badSig {
		sd[3] ^= 1
	}
	chain := append(append([]byte{}, vc.Raw...), mc.Raw...)
	id := c.req("enroll", obj{"model_chain": npf.B64(chain), "serial": o.serial, "hw": hw,
		"sign_pub": npf.B64(c.id.SignPub[:]), "sig_v": npf.B64(sv), "sig_d": npf.B64(sd), "model": o.model})
	return c.reply(id, nil)
}

func (p *testPlat) login(c *tclient, number string, extra obj) (*Msg, []*Msg) {
	return c.login(number, extra)
}

func (c *tclient) login(number string, extra obj) (*Msg, []*Msg) {
	d := obj{"role": "node", "number": number, "app": obj{"name": "ycode", "ver": "1"}, "sl_serial": 0}
	for k, v := range extra {
		d[k] = v
	}
	var evs []*Msg
	r := c.reply(c.req("login", d), &evs)
	return r, evs
}

func dataOf(m *Msg) map[string]any {
	var d map[string]any
	json.Unmarshal(m.Data, &d)
	return d
}

func TestEnrollAndLogin(t *testing.T) {
	p := newPlat(t, nil)
	id := npf.NewIdentity()
	c := p.dial(id)
	r := p.enroll(c, enrollOpts{serial: "hw-1", hw: []string{"board", "disk", "mac"}})
	if r == nil || r.Status != "ok" {
		t.Fatalf("enroll: %+v", r)
	}
	d := dataOf(r)
	num := d["number"].(string)
	if npf.ParseNumber(num) == 0 {
		t.Fatal("not a device number", num)
	}
	chain, _ := npf.UnB64(d["cert"].(string))
	root := p.k.RootPub()
	_, leaf, err := npf.VerifyChain([][32]byte{root}, chain, time.Now().Unix())
	if err != nil || leaf.Type != npf.CertNode || leaf.DhPub != id.DhPub || leaf.KeyGen != 1 {
		t.Fatal("node certificate", err)
	}
	// login on the same connection: the welcome, with the server list (our serial 0)
	w, _ := p.login(c, num, nil)
	wd := dataOf(w)
	if w.Status != "ok" || wd["server_list"] == nil || wd["acct"].(float64) != 2 || wd["client_id"] != strconv.FormatUint(npf.FP(id.DhPub[:]), 10) {
		t.Fatalf("welcome: %s", w.Data)
	}
	blob, _ := npf.UnB64(wd["server_list"].(string))
	if _, err := npf.VerifyBlob([][32]byte{root}, npf.PermServerList, blob); err != nil {
		t.Fatal("server list", err)
	}
	// the same key enrolling again: the same number
	c2 := p.dial(id)
	if r := p.enroll(c2, enrollOpts{serial: "hw-1", hw: []string{"board", "disk", "mac"}}); dataOf(r)["number"] != num {
		t.Fatal("the same key, another number")
	}
	// a second login of the number: the first is replaced
	w2, _ := p.login(c2, num, obj{"sl_serial": p.k.ListSerial})
	if w2.Status != "ok" || dataOf(w2)["server_list"] != nil {
		t.Fatal("second login, or a list not newer sent")
	}
	if m := c.next(); m == nil || m.Type != "replaced" {
		t.Fatalf("replaced: %+v", m)
	}
	if m := c.next(); m != nil {
		t.Fatal("not closed after replaced")
	}
	// another key, the same serial and hardware while the number is online: a clone
	c3 := p.dial(npf.NewIdentity())
	if r := p.enroll(c3, enrollOpts{serial: "hw-1", hw: []string{"board", "disk", "mac"}}); r.Error != "forbidden" || r.Message != "clone" {
		t.Fatalf("clone: %+v", r)
	}
	c2.ws.Close()
	time.Sleep(200 * time.Millisecond)
	// offline less than 5 minutes: wait
	c4 := p.dial(npf.NewIdentity())
	if r := p.enroll(c4, enrollOpts{serial: "hw-1", hw: []string{"board", "disk", "x"}}); r.Error != "rate_limited" || r.Message != "wait" {
		t.Fatalf("wait: %+v", r)
	}
	// offline long enough, most items the same: the number to the new key, key_gen 2
	p.s.store.Do(func(st *State) bool { st.Nodes[num].LastSeen -= 600; return true })
	nid := npf.NewIdentity()
	c5 := p.dial(nid)
	r5 := p.enroll(c5, enrollOpts{serial: "hw-1", hw: []string{"board", "disk", "y"}})
	if r5.Status != "ok" || dataOf(r5)["number"] != num || dataOf(r5)["key_gen"].(float64) != 2 {
		t.Fatalf("moved: %+v %s", r5, r5.Data)
	}
	// the old key logs in no more
	c6 := p.dial(id)
	if w, _ := p.login(c6, num, nil); w.Status != "error" || w.Error != "unauthenticated" {
		t.Fatalf("old key: %+v", w)
	}
	// most items different: conflict
	p.s.store.Do(func(st *State) bool { st.Nodes[num].LastSeen -= 600; return true })
	c7 := p.dial(npf.NewIdentity())
	if r := p.enroll(c7, enrollOpts{serial: "hw-1", hw: []string{"a", "b", "c"}}); r.Error != "conflict" {
		t.Fatalf("conflict: %+v", r)
	}
	// a bad device signature
	c8 := p.dial(npf.NewIdentity())
	if r := p.enroll(c8, enrollOpts{serial: "hw-2", hw: []string{"board"}, badSig: true}); r.Error != "unauthenticated" || r.Message != "bad_sig" {
		t.Fatalf("bad_sig: %+v", r)
	}
}

func TestHostDigest(t *testing.T) {
	p := newPlat(t, nil)
	id := npf.NewIdentity()
	c := p.dial(id)
	num := dataOf(p.enroll(c, enrollOpts{serial: "s", hw: []string{"m"}}))["number"].(string)
	host := json.RawMessage(`{"os":"linux","arch":"x86_64","hostname":"box"}`)
	dg := npf.KDF(nil, host)
	// a digest the platform does not have: host_required, the connection stays
	w, _ := p.login(c, num, obj{"host_digest": npf.B64(dg[:12])})
	if w.Error != "host_required" {
		t.Fatalf("host_required: %+v", w)
	}
	w, _ = p.login(c, num, obj{"host": host})
	if w.Status != "ok" {
		t.Fatalf("login with host: %+v", w)
	}
	c2 := p.dial(id)
	if w, _ := p.login(c2, num, obj{"host_digest": npf.B64(dg[:12])}); w.Status != "ok" {
		t.Fatalf("login with the digest: %+v", w)
	}
}

func TestRedirectAndShare(t *testing.T) {
	p := newPlat(t, func(c *Config) { c.Redirect = 23 })
	c := p.dial(npf.NewIdentity())
	num := dataOf(p.enroll(c, enrollOpts{serial: "s", hw: []string{"m"}}))["number"].(string)
	_, _ = p.login(c, num, nil)
	m := c.next()
	if m == nil || m.Type != "redirect" || dataOf(m)["server_id"].(float64) != 23 {
		t.Fatalf("redirect: %+v", m)
	}
	// no owner: no share code (ycode's policy)
	if r := c.reply(c.req("share_new", obj{"ttl_s": 60, "uses": 1}), nil); r.Error != "no_owner" {
		t.Fatalf("share_new without an owner: %+v", r)
	}
	// a call to a number nobody has: unavailable
	cl := p.dial(npf.NewIdentity())
	cl.reply(cl.req("login", obj{"role": "client"}), nil)
	cid := make([]byte, 16)
	if r := cl.reply(cl.req("call", obj{"call_id": npf.B64(cid), "callee": "123456789", "auth": "ik", "hs": npf.B64([]byte{1})}), nil); r.Error != "unavailable" {
		t.Fatalf("call: %+v", r)
	}
	// an unknown locator
	if r := cl.reply(cl.req("share_resolve", obj{"locator": "ABCD"}), nil); r.Error != "not_found" {
		t.Fatalf("resolve: %+v", r)
	}
}

// the UDP relay's binding: a zero cookie gets a challenge, its echo binds;
// a replayed kseq is dropped
func TestUDPBind(t *testing.T) {
	p := newPlat(t, nil)
	r := p.s.relay
	a := r.newAlloc("udp", func(a *Alloc) { a.accepted = true })
	b := r.newAlloc("udp", func(a *Alloc) { a.accepted = true })
	r.pair(a, b)
	conn, err := net.DialUDP("udp4", nil, p.udp)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	kseq := uint64(time.Now().UnixMilli()) << 10
	send := func(cookie []byte, k uint64) {
		body := make([]byte, 21)
		copy(body, cookie)
		npf.PutLE64(body[8:], k)
		txid := make([]byte, 12)
		npf.Random(txid)
		w, _ := a.siv.PktSeal(npf.DirReq, pktRelayBind, txid, uint32(time.Now().UnixMilli()), body, 120)
		conn.Write(append(append([]byte{}, a.id[:4]...), w...))
	}
	recv := func() *npf.Pkt {
		buf := make([]byte, 2048)
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := conn.Read(buf)
		if err != nil {
			return nil
		}
		pk, err := a.siv.PktOpen(npf.DirResp, buf[:n])
		if err != nil {
			t.Fatal("ack does not open")
		}
		return pk
	}
	send(make([]byte, 8), kseq+1)
	ack := recv()
	if ack == nil || ack.Type != pktRelayBindAck || ack.Body[15] != 0 {
		t.Fatal("no challenge")
	}
	cookie := ack.Body[16:24]
	send(cookie, kseq+1) // the same kseq again: dropped
	if recv() != nil {
		t.Fatal("a replayed kseq answered")
	}
	send(cookie, kseq+2)
	ack = recv()
	if ack == nil || ack.Body[15] != 1 {
		t.Fatal("not bound")
	}
	// data to b (not bound): queued; b's side gets it once bound. Here: a's
	// datagram counted, b's queue holds it
	dg := make([]byte, 40)
	w := make([]byte, npf.RDataHdr+len(dg))
	copy(w[npf.RDataHdr:], dg)
	a.rd.Seal(npf.DirReq, a.id[:3], 0, w)
	conn.Write(w)
	time.Sleep(100 * time.Millisecond)
	r.mu.Lock()
	q := b.queueBytes
	r.mu.Unlock()
	if q != 40 {
		t.Fatal("not queued for the unbound side", q)
	}
	conn.Write(w) // a replay: not forwarded again
	time.Sleep(100 * time.Millisecond)
	r.mu.Lock()
	q = b.queueBytes
	r.mu.Unlock()
	if q != 40 {
		t.Fatal("a replayed RELAY_DATA forwarded")
	}
}

func TestReplayWindow(t *testing.T) {
	a := &Alloc{}
	for _, c := range []struct {
		seq uint32
		ok  bool
	}{{10, true}, {10, false}, {9, true}, {12, true}, {11, true}, {9, false}, {100, true}, {36, false}, {37, true}, {0xffffffff, false}} {
		if a.fresh(c.seq) != c.ok {
			t.Fatalf("seq %d", c.seq)
		}
	}
}

func TestPasswordHash(t *testing.T) {
	h := hashPassword("correct horse")
	if !checkPassword(h, "correct horse") || checkPassword(h, "wrong") {
		t.Fatal("password")
	}
}

// enrolments per hardware fingerprint: 5 at once, then rate_limited
func TestEnrollRate(t *testing.T) {
	p := newPlat(t, nil)
	for i := 0; i < 6; i++ {
		c := p.dial(npf.NewIdentity())
		r := p.enroll(c, enrollOpts{serial: "serial-" + strconv.Itoa(i), hw: []string{"board"}})
		if (i < 5) != (r.Status == "ok") || (i == 5 && (r.Error != "rate_limited" || r.Message != "rate")) {
			t.Fatalf("enrolment %d: %+v", i, r)
		}
	}
}

// behind a trusted proxy the client is the address its X-Forwarded-For names (from the right), else X-Real-IP;
// from anyone else the headers are not believed
func TestRemoteIPTrustProxy(t *testing.T) {
	tp, err := parseTrustProxy("127.0.0.1, 172.16.0.0/12")
	if err != nil {
		t.Fatal(err)
	}
	old := trustProxy
	trustProxy = tp
	defer func() { trustProxy = old }()
	req := func(remote string, h map[string]string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		for k, v := range h {
			r.Header.Set(k, v)
		}
		return r
	}
	cases := []struct {
		remote string
		h      map[string]string
		want   string
	}{
		{"127.0.0.1:5000", map[string]string{"X-Forwarded-For": "203.0.113.7"}, "203.0.113.7"},
		{"127.0.0.1:5000", map[string]string{"X-Forwarded-For": "6.6.6.6, 203.0.113.7, 172.17.0.1"}, "203.0.113.7"}, // (the client's own claim on the left)
		{"127.0.0.1:5000", map[string]string{"X-Real-IP": "198.51.100.2"}, "198.51.100.2"},
		{"127.0.0.1:5000", nil, "127.0.0.1"},
		{"203.0.113.9:5000", map[string]string{"X-Forwarded-For": "1.2.3.4"}, "203.0.113.9"}, // (not a proxy of ours)
		{"172.18.0.1:5000", map[string]string{"X-Forwarded-For": "2001:db8::1"}, "2001:db8::1"},
	}
	for _, c := range cases {
		if got := remoteIP(req(c.remote, c.h)); got != c.want {
			t.Errorf("%s %v: %s, want %s", c.remote, c.h, got, c.want)
		}
	}
	if _, err := parseTrustProxy("nonsense"); err == nil {
		t.Error("nonsense accepted")
	}
	trustProxy = nil
	if got := remoteIP(req("127.0.0.1:5000", map[string]string{"X-Forwarded-For": "203.0.113.7"})); got != "127.0.0.1" {
		t.Errorf("no proxy trusted: %s", got)
	}
}

// --behind-proxy: this machine's own addresses are proxies too (a WAF in host networking connects to Docker's
// bridge address from the public IP, which --trust-proxy did not name: every client was the server)
func TestBehindProxyOwnAddrs(t *testing.T) {
	old := trustProxy
	defer func() { trustProxy = old }()
	newPlat(t, func(c *Config) { c.BehindProxy = true })
	own := []string{"127.0.0.1"}
	if as, err := net.InterfaceAddrs(); err == nil {
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() {
				own = append(own, n.IP.String())
			}
		}
	}
	for _, ip := range own {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = net.JoinHostPort(ip, "5000")
		r.Header.Set("X-Forwarded-For", "203.0.113.7")
		if got := remoteIP(r); got != "203.0.113.7" {
			t.Errorf("from this machine's %s: %s", ip, got)
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "192.0.2.200:5000" // (TEST-NET-1: not this machine's)
	r.Header.Set("X-Forwarded-For", "203.0.113.7")
	if got := remoteIP(r); got != "192.0.2.200" {
		t.Errorf("another machine believed: %s", got)
	}
	newPlat(t, nil) // without it: only --trust-proxy's
	r = httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", "203.0.113.7")
	if got := remoteIP(r); got != "127.0.0.1" {
		t.Errorf("not behind a proxy, loopback believed: %s", got)
	}
}
