package server_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/notice"
	"github.com/mtsonline/serverinventory/internal/warn"
)

var contactToken = regexp.MustCompile(`/#/contact-mail/([\w-]+)`)

// lastMail is the newest mail to an address: subject and text.
func (e *env) lastMail(to string) (subject, body string) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), `SELECT coalesce((SELECT subject FROM mail_outbox WHERE to_addr=$1 ORDER BY id DESC LIMIT 1), '')`, to).Scan(&subject); err != nil {
		e.t.Fatal(err)
	}
	if all := e.mailsTo(to); len(all) > 0 {
		body = all[len(all)-1]
	}
	return subject, body
}

func (e *env) contactToken(to string) string {
	e.t.Helper()
	_, body := e.lastMail(to)
	m := contactToken.FindStringSubmatch(body)
	if m == nil {
		e.t.Fatalf("no link: %q", body)
	}
	return m[1]
}

func (e *env) mailCount(to string) int {
	return e.count(`SELECT count(*)::int FROM mail_outbox WHERE to_addr=$1`, to)
}

func (c *client) mailOf(id int64) inventory.MailTo {
	c.e.t.Helper()
	var list []inventory.Contact
	c.must("GET", "/contacts", nil, &list, 200)
	for _, x := range list {
		if x.ID == id {
			return x.Mail
		}
	}
	c.e.t.Fatal("no such contact")
	return inventory.MailTo{}
}

// TestContactMail: warnings go to those responsible without an account, only after they agreed and until they say no.
func TestContactMail(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	net := a.add("/networks", map[string]any{"name": "Büro", "cidr": "10.1.0.0/16"})
	web := a.add("/hosts", host("web", "10.1.0.1"))
	db := a.add("/hosts", host("db", "10.2.0.1"))
	const out = "dienst@example.org"
	firm := a.add("/contacts", map[string]any{"kind": "unit", "name": "Dienstleister", "email": out})
	none := a.add("/contacts", map[string]any{"kind": "person", "name": "Ohne Adresse"})
	a.must("PUT", fmt.Sprintf("/networks/%d/duties", net), []map[string]any{{"duty": "technical", "contact_id": firm}}, nil, 200)
	path := fmt.Sprintf("/contacts/%d", firm)

	// who may change contacts may not send warnings out of the house
	b := e.member(a, "bea@example.com", "", "inventory.view", "inventory.contacts.read", "inventory.contacts.edit")
	b.must("PUT", path+"/mail", map[string]any{"level": 1, "lang": "de"}, nil, 403)
	for _, bad := range []map[string]any{{"level": 4, "lang": "de"}, {"level": -1, "lang": "de"}, {"level": 1, "lang": "fr"}} {
		a.must("PUT", path+"/mail", bad, nil, 400)
	}
	a.must("PUT", fmt.Sprintf("/contacts/%d/mail", none), map[string]any{"level": 1, "lang": "de"}, nil, 400)
	a.must("PUT", "/contacts/999999/mail", map[string]any{"level": 1, "lang": "de"}, nil, 404)

	system, updates := fine()
	disk := func(host int64, used int) {
		system["filesystems"] = []any{map[string]any{"mount": "/srv", "type": "ext4", "used": used, "free": 100 - used}}
		e.checked(host, "ok", system, updates)
	}
	disk(web, 97)
	e.tell()
	if e.mailCount(out) != 0 {
		t.Fatal("a mail nobody asked for")
	}

	// first the question, and no warning before the answer
	a.must("PUT", path+"/mail", map[string]any{"level": 2, "lang": "de"}, nil, 200)
	e.tell()
	subject, body := e.lastMail(out)
	if subject != "Serverinventar: Warnungen per Mail an "+out+"?" || !strings.Contains(body, "Dienstleister") || !strings.Contains(body, "Hard") || a.mailOf(firm).State != "asked" {
		t.Fatalf("%q %q %+v", subject, body, a.mailOf(firm))
	}
	disk(web, 10)
	disk(web, 97)
	e.tell()
	if e.mailCount(out) != 1 {
		t.Fatal("a warning before the contact agreed")
	}
	a.must("PUT", path+"/mail", map[string]any{"level": 2, "lang": "de"}, nil, 429) // not twice within an hour
	a.must("PUT", path+"/mail", map[string]any{"level": 0, "lang": "de"}, nil, 200)
	a.must("PUT", path+"/mail", map[string]any{"level": 2, "lang": "de"}, nil, 429) // also not this way
	e.exec(`UPDATE contact_links SET created_at=created_at - interval '2 hours'`)
	old := e.contactToken(out)
	a.must("PUT", path+"/mail", map[string]any{"level": 2, "lang": "de"}, nil, 200)
	a.must("PUT", path+"/mail", map[string]any{"level": 3, "lang": "de"}, nil, 200)
	e.tell()
	a.must("PUT", path+"/mail", map[string]any{"level": 2, "lang": "de"}, nil, 200) // the level may change meanwhile
	if e.mailCount(out) != 2 {
		t.Fatal(e.mailCount(out))
	}

	// looking at the link changes nothing; only the newest works
	anyone := e.client()
	yes := e.contactToken(out)
	var o notice.ContactMail
	anyone.must("POST", "/contact-mail/look", map[string]any{"token": old}, nil, 400)
	anyone.must("POST", "/contact-mail/look", map[string]any{"token": "x"}, nil, 400)
	anyone.must("POST", "/contact-mail/look", map[string]any{"token": yes}, &o, 200)
	if o != (notice.ContactMail{Name: "Dienstleister", Email: out, Level: 2, Lang: "de", State: "ask"}) || a.mailOf(firm).State != "asked" {
		t.Fatalf("%+v", o)
	}
	anyone.must("POST", "/contact-mail", map[string]any{"token": yes, "yes": true}, &o, 200)
	if o.State != "on" || a.mailOf(firm).State != "on" {
		t.Fatalf("%+v", o)
	}

	// what is new comes, from the level on, and only about what the contact is responsible for
	disk(web, 10)
	disk(db, 10)
	e.tell()
	if e.mailCount(out) != 2 { // the end of a warning the contact never heard of
		t.Fatal(e.lastMail(out))
	}
	updates["updates"], updates["packages"] = 1, []any{map[string]any{"name": "tzdata", "kind": "normal"}}
	disk(db, 97)
	disk(web, 97)
	e.tell()
	subject, body = e.lastMail(out)
	if e.mailCount(out) != 3 || subject != "Serverinventar: Critical: Dateisystem fast voll auf web" || !strings.Contains(body, "/srv") || strings.Contains(body, "tzdata") || strings.Contains(body, "Updates") {
		t.Fatalf("%q %q", subject, body)
	}
	// the end comes as well
	disk(web, 10)
	e.exec(`UPDATE contacts SET mailed_at=now() - interval '11 minutes'`)
	e.tell()
	if subject, _ = e.lastMail(out); e.mailCount(out) != 4 || !strings.HasPrefix(subject, "Serverinventar: Behoben") {
		t.Fatal(e.mailCount(out), subject)
	}

	// another address only with the permission, and it has to agree itself
	stop := e.contactToken(out)
	moved := map[string]any{"kind": "unit", "name": "Dienstleister", "email": "bea@example.com"}
	b.must("PUT", path, moved, nil, 403)
	b.must("PUT", path, map[string]any{"kind": "unit", "name": "Dienstleister GmbH", "email": out}, nil, 200)
	a.must("PUT", path, map[string]any{"kind": "unit", "name": "Dienstleister", "email": ""}, nil, 400)
	moved["email"] = "neu@example.org"
	a.must("PUT", path, moved, nil, 200)
	if a.mailOf(firm).State != "ask" {
		t.Fatalf("%+v", a.mailOf(firm))
	}
	anyone.must("POST", "/contact-mail", map[string]any{"token": stop, "yes": false}, nil, 400) // of the old address
	e.tell()
	if e.mailCount("neu@example.org") != 1 {
		t.Fatal("not asked")
	}
	anyone.must("POST", "/contact-mail", map[string]any{"token": e.contactToken("neu@example.org"), "yes": true}, nil, 200)

	// unsubscribed with the link of a mail: nothing comes any more, not even what was on its way
	disk(web, 97)
	e.tell()
	stop = e.contactToken("neu@example.org")
	n := e.mailCount("neu@example.org")
	disk(web, 10)
	e.tell() // waits for the pause
	if e.count(`SELECT count(*)::int FROM contact_notices WHERE sent_at IS NULL`) != 1 {
		t.Fatal("nothing waits")
	}
	anyone.must("POST", "/contact-mail", map[string]any{"token": stop, "yes": false}, &o, 200)
	e.exec(`UPDATE contacts SET mailed_at=NULL`)
	disk(web, 97)
	e.tell()
	if o.State != "off" || a.mailOf(firm).State != "stopped" || e.mailCount("neu@example.org") != n {
		t.Fatalf("%+v, %d mails", o, e.mailCount("neu@example.org"))
	}
	anyone.must("POST", "/contact-mail", map[string]any{"token": stop, "yes": true}, nil, 400) // this link cannot say yes
	if n := e.count(`SELECT count(*)::int FROM audit_log WHERE action IN ('contact.agree', 'contact.stop')`); n != 3 {
		t.Fatal(n)
	}
}

// TestContactWithAccount: whoever can see the warning in the app is told there as they chose, not twice.
func TestContactWithAccount(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	web := a.add("/hosts", host("web", "10.1.0.1"))
	db := a.add("/hosts", host("db", "10.2.0.1"))
	b := e.member(a, "bea@example.com", fmt.Sprintf("/hosts/%d", web), "inventory.view", "warnings.view")
	b.must("PUT", "/me/notice-settings", map[string]any{"soft": map[string]any{"app": true, "push": false, "mail": "off"}, "hard": map[string]any{"app": true, "push": false, "mail": "off"},
		"critical": map[string]any{"app": true, "push": false, "mail": "off"}, "digest_hour": 7}, nil, 200)
	me := a.add("/contacts", map[string]any{"kind": "person", "name": "Bea", "email": "bea@example.com"})
	for _, h := range []int64{web, db} {
		a.must("PUT", fmt.Sprintf("/hosts/%d/duties", h), []map[string]any{{"duty": "technical", "contact_id": me}}, nil, 200)
	}
	e.exec(`UPDATE contacts SET mail_level=1, mail_state='on'`)
	system, updates := fine()
	system["filesystems"] = []any{map[string]any{"mount": "/", "type": "ext4", "used": 97, "free": 3}}
	e.checked(web, "ok", system, updates)
	e.checked(db, "ok", system, updates)
	e.tell()
	if got := e.subjects("bea@example.com"); got != "Serverinventar: Critical: Dateisystem fast voll auf db" || b.noticed("") != "raised disk web 3" {
		t.Fatalf("%q, %q", got, b.noticed(""))
	}
	var d struct{ Contacts []map[string]any }
	b.must("GET", "/me/export", nil, &d, 200)
	if len(d.Contacts) != 1 || len(d.Contacts[0]["responsible_for"].([]any)) != 2 {
		t.Fatalf("%+v", d)
	}
}

// TestMaintenance: while work is planned nobody is told, and afterwards only what is still wrong.
func TestMaintenance(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	net := a.add("/networks", map[string]any{"name": "Büro", "cidr": "10.1.0.0/16"})
	list := a.add("/lists", map[string]any{"name": "Kunden"})
	web := a.add("/hosts", host("web", "10.1.0.1"))
	db := a.add("/hosts", host("db", "10.2.0.1"))
	system, updates := fine()
	disk := func(host int64, used int) {
		system["filesystems"] = []any{map[string]any{"mount": "/", "type": "ext4", "used": used, "free": 100 - used}}
		e.checked(host, "ok", system, updates)
	}
	at := func(d time.Duration) string { return time.Now().UTC().Add(d).Format("2006-01-02T15:04") }
	window := func(kind string, id int64, more map[string]any) map[string]any {
		w := map[string]any{"kind": kind, "at": id, "title": "Umbau", "starts": at(-time.Hour), "zone": "UTC", "minutes": 120, "every": "", "until": "", "critical": false}
		for k, v := range more {
			w[k] = v
		}
		return w
	}
	told := func(want string) {
		t.Helper()
		e.tell()
		if got := a.noticed(""); got != want {
			t.Fatalf("%q instead of %q", got, want)
		}
		a.must("POST", "/me/notices", map[string]any{"all": true, "action": "done"}, nil, 200)
	}
	end := func(id int64) { a.must("DELETE", fmt.Sprintf("/maintenance/%d", id), nil, nil, 200) }
	disk(web, 10)
	disk(db, 10)
	told("")

	// in the network: web is quiet, db is not
	id := a.add("/maintenance", window("networks", net, nil))
	disk(web, 97)
	disk(db, 97)
	told("raised disk db 3")
	if a.warnings("?host="+fmt.Sprint(web)) == "" {
		t.Fatal("the warning itself must be there")
	}
	disk(web, 10)
	told("")
	end(id)
	told("") // came and went

	// still wrong afterwards: told once, as it is now
	id = a.add("/maintenance", window("hosts", web, nil))
	disk(web, 86)
	disk(web, 97)
	told("")
	disk(web, 91)
	told("")
	end(id)
	told("raised disk web 2")
	told("")

	// was known before and is over meanwhile: the all-clear comes; what only repeats what was told does not
	id = a.add("/maintenance", window("", 0, nil))
	disk(web, 97)
	disk(web, 91)
	told("")
	end(id)
	told("")
	id = a.add("/maintenance", window("hosts", web, nil))
	disk(web, 10)
	told("")
	end(id)
	told("resolved disk web 3")

	// on a list, but critical nevertheless
	a.must("POST", "/hosts/change", map[string]any{"ids": []int64{web}, "add_lists": []int64{list}}, nil, 200)
	id = a.add("/maintenance", window("lists", list, map[string]any{"critical": true}))
	disk(web, 91)
	told("")
	disk(web, 97)
	told("higher disk web 3")
	end(id)
	told("")

	// a window that is not on holds nothing back
	next := a.add("/maintenance", window("hosts", web, map[string]any{"starts": at(time.Hour), "every": "week"}))
	disk(web, 10)
	told("resolved disk web 3")
	var all []warn.Window
	a.must("GET", "/maintenance", nil, &all, 200)
	if len(all) != 1 || all[0].Running != nil || all[0].Next == nil || all[0].Name != "web" || !all[0].CanEdit {
		t.Fatalf("%+v", all)
	}
	a.must("PUT", fmt.Sprintf("/maintenance/%d", next), window("lists", list, map[string]any{"title": "Neu"}), nil, 200)
	a.must("GET", "/maintenance", nil, &all, 200)
	if all[0].Kind != "hosts" || all[0].At != web || all[0].Title != "Neu" || all[0].Running == nil { // where it holds stays
		t.Fatalf("%+v", all)
	}
	end(next)
	for _, bad := range []map[string]any{{"title": ""}, {"minutes": 4}, {"minutes": 20161}, {"every": "day", "minutes": 1201}, {"every": "week", "minutes": 8641}, {"every": "year"}, {"zone": "Mars/Olympus"}, {"zone": ""}, {"starts": "gestern"},
		{"starts": at(-3 * time.Hour)}, {"every": "day", "until": "2020-01-01"}, {"kind": "users"}, {"kind": "", "at": 1}} {
		a.must("POST", "/maintenance", window("hosts", web, bad), nil, 400)
	}
	a.must("POST", "/maintenance", window("hosts", 999999, nil), nil, 404)

	// the rights: only where a person may handle warnings; the others see why it is quiet
	b := e.member(a, "bea@example.com", fmt.Sprintf("/hosts/%d", web), "inventory.view", "warnings.view", "warnings.handle")
	c := e.member(a, "cleo@example.com", fmt.Sprintf("/lists/%d", list), "inventory.view", "warnings.view")
	b.must("POST", "/maintenance", window("hosts", db, nil), nil, 404)
	b.must("POST", "/maintenance", window("", 0, nil), nil, 403)
	c.must("POST", "/maintenance", window("hosts", web, nil), nil, 403)
	d := e.member(a, "dora@example.com", "", "inventory.view", "warnings.view") // sees everything, handles warnings of db only
	role := a.add("/roles", map[string]any{"name": "db", "perms": []string{"warnings.handle"}})
	a.must("PUT", fmt.Sprintf("/hosts/%d/access", db), []map[string]any{{"role_id": role, "user_id": e.count(`SELECT id::int FROM users WHERE email='dora@example.com'`)}}, nil, 200)
	d.must("POST", "/maintenance", window("hosts", web, nil), nil, 403)
	d.must("DELETE", fmt.Sprintf("/maintenance/%d", d.add("/maintenance", window("hosts", db, nil))), nil, nil, 200)
	own := b.add("/maintenance", window("hosts", web, nil))
	hidden := a.add("/maintenance", window("networks", net, map[string]any{"title": "Geheim"}))
	other := a.add("/maintenance", window("hosts", db, nil))
	c.must("DELETE", fmt.Sprintf("/maintenance/%d", own), nil, nil, 403)
	b.must("DELETE", fmt.Sprintf("/maintenance/%d", hidden), nil, nil, 404)
	b.must("PUT", fmt.Sprintf("/maintenance/%d", other), window("hosts", web, nil), nil, 404)
	b.must("GET", "/maintenance", nil, &all, 200)
	if len(all) != 1 || all[0].ID != own {
		t.Fatalf("%+v", all)
	}
	b.must("GET", fmt.Sprintf("/maintenance?host=%d", web), nil, &all, 200)
	if len(all) != 2 || all[1].Kind+all[0].Kind != "hiddenhosts" && all[0].Kind+all[1].Kind != "hiddenhosts" {
		t.Fatalf("%+v", all)
	}
	for _, w := range all {
		if w.Title == "Geheim" || w.Kind == "hidden" && w.CanEdit {
			t.Fatalf("%+v", w)
		}
	}
	b.must("GET", fmt.Sprintf("/maintenance?host=%d", db), nil, nil, 404)

	// over for a month: gone
	e.exec(`UPDATE maintenance SET starts=now() - interval '40 days' WHERE id=$1`, own)
	e.exec(`UPDATE maintenance SET starts=now() - interval '20 days' WHERE id=$1`, other)
	if err := e.notices().Purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*)::int FROM maintenance`); n != 2 {
		t.Fatal(n)
	}
}
