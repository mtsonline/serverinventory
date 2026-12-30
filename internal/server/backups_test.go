package server_test

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/collect"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/sshtest"
)

func place(kind, path, pattern string, more map[string]any) map[string]any {
	p := map[string]any{"kind": kind, "path": path, "pattern": pattern, "hours": 26, "bytes": 1, "covers": nil, "active": true, "note": ""}
	for k, v := range more {
		p[k] = v
	}
	return p
}

func (c *client) backups(q string) []backups.Backup {
	c.e.t.Helper()
	var p backups.Page
	for range 5 { // one may turn up between counting and reading while the collector is at work
		if c.must("GET", "/backups"+q, nil, &p, 200); p.Total == len(p.Backups) {
			break
		}
	}
	if p.Total != len(p.Backups) {
		c.e.t.Fatalf("%d of %d", len(p.Backups), p.Total)
	}
	return p.Backups
}

// kept: the backups in short, "server path pattern state".
func (c *client) kept(q string) string {
	c.e.t.Helper()
	out := []string{}
	for _, b := range c.backups(q) {
		out = append(out, strings.Join(strings.Fields(strings.Join([]string{b.Host.Name, b.Path, b.Pattern, b.State, b.Reason}, " ")), " "))
	}
	return strings.Join(out, ", ")
}

// TestBackups: from the server where they are to the list and the warning of
// the server that is backed up.
func TestBackups(t *testing.T) {
	f := newField(t)
	e, a := f.e, f.a
	a.must("PUT", "/backups/settings", map[string]any{"on": true}, nil, 200)
	f.start()
	cred := f.credential("k", "inventar", "sudo", nil)
	plain := f.credential("p", "plain", "none", nil)
	f.everywhere(cred.ID, plain.ID)
	web := a.add("/hosts", host("web", "10.1.0.1"))
	nas, h := f.played("nas", "10.1.0.2")
	ago := func(hours float64) time.Time { return time.Now().Add(-time.Duration(hours * float64(time.Hour))) }
	b := &sshtest.Backups{Files: map[string]sshtest.Stored{
		"/backup/web":              {Size: -1, At: ago(2)},
		"/backup/web/db-1.sql.gz":  {Size: 5000, At: ago(50)},
		"/backup/web/db-2.sql.gz":  {Size: 6000, At: ago(20)},
		"/backup/web/db-3.sql.gz":  {Size: 20, At: ago(1)}, // the last one went wrong
		"/backup/web/sub/note.txt": {Size: 9000, At: ago(0.5)},
	}}
	h.Lock()
	h.Keys["inventar"], h.Keys["plain"], h.More = []string{cred.PublicKey}, []string{plain.PublicKey}, func(l string) (sshtest.Answer, bool) { return b.Answer(l, h.AsRoot) }
	h.Unlock()
	f.state(nas, "key_new")
	f.trust(nas)
	f.settled(nas)
	at := func(kind string, id int64) string { return fmt.Sprintf("/%s/%d/backup-places", kind, id) }
	step := func(name, q, want string, change func()) {
		t.Helper()
		if change != nil {
			h.Lock()
			change()
			h.Unlock()
			f.check(nas)
			f.settled(nas)
		}
		if got := a.kept(q); got != want {
			t.Fatalf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
	warned := func(want string) {
		t.Helper()
		e.judge()
		got := []string{}
		for _, r := range []string{"backup", "backup_failed", "backup_unread", "backup_none"} {
			if w := a.warnings("?rule=" + r); w != "" {
				list := strings.Split(w, ", ")
				slices.Sort(list)
				got = append(got, strings.Join(list, ", "))
			}
		}
		if s := strings.Join(got, " | "); s != want {
			t.Fatalf("warnings: %s, want %s", s, want)
		}
	}

	step("nothing is known by itself", "", "", nil)
	db := a.add(at("hosts", nas), place("files", "/backup/web/", "db-*.sql.gz", map[string]any{"bytes": 1000, "covers": map[string]any{"id": web, "name": ""}}))
	step("not read yet", "", "web /backup/web db-*.sql.gz new", nil)
	step("the newest that is large enough", "", "web /backup/web db-*.sql.gz ok", func() {})
	if x := a.backups("")[0]; x.LastName != "db-2.sql.gz" || *x.LastSize != 6000 || x.At == nil || x.At.Name != "nas" || !x.Other || time.Since(*x.Last) < 19*time.Hour || time.Since(*x.Last) > 21*time.Hour {
		t.Fatalf("%+v", x)
	}
	warned("")

	// too old: it counts from the hour in which a new one was due
	step("too old", "", "web /backup/web db-*.sql.gz late", func() { b.Files["/backup/web/db-2.sql.gz"] = sshtest.Stored{Size: 6000, At: ago(30)} })
	if x := a.backups("?state=bad")[0]; time.Since(x.Since) < 3*time.Hour || time.Since(x.Since) > 5*time.Hour {
		t.Fatalf("overdue since %v", x.Since)
	}
	warned("web backup /backup/web (db-*.sql.gz) 1")
	step("for longer", "?state=late", "web /backup/web db-*.sql.gz late", func() {
		b.Files["/backup/web/db-2.sql.gz"] = sshtest.Stored{Size: 6000, At: ago(26 + 49)}
		delete(b.Files, "/backup/web/db-1.sql.gz")
	})
	warned("web backup /backup/web (db-*.sql.gz) 2")

	// who cannot look does not say that all is well, and what was known stays
	step("closed", "", "web /backup/web db-*.sql.gz unread denied", func() {
		b.Closed = "/backup/web"
		b.Files["/backup/web/db-4.sql.gz"] = sshtest.Stored{Size: 6000, At: ago(1)}
		h.Sudo = "no"
	})
	if x := a.backups("")[0]; x.LastName != "db-2.sql.gz" || x.Last == nil {
		t.Fatalf("%+v", x)
	}
	warned("web backup /backup/web (db-*.sql.gz) 2") // still open
	e.exec(`UPDATE host_backups SET since=now() - interval '25 hours'`)
	warned("web backup /backup/web (db-*.sql.gz) 2 | web backup_unread /backup/web (db-*.sql.gz) 1")
	step("root can", "", "web /backup/web db-*.sql.gz ok", func() { h.Sudo = "" })
	warned("")

	// nobody has looked for a long time: what was fine once says nothing
	e.exec(`UPDATE host_backups SET read_at=now() - interval '75 hours'`)
	step("fine only a while ago", "?state=ok", "", nil)
	step("so it is not known", "?state=unread", "web /backup/web db-*.sql.gz unread stale", nil)
	hosts := func(q string) string {
		t.Helper()
		var p inventory.Page
		a.must("GET", "/hosts?sort=name&backup="+q, nil, &p, 200)
		names := []string{}
		for _, x := range p.Hosts {
			names = append(names, x.Name)
		}
		return strings.Join(names, " ")
	}
	if got := hosts("unread") + "/" + hosts("ok") + "/" + hosts("none"); got != "web//nas" {
		t.Fatal(got)
	}
	step("fine again", "", "web /backup/web db-*.sql.gz ok", func() {})
	if got := hosts("unread") + "/" + hosts("ok") + "/" + hosts("bad"); got != "/web/" {
		t.Fatal(got)
	}
	a.must("GET", "/hosts?backup=x", nil, nil, 400)

	// rights: who sees the server sees that it is backed up, but not where
	vera := e.member(a, "vera@example.com", fmt.Sprintf("/hosts/%d", web), inventory.PermView, backups.PermView)
	if x := vera.backups(""); len(x) != 1 || !x[0].Other || x[0].At != nil {
		t.Fatalf("%+v", x)
	}
	vera.must("GET", at("hosts", nas), nil, nil, 404)
	vera.must("GET", "/backup-places", nil, nil, 403)
	vera.must("POST", at("hosts", web), place("files", "/srv", "", nil), nil, 403)
	nina := e.member(a, "nina@example.com", fmt.Sprintf("/hosts/%d", nas), inventory.PermView, backups.PermView, backups.PermEdit)
	if x := nina.backups(""); len(x) != 0 {
		t.Fatalf("%+v", x)
	}
	var set []backups.Place
	if nina.must("GET", at("hosts", nas), nil, &set, 200); len(set) != 1 || set[0].Covers == nil || set[0].Covers.ID != 0 || set[0].Covers.Name != "" {
		t.Fatalf("%+v", set)
	}
	nina.must("PUT", fmt.Sprintf("%s/%d", at("hosts", nas), db), place("files", "/backup/web", "", nil), nil, 403)
	nina.must("DELETE", fmt.Sprintf("%s/%d", at("hosts", nas), db), nil, nil, 403)
	nina.must("POST", at("hosts", nas), place("files", "/backup/x", "", map[string]any{"covers": map[string]any{"id": web, "name": ""}}), nil, 404)
	olga := e.client()
	olga.login("olga@example.com")
	e.allHosts(a, "olga@example.com") // sees the servers, but not how they are backed up
	for _, p := range []string{"/backups", "/backups/counts?by=kind", "/backups/export.csv", fmt.Sprintf("/hosts/%d/backups", web), at("hosts", nas), "/hosts?backup=none"} {
		want := 403
		if strings.HasPrefix(p, "/hosts?") { // nothing, rather than an answer to a question nobody may ask
			var l inventory.Page
			if olga.must("GET", p, nil, &l, 200); l.Total != 0 {
				t.Fatalf("%s: %d", p, l.Total)
			}
			continue
		}
		olga.must("GET", p, nil, nil, want)
	}

	paul := e.member(a, "paul@example.com", fmt.Sprintf("/hosts/%d", a.add("/hosts", host("other", "10.3.0.1"))), inventory.PermView, backups.PermView)
	e.allHosts(a, "paul@example.com") // the right for one server says nothing about the others
	if x := paul.backups(""); len(x) != 0 {
		t.Fatalf("%+v", x)
	}
	paul.must("GET", fmt.Sprintf("/hosts/%d/backups", web), nil, nil, 404)
	e.exec(`DELETE FROM hosts WHERE name='other'`)

	// folders, places that are not there, and those with nothing in them
	a.add(at("hosts", nas), place("folders", "/backup", "", nil))
	a.add(at("hosts", nas), place("files", "/backup/db", "", nil))
	a.add(at("hosts", nas), place("files", "/backup/web", "*.zip", nil))
	step("several", "?sort=path", "nas /backup ok, nas /backup/db missing, nas /backup/web *.zip none, web /backup/web db-*.sql.gz ok", func() {})
	warned("nas backup /backup/db 1, nas backup /backup/web (*.zip) 1")
	step("by server", fmt.Sprintf("?host=%d&state=bad", nas), "nas /backup/db missing, nas /backup/web *.zip none", nil)
	step("words", "?q=10.1.0.1+zip", "", nil)
	step("words", "?q=nas+zip", "nas /backup/web *.zip none", nil)
	for _, q := range []string{"?kind=x", "?state=x", "?sort=x", "?limit=7", "?host=x", "?q=" + strings.Repeat("x", 201)} {
		a.must("GET", "/backups"+q, nil, nil, 400)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/backups/export.csv?sep=semicolon&host="+fmt.Sprint(web), nil)
	r, err := a.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(r.Body)
	if err := r.Body.Close(); err != nil || !strings.Contains(string(text), "web;") || !strings.Contains(string(text), "db-4.sql.gz;6000;26;nas;") {
		t.Fatalf("%v %s", err, text)
	}
	a.must("DELETE", fmt.Sprintf("%s/%d", at("hosts", nas), db), nil, nil, 200)
	warned("nas backup /backup/db 1, nas backup /backup/web (*.zip) 1")
	step("no longer backed up", fmt.Sprintf("?host=%d", web), "", nil)

	// services of systemd
	if n := e.count(`WITH x AS (DELETE FROM backup_places RETURNING 1) SELECT count(*) FROM x`); n != 3 {
		t.Fatal(n)
	}
	job := func(result string, started, ended time.Time) func() {
		return func() {
			b.Jobs = []sshtest.Job{{Unit: "restic.service", About: "Restic to the other house", Result: result, Started: started, Ended: ended}}
		}
	}
	step("it never ran", "", "nas restic.service new", job("success", time.Time{}, time.Time{}))
	warned("")
	step("it ran", "", "nas restic.service ok", job("success", ago(3), ago(2)))
	step("it failed", "", "nas restic.service failed exit-code", job("exit-code", ago(2), ago(1)))
	warned("nas backup_failed restic.service 2")
	step("a restart of the server is no good news", "", "nas restic.service failed exit-code", job("success", time.Time{}, time.Time{}))
	warned("nas backup_failed restic.service 2")
	if x := a.backups("")[0]; x.Last == nil || time.Since(*x.Last) < 119*time.Minute || x.Note != "Restic to the other house" || x.Forget {
		t.Fatalf("%+v", x)
	}
	step("fine again", "?kind=job", "nas restic.service ok", job("success", ago(0.2), ago(0.1)))
	warned("")
	id := a.backups("")[0].ID
	a.must("DELETE", fmt.Sprintf("/backups/%d", id), nil, nil, 409)
	step("nobody notices when it is gone, except for us", "", "nas restic.service gone", func() { b.Jobs = nil })
	warned("nas backup_failed restic.service 2")
	olga.must("DELETE", fmt.Sprintf("/backups/%d", id), nil, nil, 403)
	vera.must("DELETE", fmt.Sprintf("/backups/%d", id), nil, nil, 404)
	if x := nina.backups(""); len(x) != 1 || !x[0].Forget {
		t.Fatalf("%+v", x)
	}
	nina.must("DELETE", fmt.Sprintf("/backups/%d", id), nil, nil, 200)
	step("that is right", "", "", nil)
	step("and stays so", "", "", func() {})
	warned("")

	// only for those who want it: a server nobody has said anything about; scheduled jobs that look like it
	a.must("PUT", "/warning-rules/backup_none", map[string]any{"enabled": true, "soft": 1, "hard": nil, "critical": nil}, nil, 200)
	e.exec(`UPDATE host_health SET due_at=now()`)
	warned("nas backup_none 1")
	e.exec(`INSERT INTO host_doors (host_id, kind, ident, account, name, what, file, origin) VALUES ($1, 'job', '1', 'root', '/usr/local/bin/backup.sh', '0 3 * * *', '/etc/crontab', 'new'), ($1, 'job', '2', 'root', 'logrotate', '0 3 * * *', '/etc/cron.d/x', 'new'), ($1, 'job', '3', 'root', 'x', '0 3 * * *', '/etc/cron.daily/dpkg', 'new')`, nas)
	var x backups.OfHost
	if a.must("GET", fmt.Sprintf("/hosts/%d/backups", nas), nil, &x, 200); len(x.Hints) != 1 || x.Hints[0].Command != "/usr/local/bin/backup.sh" || x.Total != 0 {
		t.Fatalf("%+v", x)
	}
	if nina.must("GET", fmt.Sprintf("/hosts/%d/backups", nas), nil, &x, 200); len(x.Hints) != 0 {
		t.Fatalf("scheduled jobs without the right for them: %+v", x)
	}
	a.add(at("hosts", nas), place("stated", "", "", map[string]any{"note": "Snapshots beim Anbieter"}))
	step("stated is not checked", "", "nas stated", func() {})
	warned("")
	if got := hosts("stated") + "/" + hosts("ok") + "/" + hosts("none"); got != "nas//web" {
		t.Fatal(got)
	}
}

// TestBackupHelper: a helper looks for backups the same way.
func TestBackupHelper(t *testing.T) {
	f := newField(t)
	f.a.must("PUT", "/backups/settings", map[string]any{"on": true}, nil, 200)
	id := f.a.add("/hosts", host("inside", "10.9.0.1"))
	f.start()
	at := fmt.Sprintf("/hosts/%d", id)
	f.a.add(at+"/backup-places", place("files", "/backup", "*.gz", nil))
	h := f.helperFor("inside")
	h.runner.backups = sshtest.Backups{Files: map[string]sshtest.Stored{"/backup/a.gz": {Size: 10, At: time.Now().Add(-time.Hour)}}, Jobs: []sshtest.Job{{Unit: "borg.service", Result: "success", Ended: time.Now().Add(-time.Hour)}}}
	f.join(h, f.code(map[string]any{"host_id": id}))
	f.runs(h)
	f.e.wait("the backups", func() bool { return f.a.kept("?sort=path") == "inside /backup *.gz ok, inside borg.service ok" })
	f.settled(id)
	body := func(state, path string) string {
		return fmt.Sprintf(`{"kind":"files","path":%q,"pattern":"*.gz","hours":26,"bytes":1,"state":%q,"reason":"","time":0,"name":"","size":0}`, path, state)
	}
	if got := f.raw(h.Token, "POST", "/helper/backup", body("none", "/backup")); got != 409 {
		t.Errorf("not asked: %d", got)
	}
	if got := f.raw(h.Token, "POST", "/helper/backup", body("fine", "/backup")); got != 400 {
		t.Errorf("not in order: %d", got)
	}
	if got := f.raw("sih_wrong", "POST", "/helper/backup", body("none", "/backup")); got != 401 {
		t.Errorf("unknown: %d", got)
	}
	if got := f.a.kept("?kind=files"); got != "inside /backup *.gz ok" {
		t.Error(got)
	}

	// switched off it does not look, and what an older helper says all the same is not kept
	f.a.must("PUT", "/backups/settings", map[string]any{"on": false}, nil, 200)
	f.e.exec(`DELETE FROM host_results WHERE module='backups'`)
	f.e.exec(`UPDATE host_backups SET state='late'`)
	f.check(id)
	f.settled(id)
	f.e.exec(`UPDATE host_checks SET lease_until=now() + interval '1 minute' WHERE host_id=$1`, id)
	if ok, err := collect.StoreLeased(t.Context(), f.e.pool, id, probe.Result{Module: "backups", Values: probe.Values{"jobs": []probe.Row{}}}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if n := f.e.count(`SELECT (SELECT count(*) FROM host_results WHERE module='backups') + (SELECT count(*) FROM host_backups WHERE state <> 'late')`); n != 0 {
		t.Fatalf("%d read although backups are switched off", n)
	}
}

// TestBackupPlaces: which entry counts, and which are refused.
func TestBackupPlaces(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	a.must("PUT", "/backups/settings", map[string]any{"on": true}, nil, 200)
	net := a.add("/networks", map[string]any{"name": "Büro", "cidr": "10.1.0.0/16"})
	small := a.add("/networks", map[string]any{"name": "Raum", "cidr": "10.1.1.0/24"})
	one, two := a.add("/lists", map[string]any{"name": "eins"}), a.add("/lists", map[string]any{"name": "zwei"})
	web, db := a.add("/hosts", host("web", "10.1.1.1", one, two)), a.add("/hosts", host("db", "10.1.2.1"))
	at := func(kind string, id int64) string { return fmt.Sprintf("/%s/%d/backup-places", kind, id) }
	counts := func(want string) {
		t.Helper()
		out := []string{}
		for _, id := range []int64{web, db} {
			list := []string{}
			for _, b := range a.backups(fmt.Sprintf("?host=%d&sort=path", id)) {
				list = append(list, strings.TrimSpace(fmt.Sprintf("%s %d %d %s", b.Path, b.Hours, b.Bytes, b.Note)))
			}
			out = append(out, strings.Join(list, ", "))
		}
		if got := strings.Join(out, "; "); got != want {
			t.Fatalf("\n got %s\nwant %s", got, want)
		}
	}
	with := func(hours int, more map[string]any) map[string]any {
		p := place("files", "/backup", "", more)
		p["hours"] = hours
		return p
	}

	counts("; ")
	a.add("/backup-places", with(100, nil))
	counts("/backup 100 1; /backup 100 1")
	a.must("POST", "/backup-places", with(5, nil), nil, 409)
	a.add(at("networks", net), with(90, nil))
	inSmall := a.add(at("networks", small), with(80, nil))
	counts("/backup 80 1; /backup 90 1")
	a.add(at("lists", one), with(70, map[string]any{"note": "a"}))
	a.add(at("lists", two), with(60, map[string]any{"bytes": 9, "note": "b"})) // two lists: the stricter of both
	counts("/backup 60 9 a · b; /backup 90 1")
	off := a.add(at("hosts", web), with(1, map[string]any{"active": false}))
	counts("; /backup 90 1")
	a.must("DELETE", fmt.Sprintf("%s/%d", at("hosts", web), off), nil, nil, 200)
	a.must("DELETE", fmt.Sprintf("%s/%d", at("hosts", web), off), nil, nil, 404)
	a.must("DELETE", fmt.Sprintf("%s/%d", at("hosts", db), inSmall), nil, nil, 404)
	a.must("DELETE", fmt.Sprintf("/lists/%d", two), nil, nil, 200)
	counts("/backup 70 1 a; /backup 90 1")
	a.must("DELETE", fmt.Sprintf("/lists/%d", one), nil, nil, 200)
	a.must("PUT", fmt.Sprintf("%s/%d", at("networks", small), inSmall), with(50, nil), nil, 200)
	counts("/backup 50 1; /backup 90 1")
	e.exec(`UPDATE hosts SET ip='192.0.2.1' WHERE id=$1`, web)
	counts("/backup 100 1; /backup 90 1")
	a.must("DELETE", fmt.Sprintf("/networks/%d", net), nil, nil, 200)
	counts("/backup 100 1; /backup 100 1")

	for _, bad := range []map[string]any{{"kind": "job"}, {"kind": ""}, {"path": "/"}, {"path": "backup"}, {"path": "/a b"}, {"path": "/a/../b"}, {"path": "/a;id"}, {"pattern": "a'b"}, {"pattern": "a b"}, {"pattern": "$(id)"}, {"pattern": "-delete"}, {"pattern": "a/b"},
		{"hours": 0}, {"hours": 9001}, {"bytes": 0}, {"bytes": int64(1e16)}, {"note": strings.Repeat("x", 501)}, {"kind": "stated"}} {
		a.must("POST", at("hosts", web), place("files", "/srv", "", bad), nil, 400)
	}
	other := map[string]any{"covers": map[string]any{"id": db, "name": ""}}
	a.must("POST", at("networks", small), place("files", "/srv", "", other), nil, 400)
	a.must("POST", "/backup-places", place("files", "/srv", "", other), nil, 400)
	a.must("POST", at("hosts", web), place("stated", "", "", map[string]any{"note": "x", "covers": other["covers"]}), nil, 400)
	a.must("POST", at("hosts", web), place("files", "/srv", "", map[string]any{"covers": map[string]any{"id": 9999, "name": ""}}), nil, 404)
	a.add(at("hosts", db), place("files", "/srv", "*", map[string]any{"covers": map[string]any{"id": db, "name": ""}})) // itself is not another one
	if x := a.backups("?q=/srv"); len(x) != 1 || x[0].Other || x[0].Pattern != "" {
		t.Fatalf("%+v", x)
	}

	// the server that is backed up goes: nothing is left that nobody can see
	a.add(at("hosts", web), place("files", "/srv", "", other))
	if n := len(a.backups("?q=/srv")); n != 2 {
		t.Fatal(n)
	}
	e.exec(`DELETE FROM hosts WHERE id=$1`, db)
	if n, m := e.count(`SELECT count(*)::int FROM backup_places WHERE path='/srv'`), len(a.backups("?q=/srv")); n != 0 || m != 0 {
		t.Fatal(n, m)
	}
	if n := e.count(`SELECT count(*)::int FROM audit_log WHERE action='backup.place'`); n != 9 {
		t.Fatalf("%d entries in the log", n)
	}
}

// TestBackupsOption: by itself the app does not look after backups at all.
// Switched off, nothing gets lost; switched on again, nothing old counts as known.
func TestBackupsOption(t *testing.T) {
	f := newField(t)
	e, a := f.e, f.a
	f.start()
	cred := f.credential("k", "inventar", "sudo", nil)
	f.everywhere(cred.ID)
	nas, h := f.played("nas", "10.1.0.2")
	b := &sshtest.Backups{Files: map[string]sshtest.Stored{"/backup": {Size: -1, At: time.Now()}, "/backup/a.gz": {Size: 10, At: time.Now().Add(-time.Hour)}},
		Jobs: []sshtest.Job{{Unit: "restic.service", Result: "exit-code", Ended: time.Now().Add(-time.Hour)}, {Unit: "borg.service", Result: "success", Ended: time.Now().Add(-time.Hour)}}}
	asked := 0
	h.Lock()
	h.Keys["inventar"], h.More = []string{cred.PublicKey}, func(l string) (sshtest.Answer, bool) {
		if strings.Contains(l, "*restic*") || strings.Contains(l, "/backup") {
			asked++
		}
		return b.Answer(l, h.AsRoot)
	}
	h.Unlock()
	f.state(nas, "key_new")
	f.trust(nas)
	f.settled(nas)
	switched := func(on bool) {
		t.Helper()
		a.must("PUT", "/backups/settings", map[string]any{"on": on}, nil, 200)
		var me struct{ Backups bool }
		if a.must("GET", "/me", nil, &me, 200); me.Backups != on {
			t.Fatalf("/me says %v", me.Backups)
		}
	}
	reads := func() int {
		t.Helper()
		h.Lock()
		asked = 0
		h.Unlock()
		f.check(nas)
		f.settled(nas)
		h.Lock()
		defer h.Unlock()
		return asked
	}
	shown := func() string { // what is about backups in the rules, the modules and the results of the server
		t.Helper()
		out := []string{}
		var rules []struct{ ID string }
		a.must("GET", "/warning-rules", nil, &rules, 200)
		for _, r := range rules {
			out = append(out, r.ID)
		}
		var mods []struct{ ID string }
		a.must("GET", "/modules", nil, &mods, 200)
		for _, m := range mods {
			out = append(out, m.ID)
		}
		var s struct{ Results []struct{ Module string } }
		a.must("GET", fmt.Sprintf("/hosts/%d/status", nas), nil, &s, 200)
		for _, r := range s.Results {
			out = append(out, r.Module)
		}
		if len(out) < 20 {
			t.Fatal(out)
		}
		return strings.Join(slices.DeleteFunc(out, func(s string) bool { return !strings.HasPrefix(s, "backup") }), " ")
	}
	failed := func() string {
		t.Helper()
		e.judge()
		return a.warnings("?rule=backup_failed")
	}
	at := fmt.Sprintf("/hosts/%d/backup-places", nas)
	closed := func() {
		t.Helper()
		for _, x := range [][2]string{{"GET", "/backups"}, {"GET", "/backups/counts?by=state"}, {"GET", "/backups/export.csv"}, {"DELETE", "/backups/1"}, {"GET", fmt.Sprintf("/hosts/%d/backups", nas)}, {"GET", "/backup-places"}, {"GET", at}, {"DELETE", at + "/1"},
			{"GET", "/hosts?backup=none"}, {"GET", "/hosts/counts?by=os&backup=bad"}, {"GET", "/hosts/export.csv?backup=bad"}} {
			var err struct{ Error struct{ Message string } }
			if a.must(x[0], x[1], nil, &err, 404); err.Error.Message != "err.backups_off" {
				t.Fatalf("%s: %+v", x[1], err)
			}
		}
		a.must("POST", at, place("files", "/backup", "*.gz", nil), nil, 404)
		a.must("PUT", at+"/1", place("files", "/backup", "*.gz", nil), nil, 404)
		if n, s := reads(), shown(); n != 0 || s != "" {
			t.Fatalf("read %d times, shown: %s", n, s)
		}
	}

	closed() // by itself
	if n := e.count(`SELECT count(*)::int FROM host_backups`); n != 0 {
		t.Fatal(n)
	}
	switched(true)
	a.add(at, place("files", "/backup", "*.gz", nil))
	if n, s := reads(), shown(); n < 2 || s != "backup backup_failed backup_unread backup_none backups backup_files backups" {
		t.Fatalf("read %d times, shown: %s", n, s)
	}
	const all = "nas /backup *.gz ok, nas borg.service ok, nas restic.service failed exit-code"
	if got := a.kept("?sort=path"); got != all {
		t.Fatal(got)
	}
	if got := failed(); got != "nas backup_failed restic.service 2" {
		t.Fatal(got)
	}

	// off: no warnings, nothing is read, nothing is deleted; what comes too late does not count
	switched(false)
	if got := failed(); got != "" {
		t.Fatal(got)
	}
	closed()
	if err := backups.Keep(t.Context(), e.pool, nas, probe.Backed{Backup: probe.Backup{Kind: "files", Path: "/backup", Pattern: "*.gz", Hours: 26, Bytes: 1}, State: "none"}); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*)::int FROM host_backups WHERE state IN ('ok', 'failed')`); n != 3 {
		t.Fatal(n)
	}
	e.exec(`UPDATE host_backups SET read_at=now() - interval '30 days'`)

	// on again: not known until somebody has looked, but a failure stays open
	h.Lock()
	b.Jobs = b.Jobs[:1]
	h.Unlock()
	switched(true)
	if got := a.kept("?sort=path"); got != "nas /backup *.gz new, nas borg.service new, nas restic.service failed exit-code" {
		t.Fatal(got)
	}
	if got := failed(); got != "nas backup_failed restic.service 2" {
		t.Fatal(got)
	}
	if got := a.warnings("?rule=backup_unread"); got != "" {
		t.Fatal(got)
	}
	if n := reads(); n < 2 {
		t.Fatal(n)
	}
	if got := a.kept("?sort=path"); got != "nas /backup *.gz ok, nas borg.service gone, nas restic.service failed exit-code" { // it disappeared meanwhile
		t.Fatal(got)
	}

	// only administrators, and it is in the log; saving the same again is not
	switched(true)
	if n := e.count(`SELECT count(*)::int FROM audit_log WHERE action='backup.settings'`); n != 3 {
		t.Fatal(n)
	}
	vera := e.member(a, "vera@example.com", "", inventory.PermView, backups.PermView, backups.PermEdit)
	vera.must("GET", "/backups/settings", nil, nil, 403)
	vera.must("PUT", "/backups/settings", map[string]any{"on": false}, nil, 403)
}

// TestBackupsUpgrade: whoever has named places before there was the option
// keeps everything; for all others it is off.
func TestBackupsUpgrade(t *testing.T) {
	for _, used := range []bool{true, false} {
		pool, core := emptyDatabase(t), db.CoreSource()
		before := fstest.MapFS{}
		files, err := fs.Glob(core.Files, "*.sql")
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if f < "0027" {
				b, err := fs.ReadFile(core.Files, f)
				if err != nil {
					t.Fatal(err)
				}
				before[f] = &fstest.MapFile{Data: b}
			}
		}
		if err := db.Migrate(t.Context(), pool, []db.Source{{Name: "core", Files: before}}); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO hosts (name, address, ip) VALUES ('web', '10.1.0.1', '10.1.0.1')`); err != nil {
			t.Fatal(err)
		}
		if used {
			if _, err := pool.Exec(t.Context(), `INSERT INTO backup_places (kind, path) VALUES ('files', '/backup')`); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(t.Context(), `UPDATE host_backups SET state='ok'`); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Migrate(t.Context(), pool, []db.Source{core}); err != nil {
			t.Fatal(err)
		}
		if on, err := backups.On(t.Context(), pool); err != nil || on != used {
			t.Fatalf("places named: %v, on: %v, %v", used, on, err)
		}
		var ok int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM host_backups WHERE state='ok'`).Scan(&ok); err != nil || used != (ok == 1) {
			t.Fatal(ok, err)
		}
	}
}
