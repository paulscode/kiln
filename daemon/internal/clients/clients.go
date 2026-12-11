// Package clients is the registry of workstations allowed to build on this node. Each one
// is a client certificate signed by Kiln's CA; the registry is what makes revocation
// immediate, because the build port checks it on every connection.
package clients

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/fsutil"
	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/pki"
)

var (
	ErrNotFound    = errors.New("no such client")
	ErrConflict    = errors.New("a client with that name already exists")
	ErrBadCode     = errors.New("that enrollment code is not valid or has expired")
	ErrInvalidName = errors.New("a client name needs 1 to 64 characters")
)

// EnrollmentTTL is how long a one-time enrollment code stays valid.
const EnrollmentTTL = 15 * time.Minute

type enrollment struct {
	clientID  string
	expiresAt time.Time
}

// record is a client as persisted: the API view plus what only the registry needs.
type record struct {
	model.Client
	// CertDays is the certificate lifetime chosen when the client was added; 0 = the default.
	CertDays int `json:"certDays,omitempty"`
}

type Registry struct {
	mu       sync.Mutex
	path     string
	hub      *events.Hub
	act      *activity.Log
	ca       *pki.Authority
	certDays func() int

	clients map[string]*record
	byFP    map[string]string
	codes   map[string]*enrollment
	live    map[string]int
	dirty   bool

	onRevoke func(clientID string)
}

type file struct {
	Clients []*record `json:"clients"`
	// Outstanding enrollment codes, by the SHA-256 of the normalised code, so a restart does
	// not void a code the owner was just shown and the file never holds a usable code.
	Codes map[string]storedCode `json:"codes,omitempty"`
}

type storedCode struct {
	ClientID  string    `json:"clientId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// codeKey is how a code is stored and looked up.
func codeKey(code string) string {
	sum := sha256.Sum256([]byte("kiln-enroll:" + NormalizeCode(code)))
	return hex.EncodeToString(sum[:])
}

// Open loads the registry from path.
func Open(path string, hub *events.Hub, act *activity.Log, ca *pki.Authority, certDays func() int) (*Registry, error) {
	r := &Registry{
		path: path, hub: hub, act: act, ca: ca, certDays: certDays,
		clients: map[string]*record{},
		byFP:    map[string]string{},
		codes:   map[string]*enrollment{},
		live:    map[string]int{},
	}
	var f file
	if _, err := fsutil.ReadJSON(path, &f); err != nil {
		return nil, fmt.Errorf("reading the client registry: %w", err)
	}
	for _, c := range f.Clients {
		if c == nil || c.ID == "" {
			continue
		}
		c.Connections = 0
		r.clients[c.ID] = c
		if c.Fingerprint != "" && c.Status == model.ClientActive {
			r.byFP[c.Fingerprint] = c.ID
		}
	}
	for k, sc := range f.Codes {
		if c := r.clients[sc.ClientID]; c != nil && c.Status != model.ClientRevoked && time.Now().Before(sc.ExpiresAt) {
			r.codes[k] = &enrollment{clientID: sc.ClientID, expiresAt: sc.ExpiresAt}
		}
	}
	return r, nil
}

// OnRevoke registers the callback that drops a client's open connections.
func (r *Registry) OnRevoke(fn func(clientID string)) {
	r.mu.Lock()
	r.onRevoke = fn
	r.mu.Unlock()
}

func randString(alphabet string, n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	out := make([]byte, n)
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out)
}

// Enrollment codes avoid look-alike characters (no 0/O, 1/I/L).
const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func newCode() string {
	raw := randString(codeAlphabet, 12)
	return raw[0:4] + "-" + raw[4:8] + "-" + raw[8:12]
}

// NormalizeCode strips separators and case so a code can be compared.
func NormalizeCode(code string) string {
	var b strings.Builder
	for _, c := range strings.ToUpper(code) {
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func cleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len(name) > 64 {
		return "", ErrInvalidName
	}
	for _, c := range name {
		if c < 0x20 || c == 0x7f {
			return "", ErrInvalidName
		}
	}
	return name, nil
}

// view returns a copy with the computed fields filled in. Call with the lock held.
func (r *Registry) view(c *record) model.Client {
	out := c.Client
	out.Connections = r.live[c.ID]
	if out.Status == model.ClientActive && out.ExpiresAt != nil && time.Now().After(*out.ExpiresAt) {
		out.Status = model.ClientExpired
	}
	return out
}

func (r *Registry) saveLocked() error {
	f := file{Clients: make([]*record, 0, len(r.clients))}
	for _, c := range r.clients {
		cp := *c
		cp.Connections = 0
		f.Clients = append(f.Clients, &cp)
	}
	sort.Slice(f.Clients, func(i, j int) bool { return f.Clients[i].CreatedAt.Before(f.Clients[j].CreatedAt) })
	f.Codes = map[string]storedCode{}
	for k, e := range r.codes {
		if time.Now().Before(e.expiresAt) {
			f.Codes[k] = storedCode{ClientID: e.clientID, ExpiresAt: e.expiresAt}
		}
	}
	r.dirty = false
	return fsutil.WriteJSON(r.path, f, 0o600)
}

func (r *Registry) publish(c model.Client) { r.hub.Publish("client", c) }

// List returns every client, newest first.
func (r *Registry) List() []model.Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]model.Client, 0, len(r.clients))
	for _, c := range r.clients {
		out = append(out, r.view(c))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// Get returns one client.
func (r *Registry) Get(id string) (model.Client, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.clients[id]
	if !ok {
		return model.Client{}, false
	}
	return r.view(c), true
}

// Name returns a client's display name, or "" when unknown.
func (r *Registry) Name(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.clients[id]; ok {
		return c.Name
	}
	return ""
}

// Counts summarises the registry for the overview.
func (r *Registry) Counts() model.ClientCounts {
	r.mu.Lock()
	defer r.mu.Unlock()
	var n model.ClientCounts
	for _, c := range r.clients {
		v := r.view(c)
		n.Total++
		switch v.Status {
		case model.ClientActive:
			n.Active++
		case model.ClientPending:
			n.Pending++
		}
		if v.Connections > 0 {
			n.Connected++
		}
	}
	return n
}

func (r *Registry) newEnrollmentLocked(id string) model.Enrollment {
	for code, e := range r.codes {
		if e.clientID == id || time.Now().After(e.expiresAt) {
			delete(r.codes, code)
		}
	}
	code := newCode()
	exp := time.Now().Add(EnrollmentTTL).UTC()
	r.codes[codeKey(code)] = &enrollment{clientID: id, expiresAt: exp}
	_ = r.saveLocked()
	return model.Enrollment{ClientID: id, Code: code, ExpiresAt: exp}
}

// Create registers a new, not-yet-enrolled client and returns a one-time enrollment code.
func (r *Registry) Create(name, note string, days int) (model.Client, model.Enrollment, error) {
	name, err := cleanName(name)
	if err != nil {
		return model.Client{}, model.Enrollment{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.clients {
		if strings.EqualFold(c.Name, name) && c.Status != model.ClientRevoked {
			return model.Client{}, model.Enrollment{}, ErrConflict
		}
	}
	if days < 0 || days > 3650 {
		return model.Client{}, model.Enrollment{}, errors.New("certificate lifetime must be between 1 and 3650 days")
	}
	c := &record{
		Client: model.Client{
			ID:        randString("abcdefghjkmnpqrstuvwxyz23456789", 8),
			Name:      name,
			Note:      strings.TrimSpace(note),
			Status:    model.ClientPending,
			CreatedAt: time.Now().UTC(),
		},
		CertDays: days,
	}
	r.clients[c.ID] = c
	if err := r.saveLocked(); err != nil {
		delete(r.clients, c.ID)
		return model.Client{}, model.Enrollment{}, err
	}
	enr := r.newEnrollmentLocked(c.ID)
	v := r.view(c)
	r.publish(v)
	r.act.Info("client.created", fmt.Sprintf("Client %q was added and is waiting to enroll", c.Name), activity.Client(c.ID))
	return v, enr, nil
}

// NewEnrollment issues a fresh one-time code for an existing client (first enrollment, or
// renewal of an expiring certificate).
func (r *Registry) NewEnrollment(id string) (model.Enrollment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.clients[id]
	if !ok {
		return model.Enrollment{}, ErrNotFound
	}
	if c.Status == model.ClientRevoked {
		return model.Enrollment{}, errors.New("a revoked client cannot enroll again; add a new client")
	}
	return r.newEnrollmentLocked(id), nil
}

// Peek reports whether code is currently valid, without consuming it.
func (r *Registry) Peek(code string) (clientName string, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, found := r.codes[codeKey(code)]
	if !found || time.Now().After(e.expiresAt) {
		return "", false
	}
	c, found := r.clients[e.clientID]
	if !found {
		return "", false
	}
	return c.Name, true
}

func (r *Registry) lifetimeDays(c *record) int {
	if c.CertDays > 0 {
		return c.CertDays
	}
	return r.certDays()
}

func (r *Registry) activateLocked(c *record, iss *pki.Issued, serverKey bool) {
	if c.Fingerprint != "" {
		delete(r.byFP, c.Fingerprint)
	}
	now := time.Now().UTC()
	exp := iss.NotAfter
	c.Status = model.ClientActive
	c.Fingerprint = iss.Fingerprint
	c.EnrolledAt = &now
	c.ExpiresAt = &exp
	c.RevokedAt = nil
	c.ServerGeneratedKey = serverKey
	r.byFP[c.Fingerprint] = c.ID
}

// EnrollResult is what the workstation receives after a successful enrollment.
type EnrollResult struct {
	Client  model.Client
	CertPEM []byte
	CAPEM   []byte
}

// Enroll consumes a one-time code and signs the workstation's certificate request.
func (r *Registry) Enroll(code string, csrPEM []byte, remote string) (*EnrollResult, error) {
	r.mu.Lock()
	key := codeKey(code)
	e, ok := r.codes[key]
	if !ok || time.Now().After(e.expiresAt) {
		delete(r.codes, key)
		r.mu.Unlock()
		return nil, ErrBadCode
	}
	c, ok := r.clients[e.clientID]
	if !ok || c.Status == model.ClientRevoked {
		delete(r.codes, key)
		r.mu.Unlock()
		return nil, ErrBadCode
	}
	days := r.lifetimeDays(c)
	id, name := c.ID, c.Name
	r.mu.Unlock()

	iss, err := r.ca.SignCSR(csrPEM, id, name, days)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	// The code is single use: it must still be there, and it is removed now.
	if cur, ok := r.codes[key]; !ok || cur != e {
		return nil, ErrBadCode
	}
	delete(r.codes, key)
	c, ok = r.clients[id]
	if !ok {
		return nil, ErrBadCode
	}
	renewal := c.Fingerprint != ""
	r.activateLocked(c, iss, false)
	c.LastAddr = remote
	if err := r.saveLocked(); err != nil {
		return nil, err
	}
	v := r.view(c)
	r.publish(v)
	verb := "enrolled"
	if renewal {
		verb = "renewed its certificate"
	}
	r.act.Info("client.enrolled", fmt.Sprintf("Client %q %s from %s", c.Name, verb, remote), activity.Client(c.ID))
	return &EnrollResult{Client: v, CertPEM: iss.CertPEM, CAPEM: r.ca.CAPEM()}, nil
}

// Bundle issues a certificate with a server-generated key, for workstations that cannot run
// the enrollment script.
func (r *Registry) Bundle(id string) (model.ClientBundle, error) {
	r.mu.Lock()
	c, ok := r.clients[id]
	if !ok {
		r.mu.Unlock()
		return model.ClientBundle{}, ErrNotFound
	}
	if c.Status == model.ClientRevoked {
		r.mu.Unlock()
		return model.ClientBundle{}, errors.New("a revoked client cannot be issued a certificate; add a new client")
	}
	days := r.lifetimeDays(c)
	name := c.Name
	r.mu.Unlock()

	iss, err := r.ca.IssueBundle(id, name, days)
	if err != nil {
		return model.ClientBundle{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok = r.clients[id]
	if !ok {
		return model.ClientBundle{}, ErrNotFound
	}
	if c.Status == model.ClientRevoked {
		// Revoked while the certificate was being made (a revoke or a PKI reset).
		return model.ClientBundle{}, errors.New("the client was revoked; add a new client")
	}
	r.activateLocked(c, iss, true)
	for code, e := range r.codes {
		if e.clientID == id {
			delete(r.codes, code)
		}
	}
	if err := r.saveLocked(); err != nil {
		return model.ClientBundle{}, err
	}
	v := r.view(c)
	r.publish(v)
	r.act.Info("client.enrolled", fmt.Sprintf("A certificate bundle was issued for client %q", c.Name), activity.Client(c.ID))
	return model.ClientBundle{Client: v, CaPem: string(r.ca.CAPEM()), CertPem: string(iss.CertPEM), KeyPem: string(iss.KeyPEM)}, nil
}

// Rename changes a client's name and note.
func (r *Registry) Rename(id string, name, note *string) (model.Client, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.clients[id]
	if !ok {
		return model.Client{}, ErrNotFound
	}
	if name != nil {
		n, err := cleanName(*name)
		if err != nil {
			return model.Client{}, err
		}
		for _, other := range r.clients {
			if other.ID != id && strings.EqualFold(other.Name, n) && other.Status != model.ClientRevoked {
				return model.Client{}, ErrConflict
			}
		}
		c.Name = n
	}
	if note != nil {
		c.Note = strings.TrimSpace(*note)
	}
	if err := r.saveLocked(); err != nil {
		return model.Client{}, err
	}
	v := r.view(c)
	r.publish(v)
	return v, nil
}

// Revoke stops a client from connecting, effective immediately.
func (r *Registry) Revoke(id string) (model.Client, error) {
	r.mu.Lock()
	c, ok := r.clients[id]
	if !ok {
		r.mu.Unlock()
		return model.Client{}, ErrNotFound
	}
	now := time.Now().UTC()
	c.Status = model.ClientRevoked
	c.RevokedAt = &now
	delete(r.byFP, c.Fingerprint)
	for code, e := range r.codes {
		if e.clientID == id {
			delete(r.codes, code)
		}
	}
	err := r.saveLocked()
	v := r.view(c)
	cb := r.onRevoke
	r.mu.Unlock()
	if err != nil {
		return model.Client{}, err
	}
	if cb != nil {
		cb(id)
	}
	r.publish(v)
	r.act.Warn("client.revoked", fmt.Sprintf("Client %q was revoked", v.Name), activity.Client(id))
	return v, nil
}

// RevokeAll revokes every active client (used when the CA is replaced).
func (r *Registry) RevokeAll() {
	r.mu.Lock()
	var ids []string
	now := time.Now().UTC()
	for _, c := range r.clients {
		if c.Status == model.ClientActive || c.Status == model.ClientPending {
			c.Status = model.ClientRevoked
			c.RevokedAt = &now
			ids = append(ids, c.ID)
		}
	}
	r.byFP = map[string]string{}
	r.codes = map[string]*enrollment{}
	_ = r.saveLocked()
	views := make([]model.Client, 0, len(ids))
	for _, id := range ids {
		views = append(views, r.view(r.clients[id]))
	}
	cb := r.onRevoke
	r.mu.Unlock()
	for _, v := range views {
		if cb != nil {
			cb(v.ID)
		}
		r.publish(v)
	}
}

// Delete removes a client entirely. An active client is revoked first.
func (r *Registry) Delete(id string) error {
	r.mu.Lock()
	c, ok := r.clients[id]
	if !ok {
		r.mu.Unlock()
		return ErrNotFound
	}
	name := c.Name
	delete(r.byFP, c.Fingerprint)
	delete(r.clients, id)
	delete(r.live, id)
	for code, e := range r.codes {
		if e.clientID == id {
			delete(r.codes, code)
		}
	}
	err := r.saveLocked()
	cb := r.onRevoke
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if cb != nil {
		cb(id)
	}
	r.hub.Publish("client.removed", map[string]string{"id": id})
	r.act.Info("client.deleted", fmt.Sprintf("Client %q was deleted", name), activity.Client(id))
	return nil
}

// Authorize decides whether the certificate with this fingerprint may connect.
func (r *Registry) Authorize(fingerprint string) (id, name string, ok bool, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cid, found := r.byFP[fingerprint]
	if !found {
		return "", "", false, "certificate is not enrolled or was revoked"
	}
	c := r.clients[cid]
	if c == nil || c.Status != model.ClientActive {
		return "", "", false, "client is not active"
	}
	if c.ExpiresAt != nil && time.Now().After(*c.ExpiresAt) {
		return c.ID, c.Name, false, "certificate has expired"
	}
	return c.ID, c.Name, true, ""
}

// ConnOpened records a new connection from a client.
func (r *Registry) ConnOpened(id, addr string) {
	r.mu.Lock()
	c, ok := r.clients[id]
	if !ok {
		r.mu.Unlock()
		return
	}
	first := r.live[id] == 0
	r.live[id]++
	now := time.Now().UTC()
	c.LastSeenAt = &now
	c.LastAddr = addr
	r.dirty = true
	v := r.view(c)
	r.mu.Unlock()
	r.publish(v)
	if first {
		r.act.Info("client.connected", fmt.Sprintf("%s connected from %s", v.Name, addr), activity.Client(id))
	}
}

// ConnClosed records the end of a connection and its traffic.
func (r *Registry) ConnClosed(id string, bytesIn, bytesOut int64) {
	r.mu.Lock()
	c, ok := r.clients[id]
	if !ok {
		r.mu.Unlock()
		return
	}
	if r.live[id] > 0 {
		r.live[id]--
	}
	last := r.live[id] == 0
	if last {
		delete(r.live, id)
	}
	now := time.Now().UTC()
	c.LastSeenAt = &now
	c.BytesIn += bytesIn
	c.BytesOut += bytesOut
	r.dirty = true
	v := r.view(c)
	r.mu.Unlock()
	r.publish(v)
	if last {
		r.act.Info("client.disconnected", fmt.Sprintf("%s disconnected", v.Name), activity.Client(id))
	}
}

// BuildSeen counts a build against a client.
func (r *Registry) BuildSeen(id string) {
	r.mu.Lock()
	c, ok := r.clients[id]
	if !ok {
		r.mu.Unlock()
		return
	}
	c.Builds++
	r.dirty = true
	v := r.view(c)
	r.mu.Unlock()
	r.publish(v)
}

// Flush writes counters that changed since the last save.
func (r *Registry) Flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dirty {
		_ = r.saveLocked()
	}
}

// Run saves counters periodically until stop is closed, then once more.
func (r *Registry) Run(stop <-chan struct{}) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			r.Flush()
			return
		case <-t.C:
			r.Flush()
		}
	}
}
