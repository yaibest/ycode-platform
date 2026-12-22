package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Store is the platform's state in DATA/state.json, written whole (a
// temporary file renamed) after each change. Enough for one server and
// thousands of nodes; call records go to DATA/calls.jsonl, one per line.
type Store struct {
	mu    sync.Mutex
	path  string
	calls *os.File
	mtime time.Time // of the file as last read or written: another writer (the account command) is read again
	S     State
	shut  bool // the server stopped: nothing written any more (a connection's goroutine may still come by)
}

// Close: after the server's Stop, writes are dropped (the state stays readable); the calls file closed
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shut = true
	if s.calls != nil {
		s.calls.Close()
		s.calls = nil
	}
}

// Shut: whether the server stopped (the audit log's writer asks)
func (s *Store) Shut() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shut
}

type State struct {
	Nodes    map[string]*NodeRec    `json:"nodes"`    // by number
	Accounts map[string]*AccountRec `json:"accounts"` // by account id
	Shares   map[string]*ShareRec   `json:"shares"`   // by locator
	Enrolled map[string]int         `json:"enrolled"` // model name -> enrolments
	// ModelTermsSet: the free level got its default per-model terms once (plans.go migrateModelTerms)
	ModelTermsSet bool `json:"model_terms_set,omitempty"`

	// the web pages (web.go): sessions by the SHA-256 of their token (hex), invites by the hash of theirs
	WebSessions map[string]*WebSession `json:"web_sessions,omitempty"`
	Invites     map[string]*InviteRec  `json:"invites,omitempty"`
	Settings    Settings               `json:"settings"`

	// plans and quotas (plans.go), claim codes (claim.go), e-mail tokens (mail.go), relay nodes (relaynode.go)
	Plans      map[string]*PlanRec      `json:"plans,omitempty"` // by level
	SubLog     []SubRec                 `json:"sub_log,omitempty"`
	Usage      map[string]*UsageRec     `json:"usage,omitempty"` // by account
	Claims     map[string]*ClaimRec     `json:"claims,omitempty"`
	Tokens     map[string]*TokenRec     `json:"tokens,omitempty"`
	RelayNodes map[string]*RelayNodeRec `json:"relay_nodes,omitempty"` // by id
	Regions    map[string]*RegionRec    `json:"regions,omitempty"`     // by code (regions.go)
	Groups     map[string]*GroupRec     `json:"groups,omitempty"`      // user groups by id (groups.go)
}

// Settings are the platform's own, changed in the console.
type Settings struct {
	Signup       string   `json:"signup,omitempty"` // off, invite, open ("" the serve flag's default)
	EmailVerify  bool     `json:"email_verify,omitempty"`
	Approval     bool     `json:"approval,omitempty"`
	Domains      []string `json:"domains,omitempty"` // e-mail domains sign-up allows (none: any)
	DefaultLevel int      `json:"default_level,omitempty"`
	Captcha      bool     `json:"captcha,omitempty"`
	Contact      string   `json:"contact,omitempty"` // how users reach the operator (to buy a plan)
	SMTP         SMTPConf `json:"smtp"`
	// BruteOff: brute-force hole punching (S3, S4) off for the whole platform (design PN6; nat-traversal.md 8
	// "暴力打洞开关"): the calls whose plan needs them get skip no_strategy and stay on the relay
	BruteOff bool `json:"brute_off,omitempty"`
	// LocalRelay: this server's own relay as the console set it (localrelay.go; nil: from --relay-capacity)
	LocalRelay *LocalRelay `json:"local_relay,omitempty"`
	// the ways to log in and sign up (github.go): GitHub, and the password's own sign-up form and login (off: only
	// GitHub; the claim codes of the web page still log YCode in)
	GitHub          GitHubConf `json:"github"`
	PasswordSignOff bool       `json:"password_signup_off,omitempty"`
	PasswordOff     bool       `json:"password_login_off,omitempty"`
}

// GitHubConf: a GitHub OAuth app (its callback: <site>/api/auth/github/callback)
type GitHubConf struct {
	On       bool   `json:"on,omitempty"`
	ClientID string `json:"client_id,omitempty"`
	Secret   string `json:"secret,omitempty"`
}

// LocalRelay: how this server's own relay takes new calls (localrelay.go)
type LocalRelay struct {
	Mode     string `json:"mode"`             // on, fallback (only when no relay server can), off
	Plans    []int  `json:"plans,omitempty"`  // the plan levels that may use it (none: every plan)
	Capacity int    `json:"capacity"`         // its allocations at most (2 a call); 0: no limit (fallback only)
	Region   string `json:"region,omitempty"` // shown to users beside it
}

type SMTPConf struct {
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
	User string `json:"user,omitempty"`
	Pass string `json:"pass,omitempty"`
	From string `json:"from,omitempty"`
	TLS  string `json:"tls,omitempty"` // starttls (default), tls (implicit), none
}

type WebSession struct {
	Account string `json:"account"`
	Created int64  `json:"created"`
	Last    int64  `json:"last"`
	IP      string `json:"ip"`
	UA      string `json:"ua"`
	CSRF    string `json:"csrf"`
}

type InviteRec struct {
	ID      string `json:"id"` // shown in the console (the hash's first 8 hex)
	Created int64  `json:"created"`
	Expires int64  `json:"expires"`
	Left    int    `json:"left"`
	Used    int    `json:"used"`
	By      string `json:"by"` // the admin's account id
	Note    string `json:"note,omitempty"`
}

type HwItem struct {
	K string `json:"k"`
	H string `json:"h"` // base64url, 16 bytes
}

type NodeRec struct {
	Number     uint64   `json:"number"`
	DhPub      string   `json:"dh_pub"`
	SignPub    string   `json:"sign_pub"`
	Model      string   `json:"model"` // the registered model's name
	Vendor     uint32   `json:"vendor"`
	Product    uint32   `json:"product"`
	Serial     string   `json:"serial"`
	Hw         []HwItem `json:"hw"`
	KeyGen     uint32   `json:"key_gen"`
	Enrolled   int64    `json:"enrolled"`
	LastSeen   int64    `json:"last_seen"`
	CertUntil  int64    `json:"cert_until"`
	Owner      string   `json:"owner,omitempty"`    // account id
	OwnerOp    string   `json:"owner_op,omitempty"` // the lid of the login that made it
	HostDigest string   `json:"host_digest,omitempty"`
	Host       string   `json:"host,omitempty"`
	Name       string   `json:"name,omitempty"`
	Disabled   string   `json:"disabled,omitempty"` // a reason: refused at login
	FrozenTill int64    `json:"frozen_till,omitempty"`
	Kind       string   `json:"kind,omitempty"` // kindDesk: another node of the computer Of (desk.go); "" a computer
	Of         uint64   `json:"of,omitempty"`
}

type AccountRec struct {
	ID     string `json:"id"`
	Login  string `json:"login"`
	Name   string `json:"name"`
	PwHash string `json:"pw_hash"` // "" none (made by GitHub): no password login
	// its GitHub account (github.go): the user's id (decimal; what is matched) and login (shown)
	GitHubID    string            `json:"github_id,omitempty"`
	GitHubLogin string            `json:"github_login,omitempty"`
	Created     int64             `json:"created"`
	Terminals   map[string]string `json:"terminals"`          // key fingerprint (decimal) -> its login's lid (base64url)
	Admin       bool              `json:"admin,omitempty"`    // may use the console (/admin)
	Disabled    string            `json:"disabled,omitempty"` // a reason: refused at every login
	Email       string            `json:"email,omitempty"`
	Verified    bool              `json:"verified,omitempty"` // its e-mail confirmed
	Pending     bool              `json:"pending,omitempty"`  // waits for the operator's approval (refused at login)
	// its subscription (plans.go): the level until then (0 for ever), from when its periods count
	Level      int   `json:"level,omitempty"`
	LevelUntil int64 `json:"level_until,omitempty"`
	LevelStart int64 `json:"level_start,omitempty"`
	// the relay node its calls use (nodes.go "the choice"): "" automatic, else a node's id ("platform" this server)
	RelayPref     string `json:"relay_pref,omitempty"`
	RelayPrefPrev string `json:"relay_pref_prev,omitempty"` // the one before (undo)
	RelayPrefBy   string `json:"relay_pref_by,omitempty"`   // who chose it: "web" or "computer <number>"
	RelayPrefAt   int64  `json:"relay_pref_at,omitempty"`
	// BruteOff: brute-force hole punching (S3, S4) off for this account's calls (its devices', its terminals')
	BruteOff bool `json:"brute_off,omitempty"`
}

type ShareRec struct {
	Locator string `json:"locator"`
	Node    string `json:"node"`
	Owner   string `json:"owner"`
	Expires int64  `json:"expires"`
	Uses    int    `json:"uses"`
}

func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if err == nil {
		var st State
		if err := json.Unmarshal(b, &st); err != nil {
			return err
		}
		s.S = st
		if fi, err := os.Stat(s.path); err == nil {
			s.mtime = fi.ModTime()
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	s.fill()
	return nil
}

func OpenStore(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "state.json")}
	if err := s.load(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "calls.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	s.calls = f
	return s, nil
}

func (s *Store) fill() {
	if s.S.Nodes == nil {
		s.S.Nodes = map[string]*NodeRec{}
	}
	if s.S.Accounts == nil {
		s.S.Accounts = map[string]*AccountRec{}
	}
	if s.S.Shares == nil {
		s.S.Shares = map[string]*ShareRec{}
	}
	if s.S.Enrolled == nil {
		s.S.Enrolled = map[string]int{}
	}
	if s.S.WebSessions == nil {
		s.S.WebSessions = map[string]*WebSession{}
	}
	if s.S.Invites == nil {
		s.S.Invites = map[string]*InviteRec{}
	}
	if s.S.Plans == nil {
		s.S.Plans = map[string]*PlanRec{}
	}
	if s.S.Usage == nil {
		s.S.Usage = map[string]*UsageRec{}
	}
	if s.S.Claims == nil {
		s.S.Claims = map[string]*ClaimRec{}
	}
	if s.S.Tokens == nil {
		s.S.Tokens = map[string]*TokenRec{}
	}
	if s.S.RelayNodes == nil {
		s.S.RelayNodes = map[string]*RelayNodeRec{}
	}
}

// Do runs fn under the store's lock and saves when it says so.
func (s *Store) Do(fn func(st *State) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fi, err := os.Stat(s.path); err == nil && !fi.ModTime().Equal(s.mtime) {
		s.load()
	}
	if !fn(&s.S) || s.shut {
		return nil
	}
	b, err := json.Marshal(&s.S)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(s.path, b, 0600); err != nil {
		return err
	}
	if fi, err := os.Stat(s.path); err == nil {
		s.mtime = fi.ModTime()
	}
	return nil
}

// CallRecord is one call's line in calls.jsonl (signaling.md "呼叫记录").
type CallRecord struct {
	CallID    string   `json:"call_id"`
	Start     int64    `json:"start"`
	Accepted  int64    `json:"accepted,omitempty"`
	Result    string   `json:"result"`
	End       int64    `json:"end,omitempty"`
	EndReason string   `json:"end_reason,omitempty"`
	EndedBy   string   `json:"ended_by,omitempty"`
	Caller    string   `json:"caller"`
	CallerIP  string   `json:"caller_ip"`
	CallerApp string   `json:"caller_app,omitempty"`
	Callee    string   `json:"callee"`
	CalleeIP  string   `json:"callee_ip"`
	Auth      string   `json:"auth"`
	Relays    []string `json:"relays,omitempty"`
	Node      string   `json:"node,omitempty"`    // the relay node its relays were made on ("" this server's own)
	BillTo    string   `json:"bill_to,omitempty"` // the account its relayed bytes count on
	Up        int64    `json:"up"`
	Down      int64    `json:"down"`
	// hole punching (punch.go): the rounds sent (at most roundsKept; RoundsCut past it), the first direct path (the
	// peer address the reporting side saw, when), why the rounds stopped, and the path at the end (p2p, relay)
	Rounds    []RoundRecord `json:"rounds,omitempty"`
	RoundsCut bool          `json:"rounds_cut,omitempty"`
	P2P       string        `json:"p2p,omitempty"`
	P2PAt     int64         `json:"p2p_at,omitempty"`
	P2PMs     int64         `json:"p2p_ms,omitempty"` // from accepted to the first direct path (punchstats.go)
	Punch     string        `json:"punch,omitempty"`
	RelayOff  int64         `json:"relay_off,omitempty"` // relay_release: both allocations freed (direct for 30 s)
	Path      string        `json:"path,omitempty"`
}

func (s *Store) Record(r *CallRecord) {
	b, _ := json.Marshal(r)
	s.mu.Lock()
	if s.calls != nil {
		s.calls.Write(append(b, '\n'))
	}
	s.mu.Unlock()
}

func nowS() int64  { return time.Now().Unix() }
func nowMs() int64 { return time.Now().UnixMilli() }
