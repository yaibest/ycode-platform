// Package web holds the platform's web pages: a React app (src/, built by Vite
// into dist/), built into the binary. `pnpm -C web build` makes dist/; without
// it the binary serves dist/index.html as committed (a page saying to build).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist is the built app (index.html at its root).
func Dist() fs.FS {
	sub, _ := fs.Sub(dist, "dist")
	return sub
}
