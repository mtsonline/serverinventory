package layout

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/mail"
	"github.com/mtsonline/serverinventory/internal/mailtpl"
	"github.com/mtsonline/serverinventory/internal/words"
)

// Rows are the first entries of a list for a mail.
type Rows struct {
	Total int
	More  bool // there are more than Total, the list does not count them
	Lines []Line
}

// Line is one entry: what it is about, and what there is to say.
type Line struct {
	Head  string
	Parts []string
}

// Report is a view that comes by mail at fixed times. It goes to the person
// who made it, to nobody else.
type Report struct {
	ID int64 `json:"id"`
	ReportInput
	Name  string     `json:"name"`       // of a saved view; empty for a supplied one or when it is gone
	Next  *time.Time `json:"next_at"`    // nil while paused
	Sent  *time.Time `json:"sent_at"`    // the last mail
	Last  *time.Time `json:"handled_at"` // the last time it was due
	State string     `json:"state"`      // how that ended: sent, empty, gone (the view), forbidden, broken (the filter); "" before the first time
	Total *int64     `json:"total"`      // entries in it
}

// ReportInput is what a person sends for a report.
type ReportInput struct {
	View      string `json:"view"`
	Rhythm    string `json:"rhythm"` // daily, weekly, monthly
	Day       int    `json:"day"`    // weekday 1 (Monday) to 7, day of the month 1 to 28, daily 0
	Hour      int    `json:"hour"`
	SkipEmpty bool   `json:"skip_empty"`
	Paused    bool   `json:"paused"`
}

const (
	maxReports = 50  // of one person
	reportRows = 100 // more lines a mail does not have, the app has them all
)

// on says whether the report comes on a day.
func (r *ReportInput) on(day time.Time) bool {
	switch r.Rhythm {
	case "weekly":
		return (int(day.Weekday())+6)%7+1 == r.Day
	case "monthly":
		return day.Day() == r.Day
	}
	return true
}

// due finds the nearest time for the report: step -1 the last one until now, +1 the next one after now.
func (r *ReportInput) due(now time.Time, zone string, step int) time.Time {
	l := now.In(mailtpl.Location(zone))
	for i := 0; ; i += step {
		at := time.Date(l.Year(), l.Month(), l.Day()+i, r.Hour, 0, 0, 0, l.Location())
		if r.on(at) && at.After(now) == (step > 0) {
			return at
		}
	}
}

const reportColumns = `r.id, r.view, r.rhythm, r.day, r.hour, r.skip_empty, r.paused, r.handled_at, r.sent_at, r.state, r.total`

func scanReport(row pgx.CollectableRow) (Report, error) {
	var r Report
	var handled time.Time
	err := row.Scan(&r.ID, &r.View, &r.Rhythm, &r.Day, &r.Hour, &r.SkipEmpty, &r.Paused, &handled, &r.Sent, &r.State, &r.Total)
	if r.State != "" {
		r.Last = &handled
	}
	return r, err
}

// Reports lists the reports of the person.
func (s *Service) Reports(ctx context.Context, p *auth.Principal) ([]Report, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+reportColumns+` FROM reports r WHERE r.user_id=$1 ORDER BY r.id`, p.UserID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanReport)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []Report{}
	}
	for i := range out {
		r := &out[i]
		if r.Name, _, _, err = s.lookup(ctx, p, r.View); err != nil && !apperr.IsNotFound(err) {
			return nil, err
		}
		if !r.Paused {
			next := r.due(time.Now(), p.TimeZone, 1)
			r.Next = &next
		}
	}
	return out, nil
}

// SaveReport creates (id 0) or changes a report of the person.
func (s *Service) SaveReport(ctx context.Context, p *auth.Principal, id int64, in ReportInput) (int64, error) {
	if !slices.Contains([]string{"daily", "weekly", "monthly"}, in.Rhythm) || in.Hour < 0 || in.Hour > 23 ||
		in.Rhythm == "daily" && in.Day != 0 || in.Rhythm == "weekly" && (in.Day < 1 || in.Day > 7) || in.Rhythm == "monthly" && (in.Day < 1 || in.Day > 28) || !refRE.MatchString(in.View) {
		return 0, apperr.BadRequest("err.report")
	}
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before any
		old := ReportInput{}
		if id != 0 {
			err := tx.QueryRow(ctx, `SELECT view, rhythm, day, hour, skip_empty, paused FROM reports WHERE id=$1 AND user_id=$2 FOR UPDATE`, id, p.UserID).Scan(&old.View, &old.Rhythm, &old.Day, &old.Hour, &old.SkipEmpty, &old.Paused)
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.NotFound("err.not_found")
			} else if err != nil {
				return err
			}
			before = old
		}
		if in.View != old.View { // a report whose view is gone can still be paused
			_, kind, _, err := s.lookup(ctx, p, in.View)
			if apperr.IsNotFound(err) || err == nil && kind == "history" {
				return apperr.BadRequest("err.report")
			} else if err != nil {
				return err
			}
		}
		var err error
		if id == 0 {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM reports WHERE user_id=$1`, p.UserID).Scan(&n); err != nil {
				return err
			}
			if n >= maxReports {
				return apperr.Conflict("err.report_limit")
			}
			err = tx.QueryRow(ctx, `INSERT INTO reports (user_id, view, rhythm, day, hour, skip_empty, paused) VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
				p.UserID, in.View, in.Rhythm, in.Day, in.Hour, in.SkipEmpty, in.Paused).Scan(&id)
		} else {
			// a new time counts from now, so that nothing comes for a time that is over
			_, err = tx.Exec(ctx, `UPDATE reports SET view=$2, rhythm=$3, day=$4, hour=$5, skip_empty=$6, paused=$7, handled_at=now(), state='' WHERE id=$1`,
				id, in.View, in.Rhythm, in.Day, in.Hour, in.SkipEmpty, in.Paused)
		}
		if err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "report.save", "report", id, before, in)
	})
	return id, err
}

// DeleteReport deletes a report of the person.
func (s *Service) DeleteReport(ctx context.Context, p *auth.Principal, id int64) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var old ReportInput
		err := tx.QueryRow(ctx, `DELETE FROM reports WHERE id=$1 AND user_id=$2 RETURNING view, rhythm, day, hour, skip_empty, paused`, id, p.UserID).Scan(&old.View, &old.Rhythm, &old.Day, &old.Hour, &old.SkipEmpty, &old.Paused)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		} else if err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "report.delete", "report", id, old, nil)
	})
}

// SendNow sends a report of the person at once, as it is now. It returns how that ended.
func (s *Service) SendNow(ctx context.Context, p *auth.Principal, id int64) (state string, err error) {
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+reportColumns+` FROM reports r WHERE r.id=$1 AND r.user_id=$2 FOR UPDATE`, id, p.UserID)
		if err != nil {
			return err
		}
		r, err := pgx.CollectExactlyOneRow(rows, scanReport)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		} else if err != nil {
			return err
		}
		r.SkipEmpty = false // who asks for it wants to see it
		state, err = s.send(ctx, tx, p, &r)
		return err
	})
	if err == nil && s.Wake != nil {
		s.Wake()
	}
	return state, err
}

// Run sends reports when they are due, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		if err := s.SendDue(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.Error("reports", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// SendDue sends every report whose time has come since it was last looked
// at. After a standstill each one comes once, not once for every time missed.
func (s *Service) SendDue(ctx context.Context, now time.Time) error {
	rows, err := s.Pool.Query(ctx, `SELECT r.id, r.user_id, u.time_zone, r.rhythm, r.day, r.hour, r.handled_at FROM reports r JOIN users u ON u.id=r.user_id WHERE NOT r.paused ORDER BY r.id`)
	if err != nil {
		return err
	}
	type entry struct {
		id, uid int64
		zone    string
		in      ReportInput
		handled time.Time
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (entry, error) {
		var e entry
		return e, r.Scan(&e.id, &e.uid, &e.zone, &e.in.Rhythm, &e.in.Day, &e.in.Hour, &e.handled)
	})
	if err != nil {
		return err
	}
	for _, e := range all {
		if !e.in.due(now, e.zone, -1).After(e.handled) {
			continue
		}
		if err := s.sendOne(ctx, e.id, e.uid, e.handled, now); err != nil {
			slog.Error("reports", "id", e.id, "err", err) // the others still go out; this one is tried again
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

func (s *Service) sendOne(ctx context.Context, id, uid int64, handled, now time.Time) error {
	sent := false
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		// another process may be at it, or the person has just changed it
		rows, err := tx.Query(ctx, `SELECT `+reportColumns+` FROM reports r WHERE r.id=$1 AND r.handled_at=$2 AND NOT r.paused FOR UPDATE SKIP LOCKED`, id, handled)
		if err != nil {
			return err
		}
		r, err := pgx.CollectExactlyOneRow(rows, scanReport)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE reports SET handled_at=$2 WHERE id=$1`, id, now); err != nil {
			return err
		}
		var active bool
		if err := tx.QueryRow(ctx, `SELECT disabled_at IS NULL AND kind='user' FROM users WHERE id=$1`, uid).Scan(&active); err != nil || !active {
			return err // a disabled account gets nothing, also not later all at once
		}
		p, err := s.Auth.Load(ctx, uid)
		if err != nil {
			return err
		}
		state, err := s.send(ctx, tx, p, &r)
		sent = state == "sent"
		return err
	})
	if err == nil && sent && s.Wake != nil {
		s.Wake()
	}
	return err
}

// send writes the mail with what the person may see now.
func (s *Service) send(ctx context.Context, tx pgx.Tx, p *auth.Principal, r *Report) (state string, err error) {
	if p.TimeZone == "" { // a mail does not know the device
		q := *p
		q.TimeZone = mailtpl.DefaultZone
		p = &q
	}
	var total *int64
	name, kind, query, err := s.lookup(ctx, p, r.View)
	var refused *apperr.Error
	switch {
	case apperr.IsNotFound(err):
		state = "gone"
	case err != nil:
		return "", err
	default:
		q, err := url.ParseQuery(query)
		if err != nil {
			return "", err
		}
		rows, err := s.Rows(ctx, p, kind, q, reportRows)
		switch {
		case errors.As(err, &refused) && refused.Status == http.StatusForbidden:
			state = "forbidden"
		case errors.As(err, &refused) && refused.Status == http.StatusBadRequest: // the app does not know this filter any more
			state = "broken"
		case err != nil:
			return "", err
		default:
			n := int64(rows.Total)
			total = &n
			if state = "sent"; n == 0 && r.SkipEmpty {
				state = "empty"
				break
			}
			if err := s.enqueue(ctx, tx, p, r, name, kind, query, rows); err != nil {
				return "", err
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE reports SET state=$2, total=$3, sent_at=CASE WHEN $2='sent' THEN now() ELSE sent_at END WHERE id=$1`, r.ID, state, total)
	return state, err
}

func (s *Service) enqueue(ctx context.Context, tx pgx.Tx, p *auth.Principal, r *Report, name, kind, query string, rows *Rows) error {
	l := words.For(p.Lang, p.TimeZone)
	if name == "" {
		name = l.T("view.std_" + r.View)
	}
	link := s.BaseURL + "/#/" + kind
	if query != "" {
		link += "?" + query
	}
	count := l.Num(float64(rows.Total), 0)
	if rows.More {
		count = l.T("report.more_than", "n", count)
	}
	lines := make([]string, 0, len(rows.Lines)+1)
	for _, x := range rows.Lines {
		line := "- " + words.Clean(x.Head)
		parts := []string{}
		for _, part := range x.Parts {
			if part = words.Clean(part); part != "" {
				parts = append(parts, part)
			}
		}
		if len(parts) > 0 {
			line += "\n  " + strings.Join(parts, " · ")
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		lines = append(lines, l.T("report.nothing"))
	}
	if more := rows.Total - len(rows.Lines); more > 0 {
		lines = append(lines, "- "+l.T("import.more", "n", l.Num(float64(more), 0)))
	}
	subject, body, err := mailtpl.Render(ctx, tx, "report", l.Lang, p.Email, map[string]string{"title": words.Clean(name), "count": count,
		"list": strings.Join(lines, "\n"), "time": mailtpl.FmtTime(time.Now(), l.Lang, l.Zone), "link": link})
	if err != nil {
		return fmt.Errorf("report %s: %w", strconv.FormatInt(r.ID, 10), err)
	}
	return mail.Enqueue(ctx, tx, p.Email, subject, body)
}
