package folders

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

// Suspect is a file of a WordPress that somebody may have smuggled in.
type Suspect struct {
	ID       int64      `json:"id"`
	File     string     `json:"file"`
	Reasons  []string   `json:"reasons"`
	Sum      string     `json:"sum"`
	Size     *int64     `json:"size"`
	Owner    string     `json:"owner"`
	Written  *time.Time `json:"written_at"` // the time programs see, and can set
	Placed   *time.Time `json:"placed_at"`  // when the file system last touched it
	Near     int        `json:"near"`       // files changed at the same time
	Files    []Nearby   `json:"near_files"` // the closest of them
	First    time.Time  `json:"first_seen"`
	Last     time.Time  `json:"last_seen"`
	Seq      int64      `json:"seq"`
	Gone     *time.Time `json:"gone_at"`
	Accepted *time.Time `json:"accepted_at"`
	By       string     `json:"accepted_by"`
	Note     string     `json:"note"`
	Traces   []Trace    `json:"traces"`
	Hidden   bool       `json:"traces_hidden"` // there are some, but the person may not see them
}

// Nearby is a file that was changed at the same time.
type Nearby struct {
	Name string `json:"name"`
	At   int64  `json:"at"`
}

// Trace is what a log of the server has about the time the file came.
type Trace struct {
	Kind    string    `json:"kind"` // call, request, login, transfer
	Address string    `json:"address"`
	What    string    `json:"what"`
	Log     string    `json:"log"`
	First   time.Time `json:"first_at"`
	Last    time.Time `json:"last_at"`
	Count   int64     `json:"count"`
}

// Suspects are those of one WordPress.
type Suspects struct {
	Directory string    `json:"directory"`
	List      []Suspect `json:"suspects"` // the open ones first
	Accept    bool      `json:"can_accept"`
	Traces    bool      `json:"can_trace"`
	Days      int       `json:"trace_days"`
	Folder    *int64    `json:"folder"` // the watched folder it is in
}

// site finds the WordPress of a website the person may see.
func site(ctx context.Context, q db.Querier, p *auth.Principal, id int64, perm string) (host int64, dir string, err error) {
	if err := somewhere(p); err != nil {
		return 0, "", err
	}
	var wordpress bool
	err = q.QueryRow(ctx, `SELECT h.id, w.directory, w.kind='wordpress' AND w.container_id IS NULL AND w.directory <> '' FROM sites w JOIN hosts h ON h.id=w.host_id WHERE w.id=@id AND `+seeable(p), inventory.Args(p, pgx.NamedArgs{"id": id})).Scan(&host, &dir, &wordpress)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !wordpress {
		err = apperr.NotFound("err.not_found")
	}
	if err != nil {
		return 0, "", err
	}
	if perm != "" {
		err = inventory.May(ctx, q, p, "hosts", host, perm)
	}
	return host, dir, err
}

const maxListed = 500

// Suspects returns the suspicious files of the WordPress of a website, with
// those that somebody has looked at and those that are gone.
func (s *Service) Suspects(ctx context.Context, p *auth.Principal, id int64) (*Suspects, error) {
	host, dir, err := site(ctx, s.Pool, p, id, "")
	if err != nil {
		return nil, err
	}
	out := &Suspects{Directory: dir}
	a := inventory.Args(p, pgx.NamedArgs{"host": host, "dir": dir, "limit": maxListed})
	if err := s.Pool.QueryRow(ctx, `SELECT `+inventory.HostsWith(p, PermAccept)+`, `+inventory.HostsWith(p, PermTraces)+`, c.trace_days,
		(SELECT f.id FROM host_folders f WHERE f.host_id=h.id AND f.watched AND (f.path=@dir OR starts_with(@dir, f.path || '/')) ORDER BY length(f.path) DESC LIMIT 1) FROM hosts h, settings c WHERE h.id=@host`, a).
		Scan(&out.Accept, &out.Traces, &out.Days, &out.Folder); err != nil {
		return nil, err
	}
	a["traces"] = out.Traces
	rows, err := s.Pool.Query(ctx, `SELECT s.id, s.file, s.reasons, s.sum, s.size, s.owner, s.written_at, s.placed_at, s.near, s.near_files, s.first_seen, s.last_seen, s.seq, s.gone_at, s.accepted_at,
		coalesce((SELECT name FROM users WHERE id=s.accepted_by), ''), s.note, t.list, t.n > 0 AND NOT @traces FROM wordpress_suspects s,
		LATERAL (SELECT count(*) AS n, CASE WHEN @traces THEN coalesce(jsonb_agg(jsonb_build_object('kind', t.kind, 'address', t.address, 'what', t.what, 'log', t.log, 'first_at', t.first_at, 'last_at', t.last_at, 'count', t.count)
			ORDER BY t.kind, abs(extract(epoch FROM t.last_at - s.placed_at)), t.address, t.what), '[]') ELSE '[]' END AS list FROM wordpress_traces t WHERE t.suspect_id=s.id AND t.last_at > now() - make_interval(days => (SELECT trace_days FROM settings))) t
		WHERE s.host_id=@host AND s.directory=@dir ORDER BY s.gone_at IS NOT NULL, s.accepted_at IS NOT NULL, s.placed_at DESC NULLS LAST, s.file LIMIT @limit`, a)
	if err != nil {
		return nil, err
	}
	out.List, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Suspect, error) {
		x := Suspect{Files: []Nearby{}, Traces: []Trace{}}
		var near, traces []byte
		if err := r.Scan(&x.ID, &x.File, &x.Reasons, &x.Sum, &x.Size, &x.Owner, &x.Written, &x.Placed, &x.Near, &near, &x.First, &x.Last, &x.Seq, &x.Gone, &x.Accepted, &x.By, &x.Note, &traces, &x.Hidden); err != nil {
			return x, err
		}
		if err := json.Unmarshal(near, &x.Files); err != nil {
			return x, err
		}
		return x, json.Unmarshal(traces, &x.Traces)
	})
	if out.List == nil {
		out.List = []Suspect{}
	}
	return out, err
}

// Looked is what a person says about suspicious files.
type Looked struct {
	IDs  []int64 `json:"ids"`
	Seq  int64   `json:"seq"`  // the highest of them, as the person has seen it
	As   string  `json:"as"`   // fine: they belong there; removed: somebody has deleted them
	Note string  `json:"note"` // why
}

// Look settles suspicious files. One that changes, or is found again after it
// had been removed, is open again.
func (s *Service) Look(ctx context.Context, p *auth.Principal, id int64, in Looked) error {
	note, err := inventory.Line(in.Note, 500, true, "err.folder_note")
	if err != nil {
		return err
	}
	ids := slices.Compact(slices.Sorted(slices.Values(in.IDs)))
	if len(ids) == 0 || len(ids) > maxListed || in.As != "fine" && in.As != "removed" {
		return apperr.BadRequest("err.bulk")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		host, dir, err := site(ctx, tx, p, id, PermAccept)
		if err != nil {
			return err
		}
		set := `accepted_at=now(), accepted_by=$4, note=$5`
		if in.As == "removed" {
			set = `gone_at=now(), note=$5`
		}
		// what a file was at that moment goes into the change log
		rows, err := tx.Query(ctx, `UPDATE wordpress_suspects SET `+set+` WHERE $4::bigint IS NOT NULL AND host_id=$1 AND directory=$2 AND id = ANY($3) AND seq <= $6 AND gone_at IS NULL AND accepted_at IS NULL RETURNING file || ' ' || sum`, host, dir, ids, p.UserID, note, in.Seq)
		if err != nil {
			return err
		}
		files, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if len(files) != len(ids) {
			return apperr.Conflict("err.folder_moved")
		}
		return audit.Log(ctx, tx, p.UserID, "suspect."+in.As, "host", host, nil, map[string]any{"path": dir, "files": files[:min(len(files), 50)], "count": len(files), "note": note})
	})
}

// WordPress is how all folders of a WordPress are watched that nobody has set.
type WordPress struct {
	Watch bool `json:"watch"`
	Level int  `json:"level"`      // of the warning; 0: only shown
	Days  int  `json:"trace_days"` // how long traces with IP addresses are kept
}

const wordPress = `SELECT wordpress_watch, wordpress_level, trace_days FROM settings`

// WordPress returns the setting.
func (s *Service) WordPress(ctx context.Context, p *auth.Principal) (*WordPress, error) {
	if err := may(ctx, s.Pool, p, "", 0, PermView); err != nil {
		return nil, err
	}
	var w WordPress
	return &w, s.Pool.QueryRow(ctx, wordPress).Scan(&w.Watch, &w.Level, &w.Days)
}

// SaveWordPress changes it. What was found stays.
func (s *Service) SaveWordPress(ctx context.Context, p *auth.Principal, in WordPress) error {
	if err := may(ctx, s.Pool, p, "", 0, PermEdit); err != nil {
		return err
	}
	if in.Level < 0 || in.Level > 3 || in.Days < 1 || in.Days > 90 {
		return apperr.BadRequest("err.folder_wordpress")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before WordPress
		if err := tx.QueryRow(ctx, wordPress+` FOR UPDATE`).Scan(&before.Watch, &before.Level, &before.Days); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE settings SET wordpress_watch=$1, wordpress_level=$2, trace_days=$3`, in.Watch, in.Level, in.Days); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "folder.wordpress", "settings", 0, before, in)
	})
}

// Purge deletes traces that are too old, and suspicious files that have been
// gone for a year. Checksums of plugins nobody has had for a year go, too.
func (s *Service) Purge(ctx context.Context) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			DELETE FROM wordpress_traces WHERE last_at < now() - make_interval(days => (SELECT trace_days FROM settings));
			DELETE FROM wordpress_suspects WHERE gone_at < now() - interval '1 year';
			DELETE FROM wordpress_plugin_sums s WHERE asked_at < now() - interval '1 year' AND NOT EXISTS (SELECT 1 FROM host_results r, jsonb_array_elements(r.data->'extensions') e WHERE r.module='wordpress' AND e->>'slug'=s.slug AND e->>'version'=s.version)`)
		return err
	})
}
