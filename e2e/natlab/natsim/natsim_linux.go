//go:build linux

// natsim: a small userspace NAT for the NAT lab (e2e/natlab/run.sh), for the behaviours Linux's own NAT does not
// have: sequential allocation, port blocks, endpoint-independent filtering (EIF) and address-dependent filtering
// (ADF) with any mapping. It runs in a router namespace: the LAN's UDP comes to it on a TUN device (policy routing:
// `ip rule add iif <lan> ipproto udp lookup 100`, table 100's default route the TUN), each mapping is a UDP socket of
// its own on the router's public address (so the kernel does the rest), and what comes back, when the filter lets
// it, goes to the LAN host through the TUN again. TCP (the signaling) goes through the kernel's MASQUERADE.
//
//	natsim -tun nat0 -wan 203.0.113.10 -map apdm -alloc seq -delta 1 -filter apdf -stats /tmp/ra.json
//
// Mapping: eim (by the inside address), adm (and the destination IP), apdm (and the destination port).
// Allocation: preserve (the inside port when free), seq (the last + delta), block (random in -block lo-hi), random.
// Filter: eif (anyone), adf (an IP the mapping sent to), apdf (an IP:port it sent to).
// A datagram the filter lets in binds its source to that mapping (as a conntrack NAT's session does): the inside
// host's replies to it leave from the same mapping, under ADM / APDM too (nat-traversal.md 7.5's S4 relies on it).
// -block-other lo-hi: a port block toward every destination but the -near ones (a carrier NAT with a block per
// destination: the platform measures one block, the peer gets ports of another; nat-traversal.md 7.3, 7.8).
// -stats: a JSON file of the counters, written every 200 ms; SIGUSR1 sets "created" and "filtered" back to 0.
package main

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	mappingsMax = 16384             // mappings at once; past it a new flow's packet is dropped (counted)
	sentMax     = 65536             // destinations a mapping remembers for its filter; past it no more (their replies dropped)
	idleMax     = 120 * time.Second // a mapping unused this long goes (its socket closed)
	pktMax      = 2048
)

type mapping struct {
	key    string
	keys   []string // its other keys: the sources the filter let in (bound to it), at most sentMax
	inIP   net.IP
	inPort int
	port   int
	conn   *net.UDPConn
	mu     sync.Mutex
	sent   map[string]bool
	last   time.Time
}

type nat struct {
	mu       sync.Mutex
	tun      *os.File
	tmu      sync.Mutex
	wan      net.IP
	mapMode  string
	alloc    string
	delta    int
	lo, hi   int
	olo, ohi int             // -block-other's (0: none)
	near     map[string]bool // the destinations that get -block
	filter   string
	byKey    map[string]*mapping
	taken    map[int]bool
	next     int
	created  int
	filtered int
	dropped  int
}

func main() {
	tun := flag.String("tun", "nat0", "the TUN device")
	wan := flag.String("wan", "", "the router's public IPv4")
	mapMode := flag.String("map", "eim", "eim, adm, apdm")
	alloc := flag.String("alloc", "preserve", "preserve, seq, block, random")
	delta := flag.Int("delta", 1, "seq's step")
	block := flag.String("block", "20000-20511", "block's ports")
	filter := flag.String("filter", "apdf", "eif, adf, apdf")
	other := flag.String("block-other", "", "block's ports toward destinations not in -near (none: -block toward all)")
	near := flag.String("near", "203.0.113.1,203.0.113.2", "the destinations -block is for when -block-other is given")
	stats := flag.String("stats", "", "the counters' JSON file")
	flag.Parse()
	n := &nat{wan: net.ParseIP(*wan).To4(), mapMode: *mapMode, alloc: *alloc, delta: *delta, filter: *filter,
		byKey: map[string]*mapping{}, taken: map[int]bool{}}
	if n.wan == nil {
		log.Fatal("natsim: -wan")
	}
	if lo, hi, ok := strings.Cut(*block, "-"); ok {
		n.lo, _ = strconv.Atoi(lo)
		n.hi, _ = strconv.Atoi(hi)
	}
	if n.lo < 1024 || n.hi < n.lo || n.hi > 65535 {
		log.Fatal("natsim: -block lo-hi within 1024-65535")
	}
	n.near = map[string]bool{}
	for _, x := range strings.Split(*near, ",") {
		n.near[strings.TrimSpace(x)] = true
	}
	if lo, hi, ok := strings.Cut(*other, "-"); ok {
		n.olo, _ = strconv.Atoi(lo)
		n.ohi, _ = strconv.Atoi(hi)
		if n.olo < 1024 || n.ohi < n.olo || n.ohi > 65535 {
			log.Fatal("natsim: -block-other lo-hi within 1024-65535")
		}
	}
	n.next = 20000 + rand.Intn(20000)
	f, err := openTun(*tun)
	if err != nil {
		log.Fatalf("natsim: %v", err)
	}
	n.tun = f
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGUSR1)
	go func() {
		for range ch {
			n.mu.Lock()
			n.created, n.filtered = 0, 0
			n.mu.Unlock()
		}
	}()
	if *stats != "" {
		go n.writeStats(*stats)
	}
	go n.reap()
	log.Printf("natsim on %s: %s, map %s, alloc %s (delta %d, block %d-%d), filter %s", *tun, n.wan, n.mapMode, n.alloc, n.delta, n.lo, n.hi, n.filter)
	buf := make([]byte, pktMax)
	for {
		k, err := f.Read(buf)
		if err != nil {
			log.Fatalf("natsim: tun: %v", err)
		}
		n.out(buf[:k])
	}
}

func openTun(name string) (*os.File, error) {
	const tunsetiff, iffTun, iffNoPI = 0x400454ca, 0x0001, 0x1000
	f, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	var ifr [40]byte
	copy(ifr[:15], name)
	binary.LittleEndian.PutUint16(ifr[16:], iffTun|iffNoPI)
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), tunsetiff, uintptr(unsafe.Pointer(&ifr[0]))); e != 0 {
		f.Close()
		return nil, fmt.Errorf("TUNSETIFF %s: %v", name, e)
	}
	return f, nil
}

// out: a LAN host's UDP datagram (an IPv4 packet from the TUN), sent from its mapping
func (n *nat) out(p []byte) {
	if len(p) < 28 || p[0]>>4 != 4 || p[9] != 17 {
		return
	}
	ihl := int(p[0]&15) * 4
	if ihl < 20 || len(p) < ihl+8 || binary.BigEndian.Uint16(p[6:])&0x3fff != 0 { // (no fragments)
		return
	}
	src, dst := net.IP(append([]byte(nil), p[12:16]...)), net.IP(append([]byte(nil), p[16:20]...))
	u := p[ihl:]
	sp, dp := int(binary.BigEndian.Uint16(u)), int(binary.BigEndian.Uint16(u[2:]))
	ul := int(binary.BigEndian.Uint16(u[4:]))
	if ul < 8 || ul > len(u) {
		return
	}
	payload := u[8:ul]
	key := n.key(src, sp, dst, dp)
	n.mu.Lock()
	m := n.byKey[key]
	if m == nil {
		m = n.newMapping(key, src, sp, dst)
	}
	n.mu.Unlock()
	if m == nil {
		return
	}
	to := &net.UDPAddr{IP: dst, Port: dp}
	m.mu.Lock()
	m.last = time.Now()
	if k := n.filterKey(to); k != "" && len(m.sent) < sentMax {
		m.sent[k] = true
	}
	m.mu.Unlock()
	m.conn.WriteToUDP(payload, to)
}

// key: the mapping a flow from the inside (ip, port) to (dst, dport) uses
func (n *nat) key(ip net.IP, port int, dst net.IP, dport int) string {
	k := ip.String() + ":" + strconv.Itoa(port)
	switch n.mapMode {
	case "adm":
		k += ">" + dst.String()
	case "apdm":
		k += ">" + dst.String() + ":" + strconv.Itoa(dport)
	}
	return k
}

func (n *nat) filterKey(a *net.UDPAddr) string {
	switch n.filter {
	case "adf":
		return a.IP.String()
	case "apdf":
		return a.String()
	}
	return ""
}

// newMapping: a new external port for key, by the allocation (n.mu held); nil none
func (n *nat) newMapping(key string, in net.IP, inPort int, dst net.IP) *mapping {
	if len(n.byKey) >= mappingsMax {
		n.dropped++
		return nil
	}
	for try := 0; try < 64; try++ {
		var port int
		switch n.alloc {
		case "preserve":
			port = inPort
			if try > 0 || n.taken[port] {
				port = 1024 + rand.Intn(65536-1024)
			}
		case "seq":
			port = n.next
			n.next += n.delta
			if n.next > 65535 {
				n.next = 1024 + (n.next - 65536)
			}
		case "block":
			if n.olo != 0 && !n.near[dst.String()] {
				port = n.olo + rand.Intn(n.ohi-n.olo+1)
			} else {
				port = n.lo + rand.Intn(n.hi-n.lo+1)
			}
		default:
			port = 1024 + rand.Intn(65536-1024)
		}
		if n.taken[port] {
			continue
		}
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: n.wan, Port: port})
		if err != nil {
			n.taken[port] = true // (in use by someone else: skipped from now on)
			continue
		}
		m := &mapping{key: key, inIP: in, inPort: inPort, port: port, conn: c, sent: map[string]bool{}, last: time.Now()}
		n.byKey[key] = m
		n.taken[port] = true
		n.created++
		go n.in(m)
		return m
	}
	n.dropped++
	return nil
}

// in: what comes to a mapping's port: to the LAN host when the filter lets it
func (n *nat) in(m *mapping) {
	buf := make([]byte, pktMax)
	for {
		k, from, err := m.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		from.IP = from.IP.To4()
		if from.IP == nil {
			continue
		}
		m.mu.Lock()
		ok := n.filter == "eif" || m.sent[n.filterKey(from)]
		if ok {
			m.last = time.Now()
		}
		m.mu.Unlock()
		if !ok {
			n.mu.Lock()
			n.filtered++
			n.mu.Unlock()
			continue
		}
		if n.mapMode != "eim" { // the session the filter let in: the replies to it leave from this mapping
			k := n.key(m.inIP, m.inPort, from.IP, from.Port)
			n.mu.Lock()
			if _, there := n.byKey[k]; !there && len(m.keys) < sentMax {
				n.byKey[k] = m
				m.keys = append(m.keys, k)
				m.mu.Lock()
				if fk := n.filterKey(from); fk != "" {
					m.sent[fk] = true
				}
				m.mu.Unlock()
			}
			n.mu.Unlock()
		}
		n.toLAN(from, m.inIP, m.inPort, buf[:k])
	}
}

// toLAN: an IPv4/UDP packet from -> (ip, port) into the TUN (the UDP checksum 0: none, allowed over IPv4)
func (n *nat) toLAN(from *net.UDPAddr, ip net.IP, port int, payload []byte) {
	p := make([]byte, 28+len(payload))
	p[0], p[8], p[9] = 0x45, 64, 17
	binary.BigEndian.PutUint16(p[2:], uint16(len(p)))
	copy(p[12:16], from.IP)
	copy(p[16:20], ip.To4())
	var sum uint32
	for i := 0; i < 20; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(p[i:]))
	}
	for sum > 0xffff {
		sum = sum>>16 + sum&0xffff
	}
	binary.BigEndian.PutUint16(p[10:], ^uint16(sum))
	binary.BigEndian.PutUint16(p[20:], uint16(from.Port))
	binary.BigEndian.PutUint16(p[22:], uint16(port))
	binary.BigEndian.PutUint16(p[24:], uint16(8+len(payload)))
	copy(p[28:], payload)
	n.tmu.Lock()
	n.tun.Write(p)
	n.tmu.Unlock()
}

// reap: mappings idle past idleMax go
func (n *nat) reap() {
	for range time.Tick(5 * time.Second) {
		now := time.Now()
		n.mu.Lock()
		for k, m := range n.byKey {
			m.mu.Lock()
			idle := now.Sub(m.last) > idleMax
			m.mu.Unlock()
			if idle && k == m.key {
				m.conn.Close()
				delete(n.byKey, k)
				for _, x := range m.keys {
					delete(n.byKey, x)
				}
				delete(n.taken, m.port)
			}
		}
		n.mu.Unlock()
	}
}

func (n *nat) writeStats(path string) {
	for range time.Tick(200 * time.Millisecond) {
		n.mu.Lock()
		b, _ := json.Marshal(map[string]int{"created": n.created, "keys": len(n.byKey), "filtered": n.filtered, "dropped": n.dropped})
		n.mu.Unlock()
		os.WriteFile(path+".tmp", b, 0644)
		os.Rename(path+".tmp", path)
	}
}
