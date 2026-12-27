package inventory

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/plugin"
)

// Access is a role for one network, list or host: of a person or a group.
type Access struct {
	RoleID  int64  `json:"role_id"`
	UserID  *int64 `json:"user_id"`
	GroupID *int64 `json:"group_id"`
}

func access(ctx context.Context, q db.Querier, k Kind, id int64) ([]Access, error) {
	rows, err := q.Query(ctx, `SELECT role_id, user_id, group_id FROM role_members WHERE `+k.column+`=$1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Access])
	if out == nil {
		out = []Access{}
	}
	return out, err
}

// Access lists the roles given for this object only (admin).
func (s *Service) Access(ctx context.Context, p *auth.Principal, kind string, id int64) ([]Access, error) {
	if !p.Admin() {
		return nil, apperr.Forbidden("err.forbidden")
	}
	if err := Kinds[kind].may(ctx, s.Pool, p, id, PermView); err != nil {
		return nil, err
	}
	return access(ctx, s.Pool, Kinds[kind], id)
}

// SaveAccess replaces the roles given for this object only (admin). A role
// needs at least one permission that can be limited, else it would do nothing.
func (s *Service) SaveAccess(ctx context.Context, p *auth.Principal, kind string, id int64, in []Access) error {
	if !p.Admin() {
		return apperr.Forbidden("err.forbidden")
	}
	if len(in) > 1000 {
		return apperr.BadRequest("err.access")
	}
	scoped := []string{}
	for _, d := range plugin.Permissions() {
		if d.Scoped {
			scoped = append(scoped, d.Key)
		}
	}
	k := Kinds[kind]
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := k.may(ctx, tx, p, id, PermEdit); err != nil {
			return err
		}
		before, err := access(ctx, tx, k, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM role_members WHERE `+k.column+`=$1`, id); err != nil {
			return err
		}
		for _, a := range in {
			if (a.UserID == nil) == (a.GroupID == nil) {
				return apperr.BadRequest("err.access")
			}
			tag, err := tx.Exec(ctx, `INSERT INTO role_members (role_id, user_id, group_id, `+k.column+`)
				SELECT r.id, $2, $3, $4 FROM roles r WHERE r.id=$1 AND r.builtin IS NULL AND r.perms && $5
				AND ($2::bigint IS NULL OR EXISTS (SELECT 1 FROM users WHERE id=$2 AND kind='user'))`, a.RoleID, a.UserID, a.GroupID, id, scoped)
			if db.IsForeignKeyViolation(err) || db.IsUniqueViolation(err) {
				return apperr.BadRequest("err.access")
			}
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return apperr.BadRequest("err.access_role")
			}
		}
		return audit.Log(ctx, tx, p.UserID, "access.save", k.entity, id, before, in)
	})
}
