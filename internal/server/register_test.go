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

func counted(list []privacy.Count) string {
	out := []string{}
	for _, x := range list {
		out = append(out, fmt.Sprintf("%s:%d", x.Value, x.Count))
	}
	return strings.Join(out, " ")
}

func lacking(list []privacy.Lack) string {
	out := []string{}
	for _, x := range list {
		out = append(out, fmt.Sprintf("%s:%s:%d", x.Value, x.Kind, x.Count))
	}
	return strings.Join(out, " ")
}

func (c *client) records() privacy.Records {
	c.e.t.Helper()
	var r privacy.Records
	c.must("GET", "/privacy/register", nil, &r, 200)
	return r
}

// TestRegister: the records of processing activities, switched on by an admin.
func TestRegister(t *testing.T) {
	f := protect(t)
	a := f.a
	full := map[string]any{"personal": "yes", "data": []string{"contact"}, "purpose": "Shop", "legal": []string{"b"}, "retention": "7 Jahre", "processing": "none"}
	a.says("sites", full, 200, f.shop)
	contact := a.add("/contacts", map[string]any{"kind": "person", "name": "Erika Muster"})
	a.must("PUT", fmt.Sprintf("/lists/%d/duties", f.list), []map[string]any{{"duty": "privacy", "contact_id": contact}}, nil, 200)

	// off: nothing more is needed, and there is no such page
	if got := a.overview("?q=shop"); got != "shop.example.com@web:" {
		t.Fatalf("switched off, but something is missing: %s", got)
	}
	a.must("GET", "/privacy/register", nil, nil, 404)
	a.must("GET", "/privacy/register.csv", nil, nil, 404)
	var me struct{ Register bool }
	if a.must("GET", "/me", nil, &me, 200); me.Register {
		t.Error("on without anybody having switched it on")
	}

	see := f.member(a, "dsb@example.com", "", "privacy.view", "privacy.edit")
	see.must("GET", "/privacy/settings", nil, nil, 403)
	see.must("PUT", "/privacy/settings", privacy.Settings{On: true}, nil, 403)
	a.must("PUT", "/privacy/settings", privacy.Settings{On: true, Controller: strings.Repeat("x", 1001)}, nil, 400)
	set := privacy.Settings{On: true, Controller: "Beispiel GmbH\nHauptplatz 1", Officer: "Dora Schutz, dsb@example.com"}
	a.must("PUT", "/privacy/settings", set, nil, 200)
	var back privacy.Settings
	if a.must("GET", "/privacy/settings", nil, &back, 200); back != set {
		t.Errorf("%+v", back)
	}
	if see.must("GET", "/me", nil, &me, 200); !me.Register || f.count(`SELECT count(*) FROM audit_log WHERE action='privacy.settings'`) != 1 {
		t.Error("switched on, but not told or not in the change log")
	}

	// on: what Art. 30 needs is missing now
	if got := a.overview("?q=shop"); got != "shop.example.com@web:subjects+recipients+transfer+measures" {
		t.Errorf("missing: %s", got)
	}
	a.says("sites", map[string]any{"subjects": []string{"minors", "customers"}, "subjects_other": "Zusteller", "disclosure": "some", "recipients": []string{"Steuerberater", "Bank", "bank"},
		"transfer": "some", "transfers": []map[string]string{{"country": "USA", "recipient": "Mail Inc", "basis": "unknown"}}, "measures": []string{"backup", "access"}, "measures_other": "Notfallplan"}, 200, f.shop)
	d := a.thing("sites", f.shop)
	if o := d.Own; strings.Join(o.Subjects, " ") != "customers minors" || o.SubjectsOther != "Zusteller" || strings.Join(o.Recipients, " ") != "Bank Steuerberater" || len(o.Transfers) != 1 || o.Transfers[0].Country != "USA" || strings.Join(o.Measures, " ") != "access backup" || o.MeasuresOther != "Notfallplan" || o.Purpose != "Shop" {
		t.Errorf("%+v", o)
	}
	if got := strings.Join(d.Thing.Missing, " "); got != "safeguard" { // where it goes is known, but not why that is allowed
		t.Errorf("missing: %s", got)
	}
	// handed on from the network like everything else
	a.says("networks", map[string]any{"measures": []string{"updates"}, "transfer": "none", "disclosure": "none", "subjects": []string{"staff"}}, 200, f.wide)
	a.says("sites", map[string]any{"personal": "yes", "purpose": "shop ", "data": []string{"health"}, "processing": "some", "processors": []map[string]string{{"name": "Hoster", "service": "Betrieb", "contract": "yes"}}}, 200, f.blog)
	if x := a.thing("sites", f.blog).Thing; x.From["measures"].Name != "Firma" || x.Applies.Transfer != "none" || x.Applies.Disclosure != "none" || strings.Join(x.Missing, " ") != "legal retention" {
		t.Errorf("%+v", x)
	}
	a.says("hosts", map[string]any{"personal": "yes"}, 200, f.db)
	for q, want := range map[string]string{"?subjects=customers": "shop.example.com@web:safeguard", "?subjects=staff": "blog.example.com@web:legal+retention", "?transfer=some": "shop.example.com@web:safeguard", "?transfer=none": "blog.example.com@web:legal+retention",
		"?transfer=unknown": "", "?missing=safeguard": "shop.example.com@web:safeguard", "?missing=measures": "", "?q=usa+mail": "shop.example.com@web:safeguard", "?q=bank+notfallplan+zusteller": "shop.example.com@web:safeguard"} {
		if got := a.overview(q); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
	for _, q := range []string{"?subjects=x", "?transfer=x", "?activity=x"} {
		a.must("GET", "/privacy"+q, nil, nil, 400)
	}
	var s inventory.Shares
	for by, want := range map[string]string{"subjects": "customers:1 minors:1 staff:1", "transfer": "none:1 some:1"} {
		a.must("GET", "/privacy/counts?by="+by, nil, &s, 200)
		got := []string{}
		for _, x := range s.Items {
			got = append(got, fmt.Sprintf("%s:%d", x.Value, x.Count))
		}
		if slices.Sort(got); strings.Join(got, " ") != want {
			t.Errorf("by %s: %v", by, got)
		}
	}

	// the same purpose, written differently, is one activity
	r := a.records()
	if len(r.Activities) != 1 || r.Controller != set.Controller || r.Officer != set.Officer {
		t.Fatalf("%+v", r)
	}
	x := r.Activities[0]
	if x.Purpose != "Shop" || strings.Join(x.Subjects, " ") != "customers staff minors" || strings.Join(x.SubjectsToo, "") != "Zusteller" || strings.Join(x.Data, " ") != "contact health" || !x.Special || strings.Join(x.Legal, "") != "b" || strings.Join(x.Retention, "") != "7 Jahre" ||
		x.Processing != "some" || len(x.Processors) != 1 || x.Disclosure != "some" || x.Transfer != "some" || len(x.Transfers) != 1 || strings.Join(x.Measures, " ") != "access backup updates" || len(x.Responsible) != 1 || x.Responsible[0] != (privacy.Duty{Duty: "privacy", Name: "Erika Muster"}) {
		t.Errorf("%+v", x)
	}
	if got := counted(x.Where) + " | " + lacking(x.Missing) + " | " + counted(r.Open) + " | " + counted(r.Purposeless); got != "sites:2 | legal:sites:1 retention:sites:1 safeguard:sites:1 | containers:1 hosts:1 | apps:1 hosts:1" {
		t.Errorf("counts: %s", got)
	}
	// every number leads to exactly what it counts
	if got := a.overview("?activity=" + x.Key); got != "blog.example.com@web:legal+retention shop.example.com@web:safeguard" {
		t.Errorf("activity: %s", got)
	}
	// "none" only when it is none everywhere
	a.says("sites", map[string]any{"transfer": "", "processing": "none"}, 200, f.shop, f.blog)
	a.says("networks", map[string]any{"transfer": ""}, 200, f.wide)
	a.says("sites", map[string]any{"transfer": "none"}, 200, f.shop)
	if x := a.records().Activities[0]; x.Transfer != "" || x.Processing != "none" || !strings.Contains(lacking(x.Missing), "transfer:sites:1") {
		t.Errorf("one says none, the other nothing: %+v", x)
	}

	// what has nothing of its own is only counted, but completely
	f.exec(`INSERT INTO containers (host_id, engine, name, number, state) SELECT host_id, 'docker', 'mehr' || n, 'n' || n, 'running' FROM containers, generate_series(1, 4) n WHERE id=$1`, f.box)
	if r := a.records(); counted(r.Open) != "containers:5 hosts:1" {
		t.Errorf("with more containers: %s", counted(r.Open))
	}

	res, err := a.hc.Get(f.srv.URL + "/api/v1/privacy/register.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	for _, want := range []string{"Beispiel GmbH", "Dora Schutz", "Shop", "Erika Muster", "Zusteller", "Bank; Steuerberater", "7 Jahre", "Notfallplan"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s is not in the table: %s", want, b)
		}
	}
	if f.count(`SELECT count(*) FROM audit_log WHERE action='export.list' AND entity='register'`) != 1 {
		t.Error("the table is not in the change log")
	}

	// others see their part only, and no names without the right for them
	if x := see.records().Activities[0]; x.Responsible[0].Name != "" {
		t.Errorf("name without the right: %+v", x.Responsible)
	}
	one := f.member(a, "eine@example.com", fmt.Sprintf("/hosts/%d", f.db), "privacy.view")
	if r := one.records(); len(r.Activities) != 0 || counted(r.Open) != "" || counted(r.Purposeless) != "apps:1 hosts:1" {
		t.Errorf("one server: %+v", r)
	}
	none := f.client()
	none.must("GET", "/privacy/register", nil, nil, 401)
	none.login("niemand@example.com")
	none.must("GET", "/privacy/register", nil, nil, 403)
	none.must("GET", "/privacy/register.csv", nil, nil, 403)

	// off again: the entries stay
	set.On = false
	a.must("PUT", "/privacy/settings", set, nil, 200)
	a.must("GET", "/privacy/register", nil, nil, 404)
	if d := a.thing("sites", f.shop); len(d.Own.Subjects) != 2 || slices.Contains(d.Thing.Missing, "safeguard") {
		t.Errorf("switched off: %+v", d)
	}
}
