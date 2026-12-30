package server_test

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/collect"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/warn"
)

// landscape fills the inventory with 60 hosts in three networks and two lists.
func (e *env) landscape() {
	e.t.Helper()
	for _, q := range []string{
		`UPDATE settings SET backups=true`,
		`INSERT INTO networks (name, cidr) VALUES ('Alles', '10.0.0.0/8'), ('Netz 1', '10.1.0.0/16'), ('Netz 2', '10.2.0.0/16')`,
		`INSERT INTO host_lists (name) VALUES ('Liste 1'), ('Liste 2')`,
		`INSERT INTO hosts (name, address, ip, tags) SELECT 'server' || n, 'server' || n || '.example.com', CASE WHEN n % 4 = 3 THEN NULL WHEN n % 4 = 0 THEN '192.0.2.1'::inet + n ELSE ('10.' || n % 4 || '.0.' || n + 1)::inet END, ARRAY['tag' || n % 3] FROM generate_series(1, 60) n`,
		`INSERT INTO host_list_members (list_id, host_id) SELECT l.id, h.id FROM hosts h JOIN host_lists l ON h.id % (l.id + 1) = 0`,
		`UPDATE hosts SET deleted_at=now() WHERE name IN ('server59', 'server60')`,
		`UPDATE host_checks SET state=(ARRAY['ok','partial','unreachable','new'])[host_id % 4 + 1], os=CASE WHEN host_id % 5 > 0 THEN 'Linux ' || host_id % 5 ELSE '' END, os_product='debian', os_version=(host_id % 4 + 1)::text,
			updates=CASE WHEN host_id % 6 > 0 THEN host_id % 3 * 2 END, security=CASE WHEN host_id % 6 > 1 THEN host_id % 3 END`,
		`INSERT INTO host_updates (host_id, name, installed, available, kind, since) SELECT h.id, 'paket' || n, '1', '2.' || h.id % 7, (ARRAY['normal','security','held','held_security'])[h.id % 4 + 1], '2027-01-01'::timestamptz + h.id * interval '1 day' FROM hosts h, generate_series(1, 5) n WHERE h.id % n = 0`,
		`UPDATE host_health SET level=host_id % 4, unknown=CASE WHEN host_id % 8 = 0 THEN '{old}'::text[] ELSE '{}' END`,
		`INSERT INTO warnings (host_id, rule, subject, since, value, level, raised_at, resolved_at) SELECT h.id, (ARRAY['disk','security','reboot'])[n], '/x', now(), 90, h.id % 3 + 1, now(), CASE WHEN h.id % 9 = 0 THEN now() END FROM hosts h, generate_series(1, 3) n WHERE h.id % n = 0`,
		`INSERT INTO product_releases (product, release, position, ended, ends_on, latest) SELECT p, n::text, n, false, (ARRAY[current_date - 5, current_date + 20, current_date + 400, NULL])[n], '9' FROM unnest('{debian,wordpress,mariadb}'::text[]) p, generate_series(1, 4) n`,
		`INSERT INTO sites (host_id, server, name, kind, version, tls, cert_until, gone_at) SELECT h.id, 'nginx', 'www' || n || '.kunde' || h.id || '.example.com', (ARRAY['wordpress','php'])[n], h.id % 5 || '.1', h.id % 5 > 0, CASE h.id % 5 WHEN 1 THEN now() - interval '3 days' WHEN 2 THEN now() + interval '20 days' WHEN 3 THEN now() + interval '80 days' END, CASE WHEN h.id % 10 = 0 THEN now() END FROM hosts h, generate_series(1, 2) n`,
		`INSERT INTO apps (host_id, name, version, source, product) SELECT h.id, (ARRAY['MariaDB','nginx'])[n], h.id % 5 || '.2', (ARRAY['other','package'])[n], (ARRAY['mariadb',''])[n] FROM hosts h, generate_series(1, 2) n`,
		`INSERT INTO host_packages (host_id, system, packages, hash, compared_at, flaws_fixed) SELECT id, 'Debian:13', '[]', '', CASE WHEN id % 5 > 1 THEN now() END, id % 3 FROM hosts WHERE id % 7 > 0`,
		`INSERT INTO wordpress_installs (host_id, directory, extensions, hash, compared_at) SELECT host_id, '', '[]', '', CASE WHEN host_id % 4 > 0 THEN now() END FROM sites WHERE kind='wordpress'`,
		`INSERT INTO wordpress_flaws (host_id, directory, kind, slug, flaw, name, version, fixed, upto) SELECT host_id, '', 'plugin', 'p', 'CVE-2099-0001', 'P', '1', '', '' FROM wordpress_installs WHERE host_id % 3 = 0`,
		`INSERT INTO host_doors (host_id, kind, ident, account, origin, accepted_at, gone_at) SELECT h.id, k, k || n, 'konto' || n, 'new', CASE WHEN h.id % 3 > 0 THEN now() END, CASE WHEN h.id % 11 = n THEN now() END FROM hosts h, unnest('{admin,key,job}'::text[]) k, generate_series(1, 2) n WHERE h.id % 5 > 0`,
		`INSERT INTO host_backups (host_id, covers_id, kind, path, state, hours, read_at) SELECT h.id, h.id, k, k || n, (ARRAY['ok','late','failed','unread','ok'])[h.id % 5 + 1], 26, now() - h.id % 3 * interval '2 days' FROM hosts h, unnest('{files,job}'::text[]) k, generate_series(1, 2) n WHERE h.id % 4 > 0`,
		`INSERT INTO images (name, digest) VALUES ('a/b:1', 'sha256:1')`,
		`INSERT INTO containers (host_id, engine, name, number, state, image, image_digests, project, risks, os_name, os_id, os_version, product, packages, compared_at, flaws_fixed) SELECT h.id, 'docker', 'dienst' || h.id, h.id::text, (ARRAY['running','exited','dead','restarting'])[h.id % 4 + 1], CASE WHEN h.id % 3 = 0 THEN 'a/b:1' ELSE 'c/d' END,
			ARRAY['a/b@sha256:' || h.id % 2], CASE WHEN h.id % 2 = 0 THEN 'projekt' ELSE '' END, CASE WHEN h.id % 7 = 0 THEN 'socket' ELSE '' END, 'Debian', 'debian', h.id % 5::text, 'debian', 10, CASE WHEN h.id % 5 > 1 THEN now() END, h.id % 3 FROM hosts h`,
	} {
		e.exec(strings.Replace(q, `h.id % 5::text`, `(h.id % 5)::text`, 1))
	}
}

var countedBy = map[string][]string{
	"hosts": {"level", "state", "os", "support", "updates", "flaws", "tag", "network", "list"}, "sites": {"kind", "support", "certificate", "core", "flaws", "network", "list"}, "apps": {"name", "support", "network", "list"},
	"containers": {"state", "image_state", "flaws", "risk", "project", "support", "network", "list"}, "warnings": {"rule", "level", "network", "list"},
	"doors": {"kind", "state", "account", "network", "list"}, "backups": {"kind", "state", "network", "list"},
}

// TestCounts: every number is the length of the list it leads to, for
// everybody, and nobody learns more from a number than from the list.
func TestCounts(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	e.landscape()
	net := e.count(`SELECT id::int FROM networks WHERE name='Netz 1'`)
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", net), "inventory.view", "warnings.view", "doors.view", "backups.view")
	c := e.member(a, "cem@example.com", fmt.Sprintf("/networks/%d", e.count(`SELECT id::int FROM networks WHERE name='Netz 2'`)), "inventory.view")
	total := func(who *client, kind, query string) int {
		var p struct{ Total int }
		who.must("GET", "/"+kind+"?"+query, nil, &p, 200)
		return p.Total
	}
	numbers := 0
	for name, who := range map[string]*client{"all rights": a, "one network": b} {
		for kind, list := range countedBy {
			for _, by := range list {
				for _, more := range []string{"", "q=server1", "network=" + fmt.Sprint(net)} {
					if kind == "warnings" && strings.HasPrefix(more, "q=") {
						more = "rule=disk"
					}
					if by == "network" && strings.HasPrefix(more, "network") {
						continue
					}
					var s inventory.Shares
					who.must("GET", "/"+kind+"/counts?by="+by+"&"+more, nil, &s, 200)
					if s.Total != total(who, kind, more) || len(s.Items) == 0 && s.Total > 0 && by != "core" && by != "project" && by != "list" {
						t.Errorf("%s: %s by %s with %q: %d, %+v", name, kind, by, more, s.Total, s.Items)
					}
					for _, x := range s.Items {
						numbers++
						if got := total(who, kind, more+"&"+url.Values{by: {x.Value}}.Encode()); got != x.Count {
							t.Errorf("%s: %s by %s with %q: %s has %d, the list %d", name, kind, by, more, x.Value, x.Count, got)
						}
					}
				}
			}
		}
	}
	if numbers < 200 {
		t.Errorf("only %d numbers compared", numbers)
	}
	var s inventory.Shares
	b.must("GET", "/hosts/counts?by=network", nil, &s, 200)
	if len(s.Items) != 1 || s.Items[0].Label != "Netz 1 (10.1.0.0/16)" { // the network around it is not hers
		t.Errorf("networks: %+v", s.Items)
	}
	c.must("GET", "/hosts/counts?by=level", nil, &s, 200)
	if len(s.Items) != 0 {
		t.Errorf("levels without the right: %+v", s.Items)
	}
	c.must("GET", "/warnings/counts?by=rule", nil, nil, 403)
	c.must("GET", "/warnings/history", nil, nil, 403)
	c.must("GET", "/warnings/export.csv", nil, nil, 403)
	d := e.client()
	d.login("dora@example.com")
	for _, p := range []string{"/hosts/counts?by=os", "/sites/counts?by=kind", "/updates", "/changes", "/calendar?from=2027-01-01&to=2027-01-02", "/search?q=server", "/sites/export.csv", "/updates/export.csv", "/changes/export.csv"} {
		d.must("GET", p, nil, nil, 403)
	}
	for _, p := range []string{"/hosts/counts", "/hosts/counts?by=name", "/sites/counts?by=os", "/hosts/counts?by=os&level=x", "/hosts?updates=x", "/sites?expires=x", "/warnings?level=x", "/warnings/history?days=0", "/warnings/history?days=367", "/warnings/history?days=x",
		"/updates?sort=x", "/updates?kind=x", "/updates?limit=7", "/updates?limit=100000", "/sites?limit=100000", "/changes?from=x", "/changes?before=x", "/calendar", "/calendar?from=2027-02-01&to=2027-01-01", "/calendar?from=1980-01-01&to=2027-01-01", "/search", "/search?q=a"} {
		a.must("GET", p, nil, nil, 400)
	}
}

// TestUpdates: what is missing, by package, from the report of a host to the list.
func TestUpdates(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	h1, h2 := a.add("/hosts", host("eins", "10.1.0.1")), a.add("/hosts", host("zwei", "10.2.0.1"))
	net := a.add("/networks", map[string]any{"name": "Netz", "cidr": "10.1.0.0/16"})
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", net), "inventory.view")
	row := func(name, kind, installed, available string) probe.Row {
		return probe.Row{"name": name, "kind": kind, "installed": installed, "available": available}
	}
	report := func(id int64, unread map[string]string, rows ...probe.Row) {
		t.Helper()
		v := probe.Values{"lists": "ok", "manager": "apt"}
		if unread == nil {
			unread = map[string]string{}
			security := 0
			for _, r := range rows {
				if strings.HasSuffix(r["kind"].(string), "security") {
					security++
				}
			}
			v["packages"], v["updates"], v["security"], v["security_known"] = rows, int64(len(rows)), int64(security), "yes"
		}
		if err := collect.Store(t.Context(), e.pool, id, probe.Result{Module: "updates", Values: v, Unread: unread}); err != nil {
			t.Fatal(err)
		}
	}
	list := func(c *client, query string) string {
		var p inventory.ItemPage[inventory.Update]
		c.must("GET", "/updates"+query, nil, &p, 200)
		out := []string{}
		for _, x := range p.Items {
			out = append(out, fmt.Sprintf("%s %d/%d/%d %s", x.Name, x.Hosts, x.Security, x.Held, strings.Join(x.Available, "+")))
		}
		if p.Total != len(p.Items) {
			t.Errorf("%s: %d of %d", query, len(p.Items), p.Total)
		}
		return strings.Join(out, ", ")
	}
	report(h1, nil, row("openssl", "security", "3.1", "3.2"), row("curl", "normal", "8", "9"), row("curl", "normal", "7", "9"), row("linux", "held", "6", "7"))
	report(h2, nil, row("openssl", "security", "3.0", "3.3"))
	e.exec(`UPDATE host_updates SET since='2027-01-01' WHERE name='openssl' AND host_id=$1`, h1)
	for q, want := range map[string]string{"": "openssl 2/2/0 3.3+3.2, curl 1/0/0 9, linux 1/0/1 7", "?kind=security": "openssl 2/2/0 3.3+3.2", "?kind=held": "linux 1/0/1 7", "?kind=normal&sort=-name": "linux 1/0/1 7, curl 1/0/0 9", "?q=SSL": "openssl 2/2/0 3.3+3.2", "?sort=since&q=openssl": "openssl 2/2/0 3.3+3.2",
		fmt.Sprintf("?network=%d", net): "curl 1/0/0 9, linux 1/0/1 7, openssl 1/1/0 3.2", "?q=100%25": ""} {
		if got := list(a, q); got != want {
			t.Errorf("updates%s: %q, want %q", q, got, want)
		}
	}
	if got := list(b, ""); got != "curl 1/0/0 9, linux 1/0/1 7, openssl 1/1/0 3.2" {
		t.Errorf("of one network: %q", got)
	}
	for q, want := range map[string]string{"?update=openssl": "eins zwei", "?update=curl": "eins", "?updates=security": "eins zwei", "?updates=none": "", "?updates=unknown": "", "?sort=-updates": "eins zwei"} {
		if got := a.names(q); got != want {
			t.Errorf("hosts%s: %q, want %q", q, got, want)
		}
	}
	// not readable: the last known stays. A newer version offered: still missing since then. Installed: gone.
	report(h1, map[string]string{"packages": "needs_root", "updates": "needs_root"})
	if got := list(b, ""); !strings.Contains(got, "curl") {
		t.Errorf("not readable: %q", got)
	}
	report(h1, nil, row("openssl", "security", "3.1", "3.4"))
	if got := list(b, ""); got != "openssl 1/1/0 3.4" || e.count(`SELECT count(*)::int FROM host_updates WHERE host_id=$1 AND since='2027-01-01'`, h1) != 1 {
		t.Errorf("after an update: %q", got)
	}
	if h := a.host(h1); h.Updates == nil || *h.Updates != 1 || h.Security == nil || *h.Security != 1 {
		t.Errorf("%+v", h)
	}
	report(h1, nil)
	if got := a.names("?updates=none"); got != "eins" {
		t.Errorf("without missing updates: %q", got)
	}
}

// TestHistory: the levels of the past days, from the periods of each host.
func TestHistory(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	h1, h2 := a.add("/hosts", host("eins", "10.1.0.1")), a.add("/hosts", host("zwei", "10.2.0.1"))
	net := a.add("/networks", map[string]any{"name": "Netz", "cidr": "10.1.0.0/16"})
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", net), "inventory.view", "warnings.view")
	history := func(c *client, query string) string {
		var l []warn.Day
		c.must("GET", "/warnings/history"+query, nil, &l, 200)
		out := []string{}
		for i, d := range l {
			if want := time.Now().UTC().AddDate(0, 0, i-len(l)+1).Format(time.DateOnly); d.Day != want {
				t.Errorf("day %s, want %s", d.Day, want)
			}
			out = append(out, fmt.Sprintf("%d%d%d%d%d", d.Unknown, d.OK, d.Soft, d.Hard, d.Critical))
		}
		return strings.Join(out, " ")
	}
	if got := history(a, ""); got != "20000" { // both new today
		t.Errorf("at the start: %s", got)
	}
	e.exec(`UPDATE host_health SET level=2, unknown='{}' WHERE host_id=$1`, h1)
	e.exec(`UPDATE host_health SET unknown='{old}' WHERE host_id=$1`, h2) // another reason, the same level
	if got := history(a, ""); got != "10010" || e.count(`SELECT count(*)::int FROM level_history WHERE host_id=$1`, h2) != 1 {
		t.Errorf("after a change: %s", got)
	}
	e.exec(`DELETE FROM level_history`)
	e.exec(`INSERT INTO level_history (host_id, level, from_at, until_at) VALUES ($1, 0, now() - interval '6 days', now() - interval '3 days'), ($1, 3, now() - interval '3 days', now() - interval '3 days' + interval '1 second'), ($1, 1, now() - interval '3 days' + interval '1 second', NULL), ($2, -1, now() - interval '1 day', NULL)`, h1, h2)
	for _, x := range []struct {
		c           *client
		query, want string
	}{{a, "", "01000 01000 01000 00100 00100 10100 10100"}, {a, "?days=2", "10100 10100"}, {a, "?days=5", "01000 00100 00100 10100 10100"}, {b, "", "01000 01000 01000 00100 00100 00100 00100"}, {a, fmt.Sprintf("?network=%d&days=1", net), "00100"}} {
		if got := history(x.c, x.query); got != x.want {
			t.Errorf("history%s: %s, want %s", x.query, got, x.want)
		}
	}
	a.must("POST", "/hosts/change", map[string]any{"ids": []int64{h1}, "trash": true}, nil, 200)
	if got := history(b, ""); got != "00000" {
		t.Errorf("a host in the trash: %s", got)
	}
}

// TestCalendarChangesSearch: what ends when, what has changed, and one field for everything.
func TestCalendarChangesSearch(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	e.landscape()
	net := e.count(`SELECT id::int FROM networks WHERE name='Netz 1'`)
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", net), "inventory.view")
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	for name, who := range map[string]*client{"all rights": a, "one network": b} {
		var l []inventory.Expiry
		who.must("GET", "/calendar?from="+day(-10)+"&to="+day(90), nil, &l, 200)
		kinds := map[string]int{}
		for _, x := range l {
			kinds[x.Kind]++
			// every number leads to exactly these
			path := map[string]string{"certificate": "/sites?expires=" + x.Day, "hosts": "/hosts?expires=" + x.Day + "&os=" + url.QueryEscape(cmp.Or(x.Name, "none")),
				"apps": "/apps?expires=" + x.Day + "&name=" + url.QueryEscape(x.Name), "containers": "/containers?expires=" + x.Day + "&os=" + url.QueryEscape(x.Name)}[x.Kind]
			var page struct{ Total int }
			if who.must("GET", path, nil, &page, 200); page.Total != x.Count {
				t.Errorf("%s: %+v, but %s has %d", name, x, path, page.Total)
			}
		}
		if kinds["certificate"] != 3 || kinds["hosts"] == 0 || kinds["apps"] != 2 || kinds["containers"] != 2 || !slices.IsSortedFunc(l, func(a, b inventory.Expiry) int { return strings.Compare(a.Day, b.Day) }) {
			t.Errorf("%s: %v %+v", name, kinds, l)
		}
	}
	// the day is that of the person
	e.exec(`UPDATE sites SET cert_until='2027-06-01 23:30:00Z' WHERE id=(SELECT min(id) FROM sites WHERE gone_at IS NULL)`)
	e.exec(`UPDATE users SET time_zone='Europe/Vienna' WHERE email='anna@example.com' OR id=1`)
	if got := len(a.sites("?expires=2027-06-02")); got != 1 {
		t.Errorf("in the night to June 2 in Vienna: %d", got)
	}
	e.exec(`UPDATE users SET time_zone=''`)

	h1 := e.count(`SELECT min(id)::int FROM hosts WHERE ip <<= '10.1.0.0/16' AND deleted_at IS NULL`)
	h2 := e.count(`SELECT min(id)::int FROM hosts WHERE ip <<= '10.2.0.0/16' AND deleted_at IS NULL`)
	e.exec(`INSERT INTO host_changes (host_id, module, field, old, new, at) SELECT CASE WHEN n % 2 = 0 THEN $1::bigint ELSE $2 END, CASE WHEN n > 60 THEN 'system' ELSE 'updates' END, 'kernel', '"=1"', '"2"', now() - interval '1 day' * (100 - n) FROM generate_series(1, 100) n`, h1, h2)
	changes := func(c *client, query string) []inventory.HostChange {
		var l []inventory.HostChange
		c.must("GET", "/changes"+query, nil, &l, 200)
		return l
	}
	l := changes(a, "")
	if len(l) != 50 || l[0].Host.ID != int64(h1) || string(l[0].New) != `"2"` || l[0].ID <= l[1].ID {
		t.Fatalf("changes: %d %+v", len(l), l[0])
	}
	if more := changes(a, fmt.Sprintf("?before=%d", l[49].ID)); len(more) != 50 || more[0].ID >= l[49].ID {
		t.Errorf("the next page: %d", len(more))
	}
	for q, want := range map[string]int{"?module=system": 40, "?module=system&field=kernel": 40, "?field=x": 0, "?from=" + day(-9): 10, "?to=" + day(-95) + "&module=updates": 5, fmt.Sprintf("?host=%d&from=%s&to=%s", h1, day(-3), day(0)): 2, "?q=gibtesnicht": 0} {
		if got := len(changes(a, q)); got != want {
			t.Errorf("changes%s: %d, want %d", q, got, want)
		}
	}
	for _, x := range changes(b, "") {
		if x.Host.ID != int64(h1) {
			t.Fatalf("a change of a host she does not see: %+v", x)
		}
	}
	if n := len(changes(b, fmt.Sprintf("?host=%d", h2))); n != 0 {
		t.Errorf("changes of a hidden host: %d", n)
	}

	a.add("/contacts", map[string]any{"kind": "person", "name": "Serverin Beispiel", "email": "s@example.com"})
	find := func(c *client, q string) map[string]int {
		var l []inventory.Hits
		c.must("GET", "/search?q="+url.QueryEscape(q), nil, &l, 200)
		out := map[string]int{}
		for _, x := range l {
			out[x.Kind] = x.Total
			if len(x.Items) != min(x.Total, 8) {
				t.Errorf("%s in %s: %d of %d", q, x.Kind, len(x.Items), x.Total)
			}
		}
		return out
	}
	for q, want := range map[string]string{"server": "map[contacts:1 hosts:58]", "paket2": "map[updates:1]", "kunde1.example": "map[sites:2]", "10.1.": "map[hosts:15 networks:1]", "netz 10.1.0": "map[networks:1]", "liste": "map[lists:2]", "maria": "map[apps:58]", "dienst7": "map[containers:1]", "%%": "map[]"} {
		if got := fmt.Sprint(find(a, q)); got != want {
			t.Errorf("search %q: %s, want %s", q, got, want)
		}
	}
	for q, want := range map[string]string{"server": "map[hosts:15]", "netz": "map[networks:1]", "liste": "map[]", "maria": "map[apps:15]", "paket5": "map[updates:1]"} {
		if got := fmt.Sprint(find(b, q)); got != want {
			t.Errorf("search %q in one network: %s, want %s", q, got, want)
		}
	}
	var hits []inventory.Hits
	b.must("GET", "/search?q=paket5", nil, &hits, 200)
	if n := e.count(`SELECT count(*)::int FROM host_updates u JOIN hosts h ON h.id=u.host_id WHERE u.name='paket5' AND h.ip <<= '10.1.0.0/16' AND h.deleted_at IS NULL`); hits[0].Items[0].Detail != fmt.Sprint(n) {
		t.Errorf("hosts without the update: %+v, want %d", hits, n)
	}
}

// TestExports: the tables have what the list has, nothing in them is a formula, and the log knows of it.
func TestExports(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	e.landscape()
	net := e.count(`SELECT id::int FROM networks WHERE name='Netz 1'`)
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", net), "inventory.view", "warnings.view")
	e.exec(`UPDATE sites SET name='=evil' WHERE id=(SELECT min(w.id) FROM sites w JOIN hosts h ON h.id=w.host_id WHERE h.ip <<= '10.1.0.0/16')`)
	e.exec(`INSERT INTO host_changes (host_id, module, field, old, new) SELECT id, 'system', 'kernel', '"=1"', '["x"]' FROM hosts`)
	table := func(c *client, path string) [][]string {
		t.Helper()
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1"+path, nil)
		res, err := c.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/csv") {
			t.Fatalf("%s: %d %s", path, res.StatusCode, b)
		}
		l, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(b), "\ufeff"))).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range l[0] {
			if h == "" {
				t.Errorf("%s: a column without a name: %q", path, l[0])
			}
		}
		for _, r := range l {
			for _, x := range r {
				if x != "" && strings.ContainsRune("=+-@", rune(x[0])) {
					t.Errorf("%s: a formula: %q", path, x)
				}
			}
		}
		return l
	}
	for _, kind := range []string{"hosts", "sites", "apps", "containers", "warnings", "updates"} {
		for name, who := range map[string]*client{"all rights": a, "one network": b} {
			var p struct{ Total int }
			who.must("GET", "/"+kind, nil, &p, 200)
			if l := table(who, "/"+kind+"/export.csv"); len(l) != p.Total+1 || p.Total == 0 {
				t.Errorf("%s, %s: %d rows, the list has %d", name, kind, len(l)-1, p.Total)
			}
		}
	}
	if l := table(b, "/changes/export.csv"); len(l) != 16 || l[1][3] != "'=1" || l[1][4] != `["x"]` || l[1][2] == "system.kernel" {
		t.Errorf("changes: %d %q", len(l), l[1])
	}
	if l := table(a, "/sites/export.csv?kind=wordpress&certificate=expired"); len(l) < 2 || l[1][2] != "WordPress" {
		t.Errorf("with a filter: %q", l)
	}
	if n := e.count(`SELECT count(*)::int FROM audit_log WHERE action='export.list'`); n != 12 { // the hosts have their own entry
		t.Errorf("%d entries in the log", n)
	}
}

// TestChangeDuties: one responsibility on several websites at once.
func TestChangeDuties(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	e.landscape()
	net := e.count(`SELECT id::int FROM networks WHERE name='Netz 1'`)
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", net), "inventory.view", "inventory.edit", "inventory.contacts.read")
	c := e.member(a, "cem@example.com", fmt.Sprintf("/networks/%d", e.count(`SELECT id::int FROM networks WHERE name='Netz 2'`)), "inventory.view", "inventory.edit")
	who := a.add("/contacts", map[string]any{"kind": "person", "name": "Person", "email": "p@example.com"})
	other := a.add("/contacts", map[string]any{"kind": "person", "name": "Andere", "email": "a@example.com"})
	mine := b.sites(fmt.Sprintf("?network=%d", net))
	ids := []int64{mine[0].ID, mine[1].ID, mine[2].ID}
	hidden := int64(e.count(`SELECT min(w.id)::int FROM sites w JOIN hosts h ON h.id=w.host_id WHERE h.ip <<= '10.2.0.0/16' AND w.gone_at IS NULL`))
	change := func(ids []int64, contact int64, remove bool) map[string]any {
		return map[string]any{"ids": ids, "duty": "technical", "contact_id": contact, "remove": remove}
	}
	a.must("PUT", fmt.Sprintf("/sites/%d/duties", ids[0]), []map[string]any{{"duty": "privacy", "contact_id": other}}, nil, 200)
	b.must("POST", "/sites/duties", change(ids, who, false), nil, 200)
	b.must("POST", "/sites/duties", change(ids, who, false), nil, 200) // once more changes nothing
	if n := e.count(`SELECT count(*)::int FROM duties WHERE site_id IS NOT NULL`); n != 4 {
		t.Errorf("%d entries", n)
	}
	b.must("POST", "/sites/duties", change(append(slices.Clone(ids), hidden), who, true), nil, 404) // all or none
	c.must("POST", "/sites/duties", change([]int64{hidden}, who, false), nil, 403)                  // who may not see the people changes none
	b.must("POST", "/sites/duties", change(ids, 9999, false), nil, 400)
	b.must("POST", "/sites/duties", change(nil, who, false), nil, 400)
	b.must("POST", "/sites/duties", map[string]any{"ids": ids, "duty": "x", "contact_id": who}, nil, 400)
	if n := e.count(`SELECT count(*)::int FROM duties WHERE site_id IS NOT NULL`); n != 4 {
		t.Errorf("%d entries after what was refused", n)
	}
	b.must("POST", "/sites/duties", change(ids, who, true), nil, 200)
	if n := e.count(`SELECT count(*)::int FROM duties WHERE site_id IS NOT NULL AND duty='privacy'`); n != 1 || e.count(`SELECT count(*)::int FROM audit_log WHERE action='duty.save' AND entity='site'`) != 7 {
		t.Errorf("the other one: %d, %d entries in the log", n, e.count(`SELECT count(*)::int FROM audit_log WHERE action='duty.save' AND entity='site'`))
	}
	// sees everything, may change only one network: a mixed selection changes nothing
	see := a.add("/roles", map[string]any{"name": "alles sehen", "perms": []string{"inventory.view", "inventory.contacts.read"}})
	a.must("PUT", fmt.Sprintf("/users/%d", e.count(`SELECT id::int FROM users WHERE email='bea@example.com'`)), map[string]any{"name": "bea", "roles": []int64{see}}, nil, 200)
	b.must("POST", "/sites/duties", change(append(slices.Clone(ids), hidden), who, false), nil, 403)
	if n := e.count(`SELECT count(*)::int FROM duties WHERE site_id IS NOT NULL`); n != 1 {
		t.Errorf("%d entries after a selection with something that may not be changed", n)
	}
}
