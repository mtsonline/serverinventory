package sources

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/model"
)

// The model takes seconds for a passage. So a source is stored with what the
// rules found and what the model said before; new passages wait in the database
// and their answers are added one by one.
const (
	maxQuestions = 3000             // of one source; the rest is left to the rules
	askTime      = 5 * time.Minute  // for one passage, also on a slow computer
	askLease     = 6 * time.Minute  // longer than that
	askAgain     = 10 * time.Minute // after an error
	askTries     = 3
)

// ModelStatus is what is known about the model.
type ModelStatus struct {
	State   string     `json:"state"` // off, ok, unreachable
	Name    string     `json:"name"`
	Seen    *time.Time `json:"seen_at"`
	Waiting int        `json:"waiting"` // passages it has not read yet
}

// Model tells how the model is.
func (s *Service) Model(ctx context.Context, p *auth.Principal) (*ModelStatus, error) {
	if err := need(p); err != nil {
		return nil, err
	}
	var m ModelStatus
	err := s.Pool.QueryRow(ctx, `SELECT state, name, seen_at, (SELECT count(*) FROM model_questions q JOIN sources s ON s.id=q.source_id WHERE q.answers IS NULL AND s.enabled) FROM model_status`).Scan(&m.State, &m.Name, &m.Seen, &m.Waiting)
	return &m, err
}

// SetModel writes down how the collector finds the model. Without a name the
// last one stays. Without a model nothing waits for it any more.
func SetModel(ctx context.Context, pool *pgxpool.Pool, state, name string) error {
	return db.Tx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE model_status SET state=$1, name=CASE WHEN $2 = '' THEN name ELSE left($2, 200) END, seen_at=CASE WHEN $1 = 'ok' THEN now() ELSE seen_at END`, state, name); err != nil || state != "off" {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('suggestions', 0))`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM model_questions WHERE answers IS NULL`); err != nil {
			return err
		}
		return sweep(ctx, tx)
	})
}

type question struct {
	key    []byte
	places []asked
}

type open struct {
	found []Item     // of answers from before
	all   [][]byte   // keys of everything that stands in the source now
	wait  []question // not answered yet
	left  int        // too many
}

// questions looks up what the model has said about these passages.
func questions(ctx context.Context, q db.Querier, source int64, passages []asked) (*open, error) {
	o := &open{all: [][]byte{}}
	var state string
	if err := q.QueryRow(ctx, `SELECT state FROM model_status`).Scan(&state); err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT key, answers FROM model_questions WHERE source_id=$1 AND answers IS NOT NULL`, source)
	if err != nil {
		return nil, err
	}
	have := map[string][]model.Answer{}
	var key []byte
	var answers []model.Answer
	if _, err := pgx.ForEachRow(rows, []any{&key, &answers}, func() error {
		have[string(key)], answers = answers, nil
		return nil
	}); err != nil {
		return nil, err
	}
	at := map[string]int{}
	for _, p := range passages {
		k := p.Key()
		if a, ok := have[string(k)]; ok {
			o.all, o.found = append(o.all, k), append(o.found, p.Items(p.File, a)...)
			continue
		}
		if state == "off" {
			continue
		}
		if n, ok := at[string(k)]; ok { // the same text in several files
			o.wait[n].places = append(o.wait[n].places, p)
			continue
		}
		if len(o.wait) >= maxQuestions {
			o.left++
			continue
		}
		at[string(k)] = len(o.wait)
		o.all, o.wait = append(o.all, k), append(o.wait, question{k, []asked{p}})
	}
	return o, nil
}

// keep forgets what stands in the source no more and lets the new passages
// wait. What was in files that could not be read this time stays.
func (o *open) keep(ctx context.Context, tx pgx.Tx, source int64, kept []string) error {
	if kept == nil {
		kept = []string{}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM model_questions WHERE source_id=$1 AND NOT key = ANY($2) AND NOT files && $3`, source, o.all, kept); err != nil {
		return err
	}
	b := &pgx.Batch{}
	for _, q := range o.wait {
		places, err := json.Marshal(q.places)
		if err != nil {
			return err
		}
		files := []string{}
		for _, p := range q.places {
			files = append(files, p.File)
		}
		slices.Sort(files)
		b.Queue(`INSERT INTO model_questions (source_id, key, files, places) VALUES ($1, $2, $3, $4) ON CONFLICT (source_id, key) DO UPDATE SET files=$3, places=$4 WHERE model_questions.answers IS NULL`,
			source, q.key, slices.Compact(files), places)
	}
	return tx.SendBatch(ctx, b).Close()
}

// more adds what the model found to what the rules found, once.
func more(items, found []Item) []Item {
	for _, f := range found {
		if !slices.ContainsFunc(items, func(i Item) bool {
			return i.File == f.File && *sameThing(i) == *sameThing(f) && i.What == f.What && alike(i.Value, f.Value)
		}) {
			items = append(items, f)
		}
	}
	return items
}

// alike: the same person, perhaps once with and once without a mail address.
func alike(a, b Value) bool {
	return a.Duty == b.Duty && a.Text == b.Text && strings.EqualFold(a.Name, b.Name)
}

// AskNext gives the model the next passage. worked: there was one.
func AskNext(ctx context.Context, pool *pgxpool.Pool, m Asker) (worked bool, err error) {
	var source int64
	var key []byte
	var places []asked
	var tries int
	var lease time.Time
	err = pool.QueryRow(ctx, `UPDATE model_questions SET next_at=now() + $1::interval, tries=tries+1 WHERE (source_id, key) = (
		SELECT q.source_id, q.key FROM model_questions q JOIN sources s ON s.id=q.source_id WHERE q.answers IS NULL AND q.next_at <= now() AND s.enabled ORDER BY q.next_at LIMIT 1 FOR UPDATE OF q SKIP LOCKED)
		RETURNING source_id, key, places, tries, next_at`, askLease).Scan(&source, &key, &places, &tries, &lease)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || len(places) == 0 {
		return false, err
	}
	run, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	answers, err := m.Ask(run, places[0].Passage.Passage)
	save, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer stop()
	if err != nil && (ctx.Err() != nil || errors.Is(err, model.ErrNotReady)) { // not the passage's fault
		_, e := pool.Exec(save, `UPDATE model_questions SET next_at=now(), tries=tries-1 WHERE source_id=$1 AND key=$2 AND next_at=$3`, source, key, lease)
		return false, errors.Join(err, e)
	}
	if err != nil && tries < askTries {
		_, e := pool.Exec(save, `UPDATE model_questions SET next_at=now() + $4::interval WHERE source_id=$1 AND key=$2 AND next_at=$3`, source, key, lease, askAgain)
		return true, errors.Join(err, e)
	}
	if answers == nil {
		answers = []model.Answer{}
	}
	return true, errors.Join(err, answered(save, pool, source, key, places, answers, err != nil))
}

func answered(ctx context.Context, pool *pgxpool.Pool, source int64, key []byte, places []asked, answers []model.Answer, failed bool) error {
	b, err := json.Marshal(answers)
	if err != nil {
		return err
	}
	return db.Tx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('suggestions', 0))`); err != nil {
			return err
		}
		// the source may have been read again meanwhile: what stands there now counts
		var now []asked
		err := tx.QueryRow(ctx, `SELECT places FROM model_questions WHERE source_id=$1 AND key=$2 AND answers IS NULL FOR UPDATE`, source, key).Scan(&now)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE model_questions SET answers=$3, places=NULL, failed=$4 WHERE source_id=$1 AND key=$2`, source, key, b, failed); err != nil {
			return err
		}
		var items []Item
		for _, p := range now {
			items = append(items, p.Items(p.File, answers)...)
		}
		if items, err = known(ctx, tx, items); err != nil {
			return err
		}
		if items, err = notFound(ctx, tx, source, items); err != nil {
			return err
		}
		if err := insert(ctx, tx, "source_id", source, items); err != nil {
			return err
		}
		return sweep(ctx, tx)
	})
}

// notFound drops what a rule has found in the same file, perhaps with more about it.
func notFound(ctx context.Context, tx pgx.Tx, source int64, items []Item) ([]Item, error) {
	files := []string{}
	for _, i := range items {
		files = append(files, i.File)
	}
	rows, err := tx.Query(ctx, `SELECT CASE WHEN g.host_id IS NULL THEN 'sites' ELSE 'hosts' END, coalesce(g.host_id, g.site_id), g.what, g.value, p.file FROM suggestion_places p JOIN suggestions g ON g.id=p.suggestion_id
		WHERE p.source_id=$1 AND p.file = ANY($2) AND NOT p.model`, source, files)
	if err != nil {
		return nil, err
	}
	have, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Item, error) {
		i := Item{Found: Found{Thing: &Thing{}}}
		err := r.Scan(&i.Thing.Kind, &i.Thing.ID, &i.What, &i.Value, &i.File)
		return i, err
	})
	if err != nil {
		return nil, err
	}
	return more(have, items)[len(have):], nil
}
