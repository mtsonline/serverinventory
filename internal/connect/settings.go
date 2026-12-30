package connect

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

// Settings of a connection at one place. nil: nothing set here, the next
// wider place decides (host, list, smallest network, larger networks, everywhere).
type Settings struct {
	Method      *string  `json:"method"` // ssh, helper, off
	Port        *int     `json:"port"`
	Route       *string  `json:"route"` // direct, jump, outpost
	JumpHost    *int64   `json:"jump_host_id"`
	Outpost     *int64   `json:"outpost_id"`
	Visit       *bool    `json:"visit"`       // read contact pages of websites nobody is responsible for
	Legacy      *bool    `json:"legacy"`      // also allow outdated algorithms, for old systems
	Credentials *[]int64 `json:"credentials"` // tried in this order
}

// columns of connections by kind ("" is the place for everywhere).
var columns = map[string]string{"hosts": "host_id", "lists": "list_id", "networks": "network_id"}

func place(kind string) string {
	if c, ok := columns[kind]; ok {
		return c + ` = $1`
	}
	return `$1 = 0 AND num_nonnulls(host_id, list_id, network_id) = 0`
}

const settingsCols = `n.method, n.port, n.route, n.jump_host_id, n.outpost_id, n.legacy, n.visit,
	CASE WHEN n.own_credentials THEN ARRAY(SELECT credential_id FROM connection_credentials WHERE connection_id=n.id ORDER BY position) END`

func settings(ctx context.Context, q db.Querier, kind string, id int64) (*Settings, error) {
	var s Settings
	var ids []int64
	err := q.QueryRow(ctx, `SELECT `+settingsCols+` FROM connections n WHERE `+place(kind), id).Scan(&s.Method, &s.Port, &s.Route, &s.JumpHost, &s.Outpost, &s.Legacy, &s.Visit, &ids)
	if errors.Is(err, pgx.ErrNoRows) {
		return &s, nil
	}
	if ids != nil {
		s.Credentials = &ids
	}
	return &s, err
}

// may checks the permission for a place: "" (everywhere) needs it without a limit.
func may(ctx context.Context, q db.Querier, p *auth.Principal, kind string, id int64, perm string) error {
	if kind == "" {
		return need(p, perm, PermEdit)
	}
	if p.Has(PermEdit) {
		perm = PermEdit
	}
	return inventory.May(ctx, q, p, kind, id, perm)
}

// Settings returns what is set at one place.
func (s *Service) Settings(ctx context.Context, p *auth.Principal, kind string, id int64) (*Settings, error) {
	if err := may(ctx, s.Pool, p, kind, id, PermView); err != nil {
		return nil, err
	}
	return settings(ctx, s.Pool, kind, id)
}

func (in *Settings) clean(everywhere bool) error {
	bad := in.Method != nil && !slices.Contains([]string{"ssh", "helper", "off"}, *in.Method) ||
		in.Port != nil && (*in.Port < 1 || *in.Port > 65535) ||
		in.Route != nil && !slices.Contains([]string{"direct", "jump", "outpost"}, *in.Route) ||
		(in.Route != nil && *in.Route == "jump") != (in.JumpHost != nil) ||
		(in.Route != nil && *in.Route == "outpost") != (in.Outpost != nil) ||
		in.Credentials != nil && len(*in.Credentials) > 100 ||
		everywhere && (in.Method == nil || in.Port == nil || in.Route == nil || in.Legacy == nil || in.Visit == nil || in.Credentials == nil)
	if bad {
		return apperr.BadRequest("err.connection")
	}
	return nil
}

// SaveSettings replaces what is set at one place. Everywhere (kind "") all
// fields need a value.
func (s *Service) SaveSettings(ctx context.Context, p *auth.Principal, kind string, id int64, in Settings) error {
	if err := need(p, PermEdit); err != nil {
		return err
	}
	if err := in.clean(kind == ""); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := may(ctx, tx, p, kind, id, PermEdit); err != nil {
			return err
		}
		if in.JumpHost != nil {
			if err := inventory.May(ctx, tx, p, "hosts", *in.JumpHost, inventory.PermView); err != nil {
				return apperr.BadRequest("err.connection_jump")
			}
		}
		before, err := settings(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		var conn int64
		if kind == "" {
			err = tx.QueryRow(ctx, `UPDATE connections SET method=$1, port=$2, route=$3, jump_host_id=$4, outpost_id=$5, legacy=$6, visit=$7, updated_at=now()
				WHERE num_nonnulls(host_id, list_id, network_id) = 0 RETURNING id`, in.Method, in.Port, in.Route, in.JumpHost, in.Outpost, in.Legacy, in.Visit).Scan(&conn)
		} else {
			err = tx.QueryRow(ctx, `INSERT INTO connections (`+columns[kind]+`, method, port, route, jump_host_id, outpost_id, legacy, own_credentials, visit) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
				ON CONFLICT (host_id, list_id, network_id) DO UPDATE SET method=$2, port=$3, route=$4, jump_host_id=$5, outpost_id=$6, legacy=$7, own_credentials=$8, visit=$9, updated_at=now() RETURNING id`,
				id, in.Method, in.Port, in.Route, in.JumpHost, in.Outpost, in.Legacy, in.Credentials != nil, in.Visit).Scan(&conn)
		}
		if db.IsForeignKeyViolation(err) { // the outpost was deleted meanwhile
			return apperr.BadRequest("err.connection")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM connection_credentials WHERE connection_id=$1`, conn); err != nil {
			return err
		}
		if in.Credentials != nil {
			_, err := tx.Exec(ctx, `INSERT INTO connection_credentials (connection_id, credential_id, position) SELECT $1, id, n FROM unnest($2::bigint[]) WITH ORDINALITY x (id, n)`, conn, *in.Credentials)
			if db.IsForeignKeyViolation(err) || db.IsUniqueViolation(err) {
				return apperr.BadRequest("err.connection")
			}
			if err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM connections WHERE id=$1 AND num_nonnulls(method, port, route, legacy, visit) = 0 AND NOT own_credentials`, conn); err != nil {
			return err
		}
		// websites that were not to be visited: look again what counts now. What a visit finds that
		// runs right now with the old settings does not count: without its lease it writes nothing.
		if _, err := tx.Exec(ctx, `UPDATE site_visits SET next_at=now(), lease_until=NULL WHERE state='off' OR lease_until IS NOT NULL`); err != nil {
			return err
		}
		entity := "settings"
		if kind != "" {
			entity = inventory.Entity(kind)
		}
		if err := retry(ctx, tx, `($1 = 0 AND $2 = '' OR k.state IN ('jump', 'outpost') OR `+map[string]string{
			"":         `false`,
			"hosts":    `k.host_id = $1`,
			"lists":    `k.host_id IN (SELECT host_id FROM host_list_members WHERE list_id = $1)`,
			"networks": `k.host_id IN (SELECT h.id FROM hosts h JOIN networks w ON h.ip <<= w.cidr WHERE w.id = $1)`,
		}[kind]+`)`, id, kind); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "connection.save", entity, id, before, in)
	})
}

// UseHelper sets at the host itself that its helper checks it, or takes that
// back: then the settings of its lists and networks count again.
func UseHelper(ctx context.Context, tx pgx.Tx, host int64, on bool) error {
	var err error
	if on {
		_, err = tx.Exec(ctx, `INSERT INTO connections (host_id, method) VALUES ($1, 'helper') ON CONFLICT (host_id, list_id, network_id) DO UPDATE SET method='helper', updated_at=now()`, host)
	} else {
		if _, err = tx.Exec(ctx, `UPDATE connections SET method=NULL, updated_at=now() WHERE host_id=$1 AND method='helper'`, host); err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM connections WHERE host_id=$1 AND num_nonnulls(method, port, route, legacy, visit) = 0 AND NOT own_credentials`, host)
		}
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE host_checks SET next_at=clock_timestamp(), failures=0, skip=0 WHERE host_id=$1`, host)
	return err
}

// Source says where a setting comes from.
type Source struct {
	Kind string `json:"kind"` // host, list, network, global
	ID   int64  `json:"id"`
	Name string `json:"name"` // empty: the person may not see it
	CIDR string `json:"cidr,omitempty"`
}

// Conflict: two lists of the host say different things and nothing at the host decides.
type Conflict struct {
	Setting string   `json:"setting"`
	Lists   []Source `json:"lists"`
}

// Effective is what counts for one host.
type Effective struct {
	Method   string `json:"method"`
	Port     int    `json:"port"`
	Route    string `json:"route"`
	JumpHost int64  `json:"jump_host_id"` // 0: none, or it does not exist any more
	Outpost  int64  `json:"outpost_id"`   // 0: none, or it does not exist any more
	// OutpostLogsIn: the outpost logs in itself, with credentials only it can open.
	OutpostLogsIn bool              `json:"outpost_logs_in"`
	Legacy        bool              `json:"legacy"`
	Visit         bool              `json:"visit"`
	Credentials   []int64           `json:"credentials"`
	From          map[string]Source `json:"from"` // by setting: method, port, route, legacy, visit, credentials
	Conflicts     []Conflict        `json:"conflicts"`
}

type layer struct {
	rank int // 0 host, 1 lists, 2+ networks from small to large, last everywhere
	from Source
	set  Settings
}

// Resolve works out what counts for a host. Every setting is looked for on
// its own: a network can set the way and a host its credentials.
func Resolve(ctx context.Context, q db.Querier, host int64) (*Effective, error) {
	layers, err := places(ctx, q, `n.host_id=$1 OR n.list_id IN (SELECT list_id FROM host_list_members WHERE host_id=$1)
		OR n.network_id IN (SELECT x.id FROM networks x JOIN hosts h ON h.ip <<= x.cidr WHERE h.id=$1)`, host)
	if err != nil {
		return nil, err
	}
	e := settle(layers)
	if e.Route == "jump" && e.JumpHost == host { // the jump host of a network is usually in this network itself
		e.Route, e.JumpHost = "direct", 0
	}
	if e.Outpost != 0 {
		if err := q.QueryRow(ctx, `SELECT logs_in FROM outposts WHERE id=$1`, e.Outpost).Scan(&e.OutpostLogsIn); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	return e, nil
}

// ResolveNetwork works out what counts for a network itself, for the search in it.
func ResolveNetwork(ctx context.Context, q db.Querier, network int64) (*Effective, error) {
	layers, err := places(ctx, q, `n.network_id IN (SELECT x.id FROM networks x JOIN networks y ON y.cidr <<= x.cidr WHERE y.id=$1)`, network)
	if err != nil {
		return nil, err
	}
	return settle(layers), nil
}

// places reads the settings that match the condition and those for everywhere, the most exact first.
func places(ctx context.Context, q db.Querier, where string, id int64) ([]layer, error) {
	rows, err := q.Query(ctx, `SELECT CASE WHEN n.host_id IS NOT NULL THEN 0 WHEN n.list_id IS NOT NULL THEN 1 WHEN n.network_id IS NOT NULL THEN 200 - masklen(w.cidr) ELSE 1000 END AS rank,
		CASE WHEN n.host_id IS NOT NULL THEN 'host' WHEN n.list_id IS NOT NULL THEN 'list' WHEN n.network_id IS NOT NULL THEN 'network' ELSE 'global' END,
		coalesce(n.host_id, n.list_id, n.network_id, 0), coalesce(l.name, w.name, ''), coalesce(w.cidr::text, ''), `+settingsCols+`
		FROM connections n LEFT JOIN host_lists l ON l.id=n.list_id LEFT JOIN networks w ON w.id=n.network_id
		WHERE `+where+` OR num_nonnulls(n.host_id, n.list_id, n.network_id) = 0
		ORDER BY rank, lower(l.name), n.id`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (layer, error) {
		var l layer
		var ids []int64
		err := r.Scan(&l.rank, &l.from.Kind, &l.from.ID, &l.from.Name, &l.from.CIDR, &l.set.Method, &l.set.Port, &l.set.Route, &l.set.JumpHost, &l.set.Outpost, &l.set.Legacy, &l.set.Visit, &ids)
		if ids != nil {
			l.set.Credentials = &ids
		}
		return l, err
	})
}

// settle takes each setting from the most exact place that has it.
func settle(layers []layer) *Effective {
	e := &Effective{Method: "ssh", Port: 22, Route: "direct", Credentials: []int64{}, From: map[string]Source{}, Conflicts: []Conflict{}}
	pick(e, layers, "method", func(s Settings) *string { return s.Method }, equal, func(v string) { e.Method = v })
	pick(e, layers, "port", func(s Settings) *int { return s.Port }, equal, func(v int) { e.Port = v })
	type way struct {
		route         string
		jump, outpost int64
	}
	pick(e, layers, "route", func(s Settings) *way {
		if s.Route == nil {
			return nil
		}
		w := way{route: *s.Route}
		if s.JumpHost != nil {
			w.jump = *s.JumpHost
		}
		if s.Outpost != nil {
			w.outpost = *s.Outpost
		}
		return &w
	}, equal, func(v way) { e.Route, e.JumpHost, e.Outpost = v.route, v.jump, v.outpost })
	pick(e, layers, "legacy", func(s Settings) *bool { return s.Legacy }, equal, func(v bool) { e.Legacy = v })
	pick(e, layers, "visit", func(s Settings) *bool { return s.Visit }, equal, func(v bool) { e.Visit = v })
	pick(e, layers, "credentials", func(s Settings) *[]int64 { return s.Credentials }, slices.Equal, func(v []int64) { e.Credentials = v })
	return e
}

func equal[T comparable](a, b T) bool { return a == b }

// pick finds one setting: the first place (by rank) that has it. Lists have
// the same rank, so different values there are a conflict.
func pick[T any](e *Effective, layers []layer, name string, get func(Settings) *T, same func(a, b T) bool, use func(T)) {
	for i, l := range layers {
		v := get(l.set)
		if v == nil {
			continue
		}
		differ := []Source{l.from}
		clash := false
		for _, o := range layers[i+1:] {
			if w := get(o.set); w != nil && o.rank == l.rank {
				differ = append(differ, o.from)
				clash = clash || !same(*v, *w)
			}
		}
		if clash {
			e.Conflicts = append(e.Conflicts, Conflict{Setting: name, Lists: differ})
			return
		}
		use(*v)
		e.From[name] = l.from
		return
	}
}

// HostEffective is what counts for a host, with names for the person.
type HostEffective struct {
	Effective
	JumpName    string `json:"jump_host"`
	OutpostName string `json:"outpost"`
	Names       []Name `json:"credential_names"`
}

// Name of a credential in the order it is tried.
type Name struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username"`
	Enabled  bool   `json:"enabled"`
}

// Effective returns what counts for a host and where it comes from.
func (s *Service) Effective(ctx context.Context, p *auth.Principal, host int64) (*HostEffective, error) {
	if err := may(ctx, s.Pool, p, "hosts", host, PermView); err != nil {
		return nil, err
	}
	e, err := Resolve(ctx, s.Pool, host)
	if err != nil {
		return nil, err
	}
	out := &HostEffective{Effective: *e}
	hide := func(kind string, id int64, name *string) error { // lists, networks and hosts the person may not see stay without a name
		err := inventory.May(ctx, s.Pool, p, kind, id, inventory.PermView)
		if err != nil && apperr.As(err).Code == "not_found" {
			*name, err = "", nil
		}
		return err
	}
	kinds := map[string]string{"list": "lists", "network": "networks"}
	for k, src := range out.From {
		if kind, ok := kinds[src.Kind]; ok {
			if err := hide(kind, src.ID, &src.Name); err != nil {
				return nil, err
			}
			out.From[k] = src
		}
	}
	for _, c := range out.Conflicts {
		for i := range c.Lists {
			if err := hide("lists", c.Lists[i].ID, &c.Lists[i].Name); err != nil {
				return nil, err
			}
		}
	}
	if e.JumpHost != 0 {
		if err := s.Pool.QueryRow(ctx, `SELECT name::text FROM hosts WHERE id=$1`, e.JumpHost).Scan(&out.JumpName); err != nil {
			return nil, err
		}
		if err := hide("hosts", e.JumpHost, &out.JumpName); err != nil {
			return nil, err
		}
	}
	if e.Outpost != 0 {
		if err := s.Pool.QueryRow(ctx, `SELECT name FROM outposts WHERE id=$1`, e.Outpost).Scan(&out.OutpostName); err != nil {
			return nil, err
		}
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, name, username, enabled FROM credentials WHERE id = ANY($1) AND outpost_id IS NOT DISTINCT FROM CASE WHEN $2 THEN $3::bigint END
		ORDER BY array_position($1, id)`, e.Credentials, e.OutpostLogsIn, e.Outpost) // only who logs in can use them
	if err != nil {
		return nil, err
	}
	out.Names, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Name])
	if out.Names == nil {
		out.Names = []Name{}
	}
	return out, err
}
