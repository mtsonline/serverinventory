package ownnet

import (
	"net/netip"
	"testing"
)

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		" 10.1.2.3 ": "10.1.2.3", "10.1.2.3/16": "10.1.0.0/16", "2001:DB8::1/64": "2001:db8::/64", "::ffff:10.0.0.1": "10.0.0.1",
		"Web.Example.com.": "web.example.com", "*.example.com": "*.example.com", "srv-1": "srv-1",
		"": "", "10.0.0.300": "", "10.1": "", "0x7f.1": "", "2130706433": "", "0x7f000001": "", "a b": "", "*": "", "*.": "", "a.*.com": "", "http://x": "", "x:22": "", "10.0.0.0/33": "", "fe80::1%eth0": "", "::ffff:10.0.0.0/104": "", "-a": "", "a..b": "",
	} {
		if got, ok := Clean(in); ok != (want != "") || ok && got != want {
			t.Errorf("%q: %q %t", in, got, ok)
		}
	}
}

func TestList(t *testing.T) {
	l := New([]string{"10.1.0.0/16", "192.0.2.7", "2001:db8::/32", "web.example.com", "*.intern.example.com"})
	for ip, want := range map[string]bool{"10.1.255.255": true, "::ffff:10.1.0.1": true, "10.2.0.0": false, "192.0.2.7": true, "192.0.2.8": false, "2001:db8::5": true, "2001:db9::": false, "127.0.0.1": false} {
		if l.IP(netip.MustParseAddr(ip)) != want {
			t.Error(ip)
		}
	}
	for n, want := range map[string]bool{"web.example.com": true, "WEB.example.com.": true, "a.web.example.com": false, "a.intern.example.com": true, "b.a.intern.example.com": true, "intern.example.com": false, "xintern.example.com": false, ".intern.example.com": false, "example.com": false} {
		if l.Name(n) != want {
			t.Error(n)
		}
	}
	in, out := netip.MustParseAddr("10.1.0.1"), netip.MustParseAddr("10.2.0.1")
	if !l.Host("x", &in) || l.Host("x", &out) || !l.Host("web.example.com", &out) || !l.Host("x", nil) || l.Host("10.2.0.1", nil) || l.Host("10.2.0.1", &in) || !New(nil).Host("x", &out) {
		t.Error("host")
	}
	l = New([]string{"10.0.0.0/25", "10.0.0.128/26", "10.0.0.192/26", "10.9.0.1"})
	for n, want := range map[string]string{"10.0.0.0/24": "all", "10.0.0.0/23": "part", "10.0.0.7/32": "all", "10.9.0.0/16": "part", "10.8.0.0/16": "none", "2001:db8::/32": "none"} {
		if got := l.Covers(netip.MustParsePrefix(n)); got != want {
			t.Errorf("%s: %s", n, got)
		}
	}
	if New(nil).Covers(netip.MustParsePrefix("10.0.0.0/8")) != "all" || New(nil).On() {
		t.Error("no list, no limit")
	}
}
