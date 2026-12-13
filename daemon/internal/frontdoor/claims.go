package frontdoor

import (
	"sync"
	"time"
)

// claims records which client each build id and session id belongs to, so that one
// enrolled client cannot act on another's build through BuildKit (see tap).
//
// The first client to name an id owns it. That is safe because BuildKit only learns an id
// from the bytes of the request that registers it, and those bytes pass the owner's tap
// (and so claim the id) before BuildKit sees them; ids are random, so no one can claim
// another's in advance. A claim outlives its connection by claimGrace, which covers the
// time BuildKit takes to tear the build or session down.
type claims struct {
	mu       sync.Mutex
	ids      map[string]*claim
	byCon    map[uint64]int // live claims per open connection
	byClient map[string]int // all claims (live or in grace) per client
	now      func() time.Time
}

type claim struct {
	client  string
	conn    uint64
	expires time.Time // zero while its connection is open
}

const (
	claimGrace         = 2 * time.Minute
	maxClaimsPerConn   = 4096
	maxClaimsPerClient = 8192 // so that one client cannot fill the table for everyone
	maxClaims          = 65536
)

func newClaims() *claims {
	return &claims{ids: map[string]*claim{}, byCon: map[uint64]int{}, byClient: map[string]int{}, now: time.Now}
}

// take claims each id for client on conn, or reports why it cannot. Nothing is claimed
// unless all of them can be.
func (c *claims) take(kind, client string, conn uint64, ids ...string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	keys := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" {
			keys = append(keys, kind+"\x00"+id)
		}
	}
	fresh := 0
	for _, id := range keys {
		if cl := c.ids[id]; cl != nil && (cl.expires.IsZero() || now.Before(cl.expires)) {
			if cl.client != client {
				return "this " + kind + " belongs to another client"
			}
			continue
		}
		fresh++
	}
	if fresh > 0 {
		if c.byCon[conn]+fresh > maxClaimsPerConn {
			return "too many builds on one connection"
		}
		if c.byClient[client]+fresh > maxClaimsPerClient {
			c.sweepLocked(now)
			if c.byClient[client]+fresh > maxClaimsPerClient {
				return "too many builds from this client"
			}
		}
		if len(c.ids)+fresh > maxClaims {
			c.sweepLocked(now)
			if len(c.ids)+fresh > maxClaims {
				return "the build port is too busy"
			}
		}
	}
	for _, id := range keys {
		cl := c.ids[id]
		if cl != nil && cl.client == client && (cl.expires.IsZero() || now.Before(cl.expires)) {
			if cl.expires.IsZero() {
				continue // held by an open connection of the same client
			}
			// Held only by the grace period (not counted against any connection): move it
			// to this one.
			cl.expires, cl.conn = time.Time{}, conn
			c.byCon[conn]++
			continue
		}
		if cl != nil { // expired: replaced
			c.dropLocked(cl)
		}
		c.ids[id] = &claim{client: client, conn: conn}
		c.byCon[conn]++
		c.byClient[client]++
	}
	return ""
}

// release starts the grace period for everything conn claimed.
func (c *claims) release(conn uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byCon[conn] == 0 {
		return
	}
	exp := c.now().Add(claimGrace)
	for _, cl := range c.ids {
		if cl.conn == conn && cl.expires.IsZero() {
			cl.expires = exp
		}
	}
	delete(c.byCon, conn)
	c.sweepLocked(c.now())
}

func (c *claims) sweepLocked(now time.Time) {
	for id, cl := range c.ids {
		if !cl.expires.IsZero() && !now.Before(cl.expires) {
			delete(c.ids, id)
			c.dropLocked(cl)
		}
	}
}

// dropLocked removes a claim (already in grace, so not counted per connection) from its
// client's count.
func (c *claims) dropLocked(cl *claim) {
	if c.byClient[cl.client]--; c.byClient[cl.client] <= 0 {
		delete(c.byClient, cl.client)
	}
}
