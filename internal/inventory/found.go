package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Item is what websites, applications and containers have in common.
type Item struct {
	ID          int64      `json:"id"`
	Host        Ref        `json:"host"`
	Name        string     `json:"name"`
	Version     string     `json:"version"`
	Support     string     `json:"support"` // ok, soon, ended, unknown, package: the operating system takes care of it
	SupportEnds *string    `json:"support_ends"`
	Latest      string     `json:"latest"`  // newest version of this series, '' = not known
	Running     *bool      `json:"running"` // null: not known
	First       time.Time  `json:"first_seen"`
	Last        time.Time  `json:"last_seen"`
	Gone        *time.Time `json:"gone_at"` // no longer found since
	Comments    int        `json:"comments"`
	Responsible bool       `json:"responsible"`
	CanEdit     bool       `json:"can_edit"`
	CanComment  bool       `json:"can_comment"`
	Test        bool       `json:"test"`     // counts as a test system
	TestOwn     *bool      `json:"test_own"` // what is said for itself; null: like the container or server it is on
}

// Site is a website on a server.
type Site struct {
	Item
	Container  *Ref       `json:"container"` // it runs inside; null: directly on the server
	Server     string     `json:"server"`    // nginx, apache, tomcat
	Aliases    string     `json:"aliases"`
	Kind       string     `json:"kind"`
	Ports      string     `json:"ports"`
	Directory  string     `json:"directory"`
	Target     string     `json:"target"`
	TLS        bool       `json:"tls"`
	CertUntil  *time.Time `json:"cert_until"`
	CertIssuer string     `json:"cert_issuer"`
	CertNames  string     `json:"cert_names"`
	Config     string     `json:"config"`
	Core       string     `json:"core"`     // WordPress: ok, changed, unknown; '' = no WordPress
	Flaws      *int64     `json:"flaws"`    // known ones in the plugins and themes of a WordPress; null: not compared, or no WordPress
	Suspects   int        `json:"suspects"` // suspicious files of the WordPress nobody has looked at
}

// App is an application on a server.
type App struct {
	Item
	Container *Ref   `json:"container"`
	Place     string `json:"place"`
	Source    string `json:"source"` // package, other, '' = not known
	Account   string `json:"account"`
}

// ItemFilter narrows websites and applications. Empty fields do not filter.
type ItemFilter struct {
	Search      string
	Kind        string // of a website
	Name        string // of an application
	Version     string // or a series: "10" is also 10.6
	Support     string
	Certificate string // expired, soon (30 days), ok, unknown
	Core        string
	Suspects    string // open, none: suspicious files of a WordPress
	Expires     string // day on which the certificate of a website ends, or the support of the others
	OS          string // of a container
	Host        int64
	Network     int64
	List        int64
	Contact     int64  // responsible for it or its server; -1: nobody is
	Container   int64  // inside this one
	State       string // the others: of a container
	ImageState  string
	Flaws       string // in containers: fixed (with a correction), none, unknown; in the plugins and themes of a WordPress: any, none, unknown
	Risk        string // any, none
	Project     string
	Gone        bool   // only those no longer found
	Test        string // yes, no
	Sort        string
	Page, Limit int
}

// released: the filter asks how long a version is supported.
func (f ItemFilter) released() bool { return f.Support != "" || f.Expires != "" }

// inSeries: a version is the one asked for or belongs to its series.
func inSeries(col, arg string) string {
	return `(` + arg + `::text = '' OR ` + col + ` = ` + arg + ` OR starts_with(` + col + `, ` + arg + ` || '.') OR starts_with(` + col + `, ` + arg + ` || '-'))`
}

// support of the row with the product, version and source, r is its release.
func support(source string) string {
	return `CASE WHEN ` + source + ` = 'package' THEN 'package' WHEN r.release IS NULL THEN 'unknown' WHEN r.ended OR r.ends_on <= current_date THEN 'ended'
		WHEN r.ends_on <= current_date + 90 THEN 'soon' WHEN NOT r.ended OR r.ends_on IS NOT NULL THEN 'ok' ELSE 'unknown' END`
}

// kindProducts: the products of the kinds of websites (package versions has those of the applications).
const siteProduct = `CASE WHEN w.kind IN ('wordpress', 'joomla', 'drupal', 'typo3', 'nextcloud', 'mediawiki', 'moodle') THEN w.kind ELSE '' END`

// core: how the files of the WordPress in the folder of the website compare.
const core = `CASE WHEN w.kind='wordpress' THEN coalesce((SELECT i->>'core' FROM host_results x, jsonb_array_elements(x.data->'installs') i
	WHERE x.host_id=w.host_id AND w.container_id IS NULL AND x.module='wordpress' AND i->>'directory'=w.directory LIMIT 1), 'unknown') ELSE '' END`

// suspects counts the suspicious files nobody has looked at.
const suspects = `CASE WHEN w.kind='wordpress' AND w.container_id IS NULL THEN (SELECT count(*) FROM wordpress_suspects x WHERE x.host_id=w.host_id AND x.directory=w.directory
	AND x.gone_at IS NULL AND x.accepted_at IS NULL) ELSE 0 END`

type itemQuery struct {
	kind, from, release, version, cols, search string // release joins r, how long the version is supported
	sorts                                      map[string]string
}

var siteQuery = itemQuery{
	kind:    "sites",
	from:    `sites w JOIN hosts h ON h.id=w.host_id LEFT JOIN containers k ON k.id=w.container_id`,
	version: "w.version",
	release: ` LEFT JOIN LATERAL release_of(` + siteProduct + `, w.version) r ON true`,
	cols: `w.name, w.version, ` + `CASE WHEN ` + siteProduct + `='' THEN '' ELSE ` + support(`''`) + ` END, r.ends_on::text, coalesce(r.latest, ''), w.running, w.first_seen, w.last_seen, w.gone_at,
		w.container_id, coalesce(k.label, ''), w.server, w.aliases, w.kind, w.ports, w.directory, w.target, w.tls, w.cert_until, w.cert_issuer, w.cert_names, w.config, ` + core + `, ` + suspects + `, ` + siteFlaws,
	search: `concat_ws(' ', w.name, w.aliases, w.kind, w.version, w.directory, w.target, k.label, h.name::text, h.address)`,
	sorts:  map[string]string{"name": "lower(w.name)", "kind": "w.kind", "version": "w.version", "host": "h.name", "directory": "w.directory", "certificate": "w.cert_until %s NULLS LAST, w.id"},
}

var appQuery = itemQuery{
	kind:    "apps",
	from:    `apps a JOIN hosts h ON h.id=a.host_id LEFT JOIN containers k ON k.id=a.container_id`,
	version: "a.version",
	release: ` LEFT JOIN LATERAL release_of(a.product, a.version) r ON a.source <> 'package'`,
	cols: `a.name, a.version, ` + support("a.source") + `, r.ends_on::text, coalesce(r.latest, ''), a.running, a.first_seen, a.last_seen, a.gone_at,
		a.container_id, coalesce(k.label, ''), a.place, a.source, a.account`,
	search: `concat_ws(' ', a.name, a.version, a.place, a.account, h.name::text, h.address)`,
	sorts:  map[string]string{"name": "lower(a.name)", "version": "a.version", "host": "h.name", "support": "r.ends_on %s NULLS LAST, a.id"},
}

func (q itemQuery) alias() string { return Kinds[q.kind].alias }

func (q itemQuery) columns(p *auth.Principal) string {
	k := Kinds[q.kind]
	return k.alias + `.id, h.id, h.name::text, ` + q.cols + `, (SELECT count(*) FROM comments c WHERE c.` + k.column + `=` + k.alias + `.id),
		` + q.duty("") + `, ` + hostsWith(p, PermEdit) + `, ` + hostsWith(p, PermComment) + `, ` + TestSystem(q.kind, k.alias) + `, ` + k.alias + `.test`
}

// duty: somebody is responsible for it or for its server.
func (q itemQuery) duty(and string) string {
	k := Kinds[q.kind]
	return `(EXISTS (SELECT 1 FROM duties d WHERE d.` + k.column + `=` + k.alias + `.id` + and + `) OR h.id IN (` + withDuty(and) + `))`
}

func (q itemQuery) where(p *auth.Principal, f ItemFilter) (string, pgx.NamedArgs, error) {
	al := q.alias()
	a := pgx.NamedArgs{"version": f.Version}
	c := []string{hostsWith(p, PermView), `h.deleted_at IS NULL`, al + `.gone_at IS NULL`, inSeries(q.version, "@version")}
	if f.Gone {
		c[2] = al + `.gone_at IS NOT NULL`
	}
	if len(f.Search) > 200 {
		return "", nil, apperr.BadRequest("err.search")
	}
	for i, w := range strings.Fields(strings.ToLower(f.Search)) {
		k := "q" + strconv.Itoa(i)
		a[k] = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(w) + "%"
		c = append(c, `lower(`+q.search+` COLLATE "default") LIKE @`+k)
	}
	if f.Kind != "" && q.kind == "sites" {
		a["kind"] = f.Kind
		c = append(c, `w.kind=@kind`)
	}
	if f.Name != "" && q.kind == "apps" {
		a["name"] = f.Name
		c = append(c, `a.name=@name`)
	}
	if f.Support != "" {
		a["support"] = f.Support
		switch q.kind {
		case "apps":
			c = append(c, support("a.source")+` = @support`)
		case "containers":
			c = append(c, support("''")+` = @support`)
		default:
			c = append(c, siteProduct+` <> ''`, support("''")+` = @support`)
		}
	}
	if f.Certificate != "" && q.kind == "sites" {
		cond, ok := map[string]string{"expired": `w.cert_until <= now()`, "soon": `w.cert_until > now() AND w.cert_until <= now() + interval '30 days'`,
			"ok": `w.cert_until > now() + interval '30 days'`, "unknown": `w.tls AND w.cert_until IS NULL`, "none": `NOT w.tls`}[f.Certificate]
		if !ok {
			return "", nil, apperr.BadRequest("err.filter")
		}
		c = append(c, cond)
	}
	if f.OS != "" && q.kind == "containers" {
		a["os"] = f.OS
		c = append(c, `ct.os_name=@os`)
	}
	if f.Expires != "" {
		day, err := time.Parse(time.DateOnly, f.Expires)
		if err != nil {
			return "", nil, apperr.BadRequest("err.filter")
		}
		a["expires"], a["zone"] = day, Zone(p)
		if q.kind != "sites" {
			c = append(c, `r.ends_on = @expires::date`)
		} else {
			c = append(c, `w.cert_until >= @expires::date::timestamp AT TIME ZONE @zone AND w.cert_until < (@expires::date + 1)::timestamp AT TIME ZONE @zone`)
		}
	}
	if f.Core != "" && q.kind == "sites" {
		a["core"] = f.Core
		c = append(c, core+` = @core`)
	}
	if f.Suspects != "" && q.kind == "sites" {
		cond, ok := map[string]string{"open": ` > 0`, "none": ` = 0`}[f.Suspects]
		if !ok {
			return "", nil, apperr.BadRequest("err.filter")
		}
		c = append(c, `w.kind='wordpress'`, suspects+cond)
	}
	if f.Flaws != "" && q.kind == "sites" {
		cond, ok := map[string]string{"any": ` > 0`, "none": ` = 0`, "unknown": ` IS NULL`}[f.Flaws]
		if !ok {
			return "", nil, apperr.BadRequest("err.filter")
		}
		c = append(c, `w.kind='wordpress'`, siteFlaws+cond)
	}
	if q.kind == "containers" {
		more, ok := containerWhere(f, a)
		if !ok {
			return "", nil, apperr.BadRequest("err.filter")
		}
		c = append(c, more...)
	} else if f.Container != 0 {
		a["container"] = f.Container
		c = append(c, al+`.container_id=@container`)
	}
	if cond, err := testWhere(f.Test, q.kind, al); err != nil {
		return "", nil, err
	} else if cond != "" {
		c = append(c, cond)
	}
	if f.Host != 0 {
		a["host"] = f.Host
		c = append(c, `h.id=@host`)
	}
	if f.Network != 0 {
		a["network"] = f.Network
		c = append(c, `h.ip <<= (SELECT n.cidr FROM networks n WHERE n.id=@network AND `+networksWith(p, PermView)+`)`)
	}
	if f.List != 0 {
		a["list"] = f.List
		c = append(c, `h.id IN (SELECT lm.host_id FROM host_list_members lm JOIN host_lists l ON l.id=lm.list_id WHERE l.id=@list AND `+listsWith(p, PermView)+`)`)
	}
	switch {
	case f.Contact > 0: // who is responsible is personal data
		a["contact"] = f.Contact
		c = append(c, hostsWith(p, PermContactsRead), q.duty(` AND d.contact_id=@contact`))
	case f.Contact < 0:
		// once for each server, not for each of its websites
		c = append(c, `h.id IN (SELECT h.id FROM hosts h WHERE h.deleted_at IS NULL AND `+noDuty()+`)`,
			`NOT EXISTS (SELECT 1 FROM duties d WHERE d.`+Kinds[q.kind].column+`=`+al+`.id)`)
	}
	return strings.Join(c, "\n\t\tAND "), args(p, a), nil
}

func (q itemQuery) order(sort string) (string, error) {
	key, desc := strings.CutPrefix(sort, "-")
	if key == "" {
		key = "name"
	}
	col, ok := q.sorts[key]
	if !ok {
		return "", apperr.BadRequest("err.sort")
	}
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	return strings.ReplaceAll(col, "%s", dir) + " " + dir + ", " + q.alias() + ".id " + dir, nil
}

func (i *Item) into(more ...any) []any {
	return append([]any{&i.ID, &i.Host.ID, &i.Host.Name, &i.Name, &i.Version, &i.Support, &i.SupportEnds, &i.Latest, &i.Running, &i.First, &i.Last, &i.Gone}, append(more, &i.Comments, &i.Responsible, &i.CanEdit, &i.CanComment, &i.Test, &i.TestOwn)...)
}

type inContainer struct {
	id    *int64
	label string
}

func (c inContainer) ref() *Ref {
	if c.id == nil {
		return nil
	}
	return &Ref{ID: *c.id, Name: c.label}
}

func scanSite(r pgx.CollectableRow) (Site, error) {
	var s Site
	var in inContainer
	err := r.Scan(s.into(&in.id, &in.label, &s.Server, &s.Aliases, &s.Kind, &s.Ports, &s.Directory, &s.Target, &s.TLS, &s.CertUntil, &s.CertIssuer, &s.CertNames, &s.Config, &s.Core, &s.Suspects, &s.Flaws)...)
	s.Container = in.ref()
	return s, err
}

func scanApp(r pgx.CollectableRow) (App, error) {
	var a App
	var in inContainer
	err := r.Scan(a.into(&in.id, &in.label, &a.Place, &a.Source, &a.Account)...)
	a.Container = in.ref()
	return a, err
}

// ItemPage is a page of websites or applications.
type ItemPage[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
	Page  int `json:"page"`
	Limit int `json:"limit"`
}

func items[T any](ctx context.Context, s *Service, p *auth.Principal, q itemQuery, f ItemFilter, scan pgx.RowToFunc[T]) (*ItemPage[T], error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Page < 1 || f.Page > 1_000_000 {
		f.Page = 1
	}
	if !slices.Contains(Limits, f.Limit) && f.Limit != exportLimit {
		return nil, apperr.BadRequest("err.limit")
	}
	order, err := q.order(f.Sort)
	if err != nil {
		return nil, err
	}
	where, a, err := q.where(p, f)
	if err != nil {
		return nil, err
	}
	from := q.from // without the support where nothing depends on it, that is much faster
	if f.released() || strings.TrimPrefix(f.Sort, "-") == "support" {
		from += q.release
	}
	out := &ItemPage[T]{Page: f.Page, Limit: f.Limit}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM `+from+` WHERE `+where, a).Scan(&out.Total); err != nil {
		return nil, err
	}
	a["limit"], a["offset"] = f.Limit, (f.Page-1)*f.Limit
	al := q.alias()
	rows, err := s.Pool.Query(ctx, `SELECT `+q.columns(p)+` FROM `+q.from+q.release+` WHERE `+al+`.id IN (
		SELECT `+al+`.id FROM `+from+` WHERE `+where+` ORDER BY `+order+` LIMIT @limit OFFSET @offset) ORDER BY `+order, a)
	if err != nil {
		return nil, err
	}
	if out.Items, err = pgx.CollectRows(rows, scan); out.Items == nil {
		out.Items = []T{}
	}
	return out, err
}

func item[T any](ctx context.Context, q db.Querier, p *auth.Principal, iq itemQuery, id int64, scan pgx.RowToFunc[T]) (*T, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT `+iq.columns(p)+` FROM `+iq.from+iq.release+` WHERE `+iq.alias()+`.id=@id AND h.deleted_at IS NULL AND `+hostsWith(p, PermView), args(p, pgx.NamedArgs{"id": id}))
	if err != nil {
		return nil, err
	}
	v, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	return &v, err
}

// Sites lists the websites the person may see.
func (s *Service) Sites(ctx context.Context, p *auth.Principal, f ItemFilter) (*ItemPage[Site], error) {
	return items(ctx, s, p, siteQuery, f, scanSite)
}

// Apps lists the applications the person may see.
func (s *Service) Apps(ctx context.Context, p *auth.Principal, f ItemFilter) (*ItemPage[App], error) {
	return items(ctx, s, p, appQuery, f, scanApp)
}

// App returns one application.
func (s *Service) App(ctx context.Context, p *auth.Principal, id int64) (*App, error) {
	return item(ctx, s.Pool, p, appQuery, id, scanApp)
}

// Extension is a plugin or theme of a WordPress.
type Extension struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Slug    string `json:"slug"`
	Files   string `json:"files"` // of a plugin: ok, missing, changed, other, unknown
	Version string `json:"version"`
	Latest  string `json:"latest"` // at wordpress.org, '' = not known
	Known   *bool  `json:"known"`  // false: not, or no longer, at wordpress.org; null: not asked
	// Flaws are the known ones of this version.
	Flaws []ExtensionFlaw `json:"flaws"`
}

// CoreFile is one that is not as WordPress published it.
type CoreFile struct {
	File   string `json:"file"`
	Change string `json:"change"` // changed, missing, extra
}

// SiteDetail is a website with what is known about its WordPress.
type SiteDetail struct {
	Site
	Files      []CoreFile  `json:"files"`
	Extensions []Extension `json:"extensions"`
	Compared   *time.Time  `json:"compared_at"` // when the files were last compared
}

// Site returns one website.
func (s *Service) Site(ctx context.Context, p *auth.Principal, id int64) (*SiteDetail, error) {
	w, err := item(ctx, s.Pool, p, siteQuery, id, scanSite)
	if err != nil {
		return nil, err
	}
	out := &SiteDetail{Site: *w, Files: []CoreFile{}, Extensions: []Extension{}}
	if w.Kind != "wordpress" || w.Container != nil { // inside of containers files are not compared
		return out, nil
	}
	var files, extensions []byte
	err = s.Pool.QueryRow(ctx, `SELECT r.checked_at, coalesce((SELECT jsonb_agg(f) FROM jsonb_array_elements(r.data->'files') f WHERE f->>'directory'=$2), '[]'),
		coalesce((SELECT jsonb_agg(e || jsonb_build_object('latest', coalesce(x.latest, ''), 'known', x.known, 'flaws', coalesce((SELECT jsonb_agg(jsonb_build_object('flaw', v.flaw, 'fixed', v.fixed, 'up_to', v.upto) ORDER BY v.flaw DESC) FROM wordpress_flaws v
			WHERE v.host_id=$1 AND v.directory=$2 AND v.kind=e->>'kind' AND v.slug=e->>'slug'), '[]')) ORDER BY e->>'kind', lower(e->>'name')) FROM jsonb_array_elements(r.data->'extensions') e
			LEFT JOIN wordpress_extensions x ON x.kind=e->>'kind' AND x.slug=e->>'slug' WHERE e->>'directory'=$2), '[]')
		FROM host_results r WHERE r.host_id=$1 AND r.module='wordpress'`, w.Host.ID, w.Directory).Scan(&out.Compared, &files, &extensions)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	return out, errors.Join(json.Unmarshal(files, &out.Files), json.Unmarshal(extensions, &out.Extensions))
}

// Count is how often something is there.
type Count struct {
	Name        string  `json:"name"`
	Version     string  `json:"version"`
	Count       int     `json:"count"`
	Hosts       int     `json:"hosts"`
	Support     string  `json:"support"`
	SupportEnds *string `json:"support_ends"`
}

func (s *Service) counts(ctx context.Context, p *auth.Principal, q itemQuery, name, support string) ([]Count, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	al := q.alias()
	rows, err := s.Pool.Query(ctx, `SELECT `+name+`, `+al+`.version, count(*), count(DISTINCT h.id), `+support+`, r.ends_on::text FROM `+q.from+q.release+`
		WHERE h.deleted_at IS NULL AND `+al+`.gone_at IS NULL AND `+hostsWith(p, PermView)+` GROUP BY 1, 2, 5, 6 ORDER BY lower(`+name+`), 1, `+al+`.version`, args(p, nil))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Count])
	if out == nil {
		out = []Count{}
	}
	return out, err
}

// AppVersions says which versions of which applications there are.
func (s *Service) AppVersions(ctx context.Context, p *auth.Principal) ([]Count, error) {
	return s.counts(ctx, p, appQuery, "a.name", support("a.source"))
}

// SiteKinds is the same for the kinds of websites.
func (s *Service) SiteKinds(ctx context.Context, p *auth.Principal) ([]Count, error) {
	return s.counts(ctx, p, siteQuery, "w.kind", support("''"))
}

// ItemDuties returns who is responsible for a website or an application.
func (s *Service) ItemDuties(ctx context.Context, p *auth.Principal, kind string, id int64) ([]Duty, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	k := Kinds[kind]
	if err := k.may(ctx, s.Pool, p, id, PermView); err != nil {
		return nil, err
	}
	var host int64
	if err := s.Pool.QueryRow(ctx, `SELECT host_id FROM `+k.table+` WHERE id=$1`, id).Scan(&host); err != nil {
		return nil, err
	}
	d, err := s.duties(ctx, p, `h.id=@id`, k.column, args(p, pgx.NamedArgs{"id": host, "own": id}))
	if err != nil {
		return nil, err
	}
	if d[host] == nil {
		return []Duty{}, nil
	}
	return d[host], nil
}

// Forget deletes a website, application or container that is no longer found, with its
// comments. One that is there would come back with the next check.
func (s *Service) Forget(ctx context.Context, p *auth.Principal, kind string, id int64) error {
	if err := needSomewhere(p, PermEdit); err != nil {
		return err
	}
	k := Kinds[kind]
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := k.may(ctx, tx, p, id, PermEdit); err != nil {
			return err
		}
		var before map[string]any
		var gone bool
		if err := tx.QueryRow(ctx, `SELECT gone_at IS NOT NULL FROM `+k.table+` WHERE id=$1 FOR UPDATE`, id).Scan(&gone); err != nil {
			return err
		}
		if !gone {
			return apperr.Conflict("err.still_there")
		}
		// the change log keeps what people wrote
		if err := tx.QueryRow(ctx, `SELECT to_jsonb(o) || jsonb_build_object('comments', (SELECT jsonb_agg(jsonb_build_object('field', c.field, 'body', c.body, 'author_id', c.author_id, 'created_at', c.created_at) ORDER BY c.id) FROM comments c WHERE c.`+k.column+`=o.id),
			'duties', (SELECT jsonb_agg(jsonb_build_object('duty', d.duty, 'contact_id', d.contact_id)) FROM duties d WHERE d.`+k.column+`=o.id),
			'privacy', (SELECT jsonb_strip_nulls(to_jsonb(x)) FROM privacy x WHERE x.`+k.column+`=o.id)) FROM `+k.table+` o WHERE o.id=$1`, id).Scan(&before); err != nil {
			return err
		}
		if kind == "containers" { // what was found inside goes with it
			var inside []any
			if err := tx.QueryRow(ctx, `SELECT coalesce(jsonb_agg(to_jsonb(o) || jsonb_build_object('comments', (SELECT jsonb_agg(jsonb_build_object('field', c.field, 'body', c.body, 'author_id', c.author_id, 'created_at', c.created_at) ORDER BY c.id) FROM comments c WHERE c.app_id=o.app OR c.site_id=o.site),
				'duties', (SELECT jsonb_agg(jsonb_build_object('duty', d.duty, 'contact_id', d.contact_id)) FROM duties d WHERE d.app_id=o.app OR d.site_id=o.site),
				'privacy', (SELECT jsonb_strip_nulls(to_jsonb(x)) FROM privacy x WHERE x.app_id=o.app OR x.site_id=o.site))), '[]')
				FROM (SELECT id AS app, NULL::bigint AS site, name, version FROM apps WHERE container_id=$1 UNION ALL SELECT NULL, id, name, version FROM sites WHERE container_id=$1) o`, id).Scan(&inside); err != nil {
				return err
			}
			before["inside"] = inside
		}
		if _, err := tx.Exec(ctx, `DELETE FROM `+k.table+` WHERE id=$1`, id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, k.entity+".delete", k.entity, id, before, nil)
	})
}
