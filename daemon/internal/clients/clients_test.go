package clients

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/pki"
)

func newRegistry(t *testing.T, dir string) (*Registry, *pki.Authority) {
	t.Helper()
	hub := events.NewHub()
	ca, err := pki.Open(filepath.Join(dir, "pki"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open(filepath.Join(dir, "clients.json"), hub, activity.Open(filepath.Join(dir, "activity.json"), hub), ca, func() int { return 90 })
	if err != nil {
		t.Fatal(err)
	}
	return r, ca
}

func csr(t *testing.T) []byte {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "x"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func TestEnrollmentLifecycle(t *testing.T) {
	dir := t.TempDir()
	r, _ := newRegistry(t, dir)
	c, enr, err := r.Create("  My   Laptop ", "desk", 7)
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "My Laptop" || c.Status != model.ClientPending || c.ExpiresAt != nil {
		t.Fatalf("new client: %+v", c)
	}
	if name, ok := r.Peek(enr.Code); !ok || name != "My Laptop" {
		t.Fatal("a fresh code does not peek")
	}
	// Codes are compared without regard to case or dashes.
	res, err := r.Enroll(NormalizeCode(enr.Code), csr(t), "192.168.1.9")
	if err != nil {
		t.Fatal(err)
	}
	got := res.Client
	if got.Status != model.ClientActive || got.Fingerprint == "" || got.EnrolledAt == nil || got.ServerGeneratedKey {
		t.Fatalf("after enrollment: %+v", got)
	}
	if d := time.Until(*got.ExpiresAt); d < 6*24*time.Hour || d > 8*24*time.Hour {
		t.Errorf("the requested 7-day lifetime was not used: %v", d)
	}
	if _, err := r.Enroll(enr.Code, csr(t), "x"); !errors.Is(err, ErrBadCode) {
		t.Fatalf("a used code was accepted again: %v", err)
	}
	if id, name, ok, _ := r.Authorize(got.Fingerprint); !ok || id != c.ID || name != "My Laptop" {
		t.Fatal("the enrolled certificate is not authorized")
	}

	// Renewal: a new code replaces the fingerprint; the old certificate stops working.
	enr2, err := r.NewEnrollment(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	res2, err := r.Enroll(enr2.Code, csr(t), "192.168.1.9")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := r.Authorize(got.Fingerprint); ok {
		t.Fatal("the pre-renewal certificate is still authorized")
	}
	if _, _, ok, _ := r.Authorize(res2.Client.Fingerprint); !ok {
		t.Fatal("the renewed certificate is not authorized")
	}

	// State survives a restart; live connection counts do not.
	r.ConnOpened(c.ID, "192.168.1.9")
	r.ConnClosed(c.ID, 100, 200)
	r.BuildSeen(c.ID)
	r.Flush()
	r2, _ := newRegistry(t, dir)
	back, ok := r2.Get(c.ID)
	if !ok || back.Status != model.ClientActive || back.BytesIn != 100 || back.BytesOut != 200 || back.Builds != 1 || back.Connections != 0 {
		t.Fatalf("after reload: %+v", back)
	}
	if _, _, ok, _ := r2.Authorize(res2.Client.Fingerprint); !ok {
		t.Fatal("authorization did not survive a reload")
	}
}

func TestRevokeAndDelete(t *testing.T) {
	r, _ := newRegistry(t, t.TempDir())
	var dropped []string
	r.OnRevoke(func(id string) { dropped = append(dropped, id) })
	c, enr, _ := r.Create("one", "", 0)
	res, _ := r.Enroll(enr.Code, csr(t), "x")
	if _, err := r.Revoke(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := r.Authorize(res.Client.Fingerprint); ok {
		t.Fatal("a revoked certificate is still authorized")
	}
	if len(dropped) != 1 || dropped[0] != c.ID {
		t.Fatalf("live connections were not dropped: %v", dropped)
	}
	if _, err := r.NewEnrollment(c.ID); err == nil {
		t.Fatal("a revoked client could enroll again")
	}
	if _, err := r.Bundle(c.ID); err == nil {
		t.Fatal("a revoked client could get a bundle")
	}
	// A revoked client's name is free again.
	if _, _, err := r.Create("one", "", 0); err != nil {
		t.Fatalf("name of a revoked client is not reusable: %v", err)
	}
	if err := r.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get(c.ID); ok {
		t.Fatal("the client is still there after delete")
	}
	if err := r.Delete(c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting twice: %v", err)
	}
}

func TestNamesAndCodes(t *testing.T) {
	r, _ := newRegistry(t, t.TempDir())
	if _, _, err := r.Create("", "", 0); !errors.Is(err, ErrInvalidName) {
		t.Errorf("empty name: %v", err)
	}
	if _, _, err := r.Create("a\x00b", "", 0); !errors.Is(err, ErrInvalidName) {
		t.Errorf("control character in name: %v", err)
	}
	if _, _, err := r.Create("dup", "", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Create("DUP", "", 0); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate name: %v", err)
	}
	if _, ok := r.Peek("AAAA-BBBB-CCCC"); ok {
		t.Error("an unknown code peeked")
	}
	if _, err := r.Enroll("AAAA-BBBB-CCCC", csr(t), "x"); !errors.Is(err, ErrBadCode) {
		t.Errorf("an unknown code enrolled: %v", err)
	}
	// A new code for the same client invalidates the previous one.
	c, first, _ := r.Create("two", "", 0)
	second, _ := r.NewEnrollment(c.ID)
	if _, ok := r.Peek(first.Code); ok {
		t.Error("the superseded code still works")
	}
	if _, ok := r.Peek(second.Code); !ok {
		t.Error("the new code does not work")
	}
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		code := newCode()
		if len(code) != 14 || seen[code] {
			t.Fatalf("bad or repeated code %q", code)
		}
		seen[code] = true
	}
}

func TestBundleAndRevokeAll(t *testing.T) {
	r, _ := newRegistry(t, t.TempDir())
	c, _, _ := r.Create("ci", "", 0)
	b, err := r.Bundle(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.KeyPem == "" || b.CertPem == "" || b.CaPem == "" || !b.Client.ServerGeneratedKey || b.Client.Status != model.ClientActive {
		t.Fatalf("bundle: %+v", b.Client)
	}
	if _, _, ok, _ := r.Authorize(b.Client.Fingerprint); !ok {
		t.Fatal("a bundled certificate is not authorized")
	}
	r.RevokeAll()
	if _, _, ok, _ := r.Authorize(b.Client.Fingerprint); ok {
		t.Fatal("RevokeAll left a certificate authorized")
	}
	if n := r.Counts(); n.Active != 0 || n.Total != 1 {
		t.Fatalf("counts after RevokeAll: %+v", n)
	}
}

func TestEnrollmentCodesSurviveARestartAndAreNotStoredInTheClear(t *testing.T) {
	dir := t.TempDir()
	r, _ := newRegistry(t, dir)
	_, enr, _ := r.Create("laptop", "", 0)
	raw, _ := os.ReadFile(filepath.Join(dir, "clients.json"))
	if strings.Contains(string(raw), NormalizeCode(enr.Code)) || strings.Contains(string(raw), enr.Code) {
		t.Fatal("clients.json holds a usable enrollment code")
	}
	r2, _ := newRegistry(t, dir)
	if _, err := r2.Enroll(enr.Code, csr(t), "x"); err != nil {
		t.Fatalf("a code issued before a restart no longer works: %v", err)
	}
	r3, _ := newRegistry(t, dir)
	if _, ok := r3.Peek(enr.Code); ok {
		t.Fatal("a used code came back after a restart")
	}
}
