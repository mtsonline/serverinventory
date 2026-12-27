package server_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/helper"
	"github.com/mtsonline/serverinventory/internal/remote"
	"github.com/mtsonline/serverinventory/internal/sshtest"
	"github.com/mtsonline/serverinventory/internal/tunnel"
	"github.com/mtsonline/serverinventory/internal/vault"
	"golang.org/x/crypto/ssh"
)

type playedOutpost struct {
	*helper.Outpost
	id    int64
	ended chan error
}

// outpostFor makes an outpost; behind it are the hosts of f.behind, which the collector itself does not reach.
func (f *field) outpostFor(name, networks string) *playedOutpost {
	f.e.t.Helper()
	client, err := helper.NewClient("")
	if err != nil {
		f.e.t.Fatal(err)
	}
	nets, ports, err := helper.Ranges(networks, "22")
	if err != nil {
		f.e.t.Fatal(err)
	}
	return &playedOutpost{id: f.a.add("/outposts", map[string]any{"name": name}), ended: make(chan error, 9),
		Outpost: &helper.Outpost{OutpostState: helper.OutpostState{Server: f.e.srv.URL, Networks: nets, Ports: ports}, Dir: f.e.t.TempDir(), Version: "test", Client: client,
			Dial: func(_ context.Context, address string) (net.Conn, error) {
				h, ok := f.behind[address]
				if !ok {
					return nil, errors.New("connection refused")
				}
				return net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", h.Port()))
			}}}
}

func (f *field) outpostCode(o *playedOutpost) string {
	f.e.t.Helper()
	var c remote.MadeCode
	f.a.must("POST", fmt.Sprintf("/outposts/%d/code", o.id), nil, &c, 200)
	return c.Code
}

func (f *field) runsOutpost(o *playedOutpost) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); o.ended <- o.Run(ctx) }()
	stop = func() { cancel(); <-done }
	f.e.t.Cleanup(stop)
	f.e.wait("the outpost", func() bool { return f.outpost(o.id).State == "on" })
	return stop
}

func (f *field) outpost(id int64) remote.Outpost {
	f.e.t.Helper()
	var l []remote.Outpost
	f.a.must("GET", "/outposts", nil, &l, 200)
	for _, o := range l {
		if o.ID == id {
			return o
		}
	}
	f.e.t.Fatalf("no outpost %d", id)
	return remote.Outpost{}
}

func (f *field) hidden(name, address string) (int64, *sshtest.Host) {
	f.e.t.Helper()
	id, h := f.played(name, address)
	delete(f.hosts, address+":22")
	if f.behind == nil {
		f.behind = map[string]*sshtest.Host{}
	}
	f.behind[address+":22"] = h
	return id, h
}

func TestOutpost(t *testing.T) {
	f := newField(t)
	f.start()
	in, h := f.hidden("inside", "10.5.0.1")
	other, h2 := f.hidden("other", "10.6.0.1") // reachable for the outpost, but not in its ranges
	cred := f.credential("all", "monitor", "none", nil)
	for _, x := range []*sshtest.Host{h, h2} {
		x.Keys["monitor"] = []string{cred.PublicKey}
	}
	o := f.outpostFor("Branch", "10.5.0.0/16")
	f.everywhere(cred.ID)
	f.state(in, "unreachable")

	// set up with a code that works once
	f.a.must("POST", "/outposts", map[string]any{"name": " branch "}, nil, 409)
	f.a.must("POST", "/outposts", map[string]any{"name": " "}, nil, 400)
	old, code := f.outpostCode(o), f.outpostCode(o)
	for _, c := range []string{old, "soc_wrong"} {
		if _, err := o.Join(t.Context(), c); err == nil || !strings.Contains(err.Error(), "err.helper_code_used") {
			t.Fatalf("wrong code: %v", err)
		}
	}
	f.late(`UPDATE outposts SET code_expires_at=now() - interval '1 second'`)
	if _, err := o.Join(t.Context(), code); err == nil {
		t.Fatal("the code works after its time")
	}
	code = f.outpostCode(o)
	if name, err := o.Join(t.Context(), code); err != nil || name != "Branch" {
		t.Fatalf("%s %v", name, err)
	}
	if _, err := o.Join(t.Context(), code); err == nil {
		t.Fatal("the code works twice")
	}
	if x := f.outpost(o.id); x.State != "off" || x.CodeUntil != nil || fmt.Sprint(x.Networks, x.Ports) != "[10.5.0.0/16] [22]" {
		t.Fatalf("%+v", x)
	}

	// nobody is there yet: said so, and once it is there the hosts are checked without anybody asking
	through := map[string]any{"route": "outpost", "outpost_id": o.id, "credentials": nil}
	f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", in), map[string]any{"route": "outpost", "credentials": nil}, nil, 400)
	f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", in), map[string]any{"route": "outpost", "outpost_id": 999, "credentials": nil}, nil, 400)
	for _, id := range []int64{in, other} {
		f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", id), through, nil, 200)
	}
	if s := f.state(in, "outpost"); s.Detail != "offline" {
		t.Fatalf("%+v", s)
	}
	stop := f.runsOutpost(o)
	f.state(in, "key_new")
	f.trust(in)
	if s := f.state(in, "ok"); data(t, s)["hostname"] != "inside" {
		t.Fatalf("%+v", s)
	}
	f.check(other)
	f.e.wait("not allowed", func() bool { s := f.a.status(other); return s.State == "outpost" && s.Detail == "not_allowed" })
	if logins(h2) != "" {
		t.Fatal("it went to a network it is not for")
	}
	var e struct {
		Route, Outpost string
		ID             int64 `json:"outpost_id"`
	}
	f.a.must("GET", fmt.Sprintf("/hosts/%d/effective", in), nil, &e, 200)
	if e.Route != "outpost" || e.Outpost != "Branch" || e.ID != o.id {
		t.Fatalf("%+v", e)
	}

	// the search in the network goes the same way
	n := f.a.add("/networks", map[string]any{"name": "Branch", "cidr": "10.5.0.0/29"})
	path := fmt.Sprintf("/networks/%d", n)
	f.a.must("PUT", path+"/connection", through, nil, 200)
	f.behind["10.5.0.3:22"] = h2
	f.a.must("PUT", path+"/scan", map[string]any{"ports": []int{22}, "every_hours": 0, "per_second": 1000}, nil, 200)
	f.a.must("POST", path+"/scan/start", nil, nil, 200)
	f.e.wait("the search", func() bool {
		return f.e.count(`SELECT count(*) FROM found_hosts WHERE ip='10.5.0.3'`) == 1 && f.e.count(`SELECT count(*) FROM network_scans WHERE state='ok'`) == 1
	})

	// away and back
	stop()
	<-o.ended
	f.check(in)
	if s := f.state(in, "outpost"); s.Detail != "offline" || data(t, s)["hostname"] != "inside" {
		t.Fatalf("%+v", s)
	}
	stop = f.runsOutpost(o)
	f.state(in, "ok")

	// what is used stays; blocked is out at once, also in the middle of a connection
	f.a.must("DELETE", fmt.Sprintf("/outposts/%d", o.id), nil, nil, 409)
	f.a.must("PUT", fmt.Sprintf("/outposts/%d", o.id), map[string]any{"name": "Branch office"}, nil, 200)
	f.a.must("POST", fmt.Sprintf("/outposts/%d/block", o.id), nil, nil, 200)
	select {
	case err := <-o.ended:
		if !errors.Is(err, helper.ErrRefused) {
			t.Fatalf("blocked: %v", err)
		}
	case <-time.After(patience):
		t.Fatal("the blocked outpost goes on")
	}
	stop()
	if x := f.outpost(o.id); x.State != "blocked" || x.Name != "Branch office" || x.Uses != 3 {
		t.Fatalf("%+v", x)
	}
	f.check(in)
	f.e.wait("not set up", func() bool { s := f.a.status(in); return s.State == "outpost" && s.Detail == "not_set_up" })

	// another collector than the one of the setup does not get in, nor does the collector trust another outpost
	if _, err := o.Join(t.Context(), f.outpostCode(o)); err != nil {
		t.Fatal(err)
	}
	stranger, err := vault.Generate()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := stranger.Signer()
	if err != nil {
		t.Fatal(err)
	}
	right := o.Collector
	o.Collector = string(ssh.MarshalAuthorizedKey(signer.PublicKey()))
	stop = f.runsOutpost(o)
	f.check(in)
	f.e.wait("other key", func() bool { s := f.a.status(in); return s.State == "outpost" && s.Detail == "other_key" })
	stop()
	o.Collector = right
	key := o.Key
	o.Key = f.outpostKey()
	stop = f.runsOutpost(o)
	f.check(in)
	f.e.wait("false outpost", func() bool {
		return !f.a.status(in).Checking && f.e.count(`SELECT count(*) FROM host_checks WHERE host_id=$1 AND state='outpost' AND detail='other_key' AND asked_at IS NULL AND finished_at > now() - interval '2 seconds'`, in) == 1
	})
	stop()
	o.Key = key
	stop = f.runsOutpost(o)
	f.state(in, "ok")
	stop()

	// it leaves on its own, and without settings that name it, it can go
	if err := o.Leave(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{fmt.Sprintf("/hosts/%d", in), fmt.Sprintf("/hosts/%d", other), path} {
		f.a.must("PUT", p+"/connection", map[string]any{"credentials": nil}, nil, 200)
	}
	f.a.must("DELETE", fmt.Sprintf("/outposts/%d", o.id), nil, nil, 200)
	f.check(in)
	f.state(in, "unreachable") // the collector itself has no way there
}

// outpostKey is a key of an outpost that nobody has set up.
func (f *field) outpostKey() string {
	f.e.t.Helper()
	x := f.outpostFor("Stranger", "10.5.0.0/16")
	if _, err := x.Join(f.e.t.Context(), f.outpostCode(x)); err != nil {
		f.e.t.Fatal(err)
	}
	return x.Key
}

// TestOutpostRights: a token opens nothing but the way through the own outpost, a ticket only one connection.
func TestOutpostRights(t *testing.T) {
	f := newField(t)
	f.start()
	o := f.outpostFor("One", "10.5.0.0/16")
	if _, err := o.Join(t.Context(), f.outpostCode(o)); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		scheme, method, path, body string
		want                       int
	}{
		{"Outpost " + o.Token, "GET", "/hosts", "", 401},
		{"Outpost " + o.Token, "GET", "/outposts", "", 401},
		{"Outpost " + o.Token, "POST", "/helper/next", "{}", 401},
		{"Helper " + o.Token, "POST", "/helper/next", "{}", 401},
		{"Outpost " + o.Token, "GET", "/outpost/meet", "", 401},
		{"Ticket " + o.Token, "GET", "/outpost/meet", "", 401},
		{"Outpost sio_wrong", "GET", "/outpost/line", "", 401},
		{"", "GET", "/outpost/line", "", 401},
		{"Outpost " + o.Token, "GET", "/outpost/line", "", 426}, // no WebSocket
		{"Outpost " + o.Token, "POST", "/outpost/about", `{"networks":[],"ports":[22]}`, 400},
		{"Outpost " + o.Token, "POST", "/outpost/about", `{"networks":["10.5.0.1/16"],"ports":[22]}`, 400},
		{"Outpost " + o.Token, "POST", "/outpost/about", `{"networks":["10.7.0.0/16"],"ports":[0]}`, 400},
		{"Outpost " + o.Token, "POST", "/outpost/about", `{"networks":["10.7.0.0/16"],"ports":[2222]}`, 200},
	} {
		if got := f.sent(x.scheme, x.method, x.path, x.body); got != x.want {
			t.Fatalf("%s %s %s: %d, want %d", x.method, x.path, x.body, got, x.want)
		}
	}
	if x := f.outpost(o.id); fmt.Sprint(x.Networks, x.Ports) != "[10.7.0.0/16] [2222]" || f.e.count(`SELECT count(*) FROM audit_log WHERE action='outpost.ranges'`) != 1 {
		t.Fatalf("%+v", x)
	}
	if n := f.e.count(`SELECT count(*) FROM outposts WHERE outposts::text LIKE '%sio_%'`); n != 0 {
		t.Fatal("the token itself is in the database")
	}

	// a ticket of the collector: only once, and only while it is new
	client := f.e.srv.Client()
	meet := func(ticket string) error {
		c, err := tunnel.Dial(t.Context(), client, f.e.srv.URL+"/api/v1/outpost/meet", "Ticket "+ticket, "test", false)
		if err == nil {
			_ = c.Close()
		}
		return err
	}
	for _, x := range []struct{ ticket, age, want string }{{"late", "-1 second", "401 err.outpost_token"}, {"good", "1 minute", "409 err.outpost_offline"}} {
		if _, err := f.e.pool.Exec(t.Context(), `INSERT INTO outpost_tickets VALUES (sha256($1::text::bytea), $2, now() + $3::text::interval)`, x.ticket, o.id, x.age); err != nil {
			t.Fatal(err)
		}
		refused(t, meet(x.ticket), x.want)
		refused(t, meet(x.ticket), "401 err.outpost_token")
	}

	u := f.e.client()
	u.login("nobody@example.com")
	path := fmt.Sprintf("/outposts/%d", o.id)
	u.must("GET", "/outposts", nil, nil, 403)
	u.must("POST", "/outposts", map[string]any{"name": "x"}, nil, 403)
	u.must("PUT", path, map[string]any{"name": "x"}, nil, 403)
	u.must("DELETE", path, nil, nil, 403)
	u.must("POST", path+"/code", nil, nil, 403)
	u.must("POST", path+"/block", nil, nil, 403)
	f.a.must("POST", "/outposts/999/code", nil, nil, 404)

	o.Machine = "of another machine"
	if err := o.Run(t.Context()); !errors.Is(err, helper.ErrMachine) {
		t.Fatalf("copied: %v", err)
	}
}
