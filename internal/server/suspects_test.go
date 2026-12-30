package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/collect"
	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/remote"
	"github.com/mtsonline/serverinventory/internal/sshtest"
	"github.com/mtsonline/serverinventory/internal/warn"
)

func (c *client) suspects(site int64) folders.Suspects {
	c.e.t.Helper()
	var d folders.Suspects
	c.must("GET", fmt.Sprintf("/sites/%d/suspects", site), nil, &d, 200)
	return d
}

func traced(s folders.Suspect) string {
	out := []string{}
	for _, x := range s.Traces {
		out = append(out, x.Kind+" "+x.Address+" "+x.What)
	}
	return strings.Join(out, ", ")
}

// shop is a server with a WordPress that was read once.
func (f *field) shop() (id, site int64, h *sshtest.Host, shop *sshtest.Shop) {
	f.e.t.Helper()
	cred := f.credential("k", "inventar", "none", nil)
	f.everywhere(cred.ID)
	id, h = f.played("web", "10.1.0.1")
	shop = sshtest.NewShop()
	h.Lock()
	h.Keys["inventar"], h.More = []string{cred.PublicKey}, shop.Answer
	h.Unlock()
	f.state(id, "key_new")
	f.trust(id)
	f.settled(id)
	return id, f.e.id(`SELECT id FROM sites WHERE kind='wordpress'`), h, shop
}

// TestSuspectFiles: from the server to the page of the website, with the
// warning, the traces and their rights, looking at a file, and its end.
func TestSuspectFiles(t *testing.T) {
	f := newField(t)
	e, a := f.e, f.a
	var asked []string
	status := 0
	e.internet(&asked, &status)
	e.exec(`INSERT INTO wordpress_checksums (version, locale) VALUES ('6.8.1', 'en_US'); INSERT INTO wordpress_plugin_sums (slug, version) VALUES ('akismet', '5.4'), ('own-shop', '1.0')`)
	e.fetch()
	f.start()
	id, site, h, shop := f.shop()
	again := func() {
		t.Helper()
		f.check(id)
		f.settled(id)
	}
	path := fmt.Sprintf("/sites/%d", site)
	if d := a.suspects(site); len(d.List) != 0 || !d.Accept || !d.Traces || d.Days != 14 || d.Folder == nil || d.Directory != "/srv/www/shop" {
		t.Fatalf("%+v", d)
	}
	var one inventory.SiteDetail
	if a.must("GET", path, nil, &one, 200); one.Suspects != 0 || one.Extensions[0].Files != "ok" || one.Extensions[1].Files != "unknown" {
		t.Fatalf("%+v", one)
	}
	if got := a.warnings("?rule=wordpress_files"); got != "" {
		t.Fatal(got)
	}

	// somebody breaks in
	h.Lock()
	shop.Hacked = time.Now().Add(-20 * time.Minute).Truncate(time.Second)
	shop.Plugin["class.akismet.php"] = "stolen"
	h.Unlock()
	again()
	d := a.suspects(site)
	if len(d.List) != 2 || d.List[0].File != sshtest.Backdoor || strings.Join(d.List[0].Reasons, " ") != "remote uploads" || d.List[1].File != "wp-content/plugins/akismet/class.akismet.php" || strings.Join(d.List[1].Reasons, " ") != "plugin_changed" {
		t.Fatalf("%+v", d.List)
	}
	x := d.List[0]
	if len(x.Sum) != 64 || x.Size == nil || *x.Size != 1234 || x.Owner != "www-data" || !x.Placed.Equal(shop.Hacked) || x.Written.Year() != 2020 || x.Near != 1 || len(x.Files) != 1 || x.Files[0].Name != "wp-content/languages/de.mo" {
		t.Fatalf("%+v", x)
	}
	if got := traced(x); got != "call 198.51.100.7 GET /"+sshtest.Backdoor+", login 192.0.2.7 deploy (publickey), request 198.51.100.7 POST /wp-admin/admin-ajax.php" {
		t.Fatal(got)
	}
	if a.must("GET", path, nil, &one, 200); one.Suspects != 2 || one.Extensions[0].Files != "changed" {
		t.Fatalf("%+v", one)
	}
	for q, want := range map[string]string{"?suspects=open": "shop.example.com", "?suspects=none": ""} {
		if got := a.itemNames("sites", q); got != want {
			t.Errorf("sites%s: %q", q, got)
		}
	}
	a.must("GET", "/sites?suspects=x", nil, nil, 400)
	e.judge()
	if got := a.warnings("?rule=wordpress_files"); got != "web wordpress_files /srv/www/shop 2" {
		t.Fatal(got)
	}
	// nothing with an address stays in the history or the results
	if n := e.count(`SELECT (SELECT count(*) FROM host_results WHERE data::text LIKE '%198.51.100.7%') + (SELECT count(*) FROM host_changes WHERE new::text LIKE '%198.51.100.7%')`); n != 0 {
		t.Fatal("addresses are kept for ever")
	}

	// rights
	nobody := e.client()
	nobody.must("GET", path+"/suspects", nil, nil, 401)
	nobody.login("nobody@example.com")
	nobody.must("GET", path+"/suspects", nil, nil, 403)
	seq := max(d.List[0].Seq, d.List[1].Seq)
	look := func(as string, seq int64, ids ...int64) map[string]any {
		return map[string]any{"ids": ids, "seq": seq, "as": as, "note": "vom Hoster"}
	}
	server := fmt.Sprintf("/hosts/%d", id)
	vera := e.member(a, "vera@example.com", server, inventory.PermView, folders.PermView)
	if v := vera.suspects(site); v.Accept || v.Traces || len(v.List) != 2 || !v.List[0].Hidden || len(v.List[0].Traces) != 0 || v.List[1].Hidden {
		t.Fatalf("traces without the right for them: %+v", v)
	}
	vera.must("POST", path+"/suspects/look", look("fine", seq, x.ID), nil, 403)
	inv := e.member(a, "inv@example.com", server, inventory.PermView, warn.PermView)
	inv.must("GET", path+"/suspects", nil, nil, 403)
	other := a.add("/hosts", host("db", "10.2.0.1"))
	olga := e.member(a, "olga@example.com", fmt.Sprintf("/hosts/%d", other), inventory.PermView, folders.PermView, folders.PermAccept, folders.PermTraces)
	olga.must("GET", path+"/suspects", nil, nil, 404)
	olga.must("POST", path+"/suspects/look", look("fine", seq, x.ID), nil, 404)
	a.must("GET", fmt.Sprintf("/sites/%d/suspects", e.id(`SELECT id FROM sites WHERE kind='proxy'`)), nil, nil, 404)

	// looking at them: only what the person has seen
	a.must("POST", path+"/suspects/look", look("fine", x.Seq-1, x.ID), nil, 409)
	a.must("POST", path+"/suspects/look", look("else", seq, x.ID), nil, 400)
	a.must("POST", path+"/suspects/look", look("fine", seq), nil, 400)
	a.must("POST", path+"/suspects/look", look("fine", seq, x.ID, 999), nil, 409)
	a.must("POST", path+"/suspects/look", look("fine", seq, x.ID), nil, 200)
	a.must("POST", path+"/suspects/look", look("fine", seq, x.ID), nil, 409)
	again()
	d = a.suspects(site)
	if len(d.List) != 2 || d.List[0].Accepted != nil || d.List[1].ID != x.ID || d.List[1].Accepted == nil || d.List[1].By != "Admin" || d.List[1].Note != "vom Hoster" {
		t.Fatalf("%+v", d.List)
	}
	// another content is suspicious again
	e.exec(`UPDATE wordpress_suspects SET sum=repeat('0', 64) WHERE id=$1`, x.ID)
	again()
	if d = a.suspects(site); d.List[0].ID != x.ID || d.List[0].Accepted != nil || d.List[0].Note != "" || d.List[0].Seq <= seq {
		t.Fatalf("%+v", d.List)
	}

	// what cannot be read is not gone; said to be removed and found again
	h.Lock()
	shop.Hacked, shop.Dark = time.Time{}, true
	h.Unlock()
	again()
	if d = a.suspects(site); d.List[0].Gone != nil || d.List[1].Gone != nil {
		t.Fatalf("%+v", d.List)
	}
	a.must("POST", path+"/suspects/look", look("removed", d.List[0].Seq, x.ID), nil, 200)
	if d = a.suspects(site); d.List[1].ID != x.ID || d.List[1].Gone == nil {
		t.Fatalf("%+v", d.List)
	}
	h.Lock()
	shop.Hacked, shop.Dark = time.Now().Add(-10*time.Minute).Truncate(time.Second), false
	h.Unlock()
	again()
	if d = a.suspects(site); d.List[0].ID != x.ID || d.List[0].Gone != nil || !d.List[0].Placed.Equal(shop.Hacked) {
		t.Fatalf("%+v", d.List)
	}

	// without the checksums nobody knows whether the plugin is fine again
	h.Lock()
	shop.Hacked, shop.Version, shop.Plugin = time.Time{}, "9.9", sshtest.Akismet()
	h.Unlock()
	again()
	if d = a.suspects(site); d.List[0].ID != x.ID || d.List[0].Gone != nil || d.List[0].Note != "" || d.List[1].Gone != nil {
		t.Fatalf("while checksums are to come: %+v", d.List)
	}
	// wordpress.org has none for that version: all is read, but the plugin is not compared
	if err := e.versions.Work(t.Context()); err != nil {
		t.Fatal(err)
	}
	again()
	if d = a.suspects(site); len(d.List) != 2 || d.List[0].File != "wp-content/plugins/akismet/class.akismet.php" || d.List[0].Gone != nil || d.List[1].Gone == nil {
		t.Fatalf("without checksums: %+v", d.List)
	}
	h.Lock()
	shop.Version = "5.4"
	h.Unlock()
	again()
	if d = a.suspects(site); len(d.List) != 2 || d.List[0].Gone == nil || d.List[1].Gone == nil {
		t.Fatalf("%+v", d.List)
	}
	e.judge()
	if got := a.warnings("?rule=wordpress_files"); got != "" {
		t.Fatal(got)
	}

	// traces do not stay
	if n := e.count(`SELECT count(*)::int FROM wordpress_traces`); n == 0 {
		t.Fatal("no traces to delete")
	}
	svc := &folders.Service{Pool: e.pool}
	e.exec(`UPDATE wordpress_traces SET last_at=now() - interval '13 days' WHERE kind='login'; UPDATE wordpress_traces SET last_at=now() - interval '15 days' WHERE kind <> 'login'`)
	if err := svc.Purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*)::int FROM wordpress_traces`); n != 1 {
		t.Fatalf("%d traces", n)
	}
	a.must("PUT", "/folders/wordpress", map[string]any{"watch": true, "level": 0, "trace_days": 7}, nil, 200)
	for _, s := range a.suspects(site).List {
		if len(s.Traces) != 0 {
			t.Fatal("a trace is shown after its time")
		}
	}
	if n := e.count(`SELECT count(*)::int FROM audit_log WHERE action IN ('suspect.fine', 'suspect.removed', 'folder.wordpress')`); n != 3 {
		t.Fatalf("%d entries in the change log", n)
	}
	if n := e.count(`SELECT count(*)::int FROM audit_log WHERE before::text || after::text LIKE '%198.51.100.7%'`); n != 0 {
		t.Fatal("addresses in the change log")
	}
}

// TestWordPressFolders: every WordPress is watched by itself, and updates of
// plugins explain themselves.
func TestWordPressFolders(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	id := a.add("/hosts", host("web", "10.1.0.1"))
	site := func(name, kind, dir string) {
		e.exec(`INSERT INTO sites (host_id, server, name, kind, directory) VALUES ($1, 'nginx', $2, $3, $4)`, id, name, kind, dir)
	}
	site("a", "wordpress", "/srv/a")
	site("a2", "wordpress", "/srv/a")
	site("b", "wordpress", "/srv/web/b")
	site("html", "html", "/srv/html")
	site("odd", "wordpress", "/srv/odd dir")
	site("up", "wordpress", "/srv/../etc")
	paths := func() string {
		t.Helper()
		out := []string{}
		for _, f := range a.folders(fmt.Sprintf("?host=%d&sort=path", id)) {
			out = append(out, fmt.Sprintf("%s %d %v", f.Path, f.Level, f.Auto))
		}
		return strings.Join(out, ", ")
	}
	want := func(what, list string) {
		t.Helper()
		if got := paths(); got != list {
			t.Fatalf("%s: %s", what, got)
		}
	}
	want("by itself", "/srv/a 0 true, /srv/web/b 0 true")
	for _, bad := range []map[string]any{{"watch": true, "level": 4, "trace_days": 14}, {"watch": true, "level": 0, "trace_days": 0}, {"watch": true, "level": 0, "trace_days": 91}} {
		a.must("PUT", "/folders/wordpress", bad, nil, 400)
	}
	vera := e.member(a, "vera@example.com", "", inventory.PermView, folders.PermView)
	vera.must("PUT", "/folders/wordpress", map[string]any{"watch": false, "level": 0, "trace_days": 14}, nil, 403)
	olga := e.member(a, "olga@example.com", fmt.Sprintf("/hosts/%d", id), inventory.PermView, folders.PermView, folders.PermEdit)
	olga.must("GET", "/folders/wordpress", nil, nil, 403)
	a.must("PUT", "/folders/wordpress", map[string]any{"watch": true, "level": 2, "trace_days": 14}, nil, 200)
	want("level", "/srv/a 2 true, /srv/web/b 2 true")
	var set folders.WordPress
	if vera.must("GET", "/folders/wordpress", nil, &set, 200); set != (folders.WordPress{Watch: true, Level: 2, Days: 14}) {
		t.Fatalf("%+v", set)
	}
	// what somebody has set goes first, also above it, and also "not here"
	a.add("/watches", watch("/srv/web", 1, nil))
	off := a.add(fmt.Sprintf("/hosts/%d/watches", id), watch("/srv/a", 0, map[string]any{"active": false}))
	want("own", "/srv/web 1 false")
	a.must("DELETE", fmt.Sprintf("/hosts/%d/watches/%d", id, off), nil, nil, 200)
	a.must("PUT", "/folders/wordpress", map[string]any{"watch": false, "level": 0, "trace_days": 14}, nil, 200)
	want("switched off", "/srv/web 1 false")
	a.must("PUT", "/folders/wordpress", map[string]any{"watch": true, "level": 2, "trace_days": 14}, nil, 200)
	want("switched on", "/srv/a 2 true, /srv/web 1 false")
	e.exec(`UPDATE sites SET gone_at=now() WHERE name IN ('a', 'a2')`)
	want("gone", "/srv/web 1 false")
	e.exec(`UPDATE sites SET gone_at=NULL WHERE name='a'`)
	want("there again", "/srv/a 2 true, /srv/web 1 false")

	// an update of a plugin
	sum := func(s string) string { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }
	release := func(version string, files map[string]string) {
		all := map[string][]string{}
		for n, s := range files {
			all[n] = []string{sum(s)}
		}
		raw, err := json.Marshal(all)
		if err != nil {
			t.Fatal(err)
		}
		e.exec(`INSERT INTO wordpress_plugin_sums (slug, version, files, known) VALUES ('p', $1, $2, true)`, version, raw)
	}
	release("1.0", map[string]string{"p.php": "1", "old/x.php": "x", "readme.txt": "r"})
	release("1.1", map[string]string{"p.php": "2", "new/y.php": "y", "readme.txt": "other", "lost.php": "l"})
	installed := func(version string) {
		t.Helper()
		if err := collect.Store(t.Context(), e.pool, id, probe.Result{Module: "wordpress", Values: probe.Values{"extensions": []probe.Row{{"directory": "/srv/a", "kind": "plugin", "name": "P", "slug": "p", "version": version}}}, Unread: map[string]string{}}); err != nil {
			t.Fatal(err)
		}
	}
	state := func(files ...string) probe.Folder { // "name=content" or "name/" for a folder
		f := probe.Folder{Path: "/srv/a", Entries: []probe.Entry{{Kind: "dir", Mode: "0755", IDs: "0:0"}}}
		for _, x := range files {
			name, text, file := strings.Cut(x, "=")
			en := probe.Entry{Path: "wp-content/plugins/" + strings.TrimSuffix(name, "/"), Kind: "dir", Mode: "0755", IDs: "33:33"}
			if file {
				en.Kind, en.Mode, en.Sum, en.Size, en.Time = "file", "0644", sum(text), int64(len(text)), 1
			}
			f.Entries = append(f.Entries, en)
		}
		return f
	}
	installed("1.0")
	e.read(id, state("p/", "p/p.php=1", "p/old/", "p/old/x.php=x", "p/readme.txt=r", "hello.php=h"))
	folder := a.folders(fmt.Sprintf("?host=%d&path=/srv/a", id))[0].ID
	updated := []string{"p/", "p/p.php=2", "p/new/", "p/new/y.php=y", "p/readme.txt=neu", "p/evil.php=e", "hello.php=changed"}
	e.read(id, state(updated...))
	const all = "wp-content/plugins/hello.php changed content, wp-content/plugins/p/evil.php new, "
	if got := a.changes(folder, ""); !strings.HasPrefix(got, all+"wp-content/plugins/p/new new, wp-content/plugins/p/new/y.php new") || strings.Count(got, ", ") != 6 {
		t.Fatalf("while the old version is known: %s", got)
	}
	installed("1.1")
	if got := a.changes(folder, ""); got != strings.TrimSuffix(all, ", ") {
		t.Fatalf("after the check has read the version: %s", got)
	}
	if got := a.changes(folder, "?state=settled"); strings.Count(got, "official") != 6 {
		t.Fatal(got)
	}
	// known before the folder is read: one line for the update
	release("1.2", map[string]string{"p.php": "3", "new/y.php": "y2", "readme.txt": "r", "evil.php": "good"})
	installed("1.2")
	e.read(id, state("p/", "p/p.php=3", "p/new/", "p/new/y.php=y2", "p/readme.txt=neu", "p/evil.php=e", "hello.php=changed"))
	if got := a.changes(folder, ""); got != strings.TrimSuffix(all, ", ") {
		t.Fatalf("a file that is not the official one: %s", got)
	}
	if got := a.changes(folder, "?state=settled"); strings.Count(got, "official 1.2: 2") != 1 || strings.Count(got, "official") != 7 {
		t.Fatal(got)
	}
	// rights are nobody's update, and what somebody has set is not explained away
	next := state("p/", "p/p.php=3", "p/new/", "p/new/y.php=y2", "p/readme.txt=neu", "p/evil.php=e", "hello.php=changed")
	next.Entries[2].Mode = "0777"
	e.read(id, next)
	if got := a.changes(folder, ""); !strings.Contains(got, "p/p.php changed mode") {
		t.Fatal(got)
	}
	a.add(fmt.Sprintf("/hosts/%d/watches", id), watch("/srv/a", 1, nil))
	release("1.3", map[string]string{"p.php": "4"})
	installed("1.3")
	e.read(id, state("p/", "p/p.php=4", "hello.php=changed"))
	if got := a.changes(folder, ""); !strings.Contains(got, "p/p.php changed content") {
		t.Fatal(got)
	}
}

// TestPluginChecksumsForHelper: only for programs that belong here, and only for what may exist.
func TestPluginChecksumsForHelper(t *testing.T) {
	f := newField(t)
	h := f.helperFor("web")
	f.join(h, f.code(map[string]any{"host_id": f.a.add("/hosts", host("web", "10.1.0.1"))}))
	const path = "/helper/plugin-checksums?slug=akismet&version="
	for want, got := range map[int]int{401: f.raw("sih_wrong", "GET", path+"5.4", ""), 200: f.raw(h.Token, "GET", path+"5.4", ""), 400: f.raw(h.Token, "GET", path+"..%2Fx", "")} {
		if got != want {
			t.Errorf("%d, want %d", got, want)
		}
	}
	svc := &remote.Service{Pool: f.e.pool}
	ask := func(slug, version string) *remote.PluginSums {
		t.Helper()
		out, err := svc.PluginChecksums(t.Context(), h.Token, probe.Plugin{Slug: slug, Version: version})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := ask("akismet", "5.4"); !out.Wait || out.Files != nil {
		t.Fatalf("%+v", out)
	}
	ask("bought", "1.0")
	var asked []string
	status := 0
	f.e.internet(&asked, &status)
	f.e.fetch()
	if out := ask("akismet", "5.4"); out.Wait || len(out.Files) != 3 || len(out.Files["akismet.php"]) != 1 {
		t.Fatalf("%+v", out)
	}
	if out := ask("bought", "1.0"); out.Wait || out.Files != nil {
		t.Fatalf("what does not exist is waited for: %+v", out)
	}
	ask("akismet", "5.5")
	status = 503
	f.e.fetch()
	if out := ask("akismet", "5.5"); out.Wait || out.Files != nil {
		t.Fatalf("a failure is waited for: %+v", out)
	}
	asked = nil
	if f.e.fetch(); strings.Contains(strings.Join(asked, " "), "plugin-checksums") {
		t.Fatal("asked again at once")
	}
	status = 0
	f.e.exec(`UPDATE wordpress_plugin_sums SET tried_at=now() - interval '2 hours'`)
	f.e.fetch()
	if out := ask("akismet", "5.5"); len(out.Files["new.php"]) != 2 {
		t.Fatalf("%+v", out)
	}
	if s := strings.Join(asked, " "); strings.Contains(s, "bought") {
		t.Fatal("asked again for what does not exist")
	}
	f.a.must("PUT", "/online", map[string]any{"versions": true, "plugins": false}, nil, 200)
	if out := ask("switched-off", "1.0"); out.Wait || f.e.count(`SELECT count(*)::int FROM wordpress_plugin_sums WHERE slug='switched-off'`) != 0 {
		t.Fatalf("%+v", out)
	}
}
