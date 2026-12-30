package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/sshtest"
	"github.com/mtsonline/serverinventory/internal/versions"
	"github.com/mtsonline/serverinventory/internal/warn"
)

func (c *client) sites(query string) []inventory.Site {
	c.e.t.Helper()
	var p inventory.ItemPage[inventory.Site]
	c.must("GET", "/sites"+query, nil, &p, 200)
	if p.Total != len(p.Items) {
		c.e.t.Fatalf("%d of %d websites", len(p.Items), p.Total)
	}
	return p.Items
}

// itemNames are the names of the websites or applications.
func (c *client) itemNames(kind, query string) string {
	c.e.t.Helper()
	var p inventory.ItemPage[inventory.Item]
	c.must("GET", "/"+kind+query, nil, &p, 200)
	out := []string{}
	for _, x := range p.Items {
		out = append(out, x.Name)
	}
	return strings.Join(out, " ")
}

// internet lets the service ask the played internet; asked are the requests. With a status it
// fails, 200 is an answer without content.
func (e *env) internet(asked *[]string, status *int) {
	mux := sshtest.Internet()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.URL.RequestURI())
		if *status != 0 {
			if *status == 200 {
				_, _ = w.Write([]byte(`{"result":[]}`))
				return
			}
			w.WriteHeader(*status)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	e.t.Cleanup(srv.Close)
	e.versions.EndOfLife, e.versions.WordPress, e.versions.Downloads, e.versions.OSV, e.versions.DockerHub = srv.URL, srv.URL, srv.URL, srv.URL, srv.URL
}

func (e *env) fetch() {
	e.t.Helper()
	if err := e.versions.Work(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
}

// TestFound: from the server to the lists of websites and applications, with
// what the internet knows about them, comments, people, warnings and the end.
func TestFound(t *testing.T) {
	f := newField(t)
	e, a := f.e, f.a
	var asked []string
	status := 0
	e.internet(&asked, &status)
	e.fetch()
	e.exec(`INSERT INTO wordpress_checksums (version, locale) VALUES ('6.8.1', 'en_US')`)
	e.fetch()

	f.start()
	cred := f.credential("k", "inventar", "none", nil)
	f.everywhere(cred.ID)
	id, h := f.played("web", "10.1.0.1")
	other := a.add("/hosts", host("db", "10.2.0.1"))
	shop := sshtest.NewShop()
	shop.Until = time.Now().Add(20 * 24 * time.Hour)
	h.Lock()
	h.Keys["inventar"], h.More = []string{cred.PublicKey}, shop.Answer
	h.Unlock()
	f.state(id, "key_new")
	f.trust(id)
	f.settled(id)

	list := a.sites("")
	if len(list) != 2 || list[0].Name != "app.example.com" || list[0].Kind != "proxy" || list[1].Kind != "wordpress" || list[1].Version != "6.8.1" || list[1].Core != "ok" || list[1].Support != "ended" || list[1].Latest != "6.8.3" || list[1].CertUntil == nil || list[1].Host.ID != id {
		t.Fatalf("%+v", list)
	}
	app, site := list[0], list[1]
	for q, want := range map[string]string{
		"?q=www.shop": "shop.example.com", "?q=WEB+proxy": "app.example.com", "?kind=wordpress": "shop.example.com", "?kind=wordpress&version=6": "shop.example.com", "?kind=wordpress&version=6.8": "shop.example.com",
		"?version=6.80": "", "?support=ended": "shop.example.com", "?support=ok": "", "?certificate=soon": "shop.example.com", "?certificate=none": "app.example.com", "?certificate=expired": "", "?certificate=ok": "", "?core=ok": "shop.example.com",
		"?core=changed": "", "?gone=true": "", "?sort=-name": "shop.example.com app.example.com", "?sort=certificate": "shop.example.com app.example.com", "?q=100%25": "", "?contact=none": "app.example.com shop.example.com",
		fmt.Sprintf("?host=%d", other): "", fmt.Sprintf("?host=%d", id): "app.example.com shop.example.com",
	} {
		if got := a.itemNames("sites", q); got != want {
			t.Errorf("sites%s: %q, want %q", q, got, want)
		}
	}
	for _, q := range []string{"?sort=x", "?certificate=x", "?limit=7", "?limit=-1", "?host=x", "?q=" + strings.Repeat("x", 201)} {
		a.must("GET", "/sites"+q, nil, nil, 400)
	}
	for q, want := range map[string]string{"?name=WordPress": "WordPress", "?name=nginx&support=package": "nginx", "?name=WordPress&support=ended": "WordPress", "?name=WordPress&version=6.8": "WordPress"} {
		if got := a.itemNames("apps", q); got != want {
			t.Errorf("apps%s: %q, want %q", q, got, want)
		}
	}
	for q, want := range map[string]string{"?app=nginx": "web", "?app=WordPress&app_version=6.8.1": "web", "?app=WordPress&app_version=6.9": "", "?site=wordpress": "web", "?site=joomla": ""} {
		if got := a.names(q); got != want {
			t.Errorf("hosts%s: %q, want %q", q, got, want)
		}
	}
	var one inventory.SiteDetail
	path := fmt.Sprintf("/sites/%d", site.ID)
	a.must("GET", path, nil, &one, 200)
	if len(one.Files) != 0 || len(one.Extensions) != 2 || one.Extensions[0].Known != nil || one.Compared == nil {
		t.Fatalf("%+v", one)
	}

	// the versions of the plugins: only the names of the plugins go out
	asked = nil
	e.fetch()
	a.must("GET", path, nil, &one, 200)
	if x := one.Extensions; x[0].Latest != "5.5" || !*x[0].Known || *x[1].Known || x[1].Latest != "" {
		t.Fatalf("%+v", x)
	}
	if s := strings.Join(asked, " "); len(asked) != 4 || !strings.Contains(s, "/plugin-checksums/akismet/5.4.json") || strings.Contains(s, "example") || !strings.Contains(s, "akismet") {
		t.Fatalf("asked: %s", s)
	}
	asked = nil
	if e.fetch(); len(asked) != 0 {
		t.Fatalf("asked again at once: %v", asked)
	}

	// rights: a website belongs to its server
	apath := fmt.Sprintf("/apps/%d", e.count(`SELECT id::int FROM apps WHERE name='WordPress'`))
	nobody := e.client()
	for _, p := range []string{"/sites", "/apps", path, apath, "/site-kinds", "/app-versions", path + "/comments", path + "/responsible", "/online"} {
		nobody.must("GET", p, nil, nil, 401)
	}
	nobody.login("nobody@example.com")
	for _, p := range []string{"/sites", "/apps", path, apath, "/site-kinds", "/app-versions", path + "/comments", path + "/responsible", "/online"} {
		nobody.must("GET", p, nil, nil, 403)
	}
	olga := e.member(a, "olga@example.com", fmt.Sprintf("/hosts/%d", other), inventory.PermView, inventory.PermEdit, inventory.PermComment, inventory.PermContactsRead)
	for _, p := range []string{path, apath, path + "/comments", path + "/responsible", path + "/duties"} {
		olga.must("GET", p, nil, nil, 404)
	}
	olga.must("POST", path+"/comments", map[string]string{"body": "x"}, nil, 404)
	olga.must("DELETE", path, nil, nil, 404)
	if olga.itemNames("sites", "") != "" || olga.itemNames("apps", "") != "" {
		t.Fatal("somebody else's websites")
	}
	for _, p := range []string{"/site-kinds", "/app-versions"} {
		var counts []inventory.Count
		if olga.must("GET", p, nil, &counts, 200); len(counts) != 0 {
			t.Fatalf("%s: %+v", p, counts)
		}
		if a.must("GET", p, nil, &counts, 200); len(counts) == 0 {
			t.Fatalf("%s is empty", p)
		}
	}
	vera := e.member(a, "vera@example.com", fmt.Sprintf("/hosts/%d", id), inventory.PermView, warn.PermView)
	if got := vera.itemNames("sites", ""); got != "app.example.com shop.example.com" {
		t.Fatal(got)
	}
	vera.must("POST", path+"/comments", map[string]string{"body": "x"}, nil, 403)
	vera.must("DELETE", path, nil, nil, 403)
	vera.must("PUT", path+"/duties", []any{}, nil, 403)
	vera.must("GET", path+"/connection", nil, nil, 404)
	a.must("GET", path+"/connection", nil, nil, 404)
	a.must("GET", path+"/warning-rules", nil, nil, 404)
	a.must("GET", path+"/access", nil, nil, 404)

	// comments and people; the entry at the website goes before the one of the server
	a.add(path+"/comments", map[string]string{"body": "Relaunch im Mai", "field": "kind"})
	var mine struct {
		Comments []struct{ Object, Body string }
	}
	if a.must("GET", "/me/export", nil, &mine, 200); len(mine.Comments) != 1 || mine.Comments[0].Object != "shop.example.com" {
		t.Fatalf("own data: %+v", mine)
	}
	anna := a.add("/contacts", map[string]string{"kind": "person", "name": "Vera", "email": "Vera@example.com"})
	bert := a.add("/contacts", map[string]string{"kind": "person", "name": "Bert"})
	duty := func(p string, who int64) {
		t.Helper()
		a.must("PUT", p+"/duties", []map[string]any{{"duty": "technical", "contact_id": who}}, nil, 200)
	}
	duty(fmt.Sprintf("/hosts/%d", id), bert)
	duty(path, anna)
	for p, want := range map[string]string{path: "Vera site", fmt.Sprintf("/sites/%d", app.ID): "Bert host"} {
		var l []inventory.Duty
		if a.must("GET", p+"/responsible", nil, &l, 200); len(l) != 1 || l[0].Contact == nil || l[0].Contact.Name+" "+l[0].From != want {
			t.Fatalf("%s: %+v, want %s", p, l, want)
		}
		if vera.must("GET", p+"/responsible", nil, &l, 200); len(l) != 1 || l[0].Contact != nil {
			t.Fatalf("%s shows who it is: %+v", p, l)
		}
	}
	if got := a.itemNames("sites", fmt.Sprintf("?contact=%d", anna)); got != "shop.example.com" {
		t.Fatal(got)
	}
	if got := vera.itemNames("sites", fmt.Sprintf("?contact=%d", anna)); got != "" {
		t.Fatalf("contact found by filter: %q", got)
	}

	// a file is changed, a website goes; who only has the website hears of it
	vera.must("PUT", "/me/notice-settings", map[string]any{"soft": map[string]any{"app": true, "push": false, "mail": "off"}, "hard": map[string]any{"app": true, "push": false, "mail": "off"},
		"critical": map[string]any{"app": true, "push": false, "mail": "now"}, "digest_hour": 7, "only_mine": true}, nil, 200)
	e.tell()
	if got := strings.Split(vera.noticed(""), ", "); !slices.Equal(slices.Sorted(slices.Values(got)), []string{"raised certificate web 1", "raised support web 2", "raised wordpress_flaws web 2"}) {
		t.Fatalf("told: %s", got)
	}
	h.Lock()
	h.Sudo, shop.Lock, shop.Gone = "no", true, true
	h.Unlock()
	f.check(id)
	f.settled(id)
	if got := a.itemNames("sites", ""); got != "app.example.com shop.example.com" { // not readable is not gone
		t.Fatal(got)
	}
	h.Lock()
	shop.Lock = false
	shop.Files["wp-login.php"], shop.Files["wp-includes/evil.php"], shop.Gone = "stolen", "x", true
	h.Unlock()
	f.check(id)
	f.settled(id)
	if a.must("GET", path, nil, &one, 200); one.Core != "changed" || fmt.Sprint(one.Files) != "[{wp-includes/evil.php extra} {wp-login.php changed}]" || one.Comments != 1 {
		t.Fatalf("%+v", one)
	}
	e.tell()
	if got := e.subjects("vera@example.com"); !strings.Contains(got, "Critical") || !strings.Contains(got, "web") {
		t.Fatal(got)
	}
	if got := a.warnings("?rule=wordpress"); got != "web wordpress /srv/www/shop 3" {
		t.Fatal(got)
	}

	// what is gone stays until somebody deletes it, with what was written
	if a.itemNames("sites", "") != "shop.example.com" || a.itemNames("sites", "?gone=true") != "app.example.com" {
		t.Fatal(a.itemNames("sites", ""), a.itemNames("sites", "?gone=true"))
	}
	old := fmt.Sprintf("/sites/%d", app.ID)
	a.add(old+"/comments", map[string]string{"body": "zieht um"})
	a.must("DELETE", path, nil, nil, 409)
	a.must("DELETE", old, nil, nil, 200)
	a.must("GET", old, nil, nil, 404)
	if n := e.count(`SELECT count(*)::int FROM audit_log WHERE action='site.delete' AND before->'comments'->0->>'body'='zieht um'`); n != 1 {
		t.Fatal("the change log has lost the comment")
	}
}

// TestSlowChecksums: a question that is still under way has not failed.
func TestSlowChecksums(t *testing.T) {
	f := newField(t)
	play := sshtest.Internet()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/core/") {
			time.Sleep(1500 * time.Millisecond)
		}
		play.ServeHTTP(w, r)
	}))
	defer srv.Close()
	f.e.versions.EndOfLife, f.e.versions.WordPress, f.e.versions.Every = srv.URL, srv.URL, 50*time.Millisecond
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { f.e.versions.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	f.start()
	cred := f.credential("k", "inventar", "none", nil)
	f.everywhere(cred.ID)
	id, h := f.played("web", "10.1.0.1")
	h.Lock()
	h.Keys["inventar"], h.More = []string{cred.PublicKey}, sshtest.NewShop().Answer
	h.Unlock()
	f.state(id, "key_new")
	f.trust(id)
	f.settled(id)
	if got := f.a.itemNames("sites", "?core=ok"); got != "shop.example.com" {
		t.Fatalf("not compared: %q", got)
	}
}

// TestOnline: what is fetched can be switched off, a failure is seen and
// what is known stays.
func TestOnline(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var asked []string
	status := 0
	e.internet(&asked, &status)
	e.exec(`INSERT INTO wordpress_extensions (kind, slug) VALUES ('plugin', 'akismet'), ('plugin', 'x')`)
	state := func() (o versions.Online) {
		t.Helper()
		a.must("GET", "/online", nil, &o, 200)
		return o
	}
	off := false
	a.must("PUT", "/online", versions.Choice{Images: &off, Flaws: &off}, nil, 200)
	if e.fetch(); len(asked) != 0 || state().Versions || state().VersionsAt != nil {
		t.Fatalf("switched off, but asked %v", asked)
	}
	a.must("PUT", "/online", versions.Choice{Versions: true}, nil, 200)
	if e.fetch(); len(asked) != 1 || state().VersionsAt == nil || state().PluginsAt != nil {
		t.Fatalf("asked %v, %+v", asked, state())
	}
	known := `SELECT count(*)::int FROM product_releases`
	if n := e.count(known); n != 3 {
		t.Fatalf("%d releases", n)
	}
	a.must("PUT", "/online", versions.Choice{Versions: true, Plugins: true}, nil, 200)
	e.exec(`UPDATE version_lists SET tried_at=now() - interval '25 hours'`)
	status, asked = 503, nil
	if e.fetch(); len(asked) != 2 || !state().VersionsFailed || !state().PluginsFailed || e.count(known) != 3 {
		t.Fatalf("asked %v, %+v", asked, state())
	}
	asked = nil
	if e.fetch(); len(asked) != 0 { // not again at once
		t.Fatalf("asked %v", asked)
	}
	e.exec(`UPDATE version_lists SET tried_at=now() - interval '2 hours'`)
	e.exec(`UPDATE wordpress_extensions SET tried_at=now() - interval '25 hours'`)
	status = 200
	if e.fetch(); !state().VersionsFailed || e.count(known) != 3 {
		t.Fatal("an empty answer has wiped what was known")
	}
	e.exec(`UPDATE version_lists SET tried_at=now() - interval '2 hours'`)
	e.exec(`UPDATE wordpress_extensions SET tried_at=now() - interval '25 hours'`)
	status, asked = 0, nil
	if e.fetch(); len(asked) != 3 || state().VersionsFailed || state().PluginsFailed {
		t.Fatalf("asked %v, %+v", asked, state())
	}
	v := e.member(a, "vera@example.com", "", "connect.view")
	v.must("GET", "/online", nil, nil, 200)
	v.must("PUT", "/online", versions.Choice{}, nil, 403)
	if e.count(`SELECT count(*)::int FROM audit_log WHERE action='online.save'`) != 3 {
		t.Fatal("not in the change log")
	}
}
