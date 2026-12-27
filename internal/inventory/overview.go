package inventory

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
)

// like returns the condition that every word is somewhere in col.
func like(search, col string, a pgx.NamedArgs) ([]string, error) {
	if len(search) > 200 {
		return nil, apperr.BadRequest("err.search")
	}
	c := []string{}
	for i, w := range strings.Fields(strings.ToLower(search)) {
		k := "q" + strconv.Itoa(i)
		a[k] = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(w) + "%"
		c = append(c, `lower(`+col+` COLLATE "default") LIKE @`+k)
	}
	return c, nil
}

// Update is a package for which there is a newer version, on one or more hosts.
type Update struct {
	Name      string    `json:"name"`
	Hosts     int       `json:"hosts"`
	Security  int       `json:"security"`  // hosts on which it is a security update
	Held      int       `json:"held"`      // hosts on which somebody holds it back
	Available []string  `json:"available"` // versions offered, on the most hosts first, not more than five
	Since     time.Time `json:"since"`     // it has been missing somewhere since then
}

// UpdateFilter narrows the missing updates.
type UpdateFilter struct {
	Search        string
	Kind          string // security, normal, held
	Network, List int64
	Sort          string // hosts (default, most first), name, since; with "-" the other way round
	Page, Limit   int
}

// Updates lists the missing updates by package.
func (s *Service) Updates(ctx context.Context, p *auth.Principal, f UpdateFilter) (*ItemPage[Update], error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Page < 1 || f.Page > 1_000_000 {
		f.Page = 1
	}
	order, ok := map[string]string{"": `hosts DESC, name`, "hosts": `hosts DESC, name`, "-hosts": `hosts, name DESC`, "name": `lower(name), name`, "-name": `lower(name) DESC, name DESC`, "since": `since, name`, "-since": `since DESC, name DESC`,
		"security": `security DESC, hosts DESC, name`, "-security": `security, hosts, name DESC`}[f.Sort]
	if !ok {
		return nil, apperr.BadRequest("err.sort")
	}
	if !slices.Contains(Limits, f.Limit) && f.Limit != exportLimit {
		return nil, apperr.BadRequest("err.limit")
	}
	where, a, err := Filter{Network: f.Network, List: f.List}.where(p)
	if err != nil {
		return nil, err
	}
	c, err := like(f.Search, "u.name", a)
	if err != nil {
		return nil, err
	}
	kind, ok := map[string]string{"": `true`, "security": `u.kind IN ('security', 'held_security')`, "normal": `u.kind NOT IN ('security', 'held_security')`, "held": `u.kind IN ('held', 'held_security')`}[f.Kind]
	if !ok {
		return nil, apperr.BadRequest("err.filter")
	}
	c = append(c, `true`)
	a["limit"], a["offset"] = f.Limit, (f.Page-1)*f.Limit
	out := &ItemPage[Update]{Items: []Update{}, Page: f.Page, Limit: f.Limit}
	// as an array: joined with the hosts PostgreSQL would need twice the time
	groups := `WITH g AS MATERIALIZED (SELECT u.name, u.available, count(*) AS hosts, count(*) FILTER (WHERE u.kind IN ('security', 'held_security')) AS security,
			count(*) FILTER (WHERE u.kind IN ('held', 'held_security')) AS held, min(u.since) AS since
			FROM host_updates u WHERE u.host_id = ANY (ARRAY(SELECT h.id FROM hosts h WHERE ` + where + `)) AND ` + kind + ` GROUP BY u.name, u.available),
		p AS MATERIALIZED (SELECT u.name, sum(hosts)::int AS hosts, sum(security)::int AS security, sum(held)::int AS held, min(since) AS since,
			(array_agg(available ORDER BY hosts DESC, available DESC) FILTER (WHERE available <> ''))[1:5] AS available FROM g u WHERE ` + strings.Join(c, ` AND `) + ` GROUP BY u.name) `
	rows, err := s.Pool.Query(ctx, groups+`SELECT name, hosts, security, held, coalesce(available, '{}'), since, count(*) OVER () FROM p ORDER BY `+order+` LIMIT @limit OFFSET @offset`, a)
	if err != nil {
		return nil, err
	}
	var x Update
	if _, err = pgx.ForEachRow(rows, []any{&x.Name, &x.Hosts, &x.Security, &x.Held, &x.Available, &x.Since, &out.Total}, func() error {
		out.Items = append(out.Items, x)
		x.Available = nil
		return nil
	}); err != nil {
		return nil, err
	}
	if len(out.Items) == 0 && f.Page > 1 { // behind the last page: how many there are
		err = s.Pool.QueryRow(ctx, groups+`SELECT count(*) FROM p`, a).Scan(&out.Total)
	}
	return out, err
}

// HostChange is a value that has changed on a host.
type HostChange struct {
	ID     int64           `json:"id"`
	Host   Ref             `json:"host"`
	Module string          `json:"module"`
	Field  string          `json:"field"`
	Old    json.RawMessage `json:"old"`
	New    json.RawMessage `json:"new"`
	At     time.Time       `json:"at"`
}

// ChangeFilter narrows the changes. Before is the last one already shown.
type ChangeFilter struct {
	Module, Field string
	Search        string // in the name or address of the host
	Host          int64
	Network, List int64
	From, To      string // days, in the time zone of the person
	Days          int    // instead of From: today and the days before it, so many in all
	Before        int64
	Limit         int
}

const changesPage = 50

// Changes returns what has changed, newest first.
func (s *Service) Changes(ctx context.Context, p *auth.Principal, f ChangeFilter) ([]HostChange, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	where, a, err := Filter{Network: f.Network, List: f.List, Search: f.Search}.where(p)
	if err != nil {
		return nil, err
	}
	c := []string{where}
	if f.Module != "" {
		a["module"] = f.Module
		c = append(c, `c.module=@module`)
	}
	if f.Field != "" {
		a["field"] = f.Field
		c = append(c, `c.field=@field`)
	}
	if f.Host != 0 {
		a["host"] = f.Host
		c = append(c, `c.host_id=@host`)
	}
	if f.Before != 0 {
		a["before"] = f.Before
		c = append(c, `c.id < @before`)
	}
	a["zone"] = Zone(p)
	if f.Days > 0 {
		if f.From != "" {
			return nil, apperr.BadRequest("err.filter")
		}
		f.From = today(p).AddDate(0, 0, 1-f.Days).Format(time.DateOnly)
	}
	for _, x := range []struct{ name, day, cond string }{{"from", f.From, `c.at >= @from::date::timestamp AT TIME ZONE @zone`}, {"to", f.To, `c.at < (@to::date + 1)::timestamp AT TIME ZONE @zone`}} {
		if x.day == "" {
			continue
		}
		day, err := time.Parse(time.DateOnly, x.day)
		if err != nil {
			return nil, apperr.BadRequest("err.filter")
		}
		a[x.name] = day
		c = append(c, x.cond)
	}
	if f.Limit == 0 {
		f.Limit = changesPage
	}
	a["limit"] = f.Limit
	rows, err := s.Pool.Query(ctx, `SELECT c.id, h.id, h.name::text, c.module, c.field, c.old, c.new, c.at FROM host_changes c JOIN hosts h ON h.id=c.host_id WHERE `+strings.Join(c, ` AND `)+` ORDER BY c.id DESC LIMIT @limit`, a)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (HostChange, error) {
		var c HostChange
		err := r.Scan(&c.ID, &c.Host.ID, &c.Host.Name, &c.Module, &c.Field, &c.Old, &c.New, &c.At)
		return c, err
	})
	if out == nil {
		out = []HostChange{}
	}
	return out, err
}

// today is the day it is for the person, at midnight UTC.
func today(p *auth.Principal) time.Time {
	l, err := time.LoadLocation(Zone(p))
	if err != nil {
		l = time.UTC
	}
	n := time.Now().In(l)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

// Expiry is something that ends on a day. A certificate leads to the
// websites with sites?expires=, support to the hosts, applications or containers.
type Expiry struct {
	Day     string `json:"day"`
	Kind    string `json:"kind"`    // certificate, hosts, apps, containers (the last three: end of support)
	Name    string `json:"name"`    // of the only website, the system or the application
	Version string `json:"version"` // the series that ends
	Count   int    `json:"count"`
}

// Calendar lists what ends in the given days, by day. The past counts too:
// what has ended and is still there. With days instead of from and to these
// are today and the days after it.
func (s *Service) Calendar(ctx context.Context, p *auth.Principal, from, to string, days int, network, list int64) ([]Expiry, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	if days > 0 && from == "" && to == "" {
		from, to = today(p).Format(time.DateOnly), today(p).AddDate(0, 0, days).Format(time.DateOnly)
	}
	a, err := time.Parse(time.DateOnly, from)
	b, err2 := time.Parse(time.DateOnly, to)
	if err != nil || err2 != nil || b.Before(a) || b.Sub(a) > 15000*24*time.Hour {
		return nil, apperr.BadRequest("err.filter")
	}
	where, args, err := Filter{Network: network, List: list}.where(p)
	if err != nil {
		return nil, err
	}
	args["from"], args["to"], args["zone"] = a, b, Zone(p)
	rows, err := s.Pool.Query(ctx, `WITH h AS MATERIALIZED (SELECT h.id FROM hosts h WHERE `+where+`)
		SELECT day::text, kind, name, version, n FROM (
			SELECT (w.cert_until AT TIME ZONE @zone)::date AS day, 'certificate' AS kind, CASE WHEN count(*) = 1 THEN min(w.name) ELSE '' END AS name, '' AS version, count(*) AS n
			FROM sites w WHERE w.gone_at IS NULL AND w.host_id IN (SELECT id FROM h) AND w.cert_until >= @from::date::timestamp AT TIME ZONE @zone AND w.cert_until < (@to::date + 1)::timestamp AT TIME ZONE @zone GROUP BY 1
			UNION ALL SELECT r.ends_on, 'hosts', k.os, r.release, count(*) FROM host_checks k, release_of(k.os_product, k.os_version) r WHERE k.host_id IN (SELECT id FROM h) AND r.ends_on BETWEEN @from AND @to GROUP BY 1, 3, 4
			UNION ALL SELECT r.ends_on, 'apps', x.name, r.release, sum(x.n) FROM (SELECT a.name, a.product, a.version, count(*) AS n FROM apps a WHERE a.gone_at IS NULL AND a.source <> 'package' AND a.product <> '' AND a.host_id IN (SELECT id FROM h) GROUP BY 1, 2, 3) x,
				release_of(x.product, x.version) r WHERE r.ends_on BETWEEN @from AND @to GROUP BY 1, 3, 4
			UNION ALL SELECT r.ends_on, 'containers', x.os_name, r.release, sum(x.n) FROM (SELECT c.os_name, c.product, c.os_version, count(*) AS n FROM containers c WHERE c.gone_at IS NULL AND c.product <> '' AND c.host_id IN (SELECT id FROM h) GROUP BY 1, 2, 3) x,
				release_of(x.product, x.os_version) r WHERE r.ends_on BETWEEN @from AND @to GROUP BY 1, 3, 4
		) x ORDER BY day, kind, name, version LIMIT 2000`, args)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Expiry])
	if out == nil {
		out = []Expiry{}
	}
	return out, err
}

// Hit is one result of the search over everything.
type Hit struct {
	Kind   string `json:"kind"` // hosts, sites, apps, containers, updates, networks, lists, contacts
	ID     int64  `json:"id"`   // 0 for an update, its name says it
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

// Hits are the first results of one kind and how many there are.
type Hits struct {
	Kind  string `json:"kind"`
	Total int    `json:"total"`
	Items []Hit  `json:"items"`
}

const hitsShown = 8

// Search looks for words in everything a person may see.
func (s *Service) Search(ctx context.Context, p *auth.Principal, search string) ([]Hits, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	if n := len(strings.TrimSpace(search)); n < 2 || n > 200 {
		return nil, apperr.BadRequest("err.search_short")
	}
	type question struct {
		kind, query string
		a           pgx.NamedArgs
	}
	list := []question{}
	where, a, err := Filter{Search: search}.where(p)
	if err != nil {
		return nil, err
	}
	// a name that begins with the words comes first
	first := func(col string) string {
		return ` ORDER BY starts_with(lower(` + col + `), @begin) DESC, lower(` + col + `), 1 LIMIT @hits`
	}
	list = append(list, question{"hosts", `SELECT h.id, h.name::text AS name, CASE WHEN h.name::text = h.address THEN coalesce(host(h.ip), '') ELSE h.address END, count(*) OVER () FROM hosts h WHERE ` + where + first(`h.name::text COLLATE "default"`), a})
	for _, kind := range []string{"sites", "apps", "containers"} {
		q := queries[kind]
		q.search = map[string]string{"sites": `concat_ws(' ', w.name, w.aliases)`, "apps": `concat_ws(' ', a.name, a.version)`, "containers": `concat_ws(' ', ct.name, ct.image)`}[kind] // only itself, not everything on a host with this name
		where, a, err := q.where(p, ItemFilter{Search: search})
		if err != nil {
			return nil, err
		}
		detail := map[string]string{"sites": `h.name::text`, "apps": `concat_ws(' · ', nullif(a.version, ''), h.name::text)`, "containers": `concat_ws(' · ', ct.image, h.name::text)`}[kind]
		al := q.alias()
		list = append(list, question{kind, `SELECT ` + al + `.id, ` + al + `.name, ` + detail + `, count(*) OVER () FROM ` + q.from + ` WHERE ` + where + first(al+`.name`), a})
	}
	add := func(kind, col, sql string) error {
		a := args(p, nil)
		c, err := like(search, col, a)
		if err != nil {
			return err
		}
		list = append(list, question{kind, strings.ReplaceAll(sql, "$WORDS", strings.Join(c, ` AND `)), a})
		return nil
	}
	visible, _, err := Filter{}.where(p)
	if err != nil {
		return nil, err
	}
	for _, x := range [][3]string{
		{"updates", `u.name`, `SELECT 0::bigint, name, n::text, count(*) OVER () FROM (SELECT u.name, count(*) AS n FROM host_updates u WHERE $WORDS AND u.host_id IN (SELECT h.id FROM hosts h WHERE ` + visible + `) GROUP BY 1) x` + first(`name`)},
		{"networks", `concat_ws(' ', n.name, n.cidr::text, n.description)`, `SELECT n.id, n.name, n.cidr::text, count(*) OVER () FROM networks n WHERE ` + networksWith(p, PermView) + ` AND $WORDS` + first(`n.name`)},
		{"lists", `concat_ws(' ', l.name, l.description)`, `SELECT l.id, l.name, '', count(*) OVER () FROM host_lists l WHERE ` + listsWith(p, PermView) + ` AND $WORDS` + first(`l.name`)},
	} {
		if err := add(x[0], x[1], x[2]); err != nil {
			return nil, err
		}
	}
	if p.Has(PermContactsRead) || p.Has(PermContactsEdit) {
		if err := add("contacts", `concat_ws(' ', c.name, c.email, c.phone)`, `SELECT c.id, c.name, c.email, count(*) OVER () FROM contacts c WHERE $WORDS`+first(`c.name`)); err != nil {
			return nil, err
		}
	}
	b := &pgx.Batch{}
	out := []Hits{}
	for _, q := range list {
		q.a["begin"], q.a["hits"] = strings.ToLower(strings.TrimSpace(search)), hitsShown
		h := Hits{Kind: q.kind, Items: []Hit{}}
		b.Queue(q.query, q.a).Query(func(rows pgx.Rows) error {
			x := Hit{Kind: h.Kind}
			if _, err := pgx.ForEachRow(rows, []any{&x.ID, &x.Name, &x.Detail, &h.Total}, func() error {
				h.Items = append(h.Items, x)
				return nil
			}); err != nil || h.Total == 0 {
				return err
			}
			out = append(out, h)
			return nil
		})
	}
	return out, s.Pool.SendBatch(ctx, b).Close()
}
