package privacy

import (
	"cmp"
	"context"
	"io"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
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
var Gaps = []string{"responsible", "personal", "subjects", "data", "purpose", "legal", "retention", "processing", "contract", "recipients", "transfer", "safeguard", "measures"}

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

// Applied is what applies to a thing: per field the most precise place that
// says something. Things on a server for which nothing closer is stated share one.
type Applied struct {
	Applies     Entry            `json:"applies"`
	From        map[string]Place `json:"from"`      // by field
	Conflicts   []string         `json:"conflicts"` // fields for which two lists say different things
	Missing     []string         `json:"missing"`
	Special     bool             `json:"special"` // data of Art. 9 or 10 GDPR
	Responsible []Person         `json:"responsible"`
	from        [10]*Place       // as in applying
	oldest      *time.Time       // when the places it comes from were reviewed
}

// Thing is a website, application, container or server with what applies to it.
type Thing struct {
	*Applied
	Kind        string         `json:"kind"`
	ID          int64          `json:"id"`
	Name        string         `json:"name"`
	What        string         `json:"what"`      // kind of a website
	Host        *inventory.Ref `json:"host"`      // null: it is the server
	Container   *inventory.Ref `json:"container"` // it runs inside
	Lists       []string       `json:"lists"`
	Networks    []string       `json:"networks"`
	Reviewed    *time.Time     `json:"reviewed_at"` // here, or the oldest of the places it comes from
	Gone        *time.Time     `json:"gone_at"`     // no longer found on the server; only its own page still shows it
	CanEdit     bool           `json:"can_edit"`
	Test        bool           `json:"test"` // a test system: only shown when asked for
	lists, nets []int64
	on          int64  // the server
	low, lowOn  string // the names to sort by
	times       int    // for the records: so many that are the same
}

// show writes the places as they are sent.
func (t *Applied) show() {
	t.From = map[string]Place{}
	for i, x := range t.from {
		if x != nil {
			t.From[applying[i]] = *x
		}
	}
}

// places are the kinds something can be entered for.
var places = []string{"sites", "apps", "containers", "hosts", "lists", "networks"}

type key struct {
	kind string
	id   int64
}

type host struct {
	name     string
	ip       *netip.Addr
	contacts bool // the person may see who is responsible
	edit     bool
	test     bool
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
	nets    map[netip.Prefix]area
	sizes   []int             // of the networks, the smallest network first
	netName map[int64]string  // '' = not visible
	grounds map[int64]*ground // worked out so far, see fillAll
	records bool              // the overview is used as the records of processing activities, which need more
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

// load reads the facts for all visible servers, or only one of them; kind: what will be filled in, ” for all.
func (s *Service) load(ctx context.Context, p *auth.Principal, kind string, only int64) (*facts, error) {
	f := &facts{hosts: map[int64]host{}, entries: map[key]*own{}, duties: map[key][]Person{}, lists: map[int64]string{}, members: map[int64][]int64{}, nets: map[netip.Prefix]area{}, netName: map[int64]string{}}
	a := inventory.Args(p, pgx.NamedArgs{"only": only})
	b := &pgx.Batch{}
	collect(b, `SELECT h.id, h.name::text, h.ip, `+inventory.HostsWith(p, inventory.PermContactsRead)+`, `+inventory.HostsWith(p, PermEdit)+`, h.test FROM hosts h WHERE `+visible(p), a, func(r pgx.Rows) error {
		var id int64
		var h host
		err := r.Scan(&id, &h.name, &h.ip, &h.contacts, &h.edit, &h.test)
		f.hosts[id] = h
		return err
	})
	// where a row stands; the first two are by far the most
	place := func(t string) string {
		sql, ids := `CASE`, []string{}
		for i, kind := range places {
			column := t + inventory.Kinds[kind].Column()
			sql, ids = sql+` WHEN `+column+` IS NOT NULL THEN `+strconv.Itoa(i), append(ids, column)
		}
		return sql + ` END, coalesce(` + strings.Join(ids, `, `) + `)`
	}
	// of what is on a server only the kind that is asked for, and what it runs in
	need := `num_nonnulls(host_id, list_id, network_id, container_id) > 0`
	switch kind {
	case "sites", "apps":
		need += ` OR ` + inventory.Kinds[kind].Column() + ` IS NOT NULL`
	case "":
		need = `true`
	}
	var block []own
	said := &pgx.Batch{} // by far the most rows: read at the same time as the rest
	collect(said, `SELECT `+place(``)+`, `+quickCols+` FROM privacy WHERE `+need, nil, func(r pgx.Rows) error {
		var at int
		var id int64
		if len(block) == 0 {
			block = make([]own, 256)
		}
		o := &block[0]
		block = block[1:]
		err := r.Scan(append([]any{&at, &id}, o.into()...)...)
		f.entries[key{places[at], id}] = o
		return err
	})
	collect(said, `SELECT `+place(`d.`)+`, d.duty, c.id, c.name, c.email, c.phone FROM duties d JOIN contacts c ON c.id=d.contact_id WHERE `+need+` ORDER BY array_position(ARRAY['technical', 'business', 'privacy'], d.duty), lower(c.name), c.id`, nil, func(r pgx.Rows) error {
		var at int
		var id int64
		var x Person
		err := r.Scan(&at, &id, &x.Duty, &x.id, &x.Name, &x.Email, &x.Phone)
		k := key{places[at], id}
		f.duties[k] = append(f.duties[k], x)
		return err
	})
	collect(b, `SELECT l.id, CASE WHEN `+inventory.ListsWith(p, PermView)+` THEN l.name ELSE '' END FROM host_lists l`, a, func(r pgx.Rows) error {
		var id int64
		var name string
		err := r.Scan(&id, &name)
		f.lists[id] = name
		return err
	})
	collect(b, `SELECT m.host_id, m.list_id FROM host_list_members m JOIN hosts h ON h.id=m.host_id WHERE `+visible(p)+` ORDER BY m.list_id`, a, func(r pgx.Rows) error {
		var h, l int64
		err := r.Scan(&h, &l)
		f.members[h] = append(f.members[h], l)
		return err
	})
	collect(b, `SELECT n.id, CASE WHEN `+inventory.NetworksWith(p, PermView)+` THEN n.name ELSE '' END, n.cidr FROM networks n ORDER BY masklen(n.cidr) DESC`, a, func(r pgx.Rows) error {
		var n area
		err := r.Scan(&n.id, &n.name, &n.cidr)
		f.nets[n.cidr], f.netName[n.id] = n, n.name
		if !slices.Contains(f.sizes, n.cidr.Bits()) {
			f.sizes = append(f.sizes, n.cidr.Bits())
		}
		return err
	})
	collect(b, `SELECT register FROM settings`, nil, func(r pgx.Rows) error { return r.Scan(&f.records) })
	var failed, failed2 error
	var both sync.WaitGroup
	both.Go(func() { failed = s.Pool.SendBatch(ctx, b).Close() })
	both.Go(func() { failed2 = s.Pool.SendBatch(ctx, said).Close() })
	both.Wait()
	return f, cmp.Or(failed, failed2)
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
		out.Name = f.netName[k.id]
	}
	return out
}

// answer is what the places say about one field.
type answer struct {
	entry    *Entry // nil: nothing, or two lists disagree
	from     *Place
	conflict bool
	oldest   *time.Time // when the places that count were reviewed
}

// ground is what applies to everything on a server, unless it is stated more precisely.
type ground struct {
	fields          []answer   // as in applying
	duties          [][]Person // as in inventory.Duties
	Lists, Networks []string   // the visible ones
	lists, nets     []int64
	plain           *Applied // what applies to everything on it for which nothing closer is stated
}

// applying are the fields that are handed on to what is inside.
var applying = Fields[:slices.Index(Fields, "note")]

// spot is a place where something is stated.
type spot struct {
	at    key
	entry *own
	duty  []Person
}

// rank are places that count the same.
type rank []spot

// rank looks up what is stated at these places.
func (f *facts) rank(ranks []rank, places ...key) []rank {
	var r rank
	for _, k := range places {
		if o, d := f.entries[k], f.duties[k]; o != nil || len(d) > 0 {
			r = append(r, spot{k, o, d})
		}
	}
	if len(r) == 0 {
		return ranks
	}
	return append(ranks, r)
}

// first goes from the most precise places to the widest.
func (f *facts) first(ranks []rank, field string) (out answer) {
	for _, r := range ranks {
		for _, x := range r {
			if x.entry == nil || !x.entry.says(field) {
				continue
			}
			if out.oldest == nil || x.entry.reviewed.Before(*out.oldest) {
				out.oldest = x.entry.reviewed
			}
			if out.entry == nil {
				out.entry, out.from = &x.entry.Entry, new(f.place(x.at))
			} else if !out.entry.same(&x.entry.Entry, field) { // neither applies
				return answer{conflict: true, oldest: out.oldest}
			}
		}
		if out.entry != nil {
			break
		}
	}
	return out
}

// firstOn names those responsible in the same order.
func (f *facts) firstOn(ranks []rank, duty string, contacts bool) (out []Person) {
	for _, r := range ranks {
		for _, at := range r {
			for _, x := range at.duty {
				if x.Duty != duty || slices.ContainsFunc(out, func(o Person) bool { return o.id == x.id }) {
					continue
				}
				x.From = f.place(at.at)
				if !contacts { // several people nobody may see are one line
					if x = (Person{Duty: duty, From: x.From}); len(out) > 0 {
						continue
					}
				}
				out = append(out, x)
			}
		}
		if len(out) > 0 {
			break
		}
	}
	return out
}

// ground works out what applies to a server, once for all that runs on it.
func (f *facts) ground(on int64) *ground {
	if g := f.grounds[on]; g != nil {
		return g
	}
	h, g := f.hosts[on], &ground{Lists: []string{}, Networks: []string{}}
	var lists []key
	for _, l := range f.members[on] {
		lists = append(lists, key{"lists", l})
		if name := f.lists[l]; name != "" {
			g.lists, g.Lists = append(g.lists, l), append(g.Lists, name)
		}
	}
	slices.Sort(g.Lists)
	ranks := f.rank(f.rank(nil, key{"hosts", on}), lists...)
	if h.ip != nil {
		for _, bits := range f.sizes { // the smallest network first
			prefix, err := h.ip.Prefix(bits)
			n, ok := f.nets[prefix]
			if err != nil || !ok {
				continue
			}
			ranks = f.rank(ranks, key{"networks", n.id})
			if n.name != "" {
				g.nets, g.Networks = append(g.nets, n.id), append(g.Networks, n.name)
			}
		}
	}
	for _, field := range applying {
		g.fields = append(g.fields, f.first(ranks, field))
	}
	for _, duty := range inventory.Duties {
		g.duties = append(g.duties, f.firstOn(ranks, duty, h.contacts))
	}
	f.grounds[on] = g
	return g
}

// fill works out what applies to a thing.
func (f *facts) fill(t *Thing, on int64) {
	h, g := f.hosts[on], f.ground(on)
	t.CanEdit, t.Lists, t.Networks, t.lists, t.nets = h.edit, g.Lists, g.Networks, g.lists, g.nets
	var closer []rank
	if t.Kind != "hosts" {
		closer = f.rank(closer, key{t.Kind, t.ID})
	}
	if t.Container != nil {
		closer = f.rank(closer, key{"containers", t.Container.ID})
	}
	switch {
	case len(closer) > 0:
		t.Applied = f.work(closer, h, g)
	case g.plain == nil:
		g.plain = f.work(nil, h, g)
		fallthrough
	default:
		t.Applied = g.plain
	}
	t.Reviewed = t.oldest
	if o := f.entries[key{t.Kind, t.ID}]; o != nil {
		t.Reviewed = o.reviewed
	}
}

// work goes through the fields: the closer places first, then what applies to the server.
func (f *facts) work(closer []rank, h host, g *ground) *Applied {
	t := &Applied{}
	t.Applies = blank()
	t.Conflicts, t.Missing, t.Responsible = []string{}, []string{}, []Person{}
	for i, field := range applying {
		a := f.first(closer, field)
		if a.entry == nil && !a.conflict {
			a = g.fields[i]
		}
		if a.oldest != nil && (t.oldest == nil || a.oldest.Before(*t.oldest)) {
			t.oldest = a.oldest
		}
		if a.conflict {
			t.Conflicts = append(t.Conflicts, field)
		} else if a.entry != nil {
			t.Applies.take(*a.entry, applying[i:i+1])
			t.from[i] = a.from
		}
	}
	t.Applies.fillIn()
	for i, duty := range inventory.Duties {
		people := f.firstOn(closer, duty, h.contacts)
		if people == nil {
			people = g.duties[i]
		}
		t.Responsible = append(t.Responsible, people...)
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
		gap(f.records && !e.says("subjects"), "subjects")
		gap(len(e.Data) == 0 && e.Other == "", "data")
		gap(e.Purpose == "", "purpose")
		gap(len(e.Legal) == 0, "legal")
		gap(e.Retention == "", "retention")
		gap(e.Processing == "", "processing")
		gap(slices.ContainsFunc(e.Processors, func(x Processor) bool { return x.Contract != "yes" }), "contract")
		if f.records {
			gap(e.Disclosure == "", "recipients")
			gap(e.Transfer == "", "transfer")
			gap(slices.ContainsFunc(e.Transfers, func(x Transfer) bool { return x.Basis == "unknown" }), "safeguard")
			gap(!e.says("measures"), "measures")
		}
	}
	t.Special = slices.ContainsFunc(e.Data, func(x string) bool { return slices.Contains(Special, x) })
	return t
}

// things returns those of a kind on the visible servers with what applies;
// only: on this server (0: all), id: only this one (0: all that are there).
func (s *Service) things(ctx context.Context, p *auth.Principal, kind string, only, id int64) ([]*Thing, error) {
	var f *facts
	var list []*Thing
	var failed, failed2 error
	var both sync.WaitGroup // at the same time: with thousands of servers it takes half the time
	both.Go(func() { f, failed = s.load(ctx, p, kind, only) })
	both.Go(func() { list, failed2 = s.read(ctx, p, kind, only, id) })
	both.Wait()
	if err := cmp.Or(failed, failed2); err != nil {
		return nil, err
	}
	if kind == "hosts" {
		for on, h := range f.hosts {
			list = append(list, &Thing{Kind: kind, ID: on, Name: h.name, on: on, Test: h.test})
		}
	}
	list = slices.DeleteFunc(list, func(t *Thing) bool { _, ok := f.hosts[t.on]; return !ok }) // rights may have changed in between
	refs := map[int64]*inventory.Ref{}
	for _, t := range list {
		if kind != "hosts" {
			if refs[t.on] == nil {
				refs[t.on] = &inventory.Ref{ID: t.on, Name: f.hosts[t.on].name}
			}
			t.Host = refs[t.on]
		}
	}
	f.fillAll(list)
	return list, nil
}

// fillAll shares the work between processors: what is on one server is done by one of them.
func (f *facts) fillAll(list []*Thing) {
	n := int64(min(runtime.GOMAXPROCS(0), 8))
	if len(list) < 1000 {
		n = 1
	}
	var all sync.WaitGroup
	for i := range n {
		all.Go(func() {
			own := *f
			own.grounds = map[int64]*ground{}
			for _, t := range list {
				if t.on%n == i {
					own.fill(t, t.on)
				}
			}
		})
	}
	all.Wait()
}

// read reads the things themselves; servers are among the facts.
func (s *Service) read(ctx context.Context, p *auth.Principal, kind string, only, id int64) ([]*Thing, error) {
	if kind == "hosts" {
		return nil, nil
	}
	k := inventory.Kinds[kind]
	cols := map[string]string{"sites": `w.name, w.kind, w.container_id, c.label`, "apps": `a.name, '', a.container_id, c.label`, "containers": `ct.label, '', NULL::bigint, NULL`}[kind]
	join := ` LEFT JOIN containers c ON c.id=` + k.Alias() + `.container_id`
	if kind == "containers" {
		join = ``
	}
	which := k.Alias() + `.gone_at IS NULL`
	if id != 0 {
		which = k.Alias() + `.id=@id`
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+k.Alias()+`.id, `+k.Alias()+`.host_id, `+k.Alias()+`.gone_at, `+inventory.TestSystem(kind, k.Alias())+`, `+cols+` FROM `+k.Table()+join+` WHERE `+which+
		` AND `+k.Alias()+`.host_id IN (SELECT h.id FROM hosts h WHERE `+visible(p)+`)`, inventory.Args(p, pgx.NamedArgs{"only": only, "id": id}))
	if err != nil {
		return nil, err
	}
	out, block := []*Thing{}, []Thing{}
	defer rows.Close()
	for rows.Next() {
		if len(block) == 0 {
			block = make([]Thing, 256) // tens of thousands, one by one, would keep the garbage collector busy
		}
		t := &block[0]
		block, t.Kind = block[1:], kind
		var in *int64
		var label *string
		if err := rows.Scan(&t.ID, &t.on, &t.Gone, &t.Test, &t.Name, &t.What, &in, &label); err != nil {
			return nil, err
		}
		if in != nil {
			t.Container = &inventory.Ref{ID: *in, Name: *label}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// visible: hosts h whose data protection details the person may see; @only narrows it to one.
func visible(p *auth.Principal) string {
	return `h.deleted_at IS NULL AND (@only = 0 OR h.id = @only) AND ` + inventory.HostsWith(p, PermView)
}

// Filter of the overview. Empty fields do not filter.
type Filter struct {
	Kind                string // sites, if empty
	Search              string
	Missing             string // one of Gaps, "any" or "none"
	Personal            string // yes, no, unknown
	Data                string // a kind of data, or "special"
	Subjects            string // a category of people
	Transfer            string // some, none, unknown
	Activity            string // key of a processing activity of the records
	Legal               string
	Review              string // old: not looked at for a year, or never
	Contact             int64  // responsible; -1: nobody is
	Network, List, Host int64
	Test                string // yes: only the test systems, which are left out otherwise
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
		!ok(f.Data, append(slices.Concat(Data, Special), "special")...) || !ok(f.Legal, Legal...) || !ok(f.Review, "old") || !ok(f.Test, "yes") ||
		!ok(f.Subjects, Subjects...) || !ok(f.Transfer, "some", "none", "unknown") || f.Activity != "" && !keyRE.MatchString(f.Activity) {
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
		f.Subjects != "" && !slices.Contains(e.Subjects, f.Subjects),
		f.Transfer != "" && f.Transfer != e.Transfer && (f.Transfer != "unknown" || e.Transfer != ""),
		f.Activity != "" && (e.Personal != "yes" || e.Purpose == "" || activityKey(e.Purpose) != f.Activity),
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
	text := []string{t.Name, e.Purpose, e.Other, e.Retention, e.SubjectsOther, e.MeasuresOther}
	text = append(text, e.Recipients...)
	for _, x := range e.Transfers {
		text = append(text, x.Country, x.Recipient)
	}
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

// find leaves out the test systems, unless they are what is asked for.
func (s *Service) find(ctx context.Context, p *auth.Principal, f *Filter) ([]*Thing, error) {
	if err := f.check(p); err != nil {
		return nil, err
	}
	list, err := s.things(ctx, p, f.Kind, f.Host, 0)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(t *Thing) bool { return t.Test != (f.Test == "yes") || !f.fits(t) }), nil
}

// Page of the overview.
type Page struct {
	Items []*Thing `json:"items"`
	Total int      `json:"total"`
	Page  int      `json:"page"`
	Limit int      `json:"limit"`
}

// sortTop puts the first n in order; the rest stays behind them in any order.
// A page of tens of thousands does not need all of them sorted.
func sortTop(list []*Thing, n int, order func(a, b *Thing) int) {
	if n > len(list)/8 {
		slices.SortFunc(list, order)
		return
	}
	if n == 0 {
		return
	}
	top := list[:n]
	slices.SortFunc(top, order)
	for i := n; i < len(list); i++ {
		if x := list[i]; order(x, top[n-1]) < 0 {
			at, _ := slices.BinarySearchFunc(top, x, order)
			list[i] = top[n-1]
			copy(top[at+1:], top[at:n-1])
			top[at] = x
		}
	}
}

func (t *Thing) onName() string {
	if t.Host != nil {
		return t.Host.Name
	}
	return t.Name
}

// List returns a page of what the person may see.
func (s *Service) List(ctx context.Context, p *auth.Principal, f Filter) (*Page, error) {
	name := func(a, b *Thing) int {
		return cmp.Or(strings.Compare(a.low, b.low), strings.Compare(a.lowOn, b.lowOn), cmp.Compare(a.ID, b.ID))
	}
	sorts := map[string]func(a, b *Thing) int{
		"": name, "name": name,
		"host":    func(a, b *Thing) int { return strings.Compare(a.lowOn, b.lowOn) },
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
	for _, t := range list {
		t.low, t.lowOn = strings.ToLower(t.Name), strings.ToLower(t.onName())
	}
	from := min((f.Page-1)*f.Limit, len(list))
	sortTop(list, min(from+f.Limit, len(list)), func(a, b *Thing) int {
		n := order(a, b)
		if down {
			n = -n
		}
		return cmp.Or(n, name(a, b))
	})
	list, n := list[from:min(from+f.Limit, len(list))], len(list)
	for _, t := range list {
		t.show()
	}
	return &Page{Items: list, Total: n, Page: f.Page, Limit: f.Limit}, nil
}

// Shares counts what a filter finds by a property. Something can count for several values.
func (s *Service) Shares(ctx context.Context, p *auth.Principal, f Filter, by string) (*inventory.Shares, error) {
	if !slices.Contains([]string{"missing", "personal", "subjects", "data", "legal", "transfer", "network", "list"}, by) {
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
	for _, t := range list {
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
		case "transfer":
			n[cmp.Or(t.Applies.Transfer, "unknown")]++
		case "subjects":
			for _, d := range t.Applies.Subjects {
				n[d]++
			}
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
	list, err := s.things(ctx, p, kind, host, id)
	if err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, apperr.NotFound("err.not_found")
	}
	list[0].show()
	out.Thing = list[0]
	return out, nil
}

const exportLimit = 100_000

// named writes what is chosen from a list and what was added in words.
func named(l words.Speaker, list []string, prefix, other string) string {
	out := make([]string, 0, len(list)+1)
	for _, x := range list {
		out = append(out, l.T(prefix+x))
	}
	if other != "" {
		out = append(out, other)
	}
	return strings.Join(out, "; ")
}

func processorsText(l words.Speaker, state string, list []Processor) string {
	if state == "none" {
		return l.T("privacy.processing_none")
	}
	out := []string{}
	for _, x := range list {
		text := x.Name
		if x.Service != "" {
			text += " (" + x.Service + ")"
		}
		out = append(out, text+", "+l.T("privacy.contract")+": "+l.T("privacy.contract_"+x.Contract))
	}
	return strings.Join(out, "; ")
}

func recipientsText(l words.Speaker, state string, list []string) string {
	if state == "none" {
		return l.T("privacy.recipients_none")
	}
	return strings.Join(list, "; ")
}

func transfersText(l words.Speaker, state string, list []Transfer) string {
	if state == "none" {
		return l.T("privacy.transfer_none")
	}
	out := []string{}
	for _, x := range list {
		text := x.Country
		if x.Recipient != "" {
			text += " (" + x.Recipient + ")"
		}
		out = append(out, text+", "+l.T("privacy.basis_"+x.Basis))
	}
	return strings.Join(out, "; ")
}

// Export writes the overview of a filter as CSV.
func (s *Service) Export(ctx context.Context, inv *inventory.Service, p *auth.Principal, f Filter, sep rune, w io.Writer) error {
	f.Page, f.Limit = 1, exportLimit
	d, err := s.List(ctx, p, f)
	if err != nil {
		return err
	}
	l := words.For(p.Lang, p.TimeZone)
	all := func(list []string, prefix string) string { return named(l, list, prefix, "") }
	table := [][]string{{l.T("privacy.name"), l.T("privacy.kind"), l.T("nav.host"), l.T("container.in"), l.T("host.lists"), l.T("nav.networks"), l.T("duty.technical"), l.T("duty.business"), l.T("duty.privacy"), l.T("privacy.personal"), l.T("privacy.subjects"), l.T("privacy.data"),
		l.T("privacy.purpose"), l.T("privacy.legal"), l.T("privacy.retention"), l.T("privacy.processors"), l.T("privacy.recipients"), l.T("privacy.transfer"), l.T("privacy.measures"), l.T("privacy.missing"), l.T("privacy.conflicts"), l.T("privacy.reviewed")}}
	for _, t := range d.Items {
		e := t.Applies
		who := map[string][]string{}
		for _, x := range t.Responsible {
			who[x.Duty] = append(who[x.Duty], cmp.Or(x.Name, l.T("privacy.hidden")))
		}
		in := ""
		if t.Container != nil {
			in = t.Container.Name
		}
		table = append(table, []string{t.Name, l.T("privacy.kind_" + t.Kind), t.onName(), in, strings.Join(t.Lists, "; "), strings.Join(t.Networks, "; "), strings.Join(who["technical"], "; "), strings.Join(who["business"], "; "), strings.Join(who["privacy"], "; "),
			l.T("privacy.personal_" + cmp.Or(e.Personal, "unknown")), named(l, e.Subjects, "privacy.subjects_", e.SubjectsOther), named(l, e.Data, "privacy.data_", e.Other), e.Purpose, all(e.Legal, "privacy.legal_"), e.Retention,
			processorsText(l, e.Processing, e.Processors), recipientsText(l, e.Disclosure, e.Recipients), transfersText(l, e.Transfer, e.Transfers), named(l, e.Measures, "privacy.measures_", e.MeasuresOther), all(t.Missing, "privacy.missing_"), all(t.Conflicts, "privacy.field_"), inventory.Stamp(p, t.Reviewed)})
	}
	if err := inv.Exported(ctx, p, "privacy", len(d.Items)); err != nil {
		return err
	}
	return inventory.WriteCSV(w, sep, table)
}
