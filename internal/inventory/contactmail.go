package inventory

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// askAgain: so long a contact is left alone after a question it has not said yes to.
const askAgain = time.Hour

// MailInput is what a person sets for the warnings to a contact.
type MailInput struct {
	Level int    `json:"level"` // from this level on; 0: none
	Lang  string `json:"lang"`
}

// SaveContactMail sets from which level on warnings go to the contact by
// mail. They leave the app and need no account there, so this has its own
// permission, and the address has to agree first (package notice asks).
func (s *Service) SaveContactMail(ctx context.Context, p *auth.Principal, id int64, in MailInput) error {
	if err := need(p, PermContactMail); err != nil {
		return err
	}
	if in.Level < 0 || in.Level > 3 || in.Lang != "de" && in.Lang != "en" {
		return apperr.BadRequest("err.contact_mail")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var was MailTo
		var email string
		var recent bool
		err := tx.QueryRow(ctx, `SELECT email, mail_level, mail_lang, mail_state, mail_since, coalesce(mail_since > now() - $2::interval, false) FROM contacts WHERE id=$1 FOR UPDATE`, id, askAgain).
			Scan(&email, &was.Level, &was.Lang, &was.State, &was.Since, &recent)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		state := was.State
		switch {
		case in.Level == 0:
			state = "off"
		case email == "":
			return apperr.BadRequest("err.contact_no_mail")
		case was.State == "on" || was.State == "ask":
		case was.State == "asked" && recent && (in.Level != was.Level || in.Lang != was.Lang): // the question is on its way, only what it is about changes
		case was.State != "off" && recent:
			return apperr.RateLimited("err.contact_mail_wait")
		default:
			// switched off and on again must not be a way around the wait
			var asked bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contact_links WHERE contact_id=$1 AND ask AND created_at > now() - $2::interval)`, id, askAgain).Scan(&asked); err != nil {
				return err
			}
			if asked {
				return apperr.RateLimited("err.contact_mail_wait")
			}
			state = "ask"
		}
		if _, err := tx.Exec(ctx, `UPDATE contacts SET mail_level=$2, mail_lang=$3, mail_state=$4, mail_since=CASE WHEN mail_state=$4 THEN mail_since ELSE now() END WHERE id=$1`, id, in.Level, in.Lang, state); err != nil {
			return err
		}
		if state != "on" { // what was still to come does not come any more
			if _, err := tx.Exec(ctx, `DELETE FROM contact_notices WHERE contact_id=$1 AND sent_at IS NULL`, id); err != nil {
				return err
			}
		}
		return audit.Log(ctx, tx, p.UserID, "contact.mail", "contact", id, map[string]any{"level": was.Level, "lang": was.Lang, "state": was.State}, map[string]any{"level": in.Level, "lang": in.Lang, "state": state})
	})
}

// newAddress: warnings go to the contact, so nobody without the permission
// turns them to another address, and the new one has to agree as well.
func newAddress(ctx context.Context, tx pgx.Tx, p *auth.Principal, id int64, email string) error {
	if !p.Has(PermContactMail) {
		return apperr.Forbidden("err.contact_mail_address")
	}
	if email == "" {
		return apperr.BadRequest("err.contact_mail_address")
	}
	if _, err := tx.Exec(ctx, `UPDATE contacts SET mail_state='ask', mail_since=now(), mailed_at=NULL WHERE id=$1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM contact_links WHERE contact_id=$1`, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM contact_notices WHERE contact_id=$1`, id)
	return err
}
