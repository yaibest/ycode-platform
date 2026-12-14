package server

import (
	"io"
	"log"
	"net/http"
	"strings"
	"testing"
)

// TestInstall: the script the platform serves knows the platform; whoami says the caller's address; --admin makes
// the first administrator once (its password logged); the console's relay server gives both install lines
func TestInstall(t *testing.T) {
	var logged strings.Builder
	p := newPlat(t, func(c *Config) { c.Admin = "root@example.com"; c.Log = log.New(&logged, "", 0) })
	base := "http://" + p.s.Addr().String()
	get := func(path string) (int, string) {
		r, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if st, body := get("/install.sh"); st != 200 || !strings.Contains(body, "PLATFORM_BASE='http://127.0.0.1:1'") {
		t.Fatalf("install.sh: %d %q", st, body[:min(len(body), 200)])
	}
	if st, body := get("/.well-known/ycode-platform.json"); st != 200 || !strings.Contains(body, `"format":"ycode-platform/1"`) || !strings.Contains(body, `"roots":[`) {
		t.Fatalf("config by address: %d %.200s", st, body)
	}
	if st, body := get("/api/whoami"); st != 200 || !strings.Contains(body, `"ip":"127.0.0.1"`) {
		t.Fatalf("whoami: %d %s", st, body)
	}
	if st, _ := get("/install/ycode-platform-linux-nope"); st != 404 {
		t.Fatalf("another build: %d", st)
	}
	i := strings.Index(logged.String(), "password: ")
	if i < 0 {
		t.Fatalf("no first administrator logged: %s", logged.String())
	}
	pw := strings.Fields(logged.String()[i+10:])[0]
	w := p.web()
	if st := w.login("root@example.com", pw); st != 200 {
		t.Fatalf("the first administrator's login: %d", st)
	}
	p.s.firstAdmin() // (an account there: none made again)
	if strings.Count(logged.String(), "first administrator:") != 1 {
		t.Fatal("a second first administrator")
	}
	st, out := w.do("POST", "/api/admin/nodes", obj{"name": "edge", "region": "lab"}, nil)
	linux, _ := out["linux"].(string)
	docker, _ := out["docker"].(string)
	if st != 200 || !strings.HasPrefix(linux, "curl -fsSL http://127.0.0.1:1/install.sh | sudo sh -s -- relay --token ") ||
		!strings.Contains(linux, "--region lab") || !strings.Contains(docker, "-e YCP_JOIN=") || !strings.Contains(docker, "ycode-platform relay") {
		t.Fatalf("node commands: %d %v", st, out)
	}
}
