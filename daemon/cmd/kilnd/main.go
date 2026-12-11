// Command kilnd is Kiln's control daemon.
//
// This is a placeholder that satisfies the runtime contract (ports, health endpoints, signals)
// so the packaging can be built and tested before the real daemon lands.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/paulscode/kiln/daemon/internal/webui"
)

var version = "0.0.0-dev"

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "version":
		fmt.Println(version)
	case "serve":
		if err := serve(); err != nil {
			log.Fatal(err)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", cmd)
		os.Exit(2)
	}
}

func serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	buildLn, err := net.Listen("tcp", env("KILN_BUILD_ADDR", "[::]:8372"))
	if err != nil {
		return err
	}
	go func() {
		for {
			c, err := buildLn.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()

	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /healthz/engine", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"state": "stopped", "message": "placeholder daemon: no build engine"})
	})
	mux.HandleFunc("GET /healthz/port", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	static := http.FileServerFS(webui.FS())
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if _, err := fs.Stat(webui.FS(), r.URL.Path[1:]); r.URL.Path != "/" && err != nil {
			r.URL.Path = "/"
		}
		static.ServeHTTP(w, r)
	})

	srv := &http.Server{Addr: env("KILN_UI_ADDR", ":8371"), Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
		buildLn.Close()
	}()
	log.Printf("kilnd %s (placeholder) listening on %s (ui) and %s (build)", version, srv.Addr, buildLn.Addr())
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
