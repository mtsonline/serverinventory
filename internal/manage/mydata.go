package manage

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
)

// MyData is everything the app stores about one person (GDPR Art. 15 and
// 20), in a machine-readable form. Secrets (token hashes, passkey keys) are
// left out: they are no personal data in themselves and would only help an
// attacker.
type MyData struct {
	ExportedAt time.Time        `json:"exported_at"`
	Account    map[string]any   `json:"account"`
	Groups     []string         `json:"groups"`
	Roles      []map[string]any `json:"roles"`
	Passkeys   []map[string]any `json:"passkeys"`
	Identities []map[string]any `json:"identities"` // links to logins through OpenID Connect or a proxy
	APIKeys    []map[string]any `json:"api_keys"`
	Devices    []map[string]any `json:"devices"` // devices that get notifications (push service, not the full address)
	Sessions   []map[string]any `json:"sessions"`
	Comments   []map[string]any `json:"comments"` // written or changed by the person
	Activity   []map[string]any `json:"activity"` // own changes from the audit log (newest 10000)
}

func rowsToMaps(rows pgx.Rows, err error) ([]map[string]any, error) {
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToMap)
	if out == nil {
		out = []map[string]any{}
	}
	return out, err
}

// ExportMine collects the data of the caller.
func (s *Service) ExportMine(ctx context.Context, p *auth.Principal) (*MyData, error) {
	if p == nil {
		return nil, apperr.Unauthorized("err.login_needed")
	}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	d := &MyData{ExportedAt: time.Now().UTC()}
	acc, err := rowsToMaps(tx.Query(ctx, `SELECT email, name, username, lang, time_zone, notify_mail, notify_push, created_at, confirmed_at FROM users WHERE id=$1`, p.UserID))
	if err != nil {
		return nil, err
	}
	if len(acc) != 1 {
		return nil, apperr.NotFound("err.not_found")
	}
	d.Account = acc[0]
	rows, err := tx.Query(ctx, `SELECT g.name FROM user_groups u JOIN groups g ON g.id=u.group_id WHERE u.user_id=$1 ORDER BY lower(g.name)`, p.UserID)
	if err != nil {
		return nil, err
	}
	if d.Groups, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return nil, err
	}
	if d.Groups == nil {
		d.Groups = []string{}
	}
	queries := []struct {
		dst *[]map[string]any
		sql string
	}{
		{&d.Roles, `SELECT coalesce(r.builtin, r.name) AS role, g.name AS via_group, r.perms,
			(SELECT name FROM networks WHERE id=m.network_id) AS only_network, (SELECT name FROM host_lists WHERE id=m.list_id) AS only_list,
			(SELECT name FROM hosts WHERE id=m.host_id)::text AS only_host
			FROM role_members m JOIN roles r ON r.id=m.role_id LEFT JOIN groups g ON g.id=m.group_id
			WHERE m.user_id=$1 OR m.group_id IN (SELECT group_id FROM user_groups WHERE user_id=$1) ORDER BY m.id`},
		{&d.Passkeys, `SELECT name, created_at, last_used FROM passkeys WHERE user_id=$1 ORDER BY created_at`},
		{&d.Identities, `SELECT provider, subject, created_at, last_login FROM user_identities WHERE user_id=$1 ORDER BY created_at`},
		{&d.APIKeys, `SELECT name, created_at, last_used FROM api_keys WHERE user_id=$1 ORDER BY created_at`},
		{&d.Devices, `SELECT substring(endpoint from '^https://[^/]+') AS push_service, created_at, last_ok, urgency FROM push_subscriptions WHERE user_id=$1 ORDER BY created_at`},
		{&d.Sessions, `SELECT created_at, expires_at, oidc_issuer AS oidc_provider FROM sessions WHERE user_id=$1 AND expires_at > now() ORDER BY created_at`},
		{&d.Comments, `SELECT coalesce(h.name::text, l.name, n.name) AS object, c.field, c.body, c.created_at, c.edited_at
			FROM comments c LEFT JOIN hosts h ON h.id=c.host_id LEFT JOIN host_lists l ON l.id=c.list_id LEFT JOIN networks n ON n.id=c.network_id
			WHERE c.author_id=$1 OR c.edited_by=$1 ORDER BY c.id`},
		{&d.Activity, `SELECT at, action, entity FROM audit_log WHERE actor_id=$1 ORDER BY at DESC, id DESC LIMIT 10000`},
	}
	for _, q := range queries {
		if *q.dst, err = rowsToMaps(tx.Query(ctx, q.sql, p.UserID)); err != nil {
			return nil, err
		}
	}
	if err := audit.Log(ctx, s.Pool, p.UserID, "user.export", "user", p.UserID, nil, nil); err != nil {
		return nil, err
	}
	return d, nil
}
