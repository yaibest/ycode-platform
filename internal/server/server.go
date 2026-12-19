// Package server is the platform: the signaling (WSS with Noise XK inside),
// enrolment and login, calls, the UDP and WS relays, the minimal accounts
// and share codes, as libnpf 0.9.28 expects them (docs/protocol in libnpf).
package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/acme/autocert"

	"ycode-platform/internal/npf"
)

// Config is what serve takes from its command line.
type Config struct {
	Data      string   // the data directory (keys.json, state.json, calls.jsonl)
	Models    []string // the models served (their credentials issued when missing); nil: ycode and yremote
	Listen    string   // the TCP address of the WSS listener (signaling and the WS relay)
	UDPListen []string
	ProbeUDP  string // E2 of the NAT probe (natprobe.go): the UDP address of a socket of its own ("" none)
	// TestProbeE3: tests only: a third probe endpoint on this host (a socket of its own, after E2); set, it is every
	// connection's E3 in place of the relay servers' (probee3.go); the e2e's way to a known mapping (EIM) on 127.0.0.1
	TestProbeE3 string
	// TestOneHost: tests only (security.md 11.1 test_one_host): the platform and the nodes on one host, loopback
	// counts as a LAN address and public candidates need not be seen ones
	TestOneHost bool
	// TestForce: tests only, with TestOneHost: every round that would run runs this strategy (S2, S3, S4, S2B), the
	// callee spraying, the caller opening the sockets (loopback makes no hard NAT: the e2e's way to such rounds)
	TestForce string
	CertFile  string
	KeyFile   string
	DevTLS    bool   // a self-signed certificate made at start (libnpf does not verify TLS: security.md 7.1)
	NoTLS     bool   // plain ws:// (behind a TLS-terminating proxy)
	Domain    string // a certificate for this name from Let's Encrypt (ACME tls-alpn-01 on this listener), renewed by itself
	ACMEEmail string // the ACME account's contact (optional)
	Image     string // the container image the console's relay command names (install.go)
	Admin     string // a first administrator made at start when there is no account (its password logged once)
	Redirect  int    // tests and maintenance: send every login a redirect to this server id
	// TrustProxy: the reverse proxies in front (a WAF, nginx), comma-separated IPs or CIDRs ("" none): a request from
	// one of them is from the address its X-Forwarded-For names (the rightmost not a proxy itself), else X-Real-IP
	TrustProxy string
	// BehindProxy: this machine's own addresses are proxies too (a proxy here may come from any of them: Docker's
	// bridge, the public IP when it connects to a bridge address)
	BehindProxy bool
	// policy
	ShareNeedsOwner bool   // share codes only for a node with an owner account (ycode: yes)
	RelayNeedsOwner bool   // relays only when the callee has an owner account (off: everyone, one free tier)
	Signup          string // the web sign-up (off, invite, open) until the console sets it
	LocalRelayCap   int    // sessions this server relays itself when relay nodes are there to choose (0: only the nodes)
	Log             *log.Logger
}

type Server struct {
	cfg   Config
	keys  *Keys
	store *Store
	log   *log.Logger

	mu      sync.Mutex
	nodes   map[uint64]*Conn   // logged-in node connections by number
	clients map[[32]byte]*Conn // logged-in client connections by key
	calls   map[string]*Call   // by call_id (base64url)
	perIP   map[string]int     // connections not logged in, by source IP
	replace map[uint64][]int64 // a number's replacements in the last hour (clone detection 5.4)

	relayDay   string // the day (UTC, 2006-01-02) relayedDay counts (mu)
	relayedDay int64  // bytes relayed that day by calls that ended (mu)

	relay     *Relay
	probePort int           // E2's port (0: none)
	probeE3   int           // the tests' E3 port (TestProbeE3; 0: none)
	probeE3IP string        // ... and its IP when it names one other than the relay's (a NAT lab's second public IP)
	e3mu      sync.Mutex    // guards e3List and the connections' probeSent, probeSet, probeTimer (a leaf: nothing locked under it)
	e3List    []string      // probee3.go: the eligible relay servers' E3 addresses, by relay server id
	e3Spread  time.Duration // probee3.go: the probe pushes' spread (probePushSpread; e3mu)
	pt        punchTables   // punchhard.go: the callers' hard-side rounds, the ranges seen
	probes    probeStore    // nodes.go: what each host measured
	prefs     prefState     // nodes.go: accounts whose relay choice the last call passed over
	lim       *limits
	web       *web
	quota     *quotas
	pow       *powState
	links     *links // adding a computer by the browser (links.go)
	http      *http.Server
	ln        net.Listener
	done      chan struct{}
}

func New(cfg Config) (*Server, error) {
	if cfg.Log == nil {
		cfg.Log = log.Default()
	}
	tp, err := parseTrustProxy(cfg.TrustProxy)
	if err != nil {
		return nil, err
	}
	if cfg.BehindProxy {
		tp = append(tp, ownAddrs()...)
	}
	trustProxy = tp
	if f := cfg.TestForce; f != "" && (!cfg.TestOneHost || !sprays(f)) {
		return nil, fmt.Errorf("--test-force-strategy %q: S2, S3, S4 or S2B, with --test-one-host", f)
	}
	k, err := LoadKeys(cfg.Data)
	if err != nil {
		return nil, err
	}
	// the models it serves: the missing ones issued once and kept (keys.json), so their configs exist
	models := cfg.Models
	if len(models) == 0 {
		models = []string{"ycode", "yremote"}
	}
	added := false
	for _, m := range models {
		a, err := k.EnsureModel(m)
		if err != nil {
			return nil, err
		}
		added = added || a
	}
	if added {
		if err := k.Save(cfg.Data); err != nil {
			return nil, err
		}
	}
	st, err := OpenStore(cfg.Data)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, keys: k, store: st, log: cfg.Log, nodes: map[uint64]*Conn{},
		clients: map[[32]byte]*Conn{}, calls: map[string]*Call{}, perIP: map[string]int{},
		replace: map[uint64][]int64{}, e3Spread: probePushSpread, lim: newLimits(), quota: newQuotas(), pow: newPow(), links: newLinks(), done: make(chan struct{})}
	if k.ServerList == "" {
		k.SignList()
		if err := k.Save(cfg.Data); err != nil {
			return nil, err
		}
	}
	st.Do(migrateNodes)      // (tiers to plans, free-typed regions into the library: once)
	st.Do(migrateModelTerms) // (the free level's terms for YRemote: once)
	s.relay = newRelay(s)
	s.relay.onBound = s.onRelayBound
	st.Do(func(x *State) bool { s.relay.setLocal(x.Settings.LocalRelay); return false })
	if m, err1 := npf.UnB64N(k.ProbeMaster, 32); err1 == nil {
		if t, err2 := npf.UnB64N(k.TicketSecret, 32); err2 == nil {
			s.relay.nat = newNatProbe(m, t)
		}
	}
	return s, nil
}

func (s *Server) logf(f string, a ...any) { s.log.Printf(f, a...) }
func (s *Server) relayUDP() []string      { return s.keys.RelayUDP }
func (s *Server) relayWS() string         { return s.keys.RelayWS }

// paths of the signaling and the WS relay, from the URLs in keys.json
func pathOf(u, def string) string {
	p, err := url.Parse(u)
	if err != nil || p.Path == "" {
		return def
	}
	return p.Path
}

// Start listens (TCP and UDP) and serves in the background.
func (s *Server) Start() error {
	s.firstAdmin()
	for _, a := range s.cfg.UDPListen {
		if err := s.relay.listenUDP(a); err != nil {
			return err
		}
	}
	if s.cfg.ProbeUDP != "" && s.relay.nat != nil && s.relay.hasUDP() {
		a, err := s.relay.listenProbe(s.cfg.ProbeUDP)
		if err != nil {
			return err
		}
		s.probePort = a.Port
		if s.cfg.TestProbeE3 != "" {
			a3, err := s.relay.listenProbe(s.cfg.TestProbeE3)
			if err != nil {
				return err
			}
			s.probeE3 = a3.Port
			if h, _, err := net.SplitHostPort(s.cfg.TestProbeE3); err == nil {
				if ip := net.ParseIP(h); ip != nil && ip.To4() != nil && !ip.IsUnspecified() {
					s.probeE3IP = ip.String()
				}
			}
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc(pathOf(s.keys.URL, "/sig"), s.serveSig)
	mux.HandleFunc(pathOf(s.keys.RelayWS, "/relay"), s.relay.serveWS)
	mux.HandleFunc("/node", s.relay.serveNode)
	installRoutes(s, mux)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	s.web = newWeb(s)
	s.web.routes(mux)
	s.http = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ErrorLog: s.log}
	ln, err := net.Listen("tcp", s.cfg.Listen)
	if err != nil {
		return err
	}
	switch {
	case s.cfg.NoTLS:
	case s.cfg.Domain != "": // ACME: the challenge answered on this same port (tls-alpn-01), no :80 needed
		m := &autocert.Manager{Prompt: autocert.AcceptTOS, HostPolicy: autocert.HostWhitelist(s.cfg.Domain),
			Cache: autocert.DirCache(filepath.Join(s.cfg.Data, "acme")), Email: s.cfg.ACMEEmail}
		tc := m.TLSConfig()
		tc.MinVersion = tls.VersionTLS12
		ln = tls.NewListener(ln, tc)
	default:
		var cert tls.Certificate
		if s.cfg.CertFile != "" {
			cert, err = tls.LoadX509KeyPair(s.cfg.CertFile, s.cfg.KeyFile)
		} else if s.cfg.DevTLS {
			cert, err = selfSigned()
		} else {
			err = errors.New("TLS: give --domain, --cert and --key, --dev-tls or --no-tls")
		}
		if err != nil {
			ln.Close()
			return err
		}
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	}
	s.ln = ln
	go s.http.Serve(ln)
	go s.sweep()
	s.logf("platform %q: signaling %s, relay ws %s, relay udp %v, NAT probe %v, server key %s", s.keys.Name, s.keys.URL,
		s.keys.RelayWS, s.cfg.UDPListen, s.probeEndpoints(), b64key(s.keys.ServerPub()))
	return nil
}

func (s *Server) Addr() net.Addr { return s.ln.Addr() }

// Stop closes everything (the nodes reconnect to the next one).
func (s *Server) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.http.Shutdown(ctx)
	s.mu.Lock()
	var cs []*Conn
	for _, c := range s.nodes {
		cs = append(cs, c)
	}
	for _, c := range s.clients {
		cs = append(cs, c)
	}
	s.mu.Unlock()
	for _, c := range cs {
		c.close("shutdown")
	}
	s.relay.close()
	close(s.done)
	s.store.Close() // (last: a connection's goroutine finishing now writes nothing)
}

func selfSigned() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "ycode-platform"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(10 * 365 * 24 * time.Hour),
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

var upgrader = websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096,
	CheckOrigin: func(*http.Request) bool { return true }}

// trustProxy: Config.TrustProxy parsed (set by New, read only after)
var trustProxy []*net.IPNet

func parseTrustProxy(list string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, f := range strings.Split(list, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !strings.Contains(f, "/") {
			if ip := net.ParseIP(f); ip != nil && ip.To4() != nil {
				f += "/32"
			} else {
				f += "/128"
			}
		}
		_, n, err := net.ParseCIDR(f)
		if err != nil {
			return nil, fmt.Errorf("--trust-proxy: %q is not an IP or a CIDR", f)
		}
		out = append(out, n)
	}
	return out, nil
}

// ownAddrs: this machine's interface addresses, each a /32 or /128
func ownAddrs() []*net.IPNet {
	as, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []*net.IPNet
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok {
			bits := 128
			if n.IP.To4() != nil {
				bits = 32
			}
			out = append(out, &net.IPNet{IP: n.IP, Mask: net.CIDRMask(bits, bits)})
		}
	}
	return out
}

func trusted(ip net.IP) bool {
	for _, n := range trustProxy {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// remoteIP: the client's address; through a trusted proxy the one it says (X-Forwarded-For from the right: each
// proxy appends who it heard from, so the first address that is not a proxy of ours is the client's; what a client
// puts in the header itself is left of that and not believed), else its X-Real-IP
func remoteIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		h = r.RemoteAddr
	}
	peer := net.ParseIP(h)
	if len(trustProxy) == 0 || peer == nil || !trusted(peer) {
		return h
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(hops[i]))
		if ip == nil {
			break
		}
		if !trusted(ip) {
			return ip.String()
		}
	}
	if ip := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); ip != nil {
		return ip.String()
	}
	return h
}

func isLoopback(ip string) bool {
	p := net.ParseIP(ip)
	return p != nil && p.IsLoopback()
}

// sweep: the periodic work (relay allocations idle, call records of
// finished calls, rate limiters).
func (s *Server) sweep() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-t.C:
		case <-s.done:
			return
		}
		s.relay.sweep()
		if s.relay.nat != nil {
			s.relay.nat.sweep()
		}
		s.keysPush(time.Now())
		s.e3Refresh()
		s.relayKeysPush(time.Now())
		s.callsSweep()
		s.lim.sweep()
		if n++; n%12 == 0 { // once a minute
			s.planCheck()
			s.tokensSweep()
			s.pow.sweep()
			s.links.sweep()
		}
	}
}
