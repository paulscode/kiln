// Package webui embeds the built dashboard (web/dist) into the daemon.
//
// The image build copies the real bundle into dist/ before compiling. In a checkout where
// the dashboard has not been built, dist/ holds only .gitkeep and the daemon serves
// Placeholder instead, so `go build` and `go test` never depend on Node.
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

// Built reports whether a dashboard bundle is embedded.
func Built() bool {
	_, err := fs.Stat(FS(), "index.html")
	return err == nil
}

// Placeholder is served as the app shell when no dashboard is embedded.
const Placeholder = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>Kiln</title>
    <style>
      body { margin: 0; min-height: 100vh; display: grid; place-items: center; background: #141110; color: #f5ede6; font: 16px/1.5 system-ui, sans-serif; }
      main { max-width: 34rem; padding: 2rem; }
      code { background: #241e1c; padding: 0.1em 0.4em; border-radius: 4px; }
    </style>
  </head>
  <body>
    <main>
      <h1>Kiln</h1>
      <p>The dashboard has not been built into this binary. Run <code>make web</code>, then rebuild the daemon. The API is available under <code>/api/v1</code>.</p>
    </main>
  </body>
</html>
`
