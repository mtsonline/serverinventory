package backups

import (
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/words"
)

// Kinds of backups and the States they can have, the ones that need somebody first.
var (
	Kinds  = []string{"files", "folders", "job", "stated"}
	States = []string{"failed", "missing", "none", "late", "gone", "unread", "new", "ok", "stated"}
)

// Backup is one way a server is backed up.
type Backup struct {
	ID       int64          `json:"id"`
	Host     inventory.Ref  `json:"host"`      // the server that is backed up
	Other    bool           `json:"elsewhere"` // the backup is on another server
	At       *inventory.Ref `json:"at"`        // that one, if the person may see it
	Kind     string         `json:"kind"`      // files, folders, job (service of systemd), stated (nobody checks it)
	Path     string         `json:"path"`      // or the name of the service
	Pattern  string         `json:"pattern"`
	Hours    int            `json:"hours"` // 0: not known how often
	Bytes    int64          `json:"bytes"`
	Note     string         `json:"note"` // or the description of the service
	State    string         `json:"state"`
	Reason   string         `json:"reason"` // why it could not be read; with failed what systemd says
	Since    time.Time      `json:"since"`
	Last     *time.Time     `json:"last_at"` // the last backup that is known
	LastName string         `json:"last_name"`
	LastSize *int64         `json:"last_size"`
	Running  *time.Time     `json:"running_since"`
	Read     *time.Time     `json:"read_at"`
	Forget   bool           `json:"can_forget"`
}

const from = `host_backups b JOIN hosts h ON h.id=b.covers_id`

func cols(p *auth.Principal) string {
	return `b.id, h.id, h.name::text, b.host_id <> b.covers_id, b.host_id, ` + visibleName(p, "b.host_id") + `, b.kind, b.path, b.pattern, b.hours, b.bytes, b.note, backup_state(b),
	CASE WHEN backup_state(b) <> b.state THEN 'stale' ELSE b.reason END, CASE WHEN backup_state(b) <> b.state THEN b.read_at ELSE b.since END, b.last_at, b.last_name, b.last_size, b.running, b.read_at,
	b.state = 'gone' AND ` + inventory.HostsWith(p, PermEdit)
}

func scan(r pgx.CollectableRow) (Backup, error) {
	var b Backup
	var at inventory.Ref
	err := r.Scan(&b.ID, &b.Host.ID, &b.Host.Name, &b.Other, &at.ID, &at.Name, &b.Kind, &b.Path, &b.Pattern, &b.Hours, &b.Bytes, &b.Note, &b.State, &b.Reason, &b.Since, &b.Last, &b.LastName, &b.LastSize, &b.Running, &b.Read, &b.Forget)
	if b.Other && at.Name != "" {
		b.At = &at
	}
	return b, err
}

func seeable(p *auth.Principal) string {
	return `h.deleted_at IS NULL AND ` + inventory.HostsWith(p, inventory.PermView) + ` AND ` + inventory.HostsWith(p, PermView)
}

func (s *Service) somewhere(ctx context.Context, p *auth.Principal) error {
	if !p.HasSomewhere(PermView) {
		return apperr.Forbidden("err.forbidden")
	}
	return needed(ctx, s.Pool)
}

// Filter of the backups.
type Filter struct {
	Search              string
	Kind, State         string // state also: bad, all that need somebody
	Host, Network, List int64
	Sort                string
	Page, Limit         int
}

const bad = `{failed,missing,none,late,gone}`

func (f Filter) where(p *auth.Principal) (string, pgx.NamedArgs, error) {
	if f.Kind != "" && !slices.Contains(Kinds, f.Kind) || f.State != "" && f.State != "bad" && !slices.Contains(States, f.State) {
		return "", nil, apperr.BadRequest("err.filter")
	}
	if len(f.Search) > 200 {
		return "", nil, apperr.BadRequest("err.search")
	}
	c := seeable(p) + ` AND (@kind = '' OR b.kind = @kind) AND (@host = 0 OR b.covers_id = @host)`
	switch f.State {
	case "":
	case "bad":
		c += ` AND b.state = ANY('` + bad + `')`
	default:
		c += ` AND backup_state(b) = @state`
	}
	a := pgx.NamedArgs{"kind": f.Kind, "state": f.State, "host": f.Host, "network": f.Network, "list": f.List}
	for i, w := range strings.Fields(strings.ToLower(f.Search)) {
		k := "q" + strconv.Itoa(i)
		a[k] = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(w) + "%"
		c += ` AND lower(concat_ws(' ', b.path, b.pattern, b.note, h.name::text, h.address) COLLATE "default") LIKE @` + k
	}
	if f.Network != 0 {
		c += ` AND h.ip <<= (SELECT n.cidr FROM networks n WHERE n.id=@network AND ` + inventory.NetworksWith(p, inventory.PermView) + `)`
	}
	if f.List != 0 {
		c += ` AND h.id IN (SELECT lm.host_id FROM host_list_members lm JOIN host_lists l ON l.id=lm.list_id WHERE l.id=@list AND ` + inventory.ListsWith(p, inventory.PermView) + `)`
	}
	return c, inventory.Args(p, a), nil
}

const urgency = `array_position('{failed,missing,none,late,gone,unread,new,ok,stated}', backup_state(b))`

var sorts = map[string]string{"": urgency, "state": urgency, "path": "b.path", "host": "h.name", "last": "b.last_at", "size": "b.last_size", "kind": "b.kind"}

// Page of backups.
type Page struct {
	Backups []Backup `json:"backups"`
	Total   int      `json:"total"`
	Page    int      `json:"page"`
	Limit   int      `json:"limit"`
}

const pageSize = 50

// List returns the backups the person sees, those that need somebody first.
func (s *Service) List(ctx context.Context, p *auth.Principal, f Filter) (*Page, error) {
	if err := s.somewhere(ctx, p); err != nil {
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
	rows, err := s.Pool.Query(ctx, `SELECT `+cols(p)+` FROM `+from+` WHERE `+where+` ORDER BY `+col+` NULLS LAST, h.name, b.path, b.pattern, b.id LIMIT @limit OFFSET @offset`, a)
	if err != nil {
		return nil, err
	}
	out.Backups, err = pgx.CollectRows(rows, scan)
	if out.Backups == nil {
		out.Backups = []Backup{}
	}
	return out, err
}

// Shares counts the backups of a filter by a property.
func (s *Service) Shares(ctx context.Context, p *auth.Principal, f Filter, by string) (*inventory.Shares, error) {
	if err := s.somewhere(ctx, p); err != nil {
		return nil, err
	}
	where, a, err := f.where(p)
	if err != nil {
		return nil, err
	}
	return inventory.SharesOnHosts(ctx, s.Pool, p, from, where, by, map[string]string{"state": `backup_state(b)`, "kind": `b.kind`}, a)
}

const exportLimit = 100_000

// Export writes the backups of a filter as CSV.
func (s *Service) Export(ctx context.Context, inv *inventory.Service, p *auth.Principal, f Filter, sep rune, w io.Writer) error {
	f.Page, f.Limit = 1, exportLimit
	d, err := s.List(ctx, p, f)
	if err != nil {
		return err
	}
	l := words.For(p.Lang, p.TimeZone)
	table := [][]string{{l.T("nav.host"), l.T("backup.kind"), l.T("backup.path"), l.T("backup.pattern"), l.T("backup.state"), l.T("backup.since"), l.T("backup.last"), l.T("backup.last_name"), l.T("backup.size"), l.T("backup.hours"), l.T("backup.at"), l.T("backup.read"), l.T("backup.note")}}
	for i := range d.Backups {
		x := &d.Backups[i]
		size, hours, at := "", "", ""
		if x.LastSize != nil && x.Kind == "files" {
			size = strconv.FormatInt(*x.LastSize, 10)
		}
		if x.Hours > 0 && x.Kind != "stated" {
			hours = strconv.Itoa(x.Hours)
		}
		if x.At != nil {
			at = x.At.Name
		} else if x.Other {
			at = l.T("connection.hidden")
		}
		table = append(table, []string{x.Host.Name, l.T("backup.kind_" + x.Kind), x.Path, x.Pattern, l.T("backup.state_" + x.State), inventory.Stamp(p, &x.Since), inventory.Stamp(p, x.Last), x.LastName, size, hours, at, inventory.Stamp(p, x.Read), x.Note})
	}
	if err := inv.Exported(ctx, p, "backups", len(d.Backups)); err != nil {
		return err
	}
	return inventory.WriteCSV(w, sep, table)
}

// Hint is a scheduled job that looks like a backup. Whether it works the app does not know.
type Hint struct {
	Command  string `json:"command"`
	Schedule string `json:"schedule"`
	File     string `json:"file"`
}

// OfHost is what the page of a server shows.
type OfHost struct {
	Backups []Backup `json:"backups"` // at most 50
	Total   int      `json:"total"`
	Hints   []Hint   `json:"hints"` // only without a backup that is checked, and with the right to see scheduled jobs
}

// PermJobs is the right to see scheduled jobs (package doors).
const PermJobs = "doors.view"

// Host returns the backups of a server.
func (s *Service) Host(ctx context.Context, p *auth.Principal, id int64) (*OfHost, error) {
	if err := s.somewhere(ctx, p); err != nil {
		return nil, err
	}
	var jobs, checked bool
	err := s.Pool.QueryRow(ctx, `SELECT `+inventory.HostsWith(p, PermJobs)+`, EXISTS (SELECT 1 FROM host_backups b WHERE b.covers_id=h.id AND b.kind <> 'stated') FROM hosts h WHERE h.id=@id AND `+seeable(p),
		inventory.Args(p, pgx.NamedArgs{"id": id})).Scan(&jobs, &checked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	if err != nil {
		return nil, err
	}
	d, err := s.List(ctx, p, Filter{Host: id})
	if err != nil {
		return nil, err
	}
	out := &OfHost{Backups: d.Backups, Total: d.Total, Hints: []Hint{}}
	if !jobs || checked {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT name, what, file FROM host_doors WHERE host_id=$1 AND kind='job' AND gone_at IS NULL
		AND name || ' ' || file ~* '(backup|sicherung|restic|borg|rsnapshot|duplicity|duplicati|kopia|rdiff|pgbackrest|barman|mysqldump|mariadb-dump|pg_dump|pg_basebackup|vzdump)' AND file !~ '/(dpkg|rpm)[^/]*$' ORDER BY file, name LIMIT 10`, id)
	if err != nil {
		return nil, err
	}
	hints, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Hint])
	if hints != nil {
		out.Hints = hints
	}
	return out, err
}

// Forget removes a service that is gone: somebody has looked, and it is right that way.
func (s *Service) Forget(ctx context.Context, p *auth.Principal, id int64) error {
	if err := s.somewhere(ctx, p); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var host int64
		var unit string
		err := tx.QueryRow(ctx, `SELECT h.id, b.path FROM `+from+` WHERE b.id=@id AND `+seeable(p)+` FOR UPDATE OF b`, inventory.Args(p, pgx.NamedArgs{"id": id})).Scan(&host, &unit)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		if err := inventory.May(ctx, tx, p, "hosts", host, PermEdit); err != nil {
			return err
		}
		t, err := tx.Exec(ctx, `DELETE FROM host_backups WHERE id=$1 AND state='gone'`, id)
		if err != nil {
			return err
		}
		if t.RowsAffected() == 0 {
			return apperr.Conflict("err.backup_there")
		}
		return audit.Log(ctx, tx, p.UserID, "backup.forget", "host", host, map[string]any{"service": unit}, nil)
	})
}
