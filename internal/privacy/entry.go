// Package privacy keeps what people say about personal data: which kinds, why,
// on which legal basis, for how long and who processes it for them. It shows
// for everything that was found what applies to it and what is missing, and
// makes the records of processing activities (Art. 30 GDPR) from it.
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

// Subjects are the categories of people the data is about.
var Subjects = []string{"customers", "prospects", "visitors", "users", "members", "staff", "applicants", "partners", "patients", "pupils", "minors", "public"}

// Bases say what makes a transfer to a third country lawful: an adequacy
// decision (Art. 45 GDPR), standard clauses or other safeguards (Art. 46),
// binding corporate rules (Art. 47) or an exception (Art. 49).
var Bases = []string{"adequacy", "clauses", "rules", "other", "exception", "unknown"}

// Measures are the usual technical and organisational ones (Art. 32 GDPR).
var Measures = []string{"access", "login", "transport", "storage", "backup", "updates", "logging", "separation", "pseudonyms", "training"}

// Fields are what can be entered, each one applies on its own.
var Fields = []string{"personal", "subjects", "data", "purpose", "legal", "retention", "processing", "recipients", "transfer", "measures", "note"}

// Processor processes data on behalf of the controller.
type Processor struct {
	Name     string `json:"name"`
	Service  string `json:"service"`
	Contract string `json:"contract"`
}

// Transfer brings data to a third country or an international organisation.
type Transfer struct {
	Country   string `json:"country"`
	Recipient string `json:"recipient"`
	Basis     string `json:"basis"`
}

// Entry is what is entered at one place. Empty means not stated.
type Entry struct {
	Personal      string      `json:"personal"` // yes, no
	Subjects      []string    `json:"subjects"`
	SubjectsOther string      `json:"subjects_other"`
	Data          []string    `json:"data"`
	Other         string      `json:"data_other"`
	Purpose       string      `json:"purpose"`
	Legal         []string    `json:"legal"`
	Retention     string      `json:"retention"`
	Processing    string      `json:"processing"` // none, some
	Processors    []Processor `json:"processors"`
	Disclosure    string      `json:"disclosure"` // none, some: others who get the data
	Recipients    []string    `json:"recipients"`
	Transfer      string      `json:"transfer"` // none, some
	Transfers     []Transfer  `json:"transfers"`
	Measures      []string    `json:"measures"`
	MeasuresOther string      `json:"measures_other"`
	Note          string      `json:"note"`
}

// blank states nothing. Its lists are not nil: they are sent as [].
func blank() Entry {
	return Entry{Subjects: []string{}, Data: []string{}, Legal: []string{}, Processors: []Processor{}, Recipients: []string{}, Transfers: []Transfer{}, Measures: []string{}}
}

// fillIn makes empty lists of those that are nil.
func (e *Entry) fillIn() {
	for _, l := range []*[]string{&e.Subjects, &e.Data, &e.Legal, &e.Recipients, &e.Measures} {
		if *l == nil {
			*l = []string{}
		}
	}
	if e.Processors == nil {
		e.Processors = []Processor{}
	}
	if e.Transfers == nil {
		e.Transfers = []Transfer{}
	}
}

// Empty: nothing is stated.
func (e Entry) Empty() bool { return reflect.DeepEqual(e, blank()) }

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
	var ok [4]bool
	e.Data, ok[0] = known(e.Data, slices.Concat(Data, Special))
	e.Legal, ok[1] = known(e.Legal, Legal)
	e.Subjects, ok[2] = known(e.Subjects, Subjects)
	e.Measures, ok[3] = known(e.Measures, Measures)
	open := []string{"", "none", "some"}
	if slices.Contains(ok[:], false) || !slices.Contains([]string{"", "yes", "no"}, e.Personal) || !slices.Contains(open, e.Processing) || !slices.Contains(open, e.Disclosure) || !slices.Contains(open, e.Transfer) {
		return apperr.BadRequest("err.privacy")
	}
	var errs [6]error
	e.Other, errs[0] = inventory.Line(e.Other, 500, true, "err.privacy_text")
	e.Purpose, errs[1] = inventory.Text(e.Purpose, 2000, true, "err.privacy_text")
	e.Retention, errs[2] = inventory.Line(e.Retention, 500, true, "err.privacy_text")
	e.Note, errs[3] = inventory.Text(e.Note, 2000, true, "err.privacy_text")
	e.SubjectsOther, errs[4] = inventory.Line(e.SubjectsOther, 500, true, "err.privacy_text")
	e.MeasuresOther, errs[5] = inventory.Text(e.MeasuresOther, 2000, true, "err.privacy_text")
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
	if err := e.cleanRecipients(); err != nil {
		return err
	}
	// "no personal data" next to kinds of data or people would be nonsense
	if e.Personal == "no" && (e.says("data") || e.says("subjects")) {
		return apperr.BadRequest("err.privacy_none")
	}
	return nil
}

// cleanRecipients checks who else gets the data, and in which countries.
func (e *Entry) cleanRecipients() error {
	if len(e.Recipients) > 20 {
		return apperr.BadRequest("err.privacy_recipient")
	}
	list := []string{}
	for _, x := range e.Recipients {
		x, err := inventory.Line(x, 200, false, "err.privacy_recipient")
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(list, func(y string) bool { return strings.EqualFold(x, y) }) {
			list = append(list, x)
		}
	}
	slices.SortStableFunc(list, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	if e.Recipients = list; (e.Disclosure == "some") != (len(list) > 0) {
		return apperr.BadRequest("err.privacy_recipient")
	}
	if len(e.Transfers) > 20 {
		return apperr.BadRequest("err.privacy_transfer")
	}
	to := []Transfer{}
	for _, x := range e.Transfers {
		var bad [2]error
		x.Country, bad[0] = inventory.Line(x.Country, 100, false, "err.privacy_transfer")
		x.Recipient, bad[1] = inventory.Line(x.Recipient, 200, true, "err.privacy_transfer")
		if err := errors.Join(bad[:]...); err != nil {
			return err
		}
		if !slices.Contains(Bases, x.Basis) {
			return apperr.BadRequest("err.privacy_transfer")
		}
		to = append(to, x)
	}
	slices.SortStableFunc(to, func(a, b Transfer) int {
		return strings.Compare(strings.ToLower(a.Country+"\n"+a.Recipient), strings.ToLower(b.Country+"\n"+b.Recipient))
	})
	if e.Transfers = to; (e.Transfer == "some") != (len(to) > 0) {
		return apperr.BadRequest("err.privacy_transfer")
	}
	return nil
}

// take copies the named fields.
func (e *Entry) take(from Entry, fields []string) {
	for _, f := range fields {
		switch f {
		case "personal":
			e.Personal = from.Personal
		case "subjects":
			e.Subjects, e.SubjectsOther = from.Subjects, from.SubjectsOther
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
		case "recipients":
			e.Disclosure, e.Recipients = from.Disclosure, from.Recipients
		case "transfer":
			e.Transfer, e.Transfers = from.Transfer, from.Transfers
		case "measures":
			e.Measures, e.MeasuresOther = from.Measures, from.MeasuresOther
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
	case "subjects":
		return len(e.Subjects) > 0 || e.SubjectsOther != ""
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
	case "recipients":
		return e.Disclosure != ""
	case "transfer":
		return e.Transfer != ""
	case "measures":
		return len(e.Measures) > 0 || e.MeasuresOther != ""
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

// quickCols are the same without who it was, for reading many: empty lists are
// null, which is much faster than reading them.
const quickCols = `personal, nullif(subjects, '{}'), subjects_other, nullif(data, '{}'), data_other, purpose, nullif(legal, '{}'), retention, processing, nullif(processors, '[]'),
	disclosure, nullif(recipients, '{}'), transfer, nullif(transfers, '[]'), nullif(measures, '{}'), measures_other, '', reviewed_at, ''`

const entryCols = `personal, subjects, subjects_other, data, data_other, purpose, legal, retention, processing, processors, disclosure, recipients, transfer, transfers, measures, measures_other, note, reviewed_at, coalesce((SELECT name FROM users WHERE id=reviewed_by), '')`

func (o *own) into() []any {
	return []any{&o.Personal, &o.Subjects, &o.SubjectsOther, &o.Data, &o.Other, &o.Purpose, &o.Legal, &o.Retention, &o.Processing, &o.Processors, &o.Disclosure, &o.Recipients, &o.Transfer, &o.Transfers, &o.Measures, &o.MeasuresOther, &o.Note, &o.reviewed, &o.by}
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
	o := &own{Entry: blank()}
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
				_, err = tx.Exec(ctx, `INSERT INTO privacy (`+column+`, personal, data, data_other, purpose, legal, retention, processing, processors, note, reviewed_by, subjects, subjects_other, disclosure, recipients, transfer, transfers, measures, measures_other)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
					ON CONFLICT (`+column+`) DO UPDATE SET personal=$2, data=$3, data_other=$4, purpose=$5, legal=$6, retention=$7, processing=$8, processors=$9, note=$10, reviewed_at=now(), reviewed_by=$11,
						subjects=$12, subjects_other=$13, disclosure=$14, recipients=$15, transfer=$16, transfers=$17, measures=$18, measures_other=$19`,
					id, e.Personal, e.Data, e.Other, e.Purpose, e.Legal, e.Retention, e.Processing, e.Processors, e.Note, p.UserID, e.Subjects, e.SubjectsOther, e.Disclosure, e.Recipients, e.Transfer, e.Transfers, e.Measures, e.MeasuresOther)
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
