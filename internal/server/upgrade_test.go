package server

import (
	"bytes"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"

	"ycode-platform/internal/npf"
)

// A data directory the released v0.1.5 made (testdata/v0.1.5: `init`, `account add`, and a host of the ycode model that
// enrolled on its `serve` and logged in to the account; a platform of tests only, nothing else has its keys)
const (
	oldNumber  = "701445494"
	oldAccount = "724190466830"
)

func oldHost() *npf.Identity { return npf.IdentityFromSeed(bytes.Repeat([]byte{7}, 32)) }

// startOn: this program on a data directory that is there already, and its stop
func startOn(t *testing.T, dir string) (*testPlat, func()) {
	t.Helper()
	s, err := New(Config{Data: dir, Listen: "127.0.0.1:0", NoTLS: true, ShareNeedsOwner: true, Log: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(s.Stop)
	t.Cleanup(stop)
	return &testPlat{t: t, s: s, k: s.keys, dir: dir, addr: s.Addr().String()}, stop
}

// TestUpgradeFrom015: v0.1.5's data under this program: the keys, the account, the host and its number are the same,
// and the yremote model is there with nothing done by hand
func TestUpgradeFrom015(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"keys.json", "state.json"} {
		b, err := os.ReadFile(filepath.Join("testdata", "v0.1.5", f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	was, err := LoadKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(was.Models) != 1 || was.HasModel("yremote") {
		t.Fatalf("not v0.1.5's keys: %+v", was.Models)
	}
	wasConfig, _ := was.Config()

	p, stop := startOn(t, dir)
	w := p.web()
	// ycode's config is the one its computers have already; the yremote model's has another credential
	const path = "/.well-known/ycode-platform.json"
	st, yc := w.do("GET", path, nil, nil)
	if st != 200 || yc["model"] != "ycode" || yc["model_cred"] != wasConfig.ModelCred || yc["roots"].([]any)[0] != wasConfig.Roots[0] ||
		yc["server_pub"] != wasConfig.ServerPub || yc["serverlist"] != wasConfig.ServerList {
		t.Fatalf("ycode's config: %d %v", st, yc)
	}
	st, yr := w.do("GET", path+"?model=yremote", nil, nil)
	if st != 200 || yr["model"] != "yremote" || yr["model_cred"] == "" || yr["model_cred"] == yc["model_cred"] || yr["roots"].([]any)[0] != wasConfig.Roots[0] {
		t.Fatalf("yremote's config: %d %v", st, yr)
	}
	// the account by its password, an administrator still
	if st := w.login("owner@example.com", "password1"); st != 200 {
		t.Fatalf("the account's login: %d", st)
	}
	if st, _ := w.do("GET", "/api/admin/devices", nil, nil); st != 200 {
		t.Fatalf("no administrator now: %d", st)
	}
	// the host by the key it had: the same number, the same owner, not enrolled again
	host := p.dial(oldHost())
	r, _ := p.login(host, oldNumber, nil)
	if r == nil || r.Status != "ok" || dataOf(r)["owner"] != oldAccount {
		t.Fatalf("the host's login: %+v", r)
	}
	p.s.store.Do(func(st *State) bool {
		n := st.Nodes[oldNumber]
		if len(st.Nodes) != 1 || n == nil || n.Owner != oldAccount || n.KeyGen != 1 || n.Model != "ycode" || n.Kind != "" {
			t.Errorf("the host: %+v", n)
		}
		return false
	})
	// the new credential enrols a computer of the yremote model, and it logs in
	id := npf.NewIdentity()
	c := p.dial(id)
	r = p.enroll(c, enrollOpts{serial: "yr-1", hw: []string{"a", "b", "c"}, model: "yremote"})
	if r == nil || r.Status != "ok" {
		t.Fatalf("a yremote computer: %+v", r)
	}
	num := dataOf(r)["number"].(string)
	if r, _ := p.login(c, num, nil); r == nil || r.Status != "ok" {
		t.Fatalf("its login: %+v", r)
	}
	p.s.store.Do(func(st *State) bool {
		if n := st.Nodes[num]; n == nil || n.Model != "yremote" || num == oldNumber {
			t.Errorf("enrolled as %+v", n)
		}
		return false
	})
	stop()

	// started again: the credential issued once, the rest of the keys v0.1.5's
	again, _ := startOn(t, dir)
	if _, c := again.web().do("GET", path+"?model=yremote", nil, nil); c["model_cred"] != yr["model_cred"] {
		t.Fatal("another yremote credential at the second start")
	}
	k, err := LoadKeys(dir)
	if err != nil || len(k.Models) != 2 {
		t.Fatalf("keys.json: %v %+v", err, k)
	}
	k.Models = k.Models[:1]
	if !reflect.DeepEqual(k, was) {
		t.Fatal("keys.json: more than the model changed")
	}
	if n, _ := strconv.ParseUint(oldNumber, 10, 64); again.s.relayPolicy(n).billTo != oldAccount {
		t.Fatal("the host's relays are not the account's")
	}
}
