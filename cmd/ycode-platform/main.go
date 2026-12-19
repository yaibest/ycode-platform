// ycode-platform: a self-hostable platform for libnpf 0.9.28 (signaling,
// enrolment, relays, minimal accounts) for ycode's remote mode.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"

	"strings"
	"syscall"

	"ycode-platform/internal/npf"
	"ycode-platform/internal/server"
)

const usage = `ycode-platform: the platform ycode's remote mode reaches hosts through (libnpf 0.9.28)

  ycode-platform serve  --data DIR [--public HOST] [--listen :443] [--udp :3478] [--probe-udp :3479] [TLS] [policy]
        run the platform; with --public and no keys yet in DIR, makes them first (init); the NAT probe
        answers on the UDP relay's port and on --probe-udp
  ycode-platform init   --data DIR --public HOST [--name NAME] [--port 443] [--udp-port 3478]
        make the keys: root, intermediates, vendor, model "ycode", the server's Noise key,
        and the signed server list (DIR/keys.json, 0600)
  ycode-platform serverlist --data DIR [--url wss://...] [--relay-ws wss://...] [--relay-udp IP:PORT,...]
        sign a new server list (a higher serial), after the addresses changed
  ycode-platform config --data DIR [--link]
        the platform config JSON ycode imports (or its ycode://platform/... link)
  ycode-platform model-cred --data DIR [--model ycode]
        the model credential NPFV2... the hosts enrol with
  ycode-platform account add --data DIR --login LOGIN --password PASSWORD [--name NAME] [--admin]
        an account (owner of the hosts that log in to it); --admin: it may use the web console
  ycode-platform relay --join TOKEN --control wss://PLATFORM/node --public HOST [--listen :443] [--udp :3478] [TLS]
        a relay node (the console's Servers page makes the token): it relays sessions the platform puts on it
  ycode-platform account admin --data DIR LOGIN on|off
        give or take the web console (/admin)

TLS: --cert FILE --key FILE, or --dev-tls (a self-signed certificate: libnpf does not
verify TLS, security.md 7.1), --behind-proxy (plain HTTP to a TLS-terminating proxy in front: a WAF,
nginx; the URLs stay wss://; this machine's own addresses count as proxies for X-Forwarded-For, besides
--trust-proxy), or --no-tls (plain ws:// everywhere).
Policy: --share-needs-owner (default true), --relay-needs-owner (default false),
--signup off|invite|open (the web sign-up at first start, default invite; then the console's setting).
The web pages: the users' at /, the console at /admin (an account with --admin).
`

// version: the release's (deploy/build-release.sh: -ldflags "-X main.version=...")
var version = "dev"

// relayImage: the relay server's image the console names by default: a release's own on GHCR (the same version as this
// platform), a local build's "ycode-platform" (its image runs a relay too)
func relayImage() string {
	if version == "dev" || version == "" {
		return "ycode-platform"
	}
	return "ghcr.io/yaibest/ycode-relay:" + strings.TrimPrefix(version, "v")
}

// env: a flag's default from the environment (the container's and the systemd unit's settings)
func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func die(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "ycode-platform: "+f+"\n", a...)
	os.Exit(1)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		serve(os.Args[2:])
	case "init":
		initCmd(os.Args[2:])
	case "serverlist":
		serverlist(os.Args[2:])
	case "config":
		config(os.Args[2:])
	case "model-cred":
		modelCred(os.Args[2:])
	case "account":
		account(os.Args[2:])
	case "relay":
		relayNode(os.Args[2:])
	case "version", "--version":
		fmt.Println(version)
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Print(usage)
		os.Exit(2)
	}
}

type initOpts struct {
	name, public string
	port, udp    int
	noTLS        bool
}

func (o *initOpts) urls() (string, string, []string) {
	scheme := "wss"
	if o.noTLS {
		scheme = "ws"
	}
	host := o.public
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	base := fmt.Sprintf("%s://%s:%d", scheme, host, o.port)
	var udp []string
	if o.udp > 0 {
		if ip := net.ParseIP(o.public); ip != nil && ip.To4() != nil {
			udp = []string{fmt.Sprintf("%s:%d", ip.To4(), o.udp)}
		} else if ips, err := net.LookupIP(o.public); err == nil {
			for _, ip := range ips {
				if ip.To4() != nil {
					udp = append(udp, fmt.Sprintf("%s:%d", ip.To4(), o.udp))
					break
				}
			}
		}
	}
	return base + "/sig", base + "/relay", udp
}

func makeKeys(dir string, o *initOpts) *server.Keys {
	if err := os.MkdirAll(dir, 0700); err != nil {
		die("%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "keys.json")); err == nil {
		die("%s/keys.json exists: a platform is there already", dir)
	}
	sig, relay, udp := o.urls()
	k, err := server.GenerateKeys(o.name, sig, relay, udp)
	if err != nil {
		die("%v", err)
	}
	k.SignList()
	if err := k.Save(dir); err != nil {
		die("%v", err)
	}
	fmt.Fprintf(os.Stderr, "platform %q made in %s: signaling %s, relay %s %v\n", o.name, dir, sig, relay, udp)
	return k
}

func initFlags(fs *flag.FlagSet, o *initOpts) {
	fs.StringVar(&o.name, "name", "ycode platform", "the platform's name (shown in ycode)")
	fs.StringVar(&o.public, "public", env("YCP_PUBLIC", ""), "the host name or IP the nodes reach this server at (YCP_PUBLIC)")
	fs.IntVar(&o.port, "port", 443, "the public TCP port (signaling and the WS relay)")
	fs.IntVar(&o.udp, "udp-port", 3478, "the public UDP port of the relay (0: no UDP relay)")
}

func initCmd(args []string) {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	dir := fs.String("data", "", "the data directory")
	var o initOpts
	initFlags(fs, &o)
	fs.BoolVar(&o.noTLS, "no-tls", false, "the URLs are ws:// (a TLS proxy in front)")
	fs.Parse(args)
	if *dir == "" || o.public == "" {
		die("init needs --data and --public")
	}
	makeKeys(*dir, &o)
}

func serve(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	var cfg server.Config
	var o initOpts
	fs.StringVar(&cfg.Data, "data", "", "the data directory")
	fs.StringVar(&cfg.Listen, "listen", ":443", "the TCP address to listen on (WSS: signaling, WS relay)")
	udp := fs.String("udp", "", "UDP relay addresses to listen on, comma-separated (default :UDP-PORT when the keys name a UDP relay; \"-\": none)")
	probe := fs.String("probe-udp", env("YCP_PROBE_UDP", ":3479"), "the NAT probe's second port (E2; the first is the UDP relay's): the UDP address to listen on (\"-\": none; YCP_PROBE_UDP)")
	fs.StringVar(&cfg.CertFile, "cert", "", "TLS certificate (PEM)")
	fs.StringVar(&cfg.KeyFile, "key", "", "TLS key (PEM)")
	fs.BoolVar(&cfg.DevTLS, "dev-tls", env("YCP_DEV_TLS", "") == "1", "a self-signed TLS certificate (YCP_DEV_TLS=1)")
	fs.BoolVar(&cfg.NoTLS, "no-tls", env("YCP_NO_TLS", "") == "1", "plain ws:// everywhere: listened and in the URLs (a test, or a proxy that passes TCP; YCP_NO_TLS=1)")
	behind := fs.Bool("behind-proxy", env("YCP_BEHIND_PROXY", "") == "1", "behind a TLS-terminating proxy (a WAF, nginx): listens in plain HTTP, the URLs made at first start are wss:// on --port (YCP_BEHIND_PROXY=1)")
	fs.IntVar(&cfg.Redirect, "redirect", 0, "tests, maintenance: tell every node logging in to move to this server id")
	fs.BoolVar(&cfg.ShareNeedsOwner, "share-needs-owner", true, "share codes only for hosts with an owner account")
	fs.BoolVar(&cfg.RelayNeedsOwner, "relay-needs-owner", false, "relays only to hosts with an owner account")
	fs.StringVar(&cfg.Signup, "signup", "invite", "web sign-up when the console has not set it: off, invite, open")
	fs.StringVar(&cfg.Domain, "domain", env("YCP_DOMAIN", ""), "a certificate for this name from Let's Encrypt, renewed by itself (YCP_DOMAIN; implies --public)")
	fs.StringVar(&cfg.ACMEEmail, "acme-email", env("YCP_ACME_EMAIL", ""), "the Let's Encrypt account's contact (optional)")
	fs.StringVar(&cfg.Admin, "admin", env("YCP_ADMIN", ""), "with no account yet: make this administrator, its password logged once (YCP_ADMIN)")
	fs.StringVar(&cfg.Image, "image", env("YCP_IMAGE", relayImage()), "the container image the console's relay command names")
	fs.StringVar(&cfg.TrustProxy, "trust-proxy", env("YCP_TRUST_PROXY", ""), "the reverse proxies in front (a WAF, nginx): IPs or CIDRs, comma-separated; their X-Forwarded-For names the client (YCP_TRUST_PROXY)")
	fs.StringVar(&cfg.TestProbeE3, "test-probe-e3", "", "TESTS ONLY: a third NAT probe endpoint on this host (UDP address), until relay nodes give E3")
	fs.BoolVar(&cfg.TestOneHost, "test-one-host", false, "TESTS ONLY: the platform and the nodes on one host: loopback candidates count as LAN ones")
	fs.StringVar(&cfg.TestForce, "test-force-strategy", "", "TESTS ONLY, with --test-one-host: every round runs this strategy (S2, S3, S4, S2B), the callee spraying")
	models := fs.String("models", env("YCP_MODELS", "ycode,yremote"), "the models served, comma-separated: a missing one's credential is issued at the start (YCP_MODELS)")
	fs.IntVar(&cfg.LocalRelayCap, "relay-capacity", 1000, "sessions this server relays itself when relay nodes are there to choose from (0: only the nodes)")
	initFlags(fs, &o)
	fs.Parse(args)
	if cfg.Data == "" {
		die("serve needs --data")
	}
	o.noTLS = cfg.NoTLS
	if *behind { // (the proxy has the certificate: clients still speak wss:// to it)
		cfg.NoTLS, o.noTLS = true, false
	}
	if cfg.Domain != "" && o.public == "" {
		o.public = cfg.Domain
	}
	if _, err := os.Stat(filepath.Join(cfg.Data, "keys.json")); os.IsNotExist(err) {
		if o.public == "" {
			die("no keys in %s: give --public HOST to make them (or run init)", cfg.Data)
		}
		makeKeys(cfg.Data, &o)
	}
	if *probe != "-" {
		cfg.ProbeUDP = *probe
	}
	cfg.BehindProxy = *behind
	cfg.Models = strings.Split(*models, ",")
	if *udp == "-" {
		cfg.UDPListen = nil
	} else if *udp != "" {
		cfg.UDPListen = strings.Split(*udp, ",")
	} else if k, err := server.LoadKeys(cfg.Data); err == nil && len(k.RelayUDP) > 0 {
		_, p, _ := net.SplitHostPort(k.RelayUDP[0])
		cfg.UDPListen = []string{":" + p}
	}
	cfg.Log = log.New(os.Stderr, "", log.LstdFlags|log.Lmicroseconds)
	s, err := server.New(cfg)
	if err != nil {
		die("%v", err)
	}
	if err := s.Start(); err != nil {
		die("%v", err)
	}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
	s.Stop()
}

func serverlist(args []string) {
	fs := flag.NewFlagSet("serverlist", flag.ExitOnError)
	dir := fs.String("data", "", "the data directory")
	url := fs.String("url", "", "the signaling URL (wss://HOST:PORT/sig)")
	ws := fs.String("relay-ws", "", "the WS relay URL")
	udp := fs.String("relay-udp", "", "the UDP relay's public addresses, comma-separated (\"-\": none)")
	fs.Parse(args)
	k, err := server.LoadKeys(*dir)
	if err != nil {
		die("%v", err)
	}
	if *url != "" {
		k.URL = *url
	}
	if *ws != "" {
		k.RelayWS = *ws
	}
	if *udp == "-" {
		k.RelayUDP = nil
	} else if *udp != "" {
		k.RelayUDP = strings.Split(*udp, ",")
	}
	k.SignList()
	if err := k.Save(*dir); err != nil {
		die("%v", err)
	}
	fmt.Printf("server list serial %d signed (restart serve to hand it out)\n", k.ListSerial)
}

func config(args []string) {
	fs := flag.NewFlagSet("config", flag.ExitOnError)
	dir := fs.String("data", "", "the data directory")
	link := fs.Bool("link", false, "print the ycode://platform/... link instead")
	model := fs.String("model", "ycode", "the model a host enrols as (ycode, yremote)")
	fs.Parse(args)
	k, err := server.LoadKeys(*dir)
	if err != nil {
		die("%v", err)
	}
	c, err := k.ConfigFor(*model)
	if err != nil {
		die("%v", err)
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if *link {
		cb, _ := json.Marshal(c)
		fmt.Println("ycode://platform/" + npf.B64(cb))
		return
	}
	fmt.Println(string(b))
}

func modelCred(args []string) {
	fs := flag.NewFlagSet("model-cred", flag.ExitOnError)
	dir := fs.String("data", "", "the data directory")
	model := fs.String("model", "ycode", "the model")
	fs.Parse(args)
	k, err := server.LoadKeys(*dir)
	if err != nil {
		die("%v", err)
	}
	s, err := k.ModelCred(*model)
	if err != nil {
		die("%v", err)
	}
	fmt.Println(s)
}

func account(args []string) {
	if len(args) >= 1 && args[0] == "admin" { // account admin --data DIR LOGIN on|off
		fs := flag.NewFlagSet("account admin", flag.ExitOnError)
		dir := fs.String("data", "", "the data directory")
		fs.Parse(args[1:])
		if fs.NArg() != 2 || (fs.Arg(1) != "on" && fs.Arg(1) != "off") {
			die("account admin --data DIR LOGIN on|off")
		}
		if err := server.SetAdmin(*dir, fs.Arg(0), fs.Arg(1) == "on"); err != nil {
			die("%v", err)
		}
		fmt.Printf("%s: admin %s\n", fs.Arg(0), fs.Arg(1))
		return
	}
	if len(args) < 1 || args[0] != "add" {
		die("account add --data DIR --login LOGIN --password PASSWORD [--name NAME] [--admin]\n  account admin --data DIR LOGIN on|off")
	}
	fs := flag.NewFlagSet("account add", flag.ExitOnError)
	dir := fs.String("data", "", "the data directory")
	login := fs.String("login", "", "the login name (an email address, a name)")
	pw := fs.String("password", "", "the password (8 characters at least)")
	name := fs.String("name", "", "the display name")
	admin := fs.Bool("admin", false, "may use the web console (/admin)")
	fs.Parse(args[1:])
	id, err := server.AddAccount(*dir, *login, *name, *pw, *admin)
	if err != nil {
		die("%v", err)
	}
	fmt.Println("account " + id)
}

func relayNode(args []string) {
	fs := flag.NewFlagSet("relay", flag.ExitOnError)
	var c server.NodeConfig
	udp := fs.String("udp", ":3478", "UDP addresses to listen on, comma-separated (\"-\": no UDP relay)")
	fs.StringVar(&c.Join, "join", env("YCP_JOIN", ""), "the join token from the console (YCP_JOIN: better than the command line, which others see)")
	fs.StringVar(&c.Control, "control", env("YCP_CONTROL", ""), "the platform's node endpoint (wss://HOST:PORT/node; YCP_CONTROL)")
	fs.StringVar(&c.Public, "public", env("YCP_PUBLIC", ""), "this node's host name or IPv4 address, as devices reach it (YCP_PUBLIC)")
	fs.StringVar(&c.Listen, "listen", ":443", "the TCP address of the WS relay")
	fs.IntVar(&c.TCPPort, "port", 443, "the public TCP port")
	fs.IntVar(&c.UDPPort, "udp-port", 3478, "the public UDP port")
	fs.StringVar(&c.CertFile, "cert", "", "TLS certificate (PEM)")
	fs.StringVar(&c.KeyFile, "key", "", "TLS key (PEM)")
	fs.BoolVar(&c.DevTLS, "dev-tls", false, "a self-signed TLS certificate")
	fs.BoolVar(&c.NoTLS, "no-tls", false, "plain ws:// (behind a TLS proxy)")
	fs.StringVar(&c.Region, "region", env("YCP_REGION", ""), "a region label shown in the console (YCP_REGION)")
	fs.IntVar(&c.Capacity, "capacity", 1000, "sessions this node takes")
	fs.Parse(args)
	if c.Join == "" || c.Control == "" || c.Public == "" {
		die("relay needs --join, --control and --public")
	}
	if *udp != "-" && *udp != "" {
		c.UDP = strings.Split(*udp, ",")
	}
	c.Version = "ycode-platform"
	c.Log = log.New(os.Stderr, "", log.LstdFlags|log.Lmicroseconds)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := server.RunRelayNode(ctx, c); err != nil {
		die("%v", err)
	}
}
