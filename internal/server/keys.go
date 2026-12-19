package server

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"ycode-platform/internal/npf"
)

// Keys is a platform's key material (DATA/keys.json, 0600). Every key is a
// 32-byte seed in base64url; the Ed25519 key of a seed is libnpf's identity
// derivation (security.md 3.1), the X25519 one too (the server's Noise key).
//
//	root          signs the intermediates only (keep a copy offline)
//	issuer        intermediate (type 1) with perms node and client
//	              certificates, server list, grants: online, the server signs
//	              node certificates, account certificates and server lists
//	vendor_issuer intermediate that may sign vendor certificates (type 6)
//	vendor        the vendor certificate (vendor_id 1) that signs models
//	model         the model certificate "ycode" and its seed: the model
//	              credential NPFV2... every host enrols with
//	server        the signaling server's Noise static key (dh_pub in the list)
//	probe_master  the NAT probe's day keys derive from it (nat-traversal.md 6.4)
//	ticket_secret the probe tickets' and address proofs' MAC key
type Keys struct {
	Name          string   `json:"name"`
	Root          string   `json:"root"`
	Issuer        string   `json:"issuer"`
	IssuerCert    string   `json:"issuer_cert"`
	VendorIssuer  string   `json:"vendor_issuer"`
	VendorIssuerC string   `json:"vendor_issuer_cert"`
	Vendor        string   `json:"vendor"`
	VendorCert    string   `json:"vendor_cert"`
	VendorID      uint32   `json:"vendor_id"`
	Models        []Model  `json:"models"`
	Server        string   `json:"server"`
	ProbeMaster   string   `json:"probe_master"`
	TicketSecret  string   `json:"ticket_secret"`
	ServerID      int      `json:"server_id"`
	URL           string   `json:"url"`       // the signaling URL in the server list (wss://host:port/sig)
	RelayWS       string   `json:"relay_ws"`  // the WS relay's URL given in allocations
	RelayUDP      []string `json:"relay_udp"` // the UDP relay's public addresses (IPv4:port)
	ListSerial    int64    `json:"list_serial"`
	ServerList    string   `json:"server_list"` // the signed list now (base64url)

	root, issuer, vendorIssuer, vendor, server *npf.Identity
}

// Model is one registered model credential (security.md 4.1: the platform's
// registration is what enrolment checks).
type Model struct {
	Name      string `json:"name"`
	ProductID uint32 `json:"product_id"`
	Seed      string `json:"seed"`
	Cert      string `json:"cert"`
	Disabled  bool   `json:"disabled,omitempty"`
	Quota     int    `json:"quota,omitempty"` // registrations in all, 0 no limit
}

func seedStr() string {
	var s [32]byte
	npf.Random(s[:])
	return npf.B64(s[:])
}

func idOf(s string) (*npf.Identity, error) {
	b, err := npf.UnB64N(s, 32)
	if err != nil {
		return nil, err
	}
	return npf.IdentityFromSeed(b), nil
}

const certYears = 30

// GenerateKeys makes a new platform: root, intermediates, vendor, model
// "ycode", server key.
func GenerateKeys(name, url, relayWS string, relayUDP []string) (*Keys, error) {
	k := &Keys{Name: name, Root: seedStr(), Issuer: seedStr(), VendorIssuer: seedStr(), Vendor: seedStr(),
		Server: seedStr(), ProbeMaster: seedStr(), TicketSecret: seedStr(), ServerID: 1, URL: url, RelayWS: relayWS, RelayUDP: relayUDP, VendorID: 1}
	if err := k.init(); err != nil {
		return nil, err
	}
	now := uint32(time.Now().Unix())
	till := now + certYears*365*86400
	ic := &npf.Cert{Type: npf.CertIntermediate, Serial: 1, Subject: 1, NotBefore: now - 86400, NotAfter: till,
		Perms: 1<<npf.CertNode | 1<<npf.CertClient | npf.PermServerList | npf.PermGrant}
	ic.SignPub = k.issuer.SignPub
	k.IssuerCert = npf.B64(ic.Sign(k.root.SignSK))
	vi := &npf.Cert{Type: npf.CertIntermediate, Serial: 2, Subject: 2, NotBefore: now - 86400, NotAfter: till,
		Perms: 1 << npf.CertVendor}
	vi.SignPub = k.vendorIssuer.SignPub
	k.VendorIssuerC = npf.B64(vi.Sign(k.root.SignSK))
	vc := &npf.Cert{Type: npf.CertVendor, Serial: 3, Subject: uint64(k.VendorID), NotBefore: now - 86400, NotAfter: till,
		Vendor: k.VendorID, Perms: 1 << npf.CertModel}
	vc.SignPub = k.vendor.SignPub
	k.VendorCert = npf.B64(vc.Sign(k.vendorIssuer.SignSK))
	if err := k.AddModel("ycode", 1); err != nil {
		return nil, err
	}
	return k, nil
}

// AddModel issues a model credential (type 2) under the vendor certificate.
func (k *Keys) AddModel(name string, product uint32) error {
	for _, m := range k.Models {
		if m.Name == name || m.ProductID == product {
			return fmt.Errorf("model %q or product %d exists", name, product)
		}
	}
	seed := seedStr()
	mid, _ := idOf(seed)
	now := uint32(time.Now().Unix())
	mc := &npf.Cert{Type: npf.CertModel, Serial: uint64(product), Subject: uint64(k.VendorID) | uint64(product)<<32,
		NotBefore: now - 86400, NotAfter: now + certYears*365*86400, Vendor: k.VendorID, Product: product,
		Reg: uint64(product)}
	mc.SignPub = mid.SignPub
	k.Models = append(k.Models, Model{Name: name, ProductID: product, Seed: seed, Cert: npf.B64(mc.Sign(k.vendor.SignSK))})
	return nil
}

// EnsureModel issues the model's credential when the keys have none by that name (the next product id): true when it
// did (the keys need saving). The platform serves every model it names (Config.Models: ycode and yremote).
func (k *Keys) EnsureModel(name string) (bool, error) {
	var top uint32
	for _, m := range k.Models {
		if m.Name == name {
			return false, nil
		}
		if m.ProductID > top {
			top = m.ProductID
		}
	}
	if err := k.AddModel(name, top+1); err != nil {
		return false, err
	}
	return true, nil
}

// HasModel: the keys carry this model's credential
func (k *Keys) HasModel(name string) bool {
	for _, m := range k.Models {
		if m.Name == name {
			return true
		}
	}
	return false
}

func (k *Keys) init() error {
	var err error
	for _, p := range []struct {
		s  string
		id **npf.Identity
	}{{k.Root, &k.root}, {k.Issuer, &k.issuer}, {k.VendorIssuer, &k.vendorIssuer}, {k.Vendor, &k.vendor}, {k.Server, &k.server}} {
		if *p.id, err = idOf(p.s); err != nil {
			return errors.New("keys.json: a bad key")
		}
	}
	return nil
}

func LoadKeys(dir string) (*Keys, error) {
	b, err := os.ReadFile(filepath.Join(dir, "keys.json"))
	if err != nil {
		return nil, err
	}
	k := &Keys{}
	if err := json.Unmarshal(b, k); err != nil {
		return nil, fmt.Errorf("keys.json: %v", err)
	}
	if err := k.init(); err != nil {
		return nil, err
	}
	// the NAT probe's secrets (added 2026-12-16): a keys.json from before gets them now
	if k.ProbeMaster == "" || k.TicketSecret == "" {
		if k.ProbeMaster == "" {
			k.ProbeMaster = seedStr()
		}
		if k.TicketSecret == "" {
			k.TicketSecret = seedStr()
		}
		if err := k.Save(dir); err != nil {
			return nil, err
		}
	}
	return k, nil
}

func (k *Keys) Save(dir string) error {
	b, err := json.MarshalIndent(k, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, "keys.json"), b, 0600)
}

func writeFileAtomic(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	sameOwner(tmp, path)
	return os.Rename(tmp, path)
}

func (k *Keys) RootPub() [32]byte            { return k.root.SignPub }
func (k *Keys) ServerPub() [32]byte          { return k.server.DhPub }
func (k *Keys) ServerDH() []byte             { return k.server.DhSK[:] }
func (k *Keys) IssuerSK() ed25519.PrivateKey { return k.issuer.SignSK }
func (k *Keys) IssuerPub() [32]byte          { return k.issuer.SignPub }

func (k *Keys) IssuerCertBytes() []byte {
	b, _ := npf.UnB64(k.IssuerCert)
	return b
}

func (k *Keys) VendorIssuerCertBytes() []byte {
	b, _ := npf.UnB64(k.VendorIssuerC)
	return b
}

// ModelCred is model name's credential string (NPFV2...).
func (k *Keys) ModelCred(name string) (string, error) {
	for _, m := range k.Models {
		if m.Name == name {
			vc, _ := npf.UnB64(k.VendorCert)
			mc, _ := npf.UnB64(m.Cert)
			seed, _ := npf.UnB64(m.Seed)
			return npf.ModelCredential(vc, mc, seed), nil
		}
	}
	return "", fmt.Errorf("no model %q", name)
}

// ServerListJSON is the payload signed: one server (multi-server: later).
type listServer struct {
	ID     int      `json:"id"`
	Prio   int      `json:"prio"`
	Weight int      `json:"weight"`
	Kind   string   `json:"kind"`
	WS     []string `json:"ws"`
	DhPub  string   `json:"dh_pub"`
	Relay  bool     `json:"relay"`
}

type listPayload struct {
	Serial  int64        `json:"serial"`
	Issued  int64        `json:"issued"`
	Expires int64        `json:"expires"`
	Full    bool         `json:"full"`
	Servers []listServer `json:"servers"`
}

// SignList signs a new server list: serial = now, above the last one
// (security.md 7.5: the nodes take only a higher serial).
func (k *Keys) SignList() []byte {
	now := time.Now().Unix()
	serial := now
	if serial <= k.ListSerial {
		serial = k.ListSerial + 1
	}
	k.ListSerial = serial
	p := listPayload{Serial: serial, Issued: now, Expires: now + 30*86400, Full: true,
		Servers: []listServer{{ID: k.ServerID, Prio: 1, Weight: 10, Kind: "direct", WS: []string{k.URL},
			DhPub: npf.B64(k.server.DhPub[:]), Relay: true}}}
	pl, _ := json.Marshal(p)
	blob := npf.SignBlob(k.IssuerCertBytes(), k.issuer.SignSK, npf.PermServerList, pl)
	k.ServerList = npf.B64(blob)
	return blob
}

func (k *Keys) ServerListBytes() []byte {
	b, _ := npf.UnB64(k.ServerList)
	return b
}

// PlatformConfig is the one file ycode imports on the host and on the
// device (CONTRACT.md "The platform config").
type PlatformConfig struct {
	Format     string   `json:"format"`
	Name       string   `json:"name"`
	Roots      []string `json:"roots"`
	ServerList string   `json:"serverlist"`
	ListSerial int64    `json:"serverlist_serial"`
	ModelCred  string   `json:"model_cred"`
	Model      string   `json:"model"`
	ServerURL  string   `json:"server_url"`
	ServerPub  string   `json:"server_pub"`
}

func (k *Keys) Config() (*PlatformConfig, error) { return k.ConfigFor("ycode") }

// ConfigFor: the config a host of this model enrols with (its model credential and name); a device ignores both
func (k *Keys) ConfigFor(model string) (*PlatformConfig, error) {
	cred, err := k.ModelCred(model)
	if err != nil {
		return nil, err
	}
	rp := k.root.SignPub
	sp := k.server.DhPub
	return &PlatformConfig{Format: "ycode-platform/1", Name: k.Name, Roots: []string{npf.B64(rp[:])},
		ServerList: k.ServerList, ListSerial: k.ListSerial, ModelCred: cred, Model: model,
		ServerURL: k.URL, ServerPub: npf.B64(sp[:])}, nil
}
