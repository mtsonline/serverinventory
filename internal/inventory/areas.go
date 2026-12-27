package inventory

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Area is a list or a network.
type Area struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	CIDR        string    `json:"cidr,omitempty"` // networks only
	Description string    `json:"description"`
	Created     time.Time `json:"created_at"`
	Updated     time.Time `json:"updated_at"`
	Hosts       int       `json:"hosts"` // hosts in it that the person may see
	Parent      *Ref      `json:"parent"`
	Comments    int       `json:"comments"`
	CanEdit     bool      `json:"can_edit"`
	CanComment  bool      `json:"can_comment"`
}

// AreaInput is what a person sends to create or change a list or network.
type AreaInput struct {
	Name        string `json:"name"`
	CIDR        string `json:"cidr,omitempty"`
	Description string `json:"description"`
}

// CleanCIDR checks a network ("10.1.0.0/16"); an address inside it is taken as its network.
func CleanCIDR(s string) (string, error) {
	n, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil || n.Addr().Is4In6() || n.Addr().Zone() != "" || n.Bits() == 0 {
		return "", apperr.BadRequest("err.cidr")
	}
	return n.Masked().String(), nil
}

func (k Kind) columns(p *auth.Principal) string {
	if k.table == "networks" {
		return `n.id, n.name, n.cidr::text, n.description, n.created_at, n.updated_at,
			(SELECT count(*) FROM hosts h WHERE h.ip <<= n.cidr AND h.deleted_at IS NULL AND ` + hostsWith(p, PermView) + `),
			(SELECT json_build_object('id', o.id, 'name', o.name, 'cidr', o.cidr::text) FROM networks o WHERE n.cidr << o.cidr AND o.id IN (SELECT n.id FROM networks n WHERE ` + networksWith(p, PermView) + `) ORDER BY masklen(o.cidr) DESC LIMIT 1),
			(SELECT count(*) FROM comments c WHERE c.network_id=n.id), ` + networksWith(p, PermEdit) + `, ` + networksWith(p, PermComment)
	}
	return `l.id, l.name, '', l.description, l.created_at, l.updated_at,
		(SELECT count(*) FROM host_list_members lm JOIN hosts h ON h.id=lm.host_id WHERE lm.list_id=l.id AND h.deleted_at IS NULL AND ` + hostsWith(p, PermView) + `),
		NULL::json, (SELECT count(*) FROM comments c WHERE c.list_id=l.id), ` + listsWith(p, PermEdit) + `, ` + listsWith(p, PermComment)
}

func (k Kind) areas(ctx context.Context, q db.Querier, p *auth.Principal, id int64) ([]Area, error) {
	order := `lower(l.name)`
	if k.table == "networks" {
		order = `n.cidr`
	}
	rows, err := q.Query(ctx, `SELECT `+k.columns(p)+` FROM `+k.table+` `+k.alias+` WHERE `+k.with(p, PermView)+` AND (@id::bigint = 0 OR `+k.alias+`.id=@id) ORDER BY `+order,
		args(p, pgx.NamedArgs{"id": id}))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Area, error) {
		var a Area
		err := r.Scan(&a.ID, &a.Name, &a.CIDR, &a.Description, &a.Created, &a.Updated, &a.Hosts, &a.Parent, &a.Comments, &a.CanEdit, &a.CanComment)
		return a, err
	})
	if out == nil {
		out = []Area{}
	}
	return out, err
}

// Areas lists the lists or the networks the person may see.
func (s *Service) Areas(ctx context.Context, p *auth.Principal, kind string) ([]Area, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	return Kinds[kind].areas(ctx, s.Pool, p, 0)
}

// Area returns one list or network.
func (s *Service) Area(ctx context.Context, p *auth.Principal, kind string, id int64) (*Area, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	l, err := Kinds[kind].areas(ctx, s.Pool, p, id)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, apperr.NotFound("err.not_found")
	}
	return &l[0], nil
}

// SaveArea creates (id 0) or changes a list or network. Creating one and
// changing the address range of a network can move hosts between roles, so
// both need the permission everywhere.
func (s *Service) SaveArea(ctx context.Context, p *auth.Principal, kind string, id int64, in AreaInput) (int64, error) {
	k := Kinds[kind]
	if err := needSomewhere(p, PermEdit); err != nil {
		return 0, err
	}
	var err error
	if in.Name, err = line(in.Name, 200, false, "err.area_name"); err != nil {
		return 0, err
	}
	if in.Description, err = text(in.Description, 2000, true, "err.description"); err != nil {
		return 0, err
	}
	network := kind == "networks"
	if network {
		if in.CIDR, err = CleanCIDR(in.CIDR); err != nil {
			return 0, err
		}
	} else if in.CIDR != "" {
		return 0, apperr.BadRequest("err.cidr")
	}
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before any
		if id == 0 {
			if err := need(p, PermEdit); err != nil {
				return err
			}
			if network {
				err = tx.QueryRow(ctx, `INSERT INTO networks (name, cidr, description) VALUES ($1,$2::cidr,$3) RETURNING id`, in.Name, in.CIDR, in.Description).Scan(&id)
			} else {
				err = tx.QueryRow(ctx, `INSERT INTO host_lists (name, description) VALUES ($1,$2) RETURNING id`, in.Name, in.Description).Scan(&id)
			}
		} else {
			if err := k.may(ctx, tx, p, id, PermEdit); err != nil {
				return err
			}
			old, err := k.areas(ctx, tx, p, id)
			if err != nil {
				return err
			}
			if len(old) == 0 {
				return apperr.NotFound("err.not_found")
			}
			before = AreaInput{Name: old[0].Name, CIDR: old[0].CIDR, Description: old[0].Description}
			if network && in.CIDR != old[0].CIDR {
				if err := need(p, PermEdit); err != nil {
					return err
				}
			}
			if network {
				_, err = tx.Exec(ctx, `UPDATE networks SET name=$2, cidr=$3::cidr, description=$4, updated_at=now() WHERE id=$1`, id, in.Name, in.CIDR, in.Description)
			} else {
				_, err = tx.Exec(ctx, `UPDATE host_lists SET name=$2, description=$3, updated_at=now() WHERE id=$1`, id, in.Name, in.Description)
			}
			if err != nil {
				return areaErr(err)
			}
		}
		if err != nil {
			return areaErr(err)
		}
		return audit.Log(ctx, tx, p.UserID, k.entity+".save", k.entity, id, before, in)
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

func areaErr(err error) error {
	if db.IsUniqueViolation(err) {
		return apperr.Conflict("err.area_exists")
	}
	return err
}

// DeleteArea deletes a list or network; its hosts stay. The change log keeps
// what belonged to it: comments, who was responsible, and the members.
func (s *Service) DeleteArea(ctx context.Context, p *auth.Principal, kind string, id int64) error {
	k := Kinds[kind]
	if err := need(p, PermEdit); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM `+k.table+` WHERE id=$1 FOR UPDATE`, id); err != nil {
			return err
		}
		if err := k.may(ctx, tx, p, id, PermEdit); err != nil {
			return err
		}
		var before map[string]any
		err := tx.QueryRow(ctx, `SELECT to_jsonb(a) || jsonb_build_object(
			'comments', (SELECT jsonb_agg(jsonb_build_object('field', c.field, 'body', c.body, 'author_id', c.author_id, 'created_at', c.created_at) ORDER BY c.id) FROM comments c WHERE c.`+k.column+`=a.id),
			'duties', (SELECT jsonb_agg(jsonb_build_object('duty', d.duty, 'contact_id', d.contact_id)) FROM duties d WHERE d.`+k.column+`=a.id),
			'roles', (SELECT jsonb_agg(jsonb_build_object('role_id', m.role_id, 'user_id', m.user_id, 'group_id', m.group_id)) FROM role_members m WHERE m.`+k.column+`=a.id),
			'members', (SELECT jsonb_agg(m.host_id) FROM host_list_members m WHERE '`+kind+`'='lists' AND m.list_id=a.id))
			FROM `+k.table+` a WHERE a.id=$1`, id).Scan(&before)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM `+k.table+` WHERE id=$1`, id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, k.entity+".delete", k.entity, id, before, nil)
	})
}
