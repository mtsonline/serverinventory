package server_test

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/inventory"
)

type idAnswer struct{ ID int64 }

// add creates something and returns its id.
func (c *client) add(path string, body any) int64 {
	c.e.t.Helper()
	var r idAnswer
	c.must("POST", path, body, &r, 200)
	if r.ID == 0 {
		c.e.t.Fatalf("%s: no id", path)
	}
	return r.ID
}

// names lists the hosts of a query.
func (c *client) names(query string) string {
	c.e.t.Helper()
	var p inventory.Page
	c.must("GET", "/hosts"+query, nil, &p, 200)
	out := []string{}
	for _, h := range p.Hosts {
		out = append(out, h.Name)
	}
	return strings.Join(out, " ")
}

func (c *client) host(id int64) inventory.Host {
	c.e.t.Helper()
	var h inventory.Host
	c.must("GET", fmt.Sprintf("/hosts/%d", id), nil, &h, 200)
	return h
}

func host(name, address string, lists ...int64) map[string]any {
	return map[string]any{"name": name, "address": address, "lists": lists}
}

// TestHosts: adding, changing, finding, trash.
func TestHosts(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	net := a.add("/networks", map[string]string{"name": "Büro", "cidr": "10.1.0.0/16"})
	small := a.add("/networks", map[string]string{"name": "Datenbanken", "cidr": "10.1.5.9/24"}) // an address inside: its network
	list := a.add("/lists", map[string]string{"name": "Kunden"})
	web10 := a.add("/hosts", map[string]any{"name": "web10", "address": "10.1.0.10", "tags": []string{" PHP", "php", "prod"}, "lists": []int64{list}, "description": "Kundenseiten"})
	a.add("/hosts", host("web2", "WEB2.example.com."))
	db := a.add("/hosts", host("", "db.example.com"))
	a.add("/hosts", host("unbekannt", "neu.example.com"))
	six := a.add("/hosts", host("sechs", "2001:DB8::1"))

	h := a.host(web10)
	if h.IP != "10.1.0.10" || h.Network == nil || h.Network.ID != net || !slices.Equal(h.Tags, []string{"php", "prod"}) || len(h.Lists) != 1 || !h.CanEdit || h.Responsible {
		t.Fatalf("host: %+v", h)
	}
	if h := a.host(db); h.Name != "db.example.com" || h.IP != "10.1.5.5" || h.Network == nil || h.Network.ID != small || h.Network.CIDR != "10.1.5.0/24" {
		t.Fatalf("smallest network: %+v", h)
	}
	if h := a.host(six); h.Address != "2001:db8::1" || h.Network != nil {
		t.Fatalf("IPv6: %+v", h)
	}
	for q, want := range map[string]string{
		"":                                "db.example.com sechs unbekannt web2 web10", // numbers by size
		"?sort=-name":                     "web10 web2 unbekannt sechs db.example.com",
		"?sort=address":                   "web10 web2 db.example.com sechs unbekannt",
		"?q=KUNDEN":                       "web10",
		"?q=web+10.1":                     "web2 web10",
		"?q=%25":                          "", // no wildcard
		"?tag=PHP":                        "web10",
		"?list=none&q=web":                "web2",
		"?network=none":                   "sechs unbekannt",
		"?limit=25&page=2":                "",
		"?contact=none&q=sech":            "sechs",
		fmt.Sprintf("?network=%d", net):   "db.example.com web2 web10",
		fmt.Sprintf("?network=%d", small): "db.example.com",
		fmt.Sprintf("?list=%d", list):     "web10",
	} {
		if got := a.names(q); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
	for _, bad := range []string{"?limit=7", "?sort=ip,drop", "?list=x", "?network=-3"} {
		a.must("GET", "/hosts"+bad, nil, nil, 400)
	}
	for _, bad := range []string{"", "a b", "10.1.0.300", "http://x.example.com", "-x", "x..y", "0.0.0.0", "fe80::1%eth0", "ünicode.example.com", strings.Repeat("a", 64)} {
		a.must("POST", "/hosts", host("x", bad), nil, 400)
	}
	for _, bad := range []map[string]string{{"name": "x", "cidr": "10.1.0.0"}, {"name": "x", "cidr": "0.0.0.0/0"}, {"name": " ", "cidr": "10.0.0.0/8"}} {
		a.must("POST", "/networks", bad, nil, 400)
	}
	a.must("POST", "/networks", map[string]string{"name": "nochmal", "cidr": "10.1.0.0/16"}, nil, 409)
	a.must("POST", "/lists", map[string]string{"name": "KUNDEN"}, nil, 409)
	a.must("POST", "/hosts", host("doppelt", "Web2.Example.com"), nil, 409)

	// the name answers with another address, then not at all: the last one stays
	testNames["umzug.example.com"] = "10.1.0.77"
	defer delete(testNames, "umzug.example.com")
	um := a.add("/hosts", host("umzug", "umzug.example.com"))
	testNames["umzug.example.com"] = "192.168.7.8"
	e.exec(`UPDATE hosts SET ip_at=now() - interval '2 hours' WHERE name='umzug'`)
	if n, err := e.inv.ResolveDue(t.Context()); n != 1 || err != nil {
		t.Fatalf("resolved %d %v", n, err)
	}
	if h := a.host(um); h.IP != "192.168.7.8" {
		t.Fatalf("moved: %+v", h)
	}
	delete(testNames, "umzug.example.com")
	a.must("PUT", fmt.Sprintf("/hosts/%d", um), host("umzug2", "umzug.example.com"), nil, 200)
	if h := a.host(um); h.IP != "192.168.7.8" || h.Name != "umzug2" {
		t.Fatalf("not resolvable: %+v", h)
	}
	a.must("PUT", fmt.Sprintf("/hosts/%d", um), host("umzug2", "nirgends.example.com"), nil, 200)
	if h := a.host(um); h.IP != "" {
		t.Fatalf("another name keeps the old address: %+v", h)
	}

	// several at once: all or none
	a.must("POST", "/hosts/change", map[string]any{"ids": []int64{web10, db, 999999}, "add_tags": []string{"neu"}}, nil, 404)
	if a.names("?tag=neu") != "" {
		t.Fatal("part of a change was saved")
	}
	a.must("POST", "/hosts/change", map[string]any{"ids": []int64{web10, db}, "add_tags": []string{"neu"}, "remove_tags": []string{"php"}, "add_lists": []int64{list}}, nil, 200)
	if got := a.names(fmt.Sprintf("?tag=neu&list=%d", list)); got != "db.example.com web10" || a.names("?tag=php") != "" {
		t.Fatalf("change: %q", got)
	}
	var tags []inventory.TagCount
	a.must("GET", "/tags", nil, &tags, 200)
	if fmt.Sprint(tags) != "[{neu 2} {prod 1}]" {
		t.Fatalf("tags: %v", tags)
	}

	// trash: gone from the lists, comes back complete, is emptied after the period
	one := map[string]any{"ids": []int64{web10}, "trash": true}
	a.must("POST", "/hosts/change", one, nil, 200)
	a.must("POST", "/hosts/change", one, nil, 409)
	if a.names("?q=web10") != "" || a.names("?trash=true") != "web10" {
		t.Fatal("trash")
	}
	a.must("PUT", fmt.Sprintf("/hosts/%d", web10), host("web10", "10.1.0.10"), nil, 409)
	again := a.add("/hosts", host("ersatz", "10.1.0.10"))
	a.must("POST", "/hosts/change", map[string]any{"ids": []int64{web10}, "restore": true}, nil, 409) // its address is taken
	a.must("POST", "/hosts/change", map[string]any{"ids": []int64{again}, "trash": true}, nil, 200)
	a.must("POST", "/hosts/change", map[string]any{"ids": []int64{web10}, "restore": true}, nil, 200)
	if h := a.host(web10); h.Deleted != nil || len(h.Lists) != 1 || !slices.Equal(h.Tags, []string{"neu", "prod"}) {
		t.Fatalf("restored: %+v", h)
	}
	if err := e.inv.PurgeTrash(t.Context()); err != nil || e.count(`SELECT count(*) FROM hosts WHERE deleted_at IS NOT NULL`) != 1 {
		t.Fatalf("purged too early: %v", err)
	}
	e.exec(`UPDATE hosts SET deleted_at=now() - interval '91 days' WHERE id=$1`, again)
	if err := e.inv.PurgeTrash(t.Context()); err != nil || e.count(`SELECT count(*) FROM hosts WHERE deleted_at IS NOT NULL`) != 0 {
		t.Fatalf("not purged: %v", err)
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action='host.purge' AND entity_id=$1 AND before->>'name'='ersatz'`, again); n != 1 {
		t.Fatal("purge not in the change log")
	}
}

// TestImport: many hosts as text; one mistake and nothing is saved.
func TestImport(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	list := a.add("/lists", map[string]string{"name": "Neu"})
	a.add("/hosts", host("da", "10.0.0.1"))
	text := "\ufeff# Kommentar\r\n10.0.0.1; anders\r\n\r\n10.0.0.2; web; php, prod\nweb1.example.com\n"
	var res []inventory.Imported
	in := map[string]any{"text": text, "tags": []string{"import"}, "lists": []int64{list}, "dry_run": true}
	a.must("POST", "/hosts/import", in, &res, 200)
	if len(res) != 3 || res[0].Status != "exists" || res[1].Status != "new" || res[1].Line != 4 || res[2].Name != "web1.example.com" || a.names("") != "da" {
		t.Fatalf("preview: %+v", res)
	}
	in["dry_run"] = false
	in["text"] = text + "10.0.0.2\nkaputt !; x\n10.0.0.9;a;b;c"
	a.must("POST", "/hosts/import", in, &res, 200)
	if len(res) != 6 || res[3].Error != "err.import_twice" || res[4].Error != "err.host_address" || res[4].Address != "kaputt !" || res[5].Error != "err.import_line" || a.names("") != "da" {
		t.Fatalf("faulty: %+v", res)
	}
	in["text"] = text
	a.must("POST", "/hosts/import", in, &res, 200)
	if got := a.names(fmt.Sprintf("?tag=import&list=%d", list)); got != "web web1.example.com" {
		t.Fatalf("imported: %q", got)
	}
	if n, err := e.inv.ResolveDue(t.Context()); n != 1 || err != nil {
		t.Fatalf("resolve %d %v", n, err)
	}
	if got := a.names("?q=10.1.0.11"); got != "web1.example.com" {
		t.Fatalf("resolved: %q", got)
	}
	a.must("POST", "/hosts/import", map[string]any{"text": "# nichts"}, nil, 400)
}

// member gives a new account a role, everywhere (path "") or for one object.
func (e *env) member(a *client, email, path string, perms ...string) *client {
	e.t.Helper()
	c := e.client()
	c.login(email)
	uid := int64(e.count(`SELECT id FROM users WHERE email=$1`, email))
	role := a.add("/roles", map[string]any{"name": email + path, "perms": perms})
	if path == "" {
		a.must("PUT", fmt.Sprintf("/users/%d", uid), map[string]any{"name": email, "roles": []int64{role}}, nil, 200)
	} else {
		a.must("PUT", path+"/access", []map[string]any{{"role_id": role, "user_id": uid}}, nil, 200)
	}
	return c
}

// allHosts lets an account see all hosts, without anything else.
func (e *env) allHosts(a *client, email string) {
	e.t.Helper()
	role := a.add("/roles", map[string]any{"name": "all hosts " + email, "perms": []string{"inventory.view"}})
	a.must("PUT", fmt.Sprintf("/users/%d", e.count(`SELECT id::int FROM users WHERE email=$1`, email)), map[string]any{"name": email, "roles": []int64{role}}, nil, 200)
}

// TestScopes: a role for one network, list or host shows and changes only
// what belongs to it; the rest looks as if it did not exist.
func TestScopes(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	net := a.add("/networks", map[string]string{"name": "Büro", "cidr": "10.1.0.0/16"})
	sub := a.add("/networks", map[string]string{"name": "Teil", "cidr": "10.1.5.0/24"})
	a.add("/networks", map[string]string{"name": "Alles", "cidr": "10.0.0.0/8"})
	list, other := a.add("/lists", map[string]string{"name": "Kunden"}), a.add("/lists", map[string]string{"name": "Geheim"})
	in := a.add("/hosts", host("drin", "10.1.5.5"))
	out := a.add("/hosts", host("draussen", "10.2.0.1", list, other))
	view, edit, comment := inventory.PermView, inventory.PermEdit, inventory.PermComment

	nobody := e.client()
	nobody.login("nobody@example.com")
	for _, p := range []string{"/hosts", "/lists", "/networks", "/tags", "/contacts", fmt.Sprintf("/hosts/%d", in), "/hosts/export.csv", fmt.Sprintf("/hosts/%d/comments", in)} {
		nobody.must("GET", p, nil, nil, 403)
		e.client().must("GET", p, nil, nil, 401)
	}

	n := e.member(a, "netz@example.com", fmt.Sprintf("/networks/%d", net), view, edit, comment)
	l := e.member(a, "liste@example.com", fmt.Sprintf("/lists/%d", list), view)
	h := e.member(a, "host@example.com", fmt.Sprintf("/hosts/%d", in), view, comment)
	var me struct{ Perms, Scoped []string }
	n.must("GET", "/me", nil, &me, 200)
	if len(me.Perms) != 0 || !slices.Equal(me.Scoped, []string{comment, edit, view}) {
		t.Fatalf("me: %+v", me)
	}
	var areas []inventory.Area
	for _, x := range []struct {
		c                      *client
		hosts, networks, lists string
	}{{n, "drin", "Büro Teil", ""}, {l, "draussen", "", "Kunden"}, {h, "drin", "", ""}, {a, "draussen drin", "Alles Büro Teil", "Geheim Kunden"}} {
		if got := x.c.names(""); got != x.hosts {
			t.Errorf("hosts %q, want %q", got, x.hosts)
		}
		for kind, want := range map[string]string{"networks": x.networks, "lists": x.lists} {
			x.c.must("GET", "/"+kind, nil, &areas, 200)
			got := []string{}
			for _, y := range areas {
				got = append(got, y.Name)
			}
			if strings.Join(got, " ") != want {
				t.Errorf("%s %q, want %q", kind, got, want)
			}
		}
	}
	// names of hidden lists and networks do not leak through a host or a filter
	if x := l.host(out); len(x.Lists) != 1 || x.Lists[0].Name != "Kunden" || x.Network != nil || x.CanEdit || x.CanComment {
		t.Errorf("leak: %+v", x)
	}
	if got := l.names(fmt.Sprintf("?list=%d", other)); got != "" {
		t.Errorf("filter by a hidden list: %q", got)
	}
	if got := l.names(fmt.Sprintf("?network=%d", net)); got != "" {
		t.Errorf("filter by a hidden network: %q", got)
	}
	n.must("GET", fmt.Sprintf("/hosts/%d", out), nil, nil, 404)
	n.must("PUT", fmt.Sprintf("/hosts/%d", out), host("x", "10.2.0.1"), nil, 404)
	n.must("GET", fmt.Sprintf("/lists/%d", list), nil, nil, 404)
	l.must("PUT", fmt.Sprintf("/hosts/%d", out), host("x", "10.2.0.1"), nil, 403)
	l.must("GET", "/hosts?trash=true", nil, nil, 200)

	// changes only inside the own part, and nothing may leave or enter it
	hp := fmt.Sprintf("/hosts/%d", in)
	n.must("PUT", hp, host("drin2", "10.1.5.5"), nil, 200)
	n.must("PUT", hp, host("drin2", "10.2.5.5"), nil, 403)
	n.must("PUT", hp, host("drin2", "10.1.5.5", list), nil, 403) // the list gives others access
	n.add("/hosts", host("neu", "10.1.9.9"))
	n.must("POST", "/hosts", host("fremd", "10.3.0.1"), nil, 403)
	n.must("POST", "/hosts/import", map[string]any{"text": "10.1.9.10\n10.3.0.2"}, nil, 403)
	if got := a.names("?q=10.3"); got != "" {
		t.Errorf("added outside: %q", got)
	}
	n.must("POST", "/networks", map[string]string{"name": "Mehr", "cidr": "10.0.0.0/9"}, nil, 403)
	n.must("PUT", fmt.Sprintf("/networks/%d", net), map[string]string{"name": "Büro", "cidr": "10.0.0.0/9"}, nil, 403)
	n.must("PUT", fmt.Sprintf("/networks/%d", sub), map[string]string{"name": "Teil 2", "cidr": "10.1.5.0/24"}, nil, 200)
	n.must("DELETE", fmt.Sprintf("/networks/%d", sub), nil, nil, 403)
	n.must("GET", hp+"/access", nil, nil, 403)
	n.must("PUT", hp+"/access", []any{}, nil, 403)

	// a role for one area never brings rights of the whole app
	uid := e.count(`SELECT id FROM users WHERE email='nobody@example.com'`)
	big := a.add("/roles", map[string]any{"name": "Zu viel", "perms": []string{"core.admin", view}})
	useless := a.add("/roles", map[string]any{"name": "Nutzlos", "perms": []string{"core.audit.read"}})
	a.must("PUT", hp+"/access", []map[string]any{{"role_id": useless, "user_id": uid}}, nil, 400)
	a.must("PUT", hp+"/access", []map[string]any{{"role_id": big, "user_id": uid}}, nil, 200)
	nobody.must("GET", "/users", nil, nil, 403)
	if got := nobody.names(""); got != "drin2" {
		t.Errorf("limited role: %q", got)
	}
	a.must("PUT", fmt.Sprintf("/users/%d", e.count(`SELECT id FROM users WHERE email='admin@example.com'`)), map[string]any{"name": "Admin"}, nil, 409) // still the last administrator
	// saving the account keeps the limited role, and it is not shown as one for everything
	var users []struct {
		ID    int64
		Roles []int64
	}
	a.must("GET", "/users", nil, &users, 200)
	for _, u := range users {
		if u.ID == int64(uid) && len(u.Roles) != 0 {
			t.Errorf("limited role among the general ones: %v", u.Roles)
		}
	}
	a.must("PUT", fmt.Sprintf("/users/%d", uid), map[string]any{"name": "N"}, nil, 200)
	if got := nobody.names(""); got != "drin2" {
		t.Errorf("limited role lost: %q", got)
	}
	a.must("PUT", hp+"/access", []any{}, nil, 200)
	nobody.must("GET", "/hosts", nil, nil, 403)
	h.must("GET", "/hosts", nil, nil, 403) // replaced as well
}

// TestComments: they stay until a person changes or deletes them, and
// earlier versions stay readable.
func TestComments(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	id := a.add("/hosts", host("web", "10.1.0.1"))
	hid := a.add("/hosts", host("anderer", "10.1.0.2"))
	path := fmt.Sprintf("/hosts/%d", id)
	b := e.member(a, "bea@example.com", path, inventory.PermView, inventory.PermComment)
	v := e.member(a, "vera@example.com", "", inventory.PermView)
	c1 := b.add(path+"/comments", map[string]string{"body": " Läuft bis März\r\nbei <b>Firma</b> "})
	c2 := a.add(path+"/comments", map[string]string{"field": "address", "body": "Zweite Adresse 10.9.9.9"})
	c3 := a.add(path+"/comments", map[string]string{"field": "system.serial", "body": "x"})
	a.must("DELETE", fmt.Sprintf("/comments/%d", c3), nil, nil, 200)
	for _, bad := range []map[string]string{{"body": " "}, {"field": "../x", "body": "x"}, {"field": "system.", "body": "x"}, {"body": strings.Repeat("x", 10001)}} {
		b.must("POST", path+"/comments", bad, nil, 400)
	}
	v.must("POST", path+"/comments", map[string]string{"body": "x"}, nil, 403)
	b.must("POST", fmt.Sprintf("/hosts/%d/comments", hid), map[string]string{"body": "x"}, nil, 404)
	cp, ap := fmt.Sprintf("/comments/%d", c1), fmt.Sprintf("/comments/%d", c2)
	b.must("PUT", ap, map[string]string{"body": "x"}, nil, 403) // of someone else
	b.must("DELETE", ap, nil, nil, 403)
	b.must("PUT", cp, map[string]string{"body": "Läuft bis April"}, nil, 200)
	b.must("PUT", cp, map[string]string{"body": "Läuft bis April"}, nil, 200) // nothing new: no version
	a.must("PUT", cp, map[string]string{"body": "Läuft bis Mai"}, nil, 200)
	var l []inventory.Comment
	v.must("GET", path+"/comments", nil, &l, 200)
	if len(l) != 2 || l[0].Body != "Läuft bis Mai" || l[0].Author != "bea@example.com" || l[0].EditedBy != "Admin" || l[0].Versions != 2 || l[0].CanEdit || l[1].Field != "address" {
		t.Fatalf("comments: %+v", l)
	}
	var old []inventory.Version
	v.must("GET", cp+"/versions", nil, &old, 200)
	if len(old) != 2 || old[0].Body != "Läuft bis April" || old[1].Body != "Läuft bis März\nbei <b>Firma</b>" || old[1].Author != "bea@example.com" {
		t.Fatalf("versions: %+v", old)
	}
	e.client().must("GET", cp+"/versions", nil, nil, 401)
	// changing the host leaves its comments alone; the trash too
	a.must("PUT", path, host("web neu", "10.1.0.3"), nil, 200)
	a.must("POST", "/hosts/change", map[string]any{"ids": []int64{id}, "trash": true}, nil, 200)
	v.must("GET", path+"/comments", nil, nil, 404)
	a.must("POST", "/hosts/change", map[string]any{"ids": []int64{id}, "restore": true}, nil, 200)
	if h := v.host(id); h.Comments != 2 {
		t.Fatalf("comments lost: %+v", h)
	}
	// the own data has them; after deleting the account the text stays without a name
	var mine struct{ Comments []map[string]any }
	b.must("GET", "/me/export", nil, &mine, 200)
	if len(mine.Comments) != 1 {
		t.Fatalf("export: %+v", mine)
	}
	b.must("DELETE", "/me", map[string]string{"confirm": "bea@example.com"}, nil, 200)
	v.must("GET", path+"/comments", nil, &l, 200)
	if len(l) != 2 || l[0].Author != "" {
		t.Fatalf("after deleting the account: %+v", l)
	}
	a.must("DELETE", cp, nil, nil, 200)
	a.must("DELETE", cp, nil, nil, 404)
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action='comment.delete' AND before->>'body'='Läuft bis Mai'`); n != 1 {
		t.Fatal("the deleted text is not in the change log")
	}
}

// TestResponsible: the most precise entry counts, and contact details need
// their own permission.
func TestResponsible(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	big := a.add("/networks", map[string]string{"name": "Gross", "cidr": "10.0.0.0/8"})
	small := a.add("/networks", map[string]string{"name": "Klein", "cidr": "10.1.0.0/16"})
	list := a.add("/lists", map[string]string{"name": "Kunden"})
	id := a.add("/hosts", host("web", "10.1.0.1", list))
	free := a.add("/hosts", host("frei", "192.168.0.1"))
	contact := func(name string) int64 {
		return a.add("/contacts", map[string]string{"kind": "person", "name": name, "email": strings.ToLower(name) + "@example.com"})
	}
	anna, bert, cora := contact("Anna"), contact("Bert"), contact("Cora")
	set := func(kind string, id int64, want int, entries ...any) {
		t.Helper()
		l := []map[string]any{}
		for i := 0; i < len(entries); i += 2 {
			l = append(l, map[string]any{"duty": entries[i], "contact_id": entries[i+1]})
		}
		a.must("PUT", fmt.Sprintf("/%s/%d/duties", kind, id), l, nil, want)
	}
	is := func(c *client, want string) {
		t.Helper()
		var l []inventory.Duty
		c.must("GET", fmt.Sprintf("/hosts/%d/responsible", id), nil, &l, 200)
		got := []string{}
		for _, d := range l {
			n := "?"
			if d.Contact != nil {
				n = d.Contact.Name
			}
			src := ""
			if d.Source != nil {
				src = ":" + d.Source.Name
			}
			got = append(got, d.Duty+"="+n+"@"+d.From+src)
		}
		if s := strings.Join(got, " "); s != want {
			t.Fatalf("responsible: %q, want %q", s, want)
		}
	}
	is(a, "")
	set("networks", big, 200, "technical", anna, "privacy", anna)
	is(a, "privacy=Anna@network:Gross technical=Anna@network:Gross")
	set("networks", small, 200, "technical", bert)
	is(a, "privacy=Anna@network:Gross technical=Bert@network:Klein")
	set("lists", list, 200, "technical", cora, "technical", bert)
	is(a, "privacy=Anna@network:Gross technical=Bert@list:Kunden technical=Cora@list:Kunden")
	set("hosts", id, 200, "technical", anna)
	is(a, "privacy=Anna@network:Gross technical=Anna@host")
	set("hosts", id, 400, "boss", anna)
	set("hosts", id, 400, "technical", 9999)
	is(a, "privacy=Anna@network:Gross technical=Anna@host")
	if got := a.names("?contact=none"); got != "frei" {
		t.Fatalf("nobody responsible: %q", got)
	}
	if got := a.names(fmt.Sprintf("?contact=%d", anna)); got != "web" {
		t.Fatalf("by contact: %q", got)
	}
	// without the permission: that somebody is entered, not who
	v := e.member(a, "vera@example.com", "", inventory.PermView)
	is(v, "privacy=?@network:Gross technical=?@host")
	v.must("GET", "/contacts", nil, nil, 403)
	v.must("GET", fmt.Sprintf("/hosts/%d/duties", id), nil, nil, 403)
	if got := v.names(fmt.Sprintf("?contact=%d", anna)); got != "" {
		t.Fatalf("contact found by filter: %q", got)
	}
	csv := func(c *client) string {
		res, err := c.hc.Get(e.srv.URL + "/api/v1/hosts/export.csv?sep=semicolon")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	e.exec(`UPDATE hosts SET name='=1+1' WHERE id=$1`, free)
	if s := csv(a); !strings.Contains(s, "Anna anna@example.com") || !strings.Contains(s, "'=1+1;") {
		t.Fatalf("csv: %s", s)
	}
	if s := csv(v); strings.Contains(s, "Anna") || !strings.Contains(s, "web;10.1.0.1") {
		t.Fatalf("csv shows contacts: %s", s)
	}
	// a contact in use is not lost by accident
	cp := fmt.Sprintf("/contacts/%d", anna)
	a.must("DELETE", cp, nil, nil, 409)
	a.must("DELETE", cp+"?replace="+fmt.Sprint(anna), nil, nil, 400)
	a.must("DELETE", cp+"?replace=9999", nil, nil, 400)
	a.must("DELETE", cp+"?replace="+fmt.Sprint(cora), nil, nil, 200)
	is(a, "privacy=Cora@network:Gross technical=Cora@host")
	a.must("DELETE", fmt.Sprintf("/contacts/%d?replace=none", cora), nil, nil, 200)
	is(a, "technical=Bert@list:Kunden")
	a.must("DELETE", fmt.Sprintf("/lists/%d", list), nil, nil, 200)
	is(a, "technical=Bert@network:Klein")
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action='host_list.delete' AND before->'duties'->0->>'duty'='technical' AND before->'members'->>0=$1::text`, fmt.Sprint(id)); n != 1 {
		t.Fatal("the deleted list is not complete in the change log")
	}
	v.must("POST", "/contacts", map[string]string{"kind": "person", "name": "x"}, nil, 403)
}
