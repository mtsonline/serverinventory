package layout

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

// View is a list with its filter, order and look under a name.
type View struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Query    string    `json:"query"`
	Everyone bool      `json:"everyone"` // made by admins for all
	Shared   bool      `json:"shared"`   // whoever is logged in may open it with the link
	Mine     bool      `json:"mine"`
	CanEdit  bool      `json:"can_edit"`
	Updated  time.Time `json:"updated_at"`
}

// ViewInput is what a person sends to save a view.
type ViewInput struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Query    string `json:"query"`
	Everyone bool   `json:"everyone"`
	Shared   bool   `json:"shared"`
}

const maxViews = 300 // of one person

func (s *Service) views(ctx context.Context, p *auth.Principal, where string, more pgx.NamedArgs) ([]View, error) {
	a := pgx.NamedArgs{"me": p.UserID, "admin": p.Admin()}
	for k, v := range more {
		a[k] = v
	}
	rows, err := s.Pool.Query(ctx, `SELECT v.id, v.name, v.kind, v.query, v.owner_id IS NULL, v.shared, coalesce(v.owner_id=@me, false), CASE WHEN v.owner_id IS NULL THEN @admin ELSE v.owner_id=@me END, v.updated_at
		FROM views v WHERE `+where+` ORDER BY lower(v.name), v.id`, a)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[View])
	if out == nil {
		out = []View{}
	}
	return out, err
}

const readable = `(v.owner_id=@me OR v.owner_id IS NULL OR v.shared)`

// View returns one view: an own one, one for everyone or one that was shared.
func (s *Service) View(ctx context.Context, p *auth.Principal, id int64) (*View, error) {
	l, err := s.views(ctx, p, `v.id=@id AND `+readable, pgx.NamedArgs{"id": id})
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, apperr.NotFound("err.not_found")
	}
	return &l[0], nil
}

// usable are the kinds of the views a person may use, by number.
func (s *Service) usable(ctx context.Context, p *auth.Principal) (map[string]string, error) {
	return s.kinds(ctx, readable, p.UserID)
}

func (s *Service) kinds(ctx context.Context, where string, me int64) (map[string]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT v.id, v.kind FROM views v WHERE `+where, pgx.NamedArgs{"me": me})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var id int64
	var kind string
	_, err = pgx.ForEachRow(rows, []any{&id, &kind}, func() error { out[strconv.FormatInt(id, 10)] = kind; return nil })
	return out, err
}

// lookup finds a view by its reference, for a report.
func (s *Service) lookup(ctx context.Context, p *auth.Principal, ref string) (name, kind, query string, err error) {
	if v := supplied(ref); v != nil {
		return "", v.Kind, v.Query, nil
	}
	v, err := s.View(ctx, p, refID(ref))
	if err != nil {
		return "", "", "", err
	}
	return v.Name, v.Kind, v.Query, nil
}

// SaveView creates (id 0) or changes a view. Views for everyone are a matter
// of the admins; such a view stays one, others may be using it.
func (s *Service) SaveView(ctx context.Context, p *auth.Principal, id int64, in ViewInput) (int64, error) {
	var err error
	if in.Name, err = inventory.Line(in.Name, 100, false, "err.view_name"); err != nil {
		return 0, err
	}
	if !slices.Contains(Kinds, in.Kind) || len(in.Query) > maxQuery {
		return 0, apperr.BadRequest("err.view")
	}
	q, err := url.ParseQuery(in.Query)
	if err != nil {
		return 0, apperr.BadRequest("err.view")
	}
	for k, v := range q {
		if !columnRE.MatchString(k) || len(v) != 1 {
			return 0, apperr.BadRequest("err.view")
		}
	}
	for _, k := range []string{"page", "before", "saved"} { // where somebody was reading belongs to no view
		q.Del(k)
	}
	if err := s.Check(ctx, p, in.Kind, q); err != nil {
		return 0, err
	}
	in.Query = q.Encode()
	if in.Everyone && !p.Admin() {
		return 0, apperr.Forbidden("err.forbidden")
	}
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var owner *int64
		if !in.Everyone {
			owner = &p.UserID
		}
		var before *ViewInput
		if id == 0 {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM views WHERE owner_id=$1`, p.UserID).Scan(&n); err != nil {
				return err
			}
			if n >= maxViews && !in.Everyone {
				return apperr.Conflict("err.view_limit")
			}
			err = tx.QueryRow(ctx, `INSERT INTO views (owner_id, name, kind, query, shared) VALUES ($1,$2,$3,$4,$5) RETURNING id`, owner, in.Name, in.Kind, in.Query, in.Shared).Scan(&id)
		} else {
			if before, err = mayChange(ctx, tx, p, id); err != nil {
				return err
			}
			if before.Everyone && !in.Everyone || before.Kind != in.Kind { // tiles and reports rely on the kind
				return apperr.BadRequest("err.view")
			}
			_, err = tx.Exec(ctx, `UPDATE views SET owner_id=$2, name=$3, query=$4, shared=$5, updated_at=now() WHERE id=$1`, id, owner, in.Name, in.Query, in.Shared)
		}
		if db.IsUniqueViolation(err) {
			return apperr.Conflict("err.view_exists")
		}
		if err != nil {
			return err
		}
		var old any
		if before != nil {
			old = before
		}
		return audit.Log(ctx, tx, p.UserID, "view.save", "view", id, old, in)
	})
	return id, err
}

// mayChange locks a view the person may change. The view of somebody else is not found, also when it is shared.
func mayChange(ctx context.Context, tx pgx.Tx, p *auth.Principal, id int64) (*ViewInput, error) {
	var v ViewInput
	err := tx.QueryRow(ctx, `SELECT name, kind, query, owner_id IS NULL, shared FROM views WHERE id=$1 AND (owner_id=$2 OR owner_id IS NULL) FOR UPDATE`, id, p.UserID).Scan(&v.Name, &v.Kind, &v.Query, &v.Everyone, &v.Shared)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, apperr.NotFound("err.not_found")
	case err != nil:
		return nil, err
	case v.Everyone && !p.Admin():
		return nil, apperr.Forbidden("err.forbidden")
	}
	return &v, nil
}

// DeleteView deletes a view. Tiles and reports with it stay and say that it is gone.
func (s *Service) DeleteView(ctx context.Context, p *auth.Principal, id int64) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		before, err := mayChange(ctx, tx, p, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM views WHERE id=$1`, id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "view.delete", "view", id, before, nil)
	})
}
