package inventory

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Comment is a note of a person on an object or one of its fields. Nothing
// but a person changes or removes it.
type Comment struct {
	ID       int64      `json:"id"`
	Field    string     `json:"field"` // '' = the whole object
	Body     string     `json:"body"`
	Author   string     `json:"author"` // '' = the account is deleted
	Created  time.Time  `json:"created_at"`
	EditedBy string     `json:"edited_by"`
	Edited   *time.Time `json:"edited_at"`
	Versions int        `json:"versions"` // earlier versions
	CanEdit  bool       `json:"can_edit"`
}

// Version is an earlier version of a comment.
type Version struct {
	Body    string    `json:"body"`
	Author  string    `json:"author"`
	Written time.Time `json:"written_at"`
}

// fieldKey: what a comment can stand at, e.g. "address", "system.serial" or later "website:example.com".
var fieldKey = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)?(:[^\x00-\x1f]{1,80})?$`)

// whoIs is the name of an account in a query, ” after it is deleted.
func whoIs(col string) string {
	return `coalesce((SELECT CASE WHEN u.name <> '' THEN u.name ELSE u.email END FROM users u WHERE u.id=` + col + ` AND u.kind='user'), '')`
}

// Comments lists the comments of an object, oldest first.
func (s *Service) Comments(ctx context.Context, p *auth.Principal, kind string, id int64) ([]Comment, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	k := Kinds[kind]
	if err := k.may(ctx, s.Pool, p, id, PermView); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT c.id, c.field, c.body, `+whoIs("c.author_id")+`, c.created_at, `+whoIs("c.edited_by")+`, c.edited_at,
		(SELECT count(*) FROM comment_versions v WHERE v.comment_id=c.id), (c.author_id=@uid AND `+k.with(p, PermComment)+` OR `+k.with(p, PermEdit)+`) IS TRUE
		FROM comments c JOIN `+k.table+` `+k.alias+` ON `+k.alias+`.id=c.`+k.column+` WHERE c.`+k.column+`=@id ORDER BY c.id`, args(p, pgx.NamedArgs{"id": id}))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Comment])
	if out == nil {
		out = []Comment{}
	}
	return out, err
}

// AddComment writes a comment.
func (s *Service) AddComment(ctx context.Context, p *auth.Principal, kind string, id int64, field, body string) (int64, error) {
	if err := needSomewhere(p, PermComment); err != nil {
		return 0, err
	}
	body, err := text(body, 10000, false, "err.comment")
	if err != nil {
		return 0, err
	}
	if field != "" && !fieldKey.MatchString(field) {
		return 0, apperr.BadRequest("err.comment_field")
	}
	k := Kinds[kind]
	var cid int64
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := k.may(ctx, tx, p, id, PermComment); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO comments (`+k.column+`, field, body, author_id) VALUES ($1,$2,$3,$4) RETURNING id`, id, field, body, p.UserID).Scan(&cid); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "comment.add", k.entity, id, nil, map[string]any{"comment": cid, "field": field, "body": body})
	})
	return cid, err
}

type stored struct {
	kind   Kind
	object int64
	field  string
	body   string
	author *int64
	at     time.Time
}

// comment loads a comment for a change: the author needs the permission to
// comment, everybody else the one to edit the object.
func (s *Service) comment(ctx context.Context, tx pgx.Tx, p *auth.Principal, id int64) (*stored, error) {
	var ids [6]*int64
	c := &stored{}
	err := tx.QueryRow(ctx, `SELECT host_id, list_id, network_id, site_id, app_id, container_id, field, body, coalesce(edited_by, author_id), coalesce(edited_at, created_at) FROM comments WHERE id=$1 FOR UPDATE`, id).
		Scan(&ids[0], &ids[1], &ids[2], &ids[3], &ids[4], &ids[5], &c.field, &c.body, &c.author, &c.at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	if err != nil {
		return nil, err
	}
	for i, kind := range []string{"hosts", "lists", "networks", "sites", "apps", "containers"} {
		if ids[i] != nil {
			c.kind, c.object = Kinds[kind], *ids[i]
		}
	}
	var mine bool
	if err := tx.QueryRow(ctx, `SELECT coalesce(author_id=$2, false) FROM comments WHERE id=$1`, id, p.UserID).Scan(&mine); err != nil {
		return nil, err
	}
	err = c.kind.may(ctx, tx, p, c.object, PermEdit)
	if mine && err != nil && apperr.As(err).Code == "forbidden" {
		err = c.kind.may(ctx, tx, p, c.object, PermComment)
	}
	return c, err
}

// EditComment changes the text; the version before stays readable.
func (s *Service) EditComment(ctx context.Context, p *auth.Principal, id int64, body string) error {
	if p == nil {
		return apperr.Unauthorized("err.login_needed")
	}
	body, err := text(body, 10000, false, "err.comment")
	if err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		c, err := s.comment(ctx, tx, p, id)
		if err != nil {
			return err
		}
		if c.body == body {
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO comment_versions (comment_id, body, author_id, written_at) VALUES ($1,$2,$3,$4)`, id, c.body, c.author, c.at); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE comments SET body=$2, edited_by=$3, edited_at=now() WHERE id=$1`, id, body, p.UserID); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "comment.edit", c.kind.entity, c.object, map[string]any{"comment": id, "field": c.field, "body": c.body}, map[string]any{"body": body})
	})
}

// DeleteComment removes a comment with its earlier versions (the change log keeps the text).
func (s *Service) DeleteComment(ctx context.Context, p *auth.Principal, id int64) error {
	if p == nil {
		return apperr.Unauthorized("err.login_needed")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		c, err := s.comment(ctx, tx, p, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM comments WHERE id=$1`, id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "comment.delete", c.kind.entity, c.object, map[string]any{"comment": id, "field": c.field, "body": c.body}, nil)
	})
}

// CommentVersions lists the earlier versions of a comment, newest first.
func (s *Service) CommentVersions(ctx context.Context, p *auth.Principal, id int64) ([]Version, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	var kind string
	var object int64
	err := s.Pool.QueryRow(ctx, `SELECT CASE WHEN host_id IS NOT NULL THEN 'hosts' WHEN list_id IS NOT NULL THEN 'lists' WHEN network_id IS NOT NULL THEN 'networks' WHEN site_id IS NOT NULL THEN 'sites' WHEN app_id IS NOT NULL THEN 'apps' ELSE 'containers' END, coalesce(host_id, list_id, network_id, site_id, app_id, container_id) FROM comments WHERE id=$1`, id).Scan(&kind, &object)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	if err != nil {
		return nil, err
	}
	if err := Kinds[kind].may(ctx, s.Pool, p, object, PermView); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT v.body, `+whoIs("v.author_id")+`, v.written_at FROM comment_versions v WHERE v.comment_id=$1 ORDER BY v.id DESC`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Version])
	if out == nil {
		out = []Version{}
	}
	return out, err
}
