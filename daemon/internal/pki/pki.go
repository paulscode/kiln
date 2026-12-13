// Package pki is Kiln's private certificate authority: one CA per install, a server
// certificate for the build port, and a client certificate per enrolled workstation.
//
// The CA never leaves the server. Workstations trust it explicitly (buildx `cacert=`), so
// nothing here depends on, or adds to, any system trust store.
package pki

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/paulscode/kiln/daemon/internal/config"
	"github.com/paulscode/kiln/daemon/internal/fsutil"
	"github.com/paulscode/kiln/daemon/internal/model"
)

const (
	caLifetime     = 10 * 365 * 24 * time.Hour
	serverLifetime = 2 * 365 * 24 * time.Hour
	// Certificates are back-dated a little so a workstation whose clock runs slightly
	// behind the server does not reject them as "not yet valid".
	backdate = 10 * time.Minute
)

type Authority struct {
	mu        sync.Mutex
	dir       string
	caCert    *x509.Certificate
	caKey     *ecdsa.PrivateKey
	serverKey *ecdsa.PrivateKey

	serverCert  *tls.Certificate
	serverHosts string // sorted, joined: the SAN set serverCert was issued for
}

func (a *Authority) caCertPath() string    { return filepath.Join(a.dir, "ca.pem") }
func (a *Authority) caKeyPath() string     { return filepath.Join(a.dir, "ca-key.pem") }
func (a *Authority) serverKeyPath() string { return filepath.Join(a.dir, "server-key.pem") }

// Open loads the CA and server key from dir, creating them on first use.
func Open(dir string) (*Authority, error) {
	a := &Authority{dir: dir}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := a.load(); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("loading the certificate authority: %w", err)
		}
		if err := a.generate(); err != nil {
			return nil, err
		}
	}
	return a, nil
}

func (a *Authority) load() error {
	certPEM, err := os.ReadFile(a.caCertPath())
	if err != nil {
		return err
	}
	keyPEM, err := os.ReadFile(a.caKeyPath())
	if err != nil {
		return err
	}
	cert, err := parseCert(certPEM)
	if err != nil {
		return err
	}
	key, err := parseECKey(keyPEM)
	if err != nil {
		return err
	}
	skPEM, err := os.ReadFile(a.serverKeyPath())
	if err != nil {
		return err
	}
	sk, err := parseECKey(skPEM)
	if err != nil {
		return err
	}
	// A reset interrupted between its writes can leave a certificate from one CA beside the
	// key of another. Treat that as no CA at all: a fresh one is made, and every client was
	// already revoked by the reset.
	if pub, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok || !pub.Equal(&key.PublicKey) {
		return fmt.Errorf("the CA certificate does not match its key: %w", os.ErrNotExist)
	}
	a.caCert, a.caKey, a.serverKey = cert, key, sk
	return nil
}

func (a *Authority) generate() error {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          randSerial(),
		Subject:               pkix.Name{CommonName: "Kiln CA", Organization: []string{"Kiln"}},
		NotBefore:             now.Add(-backdate),
		NotAfter:              now.Add(caLifetime),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	caKeyPEM, err := encodeECKey(caKey)
	if err != nil {
		return err
	}
	serverKeyPEM, err := encodeECKey(serverKey)
	if err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(a.caKeyPath(), caKeyPEM, 0o600); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(a.serverKeyPath(), serverKeyPEM, 0o600); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(a.caCertPath(), encodeCert(der), 0o644); err != nil {
		return err
	}
	a.caCert, a.caKey, a.serverKey = cert, caKey, serverKey
	a.serverCert, a.serverHosts = nil, ""
	return nil
}

// Reset replaces the CA and the server key. Every certificate issued before becomes invalid.
func (a *Authority) Reset() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.generate()
}

// CAPEM returns the CA certificate in PEM form.
func (a *Authority) CAPEM() []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	return encodeCert(a.caCert.Raw)
}

// Pool returns a pool holding only Kiln's CA, for verifying client certificates.
func (a *Authority) Pool() *x509.CertPool {
	a.mu.Lock()
	defer a.mu.Unlock()
	pool := x509.NewCertPool()
	pool.AddCert(a.caCert)
	return pool
}

// Info describes the CA for the dashboard.
func (a *Authority) Info() model.CaInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	spki, _ := x509.MarshalPKIXPublicKey(&a.serverKey.PublicKey)
	sum := sha256.Sum256(spki)
	return model.CaInfo{
		Fingerprint: Fingerprint(a.caCert),
		CreatedAt:   a.caCert.NotBefore.Add(backdate).UTC(),
		ExpiresAt:   a.caCert.NotAfter.UTC(),
		Pin:         "sha256//" + base64.StdEncoding.EncodeToString(sum[:]),
		ServerName:  config.ServerName,
	}
}

// ServerCertificate returns the build port's certificate, valid for the fixed server name.
// It is reissued as expiry nears, always for the same key (so the enrollment pin holds).
func (a *Authority) ServerCertificate() (*tls.Certificate, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// The fixed server name only. Every client verifies that name (buildx's servername=, the
	// enrollment script's pinned key), and the certificate is shown to anyone who connects:
	// listing the server's addresses in it would tell a scanner on a published port the LAN
	// addresses, the .local name and any onion address.
	set := map[string]bool{config.ServerName: true}
	names := make([]string, 0, len(set))
	for h := range set {
		names = append(names, h)
	}
	sort.Strings(names)
	key := strings.Join(names, ",")
	if a.serverCert != nil && a.serverHosts == key && time.Until(a.serverCert.Leaf.NotAfter) > 30*24*time.Hour {
		return a.serverCert, nil
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          randSerial(),
		Subject:               pkix.Name{CommonName: config.ServerName, Organization: []string{"Kiln"}},
		NotBefore:             now.Add(-backdate),
		NotAfter:              now.Add(serverLifetime),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	if tmpl.NotAfter.After(a.caCert.NotAfter) {
		tmpl.NotAfter = a.caCert.NotAfter
	}
	for _, h := range names {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.caCert, &a.serverKey.PublicKey, a.caKey)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	a.serverCert = &tls.Certificate{
		Certificate: [][]byte{der, a.caCert.Raw},
		PrivateKey:  a.serverKey,
		Leaf:        leaf,
	}
	a.serverHosts = key
	return a.serverCert, nil
}

// Issued is a freshly signed client certificate.
type Issued struct {
	CertPEM     []byte
	KeyPEM      []byte // only when the key was generated here
	Fingerprint string
	NotAfter    time.Time
}

func (a *Authority) signClient(pub crypto.PublicKey, clientID, name string, days int) (*Issued, error) {
	if days < 1 {
		days = 365
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: randSerial(),
		// The client id is the identity; the name is only a label for humans reading the cert.
		Subject:               pkix.Name{CommonName: clientID, Organization: []string{"Kiln client"}, OrganizationalUnit: []string{name}},
		NotBefore:             now.Add(-backdate),
		NotAfter:              now.Add(time.Duration(days) * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	if tmpl.NotAfter.After(a.caCert.NotAfter) {
		tmpl.NotAfter = a.caCert.NotAfter
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.caCert, pub, a.caKey)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &Issued{CertPEM: encodeCert(der), Fingerprint: Fingerprint(cert), NotAfter: cert.NotAfter.UTC()}, nil
}

// SignCSR signs a workstation's certificate request. Only the public key is taken from the
// request; the subject and extensions are set by Kiln.
func (a *Authority) SignCSR(csrPEM []byte, clientID, name string, days int) (*Issued, error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil || !strings.Contains(block.Type, "CERTIFICATE REQUEST") {
		return nil, errors.New("the request is not a PEM certificate signing request")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("could not parse the certificate request: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, errors.New("the certificate request's signature is not valid")
	}
	switch k := csr.PublicKey.(type) {
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() && k.Curve != elliptic.P384() {
			return nil, errors.New("unsupported elliptic curve: use P-256 or P-384")
		}
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			return nil, errors.New("RSA keys must be at least 2048 bits")
		}
	case ed25519.PublicKey:
	default:
		return nil, errors.New("unsupported key type")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.signClient(csr.PublicKey, clientID, name, days)
}

// IssueBundle makes a key and certificate on the server, for clients that cannot run the
// enrollment script. The key is returned to the caller and not kept.
func (a *Authority) IssueBundle(clientID, name string, days int) (*Issued, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	iss, err := a.signClient(&key.PublicKey, clientID, name, days)
	if err != nil {
		return nil, err
	}
	iss.KeyPEM, err = encodeECKey(key)
	if err != nil {
		return nil, err
	}
	return iss, nil
}

// Fingerprint is the SHA-256 of a certificate's DER encoding, as colon-separated hex.
func Fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	var b strings.Builder
	for i := 0; i < len(h); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(h[i : i+2])
	}
	return b.String()
}

func randSerial() *big.Int {
	limit := new(big.Int).Lsh(big.NewInt(1), 127)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		panic(err)
	}
	return n.Add(n, big.NewInt(1))
}

func encodeCert(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func encodeECKey(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

func parseCert(data []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM certificate found")
	}
	return x509.ParseCertificate(block.Bytes)
}

func parseECKey(data []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM key found")
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if ec, ok := k.(*ecdsa.PrivateKey); ok {
			return ec, nil
		}
		return nil, errors.New("not an ECDSA key")
	}
	return x509.ParseECPrivateKey(block.Bytes)
}
