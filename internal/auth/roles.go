package auth

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/plugin"
)

// Role bundles permissions. Rights exist only through roles.
type Role struct {
	ID      int64    `json:"id"`
	Builtin string   `json:"builtin,omitempty"` // admin, everyone
	Name    string   `json:"name"`              // empty for built-in roles (translated in the frontend)
	Perms   []string `json:"perms"`
	Members int      `json:"members"`
}

// RoleInput is what an admin sends for a role.
type RoleInput struct {
	Name  string   `json:"name"`
	Perms []string `json:"perms"`
}

// CheckPerms validates permission keys for a role.
func CheckPerms(keys []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, k := range keys {
		if _, ok := plugin.PermissionDef(k); !ok {
			return nil, apperr.BadRequest("err.permission")
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out, nil
}

// CleanRoleName trims a role name (1 to 100 characters, one line).
func CleanRoleName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 || strings.ContainsAny(name, "\r\n") {
		return "", apperr.BadRequest("err.role_name")
	}
	return name, nil
}

// EnsureRoles creates the built-in roles on the first start. Later changes
// by admins are kept (only missing roles are added).
func (s *Service) EnsureRoles(ctx context.Context) error {
	everyone := []string{}
	for _, d := range plugin.Permissions() {
		if d.Default {
			everyone = append(everyone, d.Key)
		}
	}
	for _, b := range []struct {
		key   string
		perms []string
	}{{"admin", []string{"core.admin"}}, {"everyone", everyone}} {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO roles (builtin, perms) VALUES ($1,$2) ON CONFLICT (builtin) DO NOTHING`, b.key, b.perms); err != nil {
			return err
		}
	}
	return nil
}

// Roles lists the roles (admin).
func (s *Service) Roles(ctx context.Context, p *Principal) ([]Role, error) {
	if err := needAdmin(p); err != nil {
		return nil, err
	}
	return db.List(ctx, s.Pool, pgx.RowToStructByPos[Role], `SELECT r.id, coalesce(r.builtin,''), r.name, r.perms,
		(SELECT count(*) FROM role_members m WHERE m.role_id=r.id)
		FROM roles r ORDER BY r.builtin NULLS LAST, lower(r.name)`)
}

// SaveRole creates (id 0) or changes a role (admin).
// The admin role always keeps exactly core.admin.
func (s *Service) SaveRole(ctx context.Context, p *Principal, id int64, in RoleInput) (int64, error) {
	if err := needAdmin(p); err != nil {
		return 0, err
	}
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var builtin string
		if id != 0 {
			err := tx.QueryRow(ctx, `SELECT coalesce(builtin,'') FROM roles WHERE id=$1 FOR UPDATE`, id).Scan(&builtin)
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.NotFound("err.not_found")
			}
			if err != nil {
				return err
			}
		}
		perms, err := CheckPerms(in.Perms)
		if err != nil {
			return err
		}
		if builtin == "admin" && !slices.Equal(perms, []string{"core.admin"}) {
			return apperr.Conflict("err.role_builtin")
		}
		name := ""
		if builtin == "" {
			if name, err = CleanRoleName(in.Name); err != nil {
				return err
			}
		}
		if id == 0 {
			err = tx.QueryRow(ctx, `INSERT INTO roles (name, perms) VALUES ($1,$2) RETURNING id`, name, perms).Scan(&id)
		} else {
			_, err = tx.Exec(ctx, `UPDATE roles SET name=$2, perms=$3 WHERE id=$1`, id, name, perms)
		}
		if db.IsUniqueViolation(err) {
			return apperr.Conflict("err.role_exists")
		}
		if err != nil {
			return err
		}
		// nobody may take away the last way to administer the app
		if !hasAdmin(ctx, tx) {
			return apperr.Conflict("err.last_admin")
		}
		return audit.Log(ctx, tx, p.UserID, "role.save", "role", id, nil, map[string]any{"name": name, "perms": perms})
	})
	return id, err
}

// DeleteRole removes a role (admin), together with all its assignments. Built-in roles stay.
func (s *Service) DeleteRole(ctx context.Context, p *Principal, id int64) error {
	if err := needAdmin(p); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var builtin string
		err := tx.QueryRow(ctx, `DELETE FROM roles WHERE id=$1 RETURNING coalesce(builtin,'')`, id).Scan(&builtin)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		if builtin != "" {
			return apperr.Conflict("err.role_builtin")
		}
		if !hasAdmin(ctx, tx) {
			return apperr.Conflict("err.last_admin")
		}
		return audit.Log(ctx, tx, p.UserID, "role.delete", "role", id, nil, nil)
	})
}

// hasAdmin reports whether an active account still has core.admin.
func hasAdmin(ctx context.Context, q db.Querier) bool {
	var ok bool
	_ = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users u WHERE u.disabled_at IS NULL AND u.kind='user' AND EXISTS (
		SELECT 1 FROM role_members m JOIN roles r ON r.id=m.role_id
		WHERE 'core.admin' = ANY(r.perms) AND num_nonnulls(m.network_id, m.list_id, m.host_id) = 0
		  AND (m.user_id=u.id OR m.group_id IN (SELECT group_id FROM user_groups WHERE user_id=u.id))))`).Scan(&ok)
	return ok
}

// everywhere: memberships that are not limited to one network, list or host.
const everywhere = `num_nonnulls(network_id, list_id, host_id) = 0`

// setRoles replaces the roles a user or a group has everywhere. Roles for
// single networks, lists or hosts are set there and stay.
func setRoles(ctx context.Context, tx pgx.Tx, col string, id int64, roles []int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM role_members WHERE `+col+`=$1 AND `+everywhere, id); err != nil {
		return err
	}
	for _, r := range roles {
		tag, err := tx.Exec(ctx, `INSERT INTO role_members (role_id, `+col+`)
			SELECT id, $2 FROM roles WHERE id=$1 AND coalesce(builtin,'') <> 'everyone' ON CONFLICT DO NOTHING`, r, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var dup bool
			_ = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM role_members WHERE role_id=$1 AND `+col+`=$2 AND `+everywhere+`)`, r, id).Scan(&dup)
			if !dup {
				return apperr.BadRequest("err.roles")
			}
		}
	}
	return nil
}

// HasAdmin is hasAdmin for the parts that change accounts and groups from outside.
func HasAdmin(ctx context.Context, q db.Querier) bool { return hasAdmin(ctx, q) }
