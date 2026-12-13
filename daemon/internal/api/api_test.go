package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeStore(t *testing.T, path, password string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(`{"uiPassword":"`+password+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoginSessionsAndLockout(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store.json")
	writeStore(t, store, "correct horse")
	a := newAuth(dir, store)

	if _, _, ok, configured := a.login("1.1.1.1", "wrong"); ok || !configured {
		t.Fatal("a wrong password was accepted")
	}
	token, csrf, ok, _ := a.login("1.1.1.1", "correct horse")
	if !ok || token == "" || csrf == "" {
		t.Fatal("the right password was refused")
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
	if sess, _ := a.lookup(req); sess == nil || sess.CSRF != csrf {
		t.Fatal("the session cookie was not recognised")
	}
	bad := httptest.NewRequest("GET", "/", nil)
	bad.AddCookie(&http.Cookie{Name: cookieName, Value: token + "x"})
	if sess, _ := a.lookup(bad); sess != nil {
		t.Fatal("a forged cookie was accepted")
	}

	// Sessions survive a restart, stored only as hashes.
	a.flush()
	raw, _ := os.ReadFile(filepath.Join(dir, "sessions.json"))
	if strings.Contains(string(raw), token) || strings.Contains(string(raw), "correct horse") {
		t.Fatal("sessions.json holds a usable token or the password")
	}
	b := newAuth(dir, store)
	if sess, _ := b.lookup(req); sess == nil {
		t.Fatal("the session did not survive a restart")
	}

	// Changing the password signs everyone out, in a running daemon and across a restart.
	writeStore(t, store, "new password")
	b.reloadPassword()
	if sess, _ := b.lookup(req); sess != nil {
		t.Fatal("a session outlived a password change")
	}
	c := newAuth(dir, store)
	if sess, _ := c.lookup(req); sess != nil {
		t.Fatal("a session outlived a password change across a restart")
	}

	// Repeated failures lock the address out; other addresses are unaffected.
	for i := 0; i < loginFailLimit; i++ {
		c.recordFailure("9.9.9.9")
	}
	if locked, wait := c.locked("9.9.9.9"); !locked || wait < 1 {
		t.Fatal("no lockout after repeated failures")
	}
	if locked, _ := c.locked("8.8.8.8"); locked {
		t.Fatal("another address was locked out")
	}

	// With the table full of locked addresses, a new address is still limited.
	for i := 0; len(c.fails) < maxFailEntries; i++ {
		ip := fmt.Sprintf("2001:db8:%x::1", i)
		for j := 0; j < loginFailLimit; j++ {
			c.recordFailure(ip)
		}
	}
	for i := 0; i < loginFailLimit; i++ {
		c.recordFailure("203.0.113.7")
	}
	if locked, _ := c.locked("203.0.113.7"); !locked {
		t.Fatal("a full table let a new address guess without limit")
	}
}

func TestNoPasswordMeansNoLogin(t *testing.T) {
	dir := t.TempDir()
	a := newAuth(dir, filepath.Join(dir, "missing.json"))
	if _, _, ok, configured := a.login("1.1.1.1", ""); ok || configured {
		t.Fatal("login succeeded with no password configured")
	}
}

func TestClientIPPrefersTheProxyHeader(t *testing.T) {
	proxyAddr = "10.0.3.1"
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.3.1:5555"
	if got := clientIP(r); got != "10.0.3.1" {
		t.Errorf("without header: %q", got)
	}
	r.Header.Set("X-Forwarded-For", "192.168.1.20")
	if got := clientIP(r); got != "192.168.1.20" {
		t.Errorf("with header: %q", got)
	}
	// A client-supplied entry before the proxy's own must not decide the address.
	r.Header.Set("X-Forwarded-For", "6.6.6.6, 192.168.1.20")
	if got := clientIP(r); got != "192.168.1.20" {
		t.Errorf("with a spoofed first entry: %q", got)
	}
	r.Header.Set("X-Forwarded-For", "not-an-ip")
	if got := clientIP(r); got != "10.0.3.1" {
		t.Errorf("with a junk header: %q", got)
	}
}

func TestSameOrigin(t *testing.T) {
	r := httptest.NewRequest("POST", "http://kiln.local/api/v1/session", nil)
	if !sameOrigin(r) {
		t.Error("a request without Origin was refused")
	}
	r.Header.Set("Origin", "https://kiln.local")
	if !sameOrigin(r) {
		t.Error("a same-host Origin was refused")
	}
	r.Header.Set("Origin", "https://evil.example")
	if sameOrigin(r) {
		t.Error("a cross-site Origin was accepted")
	}
}

func TestStaticServesTheAppShellForClientRoutes(t *testing.T) {
	h := securityHeaders(newStatic())
	for _, p := range []string{"/", "/builds/abc123", "/settings"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), "<title>Kiln</title>") {
			t.Errorf("%s: %d", p, w.Code)
		}
		if w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: security headers missing", p)
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: the app shell must be revalidated, got %q", p, cc)
		}
	}
	for _, p := range []string{"/assets/missing.js", "/favicon.ico", "/../../etc/passwd.txt"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != 404 {
			t.Errorf("%s: %d, want 404", p, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d", w.Code)
	}
}

func TestErrorShape(t *testing.T) {
	w := httptest.NewRecorder()
	writeError(w, 409, "conflict", "nope")
	var body map[string]map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["error"]["code"] != "conflict" || body["error"]["message"] != "nope" {
		t.Fatalf("error body: %s", w.Body.String())
	}
}

func TestForwardedForIsBelievedOnlyFromTheProxy(t *testing.T) {
	proxyAddr = "10.0.3.1"
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.3.27:4444" // another service on the bridge, not the proxy
	r.Header.Set("X-Forwarded-For", "6.6.6.6")
	if got := clientIP(r); got != "10.0.3.27" {
		t.Errorf("a header from a non-proxy peer was believed: %q", got)
	}
}
