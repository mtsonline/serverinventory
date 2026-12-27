// Package privacy keeps what people say about personal data: which kinds, why,
// on which legal basis, for how long and who processes it for them. It shows
// for everything that was found what applies to it and what is missing.
package privacy

import (
	"context"
	_ "embed"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/plugin"
)

//go:embed plugin.json
var manifest []byte

func init() { plugin.Register(manifest, nil) }

// Permissions of plugin.json.
const (
	PermView = "privacy.view"
	PermEdit = "privacy.edit"
)

// Service is the part for the web.
type Service struct{ Pool *pgxpool.Pool }

// Data are the kinds of personal data. Special are those of Art. 9 and 10
// GDPR, which need more than a legal basis of Art. 6.
var (
	Data    = []string{"identity", "contact", "account", "usage", "content", "payment", "contract", "staff", "applicants", "location", "images", "children"}
	Special = []string{"health", "origin", "politics", "religion", "union", "genetic", "biometric", "sexuality", "offences"}
)

// Legal are the letters of Art. 6 (1) GDPR.
var Legal = []string{"a", "b", "c", "d", "e", "f"}

// Contracts say whether there is a contract with a processor (Art. 28 GDPR).
var Contracts = []string{"yes", "no", "unknown"}

// Fields are what can be entered, each one applies on its own.
var Fields = []string{"personal", "data", "purpose", "legal", "retention", "processing", "note"}

// Processor processes data on behalf of the controller.
type Processor struct {
	Name     string `json:"name"`
	Service  string `json:"service"`
	Contract string `json:"contract"`
}

// Entry is what is entered at one place. Empty means not stated.
type Entry struct {
	Personal   string      `json:"personal"` // yes, no
	Data       []string    `json:"data"`
	Other      string      `json:"data_other"`
	Purpose    string      `json:"purpose"`
	Legal      []string    `json:"legal"`
	Retention  string      `json:"retention"`
	Processing string      `json:"processing"` // none, some
	Processors []Processor `json:"processors"`
	Note       string      `json:"note"`
}

// Empty: nothing is stated.
func (e Entry) Empty() bool {
	return reflect.DeepEqual(e, Entry{Data: []string{}, Legal: []string{}, Processors: []Processor{}})
}

// known keeps what is in the list, in its order.
func known(in, list []string) ([]string, bool) {
	out := []string{}
	for _, x := range list {
		if slices.Contains(in, x) {
			out = append(out, x)
		}
	}
	return out, !slices.ContainsFunc(in, func(x string) bool { return !slices.Contains(list, x) })
}

func (e *Entry) clean() error {
	var ok [2]bool
	e.Data, ok[0] = known(e.Data, slices.Concat(Data, Special))
	e.Legal, ok[1] = known(e.Legal, Legal)
	if !ok[0] || !ok[1] || !slices.Contains([]string{"", "yes", "no"}, e.Personal) || !slices.Contains([]string{"", "none", "some"}, e.Processing) {
		return apperr.BadRequest("err.privacy")
	}
	var errs [4]error
	e.Other, errs[0] = inventory.Line(e.Other, 500, true, "err.privacy_text")
	e.Purpose, errs[1] = inventory.Text(e.Purpose, 2000, true, "err.privacy_text")
	e.Retention, errs[2] = inventory.Line(e.Retention, 500, true, "err.privacy_text")
	e.Note, errs[3] = inventory.Text(e.Note, 2000, true, "err.privacy_text")
	if err := errors.Join(errs[:]...); err != nil {
		return err
	}
	if len(e.Processors) > 20 {
		return apperr.BadRequest("err.privacy_processor")
	}
	list := []Processor{}
	for _, x := range e.Processors {
		var bad [2]error
		x.Name, bad[0] = inventory.Line(x.Name, 200, false, "err.privacy_processor")
		x.Service, bad[1] = inventory.Line(x.Service, 200, true, "err.privacy_processor")
		if err := errors.Join(bad[:]...); err != nil {
			return err
		}
		if !slices.Contains(Contracts, x.Contract) {
			return apperr.BadRequest("err.privacy_processor")
		}
		list = append(list, x)
	}
	slices.SortStableFunc(list, func(a, b Processor) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	if e.Processors = list; (e.Processing == "some") != (len(list) > 0) {
		return apperr.BadRequest("err.privacy_processor")
	}
	// "no personal data" next to kinds of data would be nonsense
	if e.Personal == "no" && (len(e.Data) > 0 || e.Other != "") {
		return apperr.BadRequest("err.privacy_none")
	}
	return nil
}

// take copies the named fields.
func (e *Entry) take(from Entry, fields []string) {
	for _, f := range fields {
		switch f {
		case "personal":
			e.Personal = from.Personal
		case "data":
			e.Data, e.Other = from.Data, from.Other
		case "purpose":
			e.Purpose = from.Purpose
		case "legal":
			e.Legal = from.Legal
		case "retention":
			e.Retention = from.Retention
		case "processing":
			e.Processing, e.Processors = from.Processing, from.Processors
		case "note":
			e.Note = from.Note
		}
	}
}

// says tells whether a field is stated.
func (e *Entry) says(field string) bool {
	switch field {
	case "personal":
		return e.Personal != ""
	case "data":
		return len(e.Data) > 0 || e.Other != ""
	case "purpose":
		return e.Purpose != ""
	case "legal":
		return len(e.Legal) > 0
	case "retention":
		return e.Retention != ""
	case "processing":
		return e.Processing != ""
	}
	return false // a note is about the place where it stands
}

// same: both say the same in a field.
func (e *Entry) same(o *Entry, field string) bool {
	var a, b Entry
	a.take(*e, []string{field})
	b.take(*o, []string{field})
	return reflect.DeepEqual(a, b)
}

// own is an entry with where and when.
type own struct {
	Entry
	reviewed *time.Time
	by       string
}

// quickCols are the same without who it was, for reading many; no processors: null.
const quickCols = `personal, data, data_other, purpose, legal, retention, processing, nullif(processors, '[]'), '', reviewed_at, ''`

const entryCols = `personal, data, data_other, purpose, legal, retention, processing, processors, note, reviewed_at, coalesce((SELECT name FROM users WHERE id=reviewed_by), '')`

func (o *own) into() []any {
	return []any{&o.Personal, &o.Data, &o.Other, &o.Purpose, &o.Legal, &o.Retention, &o.Processing, &o.Processors, &o.Note, &o.reviewed, &o.by}
}

// may checks the object with the rights of this package: they do not need
// those of the inventory. What a person may not see is "not found".
func may(ctx context.Context, q db.Querier, p *auth.Principal, kind string, id int64, edit bool) error {
	k, ok := inventory.Kinds[kind]
	if !ok {
		return apperr.NotFound("err.not_found")
	}
	alive := `true`
	if kind == "hosts" {
		alive = `h.deleted_at IS NULL`
	}
	var can bool
	err := q.QueryRow(ctx, `SELECT `+k.With(p, PermEdit)+` FROM `+k.Table()+` WHERE `+k.Alias()+`.id=@id AND `+alive+` AND `+k.With(p, PermView), inventory.Args(p, pgx.NamedArgs{"id": id})).Scan(&can)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return apperr.NotFound("err.not_found")
	case err != nil:
		return err
	case edit && !can:
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

func read(ctx context.Context, q db.Querier, kind string, id int64) (*own, error) {
	o := &own{Entry: Entry{Data: []string{}, Legal: []string{}, Processors: []Processor{}}}
	err := q.QueryRow(ctx, `SELECT `+entryCols+` FROM privacy WHERE `+inventory.Kinds[kind].Column()+`=$1`, id).Scan(o.into()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, nil
	}
	return o, err
}

// Own returns what is entered at a place itself. It checks no rights.
func Own(ctx context.Context, q db.Querier, kind string, id int64) (Entry, error) {
	o, err := read(ctx, q, kind, id)
	if err != nil {
		return Entry{}, err
	}
	return o.Entry, nil
}

// Change enters some fields for one or several things of a kind; the others
// stay. Without fields it only says that somebody has looked at it.
type Change struct {
	IDs    []int64  `json:"ids"`
	Fields []string `json:"fields"`
	Entry  Entry    `json:"entry"`
}

// Save changes them all or none.
func (s *Service) Save(ctx context.Context, p *auth.Principal, kind string, in Change) error {
	if !p.HasSomewhere(PermEdit) {
		return apperr.Forbidden("err.forbidden")
	}
	if len(in.IDs) == 0 || len(in.IDs) > 1000 {
		return apperr.BadRequest("err.bulk")
	}
	if _, ok := known(in.Fields, Fields); !ok {
		return apperr.BadRequest("err.privacy")
	}
	column := inventory.Kinds[kind].Column()
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, id := range slices.Compact(slices.Sorted(slices.Values(in.IDs))) { // always in the same order: no deadlocks
			if err := may(ctx, tx, p, kind, id, true); err != nil {
				return err
			}
			// two people at once: one after the other
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, $2))`, "privacy "+kind, id); err != nil {
				return err
			}
			was, err := read(ctx, tx, kind, id)
			if err != nil {
				return err
			}
			e := was.Entry
			e.take(in.Entry, in.Fields)
			if err := e.clean(); err != nil {
				return err
			}
			if len(in.Fields) > 0 && e.Empty() {
				_, err = tx.Exec(ctx, `DELETE FROM privacy WHERE `+column+`=$1`, id)
			} else {
				_, err = tx.Exec(ctx, `INSERT INTO privacy (`+column+`, personal, data, data_other, purpose, legal, retention, processing, processors, note, reviewed_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
					ON CONFLICT (`+column+`) DO UPDATE SET personal=$2, data=$3, data_other=$4, purpose=$5, legal=$6, retention=$7, processing=$8, processors=$9, note=$10, reviewed_at=now(), reviewed_by=$11`,
					id, e.Personal, e.Data, e.Other, e.Purpose, e.Legal, e.Retention, e.Processing, e.Processors, e.Note, p.UserID)
			}
			if err != nil {
				return err
			}
			action, before, after := "privacy.save", any(was.Entry), any(e)
			if len(in.Fields) == 0 {
				action, before, after = "privacy.review", nil, nil
			}
			if err := audit.Log(ctx, tx, p.UserID, action, inventory.Entity(kind), id, before, after); err != nil {
				return err
			}
		}
		return nil
	})
}
