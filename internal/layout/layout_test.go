package layout

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func list(s ...string) *[]string { return &s }

func TestResolve(t *testing.T) {
	tiles := func(view string) *[]Tile { return &[]Tile{{Type: "number", View: view}} }
	all := found{level: forAll, settings: Settings{Pages: list("hosts", "sites", "apps"), Start: "page:hosts", Tiles: tiles("hosts"), Looks: map[string]Look{"hosts": {View: "cards"}, "sites": {View: "cards"}}}}
	roleA := found{level: forRole, settings: Settings{Pages: list("hosts"), Views: list("1", "2"), Start: "page:sites"}}
	roleB := found{level: forRole, fixed: true, settings: Settings{Pages: list("hosts", "calendar"), Views: list("2", "3"), Start: "page:calendar"}}
	group := found{level: forGroup, settings: Settings{Tiles: tiles("security"), Looks: map[string]Look{"hosts": {View: "table"}}}}
	person := found{level: forUser, fixed: true, settings: Settings{Tiles: tiles("trouble")}}
	own := Settings{Pages: list("containers"), Start: "home", Tiles: tiles("nobody")}
	for name, c := range map[string]struct {
		presets                  []found
		own                      Settings
		pages, views             *[]string
		start, tile, hosts, look string
		fixed, mine              string
	}{
		"nothing":                       {},
		"only own":                      {own: own, pages: list("containers"), start: "home", tile: "nobody", mine: "pages start tiles"},
		"everyone":                      {presets: []found{all}, pages: list("hosts", "sites", "apps"), start: "page:hosts", tile: "hosts", hosts: "cards", look: "cards"},
		"own before a changeable one":   {presets: []found{all}, own: own, pages: list("containers"), start: "home", tile: "nobody", hosts: "cards", look: "cards", mine: "pages start tiles"},
		"role before everyone":          {presets: []found{roleA, all}, pages: list("hosts"), views: list("1", "2"), start: "page:sites", tile: "hosts", hosts: "cards", look: "cards"},
		"roles add up, one is fixed":    {presets: []found{roleA, roleB, all}, own: own, pages: list("hosts", "calendar"), views: list("1", "2", "3"), start: "home", tile: "nobody", hosts: "cards", look: "cards", fixed: "pages", mine: "start tiles"},
		"the first role is fixed":       {presets: []found{roleB, roleA, all}, own: own, pages: list("hosts", "calendar"), views: list("2", "3", "1"), start: "page:calendar", tile: "nobody", hosts: "cards", look: "cards", fixed: "pages start", mine: "tiles"},
		"group before role":             {presets: []found{group, roleA, all}, pages: list("hosts"), views: list("1", "2"), start: "page:sites", tile: "security", hosts: "table", look: "cards"},
		"person before group":           {presets: []found{person, group, all}, own: own, pages: list("containers"), start: "home", tile: "trouble", hosts: "table", look: "cards", fixed: "tiles", mine: "pages start"},
		"a fixed one that decides less": {presets: []found{group, {level: forAll, fixed: true, settings: all.settings}}, own: own, pages: list("hosts", "sites", "apps"), start: "page:hosts", tile: "nobody", hosts: "table", look: "cards", fixed: "pages start looks:sites", mine: "tiles"},
		"an empty menu is a decision":   {presets: []found{{level: forUser, settings: Settings{Pages: list()}}, all}, pages: &[]string{}, start: "page:hosts", tile: "hosts", hosts: "cards", look: "cards"},
	} {
		l := resolve(c.presets, c.own)
		tile := ""
		if l.Tiles != nil {
			tile = (*l.Tiles)[0].View
		}
		if !reflect.DeepEqual(l.Pages, c.pages) || !reflect.DeepEqual(l.Views, c.views) || l.Start != c.start || tile != c.tile || l.Looks["hosts"].View != c.hosts || l.Looks["sites"].View != c.look ||
			strings.Join(l.Fixed, " ") != c.fixed || strings.Join(l.Own, " ") != c.mine {
			t.Errorf("%s: %+v (tile %s), want %+v", name, l, tile, c)
		}
	}
}

func TestClean(t *testing.T) {
	kinds := map[string]string{"7": "hosts", "8": "history"}
	tile := func(x Tile) Settings { return Settings{Tiles: &[]Tile{x}} }
	for name, c := range map[string]struct {
		in     Settings
		preset bool
		old    Settings
		ok     bool
	}{
		"empty":                        {ok: true},
		"pages":                        {in: Settings{Pages: list("sites", "hosts")}, ok: true},
		"unknown page":                 {in: Settings{Pages: list("admin")}},
		"a page twice":                 {in: Settings{Pages: list("hosts", "hosts")}},
		"views are for presets":        {in: Settings{Views: list("7")}},
		"views in a preset":            {in: Settings{Views: list("7")}, preset: true, ok: true},
		"unknown view in a preset":     {in: Settings{Views: list("9")}, preset: true},
		"looks are for presets":        {in: Settings{Looks: map[string]Look{"hosts": {View: "cards"}}}},
		"looks in a preset":            {in: Settings{Looks: map[string]Look{"hosts": {View: "cards", Limit: 25, Columns: list("os")}}}, preset: true, ok: true},
		"unknown look":                 {in: Settings{Looks: map[string]Look{"hosts": {View: "chart"}}}, preset: true},
		"odd page size":                {in: Settings{Looks: map[string]Look{"hosts": {Limit: 7}}}, preset: true},
		"look of an unknown list":      {in: Settings{Looks: map[string]Look{"x": {}}}, preset: true},
		"start at home":                {in: Settings{Start: "home"}, ok: true},
		"start at a page":              {in: Settings{Start: "page:hosts"}, ok: true},
		"start at a view":              {in: Settings{Start: "view:7"}, ok: true},
		"start at a supplied view":     {in: Settings{Start: "view:security"}, ok: true},
		"start at another address":     {in: Settings{Start: "https://example.com"}},
		"start at an unknown view":     {in: Settings{Start: "view:9"}},
		"start at a view that is gone": {in: Settings{Start: "view:9"}, old: Settings{Start: "view:9"}, ok: true},
		"number":                       {in: tile(Tile{Type: "number", View: "7"}), ok: true},
		"number of the changes":        {in: tile(Tile{Type: "number", View: "changes"})},
		"list":                         {in: tile(Tile{Type: "list", View: "changes", Rows: 5}), ok: true},
		"list without an end":          {in: tile(Tile{Type: "list", View: "changes", Rows: 5000})},
		"list of the history":          {in: tile(Tile{Type: "list", View: "8", Rows: 5})},
		"share":                        {in: tile(Tile{Type: "share", View: "7", By: "os", Rows: 5}), ok: true},
		"share without a property":     {in: tile(Tile{Type: "share", View: "7", Rows: 5})},
		"history":                      {in: tile(Tile{Type: "history", View: "8"}), ok: true},
		"history of hosts":             {in: tile(Tile{Type: "history", View: "7"})},
		"levels":                       {in: tile(Tile{Type: "levels"}), ok: true},
		"levels of a view":             {in: tile(Tile{Type: "levels", View: "7"})},
		"unknown tile":                 {in: tile(Tile{Type: "script", View: "7"})},
		"a title with a line break":    {in: tile(Tile{Type: "levels", Title: "a\nb"})},
		"a view that is gone stays":    {in: tile(Tile{Type: "number", View: "9", Wide: true}), old: tile(Tile{Type: "number", View: "9"}), ok: true},
		"a view that never was":        {in: tile(Tile{Type: "number", View: "9"}), old: tile(Tile{Type: "number", View: "10"})},
		"an old tile is no way around": {in: tile(Tile{Type: "number", View: "changes"}), old: tile(Tile{Type: "number", View: "changes"})},
	} {
		if _, err := c.in.clean(kinds, c.preset, c.old); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	if s, _ := (Settings{Pages: list("sites", "hosts")}).clean(kinds, false, Settings{}); !reflect.DeepEqual(s.Pages, list("hosts", "sites")) {
		t.Errorf("order of the menu: %v", *s.Pages)
	}
}

func TestDue(t *testing.T) {
	const zone = "Europe/Vienna"
	at := func(s string) time.Time {
		x, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for _, c := range []struct {
		r               ReportInput
		now, last, next string
	}{
		{ReportInput{Rhythm: "daily", Hour: 7}, "2027-01-15T05:59:59Z", "2027-01-14T06:00:00Z", "2027-01-15T06:00:00Z"},
		{ReportInput{Rhythm: "daily", Hour: 7}, "2027-01-15T06:00:00Z", "2027-01-15T06:00:00Z", "2027-01-16T06:00:00Z"},
		{ReportInput{Rhythm: "daily", Hour: 7}, "2027-03-28T04:00:00Z", "2027-03-27T06:00:00Z", "2027-03-28T05:00:00Z"}, // summer time begins
		{ReportInput{Rhythm: "daily", Hour: 0}, "2027-01-14T23:30:00Z", "2027-01-14T23:00:00Z", "2027-01-15T23:00:00Z"}, // here it is already the 15th
		{ReportInput{Rhythm: "weekly", Day: 1, Hour: 8}, "2027-01-15T12:00:00Z", "2027-01-11T07:00:00Z", "2027-01-18T07:00:00Z"},
		{ReportInput{Rhythm: "weekly", Day: 7, Hour: 8}, "2027-01-15T12:00:00Z", "2027-01-10T07:00:00Z", "2027-01-17T07:00:00Z"},
		{ReportInput{Rhythm: "monthly", Day: 28, Hour: 8}, "2027-02-27T12:00:00Z", "2027-01-28T07:00:00Z", "2027-02-28T07:00:00Z"},
		{ReportInput{Rhythm: "monthly", Day: 1, Hour: 8}, "2027-01-01T06:00:00Z", "2026-12-01T07:00:00Z", "2027-01-01T07:00:00Z"},
	} {
		if last, next := c.r.due(at(c.now), zone, -1), c.r.due(at(c.now), zone, 1); !last.Equal(at(c.last)) || !next.Equal(at(c.next)) {
			t.Errorf("%+v at %s: %s and %s", c.r, c.now, last.UTC(), next.UTC())
		}
	}
}

// TestPages: the form that arranges the menu offers the same pages in the same order.
func TestPages(t *testing.T) {
	js, err := os.ReadFile("../../web/public/js/layout/editor.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`PAGES = \[([^\]]*)\]`).FindSubmatch(js)
	if m == nil || strings.ReplaceAll(string(m[1]), "'", "") != strings.Join(Pages, ", ") {
		t.Errorf("editor.js: %s\nlayout.go: %s", m, strings.Join(Pages, ", "))
	}
}
