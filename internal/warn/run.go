// Package warn decides what is a warning. The collector only writes down
// what it reads; here the results are compared with the thresholds, for
// every host again when something about it changed and at least once an hour.
package warn

import (
	"context"
	_ "embed"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/plugin"
)

//go:embed plugin.json
var manifest []byte

func init() { plugin.Register(manifest, nil) }

// Permissions of plugin.json.
const (
	PermView   = "warnings.view"
	PermHandle = "warnings.handle"
	PermRules  = "warnings.rules"
)

// Service is the part for the web and the worker.
type Service struct {
	Pool *pgxpool.Pool
	// Every is the pause between two looks for work; 0: 2 seconds.
	Every time.Duration
}

const batchSize = 200

// Run judges until ctx ends.
func (s *Service) Run(ctx context.Context) {
	every := s.Every
	if every == 0 {
		every = 2 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		for {
			n, err := s.JudgeDue(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Error("judge warnings", "err", err)
			}
			if err != nil || n < batchSize {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// JudgeDue judges the hosts that are due, at most one batch, and returns how many.
func (s *Service) JudgeDue(ctx context.Context) (int, error) {
	n := 0
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var ids []int64
		rows, err := tx.Query(ctx, `SELECT host_id FROM host_health WHERE due_at <= now() ORDER BY due_at, host_id LIMIT $1 FOR UPDATE SKIP LOCKED`, batchSize)
		if err != nil {
			return err
		}
		if ids, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
			return err
		}
		if n = len(ids); n == 0 {
			return nil
		}
		return judgeHosts(ctx, tx, ids)
	})
	return n, err
}

func judgeHosts(ctx context.Context, tx pgx.Tx, ids []int64) error {
	var now time.Time // of the database, which also decides when a mute ends
	var minutes int
	if err := tx.QueryRow(ctx, `SELECT now(), check_minutes FROM settings`).Scan(&now, &minutes); err != nil {
		return err
	}
	stale := max(24*time.Hour, 3*time.Duration(minutes)*time.Minute)
	hosts, err := loadHosts(ctx, tx, ids)
	if err != nil {
		return err
	}
	rules, err := loadRules(ctx, tx, ids)
	if err != nil {
		return err
	}
	was, err := loadOpen(ctx, tx, ids, now)
	if err != nil {
		return err
	}
	b := &pgx.Batch{}
	for _, h := range hosts {
		level := None
		steps := judge(h, rules.at(h.ID), was[h.ID], now)
		for _, n := range steps {
			save(b, h.ID, n, now)
		}
		// what counts: everything open that nobody has muted
		for _, o := range was[h.ID] {
			i := slices.IndexFunc(steps, func(n next) bool { return n.old == o })
			switch {
			case o.muted(now):
			case i < 0:
				level = max(level, o.Level)
			case !steps[i].over:
				level = max(level, steps[i].level)
			}
		}
		for _, n := range steps {
			if n.old == nil {
				level = max(level, n.level)
			}
		}
		b.Queue(`UPDATE host_health SET level=$2, unknown=$3, judged_at=now(), due_at=now() + interval '1 hour' WHERE host_id=$1`, h.ID, level, h.unknown(now, stale))
	}
	return tx.SendBatch(ctx, b).Close()
}

func loadHosts(ctx context.Context, q db.Querier, ids []int64) ([]*host, error) {
	rows, err := q.Query(ctx, `SELECT k.host_id, k.state, k.detail, k.failures, k.finished_at, EXISTS (SELECT 1 FROM host_keys t WHERE t.host_id=k.host_id AND t.state='trusted'),
		s.data, s.unread, s.checked_at, u.data, u.unread, u.checked_at FROM host_checks k
		LEFT JOIN host_results s ON s.host_id=k.host_id AND s.module='system' LEFT JOIN host_results u ON u.host_id=k.host_id AND u.module='updates'
		WHERE k.host_id = ANY($1) ORDER BY k.host_id`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*host, error) {
		var h host
		err := r.Scan(&h.ID, &h.State, &h.Detail, &h.Failures, &h.Finished, &h.HasKey, &h.System.Data, &h.System.Unread, &h.System.Checked, &h.Updates.Data, &h.Updates.Unread, &h.Updates.Checked)
		return &h, err
	})
}

func loadOpen(ctx context.Context, q db.Querier, ids []int64, now time.Time) (map[int64][]*open, error) {
	rows, err := q.Query(ctx, `SELECT host_id, id, rule, subject, since, seen, level, CASE WHEN isfinite(muted_until) THEN muted_until END, coalesce(NOT isfinite(muted_until), false)
		FROM warnings WHERE host_id = ANY($1) AND resolved_at IS NULL ORDER BY id FOR UPDATE`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]*open{}
	for rows.Next() {
		var h int64
		var o open
		if err := rows.Scan(&h, &o.ID, &o.Rule, &o.Subject, &o.Since, &o.Seen, &o.Level, &o.Muted, &o.Forever); err != nil {
			return nil, err
		}
		o.muteOver = o.Muted != nil && !o.Muted.After(now)
		out[h] = append(out[h], &o)
	}
	return out, rows.Err()
}

// save writes one step. Something that was never a warning leaves no trace
// when it is over; a warning stays in the history.
func save(b *pgx.Batch, host int64, n next, now time.Time) {
	detail, seen := n.detail, n.seen
	if detail == nil {
		detail = map[string]any{}
	}
	if seen == nil {
		seen = map[string]int64{}
	}
	switch {
	case n.old == nil:
		b.Queue(`WITH w AS (INSERT INTO warnings (host_id, rule, subject, since, value, detail, seen, level, raised_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8::int,CASE WHEN $8::int > 0 THEN now() END) RETURNING id)
			INSERT INTO warning_events (warning_id, kind, level) SELECT id, $9, $8::int FROM w WHERE $9 <> ''`, host, n.rule, n.subject, n.since, n.value, detail, seen, n.level, n.event)
		return
	case n.over && n.old.Level == None:
		b.Queue(`DELETE FROM warnings WHERE id=$1`, n.old.ID)
		return
	case n.over: // the last value stays
		b.Queue(`UPDATE warnings SET resolved_at=now() WHERE id=$1`, n.old.ID)
	default:
		// a higher level needs a new look, also when somebody had acknowledged the lower one
		b.Queue(`UPDATE warnings SET since=$2, value=$3, detail=$4, seen=$5, level_at=CASE WHEN level <> $6::int THEN now() ELSE level_at END,
			raised_at=CASE WHEN $6::int > 0 THEN coalesce(raised_at, now()) END, acked_at=CASE WHEN $6::int <= level THEN acked_at END, acked_by=CASE WHEN $6::int <= level THEN acked_by END,
			muted_until=CASE WHEN muted_until > now() THEN muted_until END, muted_by=CASE WHEN muted_until > now() THEN muted_by END, level=$6::int WHERE id=$1`,
			n.old.ID, n.since, n.value, detail, seen, n.level)
	}
	if n.event != "" {
		level := n.level
		if n.over {
			level = n.old.Level
		}
		b.Queue(`INSERT INTO warning_events (warning_id, kind, level, silent) VALUES ($1,$2,$3,$4)`, n.old.ID, n.event, level, n.old.muted(now))
	}
}

// ruleSet are the thresholds that count for some hosts.
type ruleSet struct {
	everywhere map[string]Thresholds
	hosts      map[int64]map[string]Thresholds
}

func (r ruleSet) at(host int64) map[string]Thresholds {
	out := map[string]Thresholds{}
	for id, t := range r.everywhere {
		out[id] = t
	}
	for id, t := range r.hosts[host] {
		out[id] = t
	}
	return out
}

func loadRules(ctx context.Context, q db.Querier, ids []int64) (ruleSet, error) {
	out := ruleSet{everywhere: map[string]Thresholds{}, hosts: map[int64]map[string]Thresholds{}}
	for _, r := range Rules {
		out.everywhere[r.ID] = r.Thresholds
	}
	rows, err := q.Query(ctx, `SELECT 0::bigint, 0 AS rank, `+ruleCols+` FROM warning_settings s WHERE num_nonnulls(s.host_id, s.list_id, s.network_id) = 0
		UNION ALL SELECT s.host_id, 1, `+ruleCols+` FROM warning_settings s WHERE s.host_id = ANY($1)
		UNION ALL SELECT m.host_id, 2, `+ruleCols+` FROM warning_settings s JOIN host_list_members m ON m.list_id=s.list_id WHERE m.host_id = ANY($1)
		UNION ALL SELECT h.id, 200 - masklen(n.cidr), `+ruleCols+` FROM warning_settings s JOIN networks n ON n.id=s.network_id JOIN hosts h ON h.ip <<= n.cidr WHERE h.id = ANY($1)
		ORDER BY rank`, ids)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	from := map[int64]map[string]int{}
	for rows.Next() {
		var h int64
		var rank int
		var id string
		var t Thresholds
		if err := rows.Scan(&h, &rank, &id, &t.Enabled, &t.Soft, &t.Hard, &t.Critical); err != nil {
			return out, err
		}
		if h == 0 {
			out.everywhere[id] = t
			continue
		}
		if out.hosts[h] == nil {
			out.hosts[h], from[h] = map[string]Thresholds{}, map[string]int{}
		}
		switch before, set := from[h][id]; {
		case !set:
			out.hosts[h][id], from[h][id] = t, rank
		case before == rank: // two lists
			out.hosts[h][id] = strictest(out.hosts[h][id], t)
		}
	}
	return out, rows.Err()
}

const ruleCols = `s.rule, s.enabled, s.soft, s.hard, s.critical`
