package server_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/helper"
	"github.com/mtsonline/serverinventory/internal/sshtest"
)

// TestOutpostLogsIn: an outpost that logs in itself uses only what was entered
// for it, and nobody else can use that.
func TestOutpostLogsIn(t *testing.T) {
	f := newField(t)
	f.start()
	in, h := f.hidden("inside", "10.5.0.1")
	other, h2 := f.hidden("other", "10.6.0.1") // not in the ranges of the outpost
	far, h3 := f.hidden("far", "10.5.9.9")     // there, but the password is not for it
	o := f.outpostFor("Branch", "10.5.0.0/16")
	path := fmt.Sprintf("/outposts/%d", o.id)
	own := func(more map[string]any) map[string]any {
		m := map[string]any{"outpost_id": o.id}
		for k, v := range more {
			m[k] = v
		}
		return m
	}

	// not before it has a key
	f.a.must("PUT", path, map[string]any{"logs_in": true}, nil, 409)
	f.a.must("POST", "/credentials", map[string]any{"name": "x", "kind": "key", "username": "x", "privilege": "none", "generate": "ed25519", "outpost_id": o.id}, nil, 409)
	f.a.must("POST", "/credentials", map[string]any{"name": "x", "kind": "key", "username": "x", "privilege": "none", "generate": "ed25519", "outpost_id": 999}, nil, 400)
	f.a.must("PUT", path, map[string]any{}, nil, 400)
	if _, err := o.Join(t.Context(), f.outpostCode(o)); err != nil {
		t.Fatal(err)
	}
	stop := f.runsOutpost(o)

	central := f.credential("Central", "central", "none", nil)
	mine := f.credential("Branch key", "monitor", "none", own(nil))
	password := f.credential("Branch password", "inventar", "sudo_password", own(map[string]any{"kind": "password", "password": "GEHEIM-pw", "networks": []string{"10.5.0.0/24"}}))
	if !mine.Readable || mine.Outpost == nil || *mine.Outpost != o.id || mine.OutpostName != "Branch" || central.Outpost != nil {
		t.Fatalf("%+v %+v", mine, central)
	}
	for _, x := range []*sshtest.Host{h, h2, h3} {
		x.Lock()
		x.Keys["central"], x.Keys["monitor"] = []string{central.PublicKey}, []string{mine.PublicKey}
		x.Passwords["inventar"], x.Sudo = "GEHEIM-pw", "GEHEIM-pw"
		x.Unlock()
	}
	f.everywhere(central.ID, mine.ID)
	for _, id := range []int64{in, other, far} {
		f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", id), map[string]any{"route": "outpost", "outpost_id": o.id, "credentials": nil}, nil, 200)
	}

	// as long as it only forwards, the collector uses its own, and never that of the outpost
	f.state(in, "key_new")
	f.trust(in)
	f.state(in, "ok")
	if got := logins(h); strings.Contains(got, "monitor") || !strings.Contains(got, "central key ok") {
		t.Fatal(got)
	}

	// the other way round once it logs in itself; the host is checked again without anybody asking
	forget(h)
	f.a.must("PUT", path, map[string]any{"logs_in": true}, nil, 200)
	if x := f.outpost(o.id); !x.LogsIn || !x.CanLogIn || x.Logins != 2 || x.Name != "Branch" {
		t.Fatalf("%+v", x)
	}
	f.check(in)
	if s := f.state(in, "ok"); data(t, s)["hostname"] != "inside" || s.Results[0].Unread["serial"] != "needs_root" {
		t.Fatalf("%+v", s)
	}
	if got := logins(h); strings.Contains(got, "central") || !strings.Contains(got, "monitor key ok") {
		t.Fatal(got)
	}
	var e connect.HostEffective
	f.a.must("GET", fmt.Sprintf("/hosts/%d/effective", in), nil, &e, 200)
	if !e.OutpostLogsIn || len(e.Names) != 1 || e.Names[0].ID != mine.ID {
		t.Fatalf("%+v", e)
	}
	f.check(other)
	f.e.wait("not allowed", func() bool { s := f.a.status(other); return s.State == "outpost" && s.Detail == "not_allowed" })
	if logins(h2) != "" {
		t.Fatal("it went to a network it is not for")
	}

	// a new host key stops it as well, before any login
	f.state(far, "key_new")
	if logins(h3) != "" {
		t.Fatal(logins(h3))
	}
	f.trust(far)
	f.state(far, "ok")

	// a password: with sudo, and only for its address ranges
	f.everywhere(password.ID)
	f.check(in, far)
	if s := f.state(in, "ok"); data(t, s)["serial"] != "SN-0001" {
		t.Fatalf("%+v", s)
	}
	forget(h3)
	f.check(far)
	if s := f.state(far, "no_access"); s.Detail != "address" || logins(h3) != "" {
		t.Fatalf("%+v %s", s, logins(h3))
	}

	// what is entered for the outpost cannot be handed to the collector, nor to a changed address range
	change := map[string]any{"name": "Branch key", "kind": "key", "username": "monitor", "privilege": "none", "enabled": true}
	f.a.must("PUT", fmt.Sprintf("/credentials/%d", mine.ID), change, nil, 400)
	change["outpost_id"] = o.id
	f.a.must("PUT", fmt.Sprintf("/credentials/%d", mine.ID), change, nil, 200)
	f.e.exec(`UPDATE credentials SET outpost_id=NULL WHERE id=$1`, mine.ID) // past the API
	f.e.exec(`UPDATE outposts SET logs_in=false`)
	f.everywhere(mine.ID)
	f.check(in)
	f.state(in, "refused")
	f.e.exec(`UPDATE credentials SET outpost_id=$2 WHERE id=$1`, mine.ID, o.id)
	f.e.exec(`UPDATE outposts SET logs_in=true`)
	f.check(in)
	f.state(in, "ok")

	// a host it logs in to is no way on for others
	behind, _ := f.hidden("behind", "10.9.0.1")
	f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", behind), map[string]any{"route": "jump", "jump_host_id": in, "credentials": []int64{central.ID}}, nil, 200)
	f.check(behind)
	f.e.wait("no way on", func() bool { s := f.a.status(behind); return s.State == "jump" && s.Detail == "own_login" })

	f.e.wait("no connection left open", func() bool { h.Lock(); defer h.Unlock(); return h.Open == 0 })

	// taken away: nothing is left at the outpost
	f.a.must("DELETE", fmt.Sprintf("/credentials/%d", mine.ID), nil, nil, 200)
	f.everywhere(central.ID) // is not even offered to it
	f.settled(in)            // a check that had begun before may still use what it had
	forget(h)
	f.check(in)
	if s := f.state(in, "no_access"); s.Detail != "outpost" || logins(h) != "" {
		t.Fatalf("%+v %s", s, logins(h))
	}

	// set up again it keeps its key; another machine has another one, and what was entered has to be entered anew
	stop()
	for _, again := range []struct {
		secrets  string
		readable bool
	}{{o.Secrets, true}, {"", false}} {
		o.Secrets = again.secrets
		if _, err := o.Join(t.Context(), f.outpostCode(o)); err != nil {
			t.Fatal(err)
		}
		var l []connect.Credential
		f.a.must("GET", "/credentials", nil, &l, 200)
		for _, c := range l {
			if c.ID == password.ID && c.Readable != again.readable {
				t.Fatalf("%+v", c)
			}
		}
	}
	// it cannot change its key with the token alone
	before := f.e.count(`SELECT count(*) FROM outposts WHERE seal_fingerprint <> ''`)
	stranger := f.outpostFor("Stranger", "10.5.0.0/16")
	if _, err := stranger.Join(t.Context(), f.outpostCode(stranger)); err != nil {
		t.Fatal(err)
	}
	token := stranger.Token
	stranger.OutpostState = helper.OutpostState{Server: o.Server, Token: o.Token, Machine: o.Machine, Key: o.Key, Collector: o.Collector, Networks: o.Networks, Ports: o.Ports, Secrets: stranger.Secrets}
	stranger.id = o.id
	f.runsOutpost(stranger)()
	if token == "" || before != 1 || f.e.count(`SELECT count(DISTINCT seal_fingerprint) FROM outposts`) != 2 {
		t.Fatal("the key for credentials was changed without a code")
	}

	// not while credentials are entered for it
	for _, id := range []int64{in, other, far} {
		f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", id), map[string]any{"credentials": nil}, nil, 200)
	}
	f.a.must("DELETE", path, nil, nil, 409)
	f.a.must("DELETE", fmt.Sprintf("/credentials/%d", password.ID), nil, nil, 200)
	f.a.must("DELETE", path, nil, nil, 200)
	if n := f.e.count(`SELECT count(*) FROM audit_log WHERE action='outpost.logs_in'`); n != 1 {
		t.Fatalf("%d notes in the log", n)
	}
}

func forget(h *sshtest.Host) { h.Lock(); defer h.Unlock(); h.Logins = nil }
