// Package doors shows who can get into the servers and what runs there at set
// times: accounts with the rights of an administrator, SSH keys and scheduled
// jobs. Somebody who has broken in leaves something there to come back, so
// whatever is new stays open until a person says that it belongs there. A
// server that somebody has taken over can tell anything: this is a hint and no
// proof. The collector writes the entries (collect.foundDoors).
package doors

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/plugin"
	"github.com/mtsonline/serverinventory/internal/words"
)

//go:embed plugin.json
var manifest []byte

func init() { plugin.Register(manifest, nil) }

// Permissions of plugin.json.
const (
	PermView   = "doors.view"
	PermAccept = "doors.accept"
)

// Service is the part for the web.
type Service struct{ Pool *pgxpool.Pool }

// Kinds of entries and the States they can have.
var (
	Kinds  = []string{"admin", "key", "job"}
	States = []string{"open", "known", "gone"}
)

// Door is an account with the rights of an administrator, an SSH key of an
// account, or a scheduled job.
type Door struct {
	ID       int64         `json:"id"`
	Host     inventory.Ref `json:"host"`
	Kind     string        `json:"kind"`
	Account  string        `json:"account"`
	Name     string        `json:"name"`    // comment of the key; command of the job, without what may be secret
	What     string        `json:"what"`    // fingerprint of the key; when the job runs
	Type     string        `json:"type"`    // of the key
	Reasons  []string      `json:"reasons"` // why the account has these rights
	File     string        `json:"file"`
	Package  string        `json:"package"` // the file comes from it
	State    string        `json:"state"`
	Origin   string        `json:"origin"` // first: was there from the beginning; package, own (key of this app), new
	First    time.Time     `json:"first_seen"`
	Seq      int64         `json:"seq"`
	Gone     *time.Time    `json:"gone_at"`
	Accepted *time.Time    `json:"accepted_at"`
	By       string        `json:"accepted_by"` // "" with an origin other than new: nobody had to
	Note     string        `json:"note"`
	Accept   bool          `json:"can_accept"`
}

// Label is what an entry is called in a list.
func (d Door) Label() string {
	switch {
	case d.Kind == "admin":
		return d.Account
	case d.Name == "":
		return d.What
	}
	return d.Name
}

const (
	stateOf = `CASE WHEN d.gone_at IS NOT NULL THEN 'gone' WHEN d.accepted_at IS NULL THEN 'open' ELSE 'known' END`
	from    = `host_doors d JOIN hosts h ON h.id=d.host_id`
)

func cols(p *auth.Principal) string {
	return `d.id, h.id, h.name::text, d.kind, d.account, d.name, d.what, d.type, d.reasons, d.file, d.package, ` + stateOf + `, d.origin, d.first_seen, d.seq, d.gone_at, d.accepted_at,
	coalesce((SELECT name FROM users WHERE id=d.accepted_by), ''), d.note, ` + inventory.HostsWith(p, PermAccept)
}

func scan(r pgx.CollectableRow) (Door, error) {
	var d Door
	err := r.Scan(&d.ID, &d.Host.ID, &d.Host.Name, &d.Kind, &d.Account, &d.Name, &d.What, &d.Type, &d.Reasons, &d.File, &d.Package, &d.State, &d.Origin, &d.First, &d.Seq, &d.Gone, &d.Accepted, &d.By, &d.Note, &d.Accept)
	return d, err
}

func seeable(p *auth.Principal) string {
	return `h.deleted_at IS NULL AND ` + inventory.HostsWith(p, inventory.PermView) + ` AND ` + inventory.HostsWith(p, PermView)
}

func somewhere(p *auth.Principal) error {
	if !p.HasSomewhere(PermView) {
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

// Filter of the entries. Without a state: all that are there now.
type Filter struct {
	Search               string
	Kind, State, Account string
	Host, Network, List  int64
	Sort                 string
	Page, Limit          int
}

func (f Filter) where(p *auth.Principal) (string, pgx.NamedArgs, error) {
	if f.Kind != "" && !slices.Contains(Kinds, f.Kind) || f.State != "" && !slices.Contains(States, f.State) {
		return "", nil, apperr.BadRequest("err.filter")
	}
	if len(f.Search) > 200 {
		return "", nil, apperr.BadRequest("err.search")
	}
	c := seeable(p) + ` AND (@kind = '' OR d.kind = @kind) AND (@account = '' OR d.account = @account) AND (@host = 0 OR d.host_id = @host)`
	if f.State == "" {
		c += ` AND d.gone_at IS NULL`
	} else {
		c += ` AND ` + stateOf + ` = @state`
	}
	a := pgx.NamedArgs{"kind": f.Kind, "state": f.State, "account": f.Account, "host": f.Host, "network": f.Network, "list": f.List}
	for i, w := range strings.Fields(strings.ToLower(f.Search)) {
		k := "q" + strconv.Itoa(i)
		a[k] = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(w) + "%"
		c += ` AND lower(concat_ws(' ', d.account, d.name, d.what, d.type, d.file, d.package, h.name::text, h.address) COLLATE "default") LIKE @` + k
	}
	if f.Network != 0 {
		c += ` AND h.ip <<= (SELECT n.cidr FROM networks n WHERE n.id=@network AND ` + inventory.NetworksWith(p, inventory.PermView) + `)`
	}
	if f.List != 0 {
		c += ` AND h.id IN (SELECT lm.host_id FROM host_list_members lm JOIN host_lists l ON l.id=lm.list_id WHERE l.id=@list AND ` + inventory.ListsWith(p, inventory.PermView) + `)`
	}
	return c, inventory.Args(p, a), nil
}

var sorts = map[string]string{"": "d.accepted_at IS NOT NULL OR d.gone_at IS NOT NULL", "state": "d.accepted_at IS NOT NULL OR d.gone_at IS NOT NULL", "account": "d.account", "host": "h.name", "since": "d.first_seen", "name": `lower(coalesce(nullif(d.name, ''), nullif(d.what, ''), d.account))`, "kind": "d.kind"}

// Page of entries.
type Page struct {
	Doors []Door `json:"doors"`
	Total int    `json:"total"`
	Page  int    `json:"page"`
	Limit int    `json:"limit"`
}

const pageSize = 50

// List returns the entries the person sees, those nobody has looked at first.
func (s *Service) List(ctx context.Context, p *auth.Principal, f Filter) (*Page, error) {
	if err := somewhere(p); err != nil {
		return nil, err
	}
	where, a, err := f.where(p)
	if err != nil {
		return nil, err
	}
	key, down := strings.CutPrefix(f.Sort, "-")
	col, ok := sorts[key]
	if !ok {
		return nil, apperr.BadRequest("err.sort")
	}
	if f.Limit == 0 {
		f.Limit = pageSize
	}
	if f.Page < 1 || f.Page > 1_000_000 {
		f.Page = 1
	}
	out := &Page{Page: f.Page, Limit: f.Limit}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM `+from+` WHERE `+where, a).Scan(&out.Total); err != nil {
		return nil, err
	}
	if down {
		col += ` DESC`
	}
	a["offset"], a["limit"] = (f.Page-1)*f.Limit, f.Limit
	rows, err := s.Pool.Query(ctx, `SELECT `+cols(p)+` FROM `+from+` WHERE `+where+` ORDER BY `+col+`, h.name, array_position('{admin,key,job}', d.kind), d.account, d.file, d.id LIMIT @limit OFFSET @offset`, a)
	if err != nil {
		return nil, err
	}
	out.Doors, err = pgx.CollectRows(rows, scan)
	if out.Doors == nil {
		out.Doors = []Door{}
	}
	return out, err
}

// Shares counts the entries of a filter by a property.
func (s *Service) Shares(ctx context.Context, p *auth.Principal, f Filter, by string) (*inventory.Shares, error) {
	if err := somewhere(p); err != nil {
		return nil, err
	}
	where, a, err := f.where(p)
	if err != nil {
		return nil, err
	}
	return inventory.SharesOnHosts(ctx, s.Pool, p, from, where, by, map[string]string{"state": stateOf, "kind": `d.kind`, "account": `d.account`}, a)
}

const exportLimit = 100_000

// Export writes the entries of a filter as CSV.
func (s *Service) Export(ctx context.Context, inv *inventory.Service, p *auth.Principal, f Filter, sep rune, w io.Writer) error {
	f.Page, f.Limit = 1, exportLimit
	d, err := s.List(ctx, p, f)
	if err != nil {
		return err
	}
	l := words.For(p.Lang, p.TimeZone)
	table := [][]string{{l.T("door.kind"), l.T("nav.host"), l.T("door.account"), l.T("door.name"), l.T("door.fingerprint"), l.T("door.type"), l.T("door.schedule"), l.T("door.reasons"), l.T("door.file"), l.T("door.package"), l.T("door.state"), l.T("door.since"), l.T("door.gone"), l.T("door.by"), l.T("warn.note")}}
	for _, x := range d.Doors {
		print, when, why := "", "", []string{}
		if x.Kind == "key" {
			print = x.What
		} else {
			when = x.What
		}
		for _, r := range x.Reasons {
			kind, name, _ := strings.Cut(r, ":")
			why = append(why, l.T("door.reason_"+kind, "name", name))
		}
		table = append(table, []string{l.T("door.kind_" + x.Kind), x.Host.Name, x.Account, x.Name, print, x.Type, when, strings.Join(why, ", "), x.File, x.Package, l.T("door.state_" + x.State), inventory.Stamp(p, &x.First), inventory.Stamp(p, x.Gone), x.By, x.Note})
	}
	if err := inv.Exported(ctx, p, "doors", len(d.Doors)); err != nil {
		return err
	}
	return inventory.WriteCSV(w, sep, table)
}

// Read says when the entries of a kind were read on a server.
type Read struct {
	Kind  string    `json:"kind"`
	At    time.Time `json:"read_at"`
	Whole bool      `json:"whole"` // everything could be read
	Total int       `json:"total"`
	Open  int       `json:"open"`
}

// OfHost is what the page of a server shows.
type OfHost struct {
	Reads  []Read `json:"reads"`
	Open   []Door `json:"open"` // at most 50
	Accept bool   `json:"can_accept"`
}

// Host returns the open entries of a server and how many there are in all.
func (s *Service) Host(ctx context.Context, p *auth.Principal, id int64) (*OfHost, error) {
	if err := somewhere(p); err != nil {
		return nil, err
	}
	out := &OfHost{}
	rows, err := s.Pool.Query(ctx, `SELECT `+inventory.HostsWith(p, PermAccept)+` FROM hosts h WHERE h.id=@id AND `+seeable(p), inventory.Args(p, pgx.NamedArgs{"id": id}))
	if err != nil {
		return nil, err
	}
	if out.Accept, err = pgx.CollectExactlyOneRow(rows, pgx.RowTo[bool]); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.NotFound("err.not_found")
		}
		return nil, err
	}
	if rows, err = s.Pool.Query(ctx, `SELECT r.kind, r.read_at, r.whole, count(d.id), count(d.id) FILTER (WHERE d.accepted_at IS NULL) FROM door_reads r
		LEFT JOIN host_doors d ON d.host_id=r.host_id AND d.kind=r.kind AND d.gone_at IS NULL WHERE r.host_id=$1 GROUP BY r.host_id, r.kind ORDER BY array_position('{admin,key,job}', r.kind)`, id); err != nil {
		return nil, err
	}
	if out.Reads, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Read]); err != nil {
		return nil, err
	}
	if out.Reads == nil {
		out.Reads = []Read{}
	}
	open, err := s.List(ctx, p, Filter{Host: id, State: "open"})
	if err != nil {
		return nil, err
	}
	out.Open = open.Doors
	return out, nil
}

// Looked is what a person says about entries.
type Looked struct {
	IDs  []int64 `json:"ids"`
	Seq  int64   `json:"seq"`  // the highest of them, as the person has seen it
	As   string  `json:"as"`   // fine: they belong there; removed: somebody has taken them away; open: look again
	Note string  `json:"note"` // why
}

const maxLooked = 500

// Look settles entries, or opens them again. One that is found again after it
// had been removed is open again by itself.
func (s *Service) Look(ctx context.Context, p *auth.Principal, in Looked) error {
	note, err := inventory.Line(in.Note, 500, true, "err.folder_note")
	if err != nil {
		return err
	}
	sets := map[string]string{
		"fine":    `accepted_at=now(), accepted_by=$3, note=$4 WHERE d.accepted_at IS NULL`,
		"removed": `gone_at=now(), note=$4 WHERE $3::bigint IS NOT NULL`,
		"open":    `accepted_at=NULL, accepted_by=NULL, note=$4, seq=nextval('door_seq'), origin='new' WHERE $3::bigint IS NOT NULL AND d.accepted_at IS NOT NULL`,
	}
	ids := slices.Compact(slices.Sorted(slices.Values(in.IDs)))
	set, ok := sets[in.As]
	if len(ids) == 0 || len(ids) > maxLooked || !ok {
		return apperr.BadRequest("err.bulk")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		a := inventory.Args(p, pgx.NamedArgs{"ids": ids})
		var seen, may int
		if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE `+inventory.HostsWith(p, PermAccept)+`) FROM `+from+` WHERE d.id = ANY(@ids) AND `+seeable(p), a).Scan(&seen, &may); err != nil {
			return err
		}
		if seen != len(ids) {
			return apperr.NotFound("err.not_found")
		}
		if may != len(ids) {
			return apperr.Forbidden("err.forbidden")
		}
		rows, err := tx.Query(ctx, `WITH u AS (UPDATE host_doors d SET `+set+` AND d.id = ANY($1) AND d.seq <= $2 AND d.gone_at IS NULL RETURNING d.*)
			SELECT host_id, count(*), (array_agg(concat_ws(' ', kind, account, nullif(name, ''), nullif(what, ''), nullif(file, '')) ORDER BY id))[:50] FROM u GROUP BY host_id ORDER BY host_id`, ids, in.Seq, p.UserID, note)
		if err != nil {
			return err
		}
		type done struct {
			Host  int64
			Count int
			Names []string
		}
		hosts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[done])
		if err != nil {
			return err
		}
		n := 0
		for _, h := range hosts {
			n += h.Count
			if err := audit.Log(ctx, tx, p.UserID, "door."+in.As, "host", h.Host, nil, map[string]any{"entries": h.Names, "count": h.Count, "note": note}); err != nil {
				return err
			}
		}
		if n != len(ids) {
			return apperr.Conflict("err.door_moved")
		}
		return nil
	})
}

// Purge deletes what has been gone for a year.
func (s *Service) Purge(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM host_doors WHERE gone_at < now() - interval '1 year'`)
	return err
}
