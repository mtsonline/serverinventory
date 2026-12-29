package server_test

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/privacy"
)

// says is an entry for all fields named in it.
func says(more map[string]any) map[string]any {
	e := map[string]any{"personal": "", "data": []string{}, "data_other": "", "purpose": "", "legal": []string{}, "retention": "", "processing": "", "processors": []any{}, "note": "",
		"subjects": []string{}, "subjects_other": "", "disclosure": "", "recipients": []string{}, "transfer": "", "transfers": []any{}, "measures": []string{}, "measures_other": ""}
	part := map[string]string{"data_other": "data", "processors": "processing", "subjects_other": "subjects", "disclosure": "recipients", "transfers": "transfer", "measures_other": "measures"}
	fields := []string{}
	for k, v := range more {
		e[k] = v
		if whole := part[k]; whole != "" {
			k = whole
		}
		if !slices.Contains(fields, k) {
			fields = append(fields, k)
		}
	}
	return map[string]any{"fields": fields, "entry": e}
}

func (c *client) says(kind string, more map[string]any, want int, ids ...int64) {
	c.e.t.Helper()
	b := says(more)
	b["ids"] = ids
	c.must("POST", "/privacy/"+kind, b, nil, want)
}

// overview names what a query finds as "name@host:missing+missing".
func (c *client) overview(query string) string {
	c.e.t.Helper()
	var p privacy.Page
	c.must("GET", "/privacy"+query, nil, &p, 200)
	out := []string{}
	for _, x := range p.Items {
		name := x.Name
		if x.Host != nil {
			name += "@" + x.Host.Name
		}
		out = append(out, name+":"+strings.Join(x.Missing, "+"))
	}
	if p.Total != len(p.Items) {
		c.e.t.Fatalf("%d of %d", len(p.Items), p.Total)
	}
	return strings.Join(out, " ")
}

func (c *client) thing(kind string, id int64) privacy.Detail {
	c.e.t.Helper()
	var d privacy.Detail
	c.must("GET", fmt.Sprintf("/privacy/%s/%d", kind, id), nil, &d, 200)
	return d
}

type protected struct {
	*env
	a                             *client
	wide, small, list, other      int64
	web, db, box, shop, blog, app int64
}

// protect sets up two servers with websites, one of them in a container.
func protect(t *testing.T) *protected {
	e := newEnv(t)
	f := &protected{env: e, a: e.admin()}
	a := f.a
	f.wide = a.add("/networks", map[string]string{"name": "Firma", "cidr": "10.0.0.0/8"})
	f.small = a.add("/networks", map[string]string{"name": "Büro", "cidr": "10.1.0.0/16"})
	f.list, f.other = a.add("/lists", map[string]string{"name": "Kunden"}), a.add("/lists", map[string]string{"name": "Intern"})
	f.web, f.db = a.add("/hosts", host("web", "10.1.0.1", f.list, f.other)), a.add("/hosts", host("db", "10.2.0.1"))
	id := func(q string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := e.pool.QueryRow(t.Context(), q+` RETURNING id`, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	f.box = id(`INSERT INTO containers (host_id, engine, name, number, state) VALUES ($1, 'docker', 'kiste', 'x', 'running')`, f.web)
	f.shop = id(`INSERT INTO sites (host_id, server, name, kind, version, directory, container_id) VALUES ($1, 'nginx', 'shop.example.com', 'wordpress', '6.8.1', '/geheimer/pfad', $2)`, f.web, f.box)
	f.blog = id(`INSERT INTO sites (host_id, server, name, kind) VALUES ($1, 'nginx', 'blog.example.com', 'html')`, f.web)
	id(`INSERT INTO sites (host_id, server, name, kind, gone_at) VALUES ($1, 'nginx', 'alt.example.com', 'html', now())`, f.web)
	f.app = id(`INSERT INTO apps (host_id, name, version) VALUES ($1, 'MariaDB', '11.4')`, f.db)
	return f
}

// TestPrivacyApplies: per field the most precise place that says something, and what is missing.
func TestPrivacyApplies(t *testing.T) {
	f := protect(t)
	a := f.a
	if got := a.overview(""); got != "blog.example.com@web:responsible+personal shop.example.com@web:responsible+personal" {
		t.Fatalf("nothing entered: %s", got)
	}
	// the network says the purpose, the smaller one something else, the container that there is personal data
	a.says("networks", map[string]any{"purpose": "Betrieb", "retention": "10 Jahre"}, 200, f.wide)
	a.says("networks", map[string]any{"purpose": "Verkauf"}, 200, f.small)
	a.says("containers", map[string]any{"personal": "yes"}, 200, f.box)
	d := a.thing("sites", f.shop)
	x := d.Thing
	if x.Applies.Purpose != "Verkauf" || x.From["purpose"].Name != "Büro" || x.Applies.Retention != "10 Jahre" || x.From["retention"] != (privacy.Place{Kind: "networks", ID: f.wide, Name: "Firma"}) || x.From["personal"].Kind != "containers" || !d.Own.Empty() || d.Reviewed != nil || x.Reviewed == nil {
		t.Fatalf("%+v %+v", d, x)
	}
	if got := strings.Join(x.Missing, " "); got != "responsible data legal processing" {
		t.Errorf("missing: %s", got)
	}
	if got := a.thing("sites", f.blog).Thing.Missing; strings.Join(got, " ") != "responsible personal" { // not in the container
		t.Errorf("the other website: %v", got)
	}
	// two lists that disagree: none applies, also not the network behind them
	a.says("lists", map[string]any{"purpose": "Werbung", "legal": []string{"f", "a"}}, 200, f.list)
	a.says("lists", map[string]any{"purpose": "Personal", "legal": []string{"a", "f"}}, 200, f.other)
	x = a.thing("sites", f.shop).Thing
	if strings.Join(x.Conflicts, " ") != "purpose" || x.Applies.Purpose != "" || strings.Join(x.Applies.Legal, "") != "af" || strings.Join(x.Missing, " ") != "responsible data purpose processing" {
		t.Errorf("two lists: %+v", x)
	}
	// what the website itself says comes first
	contact := a.add("/contacts", map[string]any{"kind": "person", "name": "Erika Muster", "email": "erika@example.com"})
	a.must("PUT", fmt.Sprintf("/lists/%d/duties", f.list), []map[string]any{{"duty": "privacy", "contact_id": contact}}, nil, 200)
	a.says("sites", map[string]any{"purpose": "Shop", "data": []string{"health", "contact"}, "data_other": "Schuhgröße", "processing": "some", "processors": []map[string]string{{"name": "Hoster GmbH", "service": "Betrieb", "contract": "unknown"}}}, 200, f.shop)
	x = a.thing("sites", f.shop).Thing
	if strings.Join(x.Missing, " ") != "contract" || len(x.Conflicts) != 0 || !x.Special || strings.Join(x.Applies.Data, " ") != "contact health" || len(x.Responsible) != 1 || x.Responsible[0].Name != "Erika Muster" || x.Responsible[0].From.Name != "Kunden" {
		t.Errorf("own entry: %+v", x)
	}
	// "no" needs nothing else but somebody responsible
	a.says("sites", map[string]any{"personal": "no"}, 200, f.blog)
	if got := a.overview(""); got != "blog.example.com@web: shop.example.com@web:contract" {
		t.Errorf("overview: %s", got)
	}
	for q, want := range map[string]string{
		"?missing=any": "shop.example.com@web:contract", "?missing=contract": "shop.example.com@web:contract", "?missing=none": "blog.example.com@web:", "?missing=purpose": "", "?personal=no": "blog.example.com@web:", "?personal=unknown": "",
		"?data=special": "shop.example.com@web:contract", "?data=contact": "shop.example.com@web:contract", "?data=staff": "", "?legal=a&personal=yes": "shop.example.com@web:contract", "?q=hoster+SHOP": "shop.example.com@web:contract", "?q=wordpress": "", "?q=erika&sort=-name": "shop.example.com@web:contract blog.example.com@web:",
		"?review=old": "", "?kind=apps": "MariaDB@db:responsible+personal", "?kind=containers": "kiste@web:data+purpose+processing", "?kind=hosts&sort=host": "db:responsible+personal web:personal", "?kind=hosts&contact=none": "db:responsible+personal",
		fmt.Sprintf("?contact=%d&missing=none", contact): "blog.example.com@web:", fmt.Sprintf("?kind=hosts&network=%d", f.small): "web:personal", fmt.Sprintf("?kind=hosts&list=%d", f.list): "web:personal", fmt.Sprintf("?kind=apps&host=%d", f.web): "", fmt.Sprintf("?kind=hosts&host=%d", f.db): "db:responsible+personal",
		"?sort=missing": "blog.example.com@web: shop.example.com@web:contract", "?sort=-reviewed": "blog.example.com@web: shop.example.com@web:contract",
	} {
		if got := a.overview(q); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
	f.exec(`UPDATE privacy SET reviewed_at = now() - interval '2 years' WHERE site_id=$1`, f.shop)
	if got := a.overview("?review=old"); got != "shop.example.com@web:contract" {
		t.Errorf("not reviewed for long: %s", got)
	}
	a.must("POST", "/privacy/sites", map[string]any{"ids": []int64{f.shop}, "fields": []string{}, "entry": map[string]any{}}, nil, 200)
	if d := a.thing("sites", f.shop); a.overview("?review=old") != "" || d.Own.Purpose != "Shop" || d.By == "" {
		t.Errorf("reviewed: %+v", d)
	}
	var s inventory.Shares
	for by, want := range map[string]string{"missing": "contract:1 none:1", "personal": "no:1 yes:1", "data": "contact:1 health:1", "legal": "a:2 f:2", "network": "Büro:2 Firma:2", "list": "Intern:2 Kunden:2"} {
		a.must("GET", "/privacy/counts?by="+by, nil, &s, 200)
		got := []string{}
		for _, x := range s.Items {
			name := x.Label
			if name == "" {
				name = x.Value
			}
			got = append(got, fmt.Sprintf("%s:%d", name, x.Count))
		}
		if slices.Sort(got); strings.Join(got, " ") != want || s.Total != 2 {
			t.Errorf("by %s: %v of %d", by, got, s.Total)
		}
	}
	for _, q := range []string{"?kind=lists", "?missing=x", "?personal=x", "?data=x", "?legal=x", "?review=x", "?sort=x", "?limit=2000", "?host=x", "/counts?by=x", "?q=" + strings.Repeat("x", 201)} {
		a.must("GET", "/privacy"+q, nil, nil, 400)
	}
	a.must("GET", "/privacy/sites/99999", nil, nil, 404)
	a.must("GET", "/privacy/users/1", nil, nil, 404)
	// taken away again: the wider place counts once more, and nothing is left behind
	a.says("sites", map[string]any{"purpose": "", "data": []string{}, "processing": ""}, 200, f.shop)
	if d := a.thing("sites", f.shop); !d.Own.Empty() || f.count(`SELECT count(*) FROM privacy WHERE site_id=$1`, f.shop) != 0 || strings.Join(d.Thing.Conflicts, "") != "purpose" {
		t.Errorf("taken away: %+v", d)
	}
}

// TestPrivacyRights: the overview needs no right for the inventory and shows no technical details.
func TestPrivacyRights(t *testing.T) {
	f := protect(t)
	a := f.a
	contact := a.add("/contacts", map[string]any{"kind": "person", "name": "Erika Muster", "email": "erika@example.com"})
	a.must("PUT", fmt.Sprintf("/lists/%d/duties", f.list), []map[string]any{{"duty": "privacy", "contact_id": contact}}, nil, 200)
	a.says("lists", map[string]any{"purpose": "Betrieb"}, 200, f.list)

	see := f.member(a, "dsb@example.com", "", "privacy.view")
	if got := see.overview("?kind=hosts"); got != "db:responsible+personal web:personal" {
		t.Errorf("everything: %s", got)
	}
	x := see.thing("sites", f.shop).Thing
	if x.Responsible[0].Name != "" || x.Responsible[0].Email != "" || x.CanEdit {
		t.Errorf("names need their own right: %+v", x.Responsible)
	}
	var raw map[string]any
	see.must("GET", "/privacy", nil, &raw, 200)
	text := fmt.Sprint(raw)
	for _, secret := range []string{"6.8.1", "geheimer", "10.1.0.1", "10.1.0.0", "Erika", "erika@"} {
		if strings.Contains(text, secret) {
			t.Errorf("%s is in the overview", secret)
		}
	}
	see.must("GET", "/hosts", nil, nil, 403)
	see.must("GET", fmt.Sprintf("/sites/%d", f.shop), nil, nil, 403)
	see.says("sites", map[string]any{"purpose": "x"}, 403, f.shop)

	// only for one network: the rest does not exist, not even the name of the list
	one := f.member(a, "eine@example.com", fmt.Sprintf("/networks/%d", f.small), "privacy.view", "privacy.edit", "inventory.contacts.read")
	if got := one.overview("?kind=hosts"); got != "web:personal" {
		t.Errorf("one network: %s", got)
	}
	d := one.thing("sites", f.shop)
	if x := d.Thing; x.Applies.Purpose != "Betrieb" || x.From["purpose"].Name != "" || len(x.Lists) != 0 || strings.Join(x.Networks, " ") != "Büro" || x.Responsible[0].Name != "Erika Muster" || !x.CanEdit || !d.CanEdit {
		t.Errorf("one network: %+v", x)
	}
	one.must("GET", fmt.Sprintf("/privacy/apps/%d", f.app), nil, nil, 404)
	one.must("GET", fmt.Sprintf("/privacy/lists/%d", f.list), nil, nil, 404)
	one.says("lists", map[string]any{"purpose": "x"}, 404, f.list)
	one.says("sites", map[string]any{"purpose": "Shop"}, 200, f.shop)
	one.says("networks", map[string]any{"purpose": "Büro"}, 200, f.small)
	one.says("networks", map[string]any{"purpose": "x"}, 404, f.wide)
	one.says("hosts", map[string]any{"purpose": "x"}, 404, f.web, f.db) // all or none
	if n := f.count(`SELECT count(*) FROM privacy WHERE host_id IS NOT NULL`); n != 0 {
		t.Errorf("%d servers changed", n)
	}
	var s inventory.Shares
	one.must("GET", "/privacy/counts?by=list", nil, &s, 200)
	var areas privacy.Areas
	one.must("GET", "/privacy/areas", nil, &areas, 200)
	if len(s.Items) != 0 || len(areas.Lists) != 0 || len(areas.Networks) != 1 {
		t.Errorf("%+v %+v", s, areas)
	}

	// seeing everything and entering for one network are two things
	role := a.add("/roles", map[string]any{"name": "Büro eintragen", "perms": []string{"privacy.edit"}})
	a.must("PUT", fmt.Sprintf("/networks/%d/access", f.small), []map[string]any{{"role_id": role, "user_id": f.count(`SELECT id::int FROM users WHERE email='dsb@example.com'`)}}, nil, 200)
	see.says("sites", map[string]any{"purpose": "Laden"}, 200, f.shop)
	see.says("apps", map[string]any{"purpose": "x"}, 403, f.app)
	see.says("lists", map[string]any{"purpose": "x"}, 403, f.list)
	if see.thing("apps", f.app).CanEdit || !see.thing("sites", f.shop).CanEdit {
		t.Error("the page offers what the person may not do")
	}

	none := f.client()
	none.must("GET", "/privacy", nil, nil, 401)
	none.login("niemand@example.com")
	for _, p := range []string{"/privacy", "/privacy/areas", "/privacy/counts?by=missing", "/privacy/export.csv", fmt.Sprintf("/privacy/sites/%d", f.shop)} {
		none.must("GET", p, nil, nil, 403)
	}

	f.exec(`UPDATE hosts SET deleted_at=now() WHERE id=$1`, f.web)
	see.must("GET", fmt.Sprintf("/privacy/hosts/%d", f.web), nil, nil, 404)
	see.must("GET", fmt.Sprintf("/privacy/sites/%d", f.shop), nil, nil, 404)
}

func TestPrivacyEntries(t *testing.T) {
	f := protect(t)
	a := f.a
	long := strings.Repeat("ä", 501)
	for _, x := range []map[string]any{{"personal": "maybe"}, {"data": []string{"x"}}, {"legal": []string{"g"}}, {"retention": long}, {"retention": "a\nb"}, {"purpose": long + long + long + long}, {"processing": "some"},
		{"processing": "none", "processors": []map[string]string{{"name": "x", "contract": "yes"}}}, {"processing": "some", "processors": []map[string]string{{"name": "", "contract": "yes"}}},
		{"processing": "some", "processors": []map[string]string{{"name": "x", "contract": ""}}}, {"personal": "no", "data": []string{"contact"}},
		{"subjects": []string{"x"}}, {"subjects_other": long}, {"personal": "no", "subjects": []string{"staff"}}, {"measures": []string{"x"}}, {"measures_other": long + long + long + long}, {"disclosure": "maybe"}, {"disclosure": "some"}, {"disclosure": "none", "recipients": []string{"x"}}, {"disclosure": "some", "recipients": []string{""}},
		{"transfer": "maybe"}, {"transfer": "some"}, {"transfer": "none", "transfers": []map[string]string{{"country": "USA", "basis": "clauses"}}}, {"transfer": "some", "transfers": []map[string]string{{"country": "", "basis": "clauses"}}}, {"transfer": "some", "transfers": []map[string]string{{"country": "USA", "basis": ""}}},
	} {
		a.says("sites", x, 400, f.shop)
	}
	a.must("POST", "/privacy/sites", map[string]any{"ids": []int64{f.shop}, "fields": []string{"x"}, "entry": map[string]any{}}, nil, 400)
	a.must("POST", "/privacy/sites", map[string]any{"ids": []int64{}, "fields": []string{}, "entry": map[string]any{}}, nil, 400)
	a.must("POST", "/privacy/x", map[string]any{"ids": []int64{1}, "fields": []string{}, "entry": map[string]any{}}, nil, 404)
	a.says("sites", map[string]any{"purpose": "x"}, 404, f.shop, 9999)
	if n := f.count(`SELECT count(*) FROM privacy`); n != 0 {
		t.Fatalf("%d entries", n)
	}

	// one field of several at once; the others stay
	a.says("sites", map[string]any{"purpose": "Shop", "note": "nur hier"}, 200, f.shop)
	a.says("sites", map[string]any{"retention": "3 Jahre"}, 200, f.shop, f.blog, f.shop)
	if d := a.thing("sites", f.shop); d.Own.Purpose != "Shop" || d.Own.Note != "nur hier" || d.Own.Retention != "3 Jahre" || a.thing("sites", f.blog).Own.Retention != "3 Jahre" {
		t.Errorf("%+v", d.Own)
	}
	if n := f.count(`SELECT count(*) FROM audit_log WHERE action='privacy.save' AND entity='site'`); n != 3 {
		t.Errorf("%d entries in the change log", n)
	}

	// the table
	a.says("sites", map[string]any{"personal": "yes", "data": []string{"health"}, "data_other": "Blut", "legal": []string{"c"}, "processing": "some", "processors": []map[string]string{{"name": "Hoster", "service": "Betrieb", "contract": "no"}}}, 200, f.shop)
	res, err := a.hc.Get(f.srv.URL + "/api/v1/privacy/export.csv?q=shop")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	table := string(b)
	for _, want := range []string{"shop.example.com", "kiste", "Kunden", "Gesundheit", "Blut", "Hoster (Betrieb)", "3 Jahre"} {
		if !strings.Contains(table, want) {
			t.Errorf("%s is not in the table: %s", want, table)
		}
	}
	if f.count(`SELECT count(*) FROM audit_log WHERE action='export.list' AND entity='privacy'`) != 1 {
		t.Error("the table is not in the change log")
	}

	// somebody forgets the website: the change log keeps what was entered
	f.exec(`UPDATE sites SET gone_at=now() WHERE id=$1`, f.shop)
	a.must("GET", fmt.Sprintf("/privacy/sites/%d", f.shop), nil, nil, 200)
	a.must("DELETE", fmt.Sprintf("/sites/%d", f.shop), nil, nil, 200)
	if n := f.count(`SELECT count(*) FROM audit_log WHERE action='site.delete' AND before->'privacy'->>'purpose'='Shop'`); n != 1 {
		t.Error("the entry is lost")
	}
}

// TestContactsPurged: only those that have been responsible for nothing as long as set.
func TestContactsPurged(t *testing.T) {
	f := protect(t)
	a := f.a
	used, idle := a.add("/contacts", map[string]any{"kind": "person", "name": "Benutzt"}), a.add("/contacts", map[string]any{"kind": "person", "name": "Frei"})
	a.must("PUT", fmt.Sprintf("/lists/%d/duties", f.list), []map[string]any{{"duty": "privacy", "contact_id": used}}, nil, 200)
	purge := func(want int) {
		t.Helper()
		if err := f.inv.PurgeContacts(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n := f.count(`SELECT count(*) FROM contacts`); n != want {
			t.Fatalf("%d contacts, want %d", n, want)
		}
	}
	purge(2)
	f.exec(`UPDATE contacts SET unused_since = now() - interval '40 days'`)
	purge(2) // 0 days: never; and the one in use counts from now on when it is free
	if f.count(`SELECT count(*) FROM contacts WHERE id=$1 AND unused_since IS NULL`, used) != 1 {
		t.Error("in use, but counted as free")
	}
	keep := map[string]int{"audit_days": 365, "mail_days": 30, "trash_days": 30, "contact_days": 50}
	a.must("PUT", "/retention", keep, nil, 200)
	purge(2)
	keep["contact_days"] = 30
	a.must("PUT", "/retention", keep, nil, 200)
	purge(1)
	if f.count(`SELECT count(*) FROM audit_log WHERE action='contact.purge' AND entity_id=$1`, idle) != 1 {
		t.Error("not in the change log")
	}
	keep["contact_days"] = -1
	a.must("PUT", "/retention", keep, nil, 400)
}
