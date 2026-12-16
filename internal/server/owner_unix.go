//go:build unix

package server

import (
	"os"
	"syscall"
)

// sameOwner gives tmp the owner of path when there is one (best effort): root running a command on a service's
// data (the keys.json from before the NAT probe's secrets, saved again) must leave it readable by the service
func sameOwner(tmp, path string) {
	fi, err := os.Stat(path)
	if err != nil {
		return
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 {
		os.Chown(tmp, int(st.Uid), int(st.Gid))
	}
}
