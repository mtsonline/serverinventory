package notice

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/mail"
	"github.com/mtsonline/serverinventory/internal/mailtpl"
	"github.com/mtsonline/serverinventory/internal/push"
	"github.com/mtsonline/serverinventory/internal/warn"
)

const (
	// together: what happens within this time is told in one go.
	together = 15 * time.Second
	// pause between two mails or two notifications to one person; shorter when something is critical.
	pause         = 10 * time.Minute
	pauseCritical = time.Minute
	// listed: more lines than this a mail does not have, the app has them all.
	listed = 50
	// silentFor: a collector that says nothing for so long stands still (it reports every few seconds).
	silentFor = 10 * time.Minute
)

// people loads everybody who can log in.
func (s *Service) people(ctx context.Context) ([]*auth.Principal, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id FROM users WHERE kind='user' AND disabled_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	out := make([]*auth.Principal, 0, len(ids))
	for _, id := range ids {
		p, err := s.Auth.Load(ctx, id)
		if err != nil { // disabled just now, or the database is gone: then the next round tries again
			if ctx.Err() != nil {
				return nil, err
			}
			slog.Warn("notices: person skipped", "id", id, "err", err)
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// channels as arrays for a query, by level.
func (s *Settings) channels(a pgx.NamedArgs) pgx.NamedArgs {
	var app, onDevices []bool
	var mails []string
	for n := warn.Soft; n <= warn.Critical; n++ {
		c := *s.level(n)
		// without a device a notification cannot arrive: then it comes by mail
		if c.Push && s.Devices == 0 {
			c.Push = false
			if c.Mail == mailOff {
				c.Mail = mailNow
			}
		}
		app, onDevices, mails = append(app, c.App), append(onDevices, c.Push), append(mails, c.Mail)
	}
	a["app"], a["push"], a["mail"] = app, onDevices, mails
	return a
}

const chosen = ` JOIN unnest(@app::bool[], @push::bool[], @mail::text[]) WITH ORDINALITY c(app, push, mail, level) ON c.level=x.level AND (c.app OR c.push OR c.mail <> 'off')`

const events = ` FROM warning_events e JOIN warnings w ON w.id=e.warning_id JOIN hosts h ON h.id=w.host_id `

// news are the events worth a message, and highest is the level that decides
// who hears of them: at the end of a warning the highest it had, after
// waiting for the end of a maintenance the one it has now.
const (
	news    = `e.id = ANY(@events) AND e.kind IN ('raised', 'higher', 'more', 'unmuted', 'resolved') AND NOT e.silent`
	highest = ` CROSS JOIN LATERAL (SELECT CASE WHEN e.kind='resolved' THEN (SELECT max(o.level) FROM warning_events o WHERE o.warning_id=w.id) WHEN e.held THEN least(e.level, w.level) ELSE e.level END AS level) x`
)

// Tell turns what happened to warnings into notices for everybody who may
// see the warning, and for contacts that get mails. A lower level is no
// news; the end of a warning is, for those who were told about its highest
// level. While a maintenance is on, all of this waits.
func (s *Service) Tell(ctx context.Context) error {
	windows, err := warn.Running(ctx, s.Pool)
	if err != nil {
		return err
	}
	if len(windows) > 0 {
		if _, err := s.Pool.Exec(ctx, `UPDATE warning_events SET held=true WHERE id IN (SELECT e.id`+events+`WHERE e.told_at IS NULL AND NOT e.held AND `+warn.Held+`)`, pgx.NamedArgs{"windows": windows}); err != nil {
			return err
		}
	}
	var due bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1`+events+`WHERE e.told_at IS NULL AND e.at < now() - @together::interval AND NOT `+warn.Held+`)`, pgx.NamedArgs{"together": together, "windows": windows}).Scan(&due); err != nil || !due {
		return err
	}
	people, err := s.people(ctx)
	if err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT e.id`+events+`WHERE e.told_at IS NULL AND NOT `+warn.Held+` ORDER BY e.id LIMIT 5000 FOR UPDATE OF e SKIP LOCKED`, pgx.NamedArgs{"windows": windows})
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil || len(ids) == 0 {
			return err
		}
		if err := afterMaintenance(ctx, tx, ids); err != nil {
			return err
		}
		for _, p := range people {
			if !p.HasSomewhere(warn.PermView) {
				continue
			}
			set, err := loadSettings(ctx, tx, p.UserID)
			if err != nil {
				return err
			}
			own := ""
			if set.OnlyMine {
				own = ` AND ` + inventory.Responsible
			}
			if _, err := tx.Exec(ctx, `INSERT INTO notices (user_id, event_id, level, app, push, mail)
				SELECT @person, e.id, x.level, c.app, c.push, c.mail`+events+highest+chosen+`
				WHERE `+news+` AND `+warn.Seeable(p)+own+`
				ORDER BY e.id ON CONFLICT DO NOTHING`, mine(p, set.channels(pgx.NamedArgs{"events": ids}))); err != nil {
				return err
			}
		}
		if err := tellContacts(ctx, tx, people, ids); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE warning_events SET told_at=now() WHERE id = ANY($1)`, ids)
		return err
	})
}

// afterMaintenance silences what is no news any more once a maintenance is
// over: warnings that came and went meanwhile, and all steps but the last of
// those that are still open.
func afterMaintenance(ctx context.Context, tx pgx.Tx, ids []int64) error {
	_, err := tx.Exec(ctx, `WITH held AS (
			SELECT e.warning_id, max(e.id) FILTER (WHERE e.kind IN ('raised', 'higher')) AS step, max(e.id) FILTER (WHERE e.kind='more') AS more
			FROM warning_events e WHERE e.id = ANY($1) AND e.held AND NOT e.silent GROUP BY e.warning_id),
		told AS (
			SELECT o.warning_id, max(o.level) AS level FROM warning_events o JOIN held USING (warning_id)
			WHERE o.told_at IS NOT NULL AND NOT o.silent AND o.kind IN ('raised', 'higher', 'more', 'unmuted') GROUP BY o.warning_id)
		UPDATE warning_events e SET silent=true FROM held JOIN warnings w ON w.id=held.warning_id LEFT JOIN told ON told.warning_id=held.warning_id
		WHERE e.warning_id=held.warning_id AND e.id = ANY($1) AND e.held AND CASE
			WHEN e.kind='resolved' THEN told.level IS NULL
			WHEN w.resolved_at IS NOT NULL OR w.muted_until > now() THEN true
			WHEN e.kind IN ('raised', 'higher') THEN e.id < held.step OR told.level >= least(e.level, w.level)
			WHEN e.kind='more' THEN e.id < held.more OR told.level IS NULL AND held.step IS NOT NULL
			ELSE false END`, ids)
	return err
}

// watch tells those who look after the connections that the collector
// stands still, once, and when it is back. Right after its own start the
// web server waits, so that starting both is no reason for a notice.
func (s *Service) watch(ctx context.Context) error {
	if time.Since(s.started) < silentFor {
		return nil
	}
	return s.Watch(ctx)
}

// Watch looks at the collector now.
func (s *Service) Watch(ctx context.Context) error {
	const change = `(down_told_at IS NULL) = (seen_at < now() - $1::interval)`
	var due bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM collector WHERE `+change+`)`, silentFor).Scan(&due); err != nil || !due {
		return err
	}
	people, err := s.people(ctx)
	if err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var down bool
		err := tx.QueryRow(ctx, `UPDATE collector SET down_told_at=CASE WHEN down_told_at IS NULL THEN now() END WHERE `+change+` RETURNING down_told_at IS NOT NULL`, silentFor).Scan(&down)
		if err == pgx.ErrNoRows { // another process was faster
			return nil
		} else if err != nil {
			return err
		}
		topic := "collector_up"
		if down {
			topic = "collector_down"
		}
		for _, p := range people {
			if !p.Has(connect.PermView) {
				continue
			}
			set, err := loadSettings(ctx, tx, p.UserID)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO notices (user_id, topic, level, app, push, mail) SELECT @person, @topic, x.level, c.app, c.push, c.mail
				FROM (SELECT @level::int AS level) x`+chosen, set.channels(pgx.NamedArgs{"person": p.UserID, "topic": topic, "level": warn.Hard})); err != nil {
				return err
			}
		}
		return nil
	})
}

// Send hands over to mail and devices what is due.
func (s *Service) Send(ctx context.Context) error {
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT user_id FROM notices WHERE push OR mail <> 'off'`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	sent := false
	for _, id := range ids {
		p, err := s.Auth.Load(ctx, id)
		if err != nil {
			// a disabled account gets nothing, also not later all at once
			if _, err := s.Pool.Exec(ctx, `UPDATE notices SET push=false, mail='off' WHERE user_id=$1 AND EXISTS (SELECT 1 FROM users WHERE id=$1 AND (disabled_at IS NOT NULL OR kind <> 'user'))`, id); err != nil {
				return err
			}
			continue
		}
		err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
			ok, err := s.sendTo(ctx, tx, p)
			sent = sent || ok
			return err
		})
		if err != nil {
			slog.Error("notices", "person", id, "err", err) // the others still get theirs
		}
	}
	ok, err := s.sendContacts(ctx)
	if err != nil {
		return err
	}
	if (sent || ok) && s.Wake != nil {
		s.Wake()
	}
	return ctx.Err()
}

// lastDigest is the last moment before now at which daily mails were due.
func lastDigest(now time.Time, hour int, zone string) time.Time {
	l := now.In(mailtpl.Location(zone))
	at := time.Date(l.Year(), l.Month(), l.Day(), hour, 0, 0, 0, l.Location())
	if at.After(now) {
		at = time.Date(l.Year(), l.Month(), l.Day()-1, hour, 0, 0, 0, l.Location())
	}
	return at
}

// due: something of this level may go out again after the last time.
func due(now time.Time, level int, last *time.Time) bool {
	wait := pause
	if level == warn.Critical {
		wait = pauseCritical
	}
	return level > 0 && (last == nil || now.Sub(*last) >= wait)
}

func (s *Service) sendTo(ctx context.Context, tx pgx.Tx, p *auth.Principal) (sent bool, err error) {
	if _, err := tx.Exec(ctx, `INSERT INTO notice_people (user_id) VALUES ($1) ON CONFLICT DO NOTHING`, p.UserID); err != nil {
		return false, err
	}
	var now time.Time
	var hour int
	var pushed, mailed *time.Time
	err = tx.QueryRow(ctx, `SELECT now(), digest_hour, pushed_at, mailed_at FROM notice_people WHERE user_id=$1 FOR UPDATE SKIP LOCKED`, p.UserID).Scan(&now, &hour, &pushed, &mailed)
	if err == pgx.ErrNoRows { // another process is at it
		return false, nil
	} else if err != nil {
		return false, err
	}
	var push3, mail3 int
	var first *time.Time
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(level) FILTER (WHERE push), 0), coalesce(max(level) FILTER (WHERE mail='now'), 0), min(at) FILTER (WHERE mail='daily') FROM notices WHERE user_id=$1 AND (push OR mail <> 'off')`,
		p.UserID).Scan(&push3, &mail3, &first); err != nil {
		return false, err
	}
	if due(now, push3, pushed) {
		b, err := s.pending(ctx, tx, p, `n.push`)
		if err != nil {
			return false, err
		}
		if b.total > 0 {
			if err := s.toDevices(ctx, tx, p, b); err != nil {
				return false, err
			}
			sent = true
		}
		if err := handed(ctx, tx, p, b, `push=false`, `pushed_at`); err != nil {
			return false, err
		}
	}
	if due(now, mail3, mailed) {
		ok, err := s.byMail(ctx, tx, p, "warnings", mailNow)
		if err != nil {
			return false, err
		}
		sent = sent || ok
	}
	if first != nil && first.Before(lastDigest(now, hour, p.TimeZone)) {
		ok, err := s.byMail(ctx, tx, p, "digest", mailDaily)
		if err != nil {
			return false, err
		}
		sent = sent || ok
	}
	return sent, nil
}

// batch is what goes out together.
type batch struct {
	ids   []int64  // everything taken
	list  []Notice // the first of what the person may still see and has not dealt with, the most urgent first
	total int      // how many that are
	level int      // the highest among them
	open  int      // of them not over yet
}

func (s *Service) pending(ctx context.Context, tx pgx.Tx, p *auth.Principal, which string) (*batch, error) {
	var b batch
	rows, err := tx.Query(ctx, `SELECT n.id FROM notices n WHERE n.user_id=$1 AND `+which+` ORDER BY n.id FOR UPDATE`, p.UserID)
	if err != nil {
		return nil, err
	}
	if b.ids, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
		return nil, err
	}
	a := mine(p, pgx.NamedArgs{"ids": b.ids, "limit": listed})
	where := from + `n.id = ANY(@ids) AND n.done_at IS NULL AND ` + visible(p)
	if err := tx.QueryRow(ctx, `SELECT count(*), coalesce(max(n.level), 0), count(*) FILTER (WHERE coalesce(e.kind, n.topic) NOT IN ('resolved', 'collector_up'))`+where, a).Scan(&b.total, &b.level, &b.open); err != nil {
		return nil, err
	}
	if rows, err = tx.Query(ctx, `SELECT `+columns+where+` ORDER BY coalesce(e.kind, n.topic) IN ('resolved', 'collector_up'), n.level DESC, n.id LIMIT @limit`, a); err != nil {
		return nil, err
	}
	b.list, err = pgx.CollectRows(rows, scan)
	return &b, err
}

// handed notes that the batch is on its way.
func handed(ctx context.Context, tx pgx.Tx, p *auth.Principal, b *batch, set, stamp string) error {
	if _, err := tx.Exec(ctx, `UPDATE notices SET `+set+` WHERE id = ANY($1)`, b.ids); err != nil {
		return err
	}
	if stamp == "" || b.total == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE notice_people SET `+stamp+`=now() WHERE user_id=$1`, p.UserID)
	return err
}

func (s *Service) byMail(ctx context.Context, tx pgx.Tx, p *auth.Principal, key, which string) (bool, error) {
	b, err := s.pending(ctx, tx, p, `n.mail='`+which+`'`)
	if err != nil {
		return false, err
	}
	if b.total > 0 {
		subject, body, err := s.render(ctx, tx, p, key, b)
		if err != nil {
			return false, err
		}
		if err := mail.Enqueue(ctx, tx, p.Email, subject, body); err != nil {
			return false, err
		}
	}
	stamp := `mailed_at`
	if which == mailDaily { // the daily mail does not delay an urgent one
		stamp = ``
	}
	return b.total > 0, handed(ctx, tx, p, b, `mail='off'`, stamp)
}

// toDevices sends one notification for the batch. When it cannot be
// delivered, what has no other way out of the app goes by mail.
func (s *Service) toDevices(ctx context.Context, tx pgx.Tx, p *auth.Principal, b *batch) error {
	set, err := loadSettings(ctx, tx, p.UserID)
	if err != nil {
		return err
	}
	alone := false
	for n := warn.Soft; n <= b.level; n++ {
		alone = alone || set.level(n).Mail == mailOff
	}
	instead := ""
	if alone {
		if _, instead, err = s.render(ctx, tx, p, "warnings", b); err != nil {
			return err
		}
	}
	return push.Enqueue(ctx, tx, p.UserID, p.Email, title(p.Lang, b), instead, s.link(b))
}
