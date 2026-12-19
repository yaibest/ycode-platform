package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"

	"ycode-platform/deploy"
	"ycode-platform/internal/npf"
)

// Installing from the platform itself (ycode platform.md "一键安装"): a relay server's install command fetches
// /install.sh from the platform it will join, and the script fetches the binary from /install/: the one this
// platform runs, when it is the machine's kind (else the release's). The platform's TLS is the trust here (the
// administrator installs their own server from their own platform, the join token in hand); the checksums come
// along so that a broken download is caught. /api/whoami tells the script its public address as the platform sees it.

var exeSum struct {
	once sync.Once
	name string // "ycode-platform-linux-<arch>"
	sum  string // its SHA-256 (hex), "" when it could not be read
}

func ownBinary() (path, name, sum string) {
	exe, err := os.Executable()
	if err != nil || runtime.GOOS != "linux" {
		return "", "", ""
	}
	exeSum.once.Do(func() {
		exeSum.name = "ycode-platform-linux-" + runtime.GOARCH
		if f, err := os.Open(exe); err == nil {
			h := sha256.New()
			if _, err := io.Copy(h, f); err == nil {
				exeSum.sum = hex.EncodeToString(h.Sum(nil))
			}
			f.Close()
		}
	})
	return exe, exeSum.name, exeSum.sum
}

// publicBase: the platform's web address, from its signaling URL (wss://host:port/sig -> https://host:port)
func (s *Server) publicBase() string {
	u := s.keys.URL
	scheme := "https://"
	switch {
	case strings.HasPrefix(u, "wss://"):
		u = u[6:]
	case strings.HasPrefix(u, "ws://"):
		u, scheme = u[5:], "http://"
	}
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		u = u[:i]
	}
	u = strings.TrimSuffix(u, map[string]string{"https://": ":443", "http://": ":80"}[scheme])
	return scheme + u
}

func installRoutes(s *Server, mux *http.ServeMux) {
	mux.HandleFunc("GET /install.sh", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		sh := strings.Replace(deploy.InstallScript, "PLATFORM_BASE=''", "PLATFORM_BASE='"+s.publicBase()+"'", 1)
		if img := s.cfg.Image; strings.Contains(img, "/") && !strings.ContainsAny(img, "'\\ \n") { // (its relay image: a relay installed as a container takes it)
			sh = strings.Replace(sh, "RELAY_IMAGE=''", "RELAY_IMAGE='"+img+"'", 1)
		}
		io.WriteString(w, sh)
	})
	mux.HandleFunc("GET /install/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) {
		_, name, sum := ownBinary()
		if sum == "" {
			http.Error(w, "this platform has no Linux build to give: install from the release", http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, "%s  %s\n", sum, name)
	})
	mux.HandleFunc("GET /install/{name}", func(w http.ResponseWriter, r *http.Request) {
		path, name, sum := ownBinary()
		if sum == "" || r.PathValue("name") != name {
			http.Error(w, "not here: this platform gives only its own build ("+name+"); install from the release", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, path)
	})
	// the platform's config by its address (ycode's "set the platform by its address"): what the link carries, as
	// JSON. YCode shows its name and its root key's fingerprint before taking it (the root is what it then trusts)
	// ?model= the model a host enrols as (ycode by default; YRemote asks for yremote)
	mux.HandleFunc("GET /.well-known/ycode-platform.json", func(w http.ResponseWriter, r *http.Request) {
		model := r.URL.Query().Get("model")
		if model == "" {
			model = "ycode"
		}
		if !s.keys.HasModel(model) {
			http.Error(w, "no such model", http.StatusNotFound)
			return
		}
		c, err := s.keys.ConfigFor(model)
		if err != nil {
			http.Error(w, "no config", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		jsonOut(w, http.StatusOK, c)
	})
	mux.HandleFunc("GET /api/whoami", func(w http.ResponseWriter, r *http.Request) {
		jsonOut(w, http.StatusOK, obj{"ip": remoteIP(r)})
	})
}

// firstAdmin: with --admin and no account yet, an administrator with a random password, logged once (a container's
// first start: docker logs shows it)
func (s *Server) firstAdmin() {
	if s.cfg.Admin == "" {
		return
	}
	var b [12]byte
	npf.Random(b[:])
	pw := npf.B64(b[:])
	made := false
	var err error
	s.store.Do(func(st *State) bool {
		if len(st.Accounts) > 0 {
			return false
		}
		_, err = newAccount(st, s.cfg.Admin, "", s.cfg.Admin, pw, true)
		made = err == nil
		return made
	})
	switch {
	case err != nil:
		s.logf("first administrator %s not made: %v", s.cfg.Admin, err)
	case made:
		s.logf("first administrator: %s  password: %s  (shown this once: change it on the account page)", s.cfg.Admin, pw)
	}
}
