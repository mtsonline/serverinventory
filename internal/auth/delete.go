package auth

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/db"
)

// DeleteSelf deletes the own account (GDPR Art. 17): the account keeps no
// name, no e-mail address and no way to log in. The change log keeps its
// entries under the anonymous account until the retention period ends.
// The last administrator cannot leave. confirm must be the own e-mail.
func (s *Service) DeleteSelf(ctx context.Context, p *Principal, confirm string) error {
	if p == nil {
		return apperr.Unauthorized("err.login_needed")
	}
	if email, err := NormEmail(confirm); err != nil || email != p.Email {
		return apperr.BadRequest("err.delete_confirm")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		steps := []string{
			// the order of a login: first what it uses up, then the account (LockAccount), then the rest
			`DELETE FROM passkeys WHERE user_id=$1`,
			`DELETE FROM login_links WHERE email=(SELECT email FROM users WHERE id=$1)`,
			lockAccount,
			`DELETE FROM sessions WHERE user_id=$1`,
			`DELETE FROM user_identities WHERE user_id=$1`, // links to OIDC / proxy logins
			`DELETE FROM scim_users WHERE user_id=$1`,      // what the identity provider sent
			`DELETE FROM api_keys WHERE user_id=$1`,
			`DELETE FROM push_subscriptions WHERE user_id=$1`,
			`DELETE FROM push_outbox WHERE user_id=$1`,
			`DELETE FROM notices WHERE user_id=$1`,
			`DELETE FROM notice_levels WHERE user_id=$1`,
			`DELETE FROM notice_people WHERE user_id=$1`,
			`DELETE FROM webauthn_challenges WHERE user_id=$1`,
			`DELETE FROM user_groups WHERE user_id=$1`,
			`DELETE FROM role_members WHERE user_id=$1`,
			`DELETE FROM mail_outbox WHERE to_addr=(SELECT email FROM users WHERE id=$1) AND sent_at IS NULL`,
		}
		for _, q := range steps {
			if _, err := tx.Exec(ctx, q, p.UserID); err != nil {
				return err
			}
		}
		anon := fmt.Sprintf("deleted-%d@deleted.invalid", p.UserID)
		if _, err := tx.Exec(ctx, `UPDATE mail_outbox SET to_addr=$2 WHERE to_addr=(SELECT email FROM users WHERE id=$1)`, p.UserID, anon); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET kind='deleted', name='', username=NULL, email=$2, disabled_at=now(), time_zone='',
			webauthn_id=decode(replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', ''), 'hex') WHERE id=$1`,
			p.UserID, anon); err != nil {
			return err
		}
		if !hasAdmin(ctx, tx) {
			return apperr.Conflict("err.last_admin")
		}
		return audit.Log(ctx, tx, p.UserID, "user.delete_self", "user", p.UserID, nil, nil)
	})
}
