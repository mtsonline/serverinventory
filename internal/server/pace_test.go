package server_test

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
)

// TestPace measures the answers with 10,000 hosts. Only with
// SI_TEST_PACE=200ms (the limit), because other tests running at the same
// time falsify the times.
func TestPace(t *testing.T) {
	if os.Getenv("SI_TEST_PACE") == "" {
		t.Skip("SI_TEST_PACE is not set")
	}
	limit, err := time.ParseDuration(os.Getenv("SI_TEST_PACE"))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	a := e.admin()
	for _, q := range []string{
		`INSERT INTO networks (name, cidr) SELECT 'Netz ' || n, ('10.' || n || '.0.0/16')::cidr FROM generate_series(0, 39) n`,
		`INSERT INTO networks (name, cidr) SELECT 'Teil ' || n || '.' || m, ('10.' || n || '.' || m || '.0/24')::cidr FROM generate_series(0, 39) n, generate_series(0, 3) m`,
		`INSERT INTO host_lists (name) SELECT 'Liste ' || n FROM generate_series(1, 50) n`,
		`INSERT INTO hosts (name, address, ip, description, tags) SELECT 'server' || n || '.example.com', 'server' || n || '.example.com', ('10.' || n / 250 || '.' || n % 4 || '.' || n % 250 + 1)::inet,
			'Beschreibung Nummer ' || n, ARRAY['tag' || n % 20, CASE WHEN n % 3 = 0 THEN 'prod' ELSE 'test' END] FROM generate_series(0, 9999) n`,
		`INSERT INTO host_list_members (list_id, host_id) SELECT l.id, h.id FROM hosts h JOIN host_lists l ON (h.id + l.id) % 25 = 0`,
		`INSERT INTO contacts (kind, name, email) SELECT 'person', 'Person ' || n, 'p' || n || '@example.com' FROM generate_series(1, 200) n`,
		`INSERT INTO comments (host_id, body, author_id) SELECT id, 'Kommentar', 1 FROM hosts WHERE id % 2 = 0`,
		`UPDATE host_checks SET state=(ARRAY['ok','ok','ok','partial','unreachable','key_new','login_failed'])[host_id % 7 + 1], os='Linux ' || host_id % 12, next_at=now() + interval '1 day', finished_at=now(), ok_at=now()`,
		`INSERT INTO host_results (host_id, module, data) SELECT id, 'system', jsonb_build_object('os_name', 'Linux ' || id % 12, 'addresses', jsonb_build_array(jsonb_build_object('interface', 'eth0', 'address', host(ip) || '/24'))) FROM hosts`,
		`INSERT INTO host_keys (host_id, key_type, public_key, fingerprint, state) SELECT id, 'ssh-ed25519', '', 'SHA256:' || id, CASE WHEN id % 7 = 5 THEN 'new' ELSE 'trusted' END FROM hosts`,
		`INSERT INTO host_changes (host_id, module, field, old, new) SELECT h.id, 'system', 'kernel', '"a"', '"b"' FROM hosts h, generate_series(1, 10)`,
		// three folders on every server, one more on a list; every tenth has changes
		`INSERT INTO watches (path, content, level, hours) VALUES ('/etc', true, 3, 6), ('/usr/bin', true, 2, 24), ('/srv/www', false, 1, 6)`,
		`INSERT INTO watches (list_id, path, content, level, hours) SELECT id, '/opt', true, 2, 6 FROM host_lists WHERE id % 5 = 0`,
		`UPDATE host_folders SET state=CASE WHEN id % 50 = 0 THEN 'unread' ELSE 'ok' END, base=decode(repeat('00', 2000), 'hex'), latest=decode(repeat('00', 2000), 'hex'), entries=id % 5000, read_at=now(), tried_at=now(), base_at=now(), seq=id,
			added=CASE WHEN id % 10 = 0 THEN 5 ELSE 0 END, since=CASE WHEN id % 10 = 0 THEN now() END`,
		`INSERT INTO folder_changes (folder_id, path, kind, new) SELECT id, 'datei' || n, 'new', '{"k":"file"}' FROM host_folders, generate_series(1, 5) n WHERE added > 0`,
		`INSERT INTO found_hosts (ip, ports) SELECT ('10.' || n / 250 || '.200.' || n % 250 + 1)::inet, '{22}' FROM generate_series(0, 2999) n`,
		`UPDATE host_health SET level=host_id % 4, unknown=CASE WHEN host_id % 5 = 0 THEN '{old}'::text[] ELSE '{}' END, judged_at=now(), due_at=now() + interval '1 day'`,
		`INSERT INTO warnings (host_id, rule, subject, since, value, detail, seen, level, raised_at, resolved_at) SELECT h.id, 'disk', '/' || n, now(), 90, '{"free": 1}', '{}', h.id % 3 + 1, now(), CASE WHEN n > 3 THEN now() END FROM hosts h, generate_series(1, 6) n`,
		`INSERT INTO warning_events (warning_id, kind, level, told_at) SELECT id, 'raised', level, now() FROM warnings`,
		`INSERT INTO notices (user_id, event_id, level, app, push, mail) SELECT 1, id, level, true, false, 'off' FROM warning_events`,
		`INSERT INTO product_releases (product, release, position, ended, ends_on, latest) SELECT p, n::text, 30 - n, n < 10, current_date + (n - 10) * 60, n || '.9' FROM unnest('{mariadb,nodejs,wordpress,php}'::text[]) p, generate_series(1, 30) n`,
		`INSERT INTO sites (host_id, server, name, kind, version, running, directory, tls, cert_until) SELECT h.id, 'nginx', 'www' || n || '.kunde' || h.id || '.example.com', (ARRAY['wordpress','html','php','proxy'])[n], CASE WHEN n = 1 THEN h.id % 30 || '.1' ELSE '' END, true, '/srv/' || n, true, now() + h.id % 100 * interval '1 day' FROM hosts h, generate_series(1, 4) n`,
		`INSERT INTO apps (host_id, name, version, source, running, product) SELECT h.id, (ARRAY['MariaDB','Node.js','nginx','PHP','OpenSSH-Server','Postfix'])[n], h.id % 30 || '.' || n, CASE WHEN n > 2 THEN 'package' ELSE 'other' END, true, (ARRAY['mariadb','nodejs','','php','',''])[n] FROM hosts h, generate_series(1, 6) n`,
		`INSERT INTO host_results (host_id, module, data) SELECT id, 'wordpress', jsonb_build_object('installs', jsonb_build_array(jsonb_build_object('directory', '/srv/1', 'core', CASE WHEN id % 9 = 0 THEN 'changed' ELSE 'ok' END))) FROM hosts`,
		`INSERT INTO host_packages (host_id, system, packages, hash, compared_at, flaws_fixed, flaws_open) SELECT h.id, 'Debian:13', p.list, 'x', CASE WHEN h.id % 11 > 0 THEN now() END, h.id % 90, 40
			FROM hosts h, (SELECT jsonb_agg(jsonb_build_array('paket-' || n, '1.' || n, 'quelle-' || n, '1.' || n, '')) list FROM generate_series(1, 600) n) p`,
		`INSERT INTO host_flaws (host_id, flaw, source, packages, version, fixed, paid, advisory) SELECT h.id, 'CVE-2099-' || lpad((h.id % 40 * 10 + n)::text, 4, '0'), 'quelle-' || n, ARRAY['paket-' || n], '1', CASE WHEN n % 2 = 0 THEN '2' ELSE '' END, false, '' FROM hosts h, generate_series(1, 80) n`,
		`INSERT INTO wordpress_installs (host_id, directory, extensions, hash, compared_at) SELECT id, '/srv/1', '[]', 'x', CASE WHEN id % 9 > 0 THEN now() END FROM hosts`,
		`INSERT INTO wordpress_flaws (host_id, directory, kind, slug, flaw, name, version, fixed, upto) SELECT h.id, '/srv/1', 'plugin', 'p' || n, 'CVE-2099-' || lpad((h.id % 500 + n)::text, 4, '0'), 'P', '1', '2', '' FROM hosts h, generate_series(1, 5) n WHERE h.id % 3 = 0`,
		`INSERT INTO host_doors (host_id, kind, ident, account, name, what, file, origin, accepted_at, gone_at) SELECT h.id, k, k || n, 'konto' || n, 'name ' || n || ' ' || h.id % 100, 'SHA256:' || h.id % 1000 || n, '/etc/x', 'new', CASE WHEN h.id % 50 > 0 THEN now() END, CASE WHEN n = 5 THEN now() END
			FROM hosts h, unnest('{admin,key,job}'::text[]) k, generate_series(1, 5) n`,
		`INSERT INTO door_reads (host_id, kind, whole) SELECT h.id, k, true FROM hosts h, unnest('{admin,key,job}'::text[]) k`,
		`INSERT INTO backup_places (kind, path, pattern, bytes) VALUES ('files', '/backup', '*.gz', 1), ('folders', '/backup', '', 1)`,
		`INSERT INTO host_backups (host_id, covers_id, kind, path) SELECT h.id, h.id, 'job', 'backup-' || n || '.service' FROM hosts h, generate_series(1, 3) n`,
		`UPDATE host_backups SET state=(ARRAY['ok','ok','ok','late','failed'])[id % 5 + 1], last_at=now() - id % 90 * interval '1 hour', read_at=now(), last_name='name ' || id % 1000`,
		`INSERT INTO images (name, digest) SELECT 'firma/dienst' || n || ':1', 'sha256:' || n FROM generate_series(1, 300) n`,
		`INSERT INTO containers (host_id, engine, name, number, state, health, image, image_digests, project, restart_marks, risks, os_name, os_id, os_version, product, packages, compared_at)
			SELECT h.id, 'docker', 'dienst-' || n, h.id || '-' || n, (ARRAY['running','running','exited','restarting'])[(h.id + n) % 4 + 1], CASE WHEN n = 1 THEN 'unhealthy' ELSE '' END, 'firma/dienst' || h.id % 300 + 1 || ':1',
			ARRAY['firma/dienst@sha256:' || h.id % 200 + 1], 'projekt' || h.id % 50, '[[1,0],[2,5]]', CASE WHEN n = 2 THEN 'privileged' ELSE '' END, 'Debian GNU/Linux 13', 'debian', '13', 'debian', 150, CASE WHEN n < 4 THEN now() END FROM hosts h, generate_series(1, 4) n`,
		`INSERT INTO container_flaws (container_id, flaw, package, version, fixed) SELECT c.id, 'CVE-2099-' || n, 'paket' || n % 7, '1', CASE WHEN n % 2 = 0 THEN '2' ELSE '' END FROM containers c, generate_series(1, 20) n WHERE c.id % 3 > 0`,
		`UPDATE containers SET flaws_fixed=10, flaws_open=10 WHERE id % 3 > 0`,
		`INSERT INTO host_updates (host_id, name, installed, available, kind) SELECT h.id, 'paket-' || (h.id % 10 * 20 + n), '1.' || n, '2.' || h.id % 6, CASE WHEN n % 8 = 0 THEN 'security' ELSE 'normal' END FROM hosts h, generate_series(1, 40) n`,
		`UPDATE host_checks SET updates=40, security=5, os_product=(ARRAY['mariadb','php','nodejs'])[host_id % 3 + 1], os_version=(host_id % 30)::text`,
		`DELETE FROM level_history`,
		`INSERT INTO level_history (host_id, level, from_at, until_at) SELECT h.id, (h.id + n) % 5 - 1, now() - (90 - n * 6) * interval '1 day', CASE WHEN n < 15 THEN now() - (84 - n * 6) * interval '1 day' END FROM hosts h, generate_series(0, 15) n`,
		`INSERT INTO duties (contact_id, duty, host_id) SELECT (SELECT min(id) FROM contacts) + h.id % 200, 'technical', h.id FROM hosts h WHERE h.id % 2 = 0`,
		`INSERT INTO duties (contact_id, duty, network_id) SELECT (SELECT min(id) FROM contacts), 'privacy', n.id FROM networks n`,
		`INSERT INTO privacy (network_id, processing, processors) SELECT id, 'some', '[{"name": "Hoster", "service": "Betrieb", "contract": "yes"}]' FROM networks`,
		`INSERT INTO privacy (list_id, purpose, legal) SELECT id, 'Zweck ' || id % 3, '{b,f}' FROM host_lists`,
		`INSERT INTO privacy (host_id, personal) SELECT id, 'yes' FROM hosts WHERE id % 3 = 0`,
		`INSERT INTO privacy (site_id, personal, data, retention) SELECT id, 'yes', '{contact,account}', '3 Jahre' FROM sites WHERE id % 2 = 0`,
		`INSERT INTO duties (contact_id, duty, list_id) SELECT (SELECT min(id) FROM contacts) + 1, 'business', l.id FROM host_lists l`,
		`INSERT INTO sources (name, kind, path) VALUES ('Doku', 'folder', 'doku')`,
		`INSERT INTO suggestions (site_id, what, value, key) SELECT s.id, w, json_build_object('text', 'Zweck ' || s.id % 50, 'name', 'Person ' || s.id % 50, 'duty', 'technical'), sha256((w || s.id)::bytea) FROM sites s, unnest('{contact,purpose}'::text[]) w WHERE s.id % 2 = 0`,
		`INSERT INTO suggestions (host_id, what, value, key, state) SELECT h.id, 'comment', json_build_object('text', 'Notiz ' || h.id), sha256(h.id::text::bytea), (ARRAY['open','accepted','dismissed'])[h.id % 3 + 1] FROM hosts h`,
		`INSERT INTO suggestion_places (suggestion_id, source_id, file, line, excerpt) SELECT g.id, q.id, 'server/web' || n || '.md', 12, 'Ausschnitt' FROM suggestions g, sources q, generate_series(1, 2) n`,
		`ANALYZE`,
	} {
		e.exec(q)
	}
	// somebody with rights for one network and one list only
	net := e.count(`SELECT id::int FROM networks WHERE name='Netz 3'`)
	list := e.count(`SELECT id::int FROM host_lists WHERE name='Liste 7'`)
	contact := e.count(`SELECT min(id)::int FROM contacts`)
	perms := []string{"inventory.view", "connect.scan", "connect.trust", "connect.view", "warnings.view", "folders.view", "doors.view", "backups.view", "privacy.view"}
	b := e.member(a, "bea@example.com", fmt.Sprintf("/networks/%d", net), perms...)
	// her area, and some from a time when she had more rights
	e.exec(`INSERT INTO notices (user_id, event_id, level, app, push, mail) SELECT u.id, e.id, e.level, true, false, 'off' FROM warning_events e JOIN warnings w ON w.id=e.warning_id JOIN hosts h ON h.id=w.host_id, users u
		WHERE u.email='bea@example.com' AND (h.ip <<= '10.3.0.0/16' OR h.id % 10 = 0)`)
	e.exec(`INSERT INTO role_members (role_id, user_id, list_id) SELECT role_id, user_id, $1 FROM role_members WHERE network_id=$2`, list, net)
	e.exec(`UPDATE settings SET register=true, backups=true`)
	host := e.count(`SELECT id::int FROM hosts WHERE name='server800.example.com'`)
	paths := []string{
		"/hosts?limit=50", "/hosts?limit=100&sort=-updated", "/hosts?q=server77", "/hosts?q=nummer+9999", "/hosts?state=trouble&sort=os", "/hosts?os=Linux+3&sort=-checked", fmt.Sprintf("/hosts?contact=%d", contact), fmt.Sprintf("/sites?contact=%d", contact), "/hosts?contact=none", "/hosts?network=none",
		fmt.Sprintf("/hosts?network=%d", net), fmt.Sprintf("/hosts?list=%d", list), "/hosts?tag=prod&sort=address&offset=2000", "/networks", "/lists", "/tags", "/systems", "/host-keys", "/found",
		"/hosts?level=critical", "/hosts?level=warning&sort=-level", "/warnings", "/warnings?state=resolved&page=20", "/warnings?level=3&rule=disk", "/warnings/summary", "/me/notices", "/me/notices?page=40", "/me/notices/count",
		"/sites", "/sites?q=kunde77&sort=-host", "/sites?kind=wordpress&version=12", "/sites?support=ended", "/sites?core=changed", "/sites?certificate=soon&sort=certificate", "/sites?contact=none&page=400", "/site-kinds",
		"/apps", "/apps?q=maria", "/apps?name=PHP&version=12", "/apps?support=ended&sort=support", "/apps?contact=none&sort=host&page=900", "/app-versions", "/hosts?app=PHP&app_version=12", "/hosts?site=wordpress",
		"/containers", "/containers?q=dienst-3+server77", "/containers?state=restarting&sort=-host", "/containers?flaws=fixed&sort=-flaws", "/containers?flaws=unknown", "/containers?image_state=newer&page=100", "/containers?support=unknown", "/containers?risk=any", "/containers?project=projekt7",
		fmt.Sprintf("/containers/%d", e.count(`SELECT max(id)::int FROM containers WHERE host_id=$1`, host)), fmt.Sprintf("/containers?network=%d", net),
		"/hosts?update=paket-27", "/hosts?updates=security&sort=-security", "/hosts?flaws=fixed&sort=-flaws", "/hosts?flaws=unknown", "/hosts?flaw=CVE-2099-0123", "/hosts?q=CVE-2099-0123", "/hosts/counts?by=flaws", "/sites?flaws=any", "/sites?flaws=unknown", "/sites/counts?by=flaws", fmt.Sprintf("/hosts/%d/flaws", host), "/hosts?support=ended&sort=support", "/hosts/counts?by=level", "/hosts/counts?by=os", "/hosts/counts?by=support", "/hosts/counts?by=network", "/hosts/counts?by=list", "/hosts/counts?by=tag&q=server7",
		"/sites/counts?by=kind", "/sites/counts?by=certificate", "/sites/counts?by=support", "/sites/counts?by=core", "/sites/counts?by=network", "/apps/counts?by=name", "/apps/counts?by=support", "/containers/counts?by=state", "/containers/counts?by=image_state", "/containers/counts?by=flaws", "/containers/counts?by=project",
		"/warnings/counts?by=rule", "/warnings/counts?by=level", "/warnings/counts?by=network", "/warnings/history", "/warnings/history?days=366", "/updates", "/updates?kind=security&sort=-name", "/updates?q=paket-1", fmt.Sprintf("/updates?network=%d", net),
		"/folders", "/folders?state=changed", "/folders?state=ok&page=200", "/folders?q=server77", "/folders?path=/etc&sort=-read", "/folders?level=3&sort=host", "/folders/counts?by=state", "/folders/counts?by=path", "/folders/counts?by=network", "/folders/counts?by=list",
		fmt.Sprintf("/folders?network=%d", net), fmt.Sprintf("/folders?list=%d", list), fmt.Sprintf("/folders?host=%d", host), fmt.Sprintf("/hosts/%d/watches", host), fmt.Sprintf("/folders/%d/changes", e.count(`SELECT max(id)::int FROM host_folders WHERE host_id=$1`, host)),
		"/backups", "/backups?state=bad", "/backups?state=unread", "/backups?q=name+77", "/backups?kind=job&sort=-last&page=100", "/backups/counts?by=state", "/backups/counts?by=network", fmt.Sprintf("/hosts/%d/backups", host), "/hosts?backup=bad", "/hosts?backup=ok&sort=os", "/hosts?backup=none", "/doors", "/doors?state=open", "/doors?q=sha256:77", "/doors?state=known&sort=-since&page=200", "/doors?kind=key&sort=name", "/doors/counts?by=kind", "/doors/counts?by=account", "/doors/counts?by=network", fmt.Sprintf("/doors?network=%d", net), fmt.Sprintf("/doors?host=%d", host), fmt.Sprintf("/hosts/%d/doors", host),
		"/privacy", "/privacy?missing=any&sort=-missing", "/privacy?q=kunde77&page=2", "/privacy?kind=hosts&personal=yes", "/privacy?kind=apps&missing=none", "/privacy/counts?by=missing", "/privacy/counts?by=network&kind=hosts", "/privacy/areas", "/privacy/register", "/privacy?subjects=customers", "/privacy/counts?by=transfer", "/suggestions", "/suggestions?what=contact&page=80", "/suggestions?q=person+7", "/suggestions?state=dismissed", "/suggestions?source=1", fmt.Sprintf("/suggestions?network=%d", net), fmt.Sprintf("/suggestions?list=%d", list), fmt.Sprintf("/suggestions?host=%d&limit=5", host), fmt.Sprintf("/privacy/hosts/%d", host),
		"/changes", "/changes?days=7", "/calendar?days=90", "/changes?q=server77", "/changes?module=system&field=kernel", "/changes?module=gibtesnicht", "/calendar?from=" + time.Now().Format(time.DateOnly) + "&to=" + time.Now().AddDate(1, 0, 0).Format(time.DateOnly), "/search?q=server77", "/search?q=kunde", "/search?q=gibtesnicht", "/search?q=er",
		fmt.Sprintf("/sites?network=%d", net), fmt.Sprintf("/apps?list=%d", list), fmt.Sprintf("/sites?host=%d", host),
		fmt.Sprintf("/hosts/%d", host), fmt.Sprintf("/hosts/%d/status", host), fmt.Sprintf("/hosts/%d/effective", host), fmt.Sprintf("/hosts/%d/changes", host), fmt.Sprintf("/networks/%d/scan", net),
	}
	for who, c := range map[string]*client{"all rights": a, "one network": b} {
		all := append(slices.Clone(paths), "/me")
		if who == "all rights" {
			all = append(all, "/sources", "/collector", "/credentials", "/contacts", "/audit")
		}
		for _, p := range all {
			times := []time.Duration{}
			for range 7 {
				start := time.Now()
				c.must("GET", p, nil, nil, 200)
				times = append(times, time.Since(start))
			}
			slices.Sort(times)
			t.Logf("%-12s %-45s %6.1f ms", who, p, float64(times[3].Microseconds())/1000)
			if times[3] > limit {
				t.Errorf("%s: %s takes %s", who, p, times[3])
			}
		}
	}
}
