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
// another's in advance. A claim lasts while any of its client's connections that named it
// is open, and for claimGrace after the last one closes, which covers the time BuildKit
// takes to tear the build or session down.
//
// Claims are released only when connections close (the tap sees requests, not their
// replies, so it cannot tell when a build ends). One connection can therefore claim at
// most maxClaimsPerConn ids; buildx opens a connection per command, far below that.
type claims struct {
	mu       sync.Mutex
	ids      map[string]*claim
	byCon    map[uint64]map[string]bool // ids each open connection holds
	byClient map[string]int             // all claims (live or in grace) per client
	now      func() time.Time
}

type claim struct {
	client  string
	conns   map[uint64]bool // open connections that named it
	expires time.Time       // set when the last of conns closes
}

func (cl *claim) live(now time.Time) bool {
	return len(cl.conns) > 0 || now.Before(cl.expires)
}

const (
	claimGrace         = 2 * time.Minute
	maxClaimsPerConn   = 4096
	maxClaimsPerClient = 8192 // so that one client cannot fill the table for everyone
	maxClaims          = 65536
)

func newClaims() *claims {
	return &claims{ids: map[string]*claim{}, byCon: map[uint64]map[string]bool{}, byClient: map[string]int{}, now: time.Now}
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
	newToConn, newToClient := 0, 0
	for _, k := range keys {
		cl := c.ids[k]
		if cl != nil && cl.live(now) {
			if cl.client != client {
				return "this " + kind + " belongs to another client"
			}
			if !cl.conns[conn] {
				newToConn++
			}
			continue
		}
		newToConn++
		newToClient++
	}
	if len(c.byCon[conn])+newToConn > maxClaimsPerConn {
		return "too many builds on one connection"
	}
	if newToClient > 0 {
		if c.byClient[client]+newToClient > maxClaimsPerClient || len(c.ids)+newToClient > maxClaims {
			c.sweepLocked(now)
		}
		if c.byClient[client]+newToClient > maxClaimsPerClient {
			return "too many builds from this client"
		}
		if len(c.ids)+newToClient > maxClaims {
			return "the build port is too busy"
		}
	}
	held := c.byCon[conn]
	if held == nil {
		held = map[string]bool{}
		c.byCon[conn] = held
	}
	for _, k := range keys {
		cl := c.ids[k]
		if cl == nil || !cl.live(now) {
			if cl != nil {
				c.dropLocked(k, cl)
			}
			cl = &claim{client: client, conns: map[uint64]bool{}}
			c.ids[k] = cl
			c.byClient[client]++
		}
		cl.conns[conn] = true
		cl.expires = time.Time{}
		held[k] = true
	}
	return ""
}

// release lets go of conn's hold on its ids; an id no open connection holds any more
// starts its grace period.
func (c *claims) release(conn uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for k := range c.byCon[conn] {
		cl := c.ids[k]
		if cl == nil || !cl.conns[conn] {
			continue
		}
		delete(cl.conns, conn)
		if len(cl.conns) == 0 {
			cl.expires = now.Add(claimGrace)
		}
	}
	delete(c.byCon, conn)
	c.sweepLocked(now)
}

func (c *claims) sweepLocked(now time.Time) {
	for k, cl := range c.ids {
		if !cl.live(now) {
			c.dropLocked(k, cl)
		}
	}
}

func (c *claims) dropLocked(k string, cl *claim) {
	delete(c.ids, k)
	if c.byClient[cl.client]--; c.byClient[cl.client] <= 0 {
		delete(c.byClient, cl.client)
	}
}
