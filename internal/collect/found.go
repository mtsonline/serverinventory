package collect

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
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
	default:
		return nil
	}
	if b.Len() == 0 {
		return nil
	}
	return tx.SendBatch(ctx, b).Close()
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
