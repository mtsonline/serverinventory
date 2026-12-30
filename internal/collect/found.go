package collect

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/versions"
)

// found gives websites and applications a place of their own, so that
// comments and people can belong to them. One that is no longer there is only
// marked, and only if everything could be read.
func found(ctx context.Context, tx pgx.Tx, host int64, module string, v probe.Values, unread map[string]string) error {
	text := func(r probe.Row, id string) string { s, _ := r[id].(string); return s }
	yes := func(r probe.Row, id string) *bool {
		s, ok := r[id].(string)
		if !ok {
			return nil
		}
		b := s == "yes"
		return &b
	}
	switch module {
	case "containers":
		return foundContainers(ctx, tx, host, v, unread)
	case "container_web":
		return foundContainerSites(ctx, tx, host, v, unread)
	}
	b := &pgx.Batch{}
	switch module {
	case "system":
		if version := text(probe.Row(v), "os_version"); version != "" {
			b.Queue(`UPDATE host_checks SET os_product=$2, os_version=$3 WHERE host_id=$1 AND (os_product, os_version) IS DISTINCT FROM ($2, $3)`, host, versions.System(text(probe.Row(v), "os_id"), text(probe.Row(v), "os_name")), version)
		}
	case "updates":
		missing(b, host, v, unread, text)
	case "packages":
		return foundPackages(ctx, tx, host, v)
	case "backups":
		if rows, ok := v["jobs"].([]probe.Row); ok {
			return backups.Jobs(ctx, tx, host, rows)
		}
		return nil
	case "access":
		return foundDoors(ctx, tx, host, v, text)
	}
	app := func(name, place, version, source, account string, running *bool) {
		b.Queue(`INSERT INTO apps (host_id, name, place, version, source, account, running, product) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (host_id, name, place) DO UPDATE SET version=CASE WHEN $4='' AND $9 THEN apps.version ELSE $4 END, source=$5, account=$6, running=$7, product=$8, last_seen=now(), gone_at=NULL`,
			host, name, place, version, source, account, running, versions.Products[name], len(unread) > 0)
	}
	switch rows, ok := v["programs"].([]probe.Row); {
	case module == "services" && ok:
		b.Queue(`UPDATE apps SET gone_at=now() WHERE host_id=$1 AND place='' AND container_id IS NULL AND gone_at IS NULL AND name <> ALL($2)`, host, column(rows, "name"))
		for _, r := range rows {
			app(text(r, "name"), "", text(r, "version"), text(r, "source"), text(r, "user"), yes(r, "running"))
		}
	case module == "web":
		sites, ok := v["sites"].([]probe.Row)
		if !ok {
			return nil
		}
		all := unread["sites"] == ""
		names, places := []string{}, []string{}
		for _, r := range sites {
			names = append(names, text(r, "server")+" "+text(r, "name"))
			var until *time.Time
			if n, ok := r["certificate_until"].(int64); ok {
				t := time.Unix(n, 0)
				until = &t
			}
			kind := text(r, "kind")
			if kind == "" {
				kind = "unknown"
			}
			b.Queue(`INSERT INTO sites (host_id, server, name, aliases, kind, version, running, ports, directory, target, tls, cert_until, cert_issuer, cert_names, config)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
				ON CONFLICT (host_id, server, name, container_id) DO UPDATE SET aliases=$4, kind=CASE WHEN $5='unknown' AND NOT $16 THEN sites.kind ELSE $5 END,
				version=CASE WHEN $6='' AND NOT $16 THEN sites.version ELSE $6 END, running=$7, ports=$8, directory=$9, target=$10, tls=$11,
				cert_until=CASE WHEN $12::timestamptz IS NULL AND $11 AND NOT $16 THEN sites.cert_until ELSE $12 END, cert_issuer=CASE WHEN $12 IS NULL AND $11 AND NOT $16 THEN sites.cert_issuer ELSE $13 END,
				cert_names=CASE WHEN $12 IS NULL AND $11 AND NOT $16 THEN sites.cert_names ELSE $14 END, config=$15, last_seen=now(), gone_at=NULL`,
				host, text(r, "server"), text(r, "name"), text(r, "aliases"), kind, text(r, "version"), yes(r, "running"), text(r, "ports"), text(r, "directory"),
				text(r, "target"), text(r, "tls") == "yes", until, text(r, "certificate_issuer"), text(r, "certificate_names"), text(r, "config"), all)
			if name := systems[kind]; name != "" && text(r, "directory") != "" {
				app(name, text(r, "directory"), text(r, "version"), "other", "", yes(r, "running"))
				places = append(places, name+" "+text(r, "directory"))
			}
		}
		tomcats, _ := v["tomcats"].([]probe.Row)
		for _, r := range tomcats {
			source := "other"
			if dir := text(r, "directory"); strings.HasPrefix(dir, "/usr/share/") || strings.HasPrefix(dir, "/var/lib/") { // where packages put it
				source = "package"
			}
			app("Apache Tomcat", text(r, "directory"), text(r, "version"), source, "", yes(r, "running"))
			places = append(places, "Apache Tomcat "+text(r, "directory"))
		}
		if all {
			b.Queue(`UPDATE sites SET gone_at=now() WHERE host_id=$1 AND container_id IS NULL AND gone_at IS NULL AND server || ' ' || name <> ALL($2)`, host, names)
			b.Queue(`UPDATE apps SET gone_at=now() WHERE host_id=$1 AND place <> '' AND container_id IS NULL AND gone_at IS NULL AND name || ' ' || place <> ALL($2)`, host, places)
		}
	case module == "wordpress":
		extensions, _ := v["extensions"].([]probe.Row)
		for _, r := range extensions {
			if slug := text(r, "slug"); extensionSlug.MatchString(slug) {
				b.Queue(`INSERT INTO wordpress_extensions (kind, slug) VALUES ($1,$2) ON CONFLICT DO NOTHING`, text(r, "kind"), slug)
			}
		}
		if err := foundExtensions(b, host, v, unread, text); err != nil {
			return err
		}
		suspicious(b, host, v, text)
	}
	if b.Len() == 0 {
		return nil
	}
	return tx.SendBatch(ctx, b).Close()
}

// missing keeps one row for each update a host lacks. What could not be read stays as it was.
func missing(b *pgx.Batch, host int64, v probe.Values, unread map[string]string, text func(probe.Row, string) string) {
	if rows, _ := v["packages"].([]probe.Row); unread["packages"] == "" {
		names, installed, available, kinds := []string{}, []string{}, []string{}, []string{}
		for _, r := range rows {
			names, installed = append(names, text(r, "name")), append(installed, text(r, "installed"))
			available, kinds = append(available, text(r, "available")), append(kinds, text(r, "kind"))
		}
		b.Queue(`DELETE FROM host_updates WHERE host_id=$1 AND name <> ALL($2)`, host, names)
		// one row for each package, also when several versions of it are installed; what is still missing in a newer version has been missing since before
		b.Queue(`INSERT INTO host_updates (host_id, name, installed, available, kind)
			SELECT $1::bigint, name, coalesce(string_agg(DISTINCT nullif(installed, ''), ', '), ''), (array_agg(available ORDER BY nr))[1], (array_agg(kind ORDER BY kind LIKE '%security' DESC, nr))[1]
			FROM unnest($2::text[], $3::text[], $4::text[], $5::text[]) WITH ORDINALITY n(name, installed, available, kind, nr) WHERE name <> '' GROUP BY name
			ON CONFLICT (host_id, name) DO UPDATE SET installed=EXCLUDED.installed, available=EXCLUDED.available, kind=EXCLUDED.kind
			WHERE (host_updates.installed, host_updates.available, host_updates.kind) IS DISTINCT FROM (EXCLUDED.installed, EXCLUDED.available, EXCLUDED.kind)`,
			host, names, installed, available, kinds)
	}
	b.Queue(`UPDATE host_checks k SET updates=(r.data->>'updates')::bigint, security=(r.data->>'security')::bigint FROM host_results r WHERE k.host_id=$1 AND r.host_id=$1 AND r.module='updates'`, host)
}

// extensionSlug: how folders of plugins from wordpress.org are called.
var extensionSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,99}$`)

// systems are the kinds of websites that are applications with a version.
var systems = map[string]string{"wordpress": "WordPress", "joomla": "Joomla", "drupal": "Drupal", "typo3": "TYPO3", "nextcloud": "Nextcloud",
	"owncloud": "ownCloud", "mediawiki": "MediaWiki", "moodle": "Moodle"}

func column(rows []probe.Row, id string) []string {
	out := []string{}
	for _, r := range rows {
		s, _ := r[id].(string)
		out = append(out, s)
	}
	return out
}
