package server

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"ycode-platform/internal/npf"
)

// The signaling connection (security.md 7.2, signaling.md "公共消息格式"):
// a WebSocket of binary messages, the first three the Noise_XK handshake
// (prologue "npf-ws-v1", the server the responder), each later one a
// transport ciphertext of one JSON object.

const (
	jsonMax       = 32768
	loginDeadline = 20 * time.Second
	readIdle      = 70 * time.Second // the nodes ping every ping_s (25 s) when quiet
	maxPerIP      = 64               // not logged in, per source (signaling.md UDP 承载: shared with WSS)
)

// Msg is the envelope.
type Msg struct {
	V       int             `json:"v"`
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	App     bool            `json:"app,omitempty"`
	ReplyTo string          `json:"reply_to,omitempty"`
	Status  string          `json:"status,omitempty"`
	Error   string          `json:"error,omitempty"`
	Message string          `json:"message,omitempty"`
	Data    json.RawMessage `json:"data"`
}

type obj = map[string]any

type Conn struct {
	s    *Server
	ws   *websocket.Conn
	ip   string
	port int
	wmu  sync.Mutex
	tx   *npf.CipherState
	rx   *npf.CipherState
	hash [64]byte
	key  [32]byte // the Noise static key: the identity
	fp   uint64

	// set by the reading goroutine; read elsewhere under s.mu
	loggedIn  bool
	role      string // node, client
	number    uint64
	appName   string
	appVer    string
	hostAsked bool
	enrolled  bool

	account string // the account session's id, "" none
	lid     []byte
	signPub [32]byte // the account session's signing key (its certificate's)

	nat     json.RawMessage // the last nat_report's nat
	natUDP  bool
	pubIP   string // its pub_ip, and whether its pub_proof proved this connection there (natprobe.go)
	pubSeen bool
	keysDay int64 // the UTC day its keys event went (natprobe.go keysPush), and its second in that hour
	keysAt  int
	// the probe endpoints it was last given (welcome, keys, probe; " "-joined) and a probe push waiting for it
	// (probee3.go), s.e3mu
	probeSent  string
	probeSet   bool
	probeTimer *time.Timer

	pmu     sync.Mutex
	pending map[string]func(*Msg) // our requests to it, by id (pmu)
	seq     int
	pclosed bool // no more requests (pmu)
	closed  bool // nothing more written (wmu)
	closeAt *time.Timer
	since   time.Time
	pingT   *time.Timer // the round trip's measuring ping (wmu)
	rttNs   int64       // its last round trip (atomic; 0 not measured yet)
}

// The round trip to a node (signaling.md start_at): a WebSocket ping 1 s after login, then every 2 min, only for
// this (the nodes keep the connection alive themselves); the pong's payload is the ping's time
const (
	rttFirst = time.Second
	rttEvery = 2 * time.Minute
)

// startRTT: after login, on the reading goroutine (the pong handler is the reader's)
func (c *Conn) startRTT() {
	c.ws.SetPongHandler(func(d string) error {
		if len(d) == 8 {
			sent := int64(binary.LittleEndian.Uint64([]byte(d)))
			if rtt := time.Now().UnixNano() - sent; rtt > 0 && rtt < int64(time.Minute) {
				atomic.StoreInt64(&c.rttNs, rtt)
			}
		}
		return nil
	})
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if !c.closed && c.pingT == nil {
		c.pingT = time.AfterFunc(rttFirst, c.ping)
	}
}

func (c *Conn) ping() {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(time.Now().UnixNano()))
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed {
		return
	}
	c.ws.WriteControl(websocket.PingMessage, b[:], time.Now().Add(5*time.Second))
	c.pingT.Reset(rttEvery)
}

// rtt: the last measured round trip, 0 none
func (c *Conn) rtt() time.Duration { return time.Duration(atomic.LoadInt64(&c.rttNs)) }

func b64key(k [32]byte) string { return npf.B64(k[:]) }

func (s *Server) serveSig(w http.ResponseWriter, r *http.Request) {
	ip := remoteIP(r)
	s.mu.Lock()
	if s.perIP[ip] >= maxPerIP && !isLoopback(ip) {
		s.mu.Unlock()
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	s.perIP[ip]++
	s.mu.Unlock()
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.unloggedDone(ip)
		return
	}
	ws.SetReadLimit(jsonMax + 64)
	c := &Conn{s: s, ws: ws, ip: ip, pending: map[string]func(*Msg){}, since: time.Now(), natUDP: true}
	if ta, ok := ws.UnderlyingConn().RemoteAddr().(interface{ String() string }); ok {
		_, p, _ := splitHostPort(ta.String())
		c.port = p
	}
	go c.run()
}

func (s *Server) unloggedDone(ip string) {
	s.mu.Lock()
	if s.perIP[ip]--; s.perIP[ip] <= 0 {
		delete(s.perIP, ip)
	}
	s.mu.Unlock()
}

func (c *Conn) run() {
	counted := true
	defer func() {
		if counted {
			c.s.unloggedDone(c.ip)
		}
		c.ws.Close()
		c.s.gone(c)
	}()
	c.ws.SetReadDeadline(time.Now().Add(loginDeadline))
	c.ws.SetPingHandler(func(d string) error {
		c.ws.SetReadDeadline(time.Now().Add(c.deadline()))
		c.wmu.Lock()
		defer c.wmu.Unlock()
		return c.ws.WriteControl(websocket.PongMessage, []byte(d), time.Now().Add(5*time.Second))
	})
	if err := c.handshake(); err != nil {
		return
	}
	for {
		mt, b, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		if mt != websocket.BinaryMessage {
			return // text messages end the connection (signaling.md)
		}
		c.ws.SetReadDeadline(time.Now().Add(c.deadline()))
		p, err := c.rx.Decrypt(nil, b)
		if err != nil {
			return
		}
		var m Msg
		if err := json.Unmarshal(p, &m); err != nil || m.Type == "" || len(m.Type) > 31 {
			return
		}
		if len(m.Data) == 0 || m.Data[0] != '{' {
			m.Data = json.RawMessage("{}")
		}
		was := c.loggedIn
		c.dispatch(&m)
		if !was && c.loggedIn && counted {
			c.s.unloggedDone(c.ip)
			counted = false
		}
	}
}

func (c *Conn) deadline() time.Duration {
	if !c.loggedIn {
		d := loginDeadline - time.Since(c.since)
		if d < time.Second {
			d = time.Second
		}
		return d
	}
	return readIdle
}

func (c *Conn) handshake() error {
	hs, err := npf.NewHandshake(npf.NoiseXK, false, []byte("npf-ws-v1"), c.s.keys.ServerDH(), nil, nil)
	if err != nil {
		return err
	}
	read := func() ([]byte, error) {
		mt, b, err := c.ws.ReadMessage()
		if err != nil {
			return nil, err
		}
		if mt != websocket.BinaryMessage || len(b) > 512 {
			return nil, fmt.Errorf("handshake: bad message")
		}
		return b, nil
	}
	m1, err := read()
	if err != nil {
		return err
	}
	if _, err := hs.Read(m1); err != nil {
		return err
	}
	m2, err := hs.Write(nil)
	if err != nil {
		return err
	}
	if err := c.ws.WriteMessage(websocket.BinaryMessage, m2); err != nil {
		return err
	}
	m3, err := read()
	if err != nil {
		return err
	}
	if _, err := hs.Read(m3); err != nil {
		return err
	}
	tx, rx, _, _, h, err := hs.Split()
	if err != nil {
		return err
	}
	c.tx, c.rx, c.hash = tx, rx, h
	copy(c.key[:], hs.RemoteStatic())
	c.fp = npf.FP(c.key[:])
	return nil
}

// send one envelope; data is marshalled (nil: {})
func (c *Conn) send(m *Msg, data any) error {
	m.V = 1
	if data == nil {
		m.Data = json.RawMessage("{}")
	} else if raw, ok := data.(json.RawMessage); ok {
		m.Data = raw
	} else {
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		m.Data = b
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) > jsonMax {
		return fmt.Errorf("message too large")
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed {
		return fmt.Errorf("closed")
	}
	ct, err := c.tx.Encrypt(nil, b)
	if err != nil {
		return err
	}
	c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.ws.WriteMessage(websocket.BinaryMessage, ct)
}

func (c *Conn) event(typ string, data any) { c.send(&Msg{Type: typ}, data) }

func (c *Conn) reply(m *Msg, data any) {
	if m.ID == "" {
		return
	}
	c.send(&Msg{Type: m.Type, ReplyTo: m.ID, Status: "ok"}, data)
}

func (c *Conn) fail(m *Msg, code, why string) {
	if m.ID == "" {
		return
	}
	c.send(&Msg{Type: m.Type, ReplyTo: m.ID, Status: "error", Error: code, Message: why}, nil)
}

// request sends a request of ours; fn gets its reply (nil: none in time or
// the connection went).
func (c *Conn) request(typ string, data any, timeout time.Duration, fn func(*Msg)) {
	c.pmu.Lock()
	if c.pclosed {
		c.pmu.Unlock()
		go fn(nil)
		return
	}
	c.seq++
	id := "s" + strconv.Itoa(c.seq)
	var once sync.Once
	call := func(m *Msg) { once.Do(func() { fn(m) }) }
	c.pending[id] = call
	c.pmu.Unlock()
	time.AfterFunc(timeout, func() {
		c.pmu.Lock()
		_, ok := c.pending[id]
		delete(c.pending, id)
		c.pmu.Unlock()
		if ok {
			call(nil)
		}
	})
	if c.send(&Msg{Type: typ, ID: id}, data) != nil {
		c.pmu.Lock()
		delete(c.pending, id)
		c.pmu.Unlock()
		go call(nil)
	}
}

// close the connection (a refused login: after the error reply, as the
// WebSocket close 1000 the nodes expect)
func (c *Conn) close(why string) {
	c.wmu.Lock()
	if !c.closed {
		c.ws.SetWriteDeadline(time.Now().Add(time.Second))
		c.ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, why))
	}
	c.closed = true
	c.wmu.Unlock()
	c.ws.Close()
}

func (c *Conn) closeLater(d time.Duration, why string) {
	time.AfterFunc(d, func() { c.close(why) })
}

func (c *Conn) dispatch(m *Msg) {
	if m.ReplyTo != "" {
		c.pmu.Lock()
		fn := c.pending[m.ReplyTo]
		delete(c.pending, m.ReplyTo)
		c.pmu.Unlock()
		if fn != nil {
			fn(m)
		}
		return
	}
	if m.V != 1 {
		c.fail(m, "bad_request", "v")
		return
	}
	s := c.s
	if !c.loggedIn {
		switch m.Type {
		case "login":
			s.onLogin(c, m)
		case "enroll":
			s.onEnroll(c, m)
		case "account_logout":
			s.onAccountLogout(c, m)
		default:
			c.fail(m, "unauthenticated", "")
		}
		return
	}
	if m.App {
		s.onApp(c, m)
		return
	}
	h, ok := handlers[m.Type]
	if !ok {
		if m.ID != "" {
			c.fail(m, "unsupported_type", "")
		}
		return
	}
	h(s, c, m)
}

type handler func(*Server, *Conn, *Msg)

var handlers map[string]handler

func init() {
	handlers = map[string]handler{
		"login":            (*Server).onLogin, // again: host_required's second try is handled before login
		"call":             (*Server).onCall,
		"handshake":        (*Server).onHandshake,
		"handshake_done":   (*Server).onHandshakeDone,
		"call_established": (*Server).onCallEstablished,
		"call_end":         (*Server).onCallEnd,
		"relay_switch":     (*Server).onRelaySwitch,
		"relay_release":    (*Server).onRelayRelease,
		"nat_report":       (*Server).onNatReport,
		"punch_update":     (*Server).onPunchUpdate,
		"punch_result":     (*Server).onPunchResult,
		"punch_info":       (*Server).onPunchInfo,
		"home_open":        (*Server).onHomeOpen,
		"home_close":       (*Server).onHomeClose,
		"grant_get":        func(s *Server, c *Conn, m *Msg) { c.fail(m, "unavailable", "hosted_trust") },
		"share_new":        (*Server).onShareNew,
		"share_del":        (*Server).onShareDel,
		"share_sync":       (*Server).onShareSync,
		"share_resolve":    (*Server).onShareResolve,
		"paired_sync":      ignore,
		"key_sync":         ignore,
		"lock_report":      ignore,
		"owner_reset":      (*Server).onOwnerReset,
		"list_names":       (*Server).onListNames,
		"succ_get":         func(s *Server, c *Conn, m *Msg) { c.reply(m, obj{"entries": []string{}}) },
		"account_get":      (*Server).onAccountGet,
		"account_logout":   (*Server).onAccountLogout,
		"node_name":        (*Server).onNodeName,
	}
}

func ignore(*Server, *Conn, *Msg) {}

// the connection went: its calls being set up end, its pending requests
// learn there is no answer, it leaves the routing tables
func (s *Server) gone(c *Conn) {
	c.wmu.Lock()
	c.closed = true
	if c.pingT != nil {
		c.pingT.Stop()
	}
	c.wmu.Unlock()
	c.pmu.Lock()
	c.pclosed = true
	pend := c.pending
	c.pending = map[string]func(*Msg){}
	c.pmu.Unlock()
	for _, fn := range pend {
		go fn(nil)
	}
	s.mu.Lock()
	if c.loggedIn {
		if c.role == "node" && s.nodes[c.number] == c {
			delete(s.nodes, c.number)
		} else if c.role == "client" && s.clients[c.key] == c {
			delete(s.clients, c.key)
		}
	}
	s.mu.Unlock()
	s.probeGone(c)
	if c.loggedIn && c.role == "node" {
		s.store.Do(func(st *State) bool {
			if r := st.Nodes[strconv.FormatUint(c.number, 10)]; r != nil {
				r.LastSeen = nowS()
				return true
			}
			return false
		})
	}
	s.callsConnGone(c)
}
