// Package backups says whether servers are backed up: people name the places
// where a new backup has to turn up, and systemd tells about its own services.
// The app sees that there is a new file of a certain size. Whether it can be
// restored it cannot know, and it never says so.
package backups

import (
	"context"
	_ "embed"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/plugin"
	"github.com/mtsonline/serverinventory/internal/probe"
)

//go:embed plugin.json
var manifest []byte

func init() { plugin.Register(manifest, nil) }

// Permissions of plugin.json.
const (
	PermView = inventory.PermBackups
	PermEdit = "backups.edit"
)

// Service is the part for the web.
type Service struct{ Pool *pgxpool.Pool }

// Place says where backups of a host, of all of a list or network, or of
// every host are; or only that somebody takes care of it (stated).
type Place struct {
	ID      int64          `json:"id"`
	Kind    string         `json:"kind"` // files, folders, stated
	Path    string         `json:"path"`
	Pattern string         `json:"pattern"`
	Hours   int            `json:"hours"`
	Bytes   int64          `json:"bytes"`
	Covers  *inventory.Ref `json:"covers"` // the server that is backed up here, if it is another one; without a name: the person may not see it
	Active  bool           `json:"active"` // false: not here, even if a wider place wants it
	Note    string         `json:"note"`
}

var columns = map[string]string{"hosts": "host_id", "lists": "list_id", "networks": "network_id"}

func may(ctx context.Context, q db.Querier, p *auth.Principal, kind string, id int64, perm string) error {
	if err := needed(ctx, q); err != nil {
		return err
	}
	if kind == "" {
		if !p.Has(perm) {
			return apperr.Forbidden("err.forbidden")
		}
		return nil
	}
	return inventory.May(ctx, q, p, kind, id, perm)
}

func at(kind string) string {
	if c, ok := columns[kind]; ok {
		return `b.` + c + ` = @at`
	}
	return `@at = 0 AND num_nonnulls(b.host_id, b.list_id, b.network_id) = 0`
}

const places = `SELECT b.id, b.kind, b.path, b.pattern, b.hours, b.bytes, b.covers_id, b.active, b.note, `

func placeCols(p *auth.Principal) string {
	return places + visibleName(p, "b.covers_id") + ` FROM backup_places b WHERE `
}

// visibleName is the name of a host if the person may see it.
func visibleName(p *auth.Principal, id string) string {
	return `coalesce((SELECT h.name::text FROM hosts h WHERE h.id=` + id + ` AND h.deleted_at IS NULL AND ` + inventory.HostsWith(p, inventory.PermView) + `), '')`
}

func scanPlace(r pgx.CollectableRow) (Place, error) {
	var x Place
	var covers *int64
	var name string
	err := r.Scan(&x.ID, &x.Kind, &x.Path, &x.Pattern, &x.Hours, &x.Bytes, &covers, &x.Active, &x.Note, &name)
	if covers != nil {
		x.Covers = &inventory.Ref{ID: *covers, Name: name}
		if name == "" {
			x.Covers.ID = 0
		}
	}
	return x, err
}

// Places returns what is set at one place; kind "" is everywhere.
func (s *Service) Places(ctx context.Context, p *auth.Principal, kind string, id int64) ([]Place, error) {
	if err := may(ctx, s.Pool, p, kind, id, PermView); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, placeCols(p)+at(kind)+` ORDER BY b.kind = 'stated', b.path, b.pattern, b.id`, inventory.Args(p, pgx.NamedArgs{"at": id}))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanPlace)
	if out == nil {
		out = []Place{}
	}
	return out, err
}

func (x *Place) clean(kind string, host int64) error {
	var err error
	if x.Note, err = inventory.Line(x.Note, 500, true, "err.folder_note"); err != nil {
		return err
	}
	if x.Covers != nil && (kind != "hosts" || x.Covers.ID == host) {
		if kind != "hosts" {
			return apperr.BadRequest("err.backup_covers")
		}
		x.Covers = nil
	}
	if x.Kind == "stated" {
		if x.Note == "" && x.Active || x.Covers != nil {
			return apperr.BadRequest("err.backup_stated")
		}
		x.Path, x.Pattern, x.Hours, x.Bytes = "", "", 26, 1
		return nil
	}
	x.Path, x.Pattern = strings.TrimSpace(x.Path), strings.TrimSpace(x.Pattern)
	if len(x.Path) > 1 && !strings.HasSuffix(x.Path, `:\`) {
		x.Path = strings.TrimRight(x.Path, `/\`)
	}
	if x.Pattern == "*" {
		x.Pattern = ""
	}
	if x.Kind == "folders" {
		x.Bytes = 1
	}
	if x.Kind != "files" && x.Kind != "folders" || x.Hours < 1 || x.Hours > probe.MaxBackupHours || x.Bytes < 1 || x.Bytes > probe.MaxBackupBytes {
		return apperr.BadRequest("err.backup")
	}
	if !(probe.Watch{Path: x.Path}).GoodPath() {
		return apperr.BadRequest("err.folder_path")
	}
	if !(probe.Backup{Kind: x.Kind, Path: x.Path, Pattern: x.Pattern, Hours: x.Hours, Bytes: x.Bytes}).Good() {
		return apperr.BadRequest("err.backup_pattern")
	}
	return nil
}

// Save adds a place with backups (id 0) or changes one.
func (s *Service) Save(ctx context.Context, p *auth.Principal, kind string, where, id int64, in Place) (int64, error) {
	if err := in.clean(kind, where); err != nil {
		return 0, err
	}
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := may(ctx, tx, p, kind, where, PermEdit); err != nil {
			return err
		}
		var covers *int64
		if in.Covers != nil { // it is said about that server that it is backed up
			covers = &in.Covers.ID
			if err := inventory.May(ctx, tx, p, "hosts", *covers, PermEdit); err != nil {
				return err
			}
		}
		var before any
		if id != 0 {
			was, err := one(ctx, tx, p, kind, where, id)
			if err != nil {
				return err
			}
			if was.Covers != nil && was.Covers.ID == 0 { // or a server the person does not know about would lose it
				return apperr.Forbidden("err.backup_hidden")
			}
			before = was
			if _, err := tx.Exec(ctx, `UPDATE backup_places SET kind=$2, path=$3, pattern=$4, hours=$5, bytes=$6, covers_id=$7, active=$8, note=$9, updated_at=now() WHERE id=$1`,
				id, in.Kind, in.Path, in.Pattern, in.Hours, in.Bytes, covers, in.Active, in.Note); err != nil {
				return twice(err)
			}
		} else {
			var ids [3]*int64
			if i := slices.Index([]string{"hosts", "lists", "networks"}, kind); i >= 0 {
				ids[i] = &where
			}
			if err := tx.QueryRow(ctx, `INSERT INTO backup_places (host_id, list_id, network_id, kind, path, pattern, hours, bytes, covers_id, active, note) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`,
				ids[0], ids[1], ids[2], in.Kind, in.Path, in.Pattern, in.Hours, in.Bytes, covers, in.Active, in.Note).Scan(&id); err != nil {
				return twice(err)
			}
		}
		in.ID = id
		return log(ctx, tx, p, "backup.place", kind, where, before, in)
	})
	return id, err
}

func twice(err error) error {
	if db.IsUniqueViolation(err) {
		return apperr.Conflict("err.backup_twice")
	}
	return err
}

func one(ctx context.Context, tx pgx.Tx, p *auth.Principal, kind string, where, id int64) (*Place, error) {
	rows, err := tx.Query(ctx, placeCols(p)+at(kind)+` AND b.id=@id FOR UPDATE`, inventory.Args(p, pgx.NamedArgs{"at": where, "id": id}))
	if err != nil {
		return nil, err
	}
	x, err := pgx.CollectExactlyOneRow(rows, scanPlace)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	return &x, err
}

func log(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, kind string, where int64, before, after any) error {
	entity := "settings"
	if kind != "" {
		entity = inventory.Entity(kind)
	}
	return audit.Log(ctx, tx, p.UserID, action, entity, where, before, after)
}

// Delete takes a place away.
func (s *Service) Delete(ctx context.Context, p *auth.Principal, kind string, where, id int64) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := may(ctx, tx, p, kind, where, PermEdit); err != nil {
			return err
		}
		was, err := one(ctx, tx, p, kind, where, id)
		if err != nil {
			return err
		}
		if was.Covers != nil && was.Covers.ID == 0 {
			return apperr.Forbidden("err.backup_hidden")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM backup_places WHERE id=$1`, id); err != nil {
			return err
		}
		return log(ctx, tx, p, "backup.unplace", kind, where, was, nil)
	})
}
