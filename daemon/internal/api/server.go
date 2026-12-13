// Package api serves the dashboard and its JSON API (see web/src/lib/api/types.ts for the
// contract) on the UI port. StartOS terminates TLS in front of it.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/addresses"
	"github.com/paulscode/kiln/daemon/internal/builds"
	"github.com/paulscode/kiln/daemon/internal/clients"
	"github.com/paulscode/kiln/daemon/internal/config"
	"github.com/paulscode/kiln/daemon/internal/engine"
	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/frontdoor"
	"github.com/paulscode/kiln/daemon/internal/governor"
	"github.com/paulscode/kiln/daemon/internal/host"
	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/notify"
	"github.com/paulscode/kiln/daemon/internal/pki"
	"github.com/paulscode/kiln/daemon/internal/settings"
	"github.com/paulscode/kiln/daemon/internal/stats"
	"github.com/paulscode/kiln/daemon/internal/storage"
)

type Server struct {
	Cfg      config.Config
	Settings *settings.Store
	Hub      *events.Hub
	Activity *activity.Log
	CA       *pki.Authority
	Clients  *clients.Registry
	Engine   *engine.Engine
	Governor *governor.Governor
	Builds   *builds.Store
	Storage  *storage.Manager
	Stats    *stats.Sampler
	Door     *frontdoor.Door
	Book     *addresses.Book
	Notifier *notify.Notifier
	Log      *slog.Logger
	Started  time.Time

	auth     *auth
	loginLog *activity.Throttle
	static   http.Handler
	alerts   alertState
}

// Handler builds the HTTP handler. Call once.
func (s *Server) Handler() http.Handler {
	s.auth = newAuth(s.Cfg.DataDir, s.Cfg.StoreFile)
	s.loginLog = activity.NewThrottle(10)
	s.static = newStatic()

	mux := http.NewServeMux()
	// Health, for StartOS. No auth, nothing sensitive.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /healthz/engine", s.healthEngine)
	mux.HandleFunc("GET /healthz/port", func(w http.ResponseWriter, r *http.Request) {
		if !s.Door.Listening() {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "the build port is not listening"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	api := http.NewServeMux()
	api.HandleFunc("GET /session", s.getSession)
	api.HandleFunc("POST /session", s.login)
	api.HandleFunc("DELETE /session", s.logout)

	p := func(pattern string, h http.HandlerFunc) { api.HandleFunc(pattern, s.protect(h)) }
	p("GET /overview", s.overview)
	p("GET /node", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.node()) })
	p("GET /engine", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.Engine.Status()) })
	p("POST /engine/pause", s.pause)
	p("POST /engine/resume", s.resume)
	p("POST /engine/restart", s.restart)
	p("GET /engine/logs", s.engineLogs)
	p("GET /limits", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.Governor.Status()) })
	p("GET /builds", s.listBuilds)
	p("GET /builds/{id}", s.getBuild)
	p("GET /builds/{id}/logs", s.buildLogs)
	p("GET /builds/{id}/events", s.buildEvents)
	p("POST /builds/{id}/cancel", s.cancelBuild)
	p("DELETE /builds/{id}", s.deleteBuild)
	p("GET /projects", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"items": s.Builds.Projects()})
	})
	p("GET /storage", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, s.Storage.Overview(s.Builds.Footprint()))
	})
	p("GET /storage/records", s.storageRecords)
	p("POST /storage/prune", s.prune)
	p("GET /clients", s.listClients)
	p("POST /clients", s.createClient)
	p("PATCH /clients/{id}", s.patchClient)
	p("POST /clients/{id}/enrollment", s.clientEnrollment)
	p("POST /clients/{id}/bundle", s.clientBundle)
	p("POST /clients/{id}/revoke", s.revokeClient)
	p("DELETE /clients/{id}", s.deleteClient)
	p("POST /pki/reset", s.resetPKI)
	p("GET /settings", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.Settings.Public()) })
	p("PUT /settings", s.putSettings)
	p("POST /notifications/test", s.testNotification)
	p("GET /stats/samples", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, s.Stats.Series(r.URL.Query().Get("range")))
	})
	p("GET /stats/summary", s.statsSummary)
	p("GET /activity", s.listActivity)
	p("GET /events", s.globalEvents)
	api.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "No such API endpoint")
	})

	mux.Handle("/api/v1/", http.StripPrefix("/api/v1", api))
	mux.Handle("/", s.static)
	return securityHeaders(mux)
}

// Flush persists dashboard sessions; call it before the process exits.
func (s *Server) Flush() { s.auth.flush() }

// Run starts the background work the API owns (session upkeep, alert publishing).
func (s *Server) Run(stop <-chan struct{}) {
	go s.auth.run(stop)
	s.watchAlerts(stop)
}

func securityHeaders(next http.Handler) http.Handler {
	const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; " +
		"font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// ───────────────────────────── helpers ─────────────────────────────

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, model.APIError{Error: model.APIErrorBody{Code: code, Message: message}})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "invalid_request", "The request body is too large")
		return false
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return true
	}
	if err := json.Unmarshal(body, v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request body is not valid JSON")
		return false
	}
	return true
}

// sameOrigin rejects cross-site requests that a browser was tricked into sending. The
// session cookie is SameSite=Strict and every write needs the CSRF header as well; this is
// a third check that costs nothing.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// protect requires a valid session, and for writes the CSRF token.
func (s *Server) protect(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, _ := s.auth.lookup(r)
		if sess == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Sign in to continue")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !sameOrigin(r) || r.Header.Get("X-Kiln-CSRF") != sess.CSRF {
				writeError(w, http.StatusForbidden, "forbidden", "This request did not come from the Kiln dashboard")
				return
			}
		}
		next(w, r)
	}
}

func (s *Server) nodeName() string { return s.Settings.Get().NodeName }

func (s *Server) node() model.NodeInfo {
	version, platforms := s.Engine.Version()
	total, _ := host.Memory()
	if platforms == nil {
		platforms = []string{}
	}
	return model.NodeInfo{
		ID:              s.Settings.State().NodeID,
		Name:            s.nodeName(),
		Version:         config.Version,
		BuildkitVersion: version,
		Arch:            host.Arch(),
		Platform:        host.Platform(),
		Platforms:       platforms,
		Kernel:          host.Kernel(),
		CPUModel:        host.CPUModel(),
		CPUs:            host.CPUs(),
		MemoryBytes:     total,
		StartedAt:       s.Started,
	}
}

// ───────────────────────────── health ─────────────────────────────

func (s *Server) healthEngine(w http.ResponseWriter, r *http.Request) {
	st := s.Engine.Status()
	body := map[string]string{"state": st.State}
	// The detail (error text, the reason for a pause) is for StartOS's own probe, which runs
	// inside this container. The dashboard's address is public enough not to tell everyone.
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback() {
		body["message"] = st.Message
		if st.PauseReason != "" {
			body["pauseReason"] = st.PauseReason
		}
	}
	switch st.State {
	case model.EngineRunning, model.EnginePaused:
		writeJSON(w, http.StatusOK, body)
	default:
		writeJSON(w, http.StatusServiceUnavailable, body)
	}
}

// ───────────────────────────── session ─────────────────────────────

func (s *Server) sessionNode() model.SessionNode {
	return model.SessionNode{Name: s.nodeName(), Arch: host.Arch(), Version: config.Version}
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	out := model.Session{Node: s.sessionNode()}
	if sess, _ := s.auth.lookup(r); sess != nil {
		out.Authenticated, out.CSRF = true, sess.CSRF
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		writeError(w, http.StatusForbidden, "forbidden", "This request did not come from the Kiln dashboard")
		return
	}
	ip := clientIP(r)
	// Through StartOS, a plaintext leg would carry the password and a 30-day session in clear.
	// A Tor onion address is the exception: Tor encrypts it end to end.
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" && !strings.EqualFold(proto, "https") && !isOnion(r.Host) {
		writeError(w, http.StatusForbidden, "insecure", "Sign in over HTTPS: open the dashboard from StartOS with its https:// address")
		return
	}
	if locked, wait := s.auth.locked(ip); locked {
		w.Header().Set("Retry-After", itoa(wait))
		writeJSON(w, http.StatusTooManyRequests, model.APIError{Error: model.APIErrorBody{
			Code: "rate_limited", Message: "Too many failed attempts. Try again shortly.", RetryAfterSec: wait,
		}})
		return
	}
	var req model.LoginRequest
	if !readJSON(w, r, &req) {
		return
	}
	token, csrf, ok, configured := s.auth.login(ip, req.Password)
	if !configured {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "No dashboard password is set. Run the Reset Dashboard Password action in StartOS.")
		return
	}
	if !ok {
		s.auth.recordFailure(ip)
		ok, held := s.loginLog.Allow()
		if held > 0 {
			s.Activity.Warn("auth.failed", fmt.Sprintf("%d more failed dashboard sign-in(s) in the last minute", held))
		}
		if ok {
			s.Activity.Warn("auth.failed", "Failed dashboard sign-in from "+ip)
		}
		// A small fixed delay blunts guessing without holding the connection long.
		time.Sleep(400 * time.Millisecond)
		writeError(w, http.StatusUnauthorized, "invalid_password", "That password is not correct")
		return
	}
	setCookie(w, r, token, int(sessionLifetime/time.Second))
	s.Activity.Info("auth.login", "Dashboard sign-in from "+ip)
	writeJSON(w, http.StatusOK, model.Session{Authenticated: true, CSRF: csrf, Node: s.sessionNode()})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if sess, key := s.auth.lookup(r); sess != nil {
		if r.Header.Get("X-Kiln-CSRF") != sess.CSRF {
			writeError(w, http.StatusForbidden, "forbidden", "This request did not come from the Kiln dashboard")
			return
		}
		s.auth.logout(key)
	}
	setCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// ───────────────────────────── overview ─────────────────────────────

// viewerZone reads the optional tzOffset query parameter (minutes east of UTC, i.e.
// -Date.getTimezoneOffset() in a browser) so that "today" means the viewer's today.
func viewerZone(r *http.Request) *time.Location {
	v := r.URL.Query().Get("tzOffset")
	if v == "" {
		return nil
	}
	min := atoi(v, 0)
	if min < -14*60 || min > 14*60 {
		return nil
	}
	return time.FixedZone("viewer", min*60)
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	week := s.Builds.Days(7, viewerZone(r))
	writeJSON(w, http.StatusOK, model.Overview{
		Node:         s.node(),
		Engine:       s.Engine.Status(),
		Limits:       s.Governor.Status(),
		Disk:         s.Storage.Disk(),
		Cache:        s.Storage.Summary(),
		Today:        week[len(week)-1],
		Week:         week,
		ActiveBuilds: s.Builds.Active(),
		RecentBuilds: s.Builds.Recent(8),
		Clients:      s.Clients.Counts(),
		Samples:      s.Stats.Series("5m").Samples,
		Alerts:       s.computeAlerts(),
	})
}

// ───────────────────────────── engine ─────────────────────────────

func (s *Server) pause(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Freeze bool `json:"freeze"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.Engine.Pause(model.PauseManual, req.Freeze); err != nil {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.Engine.Status())
}

func (s *Server) resume(w http.ResponseWriter, r *http.Request) {
	// Lifts the owner's pause only: a guard's hold stays until its own condition clears.
	s.Engine.Resume(model.PauseManual)
	switch {
	case s.Engine.Held(model.PauseDisk):
		writeError(w, http.StatusConflict, "conflict", "The disk guard is holding builds until there is more free space. Prune the cache or lower the guard's threshold.")
	case s.Engine.Held(model.PauseMemory):
		writeError(w, http.StatusConflict, "conflict", "Other services are using the memory builds need. New builds start on their own once it is free; to let builds run anyway, set a fixed memory limit in Settings.")
	default:
		writeJSON(w, http.StatusOK, s.Engine.Status())
	}
}

func (s *Server) restart(w http.ResponseWriter, r *http.Request) {
	s.Activity.Warn("engine.stopped", "Build engine restart requested from the dashboard")
	s.Engine.Restart()
	writeJSON(w, http.StatusOK, s.Engine.Status())
}

func (s *Server) engineLogs(w http.ResponseWriter, r *http.Request) {
	tail := atoi(r.URL.Query().Get("tail"), 500)
	writeJSON(w, http.StatusOK, map[string]any{"lines": s.Engine.Logs(tail)})
}

// ───────────────────────────── builds ─────────────────────────────

func (s *Server) listBuilds(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, s.Builds.List(builds.Filter{
		Status:   q.Get("status"),
		Project:  q.Get("project"),
		Client:   q.Get("client"),
		Platform: q.Get("platform"),
		Query:    q.Get("q"),
		Limit:    atoi(q.Get("limit"), 50),
		Cursor:   q.Get("cursor"),
	}))
}

func (s *Server) getBuild(w http.ResponseWriter, r *http.Request) {
	d, ok := s.Builds.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "No such build")
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) buildLogs(w http.ResponseWriter, r *http.Request) {
	logs, ok := s.Builds.Logs(r.PathValue("id"), r.URL.Query().Get("step"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "No such build")
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

func (s *Server) cancelBuild(w http.ResponseWriter, r *http.Request) {
	found, canceled := s.Builds.Cancel(r.PathValue("id"))
	switch {
	case !found:
		writeError(w, http.StatusNotFound, "not_found", "No such build")
	case !canceled:
		writeError(w, http.StatusConflict, "conflict", "This build cannot be canceled from here: it is not running, or Kiln could not tell which connection started it")
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

func (s *Server) deleteBuild(w http.ResponseWriter, r *http.Request) {
	found, err := s.Builds.Delete(r.PathValue("id"))
	switch {
	case !found:
		writeError(w, http.StatusNotFound, "not_found", "No such build")
	case errors.Is(err, builds.ErrRunning):
		writeError(w, http.StatusConflict, "conflict", "A running build's record cannot be deleted")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// ───────────────────────────── storage ─────────────────────────────

func (s *Server) storageRecords(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, s.Storage.Records(q.Get("type"), q.Get("sort"), q.Get("order"), q.Get("q"), atoi(q.Get("limit"), 200)))
}

func (s *Server) prune(w http.ResponseWriter, r *http.Request) {
	var req model.PruneRequest
	if !readJSON(w, r, &req) {
		return
	}
	job, err := s.Storage.Prune(req, "user")
	switch {
	case errors.Is(err, storage.ErrBusy):
		writeError(w, http.StatusConflict, "conflict", "A prune is already running")
	case errors.Is(err, storage.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "unavailable", "The build engine is not running")
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		writeJSON(w, http.StatusAccepted, job)
	}
}

// ───────────────────────────── clients ─────────────────────────────

func (s *Server) listClients(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, model.ClientList{
		Items:     s.Clients.List(),
		CA:        s.CA.Info(),
		Endpoints: s.Book.Endpoints(),
		NodeName:  frontdoor.NodeSlug(s.nodeName(), host.Platform()),
		Platform:  host.Platform(),
	})
}

func clientError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, clients.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such client")
	case errors.Is(err, clients.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "A client with that name already exists")
	case errors.Is(err, clients.ErrInvalidName):
		writeError(w, http.StatusBadRequest, "invalid_request", "A client name needs 1 to 64 characters")
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	}
}

func (s *Server) createClient(w http.ResponseWriter, r *http.Request) {
	var req model.CreateClientRequest
	if !readJSON(w, r, &req) {
		return
	}
	c, enr, err := s.Clients.Create(req.Name, req.Note, req.ExpiresDays)
	if err != nil {
		clientError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, model.CreateClientResponse{Client: c, Enrollment: enr})
}

func (s *Server) patchClient(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name *string `json:"name"`
		Note *string `json:"note"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	c, err := s.Clients.Rename(r.PathValue("id"), req.Name, req.Note)
	if err != nil {
		clientError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) clientEnrollment(w http.ResponseWriter, r *http.Request) {
	enr, err := s.Clients.NewEnrollment(r.PathValue("id"))
	if err != nil {
		clientError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, enr)
}

func (s *Server) clientBundle(w http.ResponseWriter, r *http.Request) {
	b, err := s.Clients.Bundle(r.PathValue("id"))
	if err != nil {
		clientError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) revokeClient(w http.ResponseWriter, r *http.Request) {
	c, err := s.Clients.Revoke(r.PathValue("id"))
	if err != nil {
		clientError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) deleteClient(w http.ResponseWriter, r *http.Request) {
	if err := s.Clients.Delete(r.PathValue("id")); err != nil {
		clientError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resetPKI(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm string `json:"confirm"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Confirm != "RESET" {
		writeError(w, http.StatusBadRequest, "invalid_request", `Type RESET to confirm`)
		return
	}
	// Order matters: stop trusting the old certificates first, then replace the CA.
	s.Clients.RevokeAll()
	if err := s.CA.Reset(); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	s.Activity.Warn("pki.reset", "The certificate authority was replaced. Every workstation must enroll again.")
	writeJSON(w, http.StatusOK, s.CA.Info())
}

// ───────────────────────────── settings ─────────────────────────────

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "invalid_request", "The request body is too large")
		return
	}
	old, cur, err := s.Settings.Update(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	// BuildKit reads these from its config file at start; the garbage-collection policy is
	// also applied by kilnd at once, but BuildKit's own collector keeps the old one until then.
	restart := old.Limits.MaxParallelism != cur.Limits.MaxParallelism || old.Network.Mode != cur.Network.Mode || old.GC != cur.GC
	s.Activity.Info("settings.changed", "Settings were changed from the dashboard")
	pub := settings.Redact(cur)
	s.Hub.Publish("settings", pub)
	writeJSON(w, http.StatusOK, model.UpdateSettingsResponse{Settings: pub, RestartRequired: restart, ActiveBuilds: s.Builds.ActiveCount()})
}

func (s *Server) testNotification(w http.ResponseWriter, r *http.Request) {
	var t model.NotifyTarget
	if !readJSON(w, r, &t) {
		return
	}
	// Secrets are write-only: a target sent back from the dashboard carries only "has…" flags.
	for _, saved := range s.Settings.Get().Notifications {
		// Never send a stored secret anywhere but the address it was stored for.
		if saved.ID == t.ID && t.ID != "" && saved.URL == t.URL {
			if t.Secret == "" {
				t.Secret = saved.Secret
			}
			if t.Token == "" {
				t.Token = saved.Token
			}
		}
	}
	u, err := url.Parse(t.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "The target needs an http(s) URL")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.Notifier.Test(ctx, t); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": "Delivered"})
}

// ───────────────────────────── stats & activity ─────────────────────────────

func (s *Server) statsSummary(w http.ResponseWriter, r *http.Request) {
	days := atoi(r.URL.Query().Get("days"), 30)
	if days < 1 || days > 366 {
		days = 30
	}
	writeJSON(w, http.StatusOK, s.Builds.Summary(days, viewerZone(r)))
}

func (s *Server) listActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, s.Activity.List(atoi(q.Get("limit"), 100), q.Get("cursor")))
}

// Serve runs the HTTP server until ctx ends.
func (s *Server) Serve(ctx context.Context, handler http.Handler) error {
	srv := &http.Server{
		Addr:              s.Cfg.UIAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(s.Log.Handler(), slog.LevelDebug),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	ln, err := net.Listen("tcp", s.Cfg.UIAddr)
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
		_ = srv.Close()
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// isOnion reports whether host (optionally with a port) is a Tor onion address.
func isOnion(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSuffix(host, ".")), ".onion")
}
