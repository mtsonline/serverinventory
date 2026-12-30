package server

import (
	"net/http"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/notice"
)

// figuresRoutes adds what puts the inventory together: counts, history,
// updates, changes, what ends when, the search and the tables to take along.
func (s *Server) figuresRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/hosts/counts", s.seen(s.hostCounts))
	h("GET /api/v1/warnings/counts", s.seen(s.warningCounts))
	h("GET /api/v1/warnings/export.csv", s.user(s.exportWarnings))
	h("GET /api/v1/warnings/history", s.seen(s.warningHistory))
	for _, kind := range []string{"sites", "apps", "containers"} {
		h("GET /api/v1/"+kind+"/counts", s.seen(s.itemCounts(kind)))
		h("GET /api/v1/"+kind+"/export.csv", s.user(s.exportItems(kind)))
		h("POST /api/v1/"+kind+"/duties", s.user(s.changeDuties(kind)))
	}
	h("GET /api/v1/updates", s.seen(s.updates))
	h("GET /api/v1/updates/export.csv", s.user(s.exportUpdates))
	h("GET /api/v1/changes", s.seen(s.allChanges))
	h("GET /api/v1/changes/export.csv", s.user(s.exportChanges))
	h("GET /api/v1/calendar", s.seen(s.calendar))
	h("GET /api/v1/search", s.user(s.search))
}

func separator(r *http.Request) rune {
	if r.URL.Query().Get("sep") == "semicolon" {
		return ';'
	}
	return ','
}

func (s *Server) hostCounts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := s.hostFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Inventory.HostShares(r.Context(), p, f, r.URL.Query().Get("by"))
	return answer(w, v, err)
}

func (s *Server) itemCounts(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		f, err := itemFilter(r)
		if err != nil {
			return err
		}
		v, err := s.Inventory.ItemShares(r.Context(), p, kind, f, r.URL.Query().Get("by"))
		return answer(w, v, err)
	}
}

func (s *Server) exportItems(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		f, err := itemFilter(r)
		if err != nil {
			return err
		}
		return s.Inventory.ExportItems(r.Context(), p, kind, f, separator(r), &csvAnswer{w: w, name: kind + ".csv"})
	}
}

func (s *Server) changeDuties(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in inventory.DutyChange
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, s.Inventory.ChangeDuties(r.Context(), p, kind, in))
	}
}

func (s *Server) warningCounts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := warningFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Warn.Shares(r.Context(), p, f, r.URL.Query().Get("by"))
	return answer(w, v, err)
}

func (s *Server) exportWarnings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := warningFilter(r)
	if err != nil {
		return err
	}
	return s.Warn.Export(r.Context(), s.Inventory, p, f, notice.Describe, separator(r), &csvAnswer{w: w, name: "warnings.csv"})
}

// area reads the filter by network and list.
func area(r *http.Request) (network, list int64, err error) {
	if network, err = number(r, "network"); err != nil {
		return
	}
	list, err = number(r, "list")
	return
}

func (s *Server) warningHistory(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	network, list, err := area(r)
	if err != nil {
		return err
	}
	days := 90
	if v := r.URL.Query().Get("days"); v != "" {
		if days, err = strconv.Atoi(v); err != nil {
			return apperr.BadRequest("err.filter")
		}
	}
	v, err := s.Warn.History(r.Context(), p, days, network, list)
	return answer(w, v, err)
}

func updateFilter(r *http.Request) (inventory.UpdateFilter, error) {
	q := r.URL.Query()
	f := inventory.UpdateFilter{Search: q.Get("q"), Kind: q.Get("kind"), Sort: q.Get("sort")}
	var err error
	if f.Network, f.List, err = area(r); err != nil {
		return f, err
	}
	f.Page, f.Limit, err = paging(r)
	return f, err
}

// paging reads page and limit; which limits there are, says the list.
func paging(r *http.Request) (page, limit int, err error) {
	for name, to := range map[string]*int{"page": &page, "limit": &limit} {
		n, err := number(r, name)
		if err != nil || n < 0 || name == "limit" && n > 1000 {
			return 0, 0, apperr.BadRequest("err.limit")
		}
		*to = int(min(n, 1_000_000))
	}
	return page, limit, nil
}

func (s *Server) updates(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := updateFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Inventory.Updates(r.Context(), p, f)
	return answer(w, v, err)
}

func (s *Server) exportUpdates(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := updateFilter(r)
	if err != nil {
		return err
	}
	return s.Inventory.ExportUpdates(r.Context(), p, f, separator(r), &csvAnswer{w: w, name: "updates.csv"})
}

func changeFilter(r *http.Request) (inventory.ChangeFilter, error) {
	q := r.URL.Query()
	f := inventory.ChangeFilter{Module: q.Get("module"), Field: q.Get("field"), Search: q.Get("q"), From: q.Get("from"), To: q.Get("to")}
	var err error
	if f.Network, f.List, err = area(r); err != nil {
		return f, err
	}
	for name, to := range map[string]*int64{"host": &f.Host, "before": &f.Before} {
		if *to, err = number(r, name); err != nil {
			return f, err
		}
	}
	f.Days, err = days(r)
	return f, err
}

// days reads a span counted from today; 0: none was asked for.
func days(r *http.Request) (int, error) {
	n, err := number(r, "days")
	if err != nil || n < 0 || n > 3650 {
		return 0, apperr.BadRequest("err.filter")
	}
	return int(n), nil
}

func (s *Server) allChanges(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := changeFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Inventory.Changes(r.Context(), p, f)
	return answer(w, v, err)
}

func (s *Server) exportChanges(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := changeFilter(r)
	if err != nil {
		return err
	}
	label := func(module, field string) string { return fieldName(p, module, field) }
	return s.Inventory.ExportChanges(r.Context(), p, f, label, separator(r), &csvAnswer{w: w, name: "changes.csv"})
}

func (s *Server) calendar(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	network, list, err := area(r)
	if err != nil {
		return err
	}
	n, err := days(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	v, err := s.Inventory.Calendar(r.Context(), p, q.Get("from"), q.Get("to"), n, network, list)
	return answer(w, v, err)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Inventory.Search(r.Context(), p, r.URL.Query().Get("q"))
	return answer(w, v, err)
}
