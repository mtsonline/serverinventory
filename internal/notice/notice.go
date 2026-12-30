// Package notice tells people about warnings: in the app, on their devices
// and by mail, as each person chose per level. It works from the history of
// the warnings (warning_events), so nothing is told twice and nothing is
// forgotten when the server restarts.
package notice

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/warn"
)

// Service is the part for the web and the worker.
type Service struct {
	Pool *pgxpool.Pool
	Auth *auth.Service
	// BaseURL is the address of the app without a slash at the end, for the links.
	BaseURL string
	// Wake makes the senders of mails and notifications look for work at once.
	Wake func()

	started time.Time
}

// What may be chosen for mails.
const (
	mailOff   = "off"
	mailNow   = "now"
	mailDaily = "daily"
)

// Channels is how a person hears of one level.
type Channels struct {
	App  bool   `json:"app"`
	Push bool   `json:"push"`
	Mail string `json:"mail"` // off, now, daily
}

// Settings of a person.
type Settings struct {
	Soft     Channels `json:"soft"`
	Hard     Channels `json:"hard"`
	Critical Channels `json:"critical"`
	// OnlyMine: only servers the person is responsible for (a contact with the same mail address).
	OnlyMine   bool `json:"only_mine"`
	DigestHour int  `json:"digest_hour"` // when the daily mail comes, in the time zone of the person
	Devices    int  `json:"devices"`     // that get notifications
}

func (s *Settings) level(n int) *Channels {
	return []*Channels{&s.Soft, &s.Hard, &s.Critical}[n-warn.Soft]
}

func defaults() *Settings {
	return &Settings{Soft: Channels{App: true, Mail: mailOff}, Hard: Channels{App: true, Push: true, Mail: mailDaily},
		Critical: Channels{App: true, Push: true, Mail: mailNow}, DigestHour: 7}
}

func loadSettings(ctx context.Context, q db.Querier, uid int64) (*Settings, error) {
	o := defaults()
	if err := q.QueryRow(ctx, `SELECT coalesce(p.only_mine, false), coalesce(p.digest_hour, $2), (SELECT count(*) FROM push_subscriptions d WHERE d.user_id=u.id)
		FROM users u LEFT JOIN notice_people p ON p.user_id=u.id WHERE u.id=$1`, uid, o.DigestHour).Scan(&o.OnlyMine, &o.DigestHour, &o.Devices); err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT level, app, push, mail FROM notice_levels WHERE user_id=$1`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n int
		var c Channels
		if err := rows.Scan(&n, &c.App, &c.Push, &c.Mail); err != nil {
			return nil, err
		}
		*o.level(n) = c
	}
	return o, rows.Err()
}

// Settings returns what the person chose, or the defaults.
func (s *Service) Settings(ctx context.Context, p *auth.Principal) (*Settings, error) {
	return loadSettings(ctx, s.Pool, p.UserID)
}

// Save stores the choice of the person.
func (s *Service) Save(ctx context.Context, p *auth.Principal, in Settings) error {
	if in.DigestHour < 0 || in.DigestHour > 23 {
		return apperr.BadRequest("err.notice_settings")
	}
	for n := warn.Soft; n <= warn.Critical; n++ {
		if m := in.level(n).Mail; m != mailOff && m != mailNow && m != mailDaily {
			return apperr.BadRequest("err.notice_settings")
		}
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO notice_people (user_id, only_mine, digest_hour) VALUES ($1,$2,$3)
			ON CONFLICT (user_id) DO UPDATE SET only_mine=$2, digest_hour=$3`, p.UserID, in.OnlyMine, in.DigestHour); err != nil {
			return err
		}
		for n := warn.Soft; n <= warn.Critical; n++ {
			c := in.level(n)
			if _, err := tx.Exec(ctx, `INSERT INTO notice_levels (user_id, level, app, push, mail) VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (user_id, level) DO UPDATE SET app=$3, push=$4, mail=$5`, p.UserID, n, c.App, c.Push, c.Mail); err != nil {
				return err
			}
		}
		return nil
	})
}

// Notice as the person sees it.
type Notice struct {
	ID    int64      `json:"id"`
	Kind  string     `json:"kind"` // raised, higher, more, unmuted, resolved; collector_down, collector_up
	Level int        `json:"level"`
	At    time.Time  `json:"at"`
	Read  *time.Time `json:"read_at"`
	Done  *time.Time `json:"done_at"`
	// The warning as it is now; nil for the collector.
	Warning *About `json:"warning"`
}

// About is the warning a notice is about.
type About struct {
	HostID   int64          `json:"host_id"`
	HostName string         `json:"host_name"`
	Rule     string         `json:"rule"`
	Subject  string         `json:"subject"`
	Value    float64        `json:"value"`
	Detail   map[string]any `json:"detail"`
	Resolved *time.Time     `json:"resolved_at"`
}

// visible limits notices to what the person may see now. Aliases: n, e, w, h.
func visible(p *auth.Principal) string {
	collector := "false"
	if p.Has(connect.PermView) {
		collector = "true"
	}
	return `(CASE WHEN n.topic = 'warning' THEN coalesce(` + warn.Seeable(p) + `, false) ELSE ` + collector + ` END)`
}

const from = ` FROM notices n LEFT JOIN warning_events e ON e.id=n.event_id LEFT JOIN warnings w ON w.id=e.warning_id LEFT JOIN hosts h ON h.id=w.host_id WHERE n.user_id=@person AND `

const columns = `n.id, coalesce(e.kind, n.topic), n.level, n.at, n.read_at, n.done_at,
	CASE WHEN w.id IS NOT NULL THEN jsonb_build_object('host_id', h.id, 'host_name', h.name::text, 'rule', w.rule, 'subject', w.subject, 'value', w.value, 'detail', w.detail, 'resolved_at', w.resolved_at) END`

func scan(r pgx.CollectableRow) (Notice, error) {
	var n Notice
	return n, r.Scan(&n.ID, &n.Kind, &n.Level, &n.At, &n.Read, &n.Done, &n.Warning)
}

// Page of notices, the newest first.
type Page struct {
	Notices []Notice `json:"notices"`
	Total   int      `json:"total"`
	Page    int      `json:"page"`
	Limit   int      `json:"limit"`
}

const pageSize = 50

var states = map[string]string{
	"":     `n.app AND n.done_at IS NULL`, // to do
	"new":  `n.app AND n.done_at IS NULL AND n.read_at IS NULL`,
	"done": `n.app AND n.done_at IS NOT NULL`,
}

func mine(p *auth.Principal, more pgx.NamedArgs) pgx.NamedArgs {
	if more == nil {
		more = pgx.NamedArgs{}
	}
	more["person"] = p.UserID
	return inventory.Args(p, more)
}

// List returns the notices of the person.
func (s *Service) List(ctx context.Context, p *auth.Principal, state string, page int) (*Page, error) {
	cond, ok := states[state]
	if !ok {
		return nil, apperr.BadRequest("err.filter")
	}
	if page < 1 || page > 1_000_000 {
		page = 1
	}
	o := &Page{Page: page, Limit: pageSize}
	a := mine(p, pgx.NamedArgs{"limit": pageSize, "offset": (page - 1) * pageSize})
	where := from + cond + ` AND ` + visible(p)
	if err := s.Pool.QueryRow(ctx, `SELECT count(*)`+where, a).Scan(&o.Total); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+columns+where+` ORDER BY n.id DESC LIMIT @limit OFFSET @offset`, a)
	if err != nil {
		return nil, err
	}
	if o.Notices, err = pgx.CollectRows(rows, scan); o.Notices == nil {
		o.Notices = []Notice{}
	}
	return o, err
}

// Count is for the sign at the top of the app.
type Count struct {
	Unread int `json:"unread"` // at most 100, which means: 100 or more
	Level  int `json:"level"`  // the highest among them
}

// Count counts what the person has not read yet.
func (s *Service) Count(ctx context.Context, p *auth.Principal) (*Count, error) {
	var o Count
	err := s.Pool.QueryRow(ctx, `SELECT count(*), coalesce(max(level), 0) FROM (SELECT n.level`+from+states["new"]+` AND `+visible(p)+` ORDER BY n.level DESC LIMIT 100) x`, mine(p, nil)).Scan(&o.Unread, &o.Level)
	return &o, err
}

// Marking is what a person does with own notices.
type Marking struct {
	IDs    []int64 `json:"ids"`
	All    bool    `json:"all"`    // instead of ids: everything not done yet
	Action string  `json:"action"` // read, unread, done, undone
}

var actions = map[string]string{
	"read":   `read_at=coalesce(read_at, now())`,
	"unread": `read_at=NULL`,
	"done":   `done_at=coalesce(done_at, now()), read_at=coalesce(read_at, now())`,
	"undone": `done_at=NULL`,
}

// Mark marks own notices; others are left alone.
func (s *Service) Mark(ctx context.Context, p *auth.Principal, in Marking) error {
	set, ok := actions[in.Action]
	if !ok || len(in.IDs) > 1000 || in.All == (len(in.IDs) > 0) {
		return apperr.BadRequest("err.notice_mark")
	}
	where := `id = ANY($2)`
	if in.All {
		where = `coalesce(cardinality($2::bigint[]), 0) = 0 AND done_at IS NULL`
	}
	_, err := s.Pool.Exec(ctx, `UPDATE notices SET `+set+` WHERE user_id=$1 AND app AND `+where, p.UserID, in.IDs)
	return err
}

// Purge removes what has been done, or what was never meant for the list,
// after 90 days. The history of the warnings stays. What a contact was told
// stays until 90 days after the end of the warning, or its end would not be told.
func (s *Service) Purge(ctx context.Context) error {
	for _, sql := range []string{
		`DELETE FROM notices WHERE NOT push AND mail='off' AND (done_at < now() - interval '90 days' OR NOT app AND at < now() - interval '90 days')`,
		`DELETE FROM contact_notices n USING warning_events e, warnings w WHERE e.id=n.event_id AND w.id=e.warning_id AND n.sent_at < now() - interval '90 days' AND w.resolved_at < now() - interval '90 days'`,
		`DELETE FROM contact_links WHERE expires_at < now()`,
	} {
		if _, err := s.Pool.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return warn.PurgeWindows(ctx, s.Pool)
}

// Run tells people until ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.started = time.Now()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	var purged time.Time
	for {
		for name, step := range map[string]func(context.Context) error{"notices": s.Tell, "collector": s.watch, "send notices": s.Send} {
			if err := step(ctx); err != nil && ctx.Err() == nil {
				slog.Error(name, "err", err)
			}
		}
		if time.Since(purged) > time.Hour {
			purged = time.Now()
			if err := s.Purge(ctx); err != nil && ctx.Err() == nil {
				slog.Error("purge notices", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
