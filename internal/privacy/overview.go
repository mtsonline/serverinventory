package privacy

import (
	"cmp"
	"context"
	"io"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/words"
)

// Kinds of things that are in the overview. Lists and networks only pass on what is entered there.
var Kinds = []string{"sites", "apps", "containers", "hosts"}

// Gaps are what can be missing, in the order in which it is shown.
var Gaps = []string{"responsible", "personal", "data", "purpose", "legal", "retention", "processing", "contract"}

// Outdated: after so long somebody should look at it again.
const Outdated = 365 * 24 * time.Hour

// Place says where something is entered.
type Place struct {
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
	Name string `json:"name"` // '' where the person may not see the list or network
}

// Person is somebody responsible.
type Person struct {
	Duty  string `json:"duty"`
	Name  string `json:"name"` // '' = entered, but the person may not see who
	Email string `json:"email"`
	Phone string `json:"phone"`
	From  Place  `json:"from"`
	id    int64
}

// Thing is a website, application, container or server with what applies to
// it: per field the most precise place that says something.
type Thing struct {
	Kind        string           `json:"kind"`
	ID          int64            `json:"id"`
	Name        string           `json:"name"`
	What        string           `json:"what"`      // kind of a website
	Host        *inventory.Ref   `json:"host"`      // null: it is the server
	Container   *inventory.Ref   `json:"container"` // it runs inside
	Lists       []string         `json:"lists"`
	Networks    []string         `json:"networks"`
	Applies     Entry            `json:"applies"`
	From        map[string]Place `json:"from"`      // by field
	Conflicts   []string         `json:"conflicts"` // fields for which two lists say different things
	Missing     []string         `json:"missing"`
	Special     bool             `json:"special"` // data of Art. 9 or 10 GDPR
	Responsible []Person         `json:"responsible"`
	Reviewed    *time.Time       `json:"reviewed_at"` // here, or the oldest of the places it comes from
	Gone        *time.Time       `json:"gone_at"`     // no longer found on the server; only its own page still shows it
	CanEdit     bool             `json:"can_edit"`
	lists, nets []int64
}

type key struct {
	kind string
	id   int64
}

type host struct {
	name     string
	ip       *netip.Addr
	contacts bool // the person may see who is responsible
	edit     bool
}

type area struct {
	name string // '' = not visible
	cidr netip.Prefix
	id   int64
}

// facts is everything that is needed to say what applies where.
type facts struct {
	hosts   map[int64]host
	entries map[key]*own
	duties  map[key][]Person
	lists   map[int64]string
	members map[int64][]int64
	nets    []area // the smallest first
}

// collect reads rows into a function.
func collect(q *pgx.Batch, sql string, a pgx.NamedArgs, each func(r pgx.Rows) error) {
	q.Queue(sql, a).Query(func(rows pgx.Rows) error {
		for rows.Next() {
			if err := each(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	})
}

// load reads the facts for all visible servers, or only one of them.
func (s *Service) load(ctx context.Context, p *auth.Principal, only int64) (*facts, error) {
	f := &facts{hosts: map[int64]host{}, entries: map[key]*own{}, duties: map[key][]Person{}, lists: map[int64]string{}, members: map[int64][]int64{}}
	a := inventory.Args(p, pgx.NamedArgs{"only": only})
	b := &pgx.Batch{}
	visible := `h.deleted_at IS NULL AND (@only = 0 OR h.id = @only) AND ` + inventory.HostsWith(p, PermView)
	collect(b, `SELECT h.id, h.name::text, h.ip, `+inventory.HostsWith(p, inventory.PermContactsRead)+`, `+inventory.HostsWith(p, PermEdit)+` FROM hosts h WHERE `+visible, a, func(r pgx.Rows) error {
		var id int64
		var h host
		err := r.Scan(&id, &h.name, &h.ip, &h.contacts, &h.edit)
		f.hosts[id] = h
		return err
	})
	places := `site_id, app_id, container_id, host_id, list_id, network_id`
	at := func(ids [6]*int64) key {
		for i, kind := range []string{"sites", "apps", "containers", "hosts", "lists", "networks"} {
			if ids[i] != nil {
				return key{kind, *ids[i]}
			}
		}
		return key{}
	}
	collect(b, `SELECT `+places+`, `+entryCols+` FROM privacy`, nil, func(r pgx.Rows) error {
		var ids [6]*int64
		o := &own{}
		err := r.Scan(append([]any{&ids[0], &ids[1], &ids[2], &ids[3], &ids[4], &ids[5]}, o.into()...)...)
		f.entries[at(ids)] = o
		return err
	})
	collect(b, `SELECT `+places+`, d.duty, c.id, c.name, c.email, c.phone FROM duties d JOIN contacts c ON c.id=d.contact_id ORDER BY array_position(ARRAY['technical', 'business', 'privacy'], d.duty), lower(c.name), c.id`, nil, func(r pgx.Rows) error {
		var ids [6]*int64
		var x Person
		err := r.Scan(&ids[0], &ids[1], &ids[2], &ids[3], &ids[4], &ids[5], &x.Duty, &x.id, &x.Name, &x.Email, &x.Phone)
		f.duties[at(ids)] = append(f.duties[at(ids)], x)
		return err
	})
	collect(b, `SELECT l.id, CASE WHEN `+inventory.ListsWith(p, PermView)+` THEN l.name ELSE '' END FROM host_lists l`, a, func(r pgx.Rows) error {
		var id int64
		var name string
		err := r.Scan(&id, &name)
		f.lists[id] = name
		return err
	})
	collect(b, `SELECT m.host_id, m.list_id FROM host_list_members m JOIN hosts h ON h.id=m.host_id WHERE `+visible+` ORDER BY m.list_id`, a, func(r pgx.Rows) error {
		var h, l int64
		err := r.Scan(&h, &l)
		f.members[h] = append(f.members[h], l)
		return err
	})
	collect(b, `SELECT n.id, CASE WHEN `+inventory.NetworksWith(p, PermView)+` THEN n.name ELSE '' END, n.cidr FROM networks n ORDER BY masklen(n.cidr) DESC`, a, func(r pgx.Rows) error {
		var n area
		err := r.Scan(&n.id, &n.name, &n.cidr)
		f.nets = append(f.nets, n)
		return err
	})
	return f, s.Pool.SendBatch(ctx, b).Close()
}

// place names a place for the person.
func (f *facts) place(k key) Place {
	out := Place{Kind: k.kind, ID: k.id}
	switch k.kind {
	case "hosts":
		out.Name = f.hosts[k.id].name
	case "lists":
		out.Name = f.lists[k.id]
	case "networks":
		if i := slices.IndexFunc(f.nets, func(n area) bool { return n.id == k.id }); i >= 0 {
			out.Name = f.nets[i].name
		}
	}
	return out
}

// fill works out what applies to a thing.
func (f *facts) fill(t *Thing, on int64) {
	h := f.hosts[on]
	t.CanEdit = h.edit
	// the places from the most precise to the widest; lists count the same
	levels := [][]key{{{t.Kind, t.ID}}}
	if t.Container != nil {
		levels = append(levels, []key{{"containers", t.Container.ID}})
	}
	if t.Kind != "hosts" {
		levels = append(levels, []key{{"hosts", on}})
	}
	var lists []key
	t.Lists, t.Networks = []string{}, []string{}
	for _, l := range f.members[on] {
		lists = append(lists, key{"lists", l})
		if name := f.lists[l]; name != "" {
			t.lists, t.Lists = append(t.lists, l), append(t.Lists, name)
		}
	}
	slices.Sort(t.Lists)
	levels = append(levels, lists)
	if h.ip != nil {
		for _, n := range f.nets {
			if n.cidr.Contains(*h.ip) {
				levels = append(levels, []key{{"networks", n.id}})
				if n.name != "" {
					t.nets, t.Networks = append(t.nets, n.id), append(t.Networks, n.name)
				}
			}
		}
	}

	t.Applies = Entry{Data: []string{}, Legal: []string{}, Processors: []Processor{}}
	t.From, t.Conflicts, t.Missing = map[string]Place{}, []string{}, []string{}
	var oldest *time.Time
	for _, field := range Fields {
		if field == "note" { // is about the place where it stands
			continue
		}
		var none Entry
		none.take(t.Applies, []string{field})
	search:
		for _, level := range levels {
			found := false
			for _, k := range level {
				o := f.entries[k]
				if o == nil {
					continue
				}
				said := none
				said.take(o.Entry, []string{field})
				if reflect.DeepEqual(said, none) {
					continue
				}
				if oldest == nil || o.reviewed.Before(*oldest) {
					oldest = o.reviewed
				}
				var before Entry
				before.take(t.Applies, []string{field})
				if found && !reflect.DeepEqual(before, said) { // two lists disagree: neither applies
					t.Applies.take(none, []string{field})
					delete(t.From, field)
					t.Conflicts = append(t.Conflicts, field)
					break search
				}
				if !found {
					found = true
					t.Applies.take(o.Entry, []string{field})
					t.From[field] = f.place(k)
				}
			}
			if found {
				break
			}
		}
	}
	if t.Reviewed = oldest; f.entries[levels[0][0]] != nil {
		t.Reviewed = f.entries[levels[0][0]].reviewed
	}

	t.Responsible = []Person{}
	for _, duty := range inventory.Duties {
		for _, level := range levels {
			n := len(t.Responsible)
			for _, k := range level {
				for _, x := range f.duties[k] {
					if x.Duty != duty || slices.ContainsFunc(t.Responsible[n:], func(o Person) bool { return o.id == x.id }) {
						continue
					}
					x.From = f.place(k)
					if !h.contacts { // several people nobody may see are one line
						if x = (Person{Duty: duty, From: x.From}); len(t.Responsible) > n {
							continue
						}
					}
					t.Responsible = append(t.Responsible, x)
				}
			}
			if len(t.Responsible) > n {
				break
			}
		}
	}

	e := t.Applies
	gap := func(missing bool, name string) {
		if missing {
			t.Missing = append(t.Missing, name)
		}
	}
	gap(len(t.Responsible) == 0, "responsible")
	gap(e.Personal == "", "personal")
	if e.Personal == "yes" {
		gap(len(e.Data) == 0 && e.Other == "", "data")
		gap(e.Purpose == "", "purpose")
		gap(len(e.Legal) == 0, "legal")
		gap(e.Retention == "", "retention")
		gap(e.Processing == "", "processing")
		gap(slices.ContainsFunc(e.Processors, func(x Processor) bool { return x.Contract != "yes" }), "contract")
	}
	t.Special = slices.ContainsFunc(e.Data, func(x string) bool { return slices.Contains(Special, x) })
}

// things reads those of a kind on the visible servers; id 0: all that are there.
func (s *Service) things(ctx context.Context, f *facts, kind string, id int64) ([]Thing, error) {
	out := []Thing{}
	if kind == "hosts" {
		for on, h := range f.hosts {
			if id == 0 || on == id {
				t := Thing{Kind: kind, ID: on, Name: h.name}
				f.fill(&t, on)
				out = append(out, t)
			}
		}
		return out, nil
	}
	k := inventory.Kinds[kind]
	cols := map[string]string{"sites": `w.name, w.kind, w.container_id, c.label`, "apps": `a.name, '', a.container_id, c.label`, "containers": `ct.label, '', NULL::bigint, NULL`}[kind]
	join := ` LEFT JOIN containers c ON c.id=` + k.Alias() + `.container_id`
	if kind == "containers" {
		join = ``
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+k.Alias()+`.id, `+k.Alias()+`.host_id, `+k.Alias()+`.gone_at, `+cols+` FROM `+k.Table()+join+` WHERE CASE WHEN $1 = 0 THEN `+k.Alias()+`.gone_at IS NULL ELSE `+k.Alias()+`.id=$1 END`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		t := Thing{Kind: kind}
		var on int64
		var in *int64
		var label *string
		if err := rows.Scan(&t.ID, &on, &t.Gone, &t.Name, &t.What, &in, &label); err != nil {
			return nil, err
		}
		h, ok := f.hosts[on]
		if !ok {
			continue
		}
		t.Host = &inventory.Ref{ID: on, Name: h.name}
		if in != nil {
			t.Container = &inventory.Ref{ID: *in, Name: *label}
		}
		f.fill(&t, on)
		out = append(out, t)
	}
	return out, rows.Err()
}

// Filter of the overview. Empty fields do not filter.
type Filter struct {
	Kind                string // sites, if empty
	Search              string
	Missing             string // one of Gaps, "any" or "none"
	Personal            string // yes, no, unknown
	Data                string // a kind of data, or "special"
	Legal               string
	Review              string // old: not looked at for a year, or never
	Contact             int64  // responsible; -1: nobody is
	Network, List, Host int64
	Sort                string
	Page, Limit         int
}

func (f *Filter) check(p *auth.Principal) error {
	if !p.HasSomewhere(PermView) {
		return apperr.Forbidden("err.forbidden")
	}
	if f.Kind == "" {
		f.Kind = "sites"
	}
	ok := func(v string, list ...string) bool { return v == "" || slices.Contains(list, v) }
	if !slices.Contains(Kinds, f.Kind) || !ok(f.Missing, append([]string{"any", "none"}, Gaps...)...) || !ok(f.Personal, "yes", "no", "unknown") ||
		!ok(f.Data, append(slices.Concat(Data, Special), "special")...) || !ok(f.Legal, Legal...) || !ok(f.Review, "old") {
		return apperr.BadRequest("err.filter")
	}
	if len(f.Search) > 200 {
		return apperr.BadRequest("err.search")
	}
	return nil
}

func (f *Filter) fits(t *Thing) bool {
	e := t.Applies
	switch {
	case f.Missing == "any" && len(t.Missing) == 0, f.Missing == "none" && len(t.Missing) > 0,
		f.Missing != "" && f.Missing != "any" && f.Missing != "none" && !slices.Contains(t.Missing, f.Missing),
		f.Personal != "" && f.Personal != e.Personal && (f.Personal != "unknown" || e.Personal != ""),
		f.Data == "special" && !t.Special, f.Data != "" && f.Data != "special" && !slices.Contains(e.Data, f.Data),
		f.Legal != "" && !slices.Contains(e.Legal, f.Legal),
		f.Review != "" && t.Reviewed != nil && time.Since(*t.Reviewed) < Outdated,
		f.Contact < 0 && len(t.Responsible) > 0,
		f.Contact > 0 && !slices.ContainsFunc(t.Responsible, func(x Person) bool { return x.id == f.Contact }),
		f.List != 0 && !slices.Contains(t.lists, f.List), f.Network != 0 && !slices.Contains(t.nets, f.Network),
		f.Host != 0 && t.ID != f.Host && t.Kind == "hosts", f.Host != 0 && t.Host != nil && t.Host.ID != f.Host:
		return false
	}
	if f.Search == "" {
		return true
	}
	text := []string{t.Name, e.Purpose, e.Other, e.Retention}
	if t.Host != nil {
		text = append(text, t.Host.Name)
	}
	if t.Container != nil {
		text = append(text, t.Container.Name)
	}
	for _, x := range e.Processors {
		text = append(text, x.Name, x.Service)
	}
	for _, x := range t.Responsible {
		text = append(text, x.Name)
	}
	all := strings.ToLower(strings.Join(text, "\n"))
	return !slices.ContainsFunc(strings.Fields(strings.ToLower(f.Search)), func(w string) bool { return !strings.Contains(all, w) })
}

func (s *Service) find(ctx context.Context, p *auth.Principal, f *Filter) ([]Thing, error) {
	if err := f.check(p); err != nil {
		return nil, err
	}
	known, err := s.load(ctx, p, f.Host)
	if err != nil {
		return nil, err
	}
	list, err := s.things(ctx, known, f.Kind, 0)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(t Thing) bool { return !f.fits(&t) }), nil
}

// Page of the overview.
type Page struct {
	Items []Thing `json:"items"`
	Total int     `json:"total"`
	Page  int     `json:"page"`
	Limit int     `json:"limit"`
}

func (t *Thing) on() string {
	if t.Host != nil {
		return t.Host.Name
	}
	return t.Name
}

// List returns a page of what the person may see.
func (s *Service) List(ctx context.Context, p *auth.Principal, f Filter) (*Page, error) {
	name := func(a, b *Thing) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(strings.ToLower(a.on()), strings.ToLower(b.on())), cmp.Compare(a.ID, b.ID))
	}
	sorts := map[string]func(a, b *Thing) int{
		"": name, "name": name,
		"host":    func(a, b *Thing) int { return strings.Compare(strings.ToLower(a.on()), strings.ToLower(b.on())) },
		"missing": func(a, b *Thing) int { return cmp.Compare(len(a.Missing), len(b.Missing)) },
		"reviewed": func(a, b *Thing) int { // never comes before everything
			var x, y time.Time
			if a.Reviewed != nil {
				x = *a.Reviewed
			}
			if b.Reviewed != nil {
				y = *b.Reviewed
			}
			return x.Compare(y)
		},
	}
	by, down := strings.CutPrefix(f.Sort, "-")
	order, ok := sorts[by]
	if !ok {
		return nil, apperr.BadRequest("err.sort")
	}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Page < 1 {
		f.Page = 1
	}
	list, err := s.find(ctx, p, &f)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(list, func(a, b Thing) int {
		n := order(&a, &b)
		if down {
			n = -n
		}
		return cmp.Or(n, name(&a, &b))
	})
	from := min((f.Page-1)*f.Limit, len(list))
	return &Page{Items: list[from:min(from+f.Limit, len(list))], Total: len(list), Page: f.Page, Limit: f.Limit}, nil
}

// Shares counts what a filter finds by a property. Something can count for several values.
func (s *Service) Shares(ctx context.Context, p *auth.Principal, f Filter, by string) (*inventory.Shares, error) {
	if !slices.Contains([]string{"missing", "personal", "data", "legal", "network", "list"}, by) {
		return nil, apperr.BadRequest("err.filter")
	}
	list, err := s.find(ctx, p, &f)
	if err != nil {
		return nil, err
	}
	n, labels := map[string]int{}, map[string]string{}
	var names map[int64]string
	if by == "network" || by == "list" {
		if names, err = s.names(ctx, p, by); err != nil {
			return nil, err
		}
	}
	area := func(ids []int64) {
		for _, id := range ids {
			v := strconv.FormatInt(id, 10)
			n[v]++
			labels[v] = names[id]
		}
	}
	for i := range list {
		t := &list[i]
		switch by {
		case "missing":
			for _, g := range t.Missing {
				n[g]++
			}
			if len(t.Missing) == 0 {
				n["none"]++
			}
		case "personal":
			n[cmp.Or(t.Applies.Personal, "unknown")]++
		case "data":
			for _, d := range t.Applies.Data {
				n[d]++
			}
		case "legal":
			for _, d := range t.Applies.Legal {
				n[d]++
			}
		case "network":
			area(t.nets)
		case "list":
			area(t.lists)
		}
	}
	out := &inventory.Shares{Items: []inventory.Share{}, Total: len(list)}
	for v, c := range n {
		out.Items = append(out.Items, inventory.Share{Value: v, Label: labels[v], Count: c})
	}
	slices.SortFunc(out.Items, func(a, b inventory.Share) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Label, b.Label), strings.Compare(a.Value, b.Value))
	})
	if more := len(out.Items) - inventory.MaxShares; more > 0 {
		out.Items, out.More = out.Items[:inventory.MaxShares], more
	}
	return out, nil
}

func (s *Service) names(ctx context.Context, p *auth.Principal, by string) (map[int64]string, error) {
	sql := `SELECT l.id, l.name FROM host_lists l WHERE ` + inventory.ListsWith(p, PermView)
	if by == "network" {
		sql = `SELECT n.id, n.name FROM networks n WHERE ` + inventory.NetworksWith(p, PermView)
	}
	out := map[int64]string{}
	rows, err := s.Pool.Query(ctx, sql, inventory.Args(p, nil))
	if err != nil {
		return nil, err
	}
	var id int64
	var name string
	_, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error { out[id] = name; return nil })
	return out, err
}

// Areas are the lists and networks the person can filter by.
type Areas struct {
	Networks []Place `json:"networks"`
	Lists    []Place `json:"lists"`
}

// Areas needs no right for the inventory, unlike its own lists of them.
func (s *Service) Areas(ctx context.Context, p *auth.Principal) (*Areas, error) {
	if !p.HasSomewhere(PermView) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	out := &Areas{}
	for by, to := range map[string]*[]Place{"network": &out.Networks, "list": &out.Lists} {
		names, err := s.names(ctx, p, by)
		if err != nil {
			return nil, err
		}
		*to = []Place{}
		for id, name := range names {
			*to = append(*to, Place{Kind: by + "s", ID: id, Name: name})
		}
		slices.SortFunc(*to, func(a, b Place) int {
			return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
		})
	}
	return out, nil
}

// Detail is one place: what is entered here and, unless it is a list or network, what applies.
type Detail struct {
	Kind     string     `json:"kind"`
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	Own      Entry      `json:"own"`
	Reviewed *time.Time `json:"reviewed_at"` // null: nothing is entered here
	By       string     `json:"reviewed_by"`
	CanEdit  bool       `json:"can_edit"`
	Thing    *Thing     `json:"thing"`
}

// Detail returns one place, also something that is no longer found.
func (s *Service) Detail(ctx context.Context, p *auth.Principal, kind string, id int64) (*Detail, error) {
	if !p.HasSomewhere(PermView) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	if err := may(ctx, s.Pool, p, kind, id, false); err != nil {
		return nil, err
	}
	o, err := read(ctx, s.Pool, kind, id)
	if err != nil {
		return nil, err
	}
	k := inventory.Kinds[kind]
	out := &Detail{Kind: kind, ID: id, Own: o.Entry, Reviewed: o.reviewed, By: o.by}
	name, on := k.Alias()+`.name::text`, k.Alias()+`.host_id`
	switch kind {
	case "containers":
		name = k.Alias() + `.label`
	case "hosts":
		on = k.Alias() + `.id`
	case "lists", "networks":
		on = `0::bigint`
	}
	var host int64
	if err := s.Pool.QueryRow(ctx, `SELECT `+name+`, `+on+`, `+k.With(p, PermEdit)+` FROM `+k.Table()+` WHERE `+k.Alias()+`.id=@id`, inventory.Args(p, pgx.NamedArgs{"id": id})).Scan(&out.Name, &host, &out.CanEdit); err != nil {
		return nil, err
	}
	if host == 0 {
		return out, nil
	}
	f, err := s.load(ctx, p, host)
	if err != nil {
		return nil, err
	}
	list, err := s.things(ctx, f, kind, id)
	if err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, apperr.NotFound("err.not_found")
	}
	out.Thing = &list[0]
	return out, nil
}

const exportLimit = 100_000

// Export writes the overview of a filter as CSV.
func (s *Service) Export(ctx context.Context, inv *inventory.Service, p *auth.Principal, f Filter, sep rune, w io.Writer) error {
	f.Page, f.Limit = 1, exportLimit
	d, err := s.List(ctx, p, f)
	if err != nil {
		return err
	}
	l := words.For(p.Lang, p.TimeZone)
	all := func(list []string, prefix string) string {
		out := make([]string, len(list))
		for i, x := range list {
			out[i] = l.T(prefix + x)
		}
		return strings.Join(out, "; ")
	}
	table := [][]string{{l.T("privacy.name"), l.T("privacy.kind"), l.T("nav.host"), l.T("container.in"), l.T("host.lists"), l.T("nav.networks"), l.T("duty.technical"), l.T("duty.business"), l.T("duty.privacy"), l.T("privacy.personal"), l.T("privacy.data"),
		l.T("privacy.purpose"), l.T("privacy.legal"), l.T("privacy.retention"), l.T("privacy.processors"), l.T("privacy.missing"), l.T("privacy.conflicts"), l.T("privacy.reviewed")}}
	for i := range d.Items {
		t := &d.Items[i]
		e := t.Applies
		who := map[string][]string{}
		for _, x := range t.Responsible {
			who[x.Duty] = append(who[x.Duty], cmp.Or(x.Name, l.T("privacy.hidden")))
		}
		kinds := all(e.Data, "privacy.data_")
		if e.Other != "" {
			kinds = strings.TrimPrefix(kinds+"; "+e.Other, "; ")
		}
		processors := []string{}
		if e.Processing == "none" {
			processors = append(processors, l.T("privacy.processing_none"))
		}
		for _, x := range e.Processors {
			text := x.Name
			if x.Service != "" {
				text += " (" + x.Service + ")"
			}
			processors = append(processors, text+", "+l.T("privacy.contract")+": "+l.T("privacy.contract_"+x.Contract))
		}
		in := ""
		if t.Container != nil {
			in = t.Container.Name
		}
		table = append(table, []string{t.Name, l.T("privacy.kind_" + t.Kind), t.on(), in, strings.Join(t.Lists, "; "), strings.Join(t.Networks, "; "), strings.Join(who["technical"], "; "), strings.Join(who["business"], "; "), strings.Join(who["privacy"], "; "),
			l.T("privacy.personal_" + cmp.Or(e.Personal, "unknown")), kinds, e.Purpose, all(e.Legal, "privacy.legal_"), e.Retention, strings.Join(processors, "; "), all(t.Missing, "privacy.missing_"), all(t.Conflicts, "privacy.field_"), inventory.Stamp(p, t.Reviewed)})
	}
	if err := inv.Exported(ctx, p, "privacy", len(d.Items)); err != nil {
		return err
	}
	return inventory.WriteCSV(w, sep, table)
}
