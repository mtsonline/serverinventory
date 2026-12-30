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
	"github.com/mtsonline/serverinventory/internal/versions"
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
		s.data, s.unread, s.checked_at, u.data, u.unread, u.checked_at, w.checked_at, p.data, p.unread, p.checked_at, (SELECT online_versions FROM settings), c.unread, c.checked_at, (SELECT online_flaws FROM settings), (SELECT online_images FROM settings), (SELECT backups FROM settings) FROM host_checks k
		LEFT JOIN host_results s ON s.host_id=k.host_id AND s.module='system' LEFT JOIN host_results u ON u.host_id=k.host_id AND u.module='updates'
		LEFT JOIN host_results w ON w.host_id=k.host_id AND w.module='web' LEFT JOIN host_results p ON p.host_id=k.host_id AND p.module='wordpress'
		LEFT JOIN host_results c ON c.host_id=k.host_id AND c.module='containers'
		WHERE k.host_id = ANY($1) ORDER BY k.host_id`, ids)
	if err != nil {
		return nil, err
	}
	hosts, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*host, error) {
		var h host
		err := r.Scan(&h.ID, &h.State, &h.Detail, &h.Failures, &h.Finished, &h.HasKey, &h.System.Data, &h.System.Unread, &h.System.Checked, &h.Updates.Data, &h.Updates.Unread, &h.Updates.Checked,
			&h.Web.Checked, &h.WordPress.Data, &h.WordPress.Unread, &h.WordPress.Checked, &h.Compare,
			&h.ContainersRead.Unread, &h.ContainersRead.Checked, &h.Flaws, &h.Images, &h.BackupsOn)
		return &h, err
	})
	if err != nil {
		return nil, err
	}
	return hosts, loadFound(ctx, q, ids, hosts)
}

// loadFound adds the websites with encryption and what has an end of support:
// the operating system and what is not kept up to date by it.
func loadFound(ctx context.Context, q db.Querier, ids []int64, hosts []*host) error {
	at := map[int64]*host{}
	systems, products, numbers, names := []int64{}, []string{}, []string{}, []string{}
	for _, h := range hosts {
		at[h.ID] = h
		id, _ := read[string](h.System, "os_id")
		name, _ := read[string](h.System, "os_name")
		if v, ok := read[string](h.System, "os_version"); ok {
			systems, products, numbers, names = append(systems, h.ID), append(products, versions.System(id, name)), append(numbers, v), append(names, name)
		}
	}
	rows, err := q.Query(ctx, `SELECT host_id, name, cert_until, cert_issuer FROM sites WHERE host_id = ANY($1) AND container_id IS NULL AND gone_at IS NULL AND tls AND running IS DISTINCT FROM false AND kind <> 'java' ORDER BY id`, ids)
	if err != nil {
		return err
	}
	var id int64
	var s website
	if _, err := pgx.ForEachRow(rows, []any{&id, &s.Name, &s.Until, &s.Issuer}, func() error {
		at[id].Sites = append(at[id].Sites, s)
		return nil
	}); err != nil {
		return err
	}
	rows, err = q.Query(ctx, `SELECT o.host, o.name, '', o.version, coalesce(r.ended, false), r.ends_on::timestamptz FROM unnest($2::bigint[], $3::text[], $4::text[], $5::text[]) o(host, product, version, name), release_of(o.product, o.version) r
		UNION ALL SELECT a.host_id, a.name, a.place, a.version, coalesce(r.ended, false), r.ends_on::timestamptz FROM apps a, release_of(a.product, a.version) r WHERE a.host_id = ANY($1) AND a.gone_at IS NULL AND a.source <> 'package'
		UNION ALL SELECT c.host_id, c.os_name, c.label, c.os_version, coalesce(r.ended, false), r.ends_on::timestamptz FROM containers c, release_of(c.product, c.os_version) r WHERE c.host_id = ANY($1) AND c.gone_at IS NULL
		ORDER BY 1, 2, 3`, ids, systems, products, numbers, names)
	if err != nil {
		return err
	}
	var x supported
	_, err = pgx.ForEachRow(rows, []any{&id, &x.Name, &x.Place, &x.Version, &x.Ended, &x.Ends}, func() error {
		at[id].Support = append(at[id].Support, x)
		return nil
	})
	if err != nil {
		return err
	}
	rows, err = q.Query(ctx, `SELECT c.host_id, c.label, c.state, c.health, c.restart_policy, coalesce((c.restart_marks->-1->>1)::bigint - (c.restart_marks->0->>1)::bigint, 0), c.exit_code, c.memory_kill,
		c.compared_at IS NOT NULL AND c.packages IS NOT NULL, EXISTS (SELECT 1 FROM flaws f WHERE f.system=flaw_system(c.os_id, c.os_version)), ARRAY(SELECT DISTINCT f.flaw FROM container_flaws f WHERE f.container_id=c.id AND f.fixed <> '' ORDER BY f.flaw DESC),
		c.image, image_state(c.image, c.image_digests, i.digest) FROM containers c LEFT JOIN images i ON i.name=c.image WHERE c.host_id = ANY($1) AND c.gone_at IS NULL ORDER BY c.id`, ids)
	if err != nil {
		return err
	}
	var c container
	_, err = pgx.ForEachRow(rows, []any{&id, &c.Label, &c.State, &c.Health, &c.Policy, &c.Restarts, &c.Exit, &c.Memory, &c.Compared, &c.Covered, &c.Flaws, &c.Image, &c.ImageState}, func() error {
		at[id].Containers = append(at[id].Containers, c)
		return nil
	})
	if err != nil {
		return err
	}
	// what the server offers an update for has a rule of its own
	rows, err = q.Query(ctx, `SELECT p.host_id, '', EXISTS (SELECT 1 FROM flaws f WHERE f.system=p.system), p.compared_at IS NOT NULL,
			ARRAY(SELECT DISTINCT f.flaw FROM host_flaws f WHERE f.host_id=p.host_id AND f.fixed <> '' AND NOT f.paid AND NOT EXISTS (SELECT 1 FROM host_updates u WHERE u.host_id=f.host_id
				AND (u.name = ANY(f.packages) OR f.source LIKE 'linux%' AND u.name LIKE 'linux-image%' OR f.source LIKE 'kernel%' AND u.name LIKE 'kernel%')) ORDER BY f.flaw DESC)
		FROM host_packages p WHERE p.host_id = ANY($1)
		UNION ALL SELECT w.host_id, w.directory, EXISTS (SELECT 1 FROM version_lists l WHERE l.id='flaws-wordpress' AND l.loaded_at IS NOT NULL), w.compared_at IS NOT NULL,
			ARRAY(SELECT DISTINCT f.flaw FROM wordpress_flaws f WHERE f.host_id=w.host_id AND f.directory=w.directory ORDER BY f.flaw DESC)
		FROM wordpress_installs w WHERE w.host_id = ANY($1) ORDER BY 1, 2`, ids)
	if err != nil {
		return err
	}
	var bug flawed
	if _, err = pgx.ForEachRow(rows, []any{&id, &bug.Subject, &bug.Covered, &bug.Compared, &bug.Flaws}, func() error {
		if x := bug; x.Subject == "" {
			at[id].Packages = &x
		} else {
			at[id].Plugins = append(at[id].Plugins, x)
		}
		return nil
	}); err != nil {
		return err
	}
	// changed files of WordPress itself have a rule of their own
	rows, err = q.Query(ctx, `SELECT s.host_id, s.directory, count(*), min(s.first_seen), max(s.seq), (array_agg(s.file ORDER BY s.seq DESC, s.file))[:3] FROM wordpress_suspects s
		WHERE s.host_id = ANY($1) AND s.gone_at IS NULL AND s.accepted_at IS NULL AND NOT s.reasons <@ '{core_changed,core_extra}'
			AND EXISTS (SELECT 1 FROM sites w WHERE w.host_id=s.host_id AND w.kind='wordpress' AND w.directory=s.directory AND w.container_id IS NULL AND w.gone_at IS NULL) GROUP BY 1, 2 ORDER BY 1, 2`, ids)
	if err != nil {
		return err
	}
	var bad suspects
	if _, err = pgx.ForEachRow(rows, []any{&id, &bad.Directory, &bad.Count, &bad.Since, &bad.Seq, &bad.Files}, func() error {
		at[id].Suspects = append(at[id].Suspects, bad)
		return nil
	}); err != nil {
		return err
	}
	rows, err = q.Query(ctx, `SELECT host_id, kind || 's', count(*), min(first_seen), max(seq),
			(array_agg(CASE kind WHEN 'admin' THEN account WHEN 'key' THEN coalesce(nullif(name, ''), what) || ' (' || account || ')' ELSE left(name, 100) END ORDER BY seq DESC))[:3]
		FROM host_doors WHERE host_id = ANY($1) AND gone_at IS NULL AND accepted_at IS NULL GROUP BY 1, 2 ORDER BY 1, 2`, ids)
	if err != nil {
		return err
	}
	var d doors
	if _, err = pgx.ForEachRow(rows, []any{&id, &d.Rule, &d.Count, &d.Since, &d.Seq, &d.Names}, func() error {
		at[id].Doors = append(at[id].Doors, d)
		return nil
	}); err != nil {
		return err
	}
	rows, err = q.Query(ctx, `SELECT b.covers_id, b.kind, b.path, b.pattern, backup_state(b), CASE WHEN backup_state(b) <> b.state THEN 'stale' ELSE b.reason END, b.hours,
		CASE WHEN backup_state(b) <> b.state THEN b.read_at ELSE b.since END, b.last_at FROM host_backups b WHERE b.covers_id = ANY($1) ORDER BY b.id`, ids)
	if err != nil {
		return err
	}
	var copied backup
	if _, err = pgx.ForEachRow(rows, []any{&id, &copied.Kind, &copied.Path, &copied.Pattern, &copied.State, &copied.Reason, &copied.Hours, &copied.Since, &copied.Last}, func() error {
		at[id].Backups = append(at[id].Backups, copied)
		return nil
	}); err != nil {
		return err
	}
	rows, err = q.Query(ctx, `SELECT f.host_id, f.path, f.level, f.state, f.added + f.changed + f.gone, f.since, f.seq,
		CASE WHEN f.since IS NULL THEN '{}' ELSE ARRAY(SELECT CASE WHEN c.path='' THEN f.path ELSE c.path END FROM folder_changes c WHERE c.folder_id=f.id AND c.settled_at IS NULL ORDER BY c.found_at DESC, c.path LIMIT 3) END, f.automatic
		FROM host_folders f WHERE f.host_id = ANY($1) AND f.watched ORDER BY f.id`, ids)
	if err != nil {
		return err
	}
	var f folder
	_, err = pgx.ForEachRow(rows, []any{&id, &f.Path, &f.Level, &f.State, &f.Open, &f.Since, &f.Seq, &f.Files, &f.Automatic}, func() error {
		at[id].Folders = append(at[id].Folders, f)
		return nil
	})
	return err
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
		// a higher level, or something that was added, needs a new look, also when somebody had acknowledged it before
		b.Queue(`UPDATE warnings SET since=$2, value=$3, detail=$4, seen=$5, level_at=CASE WHEN level <> $6::int THEN now() ELSE level_at END,
			raised_at=CASE WHEN $6::int > 0 THEN coalesce(raised_at, now()) END, acked_at=CASE WHEN $6::int <= level AND NOT $7 THEN acked_at END, acked_by=CASE WHEN $6::int <= level AND NOT $7 THEN acked_by END,
			muted_until=CASE WHEN muted_until > now() THEN muted_until END, muted_by=CASE WHEN muted_until > now() THEN muted_by END, level=$6::int WHERE id=$1`,
			n.old.ID, n.since, n.value, detail, seen, n.level, n.event == "more")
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
			out.hosts[h][id] = strictest(unitOf(id), out.hosts[h][id], t)
		}
	}
	return out, rows.Err()
}

func unitOf(id string) string {
	r, _ := rule(id)
	return r.Unit
}

const ruleCols = `s.rule, s.enabled, s.soft, s.hard, s.critical`
