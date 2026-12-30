package server_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/privacy"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/sources"
	"github.com/mtsonline/serverinventory/internal/sshtest"
)

func source(name, kind string, more map[string]any) map[string]any {
	in := map[string]any{"name": name, "kind": kind, "url": "", "branch": "", "path": "", "on_host_id": nil, "about": nil, "login": "none", "username": "", "password": "", "every_hours": 24, "enabled": true}
	for k, v := range more {
		in[k] = v
	}
	return in
}

func (c *client) source(id int64) sources.Source {
	c.e.t.Helper()
	var l []sources.Source
	c.must("GET", "/sources", nil, &l, 200)
	for _, s := range l {
		if s.ID == id {
			return s
		}
	}
	c.e.t.Fatalf("no source %d", id)
	return sources.Source{}
}

// suggested names suggestions as "thing what value (state of the place)".
func (c *client) suggested(query string) (string, []sources.Suggestion) {
	c.e.t.Helper()
	var p sources.Page
	c.must("GET", "/suggestions"+query, nil, &p, 200)
	out := []string{}
	for _, g := range p.Suggestions {
		v := g.Value
		out = append(out, strings.Join(strings.Fields(fmt.Sprintf("%s %s %s %s %s %s %s", g.Name, g.What, v.Duty, v.Name, v.Email, v.Text, strings.Join(v.Legal, ""))), " "))
	}
	return strings.Join(out, "\n"), p.Suggestions
}

func (c *client) decide(action string, more map[string]any, want int, ids ...int64) sources.Decided {
	c.e.t.Helper()
	in := map[string]any{"ids": ids, "action": action}
	for k, v := range more {
		in[k] = v
	}
	var out sources.Decided
	c.must("POST", "/suggestions", in, &out, want)
	return out
}

func (e *env) id(q string, args ...any) int64 {
	e.t.Helper()
	var id int64
	if err := e.pool.QueryRow(e.t.Context(), q, args...).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

const canary = "Kranich7x"

// TestSources: from the files of a folder to what is entered, and what a person refused stays away.
func TestSources(t *testing.T) {
	f := newField(t)
	f.texts = t.TempDir()
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(f.texts, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	web := f.a.add("/hosts", host("web1", "10.1.0.11"))
	other := f.a.add("/hosts", host("web2", "10.1.0.12"))
	f.e.exec(`INSERT INTO sites (host_id, server, name, aliases) VALUES ($1, 'nginx', 'shop.example.com', 'www.shop.example.com'), ($2, 'nginx', 'wiki.example.com', '')`, web, other)
	shop, wiki := f.e.id(`SELECT id FROM sites WHERE name='shop.example.com'`), f.e.id(`SELECT id FROM sites WHERE name='wiki.example.com'`)
	write("docs/web.md", `# Webseiten

## shop.example.com

Betreuer: Max Muster <max@example.com>
Zweck: Bestellungen annehmen
Rechtsgrundlage: Art. 6 Abs. 1 lit. b
Auftragsverarbeiter: Hoster GmbH
Admin-Passwort: `+canary+`

### Zugang

root `+canary+`

## wiki.example.com

Kontakt: Eva Beispiel <eva@example.com>
Löschfrist: 30 Tage

Diese Seite wird im Sommer durch das neue System abgelöst, bitte nichts mehr ändern.
`)
	f.start()
	id := f.a.add("/sources", source("Doku", "folder", map[string]any{"path": "docs"}))
	read := func(want string) sources.Source {
		t.Helper()
		var s sources.Source
		f.e.wait("source "+want, func() bool { s = f.a.source(id); return !s.Reading && s.State == want })
		return s
	}
	if s := read("ok"); s.Files != 1 || s.Skipped != 0 || s.Open != 7 {
		t.Errorf("%+v", s)
	}
	got, list := f.a.suggested("")
	if got != `shop.example.com contact technical Max Muster max@example.com
shop.example.com purpose Bestellungen annehmen
shop.example.com legal b
shop.example.com processor Hoster GmbH
wiki.example.com contact business Eva Beispiel eva@example.com
wiki.example.com retention 30 Tage
wiki.example.com comment Diese Seite wird im Sommer durch das neue System abgelöst, bitte nichts mehr ändern.` {
		t.Fatalf("suggestions:\n%s", got)
	}
	if p := list[0].Places; len(p) != 1 || p[0].Source != "Doku" || p[0].File != "docs/web.md" || p[0].Line != 5 || !strings.Contains(p[0].Excerpt, "Max Muster") {
		t.Errorf("place: %+v", p)
	}
	for _, table := range f.dump() {
		if strings.Contains(table, canary) {
			t.Errorf("the password is in the database: %.200s", table)
		}
	}

	// somebody has other data already
	f.a.says("sites", map[string]any{"retention": "10 Jahre"}, 200, wiki)
	if d := f.a.decide("accept", nil, 200, list[0].ID, list[1].ID, list[2].ID, list[3].ID, list[5].ID, list[6].ID); len(d.Done) != 5 || len(d.Left) != 1 || d.Left[0] != list[5].ID {
		t.Errorf("accepted: %+v", d)
	}
	d := f.a.thing("sites", shop)
	if d.Own.Purpose != "Bestellungen annehmen" || strings.Join(d.Own.Legal, "") != "b" || fmt.Sprint(d.Own.Processors) != fmt.Sprint([]privacy.Processor{{Name: "Hoster GmbH", Contract: "unknown"}}) {
		t.Errorf("entered: %+v", d.Own)
	}
	if n := f.e.count(`SELECT count(*) FROM duties d JOIN contacts c ON c.id=d.contact_id WHERE d.site_id=$1 AND d.duty='technical' AND c.email='max@example.com' AND c.note LIKE '%Doku, docs/web.md:5%'`, shop); n != 1 {
		t.Error("nobody is responsible")
	}
	if n := f.e.count(`SELECT count(*) FROM comments WHERE site_id=$1 AND body LIKE '%abgelöst%[Doku, docs/web.md:%'`, wiki); n != 1 {
		t.Error("no comment")
	}
	f.a.decide("accept", nil, 409, list[0].ID)
	if d := f.a.decide("accept", map[string]any{"replace": true, "value": map[string]any{"text": "60 Tage"}}, 200, list[5].ID); len(d.Done) != 1 || f.a.thing("sites", wiki).Own.Retention != "60 Tage" {
		t.Errorf("replaced: %+v", d)
	}
	// what is refused does not come back, also when the text is written a little differently
	f.a.decide("dismiss", nil, 200, list[4].ID)
	write("docs/web.md", "## wiki.example.com\n\nKontakt: Eva  Beispiel (eva@example.com)\n\n## shop.example.com\n\nInhaber: Team Verkauf\n")
	f.a.must("POST", fmt.Sprintf("/sources/%d/read", id), nil, nil, 200)
	f.e.wait("the new text", func() bool {
		got, _ := f.a.suggested("")
		return got == "shop.example.com contact business Team Verkauf"
	})
	if got, l := f.a.suggested("?state=dismissed"); got != "wiki.example.com contact business Eva Beispiel eva@example.com" || l[0].By == "" {
		t.Errorf("dismissed: %q %+v", got, l)
	} else {
		f.a.decide("reopen", nil, 200, l[0].ID)
		f.a.decide("dismiss", nil, 200, l[0].ID)
	}
	// a file that cannot be read this time keeps what is known from it
	write("docs/web.md", strings.Repeat("x", 300<<10))
	f.a.must("POST", fmt.Sprintf("/sources/%d/read", id), nil, nil, 200)
	if s := read("partly"); s.Skipped != 1 || s.Open != 1 {
		t.Errorf("%+v", s)
	}
	// nor does a folder that is away take anything
	if err := os.Rename(filepath.Join(f.texts, "docs"), filepath.Join(f.texts, "gone")); err != nil {
		t.Fatal(err)
	}
	f.a.must("POST", fmt.Sprintf("/sources/%d/read", id), nil, nil, 200)
	if s := read("no_folder"); s.Open != 1 || s.Read == nil {
		t.Errorf("%+v", s)
	}
	f.a.must("DELETE", fmt.Sprintf("/sources/%d", id), nil, nil, 200)
	if got, _ := f.a.suggested(""); got != "" {
		t.Errorf("left after the source went: %s", got)
	}
	// what was accepted stays known, but nobody's name longer than the text about them
	if got, _ := f.a.suggested("?state=accepted"); strings.Count(got, "\n") != 4 || strings.Contains(got, "contact") {
		t.Errorf("accepted: %s", got)
	}
	if got, _ := f.a.suggested("?state=dismissed"); got != "" {
		t.Errorf("dismissed: %s", got)
	}
}

// TestSuggestionRights: nobody sees or enters more this way than by hand.
func TestSuggestionRights(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.admin()
	web, other := a.add("/hosts", host("web1", "10.1.0.11")), a.add("/hosts", host("web2", "10.1.0.12"))
	list := a.add("/lists", map[string]any{"name": "Mine"})
	e.exec(`INSERT INTO host_list_members (list_id, host_id) VALUES ($1, $2)`, list, web)
	put := func(host int64, what, value, excerpt string) int64 {
		id := e.id(`INSERT INTO suggestions (host_id, what, value, key) VALUES ($1, $2, $3::text::jsonb, sha256(convert_to($3::text, 'UTF8'))) RETURNING id`, host, what, value)
		e.exec(`INSERT INTO suggestion_places (suggestion_id, site_id, file, line, excerpt) SELECT $1, s.id, 'https://x.example.com/', 1, $2 FROM sites s LIMIT 1`, id, excerpt)
		return id
	}
	e.exec(`INSERT INTO sites (host_id, server, name) VALUES ($1, 'nginx', 'x.example.com')`, web)
	contact, purpose, text := put(web, "contact", `{"duty":"technical","name":"Max Muster"}`, "Betreuer: Max Muster"), put(web, "purpose", `{"text":"Test"}`, "Betreuer: Max Muster\nZweck: Test"), put(web, "comment", `{"text":"Hallo"}`, "Hallo")
	far := put(other, "purpose", `{"text":"Fern"}`, "")
	var bob *client
	for i, c := range []struct {
		perms                   []string
		see                     string
		contact, purpose, write int
	}{
		{[]string{"inventory.view"}, "web1 purpose Test\nweb1 comment Hallo", 404, 403, 403},
		{[]string{"inventory.view", "inventory.comment", "privacy.view", "privacy.edit"}, "web1 purpose Test\nweb1 comment Hallo", 404, 200, 200},
		{[]string{"inventory.view", "inventory.contacts.read", "inventory.edit"}, "web1 contact technical Max Muster", 403, 0, 0},
	} {
		bob = e.member(a, fmt.Sprintf("p%d@example.com", i), fmt.Sprintf("/lists/%d", list), c.perms...)
		got, l := bob.suggested("")
		if got != c.see {
			t.Errorf("%v sees\n%s", c.perms, got)
		}
		for _, g := range l {
			if (g.Places[0].Excerpt != "") != (i == 2) {
				t.Errorf("%v: excerpt %q", c.perms, g.Places[0].Excerpt)
			}
		}
		bob.decide("accept", nil, c.contact, contact)
		if c.purpose != 0 {
			bob.decide("accept", nil, c.purpose, purpose)
			bob.decide("accept", nil, c.write, text)
		}
		bob.decide("dismiss", nil, 404, far)
		if i == 0 {
			bob.decide("dismiss", nil, 403, purpose) // also nobody else would see it any more
		}
	}
	if e.count(`SELECT count(*) FROM contacts`)+e.count(`SELECT count(*) FROM duties`) != 0 {
		t.Error("a contact came without the right to add one")
	}
	// a folder on a server is read with the rights of its check: that needs more than seeing the server
	keeper := e.member(a, "keeper@example.com", "", "sources.edit", "inventory.view")
	folder := source("x", "server", map[string]any{"path": "/srv/docs", "on_host_id": web})
	keeper.must("POST", "/sources", folder, nil, 403)
	e.member(a, "both@example.com", "", "sources.edit", "inventory.view", "inventory.edit").must("POST", "/sources", folder, nil, 200)
	bob.must("GET", "/sources", nil, nil, 403)
	bob.must("POST", "/sources", source("x", "folder", map[string]any{"path": "x"}), nil, 403)
	e.client().must("GET", "/suggestions", nil, nil, 401)
}

// TestSuggestedDates: a date becomes a comment, with the right to comment.
func TestSuggestedDates(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.admin()
	web := a.add("/hosts", host("web1", "10.1.0.11"))
	var ids []int64
	for _, w := range []string{"created", "changed"} {
		ids = append(ids, e.id(`INSERT INTO suggestions (host_id, what, value, key) VALUES ($1, $2, '{"text":"Erstellt am 3.2.2020"}', sha256(convert_to($2, 'UTF8'))) RETURNING id`, web, w))
	}
	e.member(a, "edit@example.com", "", "inventory.view", "inventory.edit", "privacy.edit").decide("accept", nil, 403, ids[0])
	writer := e.member(a, "write@example.com", "", "inventory.view", "inventory.comment")
	if got, _ := writer.suggested("?what=created"); got != "web1 created Erstellt am 3.2.2020" {
		t.Errorf("seen: %q", got)
	}
	writer.decide("accept", nil, 200, ids...)
	if n := e.count(`SELECT count(*) FROM comments WHERE host_id=$1 AND body='Erstellt am 3.2.2020'`, web); n != 2 {
		t.Errorf("%d comments", n)
	}
}

func TestSourceForms(t *testing.T) {
	f := newField(t)
	f.start()
	git := func(more map[string]any) map[string]any {
		in := source("Repo", "git", map[string]any{"url": "https://git.example.com/docs.git"})
		for k, v := range more {
			in[k] = v
		}
		return in
	}
	for i, in := range []map[string]any{git(map[string]any{"url": "http://git.example.com/x"}), git(map[string]any{"url": "https://max:x@git.example.com/x"}), git(map[string]any{"login": "key"}), git(map[string]any{"url": "git@git.example.com:x"}),
		git(map[string]any{"login": "password"}), git(map[string]any{"branch": "a..b"}), git(map[string]any{"path": "../x"}), git(map[string]any{"every_hours": 0}), source("x", "folder", nil), source("x", "server", map[string]any{"path": "/x"}),
		source("x", "folder", map[string]any{"path": "x", "login": "password", "password": "x"}), git(map[string]any{"name": ""})} {
		if got := f.a.do("POST", "/sources", in, nil); got != 400 {
			t.Errorf("%d: %d %v", i, got, in)
		}
	}
	host := f.a.add("/hosts", host("web1", "10.1.0.11"))
	for _, p := range []string{"docs", "/srv/../etc", "/srv/$(id)", "/srv/a b", ""} {
		f.a.must("POST", "/sources", source("x", "server", map[string]any{"path": p, "on_host_id": host}), nil, 400)
	}
	var s sources.Source
	f.a.must("POST", "/sources", git(map[string]any{"login": "password", "username": "bot", "password": canary, "enabled": false}), &s, 200)
	f.a.must("PUT", fmt.Sprintf("/sources/%d", s.ID), git(map[string]any{"login": "password", "username": "bot", "enabled": false, "branch": "main"}), &s, 200)
	// the password was entered for this address and nobody else gets it
	f.a.must("PUT", fmt.Sprintf("/sources/%d", s.ID), git(map[string]any{"login": "password", "username": "bot", "url": "https://evil.example.org/docs.git"}), nil, 400)
	f.a.must("POST", fmt.Sprintf("/sources/%d/read", s.ID), nil, nil, 409)
	for _, table := range f.dump() {
		if strings.Contains(table, canary) {
			t.Errorf("the password is in the database: %.200s", table)
		}
	}
	// changed behind the back of the app: the collector does not send it
	f.e.exec(`UPDATE sources SET url='https://evil.example.org/docs.git', enabled=true, next_at=now()`)
	f.e.wait("the refusal", func() bool { return f.a.source(s.ID).State == "key_lost" })
	// a key is made for the source; only its public half is shown
	f.a.must("PUT", fmt.Sprintf("/sources/%d", s.ID), git(map[string]any{"url": "git@git.example.com:docs.git", "login": "key", "enabled": false}), &s, 200)
	if !strings.HasPrefix(s.PublicKey, "ssh-ed25519 ") || s.URL != "ssh://git@git.example.com/docs.git" {
		t.Errorf("%+v", s)
	}
	f.a.must("POST", fmt.Sprintf("/sources/%d/trust", s.ID), map[string]any{"fingerprint": ""}, nil, 409)
}

// TestServerFolder: a folder on a server is read with its check, over SSH.
func TestServerFolder(t *testing.T) {
	f := newField(t)
	f.start()
	id, h := f.played("web1", "10.1.0.11")
	find := func(folder string) string {
		for _, c := range probe.Find("texts").Commands {
			if c.ID == "linux" {
				return strings.ReplaceAll(c.Run, "{each}", folder)
			}
		}
		return ""
	}
	h.Commands[find("/srv/docs")] = sshtest.Answer{Out: "/srv/docs/a.md:1:# web1.example.com\n/srv/docs/a.md:2:Kontakt: Max Muster\n/srv/docs/a.md:3:Passwort: " + canary + "\n/srv/docs/big.md\n/srv/other/b.md:1:Kontakt: Eva Beispiel\n"}
	h.Commands[find("/srv/none")] = sshtest.Answer{Err: "find: '/srv/none': No such file or directory\n", Exit: 1}
	c := f.credential("Key", "monitor", "none", nil)
	h.Keys["monitor"] = []string{c.PublicKey}
	f.everywhere(c.ID)
	about := map[string]any{"kind": "hosts", "id": id}
	docs := f.a.add("/sources", source("Server-Doku", "server", map[string]any{"path": "/srv/docs", "on_host_id": id, "about": about}))
	none := f.a.add("/sources", source("Nichts", "server", map[string]any{"path": "/srv/none", "on_host_id": id}))
	f.state(id, "key_new")
	f.trust(id)
	f.settled(id)
	f.e.wait("the folder", func() bool { return f.a.source(docs).State == "partly" && f.a.source(none).State == "no_folder" })
	if got, _ := f.a.suggested(""); got != "web1 contact business Max Muster" {
		t.Errorf("suggestions: %s", got)
	}
	for _, table := range f.dump() {
		if strings.Contains(table, canary) {
			t.Errorf("the password is in the database: %.200s", table)
		}
	}
}

// TestSiteVisit: only websites nobody is responsible for, and only where it is wanted.
func TestSiteVisit(t *testing.T) {
	f := newField(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<h1>Impressum</h1><p>Betreiber: Muster GmbH, "+strings.Split(r.Host, ".")[0]+"@example.com</p>")
	}))
	defer srv.Close()
	port := srv.Listener.Addr().String()[strings.LastIndex(srv.Listener.Addr().String(), ":")+1:]
	f.outside = map[string]string{"10.1.0.11:80": "127.0.0.1:" + port}
	web := f.a.add("/hosts", host("web1", "10.1.0.11"))
	f.e.exec(`INSERT INTO sites (host_id, server, name, ports) VALUES ($1, 'nginx', 'one.example.com', '80'), ($1, 'nginx', 'two.example.com', '80'), ($1, 'nginx', '*.example.com', '80'), ($1, 'nginx', 'try.example.com', '80'), ($1, 'nginx', 'away.example.com', '8080')`, web)
	one, two, away := f.e.id(`SELECT id FROM sites WHERE name='one.example.com'`), f.e.id(`SELECT id FROM sites WHERE name='two.example.com'`), f.e.id(`SELECT id FROM sites WHERE name='away.example.com'`)
	try := f.e.id(`SELECT id FROM sites WHERE name='try.example.com'`)
	f.a.must("POST", "/sites/test", map[string]any{"ids": []int64{try}, "test": true}, nil, 200)
	max := f.a.add("/contacts", map[string]any{"kind": "person", "name": "Max"})
	f.a.must("PUT", fmt.Sprintf("/sites/%d/duties", two), []map[string]any{{"duty": "technical", "contact_id": max}}, nil, 200)
	f.e.exec(`UPDATE connections SET visit=false`)
	f.start()
	visit := func(id int64) sources.VisitState {
		t.Helper()
		var v sources.VisitState
		f.a.must("GET", fmt.Sprintf("/sites/%d/visit", id), nil, &v, 200)
		return v
	}
	if v := visit(one); v.Wanted || v.Can {
		t.Errorf("switched off everywhere: %+v", v)
	}
	f.a.must("POST", fmt.Sprintf("/sites/%d/visit", one), nil, nil, 409)
	f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", web), map[string]any{"method": "off"}, nil, 200)
	f.e.exec(`UPDATE host_checks SET state='ok', next_at=now() + interval '1 day', lease_until=NULL WHERE host_id=$1`, web)
	f.e.wait("the refusal", func() bool { return visit(one).State == "off" })
	// a visit that runs right now with the old settings does not count
	f.e.wait("the other refusal", func() bool { return visit(away).State == "off" })
	f.e.exec(`UPDATE site_visits SET state='new', lease_until=now() + interval '1 hour', next_at=now() WHERE site_id=$1`, away)
	// switched on, it does not take days until somebody looks again
	f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", web), map[string]any{"method": "off", "visit": true}, nil, 200)
	f.e.exec(`UPDATE host_checks SET state='ok', next_at=now() + interval '1 day', lease_until=NULL WHERE host_id=$1`, web)
	f.e.wait("the visits", func() bool { return visit(one).State == "ok" && visit(away).State == "unreachable" })
	if got, l := f.a.suggested(""); got != "one.example.com contact business Muster GmbH one@example.com" || l[0].Places[0].Verified || l[0].Places[0].File != "http://one.example.com/" {
		t.Errorf("suggestions: %s %+v", got, l)
	}
	if v := visit(two); v.State != "new" || v.Waiting {
		t.Errorf("somebody is responsible there: %+v", v)
	}
	if v := visit(try); v.State != "new" || v.Waiting {
		t.Errorf("a test system is left alone: %+v", v)
	}
	f.a.must("POST", fmt.Sprintf("/sites/%d/visit", two), nil, nil, 200)
	f.a.must("POST", fmt.Sprintf("/sites/%d/visit", try), nil, nil, 200)
	f.e.wait("the visits asked for", func() bool { return visit(two).State == "ok" && visit(try).State == "ok" })
}

// TestSuggestedRecords: what the records of processing need is found in texts too, and joins what is entered.
func TestSuggestedRecords(t *testing.T) {
	f := newField(t)
	f.texts = t.TempDir()
	if err := os.Mkdir(filepath.Join(f.texts, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.texts, "docs", "shop.md"), []byte("# shop.example.com\n\nBetroffene Personen: Kunden und Zusteller\nDatenempfänger: Bank Beispiel\nSchutzmaßnahmen: Sicherung jede Nacht\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	web := f.a.add("/hosts", host("web1", "10.1.0.11"))
	f.e.exec(`INSERT INTO sites (host_id, server, name) VALUES ($1, 'nginx', 'shop.example.com')`, web)
	shop := f.e.id(`SELECT id FROM sites WHERE name='shop.example.com'`)
	f.a.says("sites", map[string]any{"subjects": []string{"customers"}, "disclosure": "some", "recipients": []string{"Zusteller"}, "measures": []string{"backup"}, "measures_other": "Notfallplan"}, 200, shop)
	f.start()
	id := f.a.add("/sources", source("Doku", "folder", map[string]any{"path": "docs"}))
	f.e.wait("the source", func() bool { s := f.a.source(id); return !s.Reading && s.State == "ok" })
	got, list := f.a.suggested("")
	if got != "shop.example.com subjects Kunden und Zusteller\nshop.example.com recipient Bank Beispiel\nshop.example.com measures Sicherung jede Nacht" {
		t.Fatalf("suggestions:\n%s", got)
	}
	if list[0].Now != "" || list[1].Now != "Zusteller" || list[2].Now != "Notfallplan" {
		t.Errorf("entered so far: %q %q %q", list[0].Now, list[1].Now, list[2].Now)
	}
	// one recipient more; other measures in words are not replaced without asking
	if d := f.a.decide("accept", nil, 200, list[0].ID, list[1].ID, list[2].ID); len(d.Done) != 2 || len(d.Left) != 1 || d.Left[0] != list[2].ID {
		t.Errorf("accepted: %+v", d)
	}
	f.a.decide("accept", map[string]any{"replace": true}, 200, list[2].ID)
	e := f.a.thing("sites", shop).Own
	if strings.Join(e.Subjects, " ") != "customers" || e.SubjectsOther != "Kunden und Zusteller" || e.Disclosure != "some" || strings.Join(e.Recipients, ", ") != "Bank Beispiel, Zusteller" || strings.Join(e.Measures, " ") != "backup" || e.MeasuresOther != "Sicherung jede Nacht" {
		t.Errorf("entered: %+v", e)
	}
	// what is entered already is not suggested again
	f.e.exec(`DELETE FROM suggestions`)
	f.a.must("POST", fmt.Sprintf("/sources/%d/read", id), nil, nil, 200)
	f.e.wait("the source again", func() bool { s := f.a.source(id); return !s.Reading && s.Read != nil })
	if got, _ := f.a.suggested(""); got != "" {
		t.Errorf("suggested although entered: %s", got)
	}
	// "none" is something else entered
	f.a.says("sites", map[string]any{"disclosure": "none", "recipients": []string{}}, 200, shop)
	f.a.must("POST", fmt.Sprintf("/sources/%d/read", id), nil, nil, 200)
	f.e.wait("the recipient", func() bool { got, list = f.a.suggested(""); return got == "shop.example.com recipient Bank Beispiel" })
	if d := f.a.decide("accept", nil, 200, list[0].ID); list[0].Now != "none" || len(d.Left) != 1 {
		t.Errorf("over none: %q %+v", list[0].Now, d)
	}
}
