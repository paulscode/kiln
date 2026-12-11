package api

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"

	"github.com/paulscode/kiln/daemon/internal/webui"
)

// static serves the embedded dashboard: hashed assets are cached forever, everything else
// is revalidated, and any path that is not a file gets index.html so the single-page app
// can route it.
type static struct {
	files fs.FS
	mu    sync.Mutex
	gz    map[string][]byte
}

func newStatic() *static { return &static{files: webui.FS(), gz: map[string][]byte{}} }

func compressible(ctype string) bool {
	for _, p := range []string{"text/", "application/javascript", "application/json", "image/svg+xml", "application/manifest+json"} {
		if strings.HasPrefix(ctype, p) {
			return true
		}
	}
	return false
}

func (s *static) gzipped(name string, raw []byte) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok := s.gz[name]; ok {
		return b
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	out := buf.Bytes()
	if len(out) >= len(raw) {
		out = nil
	}
	s.gz[name] = out
	return out
}

func (s *static) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	raw, err := fs.ReadFile(s.files, name)
	if err != nil {
		// Unknown asset paths are real 404s; anything else is a client-side route.
		if strings.HasPrefix(name, "assets/") || path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
		if raw, err = fs.ReadFile(s.files, name); err != nil {
			http.Error(w, "the dashboard is not built into this binary", http.StatusInternalServerError)
			return
		}
	}
	ctype := mime.TypeByExtension(path.Ext(name))
	if ctype == "" {
		ctype = http.DetectContentType(raw)
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	if strings.HasPrefix(name, "assets/") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	body := raw
	if compressible(ctype) && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		if gz := s.gzipped(name, raw); gz != nil {
			h.Set("Content-Encoding", "gzip")
			h.Add("Vary", "Accept-Encoding")
			body = gz
		}
	}
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}
