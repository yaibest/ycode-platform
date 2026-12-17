package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/chacha20poly1305"

	"ycode-platform/internal/npf"
)

// Relay nodes (ycode platform.md "运营者添加服务器"): the operator adds one in the console and gets a join token
// "<id>.<secret>" (shown once); `ycode-platform relay --join TOKEN --control wss://PLATFORM/node ...` runs it. The node
// connects to /node, answers a challenge with an HMAC under the key derived from the secret, and from then on every
// message both ways is sealed with that key (XChaCha20-Poly1305): what the platform sends holds the allocations'
// keys, and a node may reach a platform whose TLS certificate it cannot check (--dev-tls), so TLS is not relied on.
// The platform chooses where a call's relays go (here or the node with the most room, both sides on one), tells the
// node the allocations (ids, keys, modes, the rate, the pairing), and bills from the node's stats every 5 seconds.

const (
	nodeKeyLabel = "ycode-relay-node/1"
	nodeSendQ    = 4096             // messages waiting for a node's connection; past it the connection is closed
	nodeMsgMax   = 1 << 20          // a message from a node
	nodeDead     = 30 * time.Second // no stats this long: the node is gone (not chosen)
	heldIdle     = 10 * time.Minute // on a node: an allocation of the platform's with nothing for this long goes
	nodeCapDef   = 1000             // a node's sessions when it does not say
)

// (variables: the tests make them short)
var (
	nodeStatsEvery = 5 * time.Second // the node's stats this often; each answered by the platform's "ack"
	nodeReadIdle   = 2 * nodeDead    // on the node: nothing from the platform this long (not even an ack): connected again
)

// RelayNodeRec: a relay node the operator added
type RelayNodeRec struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Region   string   `json:"region,omitempty"`
	Hash     string   `json:"hash,omitempty"` // the join token's SHA-256 (hex)
	Key      string   `json:"key,omitempty"`  // the key derived from it that seals what goes to the node (base64url)
	Created  int64    `json:"created"`
	Disabled bool     `json:"disabled,omitempty"`
	LastSeen int64    `json:"last_seen,omitempty"`
	UDP      []string `json:"udp,omitempty"` // its relay addresses as it said them
	WS       string   `json:"ws,omitempty"`
	Capacity int      `json:"capacity,omitempty"`
	Version  string   `json:"version,omitempty"`
	Plans    []int    `json:"plans,omitempty"` // the plan levels whose calls may use it (none: every plan; nodes.go)
	Tier     string   `json:"tier,omitempty"`  // (before 2026-12-14: a tier; migrated to Plans at start, then cleared)
}

// ---- tokens, keys, sealing ----

func nodeKey(secret string) [32]byte {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(nodeKeyLabel))
	var k [32]byte
	copy(k[:], m.Sum(nil))
	return k
}

func splitToken(tok string) (string, string, bool) {
	i := strings.IndexByte(tok, '.')
	if i < 4 || i == len(tok)-1 || len(tok) > 200 {
		return "", "", false
	}
	return tok[:i], tok[i+1:], true
}

func seal(key [32]byte, v any) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key[:])
	if err != nil {
		return nil, err
	}
	pt, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(pt)+aead.Overhead())
	npf.Random(nonce)
	return aead.Seal(nonce, nonce, pt, nil), nil
}

func unseal(key [32]byte, b []byte, v any) error {
	aead, err := chacha20poly1305.NewX(key[:])
	if err != nil {
		return err
	}
	if len(b) < aead.NonceSize()+aead.Overhead() {
		return errors.New("short")
	}
	pt, err := aead.Open(nil, b[:aead.NonceSize()], b[aead.NonceSize():], nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(pt, v)
}

// ---- the platform's side ----

type nodeConn struct {
	id, name, region string
	plans            []int // nodes.go: the plan levels that may use it (none: all)
	key              [32]byte
	udp              []string
	ws               string
	capacity         int
	version          string
	conn             *websocket.Conn
	out              chan []byte
	done             chan struct{}
	once             sync.Once
	mu               sync.Mutex
	lastStats        time.Time
	since            time.Time
	allocs           int    // the node's live allocations (its stats)
	bytes            int64  // relayed through it since it connected
	keysDay          int64  // the UTC day its probe keys went (probee3.go relayKeysPush; n.mu)
	probeAddr        string // its E3: its UDP relay address as IPv4:port (probee3.go; "" none), set before it is listed
}

func (n *nodeConn) close() { n.once.Do(func() { close(n.done); n.conn.Close() }) }

func (n *nodeConn) alive() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return time.Since(n.lastStats) < nodeDead
}

// send: a sealed message to the node (never blocks: a node that takes nothing is closed)
func (n *nodeConn) send(v obj) {
	b, err := seal(n.key, v)
	if err != nil {
		return
	}
	select {
	case n.out <- b:
	case <-n.done:
	default:
		n.close()
	}
}

func (n *nodeConn) writer() {
	for {
		select {
		case b := <-n.out:
			n.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if n.conn.WriteMessage(websocket.BinaryMessage, b) != nil {
				n.close()
				return
			}
		case <-n.done:
			return
		}
	}
}

// pickNode: the relay node to put a new call on, nil for this server: the one with the most room, this server
// counting as a node of localCap (0: always a node when there is one)
func (r *Relay) pickNode(level int) *nodeConn { return r.pick(&nodeSel{level: level}) }

// pick: the account's choice when it can take the call (sel.missed when not), else the nearest by the callee's
// measurement, else the one with the most room
func (r *Relay) pick(sel *nodeSel) *nodeConn {
	level := sel.level
	if sel.pref != "" {
		r.mu.Lock()
		n := r.nodes[sel.pref]
		local := len(r.byHint)
		r.mu.Unlock()
		switch {
		case sel.pref == "platform" && r.hasLocal() && r.localCap > 0 && local < r.localCap:
			return nil
		case n != nil && n.alive() && planIn(n.plans, level) && n.room():
			return n
		}
		sel.missed = true
	}
	if len(sel.rtt) > 0 {
		if n, local, ok := r.nearest(sel); ok {
			if local {
				return nil
			}
			return n
		}
	}
	r.mu.Lock()
	var cands []*nodeConn
	for _, n := range r.nodes {
		if planIn(n.plans, level) {
			cands = append(cands, n)
		}
	}
	local := len(r.byHint)
	r.mu.Unlock()
	var best *nodeConn
	bestLoad := 2.0
	if r.localCap > 0 {
		bestLoad = float64(local) / float64(r.localCap)
	}
	for _, n := range cands {
		if !n.alive() {
			continue
		}
		n.mu.Lock()
		load := float64(n.allocs) / float64(n.capacity)
		n.mu.Unlock()
		if load < 1 && load < bestLoad {
			best, bestLoad = n, load
		}
	}
	if best == nil && r.localCap == 0 && len(cands) > 0 && !r.hasLocal() {
		return nil
	}
	return best
}

func (r *Relay) hasLocal() bool { return len(r.socks) > 0 || r.host.relayWS() != "" }

// remoteAlloc: the mirror of an allocation made on node n
func (r *Relay) remoteAlloc(n *nodeConn, k *Call, side int, udp bool) *Alloc {
	mode := "ws"
	if udp && len(n.udp) > 0 {
		mode = "udp"
	}
	if n.ws == "" {
		mode = "udp"
	}
	a := &Alloc{mode: mode, lastRx: time.Now(), call: k, side: side, node: n}
	npf.Random(a.key[:])
	r.mu.Lock()
	for {
		npf.Random(a.id[:])
		if r.remote[a.id] == nil {
			r.remote[a.id] = a
			break
		}
	}
	r.mu.Unlock()
	return a
}

func (r *Relay) allocMsg(a *Alloc) obj {
	return obj{"id": npf.B64(a.id[:]), "key": npf.B64(a.key[:]), "mode": a.mode, "side": a.side}
}

func (r *Relay) nodesOnline() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.nodes {
		if c.alive() { // (r.mu, then the node's: the order everywhere)
			n++
		}
	}
	return n
}

func (s *Server) nodesOnline() int { return s.relay.nodesOnline() }

type nodeHello struct {
	T        string   `json:"t"`
	ID       string   `json:"id"`
	MAC      string   `json:"mac"`
	UDP      []string `json:"udp"`
	WS       string   `json:"ws"`
	Region   string   `json:"region"`
	Capacity int      `json:"capacity"`
	Version  string   `json:"version"`
}

type nodeStats struct {
	T      string `json:"t"`
	Allocs []struct {
		ID    string `json:"id"`
		Bytes int64  `json:"bytes"`
		Idle  int64  `json:"idle"` // seconds since its last datagram
	} `json:"allocs"`
}

// serveNode: a relay node's connection (/node)
func (r *Relay) serveNode(rw http.ResponseWriter, req *http.Request) {
	s, ok := r.host.(*Server)
	if !ok {
		http.NotFound(rw, req)
		return
	}
	ws, err := upgrader.Upgrade(rw, req, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(nodeMsgMax)
	var ch [32]byte
	npf.Random(ch[:])
	ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if ws.WriteJSON(obj{"t": "challenge", "n": npf.B64(ch[:])}) != nil {
		ws.Close()
		return
	}
	ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	var h nodeHello
	if ws.ReadJSON(&h) != nil || h.T != "hello" {
		ws.Close()
		return
	}
	var rec *RelayNodeRec
	s.store.Do(func(st *State) bool {
		if x := st.RelayNodes[h.ID]; x != nil && !x.Disabled {
			c := *x
			rec = &c
		}
		return false
	})
	var key [32]byte
	if rec != nil {
		kb, _ := npf.UnB64(rec.Key)
		copy(key[:], kb)
	}
	m := hmac.New(sha256.New, key[:])
	m.Write(ch[:])
	mac, _ := npf.UnB64(h.MAC)
	if rec == nil || !hmac.Equal(mac, m.Sum(nil)) {
		ws.WriteJSON(obj{"t": "refused"})
		ws.Close()
		s.logf("relay node %q from %s: refused", h.ID, remoteIP(req))
		return
	}
	n := &nodeConn{id: rec.ID, name: rec.Name, region: rec.Region, plans: append([]int(nil), rec.Plans...), key: key, udp: limitStrs(h.UDP, 4), ws: clip(h.WS, 200),
		capacity: h.Capacity, version: clip(h.Version, 40), conn: ws, out: make(chan []byte, nodeSendQ), done: make(chan struct{}),
		lastStats: time.Now(), since: time.Now()}
	if n.capacity <= 0 {
		n.capacity = nodeCapDef
	}
	if h.Region != "" {
		n.region = clip(h.Region, 40)
	}
	n.probeAddr = probeAddrOf(n.udp)
	n.send(obj{"t": "welcome"}) // (queued before it is listed: whatever else is sent to it comes after)
	r.mu.Lock()
	if old := r.nodes[n.id]; old != nil {
		old.close()
	}
	r.nodes[n.id] = n
	r.mu.Unlock()
	s.store.Do(func(st *State) bool {
		if x := st.RelayNodes[n.id]; x != nil {
			x.LastSeen, x.UDP, x.WS, x.Capacity, x.Version = nowS(), n.udp, n.ws, n.capacity, n.version
			if h.Region != "" {
				x.Region = n.region
			}
		}
		return true
	})
	go n.writer()
	s.logf("relay node %s (%s) connected from %s: udp %v, ws %s, capacity %d", n.id, n.name, remoteIP(req), n.udp, n.ws, n.capacity)
	s.relayKeysPush(time.Now()) // (its day keys: it answers NAT probes as E3, probee3.go)
	s.e3Refresh()
	defer func() {
		n.close()
		r.mu.Lock()
		if r.nodes[n.id] == n {
			delete(r.nodes, n.id)
		}
		r.mu.Unlock()
		s.logf("relay node %s: disconnected", n.id)
		s.e3Refresh()
	}()
	for {
		ws.SetReadDeadline(time.Now().Add(nodeDead + 10*time.Second))
		_, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var st nodeStats
		if unseal(key, b, &st) != nil {
			s.logf("relay node %s: a message that does not open: closed", n.id)
			return
		}
		if st.T != "stats" {
			continue
		}
		now := time.Now()
		var total int64
		r.mu.Lock()
		for _, x := range st.Allocs {
			idb, err := npf.UnB64N(x.ID, 8)
			if err != nil {
				continue
			}
			var id [8]byte
			copy(id[:], idb)
			if a := r.remote[id]; a != nil && a.node == n && x.Bytes >= a.bytes {
				total += x.Bytes - a.bytes
				a.bytes = x.Bytes
				a.lastRx = now.Add(-time.Duration(x.Idle) * time.Second)
			}
		}
		r.mu.Unlock()
		n.mu.Lock()
		n.lastStats, n.allocs = now, len(st.Allocs)
		n.bytes += total
		n.mu.Unlock()
		s.store.Do(func(st *State) bool {
			if x := st.RelayNodes[n.id]; x != nil && nowS()-x.LastSeen >= 60 {
				x.LastSeen = nowS()
				return true
			}
			return false
		})
		n.send(obj{"t": "ack"}) // (the node hears from the platform while no allocation comes: else it reads nothing for a minute and connects again)
	}
}

func limitStrs(v []string, n int) []string {
	var out []string
	for _, x := range v {
		if len(out) < n && len(x) <= 100 && x != "" {
			out = append(out, x)
		}
	}
	return out
}

// ---- the console's ----

type nodeRow struct {
	RelayNodeRec
	Online bool  `json:"online"`
	Allocs int   `json:"allocs"`
	Bytes  int64 `json:"bytes"`
	Since  int64 `json:"since,omitempty"`
}

func (w *web) nodeRoutes(h func(string, func(*req))) {
	h("GET /api/admin/nodes", w.admin(w.adminNodes))
	h("POST /api/admin/nodes", w.admin(w.adminNodeNew))
	h("POST /api/admin/nodes/{id}/edit", w.admin(w.adminNodeEdit))
	h("POST /api/admin/nodes/{id}/token", w.admin(w.adminNodeToken))
	h("POST /api/admin/nodes/{id}/{op}", w.admin(w.adminNodeOp))
	h("GET /api/nodes", w.user(w.userNodes))
}

func (w *web) adminNodes(q *req) {
	rows := []nodeRow{}
	w.s.store.Do(func(st *State) bool {
		for _, x := range st.RelayNodes {
			r := nodeRow{RelayNodeRec: *x}
			r.Key, r.Hash = "", ""
			rows = append(rows, r)
		}
		return false
	})
	r := w.s.relay
	for i := range rows {
		r.mu.Lock()
		n := r.nodes[rows[i].ID]
		r.mu.Unlock()
		if n != nil {
			n.mu.Lock()
			rows[i].Online = time.Since(n.lastStats) < nodeDead
			rows[i].Allocs, rows[i].Bytes, rows[i].Since = n.allocs, n.bytes, n.since.Unix()
			n.mu.Unlock()
		}
	}
	f := strings.ToLower(strings.TrimSpace(q.r.URL.Query().Get("q")))
	if f != "" {
		kept := rows[:0]
		for _, x := range rows {
			if strings.Contains(strings.ToLower(x.Name+" "+x.ID+" "+x.Region+" "+x.WS+" "+strings.Join(x.UDP, " ")), f) {
				kept = append(kept, x)
			}
		}
		rows = kept
	}
	key, desc := sortOf(q, "created", "created", "name", "region", "allocs", "bytes")
	less := func(a, b nodeRow) bool {
		switch key {
		case "name":
			return a.Name < b.Name
		case "region":
			return a.Region < b.Region
		case "allocs":
			return a.Allocs < b.Allocs
		case "bytes":
			return a.Bytes < b.Bytes
		}
		return a.Created < b.Created
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if desc {
			return less(rows[j], rows[i])
		}
		return less(rows[i], rows[j])
	})
	r.mu.Lock()
	local := obj{"allocs": len(r.byHint), "udp": r.host.relayUDP(), "ws": r.host.relayWS(), "capacity": r.localCap}
	r.mu.Unlock()
	q.ok(paged(q, rows, obj{"local": local, "control": strings.TrimSuffix(strings.Replace(w.s.keys.URL, "/sig", "/node", 1), "/")}))
}

func (w *web) adminNodeNew(q *req) {
	var d struct {
		Name, Region string
		Plans        []int
	}
	if !q.body(&d) {
		return
	}
	d.Name, d.Region = clip(strings.TrimSpace(d.Name), 60), clip(strings.TrimSpace(d.Region), 40)
	if d.Name == "" {
		q.fail(http.StatusBadRequest, "err_bad_request")
		return
	}
	var idb [6]byte
	npf.Random(idb[:])
	id := "rn" + hex.EncodeToString(idb[:])
	token, hash, key := newNodeToken(id)
	w.s.store.Do(func(st *State) bool {
		st.RelayNodes[id] = &RelayNodeRec{ID: id, Name: d.Name, Region: ensureRegion(st, d.Region), Plans: cleanPlans(st, d.Plans), Hash: hash, Key: key, Created: nowS()}
		d.Region = st.RelayNodes[id].Region
		return true
	})
	w.did(q, "node_new", id)
	q.ok(w.nodeInstall(id, token, d.Region))
}

// newNodeToken: a join token "<id>.<secret>", its hash (kept) and the key derived from its secret (kept)
func newNodeToken(id string) (token, hash, key string) {
	var sec [24]byte
	npf.Random(sec[:])
	secret := npf.B64(sec[:])
	token = id + "." + secret
	k := nodeKey(secret)
	return token, hashToken(token), npf.B64(k[:])
}

// nodeInstall: the console's answer with a node's token and its install lines (the token: in this answer only. The
// Linux line takes the script and the program from this platform; the container's gets the token by its
// environment, and its address must be filled in)
func (w *web) nodeInstall(id, token, region string) obj {
	ctl := strings.Replace(w.s.keys.URL, "/sig", "/node", 1)
	base := w.s.publicBase()
	reg := ""
	if region != "" {
		reg = " --region " + region
	}
	return obj{"id": id, "token": token,
		"linux": "curl -fsSL " + base + "/install.sh | sudo sh -s -- relay --token " + token + reg,
		"docker": "docker run -d --name ycode-relay --restart unless-stopped -p 443:443 -p 3478:3478/udp -e YCP_JOIN=" + token +
			" -e YCP_CONTROL=" + ctl + " -e YCP_PUBLIC=<THIS-HOST>" + map[bool]string{true: " -e YCP_REGION=" + region, false: ""}[region != ""] +
			" " + map[bool]string{true: w.s.cfg.Image, false: "ycode-platform"}[w.s.cfg.Image != ""] + " relay --dev-tls",
		"command": "ycode-platform relay --join " + token + " --control " + ctl + " --public <THIS-HOST> --listen :443 --udp :3478 --dev-tls"}
}

// POST /api/admin/nodes/{id}/token: the install command again (the token is kept hashed: it cannot be shown again).
// A new token: the old one stops working now; the node's key comes from it, so a node that was installed must be
// installed again with the new line (connected now: its connection ends)
func (w *web) adminNodeToken(q *req) {
	id := q.r.PathValue("id")
	token, hash, key := newNodeToken(id)
	region := ""
	ok := false
	w.s.store.Do(func(st *State) bool {
		x := st.RelayNodes[id]
		if x == nil {
			return false
		}
		x.Hash, x.Key, region, ok = hash, key, x.Region, true
		return true
	})
	if !ok {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	r := w.s.relay
	r.mu.Lock()
	n := r.nodes[id]
	r.mu.Unlock()
	if n != nil {
		n.close()
	}
	w.did(q, "node_token", id)
	q.ok(w.nodeInstall(id, token, region))
}

func (w *web) adminNodeOp(q *req) {
	id, op := q.r.PathValue("id"), q.r.PathValue("op")
	ok := false
	w.s.store.Do(func(st *State) bool {
		x := st.RelayNodes[id]
		if x == nil {
			return false
		}
		switch op {
		case "disable":
			x.Disabled, ok = true, true
		case "enable":
			x.Disabled, ok = false, true
		case "delete":
			delete(st.RelayNodes, id)
			ok = true
		}
		return ok
	})
	if !ok {
		q.fail(http.StatusNotFound, "err_not_found")
		return
	}
	if op != "enable" { // (disabled or deleted: its connection ends, new calls go elsewhere)
		r := w.s.relay
		r.mu.Lock()
		n := r.nodes[id]
		r.mu.Unlock()
		if n != nil {
			n.close()
		}
	}
	w.did(q, "node_"+op, id)
	q.ok(nil)
}

// ---- the node's side: `ycode-platform relay` ----

type NodeConfig struct {
	Join     string   // the token
	Control  string   // wss://PLATFORM/node
	Public   string   // this node's host name or address, as the devices reach it
	Listen   string   // TCP address of the WS relay
	UDP      []string // UDP addresses to listen on
	UDPPort  int      // the public UDP port
	TCPPort  int      // the public TCP port
	CertFile string
	KeyFile  string
	DevTLS   bool
	NoTLS    bool
	Region   string
	Capacity int
	Version  string
	Log      *log.Logger
	onRelay  func(*Relay) // tests: the node's relay, once made
}

type nodeHost struct {
	cfg NodeConfig
	log *log.Logger
}

func (h *nodeHost) logf(f string, a ...any) { h.log.Printf(f, a...) }
func (h *nodeHost) charge(map[string]int64) {} // (the platform bills from the stats)
func (h *nodeHost) relayUDP() []string {
	if len(h.cfg.UDP) == 0 {
		return nil
	}
	return []string{net.JoinHostPort(h.cfg.Public, itoa(h.cfg.UDPPort))}
}
func (h *nodeHost) relayWS() string {
	scheme := "wss"
	if h.cfg.NoTLS {
		scheme = "ws"
	}
	return scheme + "://" + net.JoinHostPort(h.cfg.Public, itoa(h.cfg.TCPPort)) + "/relay"
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// RunRelayNode: a relay node until ctx ends
func RunRelayNode(ctx context.Context, cfg NodeConfig) error {
	id, secret, ok := splitToken(cfg.Join)
	if !ok {
		return errors.New("--join: not a join token (id.secret)")
	}
	key := nodeKey(secret)
	if cfg.Log == nil {
		cfg.Log = log.Default()
	}
	if cfg.Capacity <= 0 {
		cfg.Capacity = nodeCapDef
	}
	host := &nodeHost{cfg: cfg, log: cfg.Log}
	r := &Relay{host: host, byHint: map[[3]byte]*Alloc{}, toBill: map[string]int64{}, nodes: map[string]*nodeConn{}, remote: map[[8]byte]*Alloc{}, probeCap: cfg.Capacity,
		nat: newRelayProbe()} // (the NAT probe's E3 on the UDP relay's ports: it answers once the platform sent the day keys)
	npf.Random(r.secret[:])
	if cfg.onRelay != nil {
		cfg.onRelay(r)
	}
	for _, a := range cfg.UDP {
		if err := r.listenUDP(a); err != nil {
			return err
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/relay", r.serveWS)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ErrorLog: cfg.Log}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	if !cfg.NoTLS {
		var cert tls.Certificate
		if cfg.CertFile != "" {
			cert, err = tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
		} else if cfg.DevTLS {
			cert, err = selfSigned()
		} else {
			err = errors.New("TLS: give --cert and --key, --dev-tls or --no-tls")
		}
		if err != nil {
			ln.Close()
			return err
		}
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	}
	go srv.Serve(ln)
	defer srv.Close()
	defer r.close()
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				r.sweep()
				r.nat.sweep()
			case <-ctx.Done():
				return
			}
		}
	}()
	cfg.Log.Printf("relay node %s: udp %v, ws %s; control %s", id, host.relayUDP(), host.relayWS(), cfg.Control)
	back := time.Second
	for ctx.Err() == nil {
		err := nodeSession(ctx, r, host, id, key)
		if ctx.Err() != nil {
			break
		}
		cfg.Log.Printf("relay node: control connection: %v; again in %s", err, back)
		select {
		case <-time.After(back):
		case <-ctx.Done():
		}
		if back < 30*time.Second {
			back *= 2
		}
	}
	return nil
}

// nodeSession: one connection to the platform; returns when it ends
func nodeSession(ctx context.Context, r *Relay, host *nodeHost, id string, key [32]byte) error {
	d := websocket.Dialer{HandshakeTimeout: 15 * time.Second, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} // (sealed: TLS not relied on)
	ws, _, err := d.DialContext(ctx, host.cfg.Control, nil)
	if err != nil {
		return err
	}
	defer ws.Close()
	ws.SetReadLimit(nodeMsgMax)
	ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	var ch struct{ T, N string }
	if err := ws.ReadJSON(&ch); err != nil || ch.T != "challenge" {
		return errors.New("no challenge")
	}
	n, _ := npf.UnB64(ch.N)
	m := hmac.New(sha256.New, key[:])
	m.Write(n)
	hello := nodeHello{T: "hello", ID: id, MAC: npf.B64(m.Sum(nil)), UDP: host.relayUDP(), WS: host.relayWS(), Region: host.cfg.Region,
		Capacity: host.cfg.Capacity, Version: host.cfg.Version}
	if err := ws.WriteJSON(hello); err != nil {
		return err
	}
	_, b, err := ws.ReadMessage()
	if err != nil {
		return err
	}
	var wel struct{ T string }
	if unseal(key, b, &wel) != nil || wel.T != "welcome" {
		return errors.New("refused by the platform (a wrong or revoked token?)")
	}
	host.logf("relay node: joined the platform")
	var wmu sync.Mutex
	write := func(v any) error {
		b, err := seal(key, v)
		if err != nil {
			return err
		}
		wmu.Lock()
		defer wmu.Unlock()
		ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return ws.WriteMessage(websocket.BinaryMessage, b)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(nodeStatsEvery)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if write(r.nodeStats()) != nil {
					ws.Close()
					return
				}
			case <-done:
				return
			case <-ctx.Done():
				ws.Close()
				return
			}
		}
	}()
	write(r.nodeStats())
	for {
		ws.SetReadDeadline(time.Now().Add(nodeReadIdle))
		_, b, err := ws.ReadMessage()
		if err != nil {
			return err
		}
		var msg map[string]json.RawMessage
		if err := unseal(key, b, &msg); err != nil {
			return errors.New("a message that does not open")
		}
		r.nodeCommand(msg)
	}
}

func rawStr(m map[string]json.RawMessage, k string) string {
	var s string
	json.Unmarshal(m[k], &s)
	return s
}

func allocIDOf(s string) ([8]byte, bool) {
	var id [8]byte
	b, err := npf.UnB64N(s, 8)
	if err != nil {
		return id, false
	}
	copy(id[:], b)
	return id, true
}

// heldAlloc: the node's allocation with this id (locked)
func (r *Relay) heldAlloc(id [8]byte) *Alloc {
	var h [3]byte
	copy(h[:], id[:3])
	if a := r.byHint[h]; a != nil && a.id == id {
		return a
	}
	return nil
}

// nodeCommand: what the platform tells the node
func (r *Relay) nodeCommand(m map[string]json.RawMessage) {
	switch rawStr(m, "t") {
	case "alloc":
		var as []struct {
			ID, Key, Mode string
			Side          int
		}
		json.Unmarshal(m["allocs"], &as)
		for _, x := range as {
			id, ok := allocIDOf(x.ID)
			kb, err := npf.UnB64N(x.Key, 32)
			if !ok || err != nil || (x.Mode != "udp" && x.Mode != "ws") {
				continue
			}
			var key [32]byte
			copy(key[:], kb)
			r.fixedAlloc(id, key, x.Mode, x.Side)
		}
		var pair []string
		json.Unmarshal(m["pair"], &pair)
		if len(pair) == 2 {
			r.pairIDs(pair[0], pair[1])
		}
	case "pair":
		r.pairIDs(rawStr(m, "a"), rawStr(m, "b"))
	case "accept":
		if id, ok := allocIDOf(rawStr(m, "id")); ok {
			r.mu.Lock()
			if a := r.heldAlloc(id); a != nil {
				a.accepted = true
			}
			r.mu.Unlock()
		}
	case "terms":
		var d struct {
			ID        string
			Kbps      int
			FreeUntil int64 `json:"free_until"`
		}
		b, _ := json.Marshal(m)
		json.Unmarshal(b, &d)
		if id, ok := allocIDOf(d.ID); ok {
			r.mu.Lock()
			if a := r.heldAlloc(id); a != nil {
				a.kbps = d.Kbps
				a.freeUntil = time.UnixMilli(d.FreeUntil)
			}
			r.mu.Unlock()
		}
	case "probe_keys": // (probee3.go: the day keys, for the NAT probe on our UDP ports)
		var ks []dayKey
		json.Unmarshal(m["keys"], &ks)
		if len(ks) > 4 {
			ks = ks[:4]
		}
		if r.nat != nil && r.nat.setDayKeys(ks) > 0 {
			r.host.logf("relay node: NAT probe keys for days %v", daysOf(ks))
		}
	case "release":
		if id, ok := allocIDOf(rawStr(m, "id")); ok {
			r.mu.Lock()
			a := r.heldAlloc(id)
			r.mu.Unlock()
			if a != nil {
				r.release(a)
			}
		}
	}
}

func daysOf(ks []dayKey) []int64 {
	var out []int64
	for _, k := range ks {
		out = append(out, k.Day)
	}
	return out
}

// fixedAlloc: an allocation with the platform's id and key (on a node); a hint already taken: not made (logged)
func (r *Relay) fixedAlloc(id [8]byte, key [32]byte, mode string, side int) {
	a := &Alloc{mode: mode, side: side, held: true, lastRx: time.Now(), binds: bucket{tokens: 8, at: time.Now(), r: rate{8, 250 * time.Millisecond}}}
	a.id, a.key = id, key
	a.siv = npf.SivDerive(a.key[:], npf.LabelRelay)
	a.rd = npf.RDataDerive(a.key[:])
	var h [3]byte
	copy(h[:], id[:3])
	r.mu.Lock()
	defer r.mu.Unlock()
	if old := r.byHint[h]; old != nil && old.id != id {
		r.host.logf("relay node: allocation %x: its hint is taken: not made", id[:3])
		return
	}
	r.byHint[h] = a
}

func (r *Relay) pairIDs(a, b string) {
	ia, ok1 := allocIDOf(a)
	ib, ok2 := allocIDOf(b)
	if !ok1 || !ok2 {
		return
	}
	r.mu.Lock()
	x, y := r.heldAlloc(ia), r.heldAlloc(ib)
	if x != nil && y != nil {
		x.peer, y.peer = y, x
		// a WS side connected before its pair came (a relay_switch's alloc, then its pair: the device binds as soon as
		// the allocation is here) is told now, as serveWS would have: else it waited until the other side moved too
		// (found on orb machines, 2026-12-16: 20 s with the session's data held)
		for _, a := range []*Alloc{x, y} {
			if a.wsc == nil {
				continue
			}
			if bound, udp := peerBound(a.peer); bound && udp {
				a.wsc.ctl(evPairedUDP)
			} else if bound {
				a.wsc.ctl(evPaired)
			}
		}
	}
	r.mu.Unlock()
}

// nodeStats: the node's allocations and their bytes
func (r *Relay) nodeStats() obj {
	r.mu.Lock()
	defer r.mu.Unlock()
	var as []obj
	now := time.Now()
	for _, a := range r.byHint {
		if a.held {
			as = append(as, obj{"id": npf.B64(a.id[:]), "bytes": a.bytes, "idle": int64(now.Sub(a.lastRx).Seconds())})
		}
	}
	return obj{"t": "stats", "allocs": as}
}

// nodeSel: what a call's relays are chosen by (plans.go relayTerms)
type nodeSel struct {
	level  int            // the billed account's plan level: the nodes its plan may use
	pref   string         // the account's choice ("" automatic)
	rtt    map[string]int // the callee's measurement, ms by node id (nodes.go)
	missed bool           // set: the choice could not take it (offline, full, not in the plan)
}

func (n *nodeConn) room() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.allocs < n.capacity
}

// nearest: the lowest measured round trip among the nodes the plan may use and that have room; ok false: none measured
func (r *Relay) nearest(sel *nodeSel) (*nodeConn, bool, bool) {
	r.mu.Lock()
	var cands []*nodeConn
	for _, n := range r.nodes {
		if planIn(n.plans, sel.level) {
			cands = append(cands, n)
		}
	}
	local := len(r.byHint)
	r.mu.Unlock()
	best, bestRTT, isLocal := (*nodeConn)(nil), 1<<30, false
	if ms, ok := sel.rtt["platform"]; ok && ms >= 0 && r.hasLocal() && r.localCap > 0 && local < r.localCap {
		bestRTT, isLocal = ms, true
	}
	for _, n := range cands {
		ms, ok := sel.rtt[n.id]
		if ok && ms >= 0 && ms < bestRTT && n.alive() && n.room() {
			best, bestRTT, isLocal = n, ms, false
		}
	}
	return best, isLocal, best != nil || isLocal
}
