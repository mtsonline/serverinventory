package collect

import (
	"errors"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/ownnet"
)

// TestReach: with a name the address it has at this very moment decides, before anything is sent.
func TestReach(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	came := make(chan struct{}, 9)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			came <- struct{}{}
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	n, _ := strconv.Atoi(port)
	c := &Collector{}
	e := &connect.Effective{Route: "direct", Port: n}
	for _, address := range []string{"localhost", "127.0.0.1"} {
		_, _, _, err := c.reach(t.Context(), address, ownnet.New([]string{"10.0.0.0/8"}).IP, e)
		if !errors.Is(err, errOutside) {
			t.Errorf("%s: %v", address, err)
		}
	}
	select {
	case <-came:
		t.Error("somebody connected")
	case <-time.After(50 * time.Millisecond):
	}
	conn, ip, _, err := c.reach(t.Context(), "127.0.0.1", ownnet.New([]string{"127.0.0.0/8"}).IP, e)
	if err != nil || ip.String() != "127.0.0.1" {
		t.Fatalf("%s %v", ip, err)
	}
	_ = conn.Close()
}

func TestAim(t *testing.T) {
	in, out := netip.MustParseAddr("10.1.0.1"), netip.MustParseAddr("192.0.2.1")
	own := ownnet.New([]string{"10.0.0.0/8", "listed.example.com"})
	for _, x := range []struct {
		address string
		ip      *netip.Addr
		between bool
		want    string // "" = outside
		checked bool
	}{
		{"10.1.0.1", nil, false, "10.1.0.1", true}, {"192.0.2.1", nil, false, "", false}, {"192.0.2.1", &in, true, "", false},
		{"listed.example.com", &out, false, "listed.example.com", false}, {"listed.example.com", nil, true, "listed.example.com", false},
		{"web.example.com", &out, false, "web.example.com", true}, // the connection itself decides
		{"web.example.com", &in, true, "10.1.0.1", true}, {"web.example.com", &out, true, "", false}, {"web.example.com", nil, true, "", false},
	} {
		got, check, err := aim(own, &target{Address: x.address, IP: x.ip}, x.between)
		if got != x.want || (check != nil) != x.checked || (x.want == "") != errors.Is(err, errOutside) {
			t.Errorf("%+v: %q %t %v", x, got, check != nil, err)
		}
	}
	if got, check, err := aim(ownnet.New(nil), &target{Address: "192.0.2.1"}, true); got != "192.0.2.1" || check != nil || err != nil {
		t.Error("no list, no limit")
	}
}
