package server

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"ycode-platform/internal/npf"
)

// TestLive: a computer on a platform that runs elsewhere (e2e/upgrade/run.sh: released ones, on virtual machines), with
// nothing but what a client gets: the config by the platform's address. Skipped unless YCP_LIVE says where it is.
//
//	YCP_LIVE        https://HOST[:PORT] (its certificate is not checked, as libnpf does not)
//	YCP_LIVE_HOST   the computer's name: its keys and hardware come from it (a-z, 0-9): the same name is the same computer
//	YCP_LIVE_MODEL  the model it enrols as ("" ycode)
//	YCP_LIVE_NUMBER the number it has: it only logs in; "": it enrols, and says "live: number N"
//	YCP_LIVE_LOGIN, YCP_LIVE_PASSWORD   it logs in to this account, which owns it then
//	YCP_LIVE_RELAY  another computer calls it, and bytes go both ways through the relays of the call, which must be at
//	                this address: once over the UDP relay, once over the WS relay
//
// It says "live: owner ID" for the account that owns it when it logs in.
func TestLive(t *testing.T) {
	base := strings.TrimSuffix(os.Getenv("YCP_LIVE"), "/")
	if base == "" {
		t.Skip("YCP_LIVE: no platform to test")
	}
	l := &live{t: t, ws: &websocket.Dialer{HandshakeTimeout: 10 * time.Second, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	name, model, num := os.Getenv("YCP_LIVE_HOST"), os.Getenv("YCP_LIVE_MODEL"), os.Getenv("YCP_LIVE_NUMBER")
	if model == "" {
		model = "ycode"
	}
	h := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	r, err := h.Get(base + "/.well-known/ycode-platform.json?model=" + model)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(&l.cfg); err != nil || r.StatusCode != 200 || l.cfg.Model != model {
		t.Fatalf("the config: %d %v, model %q", r.StatusCode, err, l.cfg.Model)
	}
	seed := sha256.Sum256([]byte("ycode-platform live test: " + name))
	id := npf.IdentityFromSeed(seed[:])
	c := l.dial(id)
	if num == "" {
		r := c.enroll(l.cfg.ModelCred, enrollOpts{serial: name, hw: []string{name + "b", name + "d", name + "m"}, model: model})
		if r == nil || r.Status != "ok" {
			t.Fatalf("enrol: %+v", r)
		}
		num = dataOf(r)["number"].(string)
		t.Logf("live: number %s", num)
	}
	w, _ := c.login(num, nil)
	if w == nil || w.Status != "ok" {
		t.Fatalf("login as %s: %+v", num, w)
	}
	if o, _ := dataOf(w)["owner"].(string); o != "" {
		t.Logf("live: owner %s", o)
	}
	if u := os.Getenv("YCP_LIVE_LOGIN"); u != "" {
		r := c.reply(c.reqApp("account_login", obj{"login": u, "password": os.Getenv("YCP_LIVE_PASSWORD"), "sign_pub": npf.B64(id.SignPub[:]),
			"key_sig": npf.B64(npf.Sign2(id.SignSK, "npf-client-key-v1", c.hash[:]))}, true), nil)
		if r == nil || r.Status != "ok" {
			t.Fatalf("into the account: %+v", r)
		}
	}
	if at := os.Getenv("YCP_LIVE_RELAY"); at != "" {
		l.relayed(c, num, at, true)
		l.relayed(c, num, at, false)
	}
}

type live struct {
	t   *testing.T
	ws  *websocket.Dialer
	cfg PlatformConfig
}

func (l *live) dial(id *npf.Identity) *tclient {
	b, err := npf.UnB64N(l.cfg.ServerPub, 32)
	if err != nil {
		l.t.Fatal("server_pub", err)
	}
	return dialSig(l.t, l.ws, l.cfg.ServerURL, [32]byte(b), id)
}

// relayed: a call to num (node: its connection), its relays at the address at, bytes both ways through them
func (l *live) relayed(node *tclient, num, at string, udp bool) {
	t := l.t
	cl := l.dial(npf.NewIdentity())
	defer cl.ws.Close()
	if r := cl.reply(cl.req("login", obj{"role": "client"}), nil); r == nil || r.Status != "ok" {
		t.Fatalf("the caller's login: %+v", r)
	}
	// (the called computer's network, by its report: whether its UDP works decides which relay it gets)
	nat := obj{"udp": udp, "map": "UNKNOWN", "filter": "UNKNOWN"}
	node.event("nat_report", obj{"nat": nat})
	time.Sleep(200 * time.Millisecond)
	cid := make([]byte, 16)
	npf.Random(cid)
	id := npf.B64(cid)
	rep := cl.reply(cl.req("call", obj{"call_id": id, "callee": num, "auth": "ik", "hs": npf.B64([]byte{1}), "nat": nat, "cand": []cand{}}), nil)
	if rep == nil || rep.Status != "ok" {
		t.Fatalf("call: %+v", rep)
	}
	inc := node.await("incoming", 5*time.Second, nat, []cand{})
	if inc == nil {
		t.Fatal("no incoming call")
	}
	node.answer(inc, obj{"hs": npf.B64([]byte{2}), "nat": nat, "cand": []cand{}})
	if cl.await("call_accepted", 5*time.Second, nat, []cand{}) == nil {
		t.Fatal("not accepted")
	}
	a, b := l.side(rep, at, udp), l.side(inc, at, udp)
	defer a.close()
	defer b.close()
	for i, x := range [][2]*relaySide{{a, b}, {b, a}} {
		dg := bytes.Repeat([]byte{byte(0x51 + i)}, 300)
		x[0].send(dg)
		if got := x[1].recv(); !bytes.Equal(got, dg) {
			t.Fatalf("%s relay, direction %d: %d bytes came, not the %d sent", x[0].mode, i, len(got), len(dg))
		}
	}
	cl.event("call_end", obj{"call_id": id, "reason": "ok"})
	t.Logf("live: relayed both ways by %s (%s)", a.addr, a.mode)
}

// relaySide: one side of a relayed call, libnpf's part of data-channel.md 9 and 10 (the bind, then datagrams)
type relaySide struct {
	t    *testing.T
	mode string
	addr string
	id   []byte
	siv  *npf.SivKeys
	rd   *npf.RDataKeys
	udp  net.Conn
	ws   *websocket.Conn
	kseq uint64
	seq  uint32
}

func (l *live) side(m *Msg, at string, udp bool) *relaySide {
	t := l.t
	t.Helper()
	var d struct {
		Relay struct {
			Mode string   `json:"mode"`
			ID   string   `json:"relay_id"`
			Key  string   `json:"alloc_key"`
			UDP  []string `json:"udp"`
			WS   string   `json:"ws"`
		} `json:"relay"`
	}
	json.Unmarshal(m.Data, &d)
	id, err1 := npf.UnB64N(d.Relay.ID, 8)
	key, err2 := npf.UnB64N(d.Relay.Key, 32)
	if err1 != nil || err2 != nil || d.Relay.Mode != map[bool]string{true: "udp", false: "ws"}[udp] {
		t.Fatalf("the relay given: %s", m.Data)
	}
	s := &relaySide{t: t, mode: d.Relay.Mode, id: id, siv: npf.SivDerive(key, npf.LabelRelay), rd: npf.RDataDerive(key), kseq: uint64(nowMs()) << 10}
	var err error
	if udp {
		if len(d.Relay.UDP) == 0 {
			t.Fatalf("no UDP address: %s", m.Data)
		}
		s.addr = d.Relay.UDP[0]
		s.udp, err = net.Dial("udp4", s.addr)
	} else {
		s.addr = d.Relay.WS
		s.ws, _, err = l.ws.Dial(s.addr, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.addr, at) {
		t.Fatalf("the relay is %s, not at %s", s.addr, at)
	}
	if !udp {
		s.ws.WriteMessage(websocket.BinaryMessage, append(append([]byte{0}, id...), s.bind(make([]byte, 8))...))
		return s
	}
	// (the first bind's answer has the cookie that the second one shows; a node may hear of the allocation a moment later)
	cookie := make([]byte, 8)
	for i := 0; i < 20; i++ {
		s.udp.Write(append(append([]byte{}, id[:4]...), s.bind(cookie)...))
		buf := make([]byte, 2048)
		s.udp.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, err := s.udp.Read(buf)
		if err != nil {
			continue
		}
		p, err := s.siv.PktOpen(npf.DirResp, buf[:n])
		if err != nil || p.Type != pktRelayBindAck || len(p.Body) < 24 {
			continue
		}
		if p.Body[15] == 1 {
			return s
		}
		cookie = append([]byte{}, p.Body[16:24]...)
	}
	t.Fatalf("%s does not take the bind", s.addr)
	return nil
}

func (s *relaySide) bind(cookie []byte) []byte {
	body := make([]byte, 21)
	copy(body, cookie)
	s.kseq++
	npf.PutLE64(body[8:], s.kseq)
	txid := make([]byte, 12)
	npf.Random(txid)
	w, err := s.siv.PktSeal(npf.DirReq, pktRelayBind, txid, uint32(nowMs()), body, 120)
	if err != nil {
		s.t.Fatal(err)
	}
	return w
}

func (s *relaySide) send(dg []byte) {
	if s.ws != nil {
		s.ws.WriteMessage(websocket.BinaryMessage, append([]byte{wsAnl}, dg...))
		return
	}
	w := make([]byte, npf.RDataHdr+len(dg))
	copy(w[npf.RDataHdr:], dg)
	s.rd.Seal(npf.DirReq, s.id[:3], s.seq, w)
	s.seq++
	s.udp.Write(w)
}

// recv: the next datagram (nil: none in 5 s)
func (s *relaySide) recv() []byte {
	end := time.Now().Add(5 * time.Second)
	if s.ws != nil {
		s.ws.SetReadDeadline(end)
		for {
			_, b, err := s.ws.ReadMessage()
			if err != nil {
				return nil
			}
			if len(b) > 1 && b[0] == wsAnl {
				return b[1:]
			}
		}
	}
	s.udp.SetReadDeadline(end)
	buf := make([]byte, 2048)
	for {
		n, err := s.udp.Read(buf)
		if err != nil {
			return nil
		}
		if h := npf.RDataHint(buf[:n]); h != nil && bytes.Equal(h, s.id[:3]) {
			if _, ok := s.rd.Open(npf.DirResp, h, buf[:n]); ok {
				return append([]byte{}, buf[npf.RDataHdr:n]...)
			}
		}
	}
}

func (s *relaySide) close() {
	if s.ws != nil {
		s.ws.Close()
		return
	}
	s.udp.Close()
}
