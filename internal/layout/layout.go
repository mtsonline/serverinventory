// Package layout keeps how people see the inventory: saved views, the own
// arrangement of start page and menu, what admins preset for a person, a
// group, a role or everyone, and reports by mail. All of it only arranges
// what is shown; none of it gives a right.
package layout

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

// Service is the part for the web and the reports.
type Service struct {
	Pool *pgxpool.Pool
	Auth *auth.Service
	// BaseURL is the address of the app without a slash at the end, for the links.
	BaseURL string
	// Wake makes the sender of mails look for work at once.
	Wake func()
	// Check says whether a filter can be used for a kind; Rows reads the first
	// entries of it with the rights of the person. Both come from the web part, which knows the lists.
	Check func(ctx context.Context, p *auth.Principal, kind string, q url.Values) error
	Rows  func(ctx context.Context, p *auth.Principal, kind string, q url.Values, limit int) (*Rows, error)
}

// Kinds are the lists a view can be of.
var Kinds = []string{"hosts", "sites", "apps", "containers", "warnings", "updates", "changes", "calendar", "folders", "doors", "backups", "privacy", "history"}

// counted are the kinds that have a number of entries, divided those that can be divided by a property.
var (
	counted = []string{"hosts", "sites", "apps", "containers", "warnings", "updates", "folders", "doors", "backups", "privacy"}
	divided = []string{"hosts", "sites", "apps", "containers", "warnings", "folders", "doors", "backups", "privacy"}
)

// Pages are the pages of the menu that can be left out of it.
var Pages = []string{"search", "notices", "warnings", "maintenance", "history", "hosts", "sites", "apps", "containers", "updates", "changes", "calendar", "folders", "doors", "backups", "privacy", "register", "suggestions", "networks", "lists", "contacts", "found", "connections", "helpers", "outposts", "hostkeys", "sources"}

// Supplied is a view that comes with the app; its name is the text view.std_<key>.
type Supplied struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Query string `json:"query"`
}

// SuppliedViews in the order in which they are offered.
var SuppliedViews = []Supplied{
	{"warnings", "warnings", ""}, {"new", "warnings", "state=new"}, {"levels", "history", ""},
	{"hosts", "hosts", ""}, {"critical", "hosts", "level=critical"}, {"trouble", "hosts", "state=trouble"}, {"security", "hosts", "updates=security"}, {"ended", "hosts", "support=ended"},
	{"nobody", "hosts", "contact=none"}, {"no_network", "hosts", "network=none"},
	{"sites", "sites", ""}, {"certificates", "sites", "certificate=soon"}, {"apps", "apps", ""}, {"apps_ended", "apps", "support=ended"}, {"containers", "containers", ""},
	{"updates", "updates", ""}, {"changes", "changes", ""}, {"calendar", "calendar", "days=90"},
	{"folders", "folders", ""}, {"folders_changed", "folders", "state=changed"},
	{"doors", "doors", ""}, {"doors_open", "doors", "state=open"},
	{"backups", "backups", ""}, {"backups_bad", "backups", "state=bad"},
	{"privacy", "privacy", ""}, {"privacy_missing", "privacy", "missing=any"},
}

// Tile is a part of the start page.
type Tile struct {
	Type  string `json:"type"`            // number, list, share, history, levels, tasks
	View  string `json:"view,omitempty"`  // number of a view or key of a supplied one; levels and tasks have none
	Title string `json:"title,omitempty"` // empty: the name of the view
	By    string `json:"by,omitempty"`    // share: the property
	Rows  int    `json:"rows,omitempty"`  // list, share: how many
	Wide  bool   `json:"wide,omitempty"`  // over the whole width
}

// Look is how a list is shown.
type Look struct {
	View    string    `json:"view,omitempty"`    // table, cards
	Columns *[]string `json:"columns,omitempty"` // nil: as the app does
	Limit   int       `json:"limit,omitempty"`
}

// Settings are what a preset or a person decides; what is nil or empty is left open.
type Settings struct {
	Pages *[]string       `json:"pages,omitempty"` // in the menu
	Views *[]string       `json:"views,omitempty"` // views for everyone that are in the menu (presets only)
	Start string          `json:"start,omitempty"` // page:<name> or view:<ref>; "home": the overview
	Tiles *[]Tile         `json:"tiles,omitempty"`
	Looks map[string]Look `json:"looks,omitempty"` // by kind (presets only)
}

var (
	refRE    = regexp.MustCompile(`^(?:[1-9][0-9]{0,17}|[a-z][a-z_]{0,30})$`)
	columnRE = regexp.MustCompile(`^[a-z_]{1,30}$`)
)

// supplied finds a view of the app.
func supplied(key string) *Supplied {
	for i := range SuppliedViews {
		if SuppliedViews[i].Key == key {
			return &SuppliedViews[i]
		}
	}
	return nil
}

// refID is the number of a saved view, 0 for a supplied one.
func refID(ref string) int64 {
	id, err := strconv.ParseInt(ref, 10, 64)
	if err != nil {
		return 0
	}
	return id
}

const (
	maxTiles = 40
	maxQuery = 2000
)

func bad() error { return apperr.BadRequest("err.layout") }

// clean checks settings and brings them into one form. kinds has the views
// that may be used, by number. What old already has may stay, also when its
// view is gone since: otherwise nothing else could be changed any more.
func (s Settings) clean(kinds map[string]string, preset bool, old Settings) (Settings, error) {
	kindOf := func(ref string) string {
		if v := supplied(ref); v != nil {
			return v.Kind
		}
		return kinds[ref]
	}
	if !preset && (s.Views != nil || len(s.Looks) > 0) {
		return s, bad()
	}
	if s.Pages != nil {
		pages := []string{}
		for _, x := range Pages { // always in the order of the menu
			if slices.Contains(*s.Pages, x) {
				pages = append(pages, x)
			}
		}
		if len(pages) != len(*s.Pages) {
			return s, bad()
		}
		s.Pages = &pages
	}
	if s.Views != nil {
		views := []string{}
		for _, ref := range *s.Views {
			if refID(ref) == 0 || kinds[ref] == "" && (old.Views == nil || !slices.Contains(*old.Views, ref)) || slices.Contains(views, ref) {
				return s, bad()
			}
			views = append(views, ref)
		}
		s.Views = &views
	}
	if what, name, _ := strings.Cut(s.Start, ":"); s.Start != "" && s.Start != "home" && s.Start != old.Start {
		if !(what == "page" && slices.Contains(Pages, name) || what == "view" && kindOf(name) != "") {
			return s, bad()
		}
	}
	if s.Tiles != nil {
		if len(*s.Tiles) > maxTiles {
			return s, apperr.BadRequest("err.tiles")
		}
		tiles := []Tile{}
		for _, x := range *s.Tiles {
			var err error
			if x.Title, err = inventory.Line(x.Title, 100, true, "err.view_name"); err != nil {
				return s, err
			}
			kind := kindOf(x.View)
			kept := kind == "" && old.Tiles != nil && slices.ContainsFunc(*old.Tiles, func(o Tile) bool {
				return o.Type == x.Type && o.View == x.View && o.By == x.By && o.Rows == x.Rows
			})
			if !x.fits(kind) && !kept {
				return s, bad()
			}
			tiles = append(tiles, x)
		}
		s.Tiles = &tiles
	}
	for kind, l := range s.Looks {
		if !slices.Contains(Kinds, kind) || !l.valid() {
			return s, bad()
		}
	}
	return s, nil
}

// fits reports whether a tile can show a view of this kind ("": it has none).
func (x Tile) fits(kind string) bool {
	switch x.Type {
	case "levels", "tasks":
		return x.View == "" && x.By == "" && x.Rows == 0
	case "number":
		return slices.Contains(counted, kind) && x.By == "" && x.Rows == 0
	case "list":
		return kind != "" && kind != "history" && x.By == "" && x.Rows >= 1 && x.Rows <= 25
	case "share":
		return slices.Contains(divided, kind) && columnRE.MatchString(x.By) && x.Rows >= 1 && x.Rows <= 25
	case "history":
		return kind == "history" && x.By == "" && x.Rows == 0
	}
	return false
}

func (l Look) valid() bool {
	if !slices.Contains([]string{"", "table", "cards"}, l.View) || l.Limit != 0 && !slices.Contains(inventory.Limits, l.Limit) {
		return false
	}
	return l.Columns == nil || len(*l.Columns) <= 50 && !slices.ContainsFunc(*l.Columns, func(c string) bool { return !columnRE.MatchString(c) })
}

// Layout is what holds for a person in the end.
type Layout struct {
	Settings
	// Fixed names what the person cannot change: pages, start, tiles, and looks:<kind>.
	Fixed []string `json:"fixed"`
	// Own names what the person has arranged and what is in use.
	Own []string `json:"own"`
	// Saved are the views the person has, and those for everyone in the menu.
	Saved []View `json:"saved"`
	// Supplied are the views that come with the app.
	Supplied []Supplied `json:"supplied"`
}

// levels of a preset, the most precise first.
const (
	forUser = iota
	forGroup
	forRole
	forAll
)

// found is a preset that applies to the person, sorted by level and rank.
type found struct {
	level    int
	fixed    bool
	settings Settings
}

// resolve finds what holds: person before group before role before everyone.
// Pages and views of several groups (or roles) add up; of everything else
// the first one that decides it wins. What the person arranged comes before
// all of this, unless the preset that decides is fixed.
func resolve(presets []found, own Settings) Layout {
	l := Layout{Fixed: []string{}, Own: []string{}}
	l.Looks = map[string]Look{}
	union := func(get func(Settings) *[]string) (sum *[]string, fixed bool) {
		level := -1
		for _, p := range presets {
			v := get(p.settings)
			if v == nil || level >= 0 && p.level != level {
				continue
			}
			if level < 0 {
				level, sum = p.level, &[]string{}
			}
			for _, x := range *v {
				if !slices.Contains(*sum, x) {
					*sum = append(*sum, x)
				}
			}
			fixed = fixed || p.fixed
		}
		return sum, fixed
	}
	// mine decides between the preset and what the person arranged
	mine := func(name string, set, fixed bool, take func()) {
		switch {
		case fixed:
			l.Fixed = append(l.Fixed, name)
		case set:
			l.Own = append(l.Own, name)
			take()
		}
	}
	var fixed bool
	l.Pages, fixed = union(func(s Settings) *[]string { return s.Pages })
	mine("pages", own.Pages != nil, fixed, func() { l.Pages = own.Pages })
	l.Views, _ = union(func(s Settings) *[]string { return s.Views })
	fixed = false
	for _, p := range presets {
		if p.settings.Start != "" {
			l.Start, fixed = p.settings.Start, p.fixed
			break
		}
	}
	mine("start", own.Start != "", fixed, func() { l.Start = own.Start })
	fixed = false
	for _, p := range presets {
		if p.settings.Tiles != nil {
			l.Tiles, fixed = p.settings.Tiles, p.fixed
			break
		}
	}
	mine("tiles", own.Tiles != nil, fixed, func() { l.Tiles = own.Tiles })
	for _, kind := range Kinds {
		for _, p := range presets {
			if look, ok := p.settings.Looks[kind]; ok {
				l.Looks[kind] = look
				if p.fixed {
					l.Fixed = append(l.Fixed, "looks:"+kind)
				}
				break
			}
		}
	}
	return l
}

// For returns what holds for a person.
func (s *Service) For(ctx context.Context, p *auth.Principal) (*Layout, error) {
	rows, err := s.Pool.Query(ctx, `SELECT CASE WHEN user_id IS NOT NULL THEN 0 WHEN group_id IS NOT NULL THEN 1 WHEN role_id IS NOT NULL THEN 2 ELSE 3 END AS level, fixed, settings FROM presets p
		WHERE num_nonnulls(user_id, group_id, role_id) = 0 OR user_id=$1 OR group_id = ANY($2)
			OR role_id IN (SELECT m.role_id FROM role_members m WHERE m.user_id=$1 OR m.group_id = ANY($2) UNION SELECT id FROM roles WHERE builtin='everyone')
		ORDER BY level, rank, id`, p.UserID, p.Groups)
	if err != nil {
		return nil, err
	}
	presets, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (found, error) {
		var f found
		return f, r.Scan(&f.level, &f.fixed, &f.settings)
	})
	if err != nil {
		return nil, err
	}
	own, err := ownSettings(ctx, s.Pool, p.UserID)
	if err != nil {
		return nil, err
	}
	l := resolve(presets, own)
	l.Supplied = SuppliedViews
	if l.Saved, err = s.views(ctx, p, `v.owner_id=@me OR v.owner_id IS NULL`, nil); err != nil {
		return nil, err
	}
	return &l, nil
}

func ownSettings(ctx context.Context, q db.Querier, uid int64) (Settings, error) {
	var own Settings
	err := q.QueryRow(ctx, `SELECT settings FROM layouts WHERE user_id=$1`, uid).Scan(&own)
	if err == pgx.ErrNoRows {
		err = nil
	}
	return own, err
}

// SaveOwn keeps what the person arranged. A part that is not sent goes back to the preset.
func (s *Service) SaveOwn(ctx context.Context, p *auth.Principal, in Settings) error {
	kinds, err := s.usable(ctx, p)
	if err != nil {
		return err
	}
	old, err := ownSettings(ctx, s.Pool, p.UserID)
	if err != nil {
		return err
	}
	if in, err = in.clean(kinds, false, old); err != nil {
		return err
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO layouts (user_id, settings) VALUES ($1,$2) ON CONFLICT (user_id) DO UPDATE SET settings=$2, updated_at=now()`, p.UserID, b)
	return err
}

// Own returns what the person has arranged, also what a fixed preset keeps from being used.
func (s *Service) Own(ctx context.Context, p *auth.Principal) (*Settings, error) {
	own, err := ownSettings(ctx, s.Pool, p.UserID)
	return &own, err
}
