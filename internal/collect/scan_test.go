package collect

import (
	"net/netip"
	"testing"
)

func TestSpan(t *testing.T) {
	for in, want := range map[string]struct {
		first string
		count int
	}{
		"10.1.0.0/16": {"10.1.0.1", 65534}, "10.1.0.0/30": {"10.1.0.1", 2}, "10.1.0.4/31": {"10.1.0.4", 2}, "10.1.0.4/32": {"10.1.0.4", 1},
		"2001:db8::/112": {"2001:db8::1", 65535}, "2001:db8::7/128": {"2001:db8::7", 1},
	} {
		if first, count := span(netip.MustParsePrefix(in)); first.String() != want.first || count != want.count {
			t.Errorf("%s: %s %d", in, first, count)
		}
	}
}
