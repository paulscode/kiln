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
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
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
	"224.0.0.0/4", // multicast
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

// ipv6Enabled reports whether this network namespace has IPv6 at all.
func ipv6Enabled() bool {
	b, err := os.ReadFile("/proc/sys/net/ipv6/conf/all/disable_ipv6")
	return err == nil && strings.TrimSpace(string(b)) == "0"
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
