package warn

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/mailtpl"
)

// Window is a time in which work on servers is planned. Warnings are raised
// and shown as always, only the messages about them wait until it is over;
// what is in order again by then is not told at all.
type Window struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`  // hosts, lists, networks; "": every server
	At       int64  `json:"at"`    // the server, list or network
	Name     string `json:"name"`  // of it
	Title    string `json:"title"` // why
	Starts   string `json:"starts"`
	Zone     string `json:"zone"`
	Minutes  int    `json:"minutes"`
	Every    string `json:"every"`    // "", day, week, month (the same weekday, e.g. the 2nd Tuesday)
	Until    string `json:"until"`    // the last day it starts; "": no end
	Critical bool   `json:"critical"` // critical is told at once nevertheless

	Running *time.Time `json:"running_until"` // it is on, until then
	Next    *time.Time `json:"next"`          // when it starts again; nil: never
	CanEdit bool       `json:"can_edit"`
}

const (
	wallTime = "2006-01-02T15:04" // like an input for date and time
	wallDate = "2006-01-02"
	// keepWindow: so long a window that is over stays in the list.
	keepWindow = 30 * 24 * time.Hour
)

// longest is how many minutes a window may last. One that comes again has to
// leave time in between, or nothing would ever be told.
var longest = map[string]int{"": 14 * 1440, "day": 20 * 60, "week": 6 * 1440, "month": 14 * 1440}

// begin is when the window starts for the n-th time (0: the first). at is the first time in its zone.
func (w *Window) begin(at time.Time, n int) time.Time {
	y, m, d := at.Date()
	switch w.Every {
	case "day":
		d += n
	case "week":
		d += 7 * n
	case "month":
		week := (d - 1) / 7 // 4: the last such day of the month, as not every month has five
		first := time.Date(y, m+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
		y, m, d = first.Year(), first.Month(), 1+(int(at.Weekday())-int(first.Weekday())+7)%7+7*week
		if week == 4 && d > first.AddDate(0, 1, -1).Day() {
			d -= 7
		}
	}
	return time.Date(y, m, d, at.Hour(), at.Minute(), 0, 0, at.Location())
}

// set works out whether the window is on and when it starts next.
func (w *Window) set(now time.Time) error {
	w.Running, w.Next = nil, nil
	loc := mailtpl.Location(w.Zone)
	at, err := time.ParseInLocation(wallTime, w.Starts, loc)
	if err != nil {
		return err
	}
	l := now.In(loc)
	days := int(time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC).Sub(time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)) / (24 * time.Hour))
	n, last := 0, 0
	switch w.Every {
	case "day":
		n = days
	case "week":
		n = days / 7
	case "month":
		n = (l.Year()-at.Year())*12 + int(l.Month()) - int(at.Month())
	}
	if w.Every != "" {
		last = n + 2
	}
	for i := max(0, n-2); i <= last || i == 0; i++ {
		start := w.begin(at, i)
		if w.Until != "" && start.Format(wallDate) > w.Until {
			break
		}
		end := start.Add(time.Duration(w.Minutes) * time.Minute)
		if start.After(now) {
			w.Next = &start
			break
		}
		if end.After(now) {
			w.Running = &end
		}
	}
	return nil
}

func (w *Window) clean() error {
	var err error
	if w.Title, err = inventory.Line(w.Title, 200, false, "err.maintenance_title"); err != nil {
		return err
	}
	most, ok := longest[w.Every]
	if !ok || w.Minutes < 5 || w.Minutes > most {
		return apperr.BadRequest("err.maintenance_length")
	}
	at, err := time.Parse(wallTime, w.Starts)
	if err != nil || at.Year() < 2000 || at.Year() > 2100 || w.Zone == "" || !mailtpl.ValidZone(w.Zone) {
		return apperr.BadRequest("err.maintenance_time")
	}
	if w.Every == "" {
		w.Until = ""
	}
	if w.Until != "" {
		if d, err := time.Parse(wallDate, w.Until); err != nil || d.Year() > 2100 || w.Until < w.Starts[:len(wallDate)] {
			return apperr.BadRequest("err.maintenance_time")
		}
	}
	if err := w.set(time.Now()); err != nil {
		return err
	}
	if w.Running == nil && w.Next == nil {
		return apperr.BadRequest("err.maintenance_over")
	}
	return nil
}

const windowCols = `m.id, CASE WHEN m.host_id IS NOT NULL THEN 'hosts' WHEN m.list_id IS NOT NULL THEN 'lists' WHEN m.network_id IS NOT NULL THEN 'networks' ELSE '' END,
	coalesce(m.host_id, m.list_id, m.network_id, 0), coalesce(h.name::text, l.name::text, n.name::text, ''), m.title, to_char(m.starts, 'YYYY-MM-DD"T"HH24:MI'), m.zone, m.minutes, m.every, coalesce(m.until::text, ''), m.critical, `

const windowsFrom = ` FROM maintenance m LEFT JOIN hosts h ON h.id=m.host_id LEFT JOIN host_lists l ON l.id=m.list_id LEFT JOIN networks n ON n.id=m.network_id WHERE `

func scanWindow(r pgx.CollectableRow) (Window, error) {
	var w Window
	return w, r.Scan(&w.ID, &w.Kind, &w.At, &w.Name, &w.Title, &w.Starts, &w.Zone, &w.Minutes, &w.Every, &w.Until, &w.Critical, &w.CanEdit)
}

// windowsWith is the condition that the person has the permission where the window holds.
func windowsWith(p *auth.Principal, perm string) string {
	all := "false"
	if p.Has(perm) || perm == PermView && p.HasSomewhere(perm) { // one for every server concerns everybody
		all = "true"
	}
	return `CASE WHEN m.host_id IS NOT NULL THEN h.deleted_at IS NULL AND ` + inventory.HostsWith(p, inventory.PermView) + ` AND ` + inventory.HostsWith(p, perm) +
		` WHEN m.list_id IS NOT NULL THEN ` + inventory.ListsWith(p, inventory.PermView) + ` AND ` + inventory.ListsWith(p, perm) +
		` WHEN m.network_id IS NOT NULL THEN ` + inventory.NetworksWith(p, inventory.PermView) + ` AND ` + inventory.NetworksWith(p, perm) + ` ELSE ` + all + ` END`
}

// around is the condition that the window holds for the host x.
func around(x string) string {
	return `(num_nonnulls(m.host_id, m.list_id, m.network_id) = 0 OR m.host_id = ` + x + ` OR m.list_id IN (SELECT lm.list_id FROM host_list_members lm WHERE lm.host_id = ` + x + `)
		OR EXISTS (SELECT 1 FROM networks mn JOIN hosts mh ON mh.ip <<= mn.cidr WHERE mn.id = m.network_id AND mh.id = ` + x + `))`
}

// Held is the condition that the message about the event e of the host h
// waits, because one of the @windows (see Running) holds for the host.
var Held = `EXISTS (SELECT 1 FROM maintenance m WHERE m.id = ANY(@windows) AND NOT (m.critical AND e.level = 3) AND ` + around("h.id") + `)`

// Running returns the ids of the windows that are on now.
func Running(ctx context.Context, q db.Querier) ([]int64, error) {
	list, now, err := windows(ctx, q, `SELECT `+windowCols+`false`+windowsFrom+`true`, nil)
	if err != nil {
		return nil, err
	}
	out := []int64{}
	for i := range list {
		if err := list[i].set(now); err != nil {
			return nil, err
		}
		if list[i].Running != nil {
			out = append(out, list[i].ID)
		}
	}
	return out, nil
}

func windows(ctx context.Context, q db.Querier, sql string, a pgx.NamedArgs) ([]Window, time.Time, error) {
	var now time.Time // of the database, as for the end of a mute
	if err := q.QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
		return nil, now, err
	}
	rows, err := q.Query(ctx, sql, a)
	if err != nil {
		return nil, now, err
	}
	out, err := pgx.CollectRows(rows, scanWindow)
	return out, now, err
}

// Windows returns the windows the person may see, or those that hold for
// one host: first what is on, then what comes next, then what is over.
func (s *Service) Windows(ctx context.Context, p *auth.Principal, host int64) ([]Window, error) {
	if !p.HasSomewhere(PermView) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	where := windowsWith(p, PermView)
	if host != 0 { // who may see the warnings of a host learns why it is quiet, also from a list the person does not know
		if err := inventory.May(ctx, s.Pool, p, "hosts", host, PermView); err != nil {
			return nil, err
		}
		where = around("@host")
	}
	list, now, err := windows(ctx, s.Pool, `SELECT `+windowCols+windowsWith(p, PermHandle)+` AND `+windowsWith(p, PermView)+windowsFrom+where+` ORDER BY m.id`, inventory.Args(p, pgx.NamedArgs{"host": host}))
	if err != nil {
		return nil, err
	}
	if host != 0 {
		known, _, err := windows(ctx, s.Pool, `SELECT `+windowCols+`false`+windowsFrom+windowsWith(p, PermView), inventory.Args(p, nil))
		if err != nil {
			return nil, err
		}
		for i := range list {
			if w := &list[i]; !slices.ContainsFunc(known, func(k Window) bool { return k.ID == w.ID }) {
				w.Kind, w.At, w.Name, w.Title = "hidden", 0, "", ""
			}
		}
	}
	for i := range list {
		if err := list[i].set(now); err != nil {
			return nil, err
		}
	}
	group := func(w Window) int {
		switch {
		case w.Running != nil:
			return 0
		case w.Next != nil:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(list, func(a, b Window) int {
		if d := group(a) - group(b); d != 0 {
			return d
		}
		switch group(a) {
		case 0:
			return a.Running.Compare(*b.Running)
		case 1:
			return a.Next.Compare(*b.Next)
		}
		return int(b.ID - a.ID)
	})
	if list == nil {
		list = []Window{}
	}
	return list, nil
}

func (s *Service) window(ctx context.Context, tx pgx.Tx, p *auth.Principal, id int64) (*Window, error) {
	rows, err := tx.Query(ctx, `SELECT `+windowCols+windowsWith(p, PermHandle)+windowsFrom+`m.id=@id AND `+windowsWith(p, PermView)+` FOR UPDATE OF m`, inventory.Args(p, pgx.NamedArgs{"id": id}))
	if err != nil {
		return nil, err
	}
	w, err := pgx.CollectExactlyOneRow(rows, scanWindow)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	if err == nil && !w.CanEdit {
		err = apperr.Forbidden("err.forbidden")
	}
	return &w, err
}

// SaveWindow adds a window (id 0) or changes one. Where it holds stays as it is.
func (s *Service) SaveWindow(ctx context.Context, p *auth.Principal, id int64, in Window) (int64, error) {
	if !p.HasSomewhere(PermHandle) {
		return 0, apperr.Forbidden("err.forbidden")
	}
	if err := in.clean(); err != nil {
		return 0, err
	}
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before any
		if id != 0 {
			was, err := s.window(ctx, tx, p, id)
			if err != nil {
				return err
			}
			before, in.Kind, in.At, in.Name = was.plain(), was.Kind, was.At, was.Name
			if _, err := tx.Exec(ctx, `UPDATE maintenance SET title=$2, starts=$3::text::timestamp, zone=$4, minutes=$5, every=$6, until=nullif($7, '')::date, critical=$8, updated_at=now() WHERE id=$1`,
				id, in.Title, in.Starts, in.Zone, in.Minutes, in.Every, in.Until, in.Critical); err != nil {
				return err
			}
		} else {
			if in.Kind != "" && columns[in.Kind] == "" || in.Kind == "" && in.At != 0 {
				return apperr.BadRequest("err.maintenance_place")
			}
			for _, perm := range []string{PermView, PermHandle} {
				if err := s.mayRules(ctx, tx, p, in.Kind, in.At, perm); err != nil {
					return err
				}
			}
			var ids [3]*int64
			if i := slices.Index([]string{"hosts", "lists", "networks"}, in.Kind); i >= 0 {
				ids[i] = &in.At
			}
			if err := tx.QueryRow(ctx, `INSERT INTO maintenance (host_id, list_id, network_id, title, starts, zone, minutes, every, until, critical) VALUES ($1,$2,$3,$4,$5::text::timestamp,$6,$7,$8,nullif($9, '')::date,$10) RETURNING id`,
				ids[0], ids[1], ids[2], in.Title, in.Starts, in.Zone, in.Minutes, in.Every, in.Until, in.Critical).Scan(&id); err != nil {
				return err
			}
		}
		in.ID = id
		return s.logWindow(ctx, tx, p, "maintenance.save", &in, before, in.plain())
	})
	return id, err
}

// plain is what the change log keeps of a window.
func (w *Window) plain() map[string]any {
	return map[string]any{"title": w.Title, "starts": w.Starts, "zone": w.Zone, "minutes": w.Minutes, "every": w.Every, "until": w.Until, "critical": w.Critical}
}

func (s *Service) logWindow(ctx context.Context, tx pgx.Tx, p *auth.Principal, action string, w *Window, before, after any) error {
	entity := "settings"
	if w.Kind != "" {
		entity = inventory.Entity(w.Kind)
	}
	return audit.Log(ctx, tx, p.UserID, action, entity, w.At, before, after)
}

// DeleteWindow takes a window away; if it is on, it ends now.
func (s *Service) DeleteWindow(ctx context.Context, p *auth.Principal, id int64) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		was, err := s.window(ctx, tx, p, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM maintenance WHERE id=$1`, id); err != nil {
			return err
		}
		return s.logWindow(ctx, tx, p, "maintenance.delete", was, was.plain(), nil)
	})
}

// PurgeWindows deletes windows that have been over for a month.
func PurgeWindows(ctx context.Context, q db.Querier) error {
	list, now, err := windows(ctx, q, `SELECT `+windowCols+`false`+windowsFrom+`true`, nil)
	if err != nil {
		return err
	}
	var over []int64
	for i := range list {
		w := list[i]
		if err := w.set(now.Add(-keepWindow)); err != nil {
			return err
		}
		if w.Running == nil && w.Next == nil {
			over = append(over, w.ID)
		}
	}
	if len(over) == 0 {
		return nil
	}
	_, err = q.Exec(ctx, `DELETE FROM maintenance WHERE id = ANY($1)`, over)
	return err
}
