package warn

import (
	"context"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/words"
)

// LevelNames are the words for the levels in filters and texts.
var LevelNames = []string{"ok", "soft", "hard", "critical"}

// Shares counts the warnings of a filter by rule, level, network or list.
func (s *Service) Shares(ctx context.Context, p *auth.Principal, f Filter, by string) (*inventory.Shares, error) {
	if !p.HasSomewhere(PermView) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	where, a, err := f.where(p)
	if err != nil {
		return nil, err
	}
	return inventory.WarningShares(ctx, s.Pool, p, warningsFrom, where, by, a)
}

// Day says how many hosts had which level at the end of a day.
type Day struct {
	Day      string `json:"day"`
	OK       int    `json:"ok"`
	Soft     int    `json:"soft"`
	Hard     int    `json:"hard"`
	Critical int    `json:"critical"`
	Unknown  int    `json:"unknown"`
}

// maxDays is how far the history goes back.
const maxDays = 366

// History counts the hosts by level for each of the last days, of the hosts
// that are there now and that the person sees. It begins with the first day
// for which there are records. The last day is today, as it is now.
func (s *Service) History(ctx context.Context, p *auth.Principal, days int, network, list int64) ([]Day, error) {
	if !p.HasSomewhere(PermView) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	if days < 1 || days > maxDays {
		return nil, apperr.BadRequest("err.filter")
	}
	hosts, a, err := inventory.VisibleHosts(p, network, list, PermView)
	if err != nil {
		return nil, err
	}
	a["days"], a["zone"] = days, inventory.Zone(p)
	// every period counts from its first day until the day before its last one; what is left out before the first day shown counts from there
	rows, err := s.Pool.Query(ctx, `WITH t AS (SELECT (now() AT TIME ZONE @zone)::date AS today),
		v AS MATERIALIZED (SELECT (l.from_at AT TIME ZONE @zone)::date AS f, (l.until_at AT TIME ZONE @zone)::date AS u, l.level FROM level_history l WHERE l.host_id IN (SELECT h.id FROM hosts h WHERE `+hosts+`)),
		b AS (SELECT greatest(coalesce((SELECT min(f) FROM v), t.today), t.today - @days::int + 1) AS begin, t.today FROM t),
		x AS (SELECT greatest(v.f, b.begin) AS day, v.level, count(*) AS n FROM v, b WHERE v.u IS NULL OR v.u > greatest(v.f, b.begin) GROUP BY 1, 2
			UNION ALL SELECT v.u, v.level, -count(*) FROM v, b WHERE v.u > greatest(v.f, b.begin) GROUP BY 1, 2)
		SELECT d.day::date, coalesce(x.level, 0), coalesce(sum(x.n), 0)::int FROM b, generate_series(b.begin, b.today, '1 day') d(day) LEFT JOIN x ON x.day=d.day GROUP BY 1, 2 ORDER BY 1`, a)
	if err != nil {
		return nil, err
	}
	out, now := []Day{}, [5]int{}
	var day time.Time
	var level, n int
	_, err = pgx.ForEachRow(rows, []any{&day, &level, &n}, func() error {
		now[level+1] += n
		d := Day{Day: day.Format(time.DateOnly), Unknown: now[0], OK: now[1], Soft: now[2], Hard: now[3], Critical: now[4]}
		if k := len(out); k > 0 && out[k-1].Day == d.Day {
			out[k-1] = d
		} else {
			out = append(out, d)
		}
		return nil
	})
	return out, err
}

const exportLimit = 100_000

// Export writes the warnings of a filter as CSV. say is the text of a warning.
func (s *Service) Export(ctx context.Context, inv *inventory.Service, p *auth.Principal, f Filter, say func(p *auth.Principal, w *Warning) string, sep rune, w io.Writer) error {
	f.Page, f.Limit = 1, exportLimit
	d, err := s.List(ctx, p, f)
	if err != nil {
		return err
	}
	l := words.For(p.Lang, p.TimeZone)
	table := [][]string{{l.T("host.level"), l.T("nav.host"), l.T("warn.rule"), l.T("warn.what"), l.T("warn.raised"), l.T("warn.acked_time"), l.T("warn.by"), l.T("warn.muted_col"), l.T("warn.note"), l.T("warn.resolved_time")}}
	for i := range d.Warnings {
		x := &d.Warnings[i]
		muted, by := "", x.AckedBy
		if x.Muted {
			muted, by = l.T("yes"), x.MutedBy
		}
		table = append(table, []string{l.T("warn.level_" + LevelNames[x.Level]), x.HostName, l.T("warn.rule_" + x.Rule), say(p, x), inventory.Stamp(p, &x.Raised), inventory.Stamp(p, x.Acked), by, muted, x.Note, inventory.Stamp(p, x.Resolved)})
	}
	if err := inv.Exported(ctx, p, "warnings", len(d.Warnings)); err != nil {
		return err
	}
	return inventory.WriteCSV(w, sep, table)
}
