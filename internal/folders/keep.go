package folders

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/probe"
)

const (
	// MaxChanges of a folder are kept one by one; beyond that they are only counted.
	MaxChanges = 1000
	maxDue     = 200 // folders for one check
)

// Due are the folders of a host to read with the check that starts now, those
// that waited longest first: all when somebody asked for the check.
func Due(ctx context.Context, q db.Querier, host int64) ([]probe.Watch, error) {
	rows, err := q.Query(ctx, `SELECT f.path, f.excludes, f.content FROM host_folders f JOIN host_checks k ON k.host_id=f.host_id
		WHERE f.host_id=$1 AND f.watched AND (f.due_at <= now() OR k.asked_at IS NOT NULL) ORDER BY f.tried_at NULLS FIRST, f.path LIMIT $2`, host, maxDue)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[probe.Watch])
	if out == nil {
		out = []probe.Watch{}
	}
	return out, err
}

// Keep compares what was read with the state that counts as right, and
// writes down what is different. What could not be read stays as it was
// known last: it neither counts as gone nor as in order. false: nobody
// watches this folder (any more).
func Keep(ctx context.Context, pool *pgxpool.Pool, host int64, f probe.Folder) (bool, error) {
	watched := true
	err := db.Tx(ctx, pool, func(tx pgx.Tx) error {
		var id, count int64
		var automatic bool
		w := probe.Watch{Path: f.Path}
		var rawBase, rawLatest []byte
		err := tx.QueryRow(ctx, `SELECT id, excludes, base, latest, added + changed + gone, automatic FROM host_folders WHERE host_id=$1 AND path=$2 AND watched FOR UPDATE`, host, f.Path).Scan(&id, &w.Excludes, &rawBase, &rawLatest, &count, &automatic)
		if errors.Is(err, pgx.ErrNoRows) {
			watched = false
			return nil
		}
		if err != nil {
			return err
		}
		read := f.Reason == "" || f.Partly()
		name := map[bool]string{true: "partly", false: "unread"}[f.Partly()]
		switch {
		case f.Reason == "":
			name = "ok"
		case f.Reason == "missing":
			name = "missing"
		}
		// a little less than the hours, because the checks of a host do not come to the minute
		if _, err := tx.Exec(ctx, `UPDATE host_folders SET state=$2, reason=$3, tried_at=now(), read_at=CASE WHEN $4 THEN now() ELSE read_at END, due_at=now() + hours * interval '54 minutes' WHERE id=$1`,
			id, name, f.Reason, read || name == "missing"); err != nil {
			return err
		}
		if !read && name != "missing" {
			return nil
		}
		now := stateOf(f.Entries).without(w)
		if f.Partly() {
			before := rawLatest
			if before == nil {
				before = rawBase
			}
			if before != nil {
				all, err := unpack(before)
				if err != nil {
					return err
				}
				for p, e := range now {
					all[p] = e
				}
				now = all.without(w)
			}
		}
		latest, err := now.pack()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE host_folders SET latest=$2, entries=$3 WHERE id=$1`, id, latest, len(now)); err != nil {
			return err
		}
		if rawBase == nil { // from now on this is what it is compared with, also that there is no such folder
			_, err := tx.Exec(ctx, `UPDATE host_folders SET base=$2, base_at=now(), base_by=NULL WHERE id=$1`, id, latest)
			return err
		}
		base, err := unpack(rawBase)
		if err != nil {
			return err
		}
		diff, taken := compare(base.without(w), now), false
		if automatic {
			if diff, taken, err = official(ctx, tx, host, id, f.Path, base, diff); err != nil {
				return err
			}
		}
		if base.learn(now) || taken {
			if rawBase, err = base.pack(); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE host_folders SET base=$2 WHERE id=$1`, id, rawBase); err != nil {
				return err
			}
		}
		return write(ctx, tx, id, diff, int64(len(diff)) > count)
	})
	return watched, err
}

type openChange struct {
	id       int64
	kind     string
	old, new *probe.Entry
}

func same(a, b *probe.Entry) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// write brings the open changes of a folder in line with the differences.
// more: there are more of them than before.
func write(ctx context.Context, tx pgx.Tx, id int64, diff []difference, more bool) error {
	rows, err := tx.Query(ctx, `SELECT id, path, kind, old, new FROM folder_changes WHERE folder_id=$1 AND settled_at IS NULL`, id)
	if err != nil {
		return err
	}
	open := map[string]openChange{}
	var c openChange
	var path string
	var old, is []byte
	if _, err := pgx.ForEachRow(rows, []any{&c.id, &path, &c.kind, &old, &is}, func() error {
		x := openChange{id: c.id, kind: c.kind}
		for raw, into := range map[*[]byte]**probe.Entry{&old: &x.old, &is: &x.new} {
			if len(*raw) > 0 {
				if err := json.Unmarshal(*raw, into); err != nil {
					return err
				}
			}
		}
		open[path] = x
		return nil
	}); err != nil {
		return err
	}
	b, n, counts := &pgx.Batch{}, len(open), map[string]int{}
	still := map[string]bool{}
	for _, d := range diff {
		counts[d.Kind]++
		still[d.Path] = true
		was, known := open[d.Path]
		what := d.What
		if what == nil {
			what = []string{}
		}
		switch {
		case known && was.kind == d.Kind && same(was.old, d.Old) && same(was.new, d.New):
		case known:
			more = more || was.kind != d.Kind || !same(was.new, d.New)
			b.Queue(`UPDATE folder_changes SET kind=$2, what=$3, old=$4, new=$5 WHERE id=$1`, was.id, d.Kind, what, entry(d.Old), entry(d.New))
		case n < MaxChanges:
			n, more = n+1, true
			b.Queue(`INSERT INTO folder_changes (folder_id, path, kind, what, old, new) VALUES ($1,$2,$3,$4,$5,$6)`, id, d.Path, d.Kind, what, entry(d.Old), entry(d.New))
		}
	}
	over := []int64{}
	for p, x := range open {
		if !still[p] {
			over = append(over, x.id)
		}
	}
	b.Queue(`UPDATE folder_changes SET settled_at=now(), settled_as='reverted' WHERE id = ANY($1)`, over)
	b.Queue(count, id, counts["new"], counts["changed"], counts["gone"], more)
	return tx.SendBatch(ctx, b).Close()
}

const count = `UPDATE host_folders SET added=$2::int, changed=$3::int, gone=$4::int, seq=CASE WHEN $5 THEN nextval('folder_seq') ELSE seq END,
	since=(SELECT min(found_at) FROM folder_changes WHERE folder_id=$1 AND settled_at IS NULL) WHERE id=$1`

func entry(e *probe.Entry) []byte {
	if e == nil {
		return nil
	}
	b, err := json.Marshal(e)
	if err != nil {
		return nil
	}
	return b
}
