// Package ownnet knows the own network: the hosts, addresses and networks
// that may be asked at all. What is not in it is never connected to. An empty
// list sets no limit for the servers of the inventory.
package ownnet

import (
	"context"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/mtsonline/serverinventory/internal/db"
)

// Max is how many entries the list may have.
const Max = 1000

// List is the own network.
type List struct {
	nets  []netip.Prefix
	names []string // "web.example.com", or ".example.com" for all below it
}

var (
	name  = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.)*[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)
	digit = regexp.MustCompile(`(^|\.)(0x[0-9a-f]*|[0-9]+)$`) // some programs read such a name as an address
)

// Clean brings one entry into its usual form: an address, a network, a name
// or "*." with a name. false: it is none of them.
func Clean(s string) (string, bool) {
	s = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	if ip, err := netip.ParseAddr(s); err == nil {
		return ip.Unmap().String(), ip.Zone() == ""
	}
	if n, err := netip.ParsePrefix(s); err == nil {
		return n.Masked().String(), !n.Addr().Is4In6()
	}
	n := strings.TrimPrefix(s, "*.")
	return s, len(n) <= 253 && name.MatchString(n) && !digit.MatchString(n)
}

// New makes a list of entries that went through Clean. What cannot be read
// allows nothing.
func New(entries []string) List {
	var l List
	for _, e := range entries {
		if ip, err := netip.ParseAddr(e); err == nil {
			l.nets = append(l.nets, netip.PrefixFrom(ip, ip.BitLen()))
		} else if n, err := netip.ParsePrefix(e); err == nil {
			l.nets = append(l.nets, n)
		} else {
			l.names = append(l.names, strings.TrimPrefix(e, "*"))
		}
	}
	return l
}

// Entries reads the stored list.
func Entries(ctx context.Context, q db.Querier, lock string) ([]string, error) {
	out := []string{}
	err := q.QueryRow(ctx, `SELECT own_net FROM settings`+lock).Scan(&out)
	return out, err
}

// Read returns the list that counts now.
func Read(ctx context.Context, q db.Querier) (List, error) {
	e, err := Entries(ctx, q, "")
	return New(e), err
}

// On: there is a list, so what is not in it is outside.
func (l List) On() bool { return len(l.nets)+len(l.names) > 0 }

// Name: a host with this name may be asked, whatever address it has.
func (l List) Name(s string) bool {
	s = strings.TrimSuffix(strings.ToLower(s), ".")
	return slices.ContainsFunc(l.names, func(n string) bool {
		if strings.HasPrefix(n, ".") {
			return strings.HasSuffix(s, n) && len(s) > len(n)
		}
		return n == s
	})
}

// IP: this address may be asked.
func (l List) IP(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	return slices.ContainsFunc(l.nets, func(n netip.Prefix) bool { return n.Contains(ip) })
}

// Host: a server of the inventory may be asked. ip is the last known address
// of its name, nil: not known, so it is not certain that it is outside.
func (l List) Host(address string, ip *netip.Addr) bool {
	if !l.On() || l.Name(address) {
		return true
	}
	if a, err := netip.ParseAddr(address); err == nil {
		return l.IP(a)
	}
	return ip == nil || l.IP(*ip)
}

// Covers says how much of a network is in the list: all, part or none.
func (l List) Covers(n netip.Prefix) string {
	if !l.On() {
		return "all"
	}
	n = n.Masked()
	some := false
	for _, o := range l.nets {
		if o.Bits() <= n.Bits() && o.Contains(n.Addr()) {
			return "all"
		}
		some = some || n.Overlaps(o)
	}
	if !some {
		return "none"
	}
	// smaller networks may make up the whole one together
	half := netip.PrefixFrom(n.Addr(), n.Bits()+1)
	b := n.Addr().AsSlice()
	b[n.Bits()/8] |= 0x80 >> (n.Bits() % 8)
	upper, _ := netip.AddrFromSlice(b)
	if l.Covers(half) == "all" && l.Covers(netip.PrefixFrom(upper, n.Bits()+1)) == "all" {
		return "all"
	}
	return "part"
}
