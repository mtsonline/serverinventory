package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/helper"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/remote"
	"github.com/mtsonline/serverinventory/internal/sshtest"
)

// playedRunner answers a helper like the played hosts answer the collector.
type playedRunner struct {
	sync.Mutex
	commands map[string]sshtest.Answer
	backups  sshtest.Backups
	broken   error
	ran      int
}

func (p *playedRunner) Run(_ context.Context, o probe.Order) (probe.Answer, error) {
	p.Lock()
	defer p.Unlock()
	p.ran++
	if p.broken != nil {
		return probe.Answer{}, p.broken
	}
	a, ok := p.commands[o.Command().Run]
	if !ok {
		a, ok = new(sshtest.Doors).Answer(o.Command().Run, true)
	}
	if !ok {
		a, ok = p.backups.Answer(o.Command().Run, true)
	}
	if !ok {
		a = sshtest.Answer{Err: "sh: not found", Exit: 127}
	}
	return probe.Judge(o.Command(), a.Out, a.Err, int(a.Exit)), nil
}

func (p *playedRunner) count() int { p.Lock(); defer p.Unlock(); return p.ran }

type playedHelper struct {
	*helper.Helper
	runner *playedRunner
	ended  chan error
}

// helperFor makes a helper on a played host; it has not joined yet.
func (f *field) helperFor(name string) *playedHelper {
	f.e.t.Helper()
	client, err := helper.NewClient("")
	if err != nil {
		f.e.t.Fatal(err)
	}
	r := &playedRunner{commands: sshtest.Debian(name)}
	return &playedHelper{runner: r, ended: make(chan error, 1), Helper: &helper.Helper{State: helper.State{Server: f.e.srv.URL}, Dir: f.e.t.TempDir(), Version: "test",
		Every: 20 * time.Millisecond, Client: client, Runner: r}}
}

// runs starts the helper; the function returned stops it.
func (f *field) runs(h *playedHelper) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); h.ended <- h.Run(ctx) }()
	stop = func() { cancel(); <-done }
	f.e.t.Cleanup(stop)
	return stop
}

func (f *field) code(in map[string]any) string {
	f.e.t.Helper()
	var c remote.MadeCode
	f.a.must("POST", "/helper-codes", in, &c, 200)
	return c.Code
}

// late changes the database as if time had passed.
func (f *field) late(sql string) {
	f.e.t.Helper()
	if _, err := f.e.pool.Exec(f.e.t.Context(), sql); err != nil {
		f.e.t.Fatal(err)
	}
}

func (f *field) join(h *playedHelper, code string) {
	f.e.t.Helper()
	if err := h.Join(f.e.t.Context(), code); err != nil {
		f.e.t.Fatal(err)
	}
}

// soon ends what should have ended by itself, so that the test fails instead of waiting.
func soon(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	t.Cleanup(cancel)
	return ctx
}

// refused: the helper must not get in.
func refused(t *testing.T, err error, message string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), message) {
		t.Fatalf("want %s, got %v", message, err)
	}
}

func TestHelper(t *testing.T) {
	f := newField(t)
	id := f.a.add("/hosts", host("inside", "10.9.0.1")) // nothing answers at this address
	path := fmt.Sprintf("/hosts/%d", id)
	f.start()
	cred := f.credential("all", "monitor", "none", nil)
	f.everywhere(cred.ID)
	f.state(id, "unreachable")

	// one code, one helper; a newer code replaces the older one
	old := f.code(map[string]any{"host_id": id})
	code := f.code(map[string]any{"host_id": id})
	h := f.helperFor("inside")
	refused(t, h.Join(t.Context(), old), "err.helper_code_used")
	refused(t, h.Join(t.Context(), "sic_wrong"), "err.helper_code_used")
	f.late(`UPDATE helper_codes SET expires_at=now() - interval '1 second'`)
	refused(t, h.Join(t.Context(), code), "err.helper_code_used")
	code = f.code(map[string]any{"host_id": id})
	f.join(h, code)
	refused(t, f.helperFor("x").Join(t.Context(), code), "err.helper_code_used")
	if n := f.e.count(`SELECT count(*) FROM helpers WHERE token_hash::text LIKE '%' || $1 || '%' OR code_name LIKE '%sih_%'`, h.Token); n != 0 {
		t.Fatal("the token itself is in the database")
	}
	st, err := os.Stat(filepath.Join(h.Dir, "state.json"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("state: %v %v", st, err)
	}

	stop := f.runs(h)
	s := f.state(id, "ok")
	if d := data(t, s); d["hostname"] != "inside" || !strings.HasPrefix(d["os_name"].(string), "Debian") {
		t.Fatalf("system: %v", d)
	}
	if len(s.Results) != len(probe.Manifests())-4 { // the watched folders, the texts and the places with backups are kept on their own, and backups are switched off
		t.Fatalf("%d results", len(s.Results))
	}
	var of struct{ Helper *remote.Helper }
	f.a.must("GET", path+"/helper", nil, &of, 200)
	if of.Helper == nil || of.Helper.Hostname == "" || !of.Helper.Used || of.Helper.Silent || of.Helper.Address != "127.0.0.1" {
		t.Fatalf("helper: %+v", of.Helper)
	}
	// "check now" works the same way, and the collector keeps its hands off
	before := h.runner.count()
	f.check(id)
	f.e.wait("a second check", func() bool { return h.runner.count() > before })
	f.state(id, "ok")
	if n := f.e.count(`SELECT count(*) FROM host_checks WHERE host_id=$1 AND credential_id IS NOT NULL`, id); n != 0 {
		t.Fatal("the collector logged in")
	}

	// the way breaks in the middle: said so, nothing lost
	h.runner.Lock()
	h.runner.broken = errors.New("no more processes")
	h.runner.Unlock()
	f.check(id)
	if s = f.state(id, "error"); s.Detail != "no more processes" || data(t, s)["hostname"] != "inside" {
		t.Fatalf("broken: %+v", s)
	}
	h.runner.Lock()
	h.runner.broken = nil
	h.runner.Unlock()
	f.check(id)
	f.state(id, "ok")

	// SSH again by hand: the helper asks on, but does nothing
	f.a.must("PUT", path+"/connection", map[string]any{"method": "ssh", "credentials": nil}, nil, 200)
	f.check(id)
	f.state(id, "unreachable")
	f.a.must("GET", path+"/helper", nil, &of, 200)
	if of.Helper.Used {
		t.Fatal("still used")
	}
	f.a.must("PUT", path+"/connection", map[string]any{"method": "helper", "credentials": nil}, nil, 200)
	f.state(id, "ok")

	// silent: seen by the collector
	stop()
	f.e.wait("the silence", func() bool { // the last question of the helper may still be on its way through the server
		f.late(`UPDATE helpers SET seen_at=now() - interval '11 minutes'`)
		f.check(id)
		time.Sleep(100 * time.Millisecond)
		return f.settled(id).State == "unreachable"
	})
	if s = f.state(id, "unreachable"); s.Detail != "helper" {
		t.Fatalf("silent: %+v", s)
	}
	stop = f.runs(h) // back: at once, not only when the next check is due
	f.state(id, "ok")
	<-h.ended

	// thrown out
	f.a.must("GET", path+"/helper", nil, &of, 200)
	f.a.must("DELETE", fmt.Sprintf("/helpers/%d", of.Helper.ID), nil, nil, 200)
	select {
	case err := <-h.ended:
		if !errors.Is(err, helper.ErrRefused) {
			t.Fatalf("after the end: %v", err)
		}
	case <-time.After(patience):
		t.Fatal("the helper goes on")
	}
	stop()
	of.Helper = nil
	f.a.must("GET", path+"/helper", nil, &of, 200)
	if of.Helper != nil || f.e.count(`SELECT count(*) FROM connections WHERE host_id=$1`, id) != 0 {
		t.Fatal("something of the helper is left")
	}
	f.state(id, "unreachable") // SSH counts again
	f.a.must("PUT", path+"/connection", map[string]any{"method": "helper", "credentials": nil}, nil, 200)
	f.state(id, "no_helper")

	// a helper that leaves on its own
	f.join(h, f.code(map[string]any{"host_id": id}))
	if err := h.Leave(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.Dir, "state.json")); !os.IsNotExist(err) || f.e.count(`SELECT count(*) FROM helpers`) != 0 {
		t.Fatal("it did not leave")
	}
}

func TestHelperForMany(t *testing.T) {
	f := newField(t)
	id := f.a.add("/hosts", host("web1.example.com", "10.1.0.11"))
	for _, bad := range []map[string]any{{"name": "", "uses": 1, "hours": 1}, {"name": "x", "uses": 0, "hours": 1}, {"name": "x", "uses": 1, "hours": 24*90 + 1}, {"name": "x", "uses": 10001, "hours": 1}} {
		f.a.must("POST", "/helper-codes", bad, nil, 400)
	}
	code := f.code(map[string]any{"name": "Rollout", "uses": 2, "hours": 24})
	h1, h2 := f.helperFor("web1.example.com"), f.helperFor("two")
	f.join(h1, code)
	f.join(h2, code)
	refused(t, f.helperFor("three").Join(t.Context(), code), "err.helper_code_used")

	// nothing until somebody says so
	stop := f.runs(h1)
	defer stop()
	time.Sleep(100 * time.Millisecond)
	if h1.runner.count() != 0 {
		t.Fatal("checked without a decision")
	}
	if got := f.raw(h1.Token, "POST", "/helper/report", `{"module":"system","values":{},"unread":{}}`); got != 403 {
		t.Fatalf("report while waiting: %d", got)
	}
	// it says a name of its own; here the machine of the test
	name, _ := os.Hostname()
	var o remote.Overview
	f.a.must("GET", "/helpers", nil, &o, 200)
	if o.Total != 2 || len(o.Waiting) != 2 || o.Waiting[0].Hostname != name || o.Waiting[0].CodeName != "Rollout" || len(o.Codes) != 0 {
		t.Fatalf("overview: %+v", o)
	}
	f.a.must("POST", fmt.Sprintf("/helpers/%d/confirm", o.Waiting[0].ID), map[string]any{"host_id": id}, nil, 200)
	f.a.must("POST", fmt.Sprintf("/helpers/%d/confirm", o.Waiting[0].ID), map[string]any{"host_id": id}, nil, 404)
	f.state(id, "ok")
	f.a.must("DELETE", fmt.Sprintf("/helpers/%d", o.Waiting[1].ID), nil, nil, 200)
	if err := h2.Run(soon(t)); !errors.Is(err, helper.ErrRefused) {
		t.Fatalf("refused: %v", err)
	}
	// a code can be ended before its time
	code = f.code(map[string]any{"name": "More", "uses": 5, "hours": 1})
	f.a.must("GET", "/helpers", nil, &o, 200)
	f.a.must("DELETE", fmt.Sprintf("/helper-codes/%d", o.Codes[0].ID), nil, nil, 200)
	refused(t, h2.Join(t.Context(), code), "err.helper_code_used")
}

// raw sends something as a helper and returns the status.
func (f *field) raw(token, method, path, body string) int {
	f.e.t.Helper()
	return f.sent("Helper "+token, method, path, body)
}

func (f *field) sent(authorization, method, path, body string) int {
	f.e.t.Helper()
	req, _ := http.NewRequest(method, f.e.srv.URL+"/api/v1"+path, bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "serverinventory")
	req.Header.Set("Authorization", authorization)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.e.t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

// TestHelperRights: a token opens nothing but the reports about its own host.
func TestHelperRights(t *testing.T) {
	f := newField(t)
	id := f.a.add("/hosts", host("one", "10.9.0.1"))
	h := f.helperFor("one")
	f.join(h, f.code(map[string]any{"host_id": id}))
	const system = `{"module":"system","values":{"os_name":"Debian","hostname":"one","cpu_count":4},"unread":{}}`
	for _, c := range []struct {
		token, method, path, body string
		want                      int
	}{
		{h.Token, "GET", "/hosts", "", 401}, // what people may do is closed
		{h.Token, "GET", "/credentials", "", 401},
		{h.Token, "POST", "/helper-codes", `{"host_id":1}`, 401},
		{"sih_wrong", "POST", "/helper/next", `{}`, 401},
		{"", "POST", "/helper/next", `{}`, 401},
		{h.Token, "POST", "/helper/report", system, 409}, // nobody asked
		{h.Token, "POST", "/helper/done", `{}`, 409},
		{h.Token, "GET", "/helper/checksums?version=../x&locale=de_DE", "", 400},
		{h.Token, "POST", "/helper/next", `{"hostname":"one"}`, 200},
		{h.Token, "POST", "/helper/report", `{"module":"nothing","values":{},"unread":{}}`, 400},
		{h.Token, "POST", "/helper/report", `{"module":"system","values":{"os_name":{"a":1}},"unread":{}}`, 400},
		{h.Token, "POST", "/helper/report", `{"module":"system","values":{"os_name":"x"},"unread":{"cpu_count":"<b>"}}`, 400},
		{h.Token, "POST", "/helper/report", `{"module":"services","values":{"services":5},"unread":{}}`, 400},
		{h.Token, "POST", "/helper/report", system, 200},
		{h.Token, "POST", "/helper/done", `{}`, 200},
		{h.Token, "POST", "/helper/report", system, 409}, // it is over
	} {
		if c.path == "/helper/report" && strings.Contains(c.body, `"services":5`) {
			c.body = strings.Replace(c.body, `"services":5`, `"`+tableField(t, "services")+`":5`, 1)
		}
		if got := f.raw(c.token, c.method, c.path, c.body); got != c.want {
			t.Fatalf("%s %s %s: %d, want %d", c.method, c.path, c.body, got, c.want)
		}
	}
	if s := f.a.status(id); s.State != "ok" || data(t, s)["cpu_count"] != 4.0 {
		t.Fatalf("%+v", s)
	}
	// large, but not without end
	big, _ := json.Marshal(map[string]any{"module": "system", "values": map[string]string{"os_name": strings.Repeat("x", 33<<20)}, "unread": map[string]string{}})
	if got := f.raw(h.Token, "POST", "/helper/report", string(big)); got != 413 && got != 400 {
		t.Fatalf("too large: %d", got)
	}
	// without the right nobody makes codes or sees helpers
	u := f.e.client()
	u.login("nobody@example.com")
	u.must("POST", "/helper-codes", map[string]any{"host_id": id}, nil, 403)
	u.must("GET", "/helpers", nil, nil, 403)
	u.must("GET", fmt.Sprintf("/hosts/%d/helper", id), nil, nil, 404)
	u.must("DELETE", "/helpers/1", nil, nil, 403)
	u.must("POST", "/helpers/1/confirm", map[string]any{"host_id": id}, nil, 403)

	// a copy of the state on another machine reports nothing
	h.Machine = "of another machine"
	if err := h.Run(soon(t)); !errors.Is(err, helper.ErrMachine) {
		t.Fatalf("copied: %v", err)
	}
}

func tableField(t *testing.T, module string) string {
	for _, f := range probe.Find(module).Fields {
		if f.Type == "table" {
			return f.ID
		}
	}
	t.Fatal("no table in " + module)
	return ""
}
