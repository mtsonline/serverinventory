package inventory

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Share is how many there are with one value. Value is what the filter of the
// list with the same name takes, so every number leads to exactly these.
type Share struct {
	Value string `json:"value"`
	Label string `json:"label"` // '' where the interface has the word for the value
	Count int    `json:"count"`
}

// Shares are the values of one property, the most frequent first.
type Shares struct {
	Items []Share `json:"items"`
	More  int     `json:"more"`  // further values that are not in the list
	Total int     `json:"total"` // of what is counted. One can count for several values, e.g. a host in two lists
}

// MaxShares is how many values one answer has.
const MaxShares = 200

// property is something to count by.
type property struct {
	join, value, label, where string
	released                  bool // needs release_of
}

// Zone is the time zone in which the days of a person begin.
func Zone(p *auth.Principal) string {
	if _, err := time.LoadLocation(p.TimeZone); err != nil || p.TimeZone == "" {
		return "UTC"
	}
	return p.TimeZone
}

// areaProperties: a host counts for every network and every list it is in,
// like in the filter. In none counts only what is really in none, and not
// what is in one the person may not see.
func areaProperties(p *auth.Principal) map[string]property {
	return map[string]property{
		"network": {join: ` LEFT JOIN networks n ON h.ip <<= n.cidr`, value: `coalesce(n.id::text, 'none')`, label: `coalesce(n.name || ' (' || n.cidr::text || ')', '')`, where: `(n.id IS NULL OR ` + networksWith(p, PermView) + `)`},
		"list":    {join: ` LEFT JOIN host_list_members lx ON lx.host_id=h.id LEFT JOIN host_lists l ON l.id=lx.list_id`, value: `coalesce(l.id::text, 'none')`, label: `coalesce(l.name, '')`, where: `(l.id IS NULL OR ` + listsWith(p, PermView) + `)`},
	}
}

func hostProperties(p *auth.Principal) map[string]property {
	m := areaProperties(p)
	m["test"] = testProperty("hosts", "h")
	checks := ` JOIN host_checks k ON k.host_id=h.id`
	m["level"] = property{join: ` JOIN host_health x ON x.host_id=h.id`, value: `CASE x.level WHEN 1 THEN 'soft' WHEN 2 THEN 'hard' WHEN 3 THEN 'critical' ELSE CASE WHEN x.unknown='{}' THEN 'ok' ELSE 'unknown' END END`, where: hostsWith(p, permWarnings)}
	m["state"] = property{join: checks, value: `k.state`}
	m["os"] = property{join: checks, value: `coalesce(nullif(k.os, ''), 'none')`, label: `k.os`}
	m["support"] = property{join: checks + ` LEFT JOIN LATERAL release_of(k.os_product, k.os_version) r ON true`, value: support(`''`)}
	m["updates"] = property{join: checks, value: `CASE WHEN k.security > 0 THEN 'security' WHEN k.updates > 0 THEN 'normal' WHEN k.updates = 0 THEN 'none' ELSE 'unknown' END`}
	m["flaws"] = property{join: ` LEFT JOIN host_packages pk ON pk.host_id=h.id`, value: `CASE WHEN pk.compared_at IS NULL THEN 'unknown' WHEN pk.flaws_fixed > 0 THEN 'fixed' ELSE 'none' END`}
	m["tag"] = property{join: `, unnest(h.tags) t`, value: `t`, label: `t`}
	return m
}

// memberProperties are the same without "in none", which only the list of hosts can show.
func memberProperties(p *auth.Principal) map[string]property {
	m := areaProperties(p)
	for k, v := range m {
		v.join = map[string]string{"network": ` JOIN networks n ON h.ip <<= n.cidr`, "list": ` JOIN host_list_members lx ON lx.host_id=h.id JOIN host_lists l ON l.id=lx.list_id`}[k]
		m[k] = v
	}
	return m
}

func (q itemQuery) properties(p *auth.Principal) map[string]property {
	m := memberProperties(p)
	m["test"] = testProperty(q.kind, q.alias())
	switch q.kind {
	case "sites":
		m["support"] = property{value: support(`''`), where: siteProduct + ` <> ''`, released: true}
		m["kind"] = property{value: `w.kind`}
		m["certificate"] = property{value: `CASE WHEN NOT w.tls THEN 'none' WHEN w.cert_until IS NULL THEN 'unknown' WHEN w.cert_until <= now() THEN 'expired' WHEN w.cert_until <= now() + interval '30 days' THEN 'soon' ELSE 'ok' END`}
		m["core"] = property{value: core, where: `w.kind='wordpress'`}
		m["suspects"] = property{value: `CASE WHEN ` + suspects + ` > 0 THEN 'open' ELSE 'none' END`, where: `w.kind='wordpress'`}
		m["flaws"] = property{value: `CASE WHEN ` + siteFlaws + ` IS NULL THEN 'unknown' WHEN ` + siteFlaws + ` > 0 THEN 'any' ELSE 'none' END`, where: `w.kind='wordpress'`}
	case "apps":
		m["support"] = property{value: support(`a.source`), released: true}
		m["name"] = property{value: `a.name`, label: `a.name`}
	case "containers":
		m["support"] = property{value: support(`''`), released: true}
		m["state"] = property{value: `CASE WHEN ct.state IN ('running', 'restarting', 'paused', 'exited', 'created') THEN ct.state ELSE 'other' END`}
		m["image_state"] = property{value: imageState}
		m["flaws"] = property{value: `CASE WHEN NOT ` + compared + ` THEN 'unknown' WHEN ct.flaws_fixed > 0 THEN 'fixed' ELSE 'none' END`}
		m["risk"] = property{value: `CASE WHEN ct.risks = '' THEN 'none' ELSE 'any' END`}
		m["project"] = property{value: `ct.project`, label: `ct.project`, where: `ct.project <> ''`}
	}
	return m
}

func shares(ctx context.Context, q db.Querier, from, where string, by property, a pgx.NamedArgs) (*Shares, error) {
	out := &Shares{Items: []Share{}}
	if err := q.QueryRow(ctx, `SELECT count(*) FROM `+from+` WHERE `+where, a).Scan(&out.Total); err != nil {
		return nil, err
	}
	if by.where != "" {
		where += ` AND ` + by.where
	}
	if by.label == "" {
		by.label = `''`
	}
	a["shares"] = MaxShares
	rows, err := q.Query(ctx, `SELECT v, l, n, count(*) OVER () FROM (SELECT `+by.value+` AS v, `+by.label+` AS l, count(*) AS n FROM `+from+by.join+` WHERE `+where+` GROUP BY 1, 2) x ORDER BY n DESC, l, v LIMIT @shares`, a)
	if err != nil {
		return nil, err
	}
	var x Share
	var all int
	_, err = pgx.ForEachRow(rows, []any{&x.Value, &x.Label, &x.Count, &all}, func() error {
		out.Items = append(out.Items, x)
		return nil
	})
	out.More = max(0, all-len(out.Items))
	return out, err
}

// HostShares counts the hosts of a filter by a property.
func (s *Service) HostShares(ctx context.Context, p *auth.Principal, f Filter, by string) (*Shares, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	b, ok := hostProperties(p)[by]
	if !ok {
		return nil, apperr.BadRequest("err.filter")
	}
	where, a, err := f.where(p)
	if err != nil {
		return nil, err
	}
	return shares(ctx, s.Pool, `hosts h`, where, b, a)
}

// ItemShares does the same for websites, applications or containers.
func (s *Service) ItemShares(ctx context.Context, p *auth.Principal, kind string, f ItemFilter, by string) (*Shares, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	q := queries[kind]
	b, ok := q.properties(p)[by]
	if !ok {
		return nil, apperr.BadRequest("err.filter")
	}
	where, a, err := q.where(p, f)
	if err != nil {
		return nil, err
	}
	from := q.from
	if b.released || f.released() {
		from += q.release
	}
	return shares(ctx, s.Pool, from, where, b, a)
}

var queries = map[string]itemQuery{"sites": siteQuery, "apps": appQuery, "containers": containerQuery}

// VisibleHosts is the condition for the hosts h of a network or list (0: all)
// that the person may see and for which they also have the permission.
func VisibleHosts(p *auth.Principal, network, list int64, perm string) (string, pgx.NamedArgs, error) {
	where, a, err := Filter{Network: network, List: list}.where(p)
	return where + ` AND ` + hostsWith(p, perm), a, err
}

// WarningShares counts warnings w of the hosts h by a property; the condition
// for what the person sees comes from package warn.
func WarningShares(ctx context.Context, q db.Querier, p *auth.Principal, from, where, by string, a pgx.NamedArgs) (*Shares, error) {
	return SharesOnHosts(ctx, q, p, from, where, by, map[string]string{"rule": `w.rule`, "level": `(ARRAY['ok', 'soft', 'hard', 'critical'])[w.level + 1]`}, a)
}

// SharesOnHosts counts anything that is joined with the hosts h, by their
// networks and lists or by an expression of its own.
func SharesOnHosts(ctx context.Context, q db.Querier, p *auth.Principal, from, where, by string, own map[string]string, a pgx.NamedArgs) (*Shares, error) {
	m := memberProperties(p)
	for k, v := range own {
		m[k] = property{value: v}
	}
	b, ok := m[by]
	if !ok {
		return nil, apperr.BadRequest("err.filter")
	}
	return shares(ctx, q, from, where, b, a)
}
