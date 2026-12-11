package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"testing"
	"time"

	"github.com/paulscode/kiln/daemon/internal/config"
)

func csrFor(t *testing.T, key any, cn string) []byte {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:  pkix.Name{CommonName: cn, Organization: []string{"Evil Corp"}},
		DNSNames: []string{"kiln", "attacker.example"},
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func TestServerCertificateCoversFixedNameAndHosts(t *testing.T) {
	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cert, err := a.ServerCertificate([]string{"192.168.1.50", "box.local", "fd00::1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{config.ServerName, "box.local", "192.168.1.50", "fd00::1"} {
		if _, err := cert.Leaf.Verify(x509.VerifyOptions{Roots: a.Pool(), DNSName: name}); err != nil {
			t.Errorf("server certificate does not verify for %q: %v", name, err)
		}
	}
	if _, err := cert.Leaf.Verify(x509.VerifyOptions{Roots: a.Pool(), DNSName: "other.example"}); err == nil {
		t.Error("server certificate verified for a name it should not cover")
	}
	// Same hosts → same certificate; different hosts → reissued, same key (so the pin holds).
	again, _ := a.ServerCertificate([]string{"fd00::1", "box.local", "192.168.1.50"})
	if again != cert {
		t.Error("the certificate was reissued although the hosts did not change")
	}
	pin := a.Info().Pin
	other, _ := a.ServerCertificate([]string{"10.0.0.9"})
	if other == cert || !other.Leaf.IPAddresses[0].Equal(net.ParseIP("10.0.0.9")) && len(other.Leaf.IPAddresses) == 0 {
		t.Error("the certificate did not follow the new hosts")
	}
	if a.Info().Pin != pin {
		t.Error("the public-key pin changed when the certificate was reissued")
	}
}

func TestSignCSRTakesOnlyThePublicKey(t *testing.T) {
	a, _ := Open(t.TempDir())
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	iss, err := a.SignCSR(csrFor(t, key, "root"), "client-123", "My Laptop", 30)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(iss.CertPEM)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if cert.Subject.CommonName != "client-123" {
		t.Errorf("subject came from the request: %q", cert.Subject.CommonName)
	}
	if len(cert.DNSNames) != 0 || cert.IsCA {
		t.Errorf("the request's extensions leaked into the certificate: %v CA=%v", cert.DNSNames, cert.IsCA)
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: a.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Errorf("client certificate does not verify for client auth: %v", err)
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: a.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err == nil {
		t.Error("a client certificate is usable as a server certificate")
	}
	if d := time.Until(cert.NotAfter); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Errorf("unexpected lifetime: %v", d)
	}
	if iss.Fingerprint != Fingerprint(cert) || len(iss.Fingerprint) != 95 {
		t.Errorf("bad fingerprint %q", iss.Fingerprint)
	}
}

func TestSignCSRRejectsWeakOrBrokenRequests(t *testing.T) {
	a, _ := Open(t.TempDir())
	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	if _, err := a.SignCSR(csrFor(t, weak, "x"), "id", "n", 1); err == nil {
		t.Error("a 1024-bit RSA key was accepted")
	}
	for _, junk := range [][]byte{nil, []byte("hello"), []byte("-----BEGIN CERTIFICATE REQUEST-----\nAAAA\n-----END CERTIFICATE REQUEST-----\n")} {
		if _, err := a.SignCSR(junk, "id", "n", 1); err == nil {
			t.Errorf("junk request %q was accepted", junk)
		}
	}
	// A request whose signature does not match its key.
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	good := csrFor(t, key, "x")
	block, _ := pem.Decode(good)
	block.Bytes[len(block.Bytes)-3] ^= 0xff
	if _, err := a.SignCSR(pem.EncodeToMemory(block), "id", "n", 1); err == nil {
		t.Error("a request with a bad signature was accepted")
	}
}

func TestAuthorityPersistsAndResets(t *testing.T) {
	dir := t.TempDir()
	a, _ := Open(dir)
	info := a.Info()
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b.Info().Fingerprint != info.Fingerprint || b.Info().Pin != info.Pin {
		t.Fatal("reopening produced a different authority")
	}
	old, _ := a.IssueBundle("c1", "one", 10)
	if err := a.Reset(); err != nil {
		t.Fatal(err)
	}
	if a.Info().Fingerprint == info.Fingerprint || a.Info().Pin == info.Pin {
		t.Fatal("reset kept the old CA or server key")
	}
	block, _ := pem.Decode(old.CertPEM)
	cert, _ := x509.ParseCertificate(block.Bytes)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: a.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err == nil {
		t.Fatal("a certificate from before the reset still verifies")
	}
}
