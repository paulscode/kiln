package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/paulscode/kiln/daemon/internal/fsutil"
	"github.com/paulscode/kiln/daemon/internal/netaddr"
)

const (
	cookieName      = "kiln_session"
	sessionLifetime = 30 * 24 * time.Hour
	sessionIdle     = 14 * 24 * time.Hour
	maxSessions     = 64
	loginFailLimit  = 5
	loginFailWindow = 10 * time.Minute
	maxFailEntries  = 4096
)

type session struct {
	CSRF     string    `json:"csrf"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"lastSeen"`
}

type sessionFile struct {
	// PasswordHash ties the sessions to the password they were created with: when the
	// password changes, every session is void.
	PasswordHash string              `json:"passwordHash"`
	Sessions     map[string]*session `json:"sessions"` // keyed by SHA-256 of the cookie token
}

type failState struct {
	count     int
	first     time.Time
	lockUntil time.Time
	lockFor   time.Duration
}

// auth holds dashboard sessions and the login throttle. The password itself lives in the
// StartOS-side store.json, which is re-read whenever it changes.
type auth struct {
	storeFile string
	path      string

	mu       sync.Mutex
	password string
	sessions map[string]*session
	fails    map[string]*failState
	dirty    bool
}

func newAuth(dataDir, storeFile string) *auth {
	a := &auth{
		storeFile: storeFile,
		path:      filepath.Join(dataDir, "sessions.json"),
		sessions:  map[string]*session{},
		fails:     map[string]*failState{},
	}
	var f sessionFile
	if _, err := fsutil.ReadJSON(a.path, &f); err == nil && f.Sessions != nil {
		a.sessions = f.Sessions
	}
	a.reloadPassword()
	// Sessions made under a different password do not carry over.
	if f.PasswordHash != "" && f.PasswordHash != a.passwordHashLocked() {
		a.sessions = map[string]*session{}
		a.dirty = true
	}
	return a
}

func hashHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (a *auth) passwordHashLocked() string {
	if a.password == "" {
		return ""
	}
	return hashHex("kiln-password:" + a.password)
}

// reloadPassword re-reads store.json. A changed password signs everyone out.
func (a *auth) reloadPassword() {
	var store struct {
		UIPassword string `json:"uiPassword"`
	}
	found, err := fsutil.ReadJSON(a.storeFile, &store)
	if err != nil || (found && store.UIPassword == "") {
		// Half written or unreadable: keep the password and sessions until it reads cleanly.
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if store.UIPassword == a.password {
		return
	}
	had := a.password != ""
	a.password = store.UIPassword
	if had {
		a.sessions = map[string]*session{}
		a.dirty = true
	}
}

func (a *auth) run(stop <-chan struct{}) {
	go fsutil.Watch(stop, a.storeFile, 2*time.Second, a.reloadPassword)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-stop:
			a.flush()
			return
		case <-t.C:
			a.flush()
		}
	}
}

func (a *auth) flush() {
	a.mu.Lock()
	now := time.Now()
	for k, f := range a.fails {
		if now.Sub(f.first) > time.Hour && now.After(f.lockUntil) {
			delete(a.fails, k)
		}
	}
	for k, s := range a.sessions {
		if now.Sub(s.Created) > sessionLifetime || now.Sub(s.LastSeen) > sessionIdle {
			delete(a.sessions, k)
			a.dirty = true
		}
	}
	if !a.dirty {
		a.mu.Unlock()
		return
	}
	f := sessionFile{PasswordHash: a.passwordHashLocked(), Sessions: map[string]*session{}}
	for k, s := range a.sessions {
		cp := *s
		f.Sessions[k] = &cp
	}
	a.dirty = false
	a.mu.Unlock()
	_ = fsutil.WriteJSON(a.path, f, 0o600)
}

func randToken(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// clientIP is the address the request came from. Behind StartOS every request arrives
// through its proxy. Only the last X-Forwarded-For entry is the proxy's own observation;
// anything before it may have been sent by the client, so it is never used.
// proxyAddr is the address the StartOS reverse proxy connects from: the container's default
// gateway. X-Forwarded-For is believed only from it; anyone else reaching the port directly
// (another service on the bridge, a build sharing the service's network) could invent it.
var proxyAddr = defaultGateway()

// defaultGateway reads the IPv4 default route from /proc/net/route.
func defaultGateway() string {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 3 || f[1] != "00000000" {
			continue
		}
		g, err := strconv.ParseUint(f[2], 16, 32)
		if err != nil {
			continue
		}
		return net.IPv4(byte(g), byte(g>>8), byte(g>>16), byte(g>>24)).String()
	}
	return ""
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if proxyAddr == "" || host != proxyAddr {
		return host
	}
	if xffs := r.Header.Values("X-Forwarded-For"); len(xffs) > 0 {
		all := strings.Split(xffs[len(xffs)-1], ",")
		if ip := net.ParseIP(strings.TrimSpace(all[len(all)-1])); ip != nil {
			return ip.String()
		}
	}
	return host
}

// locked reports whether ip must wait before trying to log in again.
func (a *auth) locked(ip string) (bool, int) {
	ip = netaddr.Key(ip)
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.fails[ip]
	if f == nil {
		f = a.fails[overflowKey] // an address with no entry of its own shares this one
	}
	if f == nil {
		return false, 0
	}
	if wait := time.Until(f.lockUntil); wait > 0 {
		return true, int(wait.Seconds()) + 1
	}
	return false, 0
}

// overflowKey is where failures are counted when the table has no room for their address.
const overflowKey = "overflow"

func (a *auth) recordFailure(ip string) {
	ip = netaddr.Key(ip)
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	f := a.fails[ip]
	if f == nil && len(a.fails) >= maxFailEntries {
		// Bounded: expired entries are swept by flush; if the table is still full, drop
		// entries that are not locking anyone out.
		for k, old := range a.fails {
			if k != overflowKey && now.After(old.lockUntil) {
				delete(a.fails, k)
				if len(a.fails) < maxFailEntries/2 {
					break
				}
			}
		}
		if len(a.fails) >= maxFailEntries {
			// Still full: count this address under one shared entry, which locks like any
			// other, rather than let new addresses guess without limit.
			ip = overflowKey
			f = a.fails[ip]
		}
	}
	if f == nil || (now.Sub(f.first) > loginFailWindow && now.After(f.lockUntil)) {
		f = &failState{first: now}
		a.fails[ip] = f
	}
	f.count++
	if f.count >= loginFailLimit {
		if f.lockFor == 0 {
			f.lockFor = 30 * time.Second
		} else if f.lockFor < 15*time.Minute {
			f.lockFor *= 2
		}
		f.lockUntil = now.Add(f.lockFor)
		f.count = 0
		f.first = now
	}
}

// login checks the password and, if right, creates a session. configured is false when no
// password has been set at all.
func (a *auth) login(ip, password string) (token, csrf string, ok, configured bool) {
	a.mu.Lock()
	want := a.password
	a.mu.Unlock()
	if want == "" {
		return "", "", false, false
	}
	// Compare digests so the comparison takes the same time whatever the lengths.
	got, exp := sha256.Sum256([]byte(password)), sha256.Sum256([]byte(want))
	if subtle.ConstantTimeCompare(got[:], exp[:]) != 1 {
		return "", "", false, true
	}
	token, csrf = randToken(32), randToken(24)
	now := time.Now().UTC()
	a.mu.Lock()
	delete(a.fails, ip)
	if len(a.sessions) >= maxSessions {
		var oldestKey string
		var oldest time.Time
		for k, s := range a.sessions {
			if oldestKey == "" || s.LastSeen.Before(oldest) {
				oldestKey, oldest = k, s.LastSeen
			}
		}
		delete(a.sessions, oldestKey)
	}
	a.sessions[hashHex(token)] = &session{CSRF: csrf, Created: now, LastSeen: now}
	a.dirty = true
	a.mu.Unlock()
	return token, csrf, true, true
}

// lookup returns the session for a request, if it carries a valid cookie.
func (a *auth) lookup(r *http.Request) (*session, string) {
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return nil, ""
	}
	key := hashHex(c.Value)
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[key]
	if s == nil {
		return nil, ""
	}
	now := time.Now().UTC()
	if now.Sub(s.Created) > sessionLifetime || now.Sub(s.LastSeen) > sessionIdle {
		delete(a.sessions, key)
		a.dirty = true
		return nil, ""
	}
	if now.Sub(s.LastSeen) > time.Minute {
		s.LastSeen = now
		a.dirty = true
	}
	cp := *s
	return &cp, key
}

func (a *auth) logout(key string) {
	a.mu.Lock()
	delete(a.sessions, key)
	a.dirty = true
	a.mu.Unlock()
}

func setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		// StartOS terminates TLS and says so; on plain-HTTP LAN addresses the cookie must still work.
		Secure: strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") || r.TLS != nil,
	})
}
