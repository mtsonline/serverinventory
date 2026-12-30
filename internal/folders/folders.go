// Package folders watches folders on the hosts: it keeps a state to compare
// with, finds what is new, changed or gone since then, and lets people accept
// that. The check modules only read; a host that somebody has taken over can
// tell anything, so this is a hint and no proof.
package folders

import (
	"context"
	_ "embed"
	"encoding/json"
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
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/words"
)

//go:embed plugin.json
var manifest []byte

func init() { plugin.Register(manifest, nil) }

// Permissions of plugin.json.
const (
	PermView   = "folders.view"
	PermAccept = "folders.accept"
	PermEdit   = "folders.edit"
	PermTraces = "folders.traces" // where suspicious files came from, with IP addresses
)

// Service is the part for the web.
type Service struct{ Pool *pgxpool.Pool }

// Watch is a folder to be watched on a host, on all of a list or network, or everywhere.
type Watch struct {
	ID       int64    `json:"id"`
	Path     string   `json:"path"`
	Excludes []string `json:"excludes"`
	Content  bool     `json:"content"`
	Level    int      `json:"level"` // of the warning; 0: only shown
	Hours    int      `json:"hours"`
	Active   bool     `json:"active"` // false: not here, even if a wider place wants it
	Note     string   `json:"note"`
}

var columns = map[string]string{"hosts": "host_id", "lists": "list_id", "networks": "network_id"}

func may(ctx context.Context, q db.Querier, p *auth.Principal, kind string, id int64, perm string) error {
	if kind == "" {
		if !p.Has(perm) {
			return apperr.Forbidden("err.forbidden")
		}
		return nil
	}
	return inventory.May(ctx, q, p, kind, id, perm)
}

func place(kind string) string {
	if c, ok := columns[kind]; ok {
		return c + ` = $1`
	}
	return `$1 = 0 AND num_nonnulls(host_id, list_id, network_id) = 0`
}

// Watches returns what is set at one place; kind "" is everywhere.
func (s *Service) Watches(ctx context.Context, p *auth.Principal, kind string, id int64) ([]Watch, error) {
	if err := may(ctx, s.Pool, p, kind, id, PermView); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, path, excludes, content, level, hours, active, note FROM watches WHERE `+place(kind)+` ORDER BY path`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Watch])
	if out == nil {
		out = []Watch{}
	}
	return out, err
}

func (w *Watch) clean() error {
	w.Path = strings.TrimSpace(w.Path)
	if len(w.Path) > 1 && !strings.HasSuffix(w.Path, `:\`) {
		w.Path = strings.TrimRight(w.Path, `/\`)
	}
	x := probe.Watch{Path: w.Path}
	if !x.GoodPath() {
		return apperr.BadRequest("err.folder_path")
	}
	list := []string{}
	for _, e := range w.Excludes {
		if e = strings.TrimSpace(e); e == "" || slices.Contains(list, e) {
			continue
		}
		if !x.GoodExclude(e) {
			return apperr.BadRequest("err.folder_exclude")
		}
		list = append(list, e)
	}
	if len(list) > probe.MaxExcludes {
		return apperr.BadRequest("err.folder_excludes")
	}
	w.Excludes = list
	if w.Level < 0 || w.Level > 3 || w.Hours < 1 || w.Hours > 168 {
		return apperr.BadRequest("err.folder")
	}
	var err error
	w.Note, err = inventory.Line(w.Note, 500, true, "err.folder_note")
	return err
}

// Save adds a folder (id 0) or changes one at a place.
func (s *Service) Save(ctx context.Context, p *auth.Principal, kind string, at, id int64, in Watch) (int64, error) {
	if err := in.clean(); err != nil {
		return 0, err
	}
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := may(ctx, tx, p, kind, at, PermEdit); err != nil {
			return err
		}
		var before any
		if id != 0 {
			was, err := one(ctx, tx, kind, at, id)
			if err != nil {
				return err
			}
			before, in.ID = was, id
			if _, err := tx.Exec(ctx, `UPDATE watches SET path=$2, excludes=$3, content=$4, level=$5, hours=$6, active=$7, note=$8, updated_at=now() WHERE id=$1`,
				id, in.Path, in.Excludes, in.Content, in.Level, in.Hours, in.Active, in.Note); err != nil {
				return twice(err)
			}
		} else {
			var ids [3]*int64
			if i := slices.Index([]string{"hosts", "lists", "networks"}, kind); i >= 0 {
				ids[i] = &at
			}
			if err := tx.QueryRow(ctx, `INSERT INTO watches (host_id, list_id, network_id, path, excludes, content, level, hours, active, note) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
				ids[0], ids[1], ids[2], in.Path, in.Excludes, in.Content, in.Level, in.Hours, in.Active, in.Note).Scan(&in.ID); err != nil {
				return twice(err)
			}
		}
		return log(ctx, tx, p, "folder.watch", kind, at, before, in)
	})
	return in.ID, err
}

func twice(err error) error {
	if db.IsUniqueViolation(err) {
		return apperr.Conflict("err.folder_twice")
	}
	return err
}

func one(ctx context.Context, tx pgx.Tx, kind string, at, id int64) (*Watch, error) {
	rows, err := tx.Query(ctx, `SELECT id, path, excludes, content, level, hours, active, note FROM watches WHERE id=$2 AND `+place(kind)+` FOR UPDATE`, at, id)
	if err != nil {
		return nil, err
	}
	w, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByPos[Watch])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	return w, err
}

func log(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, kind string, at int64, before, after any) error {
	entity := "settings"
	if kind != "" {
		entity = inventory.Entity(kind)
	}
	return audit.Log(ctx, tx, p.UserID, action, entity, at, before, after)
}

// Delete takes a folder away from a place. What was found in it stays.
func (s *Service) Delete(ctx context.Context, p *auth.Principal, kind string, at, id int64) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := may(ctx, tx, p, kind, at, PermEdit); err != nil {
			return err
		}
		was, err := one(ctx, tx, kind, at, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM watches WHERE id=$1`, id); err != nil {
			return err
		}
		return log(ctx, tx, p, "folder.unwatch", kind, at, was, nil)
	})
}

// Folder is a watched folder of a host.
type Folder struct {
	ID       int64         `json:"id"`
	Host     inventory.Ref `json:"host"`
	Path     string        `json:"path"`
	State    string        `json:"state"`  // changed, ok, partly, unread, missing, new (not read yet)
	Reason   string        `json:"reason"` // why it could not be read (completely) the last time
	Level    int           `json:"level"`
	Content  bool          `json:"content"`
	Excludes []string      `json:"excludes"`
	Hours    int           `json:"hours"`
	Watched  bool          `json:"watched"`
	Entries  int           `json:"entries"`
	Added    int           `json:"added"`
	Changed  int           `json:"changed"`
	Gone     int           `json:"gone"`
	Since    *time.Time    `json:"since"`   // the oldest open change
	Base     *time.Time    `json:"base_at"` // since when it is compared with this state
	BaseBy   string        `json:"base_by"` // '' = the first time it was read
	Read     *time.Time    `json:"read_at"`
	Tried    *time.Time    `json:"tried_at"`
	Seq      int64         `json:"seq"` // for accept: up to where the person has seen the changes
	Accept   bool          `json:"can_accept"`
	Auto     bool          `json:"automatic"` // because there is a WordPress, not because somebody has set it
}

const (
	stateOfRow = `CASE WHEN f.added + f.changed + f.gone > 0 THEN 'changed' ELSE f.state END`
	folderFrom = `host_folders f JOIN hosts h ON h.id=f.host_id`
)

func folderCols(p *auth.Principal) string {
	return `f.id, h.id, h.name::text, f.path, ` + stateOfRow + `, f.reason, f.level, f.content, f.excludes, f.hours, f.watched, f.entries, f.added, f.changed, f.gone, f.since, f.base_at,
	coalesce((SELECT name FROM users WHERE id=f.base_by), ''), f.read_at, f.tried_at, f.seq, ` + inventory.HostsWith(p, PermAccept) + `, f.automatic`
}

func scanFolder(r pgx.CollectableRow) (Folder, error) {
	var f Folder
	err := r.Scan(&f.ID, &f.Host.ID, &f.Host.Name, &f.Path, &f.State, &f.Reason, &f.Level, &f.Content, &f.Excludes, &f.Hours, &f.Watched, &f.Entries, &f.Added, &f.Changed, &f.Gone, &f.Since, &f.Base,
		&f.BaseBy, &f.Read, &f.Tried, &f.Seq, &f.Accept, &f.Auto)
	return f, err
}

func seeable(p *auth.Principal) string {
	return `h.deleted_at IS NULL AND ` + inventory.HostsWith(p, inventory.PermView) + ` AND ` + inventory.HostsWith(p, PermView)
}

// Filter of the folders.
type Filter struct {
	Search              string
	State, Path         string
	Level               *int
	Host, Network, List int64
	Sort                string
	Page, Limit         int
}

// States a folder can have.
var States = []string{"changed", "partly", "unread", "missing", "new", "ok"}

func (f Filter) where(p *auth.Principal) (string, pgx.NamedArgs, error) {
	if f.State != "" && !slices.Contains(States, f.State) || f.Level != nil && (*f.Level < 0 || *f.Level > 3) {
		return "", nil, apperr.BadRequest("err.filter")
	}
	if len(f.Search) > 200 {
		return "", nil, apperr.BadRequest("err.search")
	}
	c := seeable(p) + ` AND f.watched AND (@state = '' OR ` + stateOfRow + ` = @state) AND (@path = '' OR f.path = @path) AND (@level::int IS NULL OR f.level = @level) AND (@host = 0 OR f.host_id = @host)`
	a := pgx.NamedArgs{"state": f.State, "path": f.Path, "level": f.Level, "host": f.Host, "network": f.Network, "list": f.List}
	for i, w := range strings.Fields(strings.ToLower(f.Search)) {
		k := "q" + strconv.Itoa(i)
		a[k] = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(w) + "%"
		c += ` AND lower(concat_ws(' ', f.path, h.name::text, h.address) COLLATE "default") LIKE @` + k
	}
	if f.Network != 0 {
		c += ` AND h.ip <<= (SELECT n.cidr FROM networks n WHERE n.id=@network AND ` + inventory.NetworksWith(p, inventory.PermView) + `)`
	}
	if f.List != 0 {
		c += ` AND h.id IN (SELECT lm.host_id FROM host_list_members lm JOIN host_lists l ON l.id=lm.list_id WHERE l.id=@list AND ` + inventory.ListsWith(p, inventory.PermView) + `)`
	}
	return c, inventory.Args(p, a), nil
}

var sorts = map[string]string{"": "f.added + f.changed + f.gone", "changes": "f.added + f.changed + f.gone", "path": "f.path", "host": "h.name", "level": "f.level", "since": "f.since", "read": "f.read_at", "entries": "f.entries"}

// Page of folders.
type Page struct {
	Folders []Folder `json:"folders"`
	Total   int      `json:"total"`
	Page    int      `json:"page"`
	Limit   int      `json:"limit"`
}

const pageSize = 50

func somewhere(p *auth.Principal) error {
	if !p.HasSomewhere(PermView) {
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

// List returns the watched folders the person sees, those with the most changes first.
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
	from := ` FROM ` + folderFrom + ` WHERE ` + where
	if err := s.Pool.QueryRow(ctx, `SELECT count(*)`+from, a).Scan(&out.Total); err != nil {
		return nil, err
	}
	// numbers of changes: the most first, unless asked for the other way round
	order := ` ASC NULLS LAST`
	if down != (key == "" || key == "changes") {
		order = ` DESC NULLS LAST`
	}
	a["offset"], a["limit"] = (f.Page-1)*f.Limit, f.Limit
	rows, err := s.Pool.Query(ctx, `SELECT `+folderCols(p)+from+` ORDER BY `+col+order+`, h.name, f.path, f.id LIMIT @limit OFFSET @offset`, a)
	if err != nil {
		return nil, err
	}
	out.Folders, err = pgx.CollectRows(rows, scanFolder)
	if out.Folders == nil {
		out.Folders = []Folder{}
	}
	return out, err
}

// Shares counts the folders of a filter by a property.
func (s *Service) Shares(ctx context.Context, p *auth.Principal, f Filter, by string) (*inventory.Shares, error) {
	if err := somewhere(p); err != nil {
		return nil, err
	}
	where, a, err := f.where(p)
	if err != nil {
		return nil, err
	}
	return inventory.SharesOnHosts(ctx, s.Pool, p, folderFrom, where, by, map[string]string{"state": stateOfRow, "path": `f.path`, "level": `f.level::text`}, a)
}

const exportLimit = 100_000

// Export writes the folders of a filter as CSV.
func (s *Service) Export(ctx context.Context, inv *inventory.Service, p *auth.Principal, f Filter, sep rune, w io.Writer) error {
	f.Page, f.Limit = 1, exportLimit
	d, err := s.List(ctx, p, f)
	if err != nil {
		return err
	}
	l := words.For(p.Lang, p.TimeZone)
	table := [][]string{{l.T("folder.path"), l.T("nav.host"), l.T("folder.state"), l.T("folder.level"), l.T("folder.new"), l.T("folder.changed"), l.T("folder.gone"), l.T("folder.since"), l.T("folder.entries"), l.T("folder.read"), l.T("folder.base")}}
	for _, x := range d.Folders {
		table = append(table, []string{x.Path, x.Host.Name, l.T("folder.state_" + x.State), l.T("folder.level_" + strconv.Itoa(x.Level)), strconv.Itoa(x.Added), strconv.Itoa(x.Changed), strconv.Itoa(x.Gone),
			inventory.Stamp(p, x.Since), strconv.Itoa(x.Entries), inventory.Stamp(p, x.Read), inventory.Stamp(p, x.Base)})
	}
	if err := inv.Exported(ctx, p, "folders", len(d.Folders)); err != nil {
		return err
	}
	return inventory.WriteCSV(w, sep, table)
}

// Folder returns one folder, also one that is no longer watched.
func (s *Service) Folder(ctx context.Context, p *auth.Principal, id int64) (*Folder, error) {
	if err := somewhere(p); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+folderCols(p)+` FROM `+folderFrom+` WHERE f.id=@id AND `+seeable(p), inventory.Args(p, pgx.NamedArgs{"id": id}))
	if err != nil {
		return nil, err
	}
	f, err := pgx.CollectExactlyOneRow(rows, scanFolder)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	return &f, err
}

// Entry is a file as it was or is.
type Entry struct {
	Kind  string `json:"kind"` // file, dir, link, other, unclear
	Mode  string `json:"mode"`
	Owner string `json:"owner"`
	Size  int64  `json:"size"`
	Time  int64  `json:"time"`
	Sum   string `json:"sum"`
}

func seen(raw []byte) (*Entry, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var e probe.Entry
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, err
	}
	return &Entry{e.Kind, e.Mode, e.Owner, e.Size, e.Time, e.Sum}, nil
}

// Change is something that is not as it was.
type Change struct {
	ID      int64      `json:"id"`
	Path    string     `json:"path"` // inside of the folder; "" is the folder itself
	Kind    string     `json:"kind"` // new, changed, gone
	What    []string   `json:"what"` // of a change: kind, content, mode, owner
	Old     *Entry     `json:"old"`
	New     *Entry     `json:"new"`
	Found   time.Time  `json:"found_at"`
	Settled *time.Time `json:"settled_at"`
	As      string     `json:"settled_as"` // accepted, reverted, official (as wordpress.org published it)
	By      string     `json:"settled_by"`
	Note    string     `json:"note"`
}

// Changes is a page of them.
type Changes struct {
	Changes []Change `json:"changes"`
	Total   int      `json:"total"`
	Page    int      `json:"page"`
	Limit   int      `json:"limit"`
}

// Changes returns the open changes of a folder by path, or the settled ones, the latest first.
func (s *Service) Changes(ctx context.Context, p *auth.Principal, id int64, settled bool, page int) (*Changes, error) {
	if _, err := s.Folder(ctx, p, id); err != nil {
		return nil, err
	}
	if page < 1 || page > 1_000_000 {
		page = 1
	}
	out := &Changes{Changes: []Change{}, Page: page, Limit: 100}
	where, order := `c.folder_id=$1 AND c.settled_at IS NULL`, `c.path, c.id`
	if settled {
		where, order = `c.folder_id=$1 AND c.settled_at IS NOT NULL`, `c.settled_at DESC, c.id DESC`
	}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM folder_changes c WHERE `+where, id).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT c.id, c.path, c.kind, c.what, c.old, c.new, c.found_at, c.settled_at, coalesce(c.settled_as, ''), coalesce((SELECT name FROM users WHERE id=c.settled_by), ''), c.note
		FROM folder_changes c WHERE `+where+` ORDER BY `+order+` LIMIT $2 OFFSET $3`, id, out.Limit, (page-1)*out.Limit)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Change, error) {
		var c Change
		var old, is []byte
		err := r.Scan(&c.ID, &c.Path, &c.Kind, &c.What, &old, &is, &c.Found, &c.Settled, &c.As, &c.By, &c.Note)
		if err == nil {
			c.Old, err = seen(old)
		}
		if err == nil {
			c.New, err = seen(is)
		}
		return c, err
	})
	if list != nil {
		out.Changes = list
	}
	return out, err
}

// Accepted is what a person takes over as intended.
type Accepted struct {
	Seq     int64    `json:"seq"`     // of the folder, as the person has seen it
	Changes *[]int64 `json:"changes"` // nil: all
	Note    string   `json:"note"`
}

// Accept makes changes part of the state to compare with: only while
// nothing has come since the person looked.
func (s *Service) Accept(ctx context.Context, p *auth.Principal, id int64, in Accepted) error {
	note, err := inventory.Line(in.Note, 500, true, "err.folder_note")
	if err != nil {
		return err
	}
	if in.Changes != nil && (len(*in.Changes) == 0 || len(*in.Changes) > MaxChanges) {
		return apperr.BadRequest("err.bulk")
	}
	f, err := s.Folder(ctx, p, id)
	if err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := inventory.May(ctx, tx, p, "hosts", f.Host.ID, PermAccept); err != nil {
			return err
		}
		var seq int64
		var open int
		w := probe.Watch{Path: f.Path}
		var rawBase, rawLatest []byte
		if err := tx.QueryRow(ctx, `SELECT seq, excludes, base, latest, added + changed + gone FROM host_folders WHERE id=$1 FOR UPDATE`, id).Scan(&seq, &w.Excludes, &rawBase, &rawLatest, &open); err != nil {
			return err
		}
		if seq != in.Seq || open == 0 {
			return apperr.Conflict("err.folder_moved")
		}
		base, err := unpack(rawBase)
		if err != nil {
			return err
		}
		now, err := unpack(rawLatest)
		if err != nil {
			return err
		}
		only := `true`
		ids := []int64{}
		if in.Changes != nil {
			only, ids = `id = ANY($4)`, slices.Compact(slices.Sorted(slices.Values(*in.Changes)))
		}
		rows, err := tx.Query(ctx, `UPDATE folder_changes SET settled_at=now(), settled_as='accepted', settled_by=$2, note=$3 WHERE folder_id=$1 AND settled_at IS NULL AND `+only+` AND $4::bigint[] IS NOT NULL RETURNING path`, id, p.UserID, note, ids)
		if err != nil {
			return err
		}
		paths, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if in.Changes != nil && len(paths) != len(ids) { // settled meanwhile
			return apperr.Conflict("err.folder_moved")
		}
		if in.Changes == nil || slices.Contains(paths, "") && base.onlyRoot(now) {
			// what is left out now stays known, should the exclusion go one day
			excluded := w.Excluded()
			for path, e := range base {
				if excluded(path) {
					now[path] = e
				}
			}
			base = now
		} else {
			for _, path := range paths {
				if e, ok := now[path]; ok {
					base[path] = e
				} else {
					delete(base, path)
				}
			}
		}
		if rawBase, err = base.pack(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE host_folders SET base=$2, base_at=now(), base_by=$3 WHERE id=$1`, id, rawBase, p.UserID); err != nil {
			return err
		}
		if err := write(ctx, tx, id, compare(base.without(w), now.without(w)), false); err != nil {
			return err
		}
		if len(paths) > 20 {
			paths = paths[:20]
		}
		return audit.Log(ctx, tx, p.UserID, "folder.accept", "host", f.Host.ID, nil, map[string]any{"path": f.Path, "all": in.Changes == nil, "open": open, "files": paths, "note": note})
	})
}

// onlyRoot: the folder itself came or went, so its files are not listed one by one.
func (s state) onlyRoot(now state) bool {
	_, had := s[""]
	_, have := now[""]
	return had != have
}
