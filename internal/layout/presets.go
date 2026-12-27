package layout

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Preset is what admins decide for a person, a group, a role or (none of them) everyone.
type Preset struct {
	ID       int64    `json:"id"`
	UserID   *int64   `json:"user_id"`
	GroupID  *int64   `json:"group_id"`
	RoleID   *int64   `json:"role_id"`
	Rank     int      `json:"rank"`
	Fixed    bool     `json:"fixed"`
	Settings Settings `json:"settings"`
}

func needAdmin(p *auth.Principal) error {
	if !p.Admin() {
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

// Presets lists the presets in the order in which they apply.
func (s *Service) Presets(ctx context.Context, p *auth.Principal) ([]Preset, error) {
	if err := needAdmin(p); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, user_id, group_id, role_id, rank, fixed, settings FROM presets ORDER BY user_id IS NULL, group_id IS NULL, role_id IS NULL, rank, id`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Preset])
	if out == nil {
		out = []Preset{}
	}
	return out, err
}

// SavePreset creates (id 0) or changes a preset. For whom it is does not change.
func (s *Service) SavePreset(ctx context.Context, p *auth.Principal, id int64, in Preset) (int64, error) {
	if err := needAdmin(p); err != nil {
		return 0, err
	}
	targets := 0
	for _, x := range []*int64{in.UserID, in.GroupID, in.RoleID} {
		if x != nil {
			targets++
		}
	}
	if targets > 1 || in.Rank < 0 || in.Rank > 1000 {
		return 0, bad()
	}
	kinds, err := s.kinds(ctx, `v.owner_id IS NULL`, p.UserID) // an own view would not open for the others
	if err != nil {
		return 0, err
	}
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before any
		var old *Preset
		had := Settings{}
		if id != 0 {
			if old, err = presetOf(ctx, tx, id); err != nil {
				return err
			}
			before, had = old, old.Settings
		}
		if in.Settings, err = in.Settings.clean(kinds, true, had); err != nil {
			return err
		}
		b, err := json.Marshal(in.Settings)
		if err != nil {
			return err
		}
		if old == nil {
			err = tx.QueryRow(ctx, `INSERT INTO presets (user_id, group_id, role_id, rank, fixed, settings) VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, in.UserID, in.GroupID, in.RoleID, in.Rank, in.Fixed, b).Scan(&id)
		} else {
			in.UserID, in.GroupID, in.RoleID = old.UserID, old.GroupID, old.RoleID
			_, err = tx.Exec(ctx, `UPDATE presets SET rank=$2, fixed=$3, settings=$4, updated_at=now() WHERE id=$1`, id, in.Rank, in.Fixed, b)
		}
		if db.IsUniqueViolation(err) {
			return apperr.Conflict("err.preset_exists")
		}
		if db.IsForeignKeyViolation(err) {
			return apperr.BadRequest("err.not_found")
		}
		if err != nil {
			return err
		}
		in.ID = id
		return audit.Log(ctx, tx, p.UserID, "preset.save", "preset", id, before, in)
	})
	return id, err
}

func presetOf(ctx context.Context, tx pgx.Tx, id int64) (*Preset, error) {
	o := Preset{ID: id}
	err := tx.QueryRow(ctx, `SELECT user_id, group_id, role_id, rank, fixed, settings FROM presets WHERE id=$1 FOR UPDATE`, id).Scan(&o.UserID, &o.GroupID, &o.RoleID, &o.Rank, &o.Fixed, &o.Settings)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	return &o, err
}

// DeletePreset deletes a preset.
func (s *Service) DeletePreset(ctx context.Context, p *auth.Principal, id int64) error {
	if err := needAdmin(p); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		before, err := presetOf(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM presets WHERE id=$1`, id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "preset.delete", "preset", id, before, nil)
	})
}

// Preview is what another person sees: the arrangement and the rights that decide what is in the menu.
type Preview struct {
	Name   string   `json:"name"`
	Layout *Layout  `json:"layout"`
	Perms  []string `json:"perms"`
	Scoped []string `json:"scoped"`
	Admin  bool     `json:"admin"`
}

// As returns another person, for an admin who looks at what that person sees.
// An admin has every right, so what is shown is within the rights of both.
// Language and time zone stay those of the admin.
func (s *Service) As(ctx context.Context, p *auth.Principal, uid int64) (*auth.Principal, error) {
	if err := needAdmin(p); err != nil {
		return nil, err
	}
	o, err := s.Auth.Load(ctx, uid)
	if err != nil {
		if !errors.Is(err, auth.ErrNoLogin) {
			return nil, err
		}
		return nil, apperr.NotFound("err.not_found")
	}
	o.Lang, o.TimeZone = p.Lang, p.TimeZone
	return o, nil
}

// PreviewOf shows an admin what a person gets, without logging in as them.
func (s *Service) PreviewOf(ctx context.Context, p *auth.Principal, uid int64) (*Preview, error) {
	o, err := s.As(ctx, p, uid)
	if err != nil {
		return nil, err
	}
	l, err := s.For(ctx, o)
	if err != nil {
		return nil, err
	}
	name := o.Name
	if name == "" {
		name = o.Email
	}
	return &Preview{Name: name, Layout: l, Perms: o.Perms(), Scoped: o.Scoped(), Admin: o.Admin()}, nil
}
