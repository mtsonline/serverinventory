package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/layout"
	"github.com/mtsonline/serverinventory/internal/notice"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/warn"
	"github.com/mtsonline/serverinventory/internal/words"
)

// layoutRoutes adds saved views, the own arrangement, presets and reports.
func (s *Server) layoutRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/views/{id}", s.user(s.view))
	h("POST /api/v1/views", s.user(s.saveView))
	h("PUT /api/v1/views/{id}", s.user(s.saveView))
	h("DELETE /api/v1/views/{id}", s.user(s.deleteView))
	h("GET /api/v1/me/layout", s.user(s.ownLayout))
	h("PUT /api/v1/me/layout", s.user(s.saveLayout))
	h("GET /api/v1/me/reports", s.user(s.listReports))
	h("POST /api/v1/me/reports", s.user(s.saveReport))
	h("PUT /api/v1/me/reports/{id}", s.user(s.saveReport))
	h("DELETE /api/v1/me/reports/{id}", s.user(s.deleteReport))
	h("POST /api/v1/me/reports/{id}/send", s.user(s.sendReport))
	h("GET /api/v1/presets", s.user(s.presets))
	h("POST /api/v1/presets", s.user(s.savePreset))
	h("PUT /api/v1/presets/{id}", s.user(s.savePreset))
	h("DELETE /api/v1/presets/{id}", s.user(s.deletePreset))
	h("GET /api/v1/presets/preview", s.user(s.previewLayout))
}

// seen is user for what can be on a start page: with ?as=<number of a
// person> an admin gets it as that person would.
func (s *Server) seen(fn personFunc) func(http.ResponseWriter, *http.Request) error {
	return s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if r.URL.Query().Has("as") {
			uid, err := number(r, "as")
			if err != nil {
				return err
			}
			if p, err = s.Layout.As(r.Context(), p, uid); err != nil {
				return err
			}
		}
		return fn(w, r, p)
	})
}

func (s *Server) view(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return forHost(w, r, func(id int64) (*layout.View, error) { return s.Layout.View(r.Context(), p, id) })
}

// save reads what a person sent for a new entry (POST) or the one in the path (PUT) and answers with its number.
func save[T any](w http.ResponseWriter, r *http.Request, fn func(id int64, in T) (int64, error)) error {
	id, err := optID(r, "id")
	if err != nil {
		return err
	}
	var in T
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if id, err = fn(id, in); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func remove(w http.ResponseWriter, r *http.Request, fn func(id int64) error) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return ok(w, fn(id))
}

func (s *Server) saveView(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return save(w, r, func(id int64, in layout.ViewInput) (int64, error) { return s.Layout.SaveView(r.Context(), p, id, in) })
}

func (s *Server) deleteView(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return remove(w, r, func(id int64) error { return s.Layout.DeleteView(r.Context(), p, id) })
}

func (s *Server) ownLayout(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Layout.Own(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) saveLayout(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in layout.Settings
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Layout.SaveOwn(r.Context(), p, in))
}

func (s *Server) listReports(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Layout.Reports(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) saveReport(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return save(w, r, func(id int64, in layout.ReportInput) (int64, error) {
		return s.Layout.SaveReport(r.Context(), p, id, in)
	})
}

func (s *Server) deleteReport(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return remove(w, r, func(id int64) error { return s.Layout.DeleteReport(r.Context(), p, id) })
}

func (s *Server) sendReport(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if !s.sending.allow(strconv.FormatInt(p.UserID, 10)) {
		return apperr.RateLimited("err.rate_limited")
	}
	return forHost(w, r, func(id int64) (map[string]string, error) {
		state, err := s.Layout.SendNow(r.Context(), p, id)
		return map[string]string{"state": state}, err
	})
}

func (s *Server) presets(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Layout.Presets(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) savePreset(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return save(w, r, func(id int64, in layout.Preset) (int64, error) { return s.Layout.SavePreset(r.Context(), p, id, in) })
}

func (s *Server) deletePreset(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return remove(w, r, func(id int64) error { return s.Layout.DeletePreset(r.Context(), p, id) })
}

func (s *Server) previewLayout(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	uid, err := number(r, "user")
	if err != nil {
		return err
	}
	v, err := s.Layout.PreviewOf(r.Context(), p, uid)
	return answer(w, v, err)
}

// checkView refuses a filter the list itself would refuse. Somebody without
// the right for the list may keep a view of it: it shows nothing.
func (s *Server) checkView(ctx context.Context, p *auth.Principal, kind string, q url.Values) error {
	_, err := s.rows(ctx, p, kind, q, 25)
	if err != nil && apperr.As(err).Status == http.StatusForbidden {
		return nil
	}
	return err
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

// rows reads the first entries of a list for a mail, with the rights of the person.
func (s *Server) rows(ctx context.Context, p *auth.Principal, kind string, q url.Values, limit int) (*layout.Rows, error) {
	r, l, o := asked(ctx, q), words.For(p.Lang, p.TimeZone), &layout.Rows{}
	// labelled leaves out what is not known
	labelled := func(key, v string) string {
		if v == "" {
			return ""
		}
		return l.T(key) + ": " + v
	}
	day := func(s string) string {
		t, err := time.Parse(time.DateOnly, s)
		if err != nil {
			return s
		}
		return words.For(l.Lang, "UTC").Day(t)
	}
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		_, clock, _ := strings.Cut(inventory.Stamp(p, t), " ")
		return l.Day(*t) + " " + clock
	}
	number := func(n int64) string { return l.Num(float64(n), 0) }
	support := func(state string, ends *string) string {
		if state == "" || state == "ok" {
			return ""
		}
		text := labelled("apps.support", l.T("apps.support_"+state))
		if ends != nil {
			text += " (" + day(*ends) + ")"
		}
		return text
	}
	put := func(head string, parts ...string) { o.Lines = append(o.Lines, layout.Line{Head: head, Parts: parts}) }
	inside := func(host string, c *inventory.Ref) string {
		if c == nil {
			return labelled("nav.host", host)
		}
		return labelled("nav.host", host) + ", " + l.T("container.in") + ": " + c.Name
	}
	switch kind {
	case "hosts":
		f, err := s.hostFilter(r)
		if err != nil {
			return nil, err
		}
		f.Limit = limit
		d, err := s.Inventory.Hosts(ctx, p, f)
		if err != nil {
			return nil, err
		}
		o.Total = d.Total
		for _, x := range d.Hosts {
			level, updates := "", ""
			if x.Level != nil && *x.Level > 0 {
				level = labelled("host.level", l.T("warn.level_"+warn.LevelNames[*x.Level]))
			}
			if x.Updates != nil {
				updates = labelled("nav.updates", number(*x.Updates))
				if x.Security != nil && *x.Security > 0 {
					updates += " (" + l.T("updates.security") + ": " + number(*x.Security) + ")"
				}
			}
			address := x.Address
			if address == x.Name {
				address = ""
			}
			put(x.Name, address, x.OS, level, l.T("check.state_"+x.State), updates, support(x.Support, x.SupportEnds))
		}
	case "sites", "apps", "containers":
		f, err := itemFilter(r)
		if err != nil {
			return nil, err
		}
		f.Limit = limit
		switch kind {
		case "sites":
			d, err := s.Inventory.Sites(ctx, p, f)
			if err != nil {
				return nil, err
			}
			o.Total = d.Total
			for _, x := range d.Items {
				kindOf := l.T("web.kind_" + x.Kind)
				if kindOf == "" {
					kindOf = x.Kind
				}
				put(x.Name, strings.TrimSpace(kindOf+" "+x.Version), inside(x.Host.Name, x.Container), support(x.Support, x.SupportEnds), labelled("web.cert_day", at(x.CertUntil)))
			}
		case "apps":
			d, err := s.Inventory.Apps(ctx, p, f)
			if err != nil {
				return nil, err
			}
			o.Total = d.Total
			for _, x := range d.Items {
				put(strings.TrimSpace(x.Name+" "+x.Version), inside(x.Host.Name, x.Container), support(x.Support, x.SupportEnds))
			}
		default:
			d, err := s.Inventory.Containers(ctx, p, f)
			if err != nil {
				return nil, err
			}
			o.Total = d.Total
			for _, x := range d.Items {
				state, flaws := l.T("container.state_"+x.State), ""
				if state == "" {
					state = x.State
				}
				if x.Flaws != nil {
					flaws = number(*x.Flaws)
				}
				put(x.Name, labelled("nav.host", x.Host.Name), state, x.Image, labelled("container.flaws", flaws))
			}
		}
	case "warnings":
		f, err := warningFilter(r)
		if err != nil {
			return nil, err
		}
		f.Limit = limit
		d, err := s.Warn.List(ctx, p, f)
		if err != nil {
			return nil, err
		}
		o.Total = d.Total
		for i := range d.Warnings {
			x := &d.Warnings[i]
			put(l.T("warn.level_"+warn.LevelNames[x.Level])+": "+l.T("warn.rule_"+x.Rule)+", "+x.HostName, notice.Describe(p, x), labelled("warn.raised", at(&x.Raised)))
		}
	case "updates":
		f, err := updateFilter(r)
		if err != nil {
			return nil, err
		}
		f.Limit = limit
		d, err := s.Inventory.Updates(ctx, p, f)
		if err != nil {
			return nil, err
		}
		o.Total = d.Total
		for _, x := range d.Items {
			put(x.Name, labelled("updates.hosts", number(int64(x.Hosts))), labelled("updates.security", number(int64(x.Security))), labelled("updates.available", strings.Join(x.Available, ", ")))
		}
	case "folders":
		f, err := folderFilter(r)
		if err != nil {
			return nil, err
		}
		f.Limit = limit
		d, err := s.Folders.List(ctx, p, f)
		if err != nil {
			return nil, err
		}
		o.Total = d.Total
		for i := range d.Folders {
			x := &d.Folders[i]
			some := func(key string, n int) string {
				if n == 0 {
					return ""
				}
				return labelled(key, number(int64(n)))
			}
			put(x.Path, labelled("nav.host", x.Host.Name), l.T("folder.state_"+x.State), some("folder.new", x.Added), some("folder.changed", x.Changed), some("folder.gone", x.Gone), labelled("folder.since", at(x.Since)))
		}
	case "doors":
		f, err := doorFilter(r)
		if err != nil {
			return nil, err
		}
		f.Limit = limit
		d, err := s.Doors.List(ctx, p, f)
		if err != nil {
			return nil, err
		}
		o.Total = d.Total
		for _, x := range d.Doors {
			put(l.T("door.kind_"+x.Kind)+": "+x.Label(), labelled("nav.host", x.Host.Name), labelled("door.account", x.Account), l.T("door.state_"+x.State), labelled("door.since", at(&x.First)))
		}
	case "backups":
		f, err := backupFilter(r)
		if err != nil {
			return nil, err
		}
		f.Limit = limit
		d, err := s.Backups.List(ctx, p, f)
		if err != nil {
			return nil, err
		}
		o.Total = d.Total
		for i := range d.Backups {
			x := &d.Backups[i]
			name := x.Path
			if x.Kind == "stated" {
				name = x.Note
			}
			put(l.T("backup.kind_"+x.Kind)+": "+name, labelled("nav.host", x.Host.Name), l.T("backup.state_"+x.State), labelled("backup.last", at(x.Last)))
		}
	case "privacy":
		f, err := privacyFilter(r)
		if err != nil {
			return nil, err
		}
		f.Limit = limit
		d, err := s.Privacy.List(ctx, p, f)
		if err != nil {
			return nil, err
		}
		o.Total = d.Total
		for _, x := range d.Items {
			host, gaps := "", []string{}
			if x.Host != nil {
				host = inside(x.Host.Name, x.Container)
			}
			for _, g := range x.Missing {
				gaps = append(gaps, l.T("privacy.missing_"+g))
			}
			put(x.Name, host, labelled("privacy.missing", strings.Join(gaps, ", ")))
		}
	case "changes":
		f, err := changeFilter(r)
		if err != nil {
			return nil, err
		}
		f.Limit = limit + 1
		d, err := s.Inventory.Changes(ctx, p, f)
		if err != nil {
			return nil, err
		}
		if o.More = len(d) > limit; o.More {
			d = d[:limit]
		}
		o.Total = len(d)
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
			put(x.Host.Name+": "+fieldName(p, x.Module, x.Field), at(&x.At), labelled("history.old", value(x.Old)), labelled("history.new", value(x.New)))
		}
	case "calendar":
		network, list, err := area(r)
		if err != nil {
			return nil, err
		}
		n, err := days(r)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			n = 730 // as far as the page of the calendar looks
		}
		d, err := s.Inventory.Calendar(ctx, p, "", "", n, network, list)
		if err != nil {
			return nil, err
		}
		o.Total = len(d)
		for _, x := range d[:min(len(d), limit)] {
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
			put(day(x.Day) + ": " + l.T(key, "name", name, "n", number(int64(x.Count))))
		}
	case "history":
		n, err := days(r)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			n = 90
		}
		network, list, err := area(r)
		if err != nil {
			return nil, err
		}
		if _, err := s.Warn.History(ctx, p, n, network, list); err != nil {
			return nil, err
		}
	default:
		return nil, apperr.BadRequest("err.view")
	}
	return o, nil
}
