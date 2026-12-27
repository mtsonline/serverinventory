package server_test

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/sshtest"
)

func watch(path string, level int, more map[string]any) map[string]any {
	w := map[string]any{"path": path, "excludes": []string{}, "content": true, "level": level, "hours": 6, "active": true, "note": ""}
	for k, v := range more {
		w[k] = v
	}
	return w
}

// inFolder is a folder with these files: "name:sum" or "name:sum:mode".
func inFolder(path, reason string, files ...string) probe.Folder {
	f := probe.Folder{Path: path, Reason: reason, Entries: []probe.Entry{{Kind: "dir", Mode: "0755", Owner: "root:root", IDs: "0:0"}}}
	for _, x := range files {
		p := strings.Split(x, ":")
		e := probe.Entry{Path: p[0], Kind: "file", Mode: "0644", Owner: "root:root", IDs: "0:0", Size: 1, Time: 1, Sum: strings.Repeat(p[1], 64)}
		if len(p) > 2 {
			e.Mode = p[2]
		}
		f.Entries = append(f.Entries, e)
	}
	return f
}

func (e *env) read(host int64, f probe.Folder) {
	e.t.Helper()
	f, ok := f.Checked()
	if !ok {
		e.t.Fatal("not a folder")
	}
	if ok, err := folders.Keep(e.t.Context(), e.pool, host, f); err != nil || !ok {
		e.t.Fatal(ok, err)
	}
}

func (c *client) folders(query string) []folders.Folder {
	c.e.t.Helper()
	var p folders.Page
	c.must("GET", "/folders"+query, nil, &p, 200)
	return p.Folders
}

// watched are the folders of a host as "path level hours excludes".
func (c *client) watched(host int64) string {
	c.e.t.Helper()
	out := []string{}
	for _, f := range c.folders(fmt.Sprintf("?host=%d&sort=path", host)) {
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s %d %d %s", f.Path, f.Level, f.Hours, strings.Join(f.Excludes, "|"))))
	}
	return strings.Join(out, ", ")
}

// changes of a folder as "path kind what".
func (c *client) changes(id int64, query string) string {
	c.e.t.Helper()
	var p folders.Changes
	c.must("GET", fmt.Sprintf("/folders/%d/changes%s", id, query), nil, &p, 200)
	out := []string{}
	for _, x := range p.Changes {
		out = append(out, strings.Join(strings.Fields(strings.Join([]string{x.Path, x.Kind, strings.Join(x.What, "+"), x.As, x.By, x.Note}, " ")), " "))
	}
	return strings.Join(out, ", ")
}

func TestWatches(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	net := a.add("/networks", map[string]any{"name": "Büro", "cidr": "10.1.0.0/16"})
	small := a.add("/networks", map[string]any{"name": "Raum", "cidr": "10.1.1.0/24"})
	one := a.add("/lists", map[string]any{"name": "eins"})
	two := a.add("/lists", map[string]any{"name": "zwei"})
	web := a.add("/hosts", host("web", "10.1.1.1", one, two))
	db := a.add("/hosts", host("db", "10.1.2.1"))
	at := func(kind string, id int64) string { return fmt.Sprintf("/%s/%d/watches", kind, id) }

	if a.watched(web) != "" {
		t.Fatal("nothing is watched until somebody wants it")
	}
	everywhere := a.add("/watches", watch("/etc/", 1, map[string]any{"excludes": []string{" /cache ", "", "*.log", "*.log"}}))
	if got := a.watched(web) + "; " + a.watched(db); got != "/etc 1 6 *.log|/cache; /etc 1 6 *.log|/cache" {
		t.Fatal(got)
	}
	a.must("POST", "/watches", watch("/etc", 1, nil), nil, 409)
	for _, bad := range []map[string]any{{"path": "/"}, {"path": "etc"}, {"path": "/a b"}, {"path": "/a/../b"}, {"path": "/a;id"}, {"excludes": []string{"a'b"}}, {"excludes": []string{"-delete"}}, {"level": 4}, {"level": -1}, {"hours": 0}, {"hours": 169}, {"excludes": strings.Split(strings.Repeat("a b c ", 1), " ")[:0], "note": strings.Repeat("x", 501)}} {
		a.must("POST", "/watches", watch("/srv", 1, bad), nil, 400)
	}
	many := []string{}
	for i := range probe.MaxExcludes + 1 {
		many = append(many, fmt.Sprintf("x%d", i))
	}
	a.must("POST", "/watches", watch("/srv", 1, map[string]any{"excludes": many}), nil, 400)

	// the most exact place counts: host, lists, small network, large network, everywhere
	a.add(at("networks", net), watch("/etc", 2, nil))
	if got := a.watched(web) + "; " + a.watched(db); got != "/etc 2 6; /etc 2 6" {
		t.Fatal(got)
	}
	inSmall := a.add(at("networks", small), watch("/etc", 0, map[string]any{"hours": 1}))
	if got := a.watched(web) + "; " + a.watched(db); got != "/etc 0 1; /etc 2 6" {
		t.Fatal(got)
	}
	// two lists: the stricter of both, and only what both leave out
	a.add(at("lists", one), watch("/etc", 1, map[string]any{"hours": 4, "excludes": []string{"*.log", "a"}}))
	a.add(at("lists", two), watch("/etc", 3, map[string]any{"hours": 9, "excludes": []string{"b", "*.log"}}))
	if got := a.watched(web); got != "/etc 3 4 *.log" {
		t.Fatal(got)
	}
	own := a.add(at("hosts", web), watch("/etc", 1, map[string]any{"active": false}))
	a.add(at("hosts", web), watch("/srv/www", 2, nil))
	if got := a.watched(web); got != "/srv/www 2 6" {
		t.Fatalf("switched off at the host: %s", got)
	}
	a.must("DELETE", fmt.Sprintf("%s/%d", at("hosts", web), own), nil, nil, 200)
	a.must("DELETE", fmt.Sprintf("%s/%d", at("hosts", web), own), nil, nil, 404)
	a.must("DELETE", fmt.Sprintf("%s/%d", at("hosts", db), inSmall), nil, nil, 404)
	if got := a.watched(web); got != "/etc 3 4 *.log, /srv/www 2 6" {
		t.Fatal(got)
	}
	// a list, the address or a network changes: other entries count
	a.must("DELETE", fmt.Sprintf("/lists/%d", two), nil, nil, 200)
	if got := a.watched(web); got != "/etc 1 4 *.log|a, /srv/www 2 6" {
		t.Fatal(got)
	}
	a.must("DELETE", fmt.Sprintf("/lists/%d", one), nil, nil, 200)
	a.must("PUT", fmt.Sprintf("%s/%d", at("networks", small), inSmall), watch("/etc", 3, nil), nil, 200)
	if got := a.watched(web); got != "/etc 3 6, /srv/www 2 6" {
		t.Fatal(got)
	}
	e.exec(`UPDATE hosts SET ip='192.0.2.1' WHERE id=$1`, web)
	if got := a.watched(web); got != "/etc 1 6 *.log|/cache, /srv/www 2 6" {
		t.Fatal(got)
	}
	a.must("DELETE", fmt.Sprintf("/networks/%d", net), nil, nil, 200)
	if got := a.watched(db); !strings.HasPrefix(got, "/etc 1 6") {
		t.Fatal(got)
	}
	a.must("DELETE", fmt.Sprintf("/watches/%d", everywhere), nil, nil, 200)
	if a.watched(db) != "" {
		t.Fatal(a.watched(db))
	}
	if n := e.count(`SELECT count(*) FROM host_folders WHERE host_id=$1 AND path='/etc' AND NOT watched`, db); n != 1 {
		t.Fatal("what was known is gone")
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action IN ('folder.watch', 'folder.unwatch')`); n != 10 {
		t.Fatalf("%d entries in the log", n)
	}

	// rights: for one network only
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", small), "inventory.view", "folders.view")
	b.must("GET", "/watches", nil, nil, 403)
	b.must("GET", at("networks", small), nil, nil, 200)
	b.must("POST", at("networks", small), watch("/opt", 1, nil), nil, 403)
	b.must("GET", at("hosts", web), nil, nil, 404)
	if len(b.folders("")) != 0 {
		t.Fatal("folders of other hosts")
	}
	c := e.member(a, "cleo@example.com", "", "inventory.view")
	c.must("GET", "/folders", nil, nil, 403)
}

func TestFolders(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	web := a.add("/hosts", host("web", "10.1.0.1"))
	path := fmt.Sprintf("/hosts/%d/watches", web)
	w := a.add(path, watch("/srv", 2, nil))
	system, updates := fine()
	health := func() string {
		t.Helper()
		e.checked(web, "ok", system, updates)
		e.judge()
		h := a.host(web)
		return fmt.Sprintf("%d %v", *h.Level, h.Unknown)
	}
	now := func() folders.Folder {
		t.Helper()
		list := a.folders("")
		if len(list) != 1 {
			t.Fatalf("%d folders", len(list))
		}
		return list[0]
	}
	if f := now(); f.State != "new" || f.Base != nil || health() != "0 [folders]" {
		t.Fatalf("not read yet, so not in order: %+v %s", f, health())
	}
	e.read(web, inFolder("/srv", "", "a:1", "b:1", "c:1"))
	id := now().ID
	if f := now(); f.State != "ok" || f.Entries != 4 || f.Base == nil || f.BaseBy != "" || health() != "0 []" {
		t.Fatalf("first read: %+v %s", f, health())
	}
	if n := e.count(`SELECT count(*) FROM host_folders WHERE due_at BETWEEN now() + interval '5 hours' AND now() + interval '6 hours'`); n != 1 {
		t.Fatal("when it is read again")
	}
	e.read(web, inFolder("/srv", "", "a:2", "b:1:0666", "d:1"))
	if f := now(); f.State != "changed" || f.Added != 1 || f.Changed != 2 || f.Gone != 1 || f.Since == nil {
		t.Fatalf("%+v", f)
	}
	if got := a.changes(id, ""); got != "a changed content, b changed mode, c gone, d new" {
		t.Fatal(got)
	}
	if got := health() + " " + a.warnings(""); got != "2 [] web folders /srv 2" {
		t.Fatal(got)
	}
	// acknowledged: quiet, until something is added
	event := func() string {
		t.Helper()
		var k string
		if err := e.pool.QueryRow(t.Context(), `SELECT kind FROM warning_events ORDER BY id DESC LIMIT 1`).Scan(&k); err != nil {
			t.Fatal(err)
		}
		return k
	}
	warning := e.count(`SELECT id::int FROM warnings WHERE resolved_at IS NULL`)
	a.must("POST", "/warnings/handle", map[string]any{"ids": []int{warning}, "action": "ack"}, nil, 200)
	e.read(web, inFolder("/srv", "", "a:2", "b:1:0666", "d:1"))
	health()
	if event() != "raised" || a.warnings("?state=acked") == "" {
		t.Fatalf("the same again is no news: %s", event())
	}
	seq := now().Seq
	e.read(web, inFolder("/srv", "", "a:3", "b:1:0666", "d:1", "e:1"))
	health()
	if event() != "more" || a.warnings("?state=acked") != "" {
		t.Fatalf("something was added: %s", event())
	}
	// only what the person has seen can be accepted
	accept := func(body map[string]any, want int) {
		t.Helper()
		a.must("POST", fmt.Sprintf("/folders/%d/accept", id), body, nil, want)
	}
	accept(map[string]any{"seq": seq}, 409)
	seq = now().Seq
	change := func(path string) int {
		t.Helper()
		return e.count(`SELECT id::int FROM folder_changes WHERE path=$1 AND settled_at IS NULL`, path)
	}
	accept(map[string]any{"seq": seq, "changes": []int{}}, 400)
	accept(map[string]any{"seq": seq, "changes": []int{change("a"), 999999}}, 409)
	accept(map[string]any{"seq": seq, "changes": []int{change("a"), change("c"), change("d")}, "note": "Update"}, 200)
	if got := a.changes(id, ""); got != "b changed mode, e new" {
		t.Fatal(got)
	}
	// b is as it was again, e could not be read: only that is known
	e.read(web, inFolder("/srv", "incomplete", "a:3", "b:1"))
	if got := a.changes(id, "") + "; " + a.changes(id, "?state=settled"); got != "e new; b changed mode reverted, d new accepted Admin Update, c gone accepted Admin Update, a changed content accepted Admin Update" {
		t.Fatal(got)
	}
	if f := now(); f.State != "changed" || f.Reason != "incomplete" || health() != "2 [folders]" {
		t.Fatalf("%+v %s", f, health())
	}
	// nothing could be read: everything stays as it was
	e.read(web, probe.Folder{Path: "/srv", Reason: "timeout"})
	if got := a.changes(id, ""); got != "e new" || now().Reason != "timeout" {
		t.Fatal(got)
	}
	accept(map[string]any{"seq": now().Seq, "changes": nil}, 200)
	if f := now(); f.State != "unread" || f.BaseBy != "Admin" || f.Added+f.Changed+f.Gone != 0 || health() != "0 [folders]" {
		t.Fatalf("%+v %s", f, health())
	}
	accept(map[string]any{"seq": now().Seq}, 409)
	if got := a.warnings(""); got != "" {
		t.Fatal(got)
	}

	// an exclusion hides, and shows again, what is there; nothing about it is forgotten
	a.must("PUT", fmt.Sprintf("%s/%d", path, w), watch("/srv", 2, map[string]any{"excludes": []string{"e"}}), nil, 200)
	if n := e.count(`SELECT count(*) FROM host_folders WHERE due_at <= now()`); n != 1 {
		t.Fatal("read again at once with another exclusion")
	}
	e.read(web, inFolder("/srv", "", "a:3", "b:1", "d:1", "f:1"))
	if got := a.changes(id, ""); got != "f new" {
		t.Fatal(got)
	}
	accept(map[string]any{"seq": now().Seq}, 200)
	a.must("PUT", fmt.Sprintf("%s/%d", path, w), watch("/srv", 0, nil), nil, 200)
	e.read(web, inFolder("/srv", "", "a:3", "b:1", "d:1", "e:9", "f:1"))
	if got := a.changes(id, ""); got != "e changed content" {
		t.Fatal(got)
	}
	if got := health(); got != "0 []" { // level 0: only shown
		t.Fatal(got)
	}
	// the folder itself goes and comes back
	e.read(web, probe.Folder{Path: "/srv", Reason: "missing"})
	if got := a.changes(id, ""); got != "gone" || now().Gone != 1 {
		t.Fatal(got)
	}
	accept(map[string]any{"seq": now().Seq, "changes": []int{change("")}}, 200)
	if f := now(); f.State != "missing" || health() != "0 []" {
		t.Fatalf("%+v %s", f, health())
	}
	e.read(web, inFolder("/srv", "", "a:3", "x:1"))
	if got := a.changes(id, ""); got != "new" {
		t.Fatalf("it came back: %s", got)
	}
	accept(map[string]any{"seq": now().Seq}, 200)
	e.read(web, inFolder("/srv", "", "a:3"))
	if got := a.changes(id, ""); got != "x gone" {
		t.Fatal(got)
	}

	// filters, counts, table
	for q, want := range map[string]int{"?state=changed": 1, "?state=ok": 0, "?q=sr+we": 1, "?q=nix": 0, "?level=0": 1, "?level=1": 0, "?path=/srv": 1, "?sort=-since": 1, "?limit=25&page=9": 0} {
		if got := len(a.folders(q)); got != want {
			t.Errorf("%s: %d", q, got)
		}
	}
	for _, q := range []string{"?state=x", "?level=9", "?sort=x", "?limit=7", "?host=x"} {
		a.must("GET", "/folders"+q, nil, nil, 400)
	}
	var shares struct {
		Items []struct {
			Value string
			Count int
		}
	}
	for by, want := range map[string]string{"state": "changed", "path": "/srv", "level": "0"} {
		a.must("GET", "/folders/counts?by="+by, nil, &shares, 200)
		if len(shares.Items) != 1 || shares.Items[0].Value != want {
			t.Errorf("%s: %v", by, shares.Items)
		}
	}
	a.must("GET", "/folders/counts?by=x", nil, nil, 400)
	res, err := a.hc.Get(e.srv.URL + "/api/v1/folders/export.csv")
	if err != nil {
		t.Fatal(err)
	}
	table, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(table), "/srv,web,") {
		t.Errorf("%d %s", res.StatusCode, table)
	}
	a.must("GET", "/folders/999999", nil, nil, 404)

	// more changes than are kept one by one: all are counted, and all can be accepted
	lots := []string{"a:3"}
	for i := range folders.MaxChanges + 5 {
		lots = append(lots, fmt.Sprintf("n%04d:1", i))
	}
	e.read(web, inFolder("/srv", "", lots...))
	if f := now(); f.Added != folders.MaxChanges+5 || e.count(`SELECT count(*) FROM folder_changes WHERE settled_at IS NULL`) != folders.MaxChanges {
		t.Fatalf("%+v", f)
	}
	accept(map[string]any{"seq": now().Seq}, 200)
	if f := now(); f.State != "ok" || f.Entries != len(lots)+1 {
		t.Fatalf("%+v", f)
	}

	// who may only look, and who sees nothing of it
	b := e.member(a, "bea@example.com", fmt.Sprintf("/hosts/%d", web), "inventory.view", "folders.view")
	e.read(web, inFolder("/srv", "", "a:4"))
	if f := b.folders(""); len(f) != 1 || f[0].Accept {
		t.Fatalf("%+v", f)
	}
	b.must("POST", fmt.Sprintf("/folders/%d/accept", id), map[string]any{"seq": now().Seq}, nil, 403)
	c := e.member(a, "cleo@example.com", "", "inventory.view")
	c.must("GET", fmt.Sprintf("/folders/%d", id), nil, nil, 403)
	// all servers, but folders only on another one
	other := a.add("/hosts", map[string]any{"name": "other", "address": "10.9.9.9"})
	role := a.add("/roles", map[string]any{"name": "folders of one", "perms": []string{"folders.view", "folders.accept"}})
	a.must("PUT", fmt.Sprintf("/hosts/%d/access", other), []map[string]any{{"role_id": role, "user_id": e.count(`SELECT id::int FROM users WHERE email='cleo@example.com'`)}}, nil, 200)
	if f := c.folders(""); len(f) != 0 {
		t.Fatalf("%+v", f)
	}
	c.must("GET", fmt.Sprintf("/folders/%d", id), nil, nil, 404)
	c.must("GET", fmt.Sprintf("/folders/%d/changes", id), nil, nil, 404)
	c.must("GET", path, nil, nil, 403)
	// no longer watched: nothing is taken in any more, and there is no warning
	a.must("DELETE", fmt.Sprintf("%s/%d", path, w), nil, nil, 200)
	if ok, err := folders.Keep(t.Context(), e.pool, web, inFolder("/srv", "")); ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := health(); got != "0 []" || len(a.folders("")) != 0 {
		t.Fatal(got)
	}
	a.must("GET", fmt.Sprintf("/folders/%d", id), nil, nil, 200)
	a.must("GET", "/me/export", nil, nil, 200)
}

const appCommand = `nice -n 19 find -H /etc/app -xdev -name '*.log' -prune -o -exec stat -c "%f %u:%g %s %Y %U:%G %n" {} + -type f -size -52428801c -exec sha256sum {} +`

// TestFoldersRead: over SSH and by a helper the same is read.
func TestFoldersRead(t *testing.T) {
	f := newField(t)
	f.start()
	cred := f.credential("all", "monitor", "none", nil)
	f.everywhere(cred.ID)
	id, played := f.played("app", "10.9.0.2")
	played.AnyKey = "monitor"
	says := func(files ...string) {
		played.Lock()
		defer played.Unlock()
		played.Commands[appCommand] = sshtest.Answer{Out: sshtest.Folder("/etc/app", files...)}
	}
	says("a:1")
	f.state(id, "key_new")
	f.trust(id)
	f.settled(id)
	f.a.add("/watches", watch("/etc/app", 3, map[string]any{"excludes": []string{"*.log"}}))
	f.check(id)
	f.settled(id)
	if l := f.a.folders(""); len(l) != 1 || l[0].State != "ok" || l[0].Entries != 2 {
		t.Fatalf("%+v", l)
	}
	says("a:2")
	f.check(id)
	f.settled(id)
	l := f.a.folders("")
	if got := f.a.changes(l[0].ID, ""); got != "a changed content" {
		t.Fatal(got)
	}

	h := f.helperFor("app")
	h.runner.commands[appCommand] = sshtest.Answer{Out: sshtest.Folder("/etc/app", "a:2", "b:1")}
	f.join(h, f.code(map[string]any{"host_id": id}))
	f.runs(h)
	f.e.wait("its first check", func() bool { return h.runner.count() > 0 })
	f.settled(id)
	f.check(id) // the folder was read just now: again only because somebody asks
	f.e.wait("the helper reads the folder", func() bool { return f.a.changes(l[0].ID, "") == "a changed content, b new" })
	// a helper reports only while it does a check, and only what is in order
	body := `{"path":"/etc/app","reason":"","entries":[{"p":"","k":"dir"}]}`
	f.settled(id)
	if got := f.raw(h.Token, "POST", "/helper/folder", body); got != 409 {
		t.Errorf("not asked: %d", got)
	}
	if got := f.raw(h.Token, "POST", "/helper/folder", `{"path":"/etc/app","reason":"","entries":[]}`); got != 400 {
		t.Errorf("empty: %d", got)
	}
	if got := f.raw("sih_wrong", "POST", "/helper/folder", body); got != 401 {
		t.Errorf("unknown: %d", got)
	}
	if got := f.a.changes(l[0].ID, ""); got != "a changed content, b new" {
		t.Error(got)
	}
}
