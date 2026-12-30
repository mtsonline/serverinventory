package server_test

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/collect"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/model"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/sshtest"
	"github.com/mtsonline/serverinventory/internal/vault"
	"golang.org/x/crypto/ssh"
)

// field is a network of played hosts by their address, with a running collector.
type field struct {
	e     *env
	a     *client // administrator
	hosts map[string]*sshtest.Host
	// hosts only an outpost reaches
	behind map[string]*sshtest.Host
	stop   func()
	key    *vault.PrivateKey
	real   bool   // hosts are real servers, not played ones
	texts  string // folder with sources
	// how long to wait for the checksums of plugins; 0: not at all
	plugins time.Duration
	model   *model.Client // nil: none
	// other servers by the address they have here
	outside map[string]string
	names   map[string]string // DNS for the targets of websites
}

func newField(t *testing.T) *field {
	t.Parallel()
	e := newEnv(t)
	f := &field{e: e, a: e.admin(), hosts: map[string]*sshtest.Host{}}
	key, err := collect.LoadKey(t.Context(), e.pool, filepath.Join(t.TempDir(), "key"))
	if err != nil {
		t.Fatal(err)
	}
	f.key = key
	return f
}

// dial finds the played host; what it does not know does not answer.
func (f *field) dial(_ context.Context, address, port string) (net.Conn, netip.Addr, error) {
	if to := f.outside[address+":"+port]; to != "" {
		c, err := net.Dial("tcp", to)
		return c, netip.MustParseAddr(address), err
	}
	h, ok := f.hosts[address+":"+port]
	if !ok {
		return nil, netip.Addr{}, errors.New("connection refused")
	}
	c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", h.Port()))
	ip, perr := netip.ParseAddr(address)
	if perr != nil {
		ip = netip.MustParseAddr(testNames[address])
	}
	return c, ip, err
}

func (f *field) start() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c := &collect.Collector{Pool: f.e.pool, Key: f.key, Version: "test", App: f.e.srv.URL, Dial: f.dial, Every: 20 * time.Millisecond, Lookup: f.lookup, Sources: f.texts, Model: f.model, PluginTime: cmp.Or(f.plugins, time.Nanosecond),
		Names: func(_ context.Context, name string) ([]netip.Addr, error) {
			ip, err := netip.ParseAddr(f.names[name])
			return []netip.Addr{ip}, err
		}}
	if f.real {
		c.Dial = nil
	}
	go func() {
		defer close(done)
		if err := c.Run(ctx); err != nil {
			f.e.t.Error(err)
		}
	}()
	f.stop = func() { cancel(); <-done }
	f.e.t.Cleanup(f.stop)
	f.e.wait("collector", func() bool { return f.e.count(`SELECT count(*) FROM collector`) == 1 })
}

// patience is how long a test waits for the collector.
var patience = 15 * time.Second

func (e *env) wait(what string, ok func() bool) {
	e.t.Helper()
	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		if ok() {
			return
		}
	}
	e.t.Fatalf("waited in vain for %s", what)
}

// played adds a host with a server behind it.
func (f *field) played(name, address string) (int64, *sshtest.Host) {
	f.e.t.Helper()
	h := &sshtest.Host{Keys: map[string][]string{}, Passwords: map[string]string{}, Commands: sshtest.Debian(name)}
	if err := h.Listen(""); err != nil {
		f.e.t.Fatal(err)
	}
	f.e.t.Cleanup(h.Close)
	f.hosts[address+":22"] = h
	return f.a.add("/hosts", host(name, address)), h
}

func (c *client) status(id int64) connect.Status {
	c.e.t.Helper()
	var s connect.Status
	c.must("GET", fmt.Sprintf("/hosts/%d/status", id), nil, &s, 200)
	return s
}

// lookup is the reverse DNS of the tests.
func (f *field) lookup(_ context.Context, ip string) ([]string, error) {
	for name, a := range testNames {
		if a == ip {
			return []string{name + "."}, nil
		}
	}
	return nil, errors.New("no such host")
}

// state waits until the last check of a host has ended in this state.
func (f *field) state(id int64, want string) connect.Status {
	f.e.t.Helper()
	var s connect.Status
	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		if s = f.a.status(id); s.State == want && !s.Checking && !s.Asked && s.Next != nil {
			return s
		}
	}
	var unread string // says which part a host is "partial" for
	_ = f.e.pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(module || ': ' || unread::text, ', '), '') FROM host_results WHERE host_id=$1 AND unread <> '{}'`, id).Scan(&unread)
	f.e.t.Fatalf("host %d: state %s (%s), want %s; unread: %s", id, s.State, s.Detail, want, unread)
	return s
}

// settled waits until the check of a host has ended, in whatever state.
func (f *field) settled(id int64) connect.Status {
	f.e.t.Helper()
	var s connect.Status
	f.e.wait("the end of a check", func() bool { s = f.a.status(id); return !s.Checking && !s.Asked && s.Next != nil })
	return s
}

func (f *field) check(ids ...int64) {
	f.e.t.Helper()
	f.a.must("POST", "/hosts/check", map[string]any{"ids": ids}, nil, 200)
}

// trust confirms the new key of a host.
func (f *field) trust(id int64) {
	f.e.t.Helper()
	s := f.a.status(id)
	if len(s.Keys) == 0 || s.Keys[0].State != "new" {
		f.e.t.Fatalf("no new key: %+v", s.Keys)
	}
	f.a.must("POST", "/host-keys/decide", map[string]any{"ids": []int64{s.Keys[0].ID}, "trust": true}, nil, 200)
}

func (f *field) credential(name, user, privilege string, more map[string]any) connect.Credential {
	f.e.t.Helper()
	in := map[string]any{"name": name, "kind": "key", "username": user, "privilege": privilege, "enabled": true, "generate": "ed25519"}
	for k, v := range more {
		in[k] = v
	}
	if in["kind"] == "password" {
		delete(in, "generate")
	}
	var c connect.Credential
	f.a.must("POST", "/credentials", in, &c, 200)
	return c
}

// everywhere sets the global credentials.
func (f *field) everywhere(ids ...int64) {
	f.e.t.Helper()
	f.a.must("PUT", "/connection", map[string]any{"method": "ssh", "port": 22, "route": "direct", "jump_host_id": nil, "legacy": false, "visit": false, "credentials": append([]int64{}, ids...)}, nil, 200)
}

func (h *lockedHost) logins() []string { h.Lock(); defer h.Unlock(); return slices.Clone(h.Logins) }

type lockedHost struct{ *sshtest.Host }

func logins(h *sshtest.Host) string { return strings.Join((&lockedHost{h}).logins(), ", ") }

func data(t *testing.T, s connect.Status) map[string]any {
	t.Helper()
	m, _ := result(t, s, "system")
	return m
}

// result returns what one module read, and what it could not read.
func result(t *testing.T, s connect.Status, module string) (map[string]any, map[string]string) {
	t.Helper()
	for _, r := range s.Results {
		if r.Module != module {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(r.Data, &m); err != nil {
			t.Fatal(err)
		}
		return m, r.Unread
	}
	t.Fatalf("no result of %s: %+v", module, s.Results)
	return nil, nil
}

// TestCollect: from a new host to its data, and what changes later.
func TestCollect(t *testing.T) {
	f := newField(t)
	a := f.a
	a.must("POST", "/credentials", map[string]any{"name": "x", "kind": "key", "username": "x", "privilege": "none", "generate": "ed25519"}, nil, 409) // nobody could open it
	id, h := f.played("web1", "web1.example.com")
	f.start()
	f.state(id, "no_access")
	cred := f.credential("Standard", "inventar", "sudo", nil)
	if cred.PublicKey == "" || !cred.Readable || !strings.HasPrefix(cred.Fingerprint, "SHA256:") {
		t.Fatalf("%+v", cred)
	}
	h.Lock()
	h.Keys["inventar"] = []string{cred.PublicKey}
	h.Unlock()
	f.everywhere(cred.ID)
	s := f.state(id, "key_new")
	if got := logins(h); got != "" || len(s.Keys) != 1 || s.Keys[0].Fingerprint != ssh.FingerprintSHA256(h.Key.PublicKey()) {
		t.Fatalf("login before the key was confirmed: %s %+v", got, s.Keys)
	}
	var waiting connect.WaitingKeys
	a.must("GET", "/host-keys", nil, &waiting, 200)
	if waiting.Total != 1 || waiting.Keys[0].HostName != "web1" || waiting.Keys[0].Known != "" {
		t.Fatalf("%+v", waiting)
	}
	f.trust(id)
	s = f.state(id, "ok")
	d := data(t, s)
	if d["os_name"] != "Debian GNU/Linux 13 (trixie)" || d["serial"] != "SN-0001" || len(s.Results[0].Unread) != 0 || s.Credential != "Standard" {
		t.Fatalf("%v %+v", d, s)
	}
	if x := a.host(id); x.State != "ok" || x.OS != "Debian GNU/Linux 13 (trixie)" || x.Checked == nil {
		t.Fatalf("%+v", x)
	}
	if a.names("?state=ok") != "web1" || a.names("?state=trouble") != "" || a.names("?os=Debian+GNU/Linux+13+(trixie)") != "web1" || a.names("?os=x") != "" {
		t.Fatal("filter")
	}
	var c connect.Collector
	a.must("GET", "/collector", nil, &c, 200)
	if !c.Running || c.States["ok"] != 1 || c.NewKeys != 0 || c.Unreadable != 0 || c.Fingerprint != f.key.Public().Fingerprint() {
		t.Fatalf("%+v", c)
	}
	// nothing else ran than what the manifests declare
	declared, filled := map[string]bool{}, []*regexp.Regexp{}
	for _, m := range probe.Manifests() {
		for _, x := range m.Commands {
			if declared[x.Run] = true; x.Each != "" {
				parts := []string{}
				for _, w := range strings.Split(x.Run, " ") {
					if before, after, ok := strings.Cut(w, "{each}"); ok {
						w = `(` + regexp.QuoteMeta(before) + `[/0-9][A-Za-z0-9._/@+-]*` + regexp.QuoteMeta(after) + ` ?)+`
					} else {
						w = regexp.QuoteMeta(w) + " ?"
					}
					parts = append(parts, w)
				}
				filled = append(filled, regexp.MustCompile(`^`+strings.Join(parts, "")+`$`))
			}
		}
	}
	h.Lock()
	for _, line := range h.Ran {
		_, cmd, _ := strings.Cut(line, "/current-system/sw/bin ")
		cmd = strings.TrimPrefix(cmd, "sudo -n -- ")
		if !declared[cmd] && !slices.ContainsFunc(filled, func(r *regexp.Regexp) bool { return r.MatchString(cmd) }) {
			t.Errorf("ran: %s", line)
		}
	}
	// a new kernel, a fuller disk; the serial number cannot be read any more
	h.Commands["uname -snrm"] = sshtest.Answer{Out: "Linux web1 6.13.1 x86_64\n"}
	h.Commands["df -PkTl"] = sshtest.Answer{Out: strings.ReplaceAll(h.Commands["df -PkTl"].Out, "8123456", "9123456")}
	h.Sudo = "no"
	h.Unlock()
	f.check(id)
	s = f.state(id, "partial")
	d = data(t, s)
	if d["kernel"] != "Linux 6.13.1" || d["serial"] != "SN-0001" || s.Results[0].Unread["serial"] != "denied" {
		t.Fatalf("%v %v", d, s.Results[0].Unread)
	}
	if used := d["filesystems"].([]any)[0].(map[string]any)["used"]; used != float64(9123456<<10) {
		t.Fatalf("used: %v", used)
	}
	var changes []connect.ChangeEntry
	a.must("GET", fmt.Sprintf("/hosts/%d/changes", id), nil, &changes, 200)
	if len(changes) != 1 || changes[0].Field != "kernel" || string(changes[0].Old) != `"Linux 6.12.48+deb13-amd64"` || string(changes[0].New) != `"Linux 6.13.1"` {
		t.Fatalf("%+v", changes)
	}
	a.must("GET", fmt.Sprintf("/hosts/%d/changes?before=%d", id, changes[0].ID), nil, &changes, 200)
	if len(changes) != 0 {
		t.Fatal("older changes")
	}
	// the connection breaks in the middle: the data stays
	h.Lock()
	h.Commands["date -u +%s"] = sshtest.Answer{Drop: true}
	h.Unlock()
	f.check(id)
	if d := data(t, f.state(id, "unreachable")); d["kernel"] != "Linux 6.13.1" {
		t.Fatalf("%v", d)
	}
	// something that is no Unix
	h.Lock()
	h.Commands = map[string]sshtest.Answer{}
	h.Unlock()
	f.check(id)
	f.state(id, "unsupported")
	f.stop()
	if n := f.e.count(`SELECT count(*) FROM host_checks WHERE lease_until IS NOT NULL`); n != 0 {
		t.Fatalf("%d hosts marked as running", n)
	}
}

// TestHostKeys: another key than the confirmed one ends the connection before any login.
func TestHostKeys(t *testing.T) {
	f := newField(t)
	id, h := f.played("web1", "web1.example.com")
	f.start()
	cred := f.credential("Passwort", "inventar", "none", map[string]any{"kind": "password", "password": "GEHEIM-pw"})
	h.Passwords["inventar"] = "GEHEIM-pw"
	f.everywhere(cred.ID)
	f.state(id, "key_new")
	f.trust(id)
	f.state(id, "ok")
	before, old := logins(h), h.Key
	h.Lock()
	h.Key = sshtest.NewKey()
	h.Unlock()
	f.check(id)
	s := f.state(id, "key_changed")
	if logins(h) != before {
		t.Fatal("login although the key is another one")
	}
	var waiting connect.WaitingKeys
	f.a.must("GET", "/host-keys", nil, &waiting, 200)
	if waiting.Total != 1 || waiting.Keys[0].Known != ssh.FingerprintSHA256(old.PublicKey()) {
		t.Fatalf("%+v", waiting)
	}
	f.a.must("POST", "/host-keys/decide", map[string]any{"ids": []int64{s.Keys[0].ID}, "trust": false}, nil, 200)
	f.state(id, "key_rejected")
	if logins(h) != before {
		t.Fatal("login with a refused key")
	}
	f.a.must("POST", "/host-keys/decide", map[string]any{"ids": []int64{s.Keys[0].ID}, "trust": true}, nil, 200)
	f.state(id, "ok")
	h.Lock()
	h.Key = old // the key from before is not good for ever
	h.Unlock()
	f.check(id)
	f.state(id, "key_changed")
	if n := f.e.count(`SELECT count(*) FROM audit_log WHERE action LIKE 'hostkey.%'`); n != 3 {
		t.Fatalf("%d entries in the log", n)
	}
}

// TestCredentialOrder: the last good one first, then three more per check.
func TestCredentialOrder(t *testing.T) {
	f := newField(t)
	id, h := f.played("web1", "web1.example.com")
	f.start()
	ids, keys := []int64{}, []string{}
	for i := range 6 {
		c := f.credential(fmt.Sprintf("k%d", i), fmt.Sprintf("u%d", i), "none", nil)
		ids, keys = append(ids, c.ID), append(keys, c.PublicKey)
	}
	f.everywhere(ids...)
	f.state(id, "key_new")
	f.trust(id)
	f.state(id, "login_failed")
	if got := logins(h); got != "u0 key refused, u1 key refused, u2 key refused" {
		t.Fatal(got)
	}
	h.Lock()
	h.Keys["u4"] = []string{keys[4]}
	h.Unlock()
	f.check(id)
	f.state(id, "ok")
	if got := logins(h); !strings.HasSuffix(got, "u2 key refused, u3 key refused, u4 key ok") {
		t.Fatal(got)
	}
	f.check(id)
	f.state(id, "ok")
	if got := logins(h); !strings.HasSuffix(got, "u4 key ok, u4 key ok") {
		t.Fatal(got)
	}
	// it does not work any more: once more, then the others
	h.Lock()
	h.Keys = map[string][]string{}
	h.Logins = nil
	h.Unlock()
	f.check(id)
	f.state(id, "login_failed")
	if got := logins(h); got != "u4 key refused, u0 key refused, u1 key refused, u2 key refused" {
		t.Fatal(got)
	}
	f.e.wait("wait after refused logins", func() bool {
		return f.e.count(`SELECT count(*) FROM host_checks WHERE next_at > now() + interval '5 hours'`) == 1
	})
}

// TestBoundPassword: a password is only sent where the person who entered it wanted it.
func TestBoundPassword(t *testing.T) {
	f := newField(t)
	id, h := f.played("web1", "web1.example.com") // 10.1.0.11
	far, evil := f.played("far", "far.example.com")
	f.start()
	in := map[string]any{"kind": "password", "password": "GEHEIM-pw", "networks": []string{"10.1.0.0/16"}}
	cred := f.credential("Passwort", "inventar", "sudo_password", in)
	h.Passwords["inventar"], h.Sudo = "GEHEIM-pw", "GEHEIM-pw"
	f.everywhere(cred.ID)
	f.state(id, "key_new")
	f.state(far, "key_new")
	f.trust(id)
	f.trust(far)
	if d := data(t, f.state(id, "ok")); d["serial"] != "SN-0001" { // sudo with the same password
		t.Fatalf("%v", d)
	}
	if s := f.state(far, "no_access"); s.Detail != "address" || logins(evil) != "" {
		t.Fatalf("%+v %s", s, logins(evil))
	}
	// by the API: other address ranges need the password again
	path := fmt.Sprintf("/credentials/%d", cred.ID)
	in = map[string]any{"name": "Passwort", "kind": "password", "username": "inventar", "privilege": "sudo_password", "enabled": true, "networks": []string{}}
	f.a.must("PUT", path, in, nil, 400)
	in["networks"], in["name"] = []string{"10.1.0.0/16"}, "Anderer Name"
	f.a.must("PUT", path, in, nil, 200)
	in["username"] = "other"
	f.a.must("PUT", path, in, nil, 400)
	plain := f.credential("Nur Passwort", "inventar", "none", map[string]any{"kind": "password", "password": "GEHEIM-pw", "networks": []string{"10.1.0.0/16"}})
	for _, change := range []map[string]any{{"username": "other"}, {"networks": []string{}}} {
		in := map[string]any{"name": "Nur Passwort", "kind": "password", "username": "inventar", "privilege": "none", "enabled": true, "networks": []string{"10.1.0.0/16"}}
		maps.Copy(in, change)
		f.a.must("PUT", fmt.Sprintf("/credentials/%d", plain.ID), in, nil, 400)
	}
	f.check(id)
	f.state(id, "ok")
	// past the API, in the database
	f.e.exec(`UPDATE credentials SET networks='{}'`)
	f.check(far, id)
	f.state(far, "refused")
	f.state(id, "refused")
	if logins(evil) != "" {
		t.Fatal(logins(evil))
	}
	// the secret of another credential under this one
	f.e.exec(`UPDATE credentials SET networks='{10.1.0.0/16}', sealed_login=sealed_sudo WHERE sealed_sudo IS NOT NULL`)
	f.check(id)
	f.state(id, "refused")
	// nothing secret in the clear, anywhere
	b, err := json.Marshal(f.dump())
	if err != nil || strings.Contains(string(b), "GEHEIM") || strings.Contains(string(b), "PRIVATE KEY") {
		t.Fatalf("a secret in the database: %v", err)
	}
}

// dump returns all rows that belong to connections, as text.
func (f *field) dump() []string {
	out := []string{}
	for _, table := range []string{"credentials", "connections", "host_checks", "host_keys", "host_results", "host_changes", "audit_log", "collector"} {
		rows, err := f.e.pool.Query(context.Background(), `SELECT x::text FROM `+table+` x`)
		if err != nil {
			f.e.t.Fatal(err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				f.e.t.Fatal(err)
			}
			out = append(out, s)
		}
		if rows.Err() != nil {
			f.e.t.Fatal(rows.Err())
		}
	}
	return out
}

// TestJump: hosts that can only be reached through another one.
func TestJump(t *testing.T) {
	f := newField(t)
	jump, j := f.played("jump", "10.1.0.1")
	ids := []int64{}
	inner := map[string]*sshtest.Host{}
	for i := range 5 {
		address := fmt.Sprintf("10.1.0.%d", i+10)
		id, h := f.played(fmt.Sprintf("in%d", i), address)
		delete(f.hosts, address+":22") // not directly
		inner[address+":22"] = h
		ids = append(ids, id)
	}
	j.Forward = func(address string) (net.Conn, error) {
		h, ok := inner[address]
		if !ok {
			return nil, errors.New("refused")
		}
		return net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", h.Port()))
	}
	n := f.a.add("/networks", map[string]string{"name": "Innen", "cidr": "10.1.0.0/24"})
	f.start()
	cred := f.credential("k", "inventar", "none", map[string]any{"networks": []string{"10.1.0.0/24"}})
	for _, h := range append([]*sshtest.Host{j}, slices.Collect(mapValues(inner))...) {
		h.Lock()
		h.Keys["inventar"] = []string{cred.PublicKey}
		h.Unlock()
	}
	f.everywhere(cred.ID)
	place := fmt.Sprintf("/networks/%d/connection", n)
	f.a.must("PUT", place, map[string]any{"route": "jump"}, nil, 400) // through which one?
	f.a.must("PUT", place, map[string]any{"route": "jump", "jump_host_id": 99999}, nil, 400)
	f.a.must("PUT", place, map[string]any{"route": "jump", "jump_host_id": jump}, nil, 200)
	var eff connect.HostEffective
	f.a.must("GET", fmt.Sprintf("/hosts/%d/effective", ids[0]), nil, &eff, 200)
	if eff.JumpName != "jump" || eff.From["route"].Name != "Innen" || eff.From["credentials"].Kind != "global" || len(eff.Names) != 1 {
		t.Fatalf("%+v", eff)
	}
	f.a.must("GET", fmt.Sprintf("/hosts/%d/effective", jump), nil, &eff, 200)
	if eff.Route != "direct" { // it is in the network itself
		t.Fatalf("%+v", eff)
	}
	f.state(jump, "key_new")
	if s := f.state(ids[0], "jump"); s.Detail != "key_new" {
		t.Fatalf("%+v", s)
	}
	f.trust(jump) // starts the checks behind it as well
	f.state(jump, "ok")
	for _, id := range ids {
		f.state(id, "key_new")
		f.trust(id)
	}
	for _, id := range ids {
		f.state(id, "ok")
	}
	j.Lock()
	open := j.Open
	j.Unlock()
	if open > 1 {
		t.Fatalf("%d connections to the jump host", open)
	}
	// the jump host refuses: one attempt, not one for each host behind it
	f.stop()
	j.Lock()
	j.Keys, j.Logins = map[string][]string{}, nil
	j.Unlock()
	f.start()
	f.check(ids...)
	for _, id := range ids {
		f.state(id, "jump")
	}
	if got := logins(j); got != "inventar key refused" {
		t.Fatal(got)
	}
	if s := f.a.status(jump); s.State != "login_failed" {
		t.Fatalf("%+v", s)
	}
	// a circle is noticed before anything is opened
	f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", jump), map[string]any{"route": "jump", "jump_host_id": ids[0]}, nil, 200)
	f.check(jump)
	if s := f.state(jump, "jump"); s.Detail != "loop" {
		t.Fatalf("%+v", s)
	}
}

func mapValues[K comparable, V any](m map[K]V) func(func(V) bool) {
	return func(yield func(V) bool) {
		for _, v := range m {
			if !yield(v) {
				return
			}
		}
	}
}

// TestSettings: host before list before small network before everywhere.
func TestSettings(t *testing.T) {
	f := newField(t)
	a := f.a
	f.start()
	f.stop()
	one, two := f.credential("eins", "a", "none", nil), f.credential("zwei", "b", "root", nil)
	big := a.add("/networks", map[string]string{"name": "Groß", "cidr": "10.0.0.0/8"})
	small := a.add("/networks", map[string]string{"name": "Klein", "cidr": "10.1.0.0/24"})
	l1, l2 := a.add("/lists", map[string]string{"name": "L1"}), a.add("/lists", map[string]string{"name": "L2"})
	id := a.add("/hosts", host("web1", "10.1.0.11", l1, l2))
	put := func(kind string, id int64, in map[string]any) {
		t.Helper()
		a.must("PUT", fmt.Sprintf("/%s/%d/connection", kind, id), in, nil, 200)
	}
	get := func() connect.HostEffective {
		t.Helper()
		var e connect.HostEffective
		a.must("GET", fmt.Sprintf("/hosts/%d/effective", id), nil, &e, 200)
		return e
	}
	f.everywhere(one.ID)
	put("networks", big, map[string]any{"port": 2200, "legacy": true})
	put("networks", small, map[string]any{"port": 2201})
	e := get()
	if e.Port != 2201 || e.From["port"].Name != "Klein" || !e.Legacy || e.From["legacy"].Name != "Groß" || !slices.Equal(e.Credentials, []int64{one.ID}) || e.From["credentials"].Kind != "global" {
		t.Fatalf("%+v", e)
	}
	put("lists", l1, map[string]any{"port": 2202, "credentials": []int64{two.ID, one.ID}})
	put("lists", l2, map[string]any{"port": 2202})
	if e = get(); e.Port != 2202 || len(e.Conflicts) != 0 || e.From["credentials"].Name != "L1" || !slices.Equal(e.Credentials, []int64{two.ID, one.ID}) {
		t.Fatalf("%+v", e)
	}
	put("lists", l2, map[string]any{"port": 2203})
	if e = get(); len(e.Conflicts) != 1 || e.Conflicts[0].Setting != "port" || len(e.Conflicts[0].Lists) != 2 {
		t.Fatalf("%+v", e)
	}
	put("hosts", id, map[string]any{"port": 2204, "credentials": []int64{}}) // none at all is a decision, too
	if e = get(); e.Port != 2204 || len(e.Conflicts) != 0 || len(e.Credentials) != 0 || e.From["credentials"].Kind != "host" {
		t.Fatalf("%+v", e)
	}
	var s connect.Settings
	a.must("GET", fmt.Sprintf("/hosts/%d/connection", id), nil, &s, 200)
	if s.Port == nil || *s.Port != 2204 || s.Method != nil || s.Credentials == nil || len(*s.Credentials) != 0 {
		t.Fatalf("%+v", s)
	}
	put("hosts", id, map[string]any{})
	if n := f.e.count(`SELECT count(*) FROM connections WHERE host_id IS NOT NULL`); n != 0 {
		t.Fatal("an empty setting was kept")
	}
	for _, bad := range []map[string]any{{"port": 0}, {"port": 70000}, {"method": "telnet"}, {"route": "x"}, {"jump_host_id": id}, {"credentials": []int64{99999}}, {"credentials": []int64{one.ID, one.ID}}} {
		a.must("PUT", fmt.Sprintf("/hosts/%d/connection", id), bad, nil, 400)
	}
	a.must("PUT", "/connection", map[string]any{"port": 22}, nil, 400) // everywhere needs every value
	a.must("PUT", "/collector", map[string]any{"check_minutes": 60, "check_parallel": 5}, nil, 200)
	a.must("PUT", "/collector", map[string]any{"check_minutes": 1, "check_parallel": 5}, nil, 400)
	var list []connect.Credential
	a.must("GET", "/credentials", nil, &list, 200)
	if len(list) != 2 || list[0].Name != "eins" || len(list[0].Places) != 2 {
		t.Fatalf("%+v", list)
	}
	a.must("DELETE", fmt.Sprintf("/credentials/%d", two.ID), nil, nil, 200)
	a.must("DELETE", fmt.Sprintf("/credentials/%d", two.ID), nil, nil, 404)

	// who may do what
	vera := f.e.member(a, "vera@example.com", "", "inventory.view", "connect.view")
	vera.must("GET", "/credentials", nil, nil, 200)
	vera.must("POST", "/credentials", map[string]any{"name": "x", "kind": "key", "username": "x", "privilege": "none", "generate": "ed25519"}, nil, 403)
	vera.must("DELETE", fmt.Sprintf("/credentials/%d", one.ID), nil, nil, 403)
	vera.must("PUT", "/collector", map[string]any{"check_minutes": 60, "check_parallel": 5}, nil, 403)
	olga := f.e.member(a, "olga@example.com", fmt.Sprintf("/lists/%d", l1), "inventory.view", "connect.view", "connect.check")
	var e2 connect.HostEffective
	olga.must("GET", fmt.Sprintf("/hosts/%d/effective", id), nil, &e2, 200)
	if len(e2.Conflicts) != 1 || e2.Conflicts[0].Lists[0].Name != "L1" || e2.Conflicts[0].Lists[1].Name != "" {
		t.Fatalf("the name of a hidden list: %+v", e2.Conflicts)
	}
	olga.must("POST", "/hosts/check", map[string]any{"ids": []int64{id}}, nil, 200)
	other := a.add("/hosts", host("anderer", "10.9.0.1"))
	olga.must("POST", "/hosts/check", map[string]any{"ids": []int64{id, other}}, nil, 404)
	olga.must("GET", fmt.Sprintf("/hosts/%d/status", other), nil, nil, 404)
	olga.must("GET", fmt.Sprintf("/hosts/%d/connection", other), nil, nil, 404)
	olga.must("GET", "/credentials", nil, nil, 403)
	olga.must("GET", "/collector", nil, nil, 403)
	olga.must("GET", "/host-keys", nil, nil, 403)
	olga.must("PUT", fmt.Sprintf("/hosts/%d/connection", id), map[string]any{"port": 1}, nil, 403)
	olga.must("PUT", "/connection", map[string]any{}, nil, 403)
	f.e.exec(`INSERT INTO host_keys (host_id, key_type, public_key, fingerprint) VALUES ($1, 'x', '', 'SHA256:x')`, id)
	key := f.e.count(`SELECT id::int FROM host_keys`)
	olga.must("POST", "/host-keys/decide", map[string]any{"ids": []int{key}, "trust": true}, nil, 403)
	eva := f.e.member(a, "eva@example.com", fmt.Sprintf("/hosts/%d", other), "inventory.view", "connect.trust")
	var w connect.WaitingKeys
	eva.must("GET", "/host-keys", nil, &w, 200)
	eva.must("POST", "/host-keys/decide", map[string]any{"ids": []int{key}, "trust": true}, nil, 404)
	if w.Total != 0 {
		t.Fatalf("%+v", w)
	}
	if s := eva.status(other); s.CanView || s.CanCheck || !s.CanTrust {
		t.Fatalf("%+v", s)
	}
}

// TestImportKey: keys people bring along.
func TestImportKey(t *testing.T) {
	f := newField(t)
	f.start()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := ssh.MarshalPrivateKeyWithPassphrase(key, "x", []byte("GEHEIM-satz"))
	text := string(pem.EncodeToMemory(block))
	in := map[string]any{"name": "Mitgebracht", "kind": "key", "username": "root", "privilege": "root", "enabled": true, "private_key": text}
	message := func(want string) {
		t.Helper()
		var r struct{ Error struct{ Message string } }
		if code := f.a.do("POST", "/credentials", in, &r); code != 400 || r.Error.Message != want {
			t.Fatalf("%d %s, want %s", code, r.Error.Message, want)
		}
	}
	message("err.credential_passphrase_needed")
	in["passphrase"] = "x"
	message("err.credential_passphrase")
	in["passphrase"] = "GEHEIM-satz"
	var c connect.Credential
	f.a.must("POST", "/credentials", in, &c, 200)
	pub, _ := ssh.NewPublicKey(key.Public())
	if c.Fingerprint != ssh.FingerprintSHA256(pub) {
		t.Fatalf("%+v", c)
	}
	in["name"] = "mitgebracht"
	f.a.must("POST", "/credentials", in, nil, 409)
	in["private_key"] = "-----BEGIN nothing"
	message("err.credential_key")
	in["username"] = "a b"
	message("err.credential_user")
	f.stop()
	// another key for the collector, e.g. because the file was lost
	if _, err := collect.LoadKey(t.Context(), f.e.pool, filepath.Join(t.TempDir(), "lost")); err == nil {
		t.Fatal("a missing key was replaced without a word")
	}
	f.key, _ = vault.Generate()
	f.e.exec(`UPDATE collector SET seen_at=now() - interval '1 hour'`)
	var col connect.Collector
	f.a.must("GET", "/collector", nil, &col, 200)
	if col.Running {
		t.Fatal("not seen for an hour")
	}
	f.start()
	f.e.wait("new key", func() bool {
		f.a.must("GET", "/collector", nil, &col, 200)
		return col.Fingerprint == f.key.Public().Fingerprint()
	})
	if col.Unreadable != 1 || f.e.count(`SELECT count(*) FROM audit_log WHERE action='collector.key'`) != 2 {
		t.Fatalf("%+v", col)
	}
}
