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
	ExportedAt     time.Time        `json:"exported_at"`
	Account        map[string]any   `json:"account"`
	Groups         []string         `json:"groups"`
	Roles          []map[string]any `json:"roles"`
	Passkeys       []map[string]any `json:"passkeys"`
	Identities     []map[string]any `json:"identities"` // links to logins through OpenID Connect or a proxy
	SCIM           []map[string]any `json:"scim"`       // what an identity provider sent through SCIM
	APIKeys        []map[string]any `json:"api_keys"`
	Devices        []map[string]any `json:"devices"` // devices that get notifications (push service, not the full address)
	Sessions       []map[string]any `json:"sessions"`
	NoticeSettings []map[string]any `json:"notice_settings"` // how warnings reach the person, per level
	NoticeTimes    []map[string]any `json:"notice_times"`
	Views          []map[string]any `json:"views"`    // saved views
	Layout         []map[string]any `json:"layout"`   // own start page and menu, and what admins preset for the person
	Reports        []map[string]any `json:"reports"`  // by mail
	Notices        []map[string]any `json:"notices"`  // newest 10000
	Comments       []map[string]any `json:"comments"` // written or changed by the person
	Contacts       []map[string]any `json:"contacts"` // entries as responsible with the person's mail address
	Activity       []map[string]any `json:"activity"` // own changes from the audit log (newest 10000)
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
	acc, err := rowsToMaps(tx.Query(ctx, `SELECT email, name, username, lang, time_zone, created_at, confirmed_at FROM users WHERE id=$1`, p.UserID))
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
		{&d.SCIM, `SELECT id::text, external_id, user_name, display_name, formatted, given_name, family_name, created_at, updated_at, deleted_at AS removed_at FROM scim_users WHERE user_id=$1`},
		{&d.APIKeys, `SELECT name, created_at, last_used FROM api_keys WHERE user_id=$1 ORDER BY created_at`},
		{&d.Devices, `SELECT substring(endpoint from '^https://[^/]+') AS push_service, created_at, last_ok, urgency FROM push_subscriptions WHERE user_id=$1 ORDER BY created_at`},
		{&d.Sessions, `SELECT created_at, expires_at, oidc_issuer AS oidc_provider FROM sessions WHERE user_id=$1 AND expires_at > now() ORDER BY created_at`},
		{&d.Comments, `SELECT coalesce(h.name::text, l.name, n.name, s.name, a.name, k.name) AS object, c.field, c.body, c.created_at, c.edited_at
			FROM comments c LEFT JOIN hosts h ON h.id=c.host_id LEFT JOIN host_lists l ON l.id=c.list_id LEFT JOIN networks n ON n.id=c.network_id
			LEFT JOIN sites s ON s.id=c.site_id LEFT JOIN apps a ON a.id=c.app_id LEFT JOIN containers k ON k.id=c.container_id
			WHERE c.author_id=$1 OR c.edited_by=$1 ORDER BY c.id`},
		{&d.Contacts, `SELECT c.kind, c.name, c.email, c.phone, c.note, c.created_at, c.updated_at, c.mail_level, c.mail_state, c.mail_since, c.mailed_at,
			(SELECT coalesce(jsonb_agg(jsonb_build_object('duty', d.duty, 'object', coalesce(h.name::text, l.name, n.name, s.name, a.name, k.name)) ORDER BY d.id), '[]') FROM duties d
				LEFT JOIN hosts h ON h.id=d.host_id LEFT JOIN host_lists l ON l.id=d.list_id LEFT JOIN networks n ON n.id=d.network_id
				LEFT JOIN sites s ON s.id=d.site_id LEFT JOIN apps a ON a.id=d.app_id LEFT JOIN containers k ON k.id=d.container_id WHERE d.contact_id=c.id) AS responsible_for
			FROM contacts c JOIN users u ON lower(u.email)=lower(c.email) WHERE u.id=$1 AND c.email <> '' ORDER BY c.id`},
		{&d.NoticeSettings, `SELECT l.level, l.app, l.push, l.mail FROM notice_levels l WHERE l.user_id=$1 ORDER BY l.level`},
		{&d.NoticeTimes, `SELECT only_mine, digest_hour, pushed_at, mailed_at FROM notice_people WHERE user_id=$1`},
		{&d.Views, `SELECT name, kind, query, shared, created_at, updated_at FROM views WHERE owner_id=$1 ORDER BY id`},
		{&d.Layout, `SELECT 'own' AS made_by, settings, updated_at FROM layouts WHERE user_id=$1 UNION ALL SELECT 'admin', settings, updated_at FROM presets WHERE user_id=$1`},
		{&d.Reports, `SELECT r.view, r.rhythm, r.day, r.hour, r.skip_empty, r.paused, r.sent_at, r.state, r.total, r.created_at FROM reports r WHERE r.user_id=$1 ORDER BY r.id`},
		{&d.Notices, `SELECT n.at, n.level, coalesce(e.kind, n.topic) AS kind, w.rule, n.read_at, n.done_at FROM notices n LEFT JOIN warning_events e ON e.id=n.event_id
			LEFT JOIN warnings w ON w.id=e.warning_id WHERE n.user_id=$1 ORDER BY n.id DESC LIMIT 10000`},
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
