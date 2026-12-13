// Package netaddr has small helpers for keying per-address limits.
package netaddr

import "net"

// Key is the address an attacker cannot cheaply change: the address itself for IPv4, the
// /64 network for IPv6 (anyone holding one address usually holds the whole /64).
func Key(addr string) string {
	ip := net.ParseIP(addr)
	if ip == nil {
		return addr
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return (&net.IPNet{IP: ip.Mask(net.CIDRMask(64, 128)), Mask: net.CIDRMask(64, 128)}).String()
}
