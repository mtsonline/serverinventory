package notice

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/mail"
	"github.com/mtsonline/serverinventory/internal/mailtpl"
	"github.com/mtsonline/serverinventory/internal/warn"
	"github.com/mtsonline/serverinventory/internal/words"
)

// Contacts are the people and units responsible for servers. They need no
// account: an admin turns the mails on, the address agrees, and every mail
// has a link to stop them.

const (
	// askFor: so long the address can agree.
	askFor = 14 * 24 * time.Hour
	// stopFor: so long the link in a mail stops them.
	stopFor = 400 * 24 * time.Hour
)

// told are the contacts that get mails about warnings.
const told = `c.mail_state='on' AND h.deleted_at IS NULL AND w.level > 0 AND ` + inventory.ContactResponsible

// tellContacts hands the events to the contacts that are responsible. Whoever
// has an account that may see the warning hears of it there, as the person chose.
func tellContacts(ctx context.Context, tx pgx.Tx, people []*auth.Principal, ids []int64) error {
	rows, err := tx.Query(ctx, `SELECT id, lower(email) FROM contacts WHERE mail_state='on' ORDER BY id`)
	if err != nil {
		return err
	}
	type contact struct {
		ID    int64
		Email string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[contact])
	if err != nil {
		return err
	}
	for _, c := range list {
		args, not := pgx.NamedArgs{}, ""
		for _, p := range people {
			if strings.EqualFold(p.Email, c.Email) && p.HasSomewhere(warn.PermView) {
				args, not = mine(p, nil), ` AND NOT (`+warn.Seeable(p)+`)`
			}
		}
		args["events"], args["contact"] = ids, c.ID
		// first what is new, then what is over, for those who heard of it
		for _, which := range []string{`e.kind <> 'resolved'`,
			`e.kind = 'resolved' AND EXISTS (SELECT 1 FROM contact_notices o JOIN warning_events oe ON oe.id=o.event_id WHERE o.contact_id=c.id AND oe.warning_id=w.id)`} {
			if _, err := tx.Exec(ctx, `INSERT INTO contact_notices (contact_id, event_id, level) SELECT c.id, e.id, x.level`+events+`JOIN contacts c ON c.id=@contact`+highest+`
				WHERE `+news+` AND x.level >= c.mail_level AND `+told+` AND `+which+not+` ORDER BY e.id ON CONFLICT DO NOTHING`, args); err != nil {
				return err
			}
		}
	}
	return nil
}

// recipient is a contact as the mails need it.
type recipient struct {
	ID          int64
	Name, Email string
	Lang        string
	Level       int
	Mailed      *time.Time
	Now         time.Time
}

func (c *recipient) speaker() speaker { return speaker{words.For(c.Lang, "")} }

// sendContacts asks those that are still to be asked, and sends what is due.
func (s *Service) sendContacts(ctx context.Context) (sent bool, err error) {
	rows, err := s.Pool.Query(ctx, `SELECT id FROM contacts WHERE mail_state='ask' UNION SELECT contact_id FROM contact_notices WHERE sent_at IS NULL`)
	if err != nil {
		return false, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
			var c recipient
			var state string
			err := tx.QueryRow(ctx, `SELECT id, name, email, mail_lang, mail_level, mailed_at, now(), mail_state FROM contacts WHERE id=$1 FOR UPDATE SKIP LOCKED`, id).
				Scan(&c.ID, &c.Name, &c.Email, &c.Lang, &c.Level, &c.Mailed, &c.Now, &state)
			if errors.Is(err, pgx.ErrNoRows) { // another process is at it
				return nil
			} else if err != nil {
				return err
			}
			var ok bool
			switch state {
			case "ask":
				ok, err = true, s.ask(ctx, tx, &c)
			case "on":
				ok, err = s.toContact(ctx, tx, &c)
			default:
				_, err = tx.Exec(ctx, `DELETE FROM contact_notices WHERE contact_id=$1 AND sent_at IS NULL`, id)
			}
			sent = sent || ok
			return err
		})
		if err != nil {
			slog.Error("notices", "contact", id, "err", err) // the others still get theirs
		}
	}
	return sent, nil
}

// contactLink makes a link for one mail; only its hash is stored.
func (s *Service) contactLink(ctx context.Context, tx pgx.Tx, c *recipient, ask bool, valid time.Duration) (string, error) {
	token, hash := auth.NewToken("")
	_, err := tx.Exec(ctx, `INSERT INTO contact_links (token_hash, contact_id, ask, expires_at) VALUES ($1,$2,$3,$4)`, hash, c.ID, ask, c.Now.Add(valid))
	return s.BaseURL + "/#/contact-mail/" + token, err
}

func (s *Service) mailContact(ctx context.Context, tx pgx.Tx, c *recipient, key string, vars map[string]string) error {
	vars["contact"] = words.Clean(c.Name)
	subject, body, err := mailtpl.Render(ctx, tx, key, c.Lang, c.Email, vars)
	if err != nil {
		return err
	}
	return mail.Enqueue(ctx, tx, c.Email, subject, body)
}

func (s *Service) ask(ctx context.Context, tx pgx.Tx, c *recipient) error {
	// a question asked before is no longer answered
	if _, err := tx.Exec(ctx, `UPDATE contact_links SET expires_at=now() WHERE contact_id=$1 AND ask AND expires_at > now()`, c.ID); err != nil {
		return err
	}
	link, err := s.contactLink(ctx, tx, c, true, askFor)
	if err != nil {
		return err
	}
	if err := s.mailContact(ctx, tx, c, "duty_ask", map[string]string{"link": link, "level": c.speaker().T("warn.level_" + levels[c.Level]), "expires": mailtpl.FmtTime(c.Now.Add(askFor), c.Lang, "")}); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE contacts SET mail_state='asked', mail_since=now() WHERE id=$1`, c.ID)
	return err
}

func (s *Service) toContact(ctx context.Context, tx pgx.Tx, c *recipient) (bool, error) {
	const pending = ` FROM contact_notices n JOIN warning_events e ON e.id=n.event_id JOIN warnings w ON w.id=e.warning_id JOIN hosts h ON h.id=w.host_id JOIN contacts c ON c.id=n.contact_id WHERE n.contact_id=@contact AND n.sent_at IS NULL`
	var level int
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(level), 0) FROM contact_notices WHERE contact_id=$1 AND sent_at IS NULL`, c.ID).Scan(&level); err != nil {
		return false, err
	}
	if !due(c.Now, level, c.Mailed) {
		return false, nil
	}
	a := pgx.NamedArgs{"contact": c.ID, "limit": listed}
	var b batch
	rows, err := tx.Query(ctx, `SELECT n.id FROM contact_notices n WHERE n.contact_id=@contact AND n.sent_at IS NULL ORDER BY n.id FOR UPDATE`, a)
	if err != nil {
		return false, err
	}
	if b.ids, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
		return false, err
	}
	// only what the contact is still responsible for
	if err := tx.QueryRow(ctx, `SELECT count(*), coalesce(max(n.level), 0), count(*) FILTER (WHERE e.kind <> 'resolved')`+pending+` AND `+told, a).Scan(&b.total, &b.level, &b.open); err != nil {
		return false, err
	}
	if b.total > 0 {
		rows, err := tx.Query(ctx, `SELECT n.id, e.kind, n.level, n.at, NULL::timestamptz, NULL::timestamptz, jsonb_build_object('host_id', h.id, 'host_name', h.name::text, 'rule', w.rule, 'subject', w.subject, 'value', w.value, 'detail', w.detail, 'resolved_at', w.resolved_at)`+
			pending+` AND `+told+` ORDER BY e.kind = 'resolved', n.level DESC, n.id LIMIT @limit`, a)
		if err != nil {
			return false, err
		}
		if b.list, err = pgx.CollectRows(rows, scan); err != nil {
			return false, err
		}
		link, err := s.contactLink(ctx, tx, c, false, stopFor)
		if err != nil {
			return false, err
		}
		if err := s.mailContact(ctx, tx, c, "duty", map[string]string{"title": title(c.Lang, &b), "list": c.speaker().lines(&b), "link": link}); err != nil {
			return false, err
		}
		if _, err := tx.Exec(ctx, `UPDATE contacts SET mailed_at=now() WHERE id=$1`, c.ID); err != nil {
			return false, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE contact_notices SET sent_at=now() WHERE id = ANY($1)`, b.ids)
	return b.total > 0, err
}

// ContactMail is what the page behind the link in a mail shows.
type ContactMail struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Level int    `json:"level"`
	Lang  string `json:"lang"`
	State string `json:"state"` // ask (the link can say yes or no), on, off
}

func contactOf(ctx context.Context, q db.Querier, token, lock string) (id int64, o ContactMail, err error) {
	var ask bool
	err = q.QueryRow(ctx, `SELECT c.id, c.name, c.email, c.mail_level, c.mail_lang, c.mail_state, l.ask FROM contact_links l JOIN contacts c ON c.id=l.contact_id WHERE l.token_hash=$1 AND l.expires_at > now()`+lock, auth.Hash(token)).
		Scan(&id, &o.Name, &o.Email, &o.Level, &o.Lang, &o.State, &ask)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, o, apperr.BadRequest("err.contact_link")
	}
	switch {
	case o.State == "asked" && ask:
		o.State = "ask"
	case o.State != "on":
		o.State = "off"
	}
	return id, o, err
}

// ContactMail shows whoever has the link what it is about.
func (s *Service) ContactMail(ctx context.Context, token string) (*ContactMail, error) {
	_, o, err := contactOf(ctx, s.Pool, token, "")
	return &o, err
}

// AnswerContactMail says yes to the mails, or no, also later. Only a click
// on the page does it, not opening the link: programs that check mails open links, too.
func (s *Service) AnswerContactMail(ctx context.Context, token string, yes bool) (*ContactMail, error) {
	var out ContactMail
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		id, o, err := contactOf(ctx, tx, token, ` FOR UPDATE OF c`)
		if err != nil {
			return err
		}
		state := map[bool]string{true: "on", false: "stopped"}[yes]
		switch {
		case yes && o.State == "on" || !yes && o.State == "off": // already so
			out = o
			return nil
		case yes && o.State != "ask":
			return apperr.BadRequest("err.contact_link")
		}
		if _, err := tx.Exec(ctx, `UPDATE contacts SET mail_state=$2, mail_since=now() WHERE id=$1`, id, state); err != nil {
			return err
		}
		if !yes {
			if _, err := tx.Exec(ctx, `DELETE FROM contact_notices WHERE contact_id=$1 AND sent_at IS NULL`, id); err != nil {
				return err
			}
		}
		if err := audit.Log(ctx, tx, 0, map[bool]string{true: "contact.agree", false: "contact.stop"}[yes], "contact", id, nil, nil); err != nil {
			return err
		}
		_, out, err = contactOf(ctx, tx, token, "")
		return err
	})
	return &out, err
}
