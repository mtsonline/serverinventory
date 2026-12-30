package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/privacy"
)

// What a suggestion can be about.
var What = []string{"contact", "purpose", "legal", "retention", "processor", "subjects", "recipient", "measures", "comment", "created", "changed"}

// At is where a suggestion stands.
type At struct {
	Source   string    `json:"source"` // name of the source; empty: a visit of the website
	File     string    `json:"file"`
	Line     int       `json:"line"`
	Excerpt  string    `json:"excerpt"` // empty when the person may not see who is responsible
	Verified bool      `json:"verified"`
	Model    bool      `json:"model"` // found by the language model, not by a rule
	Seen     time.Time `json:"seen_at"`
}

// Suggestion is a statement a person can accept or refuse.
type Suggestion struct {
	ID      int64      `json:"id"`
	Kind    string     `json:"kind"` // hosts, sites
	Thing   int64      `json:"thing_id"`
	Name    string     `json:"name"`
	HostID  int64      `json:"host_id"`
	Host    string     `json:"host"`
	What    string     `json:"what"`
	Value   Value      `json:"value"`
	Now     string     `json:"now"` // what is entered so far and would be replaced
	State   string     `json:"state"`
	By      string     `json:"decided_by"`
	Decided *time.Time `json:"decided_at"`
	Created time.Time  `json:"created_at"`
	Places  []At       `json:"places"`
	Can     bool       `json:"can_decide"`
}

const (
	things = `suggestions g LEFT JOIN sites s ON s.id=g.site_id JOIN hosts h ON h.id=coalesce(g.host_id, s.host_id)`
	from   = things + ` LEFT JOIN privacy v ON v.site_id=g.site_id OR v.host_id=g.host_id`
	order  = ` ORDER BY coalesce(s.name, h.name::text), h.name, g.site_id, array_position(ARRAY['contact','purpose','legal','retention','processor','subjects','recipient','measures','comment','created','changed'], g.what), g.id`
)

// seen: who is responsible is shown only to those who may see contacts.
func seen(p *auth.Principal) string {
	return `h.deleted_at IS NULL AND (s.id IS NULL OR s.gone_at IS NULL) AND ` + inventory.HostsWith(p, inventory.PermView) +
		` AND (g.what <> 'contact' OR ` + inventory.HostsWith(p, inventory.PermContactsRead) + `)`
}

// deciding needs the same rights as entering it by hand.
func deciding(p *auth.Principal) string {
	return `CASE g.what WHEN 'contact' THEN ` + inventory.HostsWith(p, inventory.PermEdit) + ` WHEN 'comment' THEN ` + inventory.HostsWith(p, inventory.PermComment) + ` WHEN 'created' THEN ` + inventory.HostsWith(p, inventory.PermComment) + ` WHEN 'changed' THEN ` + inventory.HostsWith(p, inventory.PermComment) +
		` ELSE ` + inventory.HostsWith(p, privacy.PermEdit) + ` END`
}

func cols(p *auth.Principal) string {
	return `g.id, CASE WHEN g.site_id IS NULL THEN 'hosts' ELSE 'sites' END, coalesce(g.site_id, g.host_id), coalesce(s.name, h.name::text), h.id, h.name::text, g.what, g.value,
	CASE WHEN NOT ` + inventory.HostsWith(p, privacy.PermView) + ` THEN '' WHEN g.what='purpose' THEN v.purpose WHEN g.what='retention' THEN v.retention WHEN g.what='legal' THEN array_to_string(v.legal, ',')
		WHEN g.what='processor' THEN CASE v.processing WHEN 'none' THEN 'none' WHEN 'some' THEN (SELECT string_agg(x->>'name', ', ') FROM jsonb_array_elements(v.processors) x) END
		WHEN g.what='subjects' THEN v.subjects_other WHEN g.what='measures' THEN v.measures_other WHEN g.what='recipient' THEN CASE v.disclosure WHEN 'none' THEN 'none' WHEN 'some' THEN array_to_string(v.recipients, ', ') END END,
	g.state, coalesce((SELECT name FROM users WHERE id=g.decided_by), ''), g.decided_at, g.created_at,
	coalesce((SELECT json_agg(json_build_object('source', coalesce(q.name, ''), 'file', p.file, 'line', p.line, 'excerpt', CASE WHEN ` + inventory.HostsWith(p, inventory.PermContactsRead) + ` THEN p.excerpt ELSE '' END,
		'verified', p.verified, 'model', p.model, 'seen_at', p.seen_at) ORDER BY q.name NULLS FIRST, p.file, p.line) FROM (SELECT * FROM suggestion_places WHERE suggestion_id=g.id ORDER BY id LIMIT 20) p LEFT JOIN sources q ON q.id=p.source_id), '[]'), ` + deciding(p)
}

func scanSuggestion(r pgx.CollectableRow) (Suggestion, error) {
	var g Suggestion
	var now *string
	err := r.Scan(&g.ID, &g.Kind, &g.Thing, &g.Name, &g.HostID, &g.Host, &g.What, &g.Value, &now, &g.State, &g.By, &g.Decided, &g.Created, &g.Places, &g.Can)
	if now != nil {
		g.Now = *now
	}
	return g, err
}

// Filter of suggestions.
type Filter struct {
	State  string // "": open
	What   string
	Search string
	Host   int64 // also for its websites
	Site   int64
	Source int64
	List   int64
	Net    int64
	Page   int
	Limit  int
}

// Page of suggestions.
type Page struct {
	Suggestions []Suggestion `json:"suggestions"`
	Total       int          `json:"total"`
	Page        int          `json:"page"`
	Limit       int          `json:"limit"`
}

func (f Filter) where(p *auth.Principal) (string, pgx.NamedArgs, error) {
	if f.State == "" {
		f.State = "open"
	}
	if !slices.Contains([]string{"open", "accepted", "dismissed"}, f.State) || f.What != "" && !slices.Contains(What, f.What) || len(f.Search) > 200 {
		return "", nil, apperr.BadRequest("err.filter")
	}
	c := []string{seen(p), `g.state=@state`}
	a := pgx.NamedArgs{"state": f.State}
	for i, w := range strings.Fields(strings.ToLower(f.Search)) {
		k := "q" + strconv.Itoa(i)
		a[k] = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(w) + "%"
		c = append(c, `lower(concat_ws(' ', s.name, h.name::text, g.value->>'name', g.value->>'email', g.value->>'text') COLLATE "default") LIKE @`+k)
	}
	for _, x := range []struct {
		id   int64
		name string
		cond string
	}{{f.Host, "host", `(g.host_id=@host OR g.site_id IN (SELECT id FROM sites WHERE host_id=@host))`}, {f.Site, "site", `g.site_id=@site`}, {f.Source, "source", `EXISTS (SELECT 1 FROM suggestion_places p WHERE p.suggestion_id=g.id AND p.source_id=@source)`},
		{f.List, "list", `h.id IN (SELECT host_id FROM host_list_members WHERE list_id=@list)`}, {f.Net, "network", `h.ip <<= (SELECT cidr::inet FROM networks WHERE id=@network)`}} {
		if x.id != 0 {
			a[x.name] = x.id
			c = append(c, x.cond)
		}
	}
	if f.What != "" {
		a["what"] = f.What
		c = append(c, `g.what=@what`)
	}
	if f.Host == 0 && f.Site == 0 { // those for test systems are only on their own page
		c = append(c, `NOT CASE WHEN g.site_id IS NULL THEN `+inventory.TestSystem("hosts", "h")+` ELSE `+inventory.TestSystem("sites", "s")+` END`)
	}
	return strings.Join(c, " AND "), inventory.Args(p, a), nil
}

// List returns the suggestions a person sees, those for one thing together.
func (s *Service) List(ctx context.Context, p *auth.Principal, f Filter) (*Page, error) {
	if p == nil {
		return nil, apperr.Unauthorized("err.login_needed")
	}
	if !p.HasSomewhere(inventory.PermView) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	where, a, err := f.where(p)
	if err != nil {
		return nil, err
	}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Page < 1 {
		f.Page = 1
	}
	out := &Page{Page: f.Page, Limit: f.Limit}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM `+things+` WHERE `+where, a).Scan(&out.Total); err != nil {
		return nil, err
	}
	a["offset"], a["limit"] = (f.Page-1)*f.Limit, f.Limit
	// which ones first, then all about these few
	rows, err := s.Pool.Query(ctx, `SELECT `+cols(p)+` FROM `+from+` WHERE g.id = ANY(ARRAY(SELECT g.id FROM `+things+` WHERE `+where+order+` LIMIT @limit OFFSET @offset))`+order, a)
	if err != nil {
		return nil, err
	}
	out.Suggestions, err = pgx.CollectRows(rows, scanSuggestion)
	if out.Suggestions == nil {
		out.Suggestions = []Suggestion{}
	}
	return out, err
}

func (s *Service) suggestion(ctx context.Context, q db.Querier, p *auth.Principal, id int64) (*Suggestion, error) {
	rows, err := q.Query(ctx, `SELECT `+cols(p)+` FROM `+from+` WHERE g.id=@id AND `+seen(p), inventory.Args(p, pgx.NamedArgs{"id": id}))
	if err != nil {
		return nil, err
	}
	g, err := pgx.CollectExactlyOneRow(rows, scanSuggestion)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	return &g, err
}

// Decision about one or several suggestions.
type Decision struct {
	IDs     []int64 `json:"ids"`
	Action  string  `json:"action"`     // accept, dismiss, reopen
	Value   *Value  `json:"value"`      // accept: with these changes, for a single one
	Contact *int64  `json:"contact_id"` // accept: this contact is meant, for a single one
	Replace bool    `json:"replace"`    // accept: also where something else is entered
}

// Decided says what became of them.
type Decided struct {
	Done []int64 `json:"done"`
	Left []int64 `json:"left"` // something else is entered there, or it is not clear which contact is meant
}

var errLeft = errors.New("needs a look")

// Decide accepts or refuses suggestions. What does not fit without a closer
// look is left open and named.
func (s *Service) Decide(ctx context.Context, p *auth.Principal, in Decision) (*Decided, error) {
	if p == nil {
		return nil, apperr.Unauthorized("err.login_needed")
	}
	if len(in.IDs) == 0 || len(in.IDs) > 200 || !slices.Contains([]string{"accept", "dismiss", "reopen"}, in.Action) || (in.Value != nil || in.Contact != nil) && (len(in.IDs) != 1 || in.Action != "accept") {
		return nil, apperr.BadRequest("err.bulk")
	}
	out := &Decided{Done: []int64{}, Left: []int64{}}
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, id := range slices.Compact(slices.Sorted(slices.Values(in.IDs))) { // always in the same order: no deadlocks
			var state string
			if err := tx.QueryRow(ctx, `SELECT state FROM suggestions WHERE id=$1 FOR UPDATE`, id).Scan(&state); errors.Is(err, pgx.ErrNoRows) {
				return apperr.NotFound("err.not_found")
			} else if err != nil {
				return err
			}
			g, err := s.suggestion(ctx, tx, p, id)
			if err != nil {
				return err
			}
			if !g.Can {
				return apperr.Forbidden("err.forbidden")
			}
			if (in.Action == "reopen") != (state == "dismissed") || state == "accepted" {
				return apperr.Conflict("err.suggestion_decided")
			}
			to := map[string]string{"accept": "accepted", "dismiss": "dismissed", "reopen": "open"}[in.Action]
			if in.Action == "accept" {
				err := db.Tx(db.Within(ctx, tx), s.Pool, func(inner pgx.Tx) error { return s.enter(db.Within(ctx, inner), inner, p, g, in) })
				if errors.Is(err, errLeft) {
					out.Left = append(out.Left, id)
					continue
				}
				if err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE suggestions SET state=$2, decided_by=CASE WHEN $2='open' THEN NULL ELSE $3::bigint END, decided_at=CASE WHEN $2='open' THEN NULL ELSE now() END WHERE id=$1`, id, to, p.UserID); err != nil {
				return err
			}
			value, err := json.Marshal(g.Value)
			if err != nil {
				return err
			}
			if err := audit.Log(ctx, tx, p.UserID, "suggestion."+in.Action, inventory.Entity(g.Kind), g.Thing, nil, map[string]any{"what": g.What, "value": json.RawMessage(value), "places": g.origin()}); err != nil {
				return err
			}
			out.Done = append(out.Done, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// origin names the places in one line.
func (g *Suggestion) origin() string {
	var out []string
	for _, a := range g.Places {
		if a.Source == "" {
			out = append(out, a.File)
		} else {
			out = append(out, fmt.Sprintf("%s, %s:%d", a.Source, a.File, a.Line))
		}
	}
	return cut(strings.Join(out, "; "), 500)
}

// enter does what a person would do by hand, with the same checks and the same rights.
func (s *Service) enter(ctx context.Context, tx pgx.Tx, p *auth.Principal, g *Suggestion, in Decision) error {
	v := g.Value
	if in.Value != nil {
		v = *in.Value
	}
	switch g.What {
	case "contact":
		id, err := s.contact(ctx, tx, p, g, v, in.Contact)
		if err != nil {
			return err
		}
		return s.Inventory.ChangeDuties(ctx, p, g.Kind, inventory.DutyChange{IDs: []int64{g.Thing}, Duty: v.Duty, ContactID: id})
	case "comment", "created", "changed": // a date with the words it stands with
		body := v.Text
		if o := g.origin(); o != "" {
			body += "\n\n[" + o + "]"
		}
		_, err := s.Inventory.AddComment(ctx, p, g.Kind, g.Thing, "", body)
		return err
	}
	d, err := privacy.Own(ctx, tx, g.Kind, g.Thing)
	if err != nil {
		return err
	}
	c := privacy.Change{IDs: []int64{g.Thing}, Entry: privacy.Entry{Purpose: v.Text, Retention: v.Text, Legal: v.Legal}}
	other := false
	switch g.What {
	case "purpose":
		c.Fields, other = []string{"purpose"}, d.Purpose != "" && d.Purpose != v.Text
	case "retention":
		c.Fields, other = []string{"retention"}, d.Retention != "" && d.Retention != v.Text
	case "legal":
		c.Fields, other = []string{"legal"}, len(d.Legal) > 0 && !slices.Equal(d.Legal, v.Legal)
	case "processor": // one more
		c.Fields, other = []string{"processing"}, d.Processing == "none"
		c.Entry.Processing, c.Entry.Processors = "some", d.Processors
		if !slices.ContainsFunc(d.Processors, func(x privacy.Processor) bool { return strings.EqualFold(x.Name, v.Name) }) {
			c.Entry.Processors = append(slices.Clone(d.Processors), privacy.Processor{Name: v.Name, Contract: "unknown"})
		}
	case "recipient": // one more; the same one twice becomes one
		c.Fields, other = []string{"recipients"}, d.Disclosure == "none"
		c.Entry.Disclosure, c.Entry.Recipients = "some", append(slices.Clone(d.Recipients), v.Name)
	case "subjects": // in words, next to what is chosen from the list
		c.Fields, other = []string{"subjects"}, d.SubjectsOther != "" && d.SubjectsOther != v.Text
		c.Entry.Subjects, c.Entry.SubjectsOther = d.Subjects, v.Text
	case "measures":
		c.Fields, other = []string{"measures"}, d.MeasuresOther != "" && d.MeasuresOther != v.Text
		c.Entry.Measures, c.Entry.MeasuresOther = d.Measures, v.Text
	}
	if other && !in.Replace {
		return errLeft
	}
	return s.Privacy.Save(ctx, p, g.Kind, c)
}

// contact finds who is meant, or enters a new contact.
func (s *Service) contact(ctx context.Context, tx pgx.Tx, p *auth.Principal, g *Suggestion, v Value, chosen *int64) (int64, error) {
	if chosen != nil && *chosen != 0 {
		return *chosen, nil
	}
	if chosen == nil {
		rows, err := tx.Query(ctx, `SELECT id FROM contacts WHERE CASE WHEN $1 <> '' THEN lower(email)=lower($1) ELSE lower(name)=lower($2) END ORDER BY id LIMIT 2`, v.Email, v.Name)
		if err != nil {
			return 0, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return 0, err
		}
		if len(ids) > 1 {
			return 0, errLeft
		}
		if len(ids) == 1 {
			return ids[0], nil
		}
	}
	kind := "person"
	if v.Unit {
		kind = "unit"
	}
	return s.Inventory.SaveContact(ctx, p, 0, inventory.ContactInput{Kind: kind, Name: v.Name, Email: v.Email, Phone: v.Phone, Note: g.origin()})
}

// VisitState is how the visit of a website went.
type VisitState struct {
	State    string     `json:"state"`    // see VisitStates
	Possible bool       `json:"possible"` // it is still there, not in a container and its name leads to a page
	Ready    bool       `json:"ready"`    // its server was checked and the website runs: it is certain who answers
	Wanted   bool       `json:"wanted"`   // visits are switched on for its server
	Pages    int        `json:"pages"`    // read the last time
	Tried    *time.Time `json:"tried_at"`
	Read     *time.Time `json:"read_at"` // the last time it worked
	Waiting  bool       `json:"waiting"` // asked for or running
	Can      bool       `json:"can_ask"`
}

// SiteVisit returns how the visit of a website went.
func (s *Service) SiteVisit(ctx context.Context, p *auth.Principal, site int64) (*VisitState, error) {
	if p == nil {
		return nil, apperr.Unauthorized("err.login_needed")
	}
	if err := inventory.May(ctx, s.Pool, p, "sites", site, inventory.PermView); err != nil {
		return nil, err
	}
	var v VisitState
	var host int64
	err := s.Pool.QueryRow(ctx, `SELECT s.host_id, coalesce(x.state, 'new'), coalesce(x.pages, 0), x.tried_at, x.read_at, coalesce(x.asked OR x.lease_until > now(), false),
		s.gone_at IS NULL AND s.container_id IS NULL AND s.name ~ `+Visitable+`, s.running IS DISTINCT FROM false AND coalesce(k.state IN ('ok', 'partial'), false), `+inventory.HostsWith(p, connect.PermCheck)+`
		FROM sites s JOIN hosts h ON h.id=s.host_id LEFT JOIN host_checks k ON k.host_id=h.id LEFT JOIN site_visits x ON x.site_id=s.id WHERE s.id=@id`, inventory.Args(p, pgx.NamedArgs{"id": site})).Scan(&host, &v.State, &v.Pages, &v.Tried, &v.Read, &v.Waiting, &v.Possible, &v.Ready, &v.Can)
	if err != nil {
		return nil, err
	}
	e, err := connect.Resolve(ctx, s.Pool, host)
	if err != nil {
		return nil, err
	}
	v.Wanted = e.Visit
	v.Can = v.Can && v.Possible && v.Ready && e.Visit
	return &v, nil
}

// Visitable names are domains, with a folder or without.
const Visitable = `'^[^*:/]+[.][^*:/]+(/|$)'`

// AskVisit has a website visited as soon as the collector has time, also when
// somebody is responsible for it.
func (s *Service) AskVisit(ctx context.Context, p *auth.Principal, site int64) error {
	v, err := s.SiteVisit(ctx, p, site)
	if err != nil {
		return err
	}
	if !v.Wanted {
		return apperr.Conflict("err.visit_off")
	}
	if v.Possible && !v.Ready {
		return apperr.Conflict("err.visit_not_ready")
	}
	if !v.Can {
		return apperr.Forbidden("err.forbidden")
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO site_visits (site_id, asked) VALUES ($1, true) ON CONFLICT (site_id) DO UPDATE SET asked=true, next_at=now()`, site)
	return err
}
