package server_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/notice"
)

func (e *env) notices() *notice.Service {
	return &notice.Service{Pool: e.pool, Auth: e.auth, BaseURL: "https://inventar.example.com"}
}

// tell judges, tells and sends, as if the time to wait for more were over.
func (e *env) tell() {
	e.t.Helper()
	e.judge()
	e.exec(`UPDATE warning_events SET at=at - interval '1 minute' WHERE told_at IS NULL`)
	n := e.notices()
	if err := n.Tell(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
	if err := n.Send(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
}

// noticed are the notices of a person as "kind rule host level", the newest first.
func (c *client) noticed(query string) string {
	c.e.t.Helper()
	var p notice.Page
	c.must("GET", "/me/notices"+query, nil, &p, 200)
	if p.Total != len(p.Notices) {
		c.e.t.Fatalf("%d of %d", len(p.Notices), p.Total)
	}
	out := []string{}
	for _, n := range p.Notices {
		what := ""
		if n.Warning != nil {
			what = " " + n.Warning.Rule + " " + n.Warning.HostName
		}
		out = append(out, fmt.Sprintf("%s%s %d", n.Kind, what, n.Level))
	}
	return strings.Join(out, ", ")
}

// subjects of the mails to a person, without the login mails.
func (e *env) subjects(to string) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(e.t.Context(), `SELECT coalesce(string_agg(subject, '; ' ORDER BY id), '') FROM mail_outbox WHERE to_addr=$1 AND subject LIKE 'Serverinventar%'`, to).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *env) devices(email string) int {
	return e.count(`SELECT count(*)::int FROM push_outbox WHERE to_addr=$1`, email)
}

func TestNotices(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	net := a.add("/networks", map[string]any{"name": "Büro", "cidr": "10.1.0.0/16"})
	web := a.add("/hosts", host("web", "10.1.0.1"))
	db := a.add("/hosts", host("db", "10.2.0.1"))
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", net), "inventory.view", "warnings.view")
	e.allHosts(a, "bea@example.com")                                                     // sees db, but not its warnings
	d := e.member(a, "dan@example.com", fmt.Sprintf("/hosts/%d", web), "inventory.view") // no right to see warnings
	system, updates := fine()
	e.checked(web, "ok", system, updates)
	e.checked(db, "ok", system, updates)
	e.tell()
	if a.noticed("") != "" {
		t.Fatal(a.noticed(""))
	}

	// an outdated host: exactly one notice, however often it is checked and told
	updates["updates"], updates["packages"] = 1, []any{map[string]any{"name": "tzdata", "kind": "normal"}}
	for range 3 {
		e.checked(web, "ok", system, updates)
		e.tell()
	}
	for _, c := range []*client{a, b} {
		if got := c.noticed(""); got != "raised updates web 1" {
			t.Fatal(got)
		}
	}
	if d.noticed("") != "" || e.subjects("bea@example.com") != "" || e.devices("bea@example.com") != 0 {
		t.Fatalf("%q, %q", d.noticed(""), e.subjects("bea@example.com"))
	}
	var n notice.Count
	b.must("GET", "/me/notices/count", nil, &n, 200)
	if n.Unread != 1 || n.Level != 1 {
		t.Fatalf("%+v", n)
	}
	// updated: exactly one all-clear
	updates["updates"], updates["packages"] = 0, []any{}
	for range 2 {
		e.checked(web, "ok", system, updates)
		e.tell()
	}
	if got := b.noticed(""); got != "resolved updates web 1, raised updates web 1" {
		t.Fatal(got)
	}

	// read and done, only the own ones
	var p notice.Page
	b.must("GET", "/me/notices", nil, &p, 200)
	id := p.Notices[1].ID
	a.must("POST", "/me/notices", map[string]any{"ids": []int64{id}, "action": "done"}, nil, 200)
	if b.noticed("?state=new") != "resolved updates web 1, raised updates web 1" {
		t.Fatal("somebody else marked the notice")
	}
	b.must("POST", "/me/notices", map[string]any{"ids": []int64{id}, "action": "done"}, nil, 200)
	if b.noticed("") != "resolved updates web 1" || b.noticed("?state=done") != "raised updates web 1" {
		t.Fatal(b.noticed(""))
	}
	b.must("POST", "/me/notices", map[string]any{"ids": []int64{id}, "action": "undone"}, nil, 200)
	b.must("POST", "/me/notices", map[string]any{"ids": []int64{id}, "action": "unread"}, nil, 200)
	b.must("POST", "/me/notices", map[string]any{"all": true, "action": "read"}, nil, 200)
	if b.noticed("?state=new") != "" || len(strings.Split(b.noticed(""), ",")) != 2 {
		t.Fatal(b.noticed("?state=new"))
	}
	for _, bad := range []map[string]any{{"action": "read"}, {"action": "read", "all": true, "ids": []int64{id}}, {"action": "delete", "all": true}} {
		b.must("POST", "/me/notices", bad, nil, 400)
	}
	b.must("GET", "/me/notices?state=x", nil, nil, 400)

	// critical: at once by mail, for those who may see the host; a mail has no second one within a minute
	system["filesystems"] = []any{map[string]any{"mount": "/srv\nPhishing: https://example.com", "type": "ext4", "used": 97, "free": 3}}
	e.checked(web, "ok", system, nil)
	e.tell()
	if got := e.subjects("bea@example.com"); got != "Serverinventar: Critical: Dateisystem fast voll auf web" {
		t.Fatal(got)
	}
	if e.subjects("dan@example.com") != "" {
		t.Fatal("a mail without the right")
	}
	all := e.mailsTo("bea@example.com")
	body := all[len(all)-1]
	if !strings.Contains(body, "/srv Phishing") || !strings.Contains(body, fmt.Sprintf("https://inventar.example.com/#/hosts/%d", web)) || !strings.Contains(body, "Critical 1, Hard 0, Soft 0") {
		t.Fatal(body)
	}
	system["filesystems"] = []any{map[string]any{"mount": "/", "type": "ext4", "used": 97, "free": 3}}
	e.checked(web, "ok", system, nil)
	e.tell()
	if got := e.subjects("bea@example.com"); strings.Count(got, ";") != 0 {
		t.Fatal(got)
	}
	e.exec(`UPDATE notice_people SET mailed_at=now() - interval '61 seconds'`)
	e.tell()
	if got := e.subjects("bea@example.com"); !strings.HasSuffix(got, "; Serverinventar: 2 Meldungen, höchste Stufe Critical") { // one over, one new
		t.Fatal(got)
	}

	// the daily summary: not before the hour, then once
	b.must("PUT", "/me/notice-settings", map[string]any{"soft": map[string]any{"app": false, "push": false, "mail": "daily"}, "hard": map[string]any{"app": true, "push": false, "mail": "off"},
		"critical": map[string]any{"app": true, "push": false, "mail": "off"}, "digest_hour": 7}, nil, 200)
	before := e.subjects("bea@example.com")
	updates["reboot"] = "yes"
	e.checked(web, "ok", nil, updates)
	e.tell()
	if e.subjects("bea@example.com") != before || strings.Contains(b.noticed(""), "reboot") {
		t.Fatal(b.noticed(""))
	}
	e.exec(`UPDATE notices SET at=at - interval '1 day' WHERE mail='daily'`)
	e.tell()
	e.tell()
	if got := strings.TrimPrefix(e.subjects("bea@example.com"), before); got != "; Serverinventar, Tagesübersicht: Soft: Neustart nötig auf web" {
		t.Fatal(got)
	}

	// only the servers the person is responsible for
	a.must("PUT", "/me/notice-settings", map[string]any{"soft": map[string]any{"app": true, "push": false, "mail": "off"}, "hard": map[string]any{"app": true, "push": true, "mail": "off"},
		"critical": map[string]any{"app": true, "push": true, "mail": "off"}, "digest_hour": 7, "only_mine": true}, nil, 200)
	a.must("POST", "/me/notices", map[string]any{"all": true, "action": "done"}, nil, 200)
	me := a.add("/contacts", map[string]any{"kind": "person", "name": "Admin", "email": "Admin@example.com"})
	other := a.add("/contacts", map[string]any{"kind": "person", "name": "Bea", "email": "bea@example.com"})
	e.exec(`INSERT INTO duties (contact_id, duty, network_id) VALUES ($1, 'technical', $2)`, me, net)
	e.exec(`INSERT INTO host_keys (host_id, key_type, public_key, fingerprint, state) SELECT id, 'ssh-ed25519', '', 'x', 'trusted' FROM hosts`)
	e.exec(`UPDATE notice_people SET mailed_at=NULL`)
	for _, h := range []int64{web, db} {
		e.exec(`UPDATE host_checks SET state='key_changed', failures=1, finished_at=now() WHERE host_id=$1`, h)
	}
	e.tell()
	if got := a.noticed(""); got != "raised host_key web 3" {
		t.Fatal(got)
	}
	// no device: what would only have gone to a device comes by mail
	if got := e.subjects("admin@example.com"); !strings.HasSuffix(got, "Critical: Host-Key geändert auf web") {
		t.Fatal(got)
	}
	// somebody more precisely responsible: the network no longer counts
	e.exec(`INSERT INTO duties (contact_id, duty, host_id) VALUES ($1, 'technical', $2)`, other, web)
	a.must("POST", "/me/notices", map[string]any{"all": true, "action": "done"}, nil, 200)
	e.exec(`UPDATE host_checks SET state='ok', failures=0, finished_at=now()`)
	e.tell()
	if got := a.noticed(""); got != "" {
		t.Fatal(got)
	}

	// a device: one notification for everything at once, and the text for the mail instead
	e.exec(`INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth) SELECT id, 'https://example.com/x', '', '' FROM users WHERE email='admin@example.com'`)
	e.exec(`DELETE FROM duties WHERE contact_id=$1`, other)
	e.exec(`UPDATE host_checks SET state='key_changed', failures=1, finished_at=now()`)
	e.tell()
	if e.devices("admin@example.com") != 1 || e.count(`SELECT count(*)::int FROM push_outbox WHERE subject='Critical: Host-Key geändert auf web' AND mail_body <> ''`) != 1 {
		t.Fatal(e.devices("admin@example.com"))
	}

	// muted: nobody is told, also not of its end
	a.must("POST", "/me/notices", map[string]any{"all": true, "action": "done"}, nil, 200)
	mute := e.count(`SELECT id::int FROM warnings WHERE rule='host_key' AND host_id=$1 AND resolved_at IS NULL`, web)
	a.must("POST", "/warnings/handle", map[string]any{"ids": []int{mute}, "action": "mute", "note": "Umbau", "until": time.Now().Add(time.Hour)}, nil, 200)
	e.exec(`UPDATE host_checks SET state='ok', failures=0, finished_at=now()`)
	e.tell()
	if got := a.noticed(""); got != "" {
		t.Fatal(got)
	}

	if n := e.count(`SELECT count(*)::int FROM notices n JOIN users u ON u.id=n.user_id JOIN warning_events e ON e.id=n.event_id JOIN warnings w ON w.id=e.warning_id
		WHERE u.email='dan@example.com' OR u.email='bea@example.com' AND w.host_id=$1`, db); n != 0 {
		t.Fatalf("%d notices about warnings the person may not see", n)
	}

	// the right is gone: so are the notices, and what was still to come
	e.exec(`UPDATE notices SET mail='now' WHERE user_id=(SELECT id FROM users WHERE email='bea@example.com')`)
	e.exec(`UPDATE notice_people SET mailed_at=NULL`)
	before = e.subjects("bea@example.com")
	a.must("PUT", fmt.Sprintf("/networks/%d/access", net), []any{}, nil, 200)
	e.tell()
	if b.noticed("") != "" || b.noticed("?state=done") != "" || e.subjects("bea@example.com") != before {
		t.Fatal(b.noticed(""))
	}
	for _, bad := range []map[string]any{{"digest_hour": 24}, {"digest_hour": 7}} {
		b.must("PUT", "/me/notice-settings", bad, nil, 400)
	}
}

// TestNoticeCollector: the collector stands still: those who look after the connections hear it once, and again when it is back.
func TestNoticeCollector(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	b := e.client()
	b.login("bea@example.com")
	watch := func(ago string) {
		t.Helper()
		e.exec(`INSERT INTO collector (public_key, fingerprint, seen_at) VALUES ('x', 'x', now() - $1::interval) ON CONFLICT (id) DO UPDATE SET seen_at=EXCLUDED.seen_at`, ago)
		for range 2 {
			if err := e.notices().Watch(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, c := range []struct{ ago, want string }{{"1 minute", ""}, {"11 minutes", "collector_down 2"}, {"1 hour", "collector_down 2"}, {"0 minutes", "collector_up 2, collector_down 2"}} {
		watch(c.ago)
		if got := a.noticed(""); got != c.want {
			t.Fatalf("%s: %q", c.ago, got)
		}
	}
	if b.noticed("") != "" {
		t.Fatal(b.noticed(""))
	}
}
