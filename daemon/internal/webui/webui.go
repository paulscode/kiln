// Package webui embeds the built dashboard (web/dist) into the daemon.
//
// The Docker build copies the real bundle into dist/ before compiling. The checked-in
// dist/index.html is a placeholder so `go build` works without building the dashboard.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the dashboard's files rooted at the bundle directory.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
