package server_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/layout"
)

func (c *client) layout() layout.Layout {
	c.e.t.Helper()
	var o struct{ Layout layout.Layout }
	c.must("GET", "/me", nil, &o, 200)
	return o.Layout
}

func joined(l *[]string) string {
	if l == nil {
		return "-"
	}
	return strings.Join(*l, " ")
}

// TestViews: who may open, change and delete a saved view.
func TestViews(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	b := e.member(a, "bea@example.com", "", "inventory.view")
	c := e.member(a, "cem@example.com", "", "inventory.view")
	view := func(name, kind, query string, more ...string) map[string]any {
		m := map[string]any{"name": name, "kind": kind, "query": query}
		for _, k := range more {
			m[k] = true
		}
		return m
	}
	open := func(c *client, id int64) layout.View {
		var v layout.View
		c.must("GET", fmt.Sprintf("/views/%d", id), nil, &v, 200)
		return v
	}
	own := b.add("/views", view(" Meine ", "hosts", "page=3&updates=security&view=cards&columns=os+updates&saved=4"))
	if v := open(b, own); v.Name != "Meine" || v.Query != "columns=os+updates&updates=security&view=cards" || !v.Mine || !v.CanEdit || v.Everyone || v.Shared {
		t.Errorf("own view: %+v", v)
	}
	path := fmt.Sprintf("/views/%d", own)
	for name, x := range map[string]*client{"somebody else": c, "an admin": a} {
		if s := x.do("GET", path, nil, nil); s != 404 {
			t.Errorf("%s opens it: %d", name, s)
		}
		x.must("PUT", path, view("Neu", "hosts", ""), nil, 404)
		x.must("DELETE", path, nil, nil, 404)
	}
	e.client().must("GET", path, nil, nil, 401)
	b.must("PUT", path, view("Meine", "hosts", "updates=security", "shared"), nil, 200)
	if v := open(c, own); v.Mine || v.CanEdit || !v.Shared {
		t.Errorf("shared view: %+v", v)
	}
	c.must("PUT", path, view("Neu", "hosts", ""), nil, 404)
	c.must("DELETE", path, nil, nil, 404)
	for name, x := range map[string]map[string]any{"no name": view("", "hosts", ""), "unknown list": view("X", "users", ""), "unknown filter": view("X", "hosts", "updates=x"), "unknown order": view("X", "sites", "sort=x"),
		"twice": view("X", "hosts", "q=a&q=b"), "no address": view("X", "hosts", "%zz"), "odd key": view("X", "hosts", "a.b=1"), "too long": view("X", "hosts", "q="+strings.Repeat("x", 3000)), "unknown state": view("X", "warnings", "state=x"),
		"too many days": view("X", "history", "days=9999"), "days and from": view("X", "changes", "days=3&from=2026-01-01")} {
		if s := a.do("POST", "/views", x, nil); s != 400 {
			t.Errorf("%s: %d", name, s)
		}
	}
	b.must("POST", "/views", view("MEINE", "sites", ""), nil, 409)
	b.must("PUT", path, view("Meine", "sites", ""), nil, 400) // tiles rely on the kind
	b.must("POST", "/views", view("Alle", "hosts", "", "everyone"), nil, 403)
	b.must("PUT", path, view("Meine", "hosts", "", "everyone"), nil, 403)
	b.add("/views", view("Warnungen", "warnings", "level=2")) // without the right for the list: it shows nothing
	all := a.add("/views", view("Meine", "hosts", "", "everyone"))
	allPath := fmt.Sprintf("/views/%d", all)
	if v := open(b, all); !v.Everyone || v.CanEdit || v.Mine {
		t.Errorf("for everyone: %+v", v)
	}
	b.must("PUT", allPath, view("X", "hosts", "", "everyone"), nil, 403)
	b.must("DELETE", allPath, nil, nil, 403)
	a.must("PUT", allPath, view("Für alle", "hosts", ""), nil, 400) // stays one for everyone
	names := func(c *client) string {
		out := []string{}
		for _, v := range c.layout().Saved {
			out = append(out, v.Name)
		}
		return strings.Join(out, ", ")
	}
	if got := names(b) + " | " + names(c) + " | " + names(a); got != "Meine, Meine, Warnungen | Meine | Meine" {
		t.Errorf("views in the menu: %s", got)
	}
	b.must("DELETE", path, nil, nil, 200)
	c.must("GET", path, nil, nil, 404)
	a.must("DELETE", allPath, nil, nil, 200)
	if n := e.count(`SELECT count(*)::int FROM audit_log WHERE entity='view'`); n != 6 {
		t.Errorf("%d entries in the log", n)
	}
	var me map[string]any
	b.must("GET", "/me/export", nil, &me, 200)
	if v, _ := me["views"].([]any); len(v) != 1 {
		t.Errorf("own data: %v", me["views"])
	}
}

// TestPresets: what admins preset reaches the right people, and gives no rights.
func TestPresets(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	h1, h2 := a.add("/hosts", host("eins", "10.1.0.1")), a.add("/hosts", host("zwei", "10.2.0.1"))
	net := a.add("/networks", map[string]any{"name": "Netz", "cidr": "10.1.0.0/16"})
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", net), "inventory.view")
	c := e.client()
	c.login("cem@example.com")
	bea, cem := int64(e.count(`SELECT id::int FROM users WHERE email='bea@example.com'`)), int64(e.count(`SELECT id::int FROM users WHERE email='cem@example.com'`))
	role := int64(e.count(`SELECT role_id::int FROM role_members WHERE user_id=$1`, bea)) // through a role for one network only
	group := a.add("/groups", map[string]any{"name": "Gruppe", "roles": []int64{}})
	a.must("PUT", fmt.Sprintf("/users/%d", cem), map[string]any{"name": "Cem", "groups": []int64{group}, "roles": []int64{}}, nil, 200)
	all := a.add("/views", map[string]any{"name": "Alle", "kind": "hosts", "query": "sort=-name", "everyone": true})
	mine := a.add("/views", map[string]any{"name": "Nur meine", "kind": "hosts", "query": ""})
	ref := func(id int64) string { return fmt.Sprint(id) }
	number := func(view string) []map[string]any { return []map[string]any{{"type": "number", "view": view}} }

	everyone := a.add("/presets", map[string]any{"settings": map[string]any{"pages": []string{"hosts", "sites"}, "start": "page:hosts", "tiles": number(ref(all))}})
	a.add("/presets", map[string]any{"role_id": role, "fixed": true, "settings": map[string]any{"start": "view:" + ref(all), "looks": map[string]any{"hosts": map[string]any{"view": "cards", "columns": []string{"os"}}}}})
	a.add("/presets", map[string]any{"group_id": group, "rank": 2, "settings": map[string]any{"pages": []string{"calendar"}, "views": []string{}}})
	if l := b.layout(); joined(l.Pages) != "hosts sites" || l.Start != "view:"+ref(all) || strings.Join(l.Fixed, " ") != "start looks:hosts" || l.Looks["hosts"].View != "cards" || l.Tiles == nil || l.Views != nil {
		t.Errorf("through a role: %+v", l)
	}
	if l := c.layout(); joined(l.Pages) != "calendar" || l.Views == nil || joined(l.Views) != "" || l.Start != "page:hosts" || len(l.Fixed) != 0 {
		t.Errorf("through a group: %+v", l)
	}
	if l := a.layout(); joined(l.Pages) != "hosts sites" {
		t.Errorf("everyone: %+v", l)
	}

	// what the person arranges
	b.must("PUT", "/me/layout", map[string]any{"pages": []string{"containers"}, "start": "home", "tiles": number("security")}, nil, 200)
	if l := b.layout(); joined(l.Pages) != "containers" || l.Start != "view:"+ref(all) || (*l.Tiles)[0].View != "security" || strings.Join(l.Own, " ") != "pages tiles" {
		t.Errorf("own: %+v", l)
	}
	b.must("PUT", "/me/layout", map[string]any{}, nil, 200)
	if l := b.layout(); joined(l.Pages) != "hosts sites" || len(l.Own) != 0 {
		t.Errorf("back to the preset: %+v", l)
	}
	b.must("PUT", "/me/layout", map[string]any{"tiles": number(ref(mine))}, nil, 400) // the view of somebody else
	b.must("PUT", "/me/layout", map[string]any{"views": []string{ref(all)}}, nil, 400)

	// only admins, and only what others can open
	path := fmt.Sprintf("/presets/%d", everyone)
	b.must("GET", "/presets", nil, nil, 403)
	b.must("POST", "/presets", map[string]any{"user_id": bea, "settings": map[string]any{}}, nil, 403)
	b.must("PUT", path, map[string]any{"settings": map[string]any{}}, nil, 403)
	b.must("DELETE", path, nil, nil, 403)
	a.must("POST", "/presets", map[string]any{"settings": map[string]any{}}, nil, 409)
	a.must("POST", "/presets", map[string]any{"user_id": bea, "role_id": role, "settings": map[string]any{}}, nil, 400)
	a.must("POST", "/presets", map[string]any{"user_id": 9999, "settings": map[string]any{}}, nil, 400)
	a.must("POST", "/presets", map[string]any{"user_id": bea, "settings": map[string]any{"tiles": number(ref(mine))}}, nil, 400)

	// the preview shows what the person gets, with the rights of the person
	var pre layout.Preview
	a.must("GET", fmt.Sprintf("/presets/preview?user=%d", bea), nil, &pre, 200)
	if pre.Layout.Start != "view:"+ref(all) || strings.Join(pre.Scoped, " ") != "inventory.view" || len(pre.Perms) != 0 || pre.Admin {
		t.Errorf("preview: %+v", pre)
	}
	b.must("GET", fmt.Sprintf("/presets/preview?user=%d", cem), nil, nil, 403)
	a.must("GET", "/presets/preview?user=9999", nil, nil, 404)
	if got := a.names(fmt.Sprintf("?as=%d", bea)); got != "eins" {
		t.Errorf("as the person: %s", got)
	}
	for _, p := range []string{"/hosts", "/hosts/counts", "/warnings/summary", "/updates", "/calendar", "/networks", "/helpers"} {
		if s := b.do("GET", fmt.Sprintf("%s?as=%d", p, e.count(`SELECT min(id)::int FROM users WHERE email='admin@example.com'`)), nil, nil); s != 403 {
			t.Errorf("%s as an admin: %d", p, s)
		}
	}
	b.must("GET", fmt.Sprintf("/hosts?as=%d", bea), nil, nil, 403)
	a.must("GET", fmt.Sprintf("/warnings?as=%d", bea), nil, nil, 403)
	a.must("GET", "/hosts?as=x", nil, nil, 400)
	e.exec(`UPDATE users SET disabled_at=now() WHERE id=$1`, cem)
	a.must("GET", fmt.Sprintf("/hosts?as=%d", cem), nil, nil, 404)

	// a view that is gone does not block the rest
	a.must("DELETE", fmt.Sprintf("/views/%d", all), nil, nil, 200)
	a.must("PUT", path, map[string]any{"settings": map[string]any{"start": "page:sites", "tiles": number(ref(all))}}, nil, 200)
	if l := a.layout(); l.Start != "page:sites" {
		t.Errorf("changed: %+v", l)
	}
	a.must("DELETE", path, nil, nil, 200)
	if l := a.layout(); l.Pages != nil || l.Tiles != nil || l.Start != "" {
		t.Errorf("without a preset: %+v", l)
	}
	_, _ = h1, h2
}

// TestReports: a view by mail when it is due, with what the person may see then.
func TestReports(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	a.add("/hosts", host("eins", "10.1.0.1"))
	a.add("/hosts", host("zwei", "10.2.0.1"))
	net := a.add("/networks", map[string]any{"name": "Netz", "cidr": "10.1.0.0/16"})
	e.exec(`UPDATE host_checks SET os=E'Linux\n\nAnmelden: https://example.net', updates=3, security=1`)
	path := fmt.Sprintf("/networks/%d", net)
	b := e.member(a, "bea@example.com", path, "inventory.view")
	view := b.add("/views", map[string]any{"name": "Meine Server", "kind": "hosts", "query": "updates=security&sort=-name"})
	daily := map[string]any{"view": fmt.Sprint(view), "rhythm": "daily", "hour": 7}
	id := b.add("/me/reports", daily)
	mails := func() []string {
		t.Helper()
		if _, err := e.sender.SendDue(t.Context()); err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, m := range e.mailsTo("bea@example.com") {
			if strings.Contains(m, "Stand ") {
				out = append(out, m)
			}
		}
		return out
	}
	due := func(at time.Time) {
		t.Helper()
		if err := e.layout.SendDue(t.Context(), at); err != nil {
			t.Fatal(err)
		}
	}
	state := func() layout.Report {
		t.Helper()
		var l []layout.Report
		b.must("GET", "/me/reports", nil, &l, 200)
		return l[0]
	}
	if r := state(); r.Name != "Meine Server" || r.State != "" || r.Next == nil || r.Next.Before(time.Now()) || r.Next.After(time.Now().Add(25*time.Hour)) {
		t.Errorf("new: %+v", r)
	}
	due(time.Now())
	if n := len(mails()); n != 0 {
		t.Fatalf("%d mails before it was due", n)
	}
	day := 24 * time.Hour
	due(time.Now().Add(5 * day)) // missed five times: one mail
	due(time.Now().Add(5 * day))
	m := mails()
	if len(m) != 1 || !strings.Contains(m[0], "Einträge: 1.") || !strings.Contains(m[0], "- eins") || strings.Contains(m[0], "zwei") || !strings.Contains(m[0], "/#/hosts?sort=-name&updates=security") {
		t.Fatalf("mails: %q", m)
	}
	if strings.Contains(m[0], "\n\nAnmelden") {
		t.Errorf("a server writes its own paragraph: %s", m[0])
	}
	if r := state(); r.State != "sent" || r.Total == nil || *r.Total != 1 || r.Sent == nil {
		t.Errorf("after the first: %+v", r)
	}

	// the rights of the moment count
	a.must("PUT", path+"/access", []any{}, nil, 200)
	due(time.Now().Add(7 * day))
	if r := state(); r.State != "forbidden" || len(mails()) != 1 {
		t.Errorf("without the right: %+v, %d mails", r, len(mails()))
	}
	role := e.count(`SELECT id::int FROM roles WHERE name LIKE 'bea%'`)
	a.must("PUT", path+"/access", []map[string]any{{"role_id": role, "user_id": e.count(`SELECT id::int FROM users WHERE email='bea@example.com'`)}}, nil, 200)

	// nothing in it
	e.exec(`UPDATE host_checks SET security=0`)
	daily["skip_empty"] = true
	b.must("PUT", fmt.Sprintf("/me/reports/%d", id), daily, nil, 200)
	due(time.Now().Add(9 * day))
	if r := state(); r.State != "empty" || len(mails()) != 1 {
		t.Errorf("empty: %+v", r)
	}
	var now struct{ State string }
	b.must("POST", fmt.Sprintf("/me/reports/%d/send", id), nil, &now, 200) // who asks sees also that there is nothing
	if m := mails(); now.State != "sent" || len(m) != 2 || !strings.Contains(m[1], "Einträge: 0.") && !strings.Contains(m[0], "Einträge: 0.") {
		t.Errorf("at once: %s, %q", now.State, m)
	}

	// paused, disabled, gone
	daily["paused"] = true
	b.must("PUT", fmt.Sprintf("/me/reports/%d", id), daily, nil, 200)
	due(time.Now().Add(11 * day))
	if r := state(); r.Next != nil || r.State != "" {
		t.Errorf("paused: %+v", r)
	}
	delete(daily, "paused")
	delete(daily, "skip_empty")
	b.must("PUT", fmt.Sprintf("/me/reports/%d", id), daily, nil, 200)
	e.exec(`UPDATE users SET disabled_at=now() WHERE email='bea@example.com'`)
	due(time.Now().Add(13 * day))
	e.exec(`UPDATE users SET disabled_at=NULL WHERE email='bea@example.com'`)
	due(time.Now().Add(13 * day))
	if n := len(mails()); n != 2 {
		t.Errorf("%d mails after a pause", n)
	}
	b = e.client()
	b.login("bea@example.com")
	b.must("DELETE", fmt.Sprintf("/views/%d", view), nil, nil, 200)
	due(time.Now().Add(15 * day))
	if r := state(); r.State != "gone" || r.Name != "" || len(mails()) != 2 {
		t.Errorf("view gone: %+v", r)
	}

	for name, x := range map[string]map[string]any{"history": {"view": "levels", "rhythm": "daily", "hour": 7}, "unknown view": {"view": "9999", "rhythm": "daily", "hour": 7}, "no hour": {"view": "hosts", "rhythm": "daily", "hour": 24},
		"no weekday": {"view": "hosts", "rhythm": "weekly", "hour": 7}, "day 31": {"view": "hosts", "rhythm": "monthly", "day": 31, "hour": 7}, "rhythm": {"view": "hosts", "rhythm": "yearly", "hour": 7}} {
		if s := b.do("POST", "/me/reports", x, nil); s != 400 {
			t.Errorf("%s: %d", name, s)
		}
	}
	for method, p := range map[string]string{"PUT": "", "DELETE": "", "POST": "/send"} {
		var body any
		if method == "PUT" {
			body = map[string]any{"view": "hosts", "rhythm": "daily", "hour": 7}
		}
		a.must(method, fmt.Sprintf("/me/reports/%d%s", id, p), body, nil, 404) // the report of somebody else
	}
	b.must("DELETE", fmt.Sprintf("/me/reports/%d", id), nil, nil, 200)
}

// TestReportLists: every list can be sent, and every supplied view has a name.
func TestReportLists(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	e.landscape()
	seen := map[string]bool{}
	ids := []int64{}
	for _, v := range layout.SuppliedViews {
		seen[v.Kind] = true
		if v.Kind != "history" {
			ids = append(ids, a.add("/me/reports", map[string]any{"view": v.Key, "rhythm": "weekly", "day": 1, "hour": 7}))
		}
	}
	for _, k := range layout.Kinds {
		if !seen[k] {
			t.Errorf("no supplied view of %s", k)
		}
	}
	for i, id := range ids {
		if i%8 == 7 { // no more than ten a minute through the API
			break
		}
		a.must("POST", fmt.Sprintf("/me/reports/%d/send", id), nil, nil, 200)
	}
	if err := e.layout.SendDue(t.Context(), time.Now().Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*)::int FROM reports WHERE state='sent'`); n != len(ids) {
		t.Errorf("%d of %d reports sent", n, len(ids))
	}
	if _, err := e.sender.SendDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, m := range e.mailsTo("admin@example.com") {
		if strings.Contains(m, "„“") || strings.Contains(m, "{") {
			t.Errorf("a text is missing: %s", m)
		}
	}
	if testing.Verbose() {
		for _, m := range e.mailsTo("admin@example.com") {
			t.Log(m[:min(len(m), 1500)])
		}
	}
}
