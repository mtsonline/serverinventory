// Package manage holds the general settings of the app that do not belong
// to logging in: retention periods, texts of the mails, and the data a
// person can export about themselves.
package manage

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Service reads and changes the settings.
type Service struct{ Pool *pgxpool.Pool }

// Retention are the retention periods in days.
type Retention struct {
	AuditDays   int `json:"audit_days"`   // change log
	MailDays    int `json:"mail_days"`    // recipient and subject of sent mails
	TrashDays   int `json:"trash_days"`   // deleted hosts stay in the trash
	ContactDays int `json:"contact_days"` // contacts that are responsible for nothing any more; 0: never deleted
}

func adminOnly(p *auth.Principal) error {
	if p == nil {
		return apperr.Unauthorized("err.login_needed")
	}
	if !p.Admin() {
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

func getRetention(ctx context.Context, q db.Querier) (Retention, error) {
	var r Retention
	err := q.QueryRow(ctx, `SELECT audit_days, mail_days, trash_days, contact_days FROM settings`).Scan(&r.AuditDays, &r.MailDays, &r.TrashDays, &r.ContactDays)
	return r, err
}

// Retention returns the retention periods (admin).
func (s *Service) Retention(ctx context.Context, p *auth.Principal) (Retention, error) {
	if err := adminOnly(p); err != nil {
		return Retention{}, err
	}
	return getRetention(ctx, s.Pool)
}

// SaveRetention changes the retention periods (admin).
func (s *Service) SaveRetention(ctx context.Context, p *auth.Principal, in Retention) error {
	if err := adminOnly(p); err != nil {
		return err
	}
	if in.MailDays < 1 || in.MailDays > 3650 || in.AuditDays < 30 || in.AuditDays > 3650 || in.TrashDays < 1 || in.TrashDays > 3650 || in.ContactDays < 0 || in.ContactDays > 3650 {
		return apperr.BadRequest("err.retention_range")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before Retention
		if err := tx.QueryRow(ctx, `SELECT audit_days, mail_days, trash_days, contact_days FROM settings FOR UPDATE`).Scan(&before.AuditDays, &before.MailDays, &before.TrashDays, &before.ContactDays); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE settings SET audit_days=$1, mail_days=$2, trash_days=$3, contact_days=$4`, in.AuditDays, in.MailDays, in.TrashDays, in.ContactDays); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "retention.save", "settings", 0, before, in)
	})
}

// Purge deletes for good what is older than the retention periods: the
// change log, recipient and subject of sent (or given up) mails, and
// deleted accounts the change log no longer mentions.
func (s *Service) Purge(ctx context.Context) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			DELETE FROM audit_log WHERE at < now() - make_interval(days => (SELECT audit_days FROM settings));
			DELETE FROM mail_outbox WHERE coalesce(sent_at, CASE WHEN body = '' THEN created_at END) < now() - make_interval(days => (SELECT mail_days FROM settings));
			DELETE FROM users u WHERE u.kind='deleted' AND NOT EXISTS (SELECT 1 FROM audit_log a WHERE a.actor_id=u.id)
				AND NOT EXISTS (SELECT 1 FROM audit_log a WHERE a.entity='user' AND a.entity_id=u.id)`)
		return err
	})
}
