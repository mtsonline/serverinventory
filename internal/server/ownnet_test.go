package server_test

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/sshtest"
)

func (f *field) ownNet(entries ...string) {
	f.e.t.Helper()
	f.a.must("PUT", "/own-net", connect.OwnNet{Entries: append([]string{}, entries...)}, nil, 200)
}

func connections(h *sshtest.Host) int { h.Lock(); defer h.Unlock(); return h.Total }

// TestOwnNet: what is not in the list is never connected to, on no way.
func TestOwnNet(t *testing.T) {
	f := newField(t)
	in, h1 := f.played("web1", "10.1.0.11")
	out, h2 := f.played("web2", "10.2.0.12")
	n := f.a.add("/networks", map[string]string{"name": "Büro", "cidr": "10.1.0.0/27"})
	far := f.a.add("/networks", map[string]string{"name": "Fern", "cidr": "10.2.0.0/28"})
	f.played("neu", "10.1.0.20")
	f.e.exec(`DELETE FROM hosts WHERE name='neu'`)
	stranger := f.hosts["10.1.0.20:22"]
	f.start()
	f.everywhere(f.credential("k", "inventar", "none", nil).ID)
	f.state(in, "key_new") // no list, no limit
	f.state(out, "key_new")

	// what would be outside, before it is saved
	var x connect.OwnNetEffect
	f.a.must("POST", "/own-net/try", connect.OwnNet{Entries: []string{" 10.1.0.5/28", "10.1.0.0/28", "Web.Example.com."}}, &x, 200)
	if strings.Join(x.Entries, " ") != "10.1.0.0/28 web.example.com" || x.Hosts != 1 || x.Examples[0].Name != "web2" || len(x.Networks) != 2 || !x.Networks[0].Part || x.Networks[1].Part {
		t.Fatalf("%+v", x)
	}
	if f.a.must("GET", "/own-net", nil, &x, 200); len(x.Entries) != 0 || x.Hosts != 0 {
		t.Fatalf("saved by trying: %+v", x)
	}
	for _, bad := range []string{"10.1", "http://x", "", "10.0.0.0/40"} {
		f.a.must("PUT", "/own-net", connect.OwnNet{Entries: []string{bad}}, nil, 400)
	}

	f.ownNet("10.1.0.0/28")
	f.state(out, "outside")
	was := connections(h2)
	f.check(out)
	f.state(out, "outside")
	if s := f.searched(far); s.State != "outside" || s.Own != "none" {
		t.Errorf("%+v", s)
	}
	if connections(h2) != was {
		t.Error("connected to a server outside")
	}
	if s := f.searched(n); s.State != "ok" || s.Own != "part" || len(f.a.found("")) != 0 || connections(stranger) != 0 {
		t.Errorf("a search left the own network: %+v", s)
	}
	before := connections(h1)
	f.check(in)
	if f.state(in, "key_new"); connections(h1) == before {
		t.Error("the server inside is no longer checked")
	}
	// it is no trouble to be warned about, but the reason is there
	if n := f.e.count(`SELECT count(*) FROM warnings WHERE host_id=$1`, out); n != 0 {
		t.Errorf("%d warnings", n)
	}
	// back again as soon as the list has it
	f.ownNet("10.1.0.0/28", "10.2.0.12")
	f.state(out, "key_new")

	// only admins, and every change is written down
	v := f.e.member(f.a, "verbindet@example.com", "", "connect.view", "connect.edit")
	v.must("GET", "/own-net", nil, nil, 403)
	v.must("POST", "/own-net/try", connect.OwnNet{Entries: []string{}}, nil, 403)
	v.must("PUT", "/own-net", connect.OwnNet{Entries: []string{}}, nil, 403)
	f.ownNet("10.2.0.12", "10.2.0.12", "10.1.0.0/28")
	f.ownNet("10.2.0.12", "10.1.0.0/28") // as it is
	if n := f.e.count(`SELECT count(*) FROM audit_log WHERE action='own_net.save'`); n != 3 {
		t.Errorf("%d entries in the change log", n)
	}
}

// TestOwnNetJump: also through a jump host, and the jump host itself.
func TestOwnNetJump(t *testing.T) {
	f := newField(t)
	jump, j := f.played("jump", "10.1.0.1")
	id, h := f.played("innen", "10.5.0.1")
	delete(f.hosts, "10.5.0.1:22")
	asked := make(chan string, 1000)
	j.Forward = func(address string) (net.Conn, error) {
		asked <- address
		if address != "10.5.0.1:22" {
			return nil, errors.New("refused")
		}
		return net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", h.Port()))
	}
	n := f.a.add("/networks", map[string]string{"name": "Innen", "cidr": "10.5.0.0/24"})
	f.start()
	cred := f.credential("k", "inventar", "none", nil)
	j.Lock()
	j.Keys["inventar"] = []string{cred.PublicKey}
	j.Unlock()
	f.everywhere(cred.ID)
	f.a.must("PUT", fmt.Sprintf("/networks/%d/connection", n), map[string]any{"route": "jump", "jump_host_id": jump}, nil, 200)
	f.state(jump, "key_new")
	f.trust(jump)
	f.state(jump, "ok")
	f.state(id, "key_new")
	// a name behind it goes there as the address we know
	f.e.exec(`UPDATE hosts SET address='innen.example.com', ip_at=now() WHERE id=$1`, id)
	f.ownNet("10.1.0.1", "10.5.0.0/24")
	f.check(id)
	f.state(id, "key_new")
	for len(asked) > 0 {
		if a := <-asked; a != "10.5.0.1:22" {
			t.Errorf("asked for %s", a)
		}
	}
	// the server behind is outside: the jump host does not hear of it
	f.ownNet("10.1.0.1")
	f.state(id, "outside")
	for len(asked) > 0 {
		<-asked
	}
	f.check(id)
	if f.state(id, "outside"); len(asked) != 0 {
		t.Error("asked for a server outside")
	}
	// the jump host is outside: also a connection that is still open does not count any more
	f.ownNet("10.5.0.0/24")
	f.state(jump, "outside")
	f.check(id)
	if s := f.state(id, "jump"); s.Detail != "outside" || len(asked) != 0 {
		t.Errorf("%+v, %d asked", s, len(asked))
	}
}

// TestTargets: where websites lead to is asked, but only inside the own network.
func TestTargets(t *testing.T) {
	f := newField(t)
	var mu sync.Mutex
	var all []string
	heard := func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(all) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		all = append(all, r.Host+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Server", "Apache")
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<title>Laden</title><meta name="generator" content="WordPress 6.8.1">`)
	}))
	defer srv.Close()
	to := srv.Listener.Addr().String()
	f.outside = map[string]string{"10.1.0.12:8080": to, "10.1.0.20:3000": to, "192.0.2.7:80": to, "10.9.0.1:80": to}
	f.names = map[string]string{"neu.example.com": "10.1.0.20", "fremd.example.com": "192.0.2.7", "selbst.example.com": "127.0.0.1"}
	f.a.add("/networks", map[string]string{"name": "Büro", "cidr": "10.1.0.0/24"})
	front, back := f.a.add("/hosts", host("front", "10.1.0.11")), f.a.add("/hosts", host("back", "10.1.0.12"))
	f.a.must("PUT", "/connection", map[string]any{"method": "ssh", "port": 22, "route": "direct", "jump_host_id": nil, "legacy": false, "visit": false, "credentials": []int64{}}, nil, 200)
	f.e.exec(`INSERT INTO sites (host_id, server, name, kind, target, ports) VALUES
		($1, 'nginx', 'shop.example.com', 'proxy', 'http://10.1.0.12:8080/app/, http://neu.example.com:3000, http://fremd.example.com, http://selbst.example.com, http://10.1.0.12:25, http://10.9.0.1', '443'),
		($1, 'nginx', 'lokal.example.com', 'proxy', 'http://127.0.0.1:3000', '443'),
		($1, 'nginx', 'www.example.com', 'redirect', 'https://www.example.com$request_uri', '80')`, front)
	f.e.exec(`INSERT INTO sites (host_id, server, name, kind, version, ports) VALUES ($1, 'apache', 'shop.example.com', 'wordpress', '6.8.1', '8080'), ($1, 'apache', 'andere.example.com', 'html', '', '8080'), ($1, 'apache', 'x.example.com', 'html', '', '80')`, back)
	f.e.exec(`INSERT INTO containers (host_id, engine, name, number, state, ports) VALUES ($1, 'docker', 'lokal', 'x', 'running', '127.0.0.1:3000 → 80/tcp'), ($1, 'docker', 'nicht', 'y', 'running', '3000/tcp')`, front)
	f.e.exec(`INSERT INTO host_results (host_id, module, data) VALUES ($1, 'services', '{"owners":[{"process":"apache2","ports":"80, 8080"}]}')`, back)
	site := func(name string) int64 {
		return f.e.id(`SELECT id FROM sites WHERE name='` + name + `' AND target <> ''`)
	}
	shop := site("shop.example.com")
	targets := func(c *client, id int64) (x inventory.SiteTargets) {
		t.Helper()
		c.must("GET", fmt.Sprintf("/sites/%d/targets", id), nil, &x, 200)
		return x
	}
	states := func(id int64) string {
		out := []string{}
		for _, x := range targets(f.a, id).Targets {
			out = append(out, x.Address+" "+x.State)
		}
		return strings.Join(out, ", ")
	}
	expect := func(what string, id int64, want string) {
		t.Helper()
		var got string
		for range 400 {
			if got = states(id); got == want && !targets(f.a, id).Waiting {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Errorf("%s: %s\nwant %s", what, got, want)
	}
	f.start()

	// without a list nothing is asked
	expect("no list", shop, "10.1.0.12:8080 no_list, neu.example.com:3000 no_list, fremd.example.com:80 no_list, selbst.example.com:80 no_list, 10.1.0.12:25 no_list, 10.9.0.1:80 no_list")
	if len(heard()) != 0 {
		t.Fatalf("asked without a list: %v", heard())
	}
	// with one only what is in it; never this machine, never mail
	f.ownNet("10.1.0.0/24", "selbst.example.com")
	expect("list", shop, "10.1.0.12:8080 ok, neu.example.com:3000 ok, fremd.example.com:80 outside, selbst.example.com:80 outside, 10.1.0.12:25 no_web, 10.9.0.1:80 outside")
	if len(heard()) != 2 || heard()[0] != "shop.example.com/" || heard()[1] != "shop.example.com/" {
		t.Errorf("asked: %v", heard())
	}
	x := targets(f.a, shop)
	one := x.Targets[0]
	if !x.Limited || one.Host == nil || one.Host.Name != "back" || len(one.Behind) != 1 || one.Behind[0].Name != "shop.example.com" || one.Behind[0].Version != "6.8.1" || one.Process != "apache2" ||
		one.Title != "Laden" || one.Product != "WordPress 6.8.1" || one.Server != "Apache" || *one.Status != 200 || one.Read == nil {
		t.Errorf("%+v", one)
	}
	if two := x.Targets[1]; two.Host != nil || two.IP.String() != "10.1.0.20" {
		t.Errorf("%+v", two)
	}
	// a server nobody knows waits for a decision
	f.e.wait("the unknown server", func() bool { return len(f.a.found("")) > 0 }) // written down after the answer
	if l := f.a.found(""); ips(l) != "10.1.0.20" || l[0].Name != "neu.example.com" || l[0].Ports[0] != 3000 {
		t.Errorf("found: %+v", l)
	}
	// on the server itself there is nothing to ask, but something to see
	local := site("lokal.example.com")
	expect("local", local, ":3000 local")
	if l := targets(f.a, local).Targets[0]; l.Host.Name != "front" || len(l.Behind) != 1 || l.Behind[0].Name != "lokal" {
		t.Errorf("%+v", l)
	}
	expect("to https", site("www.example.com"), "")

	// the other way round, and nothing of what somebody may not see
	var lead []inventory.Leading
	f.a.must("GET", fmt.Sprintf("/hosts/%d/leading", back), nil, &lead, 200)
	if len(lead) != 2 || lead[0].Name != "shop.example.com" || lead[0].Host.Name != "front" || lead[0].Port != 25 || lead[1].Port != 8080 {
		t.Errorf("%+v", lead)
	}
	v := f.e.member(f.a, "vorne@example.com", fmt.Sprintf("/hosts/%d", front), "inventory.view")
	if y := targets(v, shop); y.Targets[0].Host != nil || len(y.Targets[0].Behind) != 0 || y.Can {
		t.Errorf("%+v", y)
	}
	v.must("POST", fmt.Sprintf("/sites/%d/targets", shop), nil, nil, 403)
	v.must("GET", fmt.Sprintf("/hosts/%d/leading", back), nil, nil, 404)
	h := f.e.member(f.a, "hinten@example.com", fmt.Sprintf("/hosts/%d", back), "inventory.view")
	if h.must("GET", fmt.Sprintf("/hosts/%d/leading", back), nil, &lead, 200); len(lead) != 0 {
		t.Errorf("%+v", lead)
	}
	h.must("GET", fmt.Sprintf("/sites/%d/targets", shop), nil, nil, 404)

	// asked again by hand; a target that is gone from the configuration is gone here
	f.a.must("POST", fmt.Sprintf("/sites/%d/targets", shop), nil, nil, 200)
	f.e.wait("another answer", func() bool { return !targets(f.a, shop).Waiting && len(heard()) == 4 })
	f.e.exec(`UPDATE sites SET target='http://10.1.0.12:81' WHERE id=$1`, shop)
	expect("changed", shop, "10.1.0.12:81 unreachable")
}
