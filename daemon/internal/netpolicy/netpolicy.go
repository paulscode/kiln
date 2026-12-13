// Package netpolicy decides what build steps may reach on the network.
//
// BuildKit puts each build step in its own network namespace on a private bridge inside the
// service container and NATs it out. Kiln adds firewall rules in front of that:
//
//   - a build step can never reach the service container itself (the dashboard and the
//     build port are not its business);
//   - in "isolated" mode it also cannot reach private address space: your LAN, other
//     StartOS services, link-local and carrier-grade NAT ranges. DNS to the server's own
//     resolver stays open so names still resolve.
//
// The rules live in Kiln's own chains so they can be replaced atomically and removed cleanly.
package netpolicy

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/paulscode/kiln/daemon/internal/model"
)

const (
	// Bridge and Subnet are what BuildKit is told to use for build containers.
	Bridge = "kiln0"
	Subnet = "10.212.0.0/16"

	chainFwd = "KILN-FWD"
	chainIn  = "KILN-IN"
)

// privateRanges is everything "isolated" builds may not reach.
var privateRanges = []string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", // RFC 1918
	"169.254.0.0/16", // link-local
	"100.64.0.0/10",  // carrier-grade NAT, also used by overlay VPNs
	"127.0.0.0/8",
	"0.0.0.0/8",
	"192.0.0.0/24",  // IETF protocol assignments
	"198.18.0.0/15", // benchmarking
	"224.0.0.0/4",   // multicast
	"240.0.0.0/4",   // reserved, and broadcast
}

// ServerAddrs, when set, lists the server's own addresses (they may be public: a VPS, or a
// router that loops its public address back). "Isolated" builds may not reach those
// either, since a connection to them arrives at the server from the inside.
var ServerAddrs func() []string

// serverIPv4 returns the server's own IPv4 addresses that privateRanges does not cover.
func serverIPv4() []string {
	if ServerAddrs == nil {
		return nil
	}
	var out []string
	for _, h := range ServerAddrs() {
		ip := net.ParseIP(h)
		if ip == nil || ip.To4() == nil || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, ip.To4().String())
	}
	return out
}

// BlockServerAddrs adds a rule for each of the server's own addresses not yet blocked.
// It only ever adds, so it never leaves the chain open while it works.
func BlockServerAddrs() error {
	bin, err := exec.LookPath("iptables")
	if err != nil {
		return err
	}
	for _, ip := range serverIPv4() {
		if run(bin, "-C", chainFwd, "-d", ip+"/32", "-j", "REJECT") == nil || run(bin, "-C", chainFwd, "-d", ip+"/32", "-j", "DROP") == nil {
			continue
		}
		if err := reject(bin, chainFwd, "-d", ip+"/32"); err != nil {
			return err
		}
	}
	return nil
}

func run(bin string, args ...string) error {
	cmd := exec.Command(bin, append([]string{"-w", "5"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", bin, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Resolvers returns the IPv4 nameservers the service container uses.
func Resolvers() []string {
	f, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			if ip := net.ParseIP(fields[1]); ip != nil && ip.To4() != nil && !ip.IsLoopback() && !seen[ip.String()] {
				seen[ip.String()] = true
				out = append(out, ip.String())
			}
		}
	}
	return out
}

func ensureChain(bin, chain string) error {
	// -N fails when the chain exists; that is fine as long as -F then works.
	_ = run(bin, "-N", chain)
	return run(bin, "-F", chain)
}

// ensureJump makes the jump to chain the first rule of from. First matters: rules inserted
// above it (BuildKit's CNI firewall plugin inserts its own jump at the top) would be
// consulted before Kiln's and could accept what Kiln rejects.
func ensureJump(bin, from, chain string) error {
	if jumpIsFirst(bin, from, chain) {
		return nil
	}
	for run(bin, "-D", from, "-i", Bridge, "-j", chain) == nil {
	}
	return run(bin, "-I", from, "1", "-i", Bridge, "-j", chain)
}

// jumpIsFirst reports whether the first rule of from is the jump to chain.
func jumpIsFirst(bin, from, chain string) bool {
	out, err := exec.Command(bin, "-w", "5", "-S", from).Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "-A ") {
			return line == fmt.Sprintf("-A %s -i %s -j %s", from, Bridge, chain)
		}
	}
	return false
}

// ipv6Enabled reports whether any interface here may have IPv6: an existing one ("all")
// or one created later, such as a build step's ("default").
func ipv6Enabled() bool {
	for _, conf := range []string{"all", "default", Bridge} {
		b, err := os.ReadFile("/proc/sys/net/ipv6/conf/" + conf + "/disable_ipv6")
		if err == nil && strings.TrimSpace(string(b)) == "0" {
			return true
		}
	}
	return false
}

func reject(bin, chain string, match ...string) error {
	if err := run(bin, append(append([]string{"-A", chain}, match...), "-j", "REJECT")...); err == nil {
		return nil
	}
	// No REJECT target on this kernel: dropping is slower to fail but just as closed.
	return run(bin, append(append([]string{"-A", chain}, match...), "-j", "DROP")...)
}

// Apply installs the rules for mode ("isolated" or "lan"). It is safe to call repeatedly.
func Apply(mode string) error {
	bin, err := exec.LookPath("iptables")
	if err != nil {
		return errors.New("iptables is not installed in the service image")
	}
	if err := ensureChain(bin, chainIn); err != nil {
		return err
	}
	if err := reject(bin, chainIn); err != nil {
		return err
	}
	if err := ensureChain(bin, chainFwd); err != nil {
		return err
	}
	if mode == model.NetIsolated {
		for _, r := range Resolvers() {
			for _, proto := range []string{"udp", "tcp"} {
				if err := run(bin, "-A", chainFwd, "-d", r, "-p", proto, "--dport", "53", "-j", "RETURN"); err != nil {
					return err
				}
			}
		}
		for _, cidr := range privateRanges {
			if err := reject(bin, chainFwd, "-d", cidr); err != nil {
				return err
			}
		}
		for _, ip := range serverIPv4() {
			if err := reject(bin, chainFwd, "-d", ip+"/32"); err != nil {
				return err
			}
		}
	}
	if err := ensureJump(bin, "INPUT", chainIn); err != nil {
		return err
	}
	if err := ensureJump(bin, "FORWARD", chainFwd); err != nil {
		return err
	}
	return applyV6()
}

// applyV6 closes IPv6 on the build bridge. BuildKit's bridge is IPv4 only, but every
// interface still gets a link-local address that could reach the service container. Where
// the namespace has no IPv6 there is nothing to close; otherwise a failure is an error.
func applyV6() error {
	if !ipv6Enabled() {
		return nil
	}
	bin, err := exec.LookPath("ip6tables")
	if err != nil {
		return errors.New("ip6tables is not installed in the service image")
	}
	for _, from := range []string{"INPUT", "FORWARD"} {
		chain := "KILN6-" + from
		if err := ensureChain(bin, chain); err != nil {
			return err
		}
		if err := reject(bin, chain); err != nil {
			return err
		}
		if err := ensureJump(bin, from, chain); err != nil {
			return err
		}
	}
	return nil
}

// Clear removes Kiln's rules (used when builds share the service's network).
func Clear() {
	if bin, err := exec.LookPath("iptables"); err == nil {
		for from, chain := range map[string]string{"INPUT": chainIn, "FORWARD": chainFwd} {
			for run(bin, "-D", from, "-i", Bridge, "-j", chain) == nil {
			}
			_ = run(bin, "-F", chain)
			_ = run(bin, "-X", chain)
		}
	}
	if bin, err := exec.LookPath("ip6tables"); err == nil {
		for _, from := range []string{"INPUT", "FORWARD"} {
			chain := "KILN6-" + from
			for run(bin, "-D", from, "-i", Bridge, "-j", chain) == nil {
			}
			_ = run(bin, "-F", chain)
			_ = run(bin, "-X", chain)
		}
	}
}

// Verify checks that the rules are still in place (something else may have flushed them).
func Verify(mode string) bool {
	bin, err := exec.LookPath("iptables")
	if err != nil {
		return false
	}
	if !jumpIsFirst(bin, "INPUT", chainIn) || !jumpIsFirst(bin, "FORWARD", chainFwd) {
		return false
	}
	if ipv6Enabled() {
		v6, err := exec.LookPath("ip6tables")
		if err != nil || !jumpIsFirst(v6, "INPUT", "KILN6-INPUT") || !jumpIsFirst(v6, "FORWARD", "KILN6-FORWARD") {
			return false
		}
	}
	if mode == model.NetIsolated {
		out, err := exec.Command(bin, "-w", "5", "-S", chainFwd).Output()
		if err != nil || !strings.Contains(string(out), "192.168.0.0/16") {
			return false
		}
	}
	return true
}

// Watch re-applies the rules if they disappear, until stop is closed.
func Watch(stop <-chan struct{}, mode func() string, onRepair func(error)) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			m := mode()
			if m == model.NetHost || m == "" {
				continue
			}
			if !Verify(m) {
				onRepair(Apply(m))
			}
		}
	}
}

// IsolatePorts keeps every build step's port on the bridge "isolated", so steps can reach
// the gateway but not each other, even where bridged traffic bypasses iptables (no
// br_netfilter). BuildKit adds a port per step; they are checked four times a second (a
// step's container starts after its port is made, so this usually wins the race; build
// steps also have no raw sockets, so they cannot spoof each other in any case).
func IsolatePorts(stop <-chan struct{}, onError func(error)) {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	reported := false
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		if err := isolatePorts("/sys/class/net/" + Bridge + "/brif"); err != nil && !reported {
			reported = true
			onError(err)
		}
	}
}

func isolatePorts(dir string) error {
	ports, err := os.ReadDir(dir)
	if err != nil {
		return nil // no bridge (yet, or in Host mode)
	}
	var firstErr error
	for _, p := range ports {
		f := filepath.Join(dir, p.Name(), "isolated")
		b, err := os.ReadFile(f)
		if err != nil {
			if os.IsNotExist(err) {
				continue // the port went away, or the kernel predates port isolation (4.18)
			}
			firstErr = cmp.Or(firstErr, err)
			continue
		}
		if strings.TrimSpace(string(b)) == "1" {
			continue
		}
		if err := os.WriteFile(f, []byte("1"), 0); err != nil && !os.IsNotExist(err) {
			firstErr = cmp.Or(firstErr, err)
		}
	}
	return firstErr
}
