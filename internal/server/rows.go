package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/doors"
	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/layout"
	"github.com/mtsonline/serverinventory/internal/notice"
	"github.com/mtsonline/serverinventory/internal/privacy"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/warn"
	"github.com/mtsonline/serverinventory/internal/words"
)

// rowReader reads the first entries of a list for a mail, with the rights of
// the person, and writes down what each of them says.
type rowReader struct {
	*Server
	words.Speaker
	r     *http.Request // the filters read from it
	p     *auth.Principal
	limit int
	out   layout.Rows
}

// rowKinds are the lists there are, by their name in a view.
var rowKinds = map[string]func(*rowReader) error{
	"hosts": (*rowReader).hosts, "sites": (*rowReader).sites, "apps": (*rowReader).apps, "containers": (*rowReader).containers,
	"warnings": (*rowReader).warnings, "updates": (*rowReader).updates, "folders": (*rowReader).folders, "doors": (*rowReader).doors,
	"backups": (*rowReader).backups, "privacy": (*rowReader).privacy, "changes": (*rowReader).changes, "calendar": (*rowReader).calendar,
	"history": (*rowReader).history,
}

// rows reads the first entries of a list for a mail, with the rights of the person.
func (s *Server) rows(ctx context.Context, p *auth.Principal, kind string, q url.Values, limit int) (*layout.Rows, error) {
	read, known := rowKinds[kind]
	if !known {
		return nil, apperr.BadRequest("err.view")
	}
	l := &rowReader{Server: s, Speaker: words.For(p.Lang, p.TimeZone), r: asked(ctx, q), p: p, limit: limit}
	if err := read(l); err != nil {
		return nil, err
	}
	return &l.out, nil
}

// asked makes the request the filters read from; what only the page of the list needs is no filter.
func asked(ctx context.Context, q url.Values) *http.Request {
	f := url.Values{}
	for k, v := range q {
		f[k] = v
	}
	for _, k := range []string{"page", "limit", "before", "view", "group", "columns", "month"} {
		f.Del(k)
	}
	return (&http.Request{Method: http.MethodGet, URL: &url.URL{RawQuery: f.Encode()}}).WithContext(ctx)
}

// entries reads a list with the filter of the view; first sets how many entries there are at most.
func entries[F, T any](l *rowReader, filter func(*http.Request) (F, error), first func(f *F), get func(context.Context, *auth.Principal, F) (T, error)) (T, error) {
	f, err := filter(l.r)
	if err != nil {
		var none T
		return none, err
	}
	first(&f)
	return get(l.r.Context(), l.p, f)
}

// ---- words

func (l *rowReader) put(head string, parts ...string) {
	l.out.Lines = append(l.out.Lines, layout.Line{Head: head, Parts: parts})
}

// labelled leaves out what is not known.
func (l *rowReader) labelled(key, v string) string {
	if v == "" {
		return ""
	}
	return l.T(key) + ": " + v
}

func (l *rowReader) number(n int64) string { return l.Num(float64(n), 0) }

// day writes a day of the calendar, the same in every time zone.
func (l *rowReader) day(s string) string {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return s
	}
	return words.For(l.Lang, "UTC").Day(t)
}

func (l *rowReader) at(t *time.Time) string {
	if t == nil {
		return ""
	}
	_, clock, _ := strings.Cut(inventory.Stamp(l.p, t), " ")
	return l.Day(*t) + " " + clock
}

func (l *rowReader) support(state string, ends *string) string {
	if state == "" || state == "ok" {
		return ""
	}
	text := l.labelled("apps.support", l.T("apps.support_"+state))
	if ends != nil {
		text += " (" + l.day(*ends) + ")"
	}
	return text
}

// inside says on which server something is, and in which container.
func (l *rowReader) inside(host string, c *inventory.Ref) string {
	text := l.labelled("nav.host", host)
	if c != nil {
		text += ", " + l.T("container.in") + ": " + c.Name
	}
	return text
}

// fieldName is the name of a field of a check in the language of the person.
func fieldName(p *auth.Principal, module, field string) string {
	for _, m := range probe.Manifests() {
		for _, x := range m.Fields {
			if m.ID == module && x.ID == field {
				if p.Lang == "en" {
					return x.Label.En
				}
				return x.Label.De
			}
		}
	}
	return module + "." + field
}

// ---- the lists

func (l *rowReader) hosts() error {
	d, err := entries(l, l.hostFilter, func(f *inventory.Filter) { f.Limit = l.limit }, l.Inventory.Hosts)
	if err != nil {
		return err
	}
	l.out.Total = d.Total
	for _, x := range d.Hosts {
		level, updates := "", ""
		if x.Level != nil && *x.Level > 0 {
			level = l.labelled("host.level", l.T("warn.level_"+warn.LevelNames[*x.Level]))
		}
		if x.Updates != nil {
			updates = l.labelled("nav.updates", l.number(*x.Updates))
			if x.Security != nil && *x.Security > 0 {
				updates += " (" + l.T("updates.security") + ": " + l.number(*x.Security) + ")"
			}
		}
		address := x.Address
		if address == x.Name {
			address = ""
		}
		l.put(x.Name, address, x.OS, level, l.T("check.state_"+x.State), updates, l.support(x.Support, x.SupportEnds))
	}
	return nil
}

func (l *rowReader) sites() error {
	d, err := entries(l, itemFilter, func(f *inventory.ItemFilter) { f.Limit = l.limit }, l.Inventory.Sites)
	if err != nil {
		return err
	}
	l.out.Total = d.Total
	for _, x := range d.Items {
		kindOf := l.T("web.kind_" + x.Kind)
		if kindOf == "" {
			kindOf = x.Kind
		}
		l.put(x.Name, strings.TrimSpace(kindOf+" "+x.Version), l.inside(x.Host.Name, x.Container), l.support(x.Support, x.SupportEnds), l.labelled("web.cert_day", l.at(x.CertUntil)))
	}
	return nil
}

func (l *rowReader) apps() error {
	d, err := entries(l, itemFilter, func(f *inventory.ItemFilter) { f.Limit = l.limit }, l.Inventory.Apps)
	if err != nil {
		return err
	}
	l.out.Total = d.Total
	for _, x := range d.Items {
		l.put(strings.TrimSpace(x.Name+" "+x.Version), l.inside(x.Host.Name, x.Container), l.support(x.Support, x.SupportEnds))
	}
	return nil
}

func (l *rowReader) containers() error {
	d, err := entries(l, itemFilter, func(f *inventory.ItemFilter) { f.Limit = l.limit }, l.Inventory.Containers)
	if err != nil {
		return err
	}
	l.out.Total = d.Total
	for _, x := range d.Items {
		state, flaws := l.T("container.state_"+x.State), ""
		if state == "" {
			state = x.State
		}
		if x.Flaws != nil {
			flaws = l.number(*x.Flaws)
		}
		l.put(x.Name, l.labelled("nav.host", x.Host.Name), state, x.Image, l.labelled("container.flaws", flaws))
	}
	return nil
}

func (l *rowReader) warnings() error {
	d, err := entries(l, warningFilter, func(f *warn.Filter) { f.Limit = l.limit }, l.Warn.List)
	if err != nil {
		return err
	}
	l.out.Total = d.Total
	for i := range d.Warnings {
		x := &d.Warnings[i]
		l.put(l.T("warn.level_"+warn.LevelNames[x.Level])+": "+l.T("warn.rule_"+x.Rule)+", "+x.HostName, notice.Describe(l.p, x), l.labelled("warn.raised", l.at(&x.Raised)))
	}
	return nil
}

func (l *rowReader) updates() error {
	d, err := entries(l, updateFilter, func(f *inventory.UpdateFilter) { f.Limit = l.limit }, l.Inventory.Updates)
	if err != nil {
		return err
	}
	l.out.Total = d.Total
	for _, x := range d.Items {
		l.put(x.Name, l.labelled("updates.hosts", l.number(int64(x.Hosts))), l.labelled("updates.security", l.number(int64(x.Security))), l.labelled("updates.available", strings.Join(x.Available, ", ")))
	}
	return nil
}

func (l *rowReader) folders() error {
	d, err := entries(l, folderFilter, func(f *folders.Filter) { f.Limit = l.limit }, l.Folders.List)
	if err != nil {
		return err
	}
	l.out.Total = d.Total
	for i := range d.Folders {
		x := &d.Folders[i]
		some := func(key string, n int) string {
			if n == 0 {
				return ""
			}
			return l.labelled(key, l.number(int64(n)))
		}
		l.put(x.Path, l.labelled("nav.host", x.Host.Name), l.T("folder.state_"+x.State), some("folder.new", x.Added), some("folder.changed", x.Changed), some("folder.gone", x.Gone), l.labelled("folder.since", l.at(x.Since)))
	}
	return nil
}

func (l *rowReader) doors() error {
	d, err := entries(l, doorFilter, func(f *doors.Filter) { f.Limit = l.limit }, l.Doors.List)
	if err != nil {
		return err
	}
	l.out.Total = d.Total
	for _, x := range d.Doors {
		l.put(l.T("door.kind_"+x.Kind)+": "+x.Label(), l.labelled("nav.host", x.Host.Name), l.labelled("door.account", x.Account), l.T("door.state_"+x.State), l.labelled("door.since", l.at(&x.First)))
	}
	return nil
}

func (l *rowReader) backups() error {
	d, err := entries(l, backupFilter, func(f *backups.Filter) { f.Limit = l.limit }, l.Backups.List)
	if err != nil {
		return err
	}
	l.out.Total = d.Total
	for i := range d.Backups {
		x := &d.Backups[i]
		name := x.Path
		if x.Kind == "stated" {
			name = x.Note
		}
		l.put(l.T("backup.kind_"+x.Kind)+": "+name, l.labelled("nav.host", x.Host.Name), l.T("backup.state_"+x.State), l.labelled("backup.last", l.at(x.Last)))
	}
	return nil
}

func (l *rowReader) privacy() error {
	d, err := entries(l, privacyFilter, func(f *privacy.Filter) { f.Limit = l.limit }, l.Privacy.List)
	if err != nil {
		return err
	}
	l.out.Total = d.Total
	for _, x := range d.Items {
		host, gaps := "", []string{}
		if x.Host != nil {
			host = l.inside(x.Host.Name, x.Container)
		}
		for _, g := range x.Missing {
			gaps = append(gaps, l.T("privacy.missing_"+g))
		}
		l.put(x.Name, host, l.labelled("privacy.missing", strings.Join(gaps, ", ")))
	}
	return nil
}

func (l *rowReader) changes() error {
	d, err := entries(l, changeFilter, func(f *inventory.ChangeFilter) { f.Limit = l.limit + 1 }, l.Inventory.Changes)
	if err != nil {
		return err
	}
	if l.out.More = len(d) > l.limit; l.out.More {
		d = d[:l.limit]
	}
	l.out.Total = len(d)
	value := func(b json.RawMessage) string {
		var v string
		if json.Unmarshal(b, &v) == nil {
			return v
		}
		if string(b) == "null" {
			return ""
		}
		return string(b)
	}
	for _, x := range d {
		l.put(x.Host.Name+": "+fieldName(l.p, x.Module, x.Field), l.at(&x.At), l.labelled("history.old", value(x.Old)), l.labelled("history.new", value(x.New)))
	}
	return nil
}

// span reads the network, the list and the days of a view; standard: days without a choice.
func (l *rowReader) span(standard int) (network, list int64, n int, err error) {
	if network, list, err = area(l.r); err != nil {
		return
	}
	if n, err = days(l.r); n == 0 {
		n = standard
	}
	return
}

func (l *rowReader) calendar() error {
	network, list, n, err := l.span(730) // as far as the page of the calendar looks
	if err != nil {
		return err
	}
	d, err := l.Inventory.Calendar(l.r.Context(), l.p, "", "", n, network, list)
	if err != nil {
		return err
	}
	l.out.Total = len(d)
	for _, x := range d[:min(len(d), l.limit)] {
		name := strings.TrimSpace(x.Name + " " + x.Version)
		key := "calendar." + x.Kind
		switch {
		case x.Kind == "certificate" && x.Count != 1:
			key = "calendar.certificates"
		case x.Kind == "hosts" || x.Kind == "containers":
			if name = x.Name; name == "" {
				name = l.T("host.os_none")
			}
		}
		l.put(l.day(x.Day) + ": " + l.T(key, "name", name, "n", l.number(int64(x.Count))))
	}
	return nil
}

// history has no entries; it only says whether the view can be shown.
func (l *rowReader) history() error {
	network, list, n, err := l.span(90)
	if err != nil {
		return err
	}
	_, err = l.Warn.History(l.r.Context(), l.p, n, network, list)
	return err
}
