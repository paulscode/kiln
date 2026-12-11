// Package addresses tracks where workstations can reach this node. StartOS decides that
// (which addresses and which external port), so the wrapper writes them to a file and this
// package re-reads it whenever it changes.
package addresses

import (
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/paulscode/kiln/daemon/internal/fsutil"
	"github.com/paulscode/kiln/daemon/internal/model"
)

type entry struct {
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Kind   string `json:"kind"`
	Public bool   `json:"public"`
}

type file struct {
	Hostname  string  `json:"hostname"`
	BuildPort int     `json:"buildPort"`
	Addresses []entry `json:"addresses"`
}

type Book struct {
	path        string
	defaultPort int

	mu       sync.RWMutex
	cur      file
	onChange []func()
}

// New reads path now; call Run to keep following it.
func New(path, listenAddr string) *Book {
	b := &Book{path: path, defaultPort: 8372}
	if _, p, err := net.SplitHostPort(listenAddr); err == nil {
		if n, err := strconv.Atoi(p); err == nil {
			b.defaultPort = n
		}
	}
	b.reload()
	return b
}

// OnChange registers fn to run after the address file changes.
func (b *Book) OnChange(fn func()) {
	b.mu.Lock()
	b.onChange = append(b.onChange, fn)
	b.mu.Unlock()
}

func (b *Book) reload() bool {
	var f file
	if _, err := fsutil.ReadJSON(b.path, &f); err != nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cur = f
	return true
}

// Run follows the address file until stop is closed.
func (b *Book) Run(stop <-chan struct{}) {
	first := true
	fsutil.Watch(stop, b.path, 3*time.Second, func() {
		if first {
			first = false
			return
		}
		if !b.reload() {
			return
		}
		b.mu.RLock()
		fns := append([]func(){}, b.onChange...)
		b.mu.RUnlock()
		for _, fn := range fns {
			fn()
		}
	})
}

// Hostname returns the server's .local name, or "".
func (b *Book) Hostname() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.cur.Hostname
}

// Hosts returns every address a workstation might dial, for the server certificate.
func (b *Book) Hosts() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]string, 0, len(b.cur.Addresses))
	for _, a := range b.cur.Addresses {
		if a.Host != "" {
			out = append(out, a.Host)
		}
	}
	return out
}

func kindRank(e model.Endpoint) int {
	switch {
	case e.Kind == "ipv4" && !e.Public:
		return 0
	case e.Kind == "domain":
		return 1
	case e.Kind == "ipv6" && !e.Public:
		return 2
	case e.Kind == "mdns":
		return 3
	case e.Kind == "onion":
		return 5
	}
	return 4
}

// Endpoints lists the build port's addresses for the dashboard, most useful first.
func (b *Book) Endpoints() []model.Endpoint {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]model.Endpoint, 0, len(b.cur.Addresses))
	for _, a := range b.cur.Addresses {
		if a.Host == "" {
			continue
		}
		port := a.Port
		if port == 0 {
			port = b.cur.BuildPort
		}
		if port == 0 {
			port = b.defaultPort
		}
		kind := a.Kind
		switch kind {
		case "ipv4", "ipv6", "mdns", "domain", "onion":
		default:
			kind = "other"
		}
		e := model.Endpoint{Host: a.Host, Port: port, Kind: kind, Public: a.Public}
		switch {
		case kind == "mdns":
			e.Caveat = "docker buildx cannot resolve .local names on most systems; use an IP address unless you have added this name to your hosts file"
		case kind == "onion":
			e.Caveat = "docker buildx cannot reach onion addresses directly"
		case kind == "ipv6" && strings.HasPrefix(strings.ToLower(a.Host), "fe80"):
			e.Caveat = "link-local addresses need an interface scope and rarely work from another machine"
		case a.Public:
			e.Caveat = "reachable from outside your network: only use it if you mean to expose the build port"
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return kindRank(out[i]) < kindRank(out[j]) })
	for i := range out {
		if out[i].Kind == "ipv4" && !out[i].Public {
			out[i].Recommended = true
			break
		}
	}
	return out
}
