package server_test

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/sshtest"
)

func (c *client) scan(network int64) connect.Scan {
	c.e.t.Helper()
	var s connect.Scan
	c.must("GET", fmt.Sprintf("/networks/%d/scan", network), nil, &s, 200)
	return s
}

func (c *client) found(query string) []connect.Found {
	c.e.t.Helper()
	var p connect.FoundPage
	c.must("GET", "/found"+query, nil, &p, 200)
	if p.Total != len(p.Hosts) {
		c.e.t.Fatalf("total %d of %d", p.Total, len(p.Hosts))
	}
	return p.Hosts
}

func ips(l []connect.Found) string {
	out := []string{}
	for _, f := range l {
		out = append(out, f.IP.String())
	}
	return strings.Join(out, " ")
}

// searched starts a search and waits for its end.
func (f *field) searched(network int64) connect.Scan {
	f.e.t.Helper()
	f.a.must("POST", fmt.Sprintf("/networks/%d/scan/start", network), nil, nil, 200)
	var s connect.Scan
	f.e.wait("the end of a search", func() bool { s = f.a.scan(network); return !s.Running && !s.Waiting })
	return s
}

// TestScan: a search finds what answers, tells nobody a password, and adds
// nothing by itself.
func TestScan(t *testing.T) {
	f := newField(t)
	net1 := f.a.add("/networks", map[string]string{"name": "Büro", "cidr": "10.1.0.0/27"})
	known, h := f.played("web2", "10.1.0.12")
	other := []*sshtest.Host{h}
	for _, ip := range []string{"10.1.0.11", "10.1.0.20", "10.1.0.31", "10.1.1.5"} { // .31 is the broadcast address, the last one is outside
		h := &sshtest.Host{Commands: sshtest.Debian("x")}
		if err := h.Listen(""); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(h.Close)
		f.hosts[ip+":22"] = h
		other = append(other, h)
	}
	f.hosts["10.1.0.20:2222"] = f.hosts["10.1.0.20:22"]
	f.start()
	path := fmt.Sprintf("/networks/%d/scan", net1)
	if s := f.a.scan(net1); s.State != "new" || !s.Possible || !slices.Equal(s.Ports, []int{22}) || s.PerSecond != 50 || !s.Collector {
		t.Fatalf("%+v", s)
	}
	for _, bad := range []connect.ScanSettings{{PerSecond: 5}, {Ports: []int{0}, PerSecond: 5}, {Ports: []int{70000}, PerSecond: 5}, {Ports: []int{22}}, {Ports: []int{22}, PerSecond: 1001}, {Ports: []int{22}, PerSecond: 5, Hours: -1}} {
		f.a.must("PUT", path, bad, nil, 400)
	}
	f.a.must("PUT", path, connect.ScanSettings{Ports: []int{2222, 22, 22}, PerSecond: 1000}, nil, 200)
	s := f.searched(net1)
	if s.State != "ok" || s.Total != 30 || s.Found != 2 || s.Finished == nil || s.Next != nil || !slices.Equal(s.Ports, []int{22, 2222}) {
		t.Fatalf("%+v", s)
	}
	l := f.a.found("")
	if ips(l) != "10.1.0.11 10.1.0.20" || l[0].Name != "web1.example.com" || !strings.HasPrefix(l[0].Banner, "SSH-2.0-") || l[0].NetName != "Büro" || !slices.Equal(l[1].Ports, []int{22, 2222}) {
		t.Fatalf("%+v", l)
	}
	for _, h := range other[1:] {
		if logins(h) != "" {
			t.Fatal("somebody logged in to a found host")
		}
	}
	if n := f.e.count(`SELECT count(*) FROM hosts`); n != 1 {
		t.Fatalf("%d hosts", n)
	}

	// put aside, back again, make it a host
	f.a.must("POST", "/found/ignore", map[string]any{"ids": []int64{l[1].ID}, "ignored": true}, nil, 200)
	if got := ips(f.a.found("")) + "|" + ips(f.a.found("?ignored=true")); got != "10.1.0.11|10.1.0.20" {
		t.Fatal(got)
	}
	if s := f.searched(net1); s.Found != 1 { // found again, but still put aside
		t.Fatalf("%+v", s)
	}
	f.a.must("POST", "/found/ignore", map[string]any{"ids": []int64{l[1].ID}, "ignored": false}, nil, 200)
	list := f.a.add("/lists", map[string]string{"name": "Neu"})
	var done []inventory.Imported
	f.a.must("POST", "/found/adopt", map[string]any{"ids": []int64{l[0].ID, l[1].ID}, "lists": []int64{list}, "tags": []string{"gefunden"}}, &done, 200)
	if len(done) != 2 || done[0].Status != "new" || done[0].Name != "web1.example.com" || done[1].Name != "10.1.0.20" {
		t.Fatalf("%+v", done)
	}
	if left := f.a.found(""); len(left) != 0 {
		t.Fatalf("%+v", left)
	}
	f.a.must("POST", "/found/adopt", map[string]any{"ids": []int64{l[0].ID}}, nil, 404) // is one already
	if n := f.e.count(`SELECT count(*) FROM host_list_members WHERE list_id=$1`, list); n != 2 {
		t.Fatalf("%d in the list", n)
	}
	// a further address of a known host is named as such
	f.e.exec(`INSERT INTO host_results (host_id, module, data) VALUES ($1, 'system', '{"addresses":[{"interface":"eth1","address":"10.1.0.20/24"}]}') ON CONFLICT (host_id, module) DO UPDATE SET data=EXCLUDED.data`, known)
	f.e.exec(`DELETE FROM hosts WHERE address='10.1.0.20'`)
	if l := f.a.found(""); len(l) != 1 || l[0].Also != "web2" {
		t.Fatalf("%+v", l)
	}

	// planned searches
	f.a.must("PUT", path, connect.ScanSettings{Ports: []int{22}, PerSecond: 1000, Hours: 24}, nil, 200)
	if s := f.a.scan(net1); s.Next == nil || time.Until(*s.Next) < 23*time.Hour {
		t.Fatalf("%+v", s)
	}
	big := f.a.add("/networks", map[string]string{"name": "Groß", "cidr": "10.0.0.0/8"})
	if s := f.a.scan(big); s.Possible {
		t.Fatalf("%+v", s)
	}
	f.a.must("POST", fmt.Sprintf("/networks/%d/scan/start", big), nil, nil, 400)

	// only where somebody has the right
	olga := f.e.member(f.a, "olga@example.com", fmt.Sprintf("/networks/%d", net1), "inventory.view", "connect.scan")
	if got := ips(olga.found("")); got != "10.1.0.20" {
		t.Fatal(got)
	}
	olga.must("POST", "/found/adopt", map[string]any{"ids": []int64{l[1].ID}}, nil, 403) // she may search, but not add
	olga.must("GET", fmt.Sprintf("/networks/%d/scan", big), nil, nil, 404)
	far := f.a.add("/networks", map[string]string{"name": "Fern", "cidr": "10.2.0.0/24"})
	eva := f.e.member(f.a, "eva@example.com", fmt.Sprintf("/networks/%d", far), "inventory.view", "connect.scan", "inventory.edit")
	if got := ips(eva.found("")); got != "" {
		t.Fatal(got)
	}
	eva.must("POST", "/found/ignore", map[string]any{"ids": []int64{l[1].ID}, "ignored": true}, nil, 404)
	eva.must("POST", "/found/adopt", map[string]any{"ids": []int64{l[1].ID}}, nil, 404)
	eva.must("POST", path+"/start", nil, nil, 404)
	vera := f.e.member(f.a, "vera@example.com", "", "inventory.view", "connect.view")
	vera.must("GET", "/found", nil, nil, 403)
	vera.must("GET", path, nil, nil, 403)
	vera.must("PUT", path, connect.ScanSettings{Ports: []int{22}, PerSecond: 1}, nil, 403)
}

// TestScanStop: a search can be stopped, and goes on after a restart where it was.
func TestScanStop(t *testing.T) {
	f := newField(t)
	n := f.a.add("/networks", map[string]string{"name": "Büro", "cidr": "10.1.0.0/20"})
	path := fmt.Sprintf("/networks/%d/scan", n)
	f.a.must("PUT", path, connect.ScanSettings{Ports: []int{22}, PerSecond: 1000}, nil, 200)
	f.start()
	f.a.must("POST", path+"/start", nil, nil, 200)
	f.e.wait("the first part", func() bool { return f.a.scan(n).Done >= 256 })
	f.stop()
	s := f.a.scan(n)
	if s.Running || !s.Waiting || s.Done < 256 || s.Done == s.Total {
		t.Fatalf("%+v", s)
	}
	before := s.Done
	f.start()
	f.e.wait("the next part", func() bool { s = f.a.scan(n); return s.Done > before })
	if s.Done != before+256 {
		t.Fatalf("%d, not after %d", s.Done, before)
	}
	f.a.must("POST", path+"/stop", nil, nil, 200)
	if s = f.a.scan(n); s.State != "stopped" || s.Running || s.Waiting {
		t.Fatalf("%+v", s)
	}
	time.Sleep(400 * time.Millisecond) // the part that ran is done by now and must change nothing
	if s = f.a.scan(n); s.State != "stopped" || s.Running {
		t.Fatalf("%+v", s)
	}
	f.a.must("POST", path+"/start", nil, nil, 200)
	f.e.wait("a new search", func() bool { s = f.a.scan(n); return s.Running && s.Done > 0 })
	if s.Done != 256 {
		t.Fatalf("not from the beginning: %d", s.Done)
	}
}

// TestScanJump: networks behind a jump host. When the jump host does not
// work, the search says so instead of finding nothing.
func TestScanJump(t *testing.T) {
	f := newField(t)
	jump, j := f.played("jump", "10.1.0.1")
	inner := &sshtest.Host{Commands: sshtest.Debian("x")}
	if err := inner.Listen(""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(inner.Close)
	j.Forward = func(address string) (net.Conn, error) {
		if address != "10.7.0.5:22" {
			return nil, errors.New("refused")
		}
		return net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", inner.Port()))
	}
	n := f.a.add("/networks", map[string]string{"name": "Innen", "cidr": "10.7.0.0/28"})
	f.start()
	cred := f.credential("k", "inventar", "none", nil)
	j.Lock()
	j.Keys["inventar"] = []string{cred.PublicKey}
	j.Unlock()
	f.everywhere(cred.ID)
	f.a.must("PUT", fmt.Sprintf("/networks/%d/connection", n), map[string]any{"route": "jump", "jump_host_id": jump}, nil, 200)
	f.state(jump, "key_new")
	if s := f.searched(n); s.State != "jump" || s.Detail != "key_new" {
		t.Fatalf("%+v", s)
	}
	f.trust(jump)
	f.state(jump, "ok")
	if s := f.searched(n); s.State != "ok" || s.Found != 1 {
		t.Fatalf("%+v", s)
	}
	if l := f.a.found(fmt.Sprintf("?network=%d", n)); ips(l) != "10.7.0.5" || !strings.HasPrefix(l[0].Banner, "SSH-2.0-") {
		t.Fatalf("%+v", l)
	}
	f.stop()
	j.Forward = nil // like AllowTcpForwarding no
	f.start()
	if s := f.searched(n); s.State != "jump" || !strings.Contains(s.Detail, "forwarding") || s.Found != 1 {
		t.Fatalf("%+v", s)
	}
}
