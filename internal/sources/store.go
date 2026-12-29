package sources

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/db"

	"github.com/mtsonline/serverinventory/internal/plaintext"
	"github.com/mtsonline/serverinventory/internal/probe"
)

// Item is a statement with the file it comes from.
type Item struct {
	Found
	File     string
	Verified bool
	Model    bool // the model found it, not a rule
}

// maxItems of one source: beyond that they are only counted as left out.
const maxItems = 5000

// asked is a passage for the model with its file.
type asked struct {
	File string `json:"file"`
	Passage
}

// Digest goes through the files of a source. at is what the source itself is
// about. The passages are for the model.
func Digest(x Index, r *Reading, at []*Thing) (out []Item, passages []asked) {
	for _, f := range r.Files {
		text, ok := plaintext.Text(f.Data)
		if !ok {
			r.Skipped = append(r.Skipped, f.Name)
			continue
		}
		if len(out) >= maxItems {
			r.Skipped = append(r.Skipped, f.Name)
			continue
		}
		kind := plaintext.KindOf(f.Name)
		if kind == "html" {
			text = ParsePage(text).Text
		}
		about := at
		for part := f.Name; part != "." && part != "/"; part = path.Dir(part) { // a file or folder named after a website
			base := path.Base(part)
			if part == f.Name && plaintext.Endings[strings.ToLower(path.Ext(base))] != "" {
				base = strings.TrimSuffix(base, path.Ext(base))
			}
			if things := few(x.in(base)); len(things) > 0 {
				about = things
				break
			}
		}
		text = plaintext.Clean(text, kind)
		for _, s := range Read(x, kind, text, about) {
			out = append(out, Item{Found: s, File: f.Name, Verified: true})
		}
		for _, p := range Passages(x, kind, text, about) {
			passages = append(passages, asked{f.Name, p})
		}
	}
	if len(out) > maxItems {
		out = out[:maxItems]
	}
	return out, passages
}

// Place is what a source is about. All zero: everything.
type Place struct{ Host, List, Network, Site int64 }

// Things reads the servers and websites a source may talk about.
func Things(ctx context.Context, q db.Querier, p Place) ([]Thing, error) {
	args := pgx.NamedArgs{"host": p.Host, "list": p.List, "network": p.Network, "site": p.Site}
	const in = `h.deleted_at IS NULL AND (@host = 0 OR h.id=@host) AND (@list = 0 OR h.id IN (SELECT host_id FROM host_list_members WHERE list_id=@list))
		AND (@network = 0 OR h.ip <<= (SELECT cidr::inet FROM networks WHERE id=@network))`
	rows, err := q.Query(ctx, `SELECT 'hosts', h.id, h.name::text, h.address, coalesce(host(h.ip), ''), '' FROM hosts h WHERE @site = 0 AND `+in+`
		UNION ALL SELECT 'sites', s.id, s.name, '', '', s.aliases FROM sites s JOIN hosts h ON h.id=s.host_id WHERE s.gone_at IS NULL AND (@site = 0 OR s.id=@site) AND `+in, args)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Thing, error) {
		var t Thing
		var name, address, ip, aliases string
		err := r.Scan(&t.Kind, &t.ID, &name, &address, &ip, &aliases)
		t.Names = []string{name}
		if t.Kind == "hosts" {
			short, _, _ := strings.Cut(address, ".")
			t.Names = append(t.Names, address, ip, short)
		} else {
			t.Names = append(t.Names, strings.FieldsFunc(aliases, func(r rune) bool { return r == ',' || r == ' ' })...)
		}
		return t, err
	})
}

func sum(s string) []byte { b := sha256.Sum256([]byte(s)); return b[:] }

// known drops what is entered already: nobody needs a suggestion for it.
func known(ctx context.Context, tx pgx.Tx, items []Item) ([]Item, error) {
	ids := map[string][]int64{"hosts": {}, "sites": {}}
	for _, i := range items {
		ids[i.Thing.Kind] = append(ids[i.Thing.Kind], i.Thing.ID)
	}
	type at struct {
		kind string
		id   int64
		key  string
	}
	have := map[at]bool{}
	rows, err := tx.Query(ctx, `SELECT 'hosts', d.host_id, d.duty, c.name, c.email FROM duties d JOIN contacts c ON c.id=d.contact_id WHERE d.host_id = ANY($1)
		UNION ALL SELECT 'sites', s.id, d.duty, c.name, c.email FROM sites s JOIN duties d ON d.site_id=s.id OR d.host_id=s.host_id JOIN contacts c ON c.id=d.contact_id WHERE s.id = ANY($2)`, ids["hosts"], ids["sites"])
	if err != nil {
		return nil, err
	}
	var a at
	var duty, name, email string
	if _, err := pgx.ForEachRow(rows, []any{&a.kind, &a.id, &duty, &name, &email}, func() error {
		for _, v := range []Value{{Duty: duty, Name: name}, {Duty: duty, Name: name, Email: strings.ToLower(email)}} {
			have[at{a.kind, a.id, v.Key("contact")}] = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, `SELECT CASE WHEN host_id IS NULL THEN 'sites' ELSE 'hosts' END, coalesce(host_id, site_id), purpose, legal, retention, ARRAY(SELECT x->>'name' FROM jsonb_array_elements(processors) x), subjects_other, recipients, measures_other
		FROM privacy WHERE host_id = ANY($1) OR site_id = ANY($2)`, ids["hosts"], ids["sites"])
	if err != nil {
		return nil, err
	}
	var purpose, retention, subjects, measures string
	var legal, processors, recipients []string
	if _, err := pgx.ForEachRow(rows, []any{&a.kind, &a.id, &purpose, &legal, &retention, &processors, &subjects, &recipients, &measures}, func() error {
		have[at{a.kind, a.id, Value{Text: purpose}.Key("purpose")}] = true
		have[at{a.kind, a.id, Value{Text: retention}.Key("retention")}] = true
		have[at{a.kind, a.id, Value{Legal: legal}.Key("legal")}] = true
		for _, p := range processors {
			have[at{a.kind, a.id, Value{Name: p}.Key("processor")}] = true
		}
		have[at{a.kind, a.id, Value{Text: subjects}.Key("subjects")}] = true
		have[at{a.kind, a.id, Value{Text: measures}.Key("measures")}] = true
		for _, x := range recipients {
			have[at{a.kind, a.id, Value{Name: x}.Key("recipient")}] = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(i Item) bool { return have[at{i.Thing.Kind, i.Thing.ID, i.Value.Key(i.What)}] }), nil
}

// column of suggestions for a kind of thing, and the condition for its row.
var column = map[string]string{"hosts": "host_id", "sites": "site_id"}
var rowOf = map[string]string{"hosts": "site_id IS NULL AND host_id=$1", "sites": "site_id=$1 AND host_id IS NULL"}

// Store replaces what was found in a source, or on a visited website (visit),
// by what was found now. kept are files that belong to it but could not be
// read this time: what is known from them stays. Open suggestions that stand
// nowhere any more go; what a person has decided stays.
func Store(ctx context.Context, pool *pgxpool.Pool, id int64, visit bool, items []Item, kept []string, done func(tx pgx.Tx) error) error {
	from := "source_id"
	if visit {
		from = "site_id"
	}
	return db.Tx(ctx, pool, func(tx pgx.Tx) error {
		// one after the other: a suggestion can stand in several sources
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('suggestions', 0))`); err != nil {
			return err
		}
		items, err := known(ctx, tx, items)
		if err != nil {
			return err
		}
		if kept == nil {
			kept = []string{}
		}
		rows, err := tx.Query(ctx, `DELETE FROM suggestion_places WHERE `+from+`=$1 AND NOT file = ANY($2) RETURNING suggestion_id`, id, kept)
		if err != nil {
			return err
		}
		before, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		if err := insert(ctx, tx, from, id, items); err != nil {
			return err
		}
		if done != nil {
			if err := done(tx); err != nil {
				return err
			}
		}
		return Tidy(ctx, tx, before)
	})
}

// insert writes statements down with their places in a source or on a page.
func insert(ctx context.Context, tx pgx.Tx, from string, id int64, items []Item) error {
	b := &pgx.Batch{}
	for _, i := range items {
		value, err := json.Marshal(i.Value)
		if err != nil {
			return err
		}
		key := sum(i.Value.Key(i.What))
		// the server or website may be gone by now
		b.Queue(`INSERT INTO suggestions (`+column[i.Thing.Kind]+`, what, value, key) SELECT id, $2, $3, $4 FROM `+i.Thing.Kind+` WHERE id=$1 ON CONFLICT DO NOTHING`, i.Thing.ID, i.What, value, key)
		b.Queue(`INSERT INTO suggestion_places (suggestion_id, `+from+`, file, line, excerpt, verified, model) SELECT g.id, $3, $4, $5, $6, $7, $8 FROM suggestions g WHERE `+rowOf[i.Thing.Kind]+` AND key=$2
			AND NOT ($8 AND EXISTS (SELECT 1 FROM suggestion_places p WHERE p.suggestion_id=g.id AND p.`+from+`=$3 AND p.file=$4 AND p.line=$5))`,
			i.Thing.ID, key, id, i.File, i.Line, i.Excerpt, i.Verified, i.Model)
	}
	return tx.SendBatch(ctx, b).Close()
}

// Keep goes through what a source gave and writes it down. lease: nobody else
// may have taken over meanwhile (nil: there is none).
func Keep(ctx context.Context, pool *pgxpool.Pool, id int64, p Place, r *Reading, lease *time.Time) error {
	things, err := Things(ctx, pool, p)
	if err != nil {
		return err
	}
	var at []*Thing // about exactly this one
	for i := range things {
		if t := &things[i]; p.Site != 0 && t.Kind == "sites" || p.Host != 0 && t.Kind == "hosts" {
			at = []*Thing{t}
		}
	}
	items, passages := Digest(NewIndex(things), r, at)
	q, err := questions(ctx, pool, id, passages)
	if err != nil {
		return err
	}
	return Store(ctx, pool, id, false, more(items, q.found), r.Skipped, func(tx pgx.Tx) error {
		if err := q.keep(ctx, tx, id, r.Skipped); err != nil {
			return err
		}
		state := "ok"
		if len(r.Skipped) > 0 || r.Partly {
			state = "partly"
		}
		tag, err := tx.Exec(ctx, `UPDATE sources SET lease_until=NULL, state=$2, revision=$3, files=$4, skipped=$5, offered_key='', tried_at=now(), read_at=now(), next_at=now() + make_interval(hours => every_hours), unasked=$7
			WHERE id=$1 AND ($6::timestamptz IS NULL OR lease_until=$6)`, id, state, r.Revision, len(r.Files), len(r.Skipped), lease, q.left)
		if err == nil && tag.RowsAffected() == 0 { // changed or deleted meanwhile: what was read may be wrong now
			return ErrChanged
		}
		return err
	})
}

// ErrChanged: somebody changed the source while it was read; it is read again.
var ErrChanged = errors.New("source: changed while it was read")

// Fail writes down why a source could not be read. What is known from it stays.
func Fail(ctx context.Context, pool *pgxpool.Pool, id int64, state, offered string, again time.Duration, lease time.Time) error {
	_, err := pool.Exec(ctx, `UPDATE sources SET lease_until=NULL, state=$2, offered_key=$3, tried_at=now(), next_at=now() + $4::interval WHERE id=$1 AND lease_until=$5`, id, state, offered, again, lease)
	return err
}

// NewProblem names a reason why something could not be read.
func NewProblem(state string, err error) error { return &Problem{state, err} }

// Tidy deletes suggestions that stand nowhere any more: the open ones, and all
// with a person in them, who is not kept longer than the text about them. As
// long as the model has something to read, a decision about a person waits: the
// same may stand in a passage that only changed a little.
func Tidy(ctx context.Context, tx pgx.Tx, ids []int64) error {
	_, err := tx.Exec(ctx, `DELETE FROM suggestions g WHERE g.id = ANY($1) AND (g.state='open' OR g.what='contact' AND NOT EXISTS (SELECT 1 FROM model_questions WHERE answers IS NULL))
		AND NOT EXISTS (SELECT 1 FROM suggestion_places p WHERE p.suggestion_id=g.id)`, ids)
	return err
}

// sweep does what Tidy had to leave, once the model has read everything.
func sweep(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `DELETE FROM suggestions g WHERE g.what='contact' AND NOT EXISTS (SELECT 1 FROM model_questions WHERE answers IS NULL) AND NOT EXISTS (SELECT 1 FROM suggestion_places p WHERE p.suggestion_id=g.id)`)
	return err
}

// DueFolders are the folders on a server to read with the check that starts now.
func DueFolders(ctx context.Context, q db.Querier, host int64) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT x.path FROM sources x JOIN host_checks k ON k.host_id=x.on_host_id WHERE x.on_host_id=$1 AND x.enabled AND (x.next_at <= now() OR k.asked_at IS NOT NULL)
		GROUP BY x.path ORDER BY min(x.next_at) LIMIT $2`, host, probe.MaxTextFolders)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if out == nil {
		out = []string{}
	}
	return out, err
}

// KeepFolder takes what a check read in a folder of a server, for every source with this folder.
func KeepFolder(ctx context.Context, pool *pgxpool.Pool, host int64, t probe.Texts) error {
	rows, err := pool.Query(ctx, `SELECT id, coalesce(host_id, 0), coalesce(list_id, 0), coalesce(network_id, 0), coalesce(site_id, 0) FROM sources WHERE on_host_id=$1 AND path=$2 AND enabled`, host, t.Path)
	if err != nil {
		return err
	}
	type source struct {
		id int64
		Place
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (source, error) {
		var s source
		err := r.Scan(&s.id, &s.Host, &s.List, &s.Network, &s.Site)
		return s, err
	})
	if err != nil {
		return err
	}
	for _, s := range list {
		if t.Reason != "" && t.Reason != "incomplete" {
			state := map[string]string{"missing": "no_folder", "denied": "denied", "too_large": "too_large", "no_tool": "unsupported", "unsupported": "unsupported", probe.OldProgram: "unsupported"}[t.Reason]
			if state == "" {
				state = "error"
			}
			if _, err := pool.Exec(ctx, `UPDATE sources SET state=$2, tried_at=now(), next_at=now() + make_interval(hours => every_hours) WHERE id=$1`, s.id, state); err != nil {
				return err
			}
			continue
		}
		r := &Reading{Skipped: slices.Clone(t.Skipped)}
		for _, f := range t.Files {
			r.Files = append(r.Files, File{f.Name, []byte(f.Text)})
		}
		if t.Reason == "incomplete" { // something could not be opened, and it is not known what: keep what was there
			known, err := filesOf(ctx, pool, s.id)
			if err != nil {
				return err
			}
			for _, f := range known {
				if !slices.ContainsFunc(r.Files, func(x File) bool { return x.Name == f }) && !slices.Contains(r.Skipped, f) {
					r.Skipped = append(r.Skipped, f)
				}
			}
			r.Partly = true
		}
		if err := Keep(ctx, pool, s.id, s.Place, r, nil); err != nil {
			return err
		}
	}
	return nil
}

func filesOf(ctx context.Context, q db.Querier, source int64) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT DISTINCT file FROM suggestion_places WHERE source_id=$1`, source)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
