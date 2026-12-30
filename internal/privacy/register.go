package privacy

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/words"
)

// Settings say whether the overview is used as the records of processing
// activities (Art. 30 GDPR), and who answers for the data: names and contact
// details as they are to stand there.
type Settings struct {
	On             bool   `json:"on"`
	Controller     string `json:"controller"`
	Joint          string `json:"joint"`          // joint controllers
	Representative string `json:"representative"` // of a controller outside the EU
	Officer        string `json:"officer"`        // data protection officer
}

func readSettings(ctx context.Context, q db.Querier, lock string) (Settings, error) {
	var x Settings
	err := q.QueryRow(ctx, `SELECT register, register_controller, register_joint, register_representative, register_officer FROM settings`+lock).Scan(&x.On, &x.Controller, &x.Joint, &x.Representative, &x.Officer)
	return x, err
}

// On says whether the records are switched on.
func (s *Service) On(ctx context.Context) (bool, error) {
	x, err := readSettings(ctx, s.Pool, ``)
	return x.On, err
}

// Settings returns them (admin).
func (s *Service) Settings(ctx context.Context, p *auth.Principal) (Settings, error) {
	if !p.Admin() {
		return Settings{}, apperr.Forbidden("err.forbidden")
	}
	return readSettings(ctx, s.Pool, ``)
}

// SaveSettings changes them (admin). Switching off deletes nothing.
func (s *Service) SaveSettings(ctx context.Context, p *auth.Principal, in Settings) error {
	if !p.Admin() {
		return apperr.Forbidden("err.forbidden")
	}
	for _, x := range []*string{&in.Controller, &in.Joint, &in.Representative, &in.Officer} {
		var err error
		if *x, err = inventory.Text(*x, 1000, true, "err.privacy_text"); err != nil {
			return err
		}
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		before, err := readSettings(ctx, tx, ` FOR UPDATE`)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE settings SET register=$1, register_controller=$2, register_joint=$3, register_representative=$4, register_officer=$5`, in.On, in.Controller, in.Joint, in.Representative, in.Officer); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "privacy.settings", "settings", 0, before, in)
	})
}

// Count is how often something applies.
type Count struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Lack is how many things of a kind lack something.
type Lack struct {
	Value string `json:"value"`
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// Duty is somebody responsible for a part of an activity.
type Duty struct {
	Duty string `json:"duty"`
	Name string `json:"name"` // '' = entered, but the person may not see who
}

// Activity is one processing activity: everything with personal data and the
// same purpose. It says what applies to any of it; none only if none has it.
type Activity struct {
	Key         string      `json:"key"`
	Purpose     string      `json:"purpose"`
	Responsible []Duty      `json:"responsible"`
	Subjects    []string    `json:"subjects"`
	SubjectsToo []string    `json:"subjects_other"`
	Data        []string    `json:"data"`
	DataToo     []string    `json:"data_other"`
	Legal       []string    `json:"legal"`
	Retention   []string    `json:"retention"`
	Processing  string      `json:"processing"` // none, some, '' = not stated everywhere
	Processors  []Processor `json:"processors"`
	Disclosure  string      `json:"disclosure"`
	Recipients  []string    `json:"recipients"`
	Transfer    string      `json:"transfer"`
	Transfers   []Transfer  `json:"transfers"`
	Measures    []string    `json:"measures"`
	MeasuresToo []string    `json:"measures_other"`
	Special     bool        `json:"special"`
	Where       []Count     `json:"where"`   // how many of which kind
	Missing     []Lack      `json:"missing"` // how many of them lack what
	all         int
	none        [3]int // of all, how many say "none": processing, recipients, transfer
}

// Records of processing activities, of what the person may see.
type Records struct {
	Settings
	Activities  []*Activity `json:"activities"`
	Open        []Count     `json:"open"`       // by kind: not known whether there is personal data
	Purposeless []Count     `json:"no_purpose"` // by kind: personal data, but no purpose, so it is in no activity
	Tests       []Count     `json:"tests"`      // by kind: left out as test systems
}

var keyRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

// activityKey is the same for purposes that differ only in case and spaces.
func activityKey(purpose string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.Join(strings.Fields(purpose), " "))))
	return hex.EncodeToString(sum[:8])
}

// add one value more.
func add[T comparable](to []T, x T) []T {
	if slices.Contains(to, x) {
		return to
	}
	return append(to, x)
}

// add what applies to n things of a kind.
func (a *Activity) add(t *Applied, kind string, n int) {
	e := &t.Applies
	a.all += n
	if e.Purpose < a.Purpose { // always the same one of those that differ only in case
		a.Purpose = e.Purpose
	}
	for _, x := range t.Responsible {
		a.Responsible = add(a.Responsible, Duty{x.Duty, x.Name})
	}
	each := func(to *[]string, list []string, more ...string) {
		for _, x := range append(list[:len(list):len(list)], more...) {
			if x != "" {
				*to = add(*to, x)
			}
		}
	}
	each(&a.Subjects, e.Subjects)
	each(&a.SubjectsToo, nil, e.SubjectsOther)
	each(&a.Data, e.Data)
	each(&a.DataToo, nil, e.Other)
	each(&a.Legal, e.Legal)
	each(&a.Retention, nil, e.Retention)
	each(&a.Recipients, e.Recipients)
	each(&a.Measures, e.Measures)
	each(&a.MeasuresToo, nil, e.MeasuresOther)
	for _, x := range e.Processors {
		a.Processors = add(a.Processors, x)
	}
	for _, x := range e.Transfers {
		a.Transfers = add(a.Transfers, x)
	}
	for i, state := range []string{e.Processing, e.Disclosure, e.Transfer} {
		if state == "none" {
			a.none[i] += n
		}
	}
	a.Special = a.Special || t.Special
	for _, g := range t.Missing {
		i := slices.IndexFunc(a.Missing, func(x Lack) bool { return x.Value == g && x.Kind == kind })
		if i < 0 {
			i, a.Missing = len(a.Missing), append(a.Missing, Lack{Value: g, Kind: kind})
		}
		a.Missing[i].Count += n
	}
}

// count adds n to a value.
func count(list []Count, value string, n int) []Count {
	for i := range list {
		if list[i].Value == value {
			list[i].Count += n
			return list
		}
	}
	return append(list, Count{value, n})
}

// inOrder sorts by the order in which the app shows it.
func inOrder(list []Count, order []string) []Count {
	slices.SortFunc(list, func(a, b Count) int {
		return cmp.Compare(slices.Index(order, a.Value), slices.Index(order, b.Value))
	})
	return list
}

func (a *Activity) finish() {
	a.Key = activityKey(a.Purpose)
	a.Subjects, _ = known(a.Subjects, Subjects)
	a.Data, _ = known(a.Data, slices.Concat(Data, Special))
	a.Legal, _ = known(a.Legal, Legal)
	a.Measures, _ = known(a.Measures, Measures)
	fold := func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	}
	for _, l := range []*[]string{&a.SubjectsToo, &a.DataToo, &a.Retention, &a.Recipients, &a.MeasuresToo} {
		slices.SortFunc(*l, fold)
	}
	slices.SortFunc(a.Responsible, func(x, y Duty) int {
		return cmp.Or(cmp.Compare(slices.Index(inventory.Duties, x.Duty), slices.Index(inventory.Duties, y.Duty)), fold(x.Name, y.Name))
	})
	slices.SortFunc(a.Processors, func(x, y Processor) int {
		return cmp.Or(fold(x.Name, y.Name), fold(x.Service, y.Service), strings.Compare(x.Contract, y.Contract))
	})
	slices.SortFunc(a.Transfers, func(x, y Transfer) int {
		return cmp.Or(fold(x.Country, y.Country), fold(x.Recipient, y.Recipient), strings.Compare(x.Basis, y.Basis))
	})
	state := func(some, none int) string {
		switch {
		case some > 0:
			return "some"
		case none == a.all:
			return "none"
		}
		return ""
	}
	a.Processing, a.Disclosure, a.Transfer = state(len(a.Processors), a.none[0]), state(len(a.Recipients), a.none[1]), state(len(a.Transfers), a.none[2])
	a.Where = inOrder(a.Where, Kinds)
	slices.SortFunc(a.Missing, func(x, y Lack) int {
		return cmp.Or(cmp.Compare(slices.Index(Gaps, x.Value), slices.Index(Gaps, y.Value)), cmp.Compare(slices.Index(Kinds, x.Kind), slices.Index(Kinds, y.Kind)))
	})
}

// tally is read for the records: they need no names, and what has nothing
// entered for itself is only counted, by server and container (id 0).
func (s *Service) tally(ctx context.Context, p *auth.Principal, kind string) ([]*Thing, error) {
	if kind == "hosts" {
		return nil, nil
	}
	k, in := inventory.Kinds[kind], `NULL::bigint`
	id := k.Alias() + `.id`
	if kind != "containers" {
		in = k.Alias() + `.container_id`
	}
	rows, err := s.Pool.Query(ctx, `SELECT CASE WHEN EXISTS (SELECT 1 FROM privacy x WHERE x.`+k.Column()+`=`+id+`) OR EXISTS (SELECT 1 FROM duties x WHERE x.`+k.Column()+`=`+id+`) THEN `+id+` ELSE 0 END, `+k.Alias()+`.host_id, `+in+`, `+inventory.TestSystem(kind, k.Alias())+`, count(*)
		FROM `+k.Table()+` WHERE `+k.Alias()+`.gone_at IS NULL AND `+k.Alias()+`.host_id IN (SELECT h.id FROM hosts h WHERE `+visible(p)+`) GROUP BY 1, 2, 3, 4`, inventory.Args(p, pgx.NamedArgs{"only": int64(0)}))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Thing, error) {
		t := &Thing{Kind: kind}
		var in *int64
		err := r.Scan(&t.ID, &t.on, &in, &t.Test, &t.times)
		if in != nil {
			t.Container = &inventory.Ref{ID: *in}
		}
		return t, err
	})
}

// Records groups what has personal data by its purpose.
func (s *Service) Records(ctx context.Context, p *auth.Principal) (*Records, error) {
	if !p.HasSomewhere(PermView) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	about, err := readSettings(ctx, s.Pool, ``)
	if err != nil {
		return nil, err
	}
	if !about.On {
		return nil, apperr.NotFound("err.register_off")
	}
	out := &Records{Settings: about, Activities: []*Activity{}, Open: []Count{}, Purposeless: []Count{}, Tests: []Count{}}
	var f *facts
	lists, errs := make([][]*Thing, len(Kinds)), make([]error, len(Kinds)+1)
	var all sync.WaitGroup
	all.Go(func() { f, errs[len(Kinds)] = s.load(ctx, p, "", 0) })
	for i, kind := range Kinds {
		all.Go(func() { lists[i], errs[i] = s.tally(ctx, p, kind) })
	}
	all.Wait()
	if err := cmp.Or(errs...); err != nil {
		return nil, err
	}
	for on, h := range f.hosts {
		lists[slices.Index(Kinds, "hosts")] = append(lists[slices.Index(Kinds, "hosts")], &Thing{Kind: "hosts", ID: on, on: on, Test: h.test, times: 1})
	}
	for i := range lists {
		lists[i] = slices.DeleteFunc(lists[i], func(t *Thing) bool {
			if _, ok := f.hosts[t.on]; !ok { // rights may have changed in between
				return true
			}
			if t.Test {
				out.Tests = count(out.Tests, t.Kind, t.times)
			}
			return t.Test
		})
	}
	things := slices.Concat(lists...)
	f.fillAll(things)
	found, keys := map[string]*Activity{}, map[string]string{}
	// most things share with others on their server what applies
	type same struct {
		*Applied
		kind string
	}
	times, order := map[same]int{}, []same{}
	for _, t := range things {
		x := same{t.Applied, t.Kind}
		if times[x] == 0 {
			order = append(order, x)
		}
		times[x] += t.times
	}
	for _, x := range order {
		switch e, n := &x.Applies, times[x]; {
		case e.Personal == "":
			out.Open = count(out.Open, x.kind, n)
		case e.Personal == "yes" && e.Purpose == "":
			out.Purposeless = count(out.Purposeless, x.kind, n)
		case e.Personal == "yes":
			key, ok := keys[e.Purpose]
			if !ok {
				key = activityKey(e.Purpose)
				keys[e.Purpose] = key
			}
			a := found[key]
			if a == nil {
				a = &Activity{Purpose: e.Purpose, Responsible: []Duty{}, SubjectsToo: []string{}, DataToo: []string{}, Retention: []string{}, Processors: []Processor{}, Recipients: []string{}, Transfers: []Transfer{}, MeasuresToo: []string{}, Missing: []Lack{}}
				found[key] = a
			}
			a.add(x.Applied, x.kind, n)
			a.Where = count(a.Where, x.kind, n)
		}
	}
	for _, a := range found {
		a.finish()
		out.Activities = append(out.Activities, a)
	}
	slices.SortFunc(out.Activities, func(a, b *Activity) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Purpose), strings.ToLower(b.Purpose)), strings.Compare(a.Key, b.Key))
	})
	return out, nil
}

// ExportRecords writes them as CSV. Every line also says who answers for it,
// so the table is complete when it is handed to an authority.
func (s *Service) ExportRecords(ctx context.Context, inv *inventory.Service, p *auth.Principal, sep rune, w io.Writer) error {
	r, err := s.Records(ctx, p)
	if err != nil {
		return err
	}
	l := words.For(p.Lang, p.TimeZone)
	counts := func(list []Count, prefix string) string {
		out := []string{}
		for _, x := range list {
			out = append(out, l.T(prefix+x.Value)+": "+strconv.Itoa(x.Count))
		}
		return strings.Join(out, "; ")
	}
	table := [][]string{{l.T("register.controller"), l.T("register.joint"), l.T("register.representative"), l.T("register.officer"), l.T("privacy.purpose"), l.T("duty.technical"), l.T("duty.business"), l.T("duty.privacy"), l.T("privacy.subjects"), l.T("privacy.data"), l.T("privacy.legal"),
		l.T("privacy.processors"), l.T("privacy.recipients"), l.T("privacy.transfer"), l.T("privacy.retention"), l.T("privacy.measures"), l.T("register.where"), l.T("privacy.missing")}}
	for _, a := range r.Activities {
		missing := []Count{}
		for _, x := range a.Missing {
			missing = count(missing, x.Value, x.Count)
		}
		who := map[string][]string{}
		for _, x := range a.Responsible {
			who[x.Duty] = append(who[x.Duty], cmp.Or(x.Name, l.T("privacy.hidden")))
		}
		table = append(table, []string{r.Controller, r.Joint, r.Representative, r.Officer, a.Purpose, strings.Join(who["technical"], "; "), strings.Join(who["business"], "; "), strings.Join(who["privacy"], "; "),
			named(l, a.Subjects, "privacy.subjects_", strings.Join(a.SubjectsToo, "; ")), named(l, a.Data, "privacy.data_", strings.Join(a.DataToo, "; ")), named(l, a.Legal, "privacy.legal_", ""),
			processorsText(l, a.Processing, a.Processors), recipientsText(l, a.Disclosure, a.Recipients), transfersText(l, a.Transfer, a.Transfers), strings.Join(a.Retention, "; "),
			named(l, a.Measures, "privacy.measures_", strings.Join(a.MeasuresToo, "; ")), counts(a.Where, "nav."), counts(missing, "privacy.missing_")})
	}
	if err := inv.Exported(ctx, p, "register", len(r.Activities)); err != nil {
		return err
	}
	return inventory.WriteCSV(w, sep, table)
}
