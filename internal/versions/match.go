package versions

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/db"
)

// installed is one package of a server or container.
type installed struct{ name, version, source, sourceVersion, module string }

// known is a flaw in an installed package.
type known struct {
	flaw, pkg, version, fixed, advisory string
	source                              string // what the list names
	paid                                bool
}

// signed: Debian and Ubuntu sign the kernel in a source of its own; the lists name the first one.
var signed = regexp.MustCompile(`^linux-signed(?:-(?:amd64|arm64|i386|armhf))?(-.+)?$`)

// kernels leaves only the newest of several kernels: the older ones stay
// installed as a way back. That the newest one also runs is another check
// (restart needed). Headers and tools from the same source do not count, and
// without a kernel of its own (LXC) a server has none of its flaws.
func kernels(list []installed, compare func(a, b string) int) []installed {
	list = slices.Clone(list)
	image := func(p installed) bool {
		return strings.HasPrefix(p.name, "linux-image-") || strings.HasPrefix(p.source, "kernel") && (p.name == p.source || p.name == p.source+"-core" || p.name == p.source+"-base")
	}
	top := map[string]string{"linux": "", "kernel": ""} // by source
	for i, p := range list {
		if m := signed.FindStringSubmatch(p.source); m != nil {
			list[i].source = "linux" + m[1]
			p = list[i]
		}
		if v := top[p.source]; image(p) && (v == "" || compare(p.sourceVersion, v) > 0) {
			top[p.source] = p.sourceVersion
		}
	}
	return slices.DeleteFunc(list, func(p installed) bool {
		v, kernel := top[p.source]
		return kernel && (!image(p) || p.sourceVersion != v)
	})
}

// affects: the installed package has the flaw.
func (d distribution) affects(p installed, s span) bool {
	version := p.sourceVersion
	if d.binary {
		version = p.version
	}
	if s.module != (p.module != "" || moduleRelease.MatchString(version)) {
		return false // a package with the same name, but not of the module, or the other way round
	}
	if s.module {
		streams := strings.Fields(s.streams)
		if p.module != "" && len(streams) > 0 {
			if !slices.Contains(streams, p.module) {
				return false
			}
		} else if major(version) != major(s.fixed) { // which stream is not known: the same series counts
			return false
		}
	}
	return (s.introduced == "" || d.compare(version, s.introduced) >= 0) && (s.fixed == "" || d.compare(version, s.fixed) < 0) && (s.upto == "" || d.compare(version, s.upto) <= 0)
}

// find compares packages with the list of their system.
func (d distribution) find(ctx context.Context, q db.Querier, system string, packages []installed) ([]known, error) {
	at := map[string][]installed{}
	for _, p := range packages {
		if p.source == "" { // not made by the distribution
			continue
		}
		name := p.source
		if d.binary {
			name = p.name
		}
		at[name] = append(at[name], p)
	}
	names := make([]string, 0, len(at))
	for n := range at {
		names = append(names, n)
	}
	rows, err := q.Query(ctx, `SELECT f.package, f.flaw, f.introduced, f.fixed, f.upto, array_to_string(f.streams, ' '), f.module, f.paid, coalesce(n.names, '{}')
		FROM flaws f LEFT JOIN flaw_names n ON n.flaw=f.flaw AND n.list=flaw_list(f.system) WHERE f.system=$1 AND f.package = ANY($2)`, system, names)
	if err != nil {
		return nil, err
	}
	out := []known{}
	var s span
	var id string
	var flaws []string
	_, err = pgx.ForEachRow(rows, []any{&s.pkg, &id, &s.introduced, &s.fixed, &s.upto, &s.streams, &s.module, &s.paid, &flaws}, func() error {
		for _, p := range at[s.pkg] {
			if !d.affects(p, s) {
				continue
			}
			k := known{flaw: id, pkg: p.name, version: p.version, fixed: s.fixed, source: s.pkg, paid: s.paid}
			if len(flaws) == 0 {
				out = append(out, k)
			}
			for _, f := range flaws {
				k.flaw, k.advisory = f, id
				out = append(out, k)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// a flaw may be in several notices: the one with the newest correction counts
	slices.SortFunc(out, func(a, b known) int {
		return cmp.Or(strings.Compare(a.flaw, b.flaw), strings.Compare(a.source, b.source), strings.Compare(a.pkg, b.pkg), strings.Compare(a.version, b.version),
			-d.compare(a.fixed, b.fixed), strings.Compare(a.advisory, b.advisory))
	})
	return slices.CompactFunc(out, func(a, b known) bool {
		return a.flaw == b.flaw && a.source == b.source && a.pkg == b.pkg && a.version == b.version
	}), nil
}

// match compares what is installed with the lists: what has changed and,
// after a new list, all it is for.
func (s *Service) match(ctx context.Context) error {
	for _, next := range []func(ctx context.Context, tx pgx.Tx) (bool, error){matchContainer, matchHost, matchWordPress} {
		for again := true; again; {
			if err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) (err error) {
				again, err = next(ctx, tx)
				return err
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func matchContainer(ctx context.Context, tx pgx.Tx) (bool, error) {
	var id int64
	var system, list string
	err := tx.QueryRow(ctx, `SELECT c.id, flaw_system(c.os_id, c.os_version), l.id FROM containers c JOIN version_lists l ON l.id=flaw_list(flaw_system(c.os_id, c.os_version))
		WHERE c.gone_at IS NULL AND c.packages IS NOT NULL AND l.loaded_at IS NOT NULL AND (c.compared_at IS NULL OR c.compared_at < l.loaded_at)
		AND EXISTS (SELECT 1 FROM flaws f WHERE f.system=flaw_system(c.os_id, c.os_version)) ORDER BY c.id LIMIT 1 FOR UPDATE OF c SKIP LOCKED`).Scan(&id, &system, &list)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// a container uses the kernel of the server, so flaws of its headers do not count
	rows, err := tx.Query(ctx, `SELECT name, version, source, source_version, '' FROM container_packages WHERE container_id=$1 AND source <> 'linux'`, id)
	if err != nil {
		return false, err
	}
	packages, err := pgx.CollectRows(rows, scanInstalled)
	if err != nil {
		return false, err
	}
	d := distributions[list]
	found, err := d.find(ctx, tx, system, packages)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM container_flaws WHERE container_id=$1`, id); err != nil {
		return false, err
	}
	slices.SortStableFunc(found, func(a, b known) int {
		return cmp.Or(strings.Compare(a.flaw, b.flaw), strings.Compare(a.pkg, b.pkg), strings.Compare(a.version, b.version))
	})
	found = slices.CompactFunc(found, func(a, b known) bool { return a.flaw == b.flaw && a.pkg == b.pkg && a.version == b.version })
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"container_flaws"}, []string{"container_id", "flaw", "package", "version", "fixed", "advisory", "paid"}, pgx.CopyFromSlice(len(found), func(i int) ([]any, error) {
		k := found[i]
		return []any{id, k.flaw, k.pkg, k.version, k.fixed, k.advisory, k.paid}, nil
	})); err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `UPDATE containers SET compared_at=clock_timestamp(), flaws_fixed=(SELECT count(DISTINCT flaw) FROM container_flaws WHERE container_id=$1 AND fixed <> '' AND NOT paid),
		flaws_open=(SELECT count(*) FROM (SELECT flaw FROM container_flaws WHERE container_id=$1 GROUP BY flaw HAVING NOT bool_or(fixed <> '' AND NOT paid)) o) WHERE id=$1`, id)
	return true, err
}

func scanInstalled(r pgx.CollectableRow) (installed, error) {
	var p installed
	err := r.Scan(&p.name, &p.version, &p.source, &p.sourceVersion, &p.module)
	return p, err
}

func matchHost(ctx context.Context, tx pgx.Tx) (bool, error) {
	var id int64
	var system, list string
	var packages [][5]string
	err := tx.QueryRow(ctx, `SELECT p.host_id, p.system, l.id, p.packages FROM host_packages p JOIN version_lists l ON l.id=flaw_list(p.system) WHERE l.loaded_at IS NOT NULL
		AND (p.compared_at IS NULL OR p.compared_at < l.loaded_at) AND EXISTS (SELECT 1 FROM flaws f WHERE f.system=p.system) ORDER BY p.host_id LIMIT 1 FOR UPDATE OF p SKIP LOCKED`).Scan(&id, &system, &list, &packages)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	d := distributions[list]
	all := make([]installed, 0, len(packages))
	for _, p := range packages {
		all = append(all, installed{p[0], p[1], p[2], p[3], p[4]})
	}
	found, err := d.find(ctx, tx, system, kernels(all, d.compare))
	if err != nil {
		return false, err
	}
	// one row for each flaw and source, however many packages were built from it
	flaws, sources, names, versions, fixed, advisories, paid := []string{}, []string{}, []string{}, []string{}, []string{}, []string{}, []bool{}
	for i, k := range found {
		if n := len(flaws) - 1; i > 0 && flaws[n] == k.flaw && sources[n] == k.source {
			if !slices.Contains(strings.Fields(names[n]), k.pkg) {
				names[n] += " " + k.pkg
			}
			if d.compare(k.version, versions[n]) < 0 {
				versions[n] = k.version
			}
			continue
		}
		flaws, sources, names, versions = append(flaws, k.flaw), append(sources, k.source), append(names, k.pkg), append(versions, k.version)
		fixed, advisories, paid = append(fixed, k.fixed), append(advisories, k.advisory), append(paid, k.paid)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM host_flaws WHERE host_id=$1 AND (flaw, source) NOT IN (SELECT * FROM unnest($2::text[], $3::text[]))`, id, flaws, sources); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO host_flaws AS h (host_id, flaw, source, packages, version, fixed, advisory, paid)
		SELECT $1, f, s, string_to_array(n, ' '), v, x, a, p FROM unnest($2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::boolean[]) u(f, s, n, v, x, a, p)
		ON CONFLICT (host_id, flaw, source) DO UPDATE SET packages=EXCLUDED.packages, version=EXCLUDED.version, fixed=EXCLUDED.fixed, advisory=EXCLUDED.advisory, paid=EXCLUDED.paid
		WHERE (h.packages, h.version, h.fixed, h.advisory, h.paid) IS DISTINCT FROM (EXCLUDED.packages, EXCLUDED.version, EXCLUDED.fixed, EXCLUDED.advisory, EXCLUDED.paid)`,
		id, flaws, sources, names, versions, fixed, advisories, paid); err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `UPDATE host_packages SET compared_at=clock_timestamp(), flaws_fixed=(SELECT count(DISTINCT flaw) FROM host_flaws WHERE host_id=$1 AND fixed <> '' AND NOT paid),
		flaws_open=(SELECT count(*) FROM (SELECT flaw FROM host_flaws WHERE host_id=$1 GROUP BY flaw HAVING NOT bool_or(fixed <> '' AND NOT paid)) o) WHERE host_id=$1`, id)
	return true, err
}

// ---- WordPress ----

const wordpressList = "flaws-wordpress"

// wordpressFlaws loads what is known about plugins and themes. The list says
// next to nothing about WordPress itself: there its own support counts.
func (s *Service) wordpressFlaws(ctx context.Context) error {
	return s.load(ctx, wordpressList, "WordPress", []string{"WordPress:"}, &flawRows{
		want: func(string) bool { return true },
		read: func(f flaw) (string, []span) {
			return f.ID, f.ranges(func(e string) (string, bool) {
				if e != "WordPress:Plugin" && e != "WordPress:Theme" {
					return "", false
				}
				return e, false
			}, ComparePHP)
		},
	}, nil)
}

func matchWordPress(ctx context.Context, tx pgx.Tx) (bool, error) {
	var host int64
	var directory string
	var extensions [][4]string // kind, folder, name, version
	err := tx.QueryRow(ctx, `SELECT w.host_id, w.directory, w.extensions FROM wordpress_installs w JOIN version_lists l ON l.id=$1 WHERE l.loaded_at IS NOT NULL
		AND (w.compared_at IS NULL OR w.compared_at < l.loaded_at) ORDER BY w.host_id, w.directory LIMIT 1 FOR UPDATE OF w SKIP LOCKED`, wordpressList).Scan(&host, &directory, &extensions)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM wordpress_flaws WHERE host_id=$1 AND directory=$2`, host, directory); err != nil {
		return false, err
	}
	for _, e := range extensions {
		kind, slug, name, version := e[0], e[1], e[2], e[3]
		system := map[string]string{"plugin": "WordPress:Plugin", "theme": "WordPress:Theme"}[kind]
		if system == "" || version == "" {
			continue
		}
		rows, err := tx.Query(ctx, `SELECT flaw, introduced, fixed, upto FROM flaws WHERE system=$1 AND package=$2`, system, slug)
		if err != nil {
			return false, err
		}
		b := &pgx.Batch{}
		var s span
		var id string
		if _, err := pgx.ForEachRow(rows, []any{&id, &s.introduced, &s.fixed, &s.upto}, func() error {
			if (s.introduced == "" || ComparePHP(version, s.introduced) >= 0) && (s.fixed == "" || ComparePHP(version, s.fixed) < 0) && (s.upto == "" || ComparePHP(version, s.upto) <= 0) {
				b.Queue(`INSERT INTO wordpress_flaws (host_id, directory, kind, slug, flaw, name, version, fixed, upto) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING`, host, directory, kind, slug, id, name, version, s.fixed, s.upto)
			}
			return nil
		}); err != nil {
			return false, err
		}
		if b.Len() > 0 {
			if err := tx.SendBatch(ctx, b).Close(); err != nil {
				return false, err
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE wordpress_installs SET compared_at=clock_timestamp() WHERE host_id=$1 AND directory=$2`, host, directory)
	return true, err
}
