package scim

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/db"
)

// group is a group of the provider. Members are people only, no groups.
type group struct {
	gid        int64
	ID         string
	ExternalID string
	Name       string
	Created    time.Time
	Updated    time.Time
	Members    []ref
}

const (
	groupFrom    = ` FROM scim_groups x JOIN groups g ON g.id=x.group_id WHERE x.deleted_at IS NULL`
	groupCols    = `SELECT g.id, x.id::text, x.external_id, g.name, x.created_at, x.updated_at, `
	groupMembers = `coalesce((SELECT jsonb_agg(jsonb_build_object('value', su.id, 'display', coalesce(nullif(u.name, ''), u.email), 'type', 'User') ORDER BY u.id)
		FROM user_groups ug JOIN scim_users su ON su.user_id=ug.user_id AND su.deleted_at IS NULL JOIN users u ON u.id=su.user_id WHERE ug.group_id=g.id), '[]')`
)

func scanGroup(r pgx.CollectableRow) (group, error) {
	var g group
	err := r.Scan(&g.gid, &g.ID, &g.ExternalID, &g.Name, &g.Created, &g.Updated, &g.Members)
	return g, err
}

// groupSelect leaves out the members when nobody asked for them: there may be very many.
func groupSelect(members bool) string {
	if members {
		return groupCols + groupMembers + groupFrom
	}
	return groupCols + `'[]'::jsonb` + groupFrom
}

var groupColumns = map[string]column{
	"id": {sql: "x.id::text", kind: 'x'}, "externalid": {sql: "x.external_id", kind: 'x'}, "displayname": {sql: "g.name", kind: 's'},
	"meta.resourcetype": {sql: "'Group'", kind: 's'}, "meta.created": {sql: "x.created_at", kind: 't'}, "meta.lastmodified": {sql: "x.updated_at", kind: 't'},
	"members": inMembers("su.id::text"), "members.value": inMembers("su.id::text"),
}

func inMembers(sql string) column {
	return column{sql: sql, kind: 'x', in: `EXISTS (SELECT 1 FROM user_groups ug JOIN scim_users su ON su.user_id=ug.user_id AND su.deleted_at IS NULL WHERE ug.group_id=g.id AND %s)`}
}

func getGroup(ctx context.Context, q db.Querier, id string, members bool) (group, error) {
	l, err := db.List(ctx, q, scanGroup, groupSelect(members)+` AND x.id::text=$1`, strings.ToLower(id))
	if err != nil {
		return group{}, err
	}
	if len(l) == 0 {
		return group{}, errNoGroup
	}
	return l[0], nil
}

// memberIDs reads members: [{"value": "…"}], one object or plain ids.
func memberIDs(v any) ([]string, error) {
	list, ok := v.([]any)
	if v != nil && !ok {
		list = []any{v}
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		if m, ok := e.(map[string]any); ok {
			e = nil
			for k, x := range m {
				switch strings.ToLower(k) {
				case "value":
					e = x
				case "type":
					if t, _ := x.(string); strings.EqualFold(t, "Group") {
						return nil, badValue("Groups cannot be members of groups here.")
					}
				}
			}
		}
		id, ok := e.(string)
		if !ok || id == "" || !line(id, 100) {
			return nil, badValue("Every member needs the id of a user in value.")
		}
		out = append(out, strings.ToLower(id))
	}
	return out, nil
}

// changes of a group; nil fields stay as they are.
type groupChange struct {
	name, external *string
	members        *[]string // exactly these
	add, drop      []string
}

func groupName(v any) (*string, error) {
	n, err := text("displayName", v, 200)
	if err == nil && n == "" {
		err = badValue("displayName is required.")
	}
	return &n, err
}

// set takes over one attribute of a body (POST, PUT, or PATCH without a path).
func (c *groupChange) set(attr string, v any, add bool) error {
	var err error
	switch attrName(attr) {
	case "displayname":
		c.name, err = groupName(v)
	case "externalid":
		var x string
		x, err = text("externalId", v, 500)
		c.external = &x
	case "members":
		var ids []string
		if ids, err = memberIDs(v); err != nil {
			return err
		}
		if add {
			c.add = append(c.add, ids...)
		} else {
			c.members = &ids
		}
	}
	return err
}

// readGroup reads the whole group (POST, PUT): what is missing is removed.
func readGroup(body map[string]any) (groupChange, error) {
	none := ""
	c := groupChange{external: &none, members: &[]string{}}
	for k, v := range body {
		if err := c.set(k, v, false); err != nil {
			return c, err
		}
	}
	if c.name == nil {
		return c, badValue("displayName is required.")
	}
	return c, nil
}

func (s *Service) createGroup(ctx context.Context, body map[string]any) (group, error) {
	var g group
	c, err := readGroup(body)
	if err != nil {
		return g, err
	}
	err = s.change(ctx, func(tx pgx.Tx) error {
		// a group the provider had and removed is taken again, with the roles it has
		var again bool
		err := tx.QueryRow(ctx, `SELECT g.id, x.deleted_at IS NOT NULL FROM groups g LEFT JOIN scim_groups x ON x.group_id=g.id WHERE lower(g.name)=lower($1)`, *c.name).Scan(&g.gid, &again)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if err := tx.QueryRow(ctx, `INSERT INTO groups (name) VALUES ($1) RETURNING id`, *c.name).Scan(&g.gid); err != nil {
				return err
			}
		case err != nil:
			return err
		case !again:
			return conflict("There is already a group with this name. Groups made in the administration or by another sync are not taken over.")
		}
		if err := tx.QueryRow(ctx, `INSERT INTO scim_groups (group_id) VALUES ($1) ON CONFLICT (group_id) DO UPDATE SET id=gen_random_uuid(), created_at=now(), deleted_at=NULL RETURNING id::text`,
			g.gid).Scan(&g.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE groups SET name=$2, external_source='scim', external_id=$3 WHERE id=$1`, g.gid, *c.name, g.ID); err != nil {
			return err
		}
		if err := audit.Log(ctx, tx, 0, "group.save", "group", g.gid, nil, map[string]any{"name": *c.name, "via": "scim"}); err != nil {
			return err
		}
		g.Name = *c.name
		if err := storeGroup(ctx, tx, g, c); err != nil {
			return err
		}
		g, err = getGroup(ctx, tx, g.ID, true)
		return err
	})
	return g, err
}

func (s *Service) updateGroup(ctx context.Context, id string, members bool, list []groupChange) (group, error) {
	var g group
	err := s.change(ctx, func(tx pgx.Tx) error {
		var err error
		if g, err = getGroup(ctx, tx, id, false); err != nil {
			return err
		}
		for _, c := range list {
			if err := storeGroup(ctx, tx, g, c); err != nil {
				return err
			}
			if g, err = getGroup(ctx, tx, id, false); err != nil {
				return err
			}
		}
		g, err = getGroup(ctx, tx, id, members)
		return err
	})
	return g, err
}

// storeGroup applies one change to a group.
func storeGroup(ctx context.Context, tx pgx.Tx, g group, c groupChange) error {
	changed := false
	if c.name != nil && *c.name != g.Name {
		changed = true
		if _, err := tx.Exec(ctx, `UPDATE groups SET name=$2 WHERE id=$1`, g.gid, *c.name); err != nil {
			if db.IsUniqueViolation(err) {
				return conflict("There is already a group with this name.")
			}
			return err
		}
		if err := audit.Log(ctx, tx, 0, "group.save", "group", g.gid, map[string]any{"name": g.Name}, map[string]any{"name": *c.name, "via": "scim"}); err != nil {
			return err
		}
	}
	if c.external != nil && *c.external != g.ExternalID {
		changed = true
		if _, err := tx.Exec(ctx, `UPDATE scim_groups SET external_id=$2 WHERE group_id=$1`, g.gid, *c.external); err != nil {
			return err
		}
	}
	want := c.add
	if c.members != nil {
		want = *c.members
	}
	uids, err := accounts(ctx, tx, want)
	if err != nil {
		return err
	}
	ids := func(sql string, args ...any) ([]int64, error) {
		return db.List(ctx, tx, pgx.RowTo[int64], sql, args...)
	}
	removed := []int64{}
	switch {
	case c.members != nil:
		removed, err = ids(`DELETE FROM user_groups WHERE group_id=$1 AND NOT (user_id = ANY($2)) RETURNING user_id`, g.gid, uids)
	case len(c.drop) > 0: // whoever is not known is not in the group either
		removed, err = ids(`DELETE FROM user_groups WHERE group_id=$1 AND user_id IN (SELECT user_id FROM scim_users WHERE deleted_at IS NULL AND id::text = ANY($2)) RETURNING user_id`, g.gid, c.drop)
	}
	if err != nil {
		return err
	}
	added, err := ids(`INSERT INTO user_groups (user_id, group_id) SELECT u, $1 FROM unnest($2::bigint[]) u ON CONFLICT DO NOTHING RETURNING user_id`, g.gid, uids)
	if err != nil {
		return err
	}
	if len(added)+len(removed) > 0 {
		changed = true
		if err := audit.Log(ctx, tx, 0, "group.members", "group", g.gid, nil, map[string]any{"added": added, "removed": removed, "via": "scim"}); err != nil {
			return err
		}
	}
	if changed {
		_, err = tx.Exec(ctx, `UPDATE scim_groups SET updated_at=now() WHERE group_id=$1`, g.gid)
	}
	return err
}

// accounts finds the accounts of members; all of them must exist.
func accounts(ctx context.Context, tx pgx.Tx, ids []string) ([]int64, error) {
	if len(ids) == 0 {
		return []int64{}, nil
	}
	out := make([]int64, 0, len(ids))
	rows, err := tx.Query(ctx, `SELECT w.id, x.user_id FROM (SELECT DISTINCT unnest($1::text[]) AS id) w LEFT JOIN scim_users x ON x.id::text=w.id AND x.deleted_at IS NULL`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var uid *int64
		if err := rows.Scan(&id, &uid); err != nil {
			return nil, err
		}
		if uid == nil {
			return nil, badValue("There is no user with the id " + id + ".")
		}
		out = append(out, *uid)
	}
	return out, rows.Err()
}

// removeGroup is DELETE: the group stays without members, because it may have
// roles that somebody gave it here. It is then an ordinary group.
func (s *Service) removeGroup(ctx context.Context, id string) error {
	return s.change(ctx, func(tx pgx.Tx) error {
		g, err := getGroup(ctx, tx, id, false)
		if err != nil {
			return err
		}
		if err := storeGroup(ctx, tx, g, groupChange{members: &[]string{}}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE scim_groups SET deleted_at=now() WHERE group_id=$1`, g.gid); err != nil {
			return err
		}
		return audit.Log(ctx, tx, 0, "scim.group_delete", "group", g.gid, map[string]any{"name": g.Name}, nil)
	})
}

// patchGroup turns the operations into changes, to be applied in this order.
func patchGroup(ops []operation) ([]groupChange, error) {
	var out []groupChange
	for _, o := range ops {
		var c groupChange
		var err error
		add, remove := o.op == "add", o.op == "remove"
		switch {
		case o.path == nil:
			m, ok := o.value.(map[string]any)
			if !ok {
				return nil, badValue("Without a path the value must be an object.")
			}
			for k, v := range m {
				if attrName(k) == "id" {
					continue // Okta sends it along
				}
				if err := c.set(k, v, add); err != nil {
					return nil, err
				}
			}
		case o.path.attr == "members" && o.path.filter != nil:
			if !remove || o.path.sub != "" {
				return nil, bad("invalidPath", "With a filter, members can only be removed.")
			}
			c.drop, err = o.path.filter.values("members.value")
		case o.path.attr == "members" && o.path.sub != "":
			return nil, bad("invalidPath", "The attributes of members cannot be changed.")
		case o.path.attr == "members" && remove && o.value != nil: // Microsoft Entra ID
			c.drop, err = memberIDs(o.value)
		case o.path.attr == "members" && remove:
			c.members = &[]string{}
		case o.path.attr == "id" || o.path.attr == "meta" || o.path.attr == "schemas":
			return nil, bad("mutability", o.path.attr+" cannot be changed.")
		case o.path.filter != nil || o.path.sub != "":
			return nil, bad("invalidPath", "This path is not supported.")
		case remove:
			err = c.set(o.path.attr, nil, false)
		default:
			err = c.set(o.path.attr, o.value, add)
		}
		if err != nil {
			return nil, err
		}
		// many single members one after the other are one change
		if n := len(out); n > 0 && c.name == nil && c.external == nil && c.members == nil && out[n-1].members == nil {
			if last := &out[n-1]; len(c.drop) == 0 && len(last.drop) == 0 || len(c.add) == 0 && len(last.add) == 0 {
				last.add, last.drop = append(last.add, c.add...), append(last.drop, c.drop...)
				continue
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// values reads a filter that names single elements: value eq "a" or value eq "b".
func (n *node) values(attr string) ([]string, error) {
	if n.op == "or" {
		l, err := n.l.values(attr)
		if err != nil {
			return nil, err
		}
		r, err := n.r.values(attr)
		return append(l, r...), err
	}
	v, ok := n.val.(string)
	if n.op != "eq" || n.attr != attr || !ok || !line(v, 100) {
		return nil, bad("invalidPath", `Members are chosen with members[value eq "id"].`)
	}
	return []string{strings.ToLower(v)}, nil
}
