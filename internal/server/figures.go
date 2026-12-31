package server

import (
	"context"
	"io"
	"net/http"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/notice"
	"github.com/mtsonline/serverinventory/internal/warn"
)

// figuresRoutes adds what puts the inventory together: counts, history,
// updates, changes, what ends when, the search and the tables to take along.
func (s *Server) figuresRoutes(h register) {
	h("GET /api/v1/hosts/counts", s.seen(counts(s.hostFilter, s.Inventory.HostShares)))
	h("GET /api/v1/warnings/counts", s.seen(counts(warningFilter, s.Warn.Shares)))
	h("GET /api/v1/warnings/export.csv", s.user(export("warnings.csv", warningFilter, func(ctx context.Context, p *auth.Principal, f warn.Filter, sep rune, to io.Writer) error {
		return s.Warn.Export(ctx, s.Inventory, p, f, notice.Describe, sep, to)
	})))
	h("GET /api/v1/warnings/history", s.seen(s.warningHistory))
	for _, kind := range []string{"sites", "apps", "containers"} {
		h("GET /api/v1/"+kind+"/counts", s.seen(counts(itemFilter, func(ctx context.Context, p *auth.Principal, f inventory.ItemFilter, by string) (*inventory.Shares, error) {
			return s.Inventory.ItemShares(ctx, p, kind, f, by)
		})))
		h("GET /api/v1/"+kind+"/export.csv", s.user(export(kind+".csv", itemFilter, func(ctx context.Context, p *auth.Principal, f inventory.ItemFilter, sep rune, to io.Writer) error {
			return s.Inventory.ExportItems(ctx, p, kind, f, sep, to)
		})))
		h("POST /api/v1/"+kind+"/duties", s.user(store(func(ctx context.Context, p *auth.Principal, in inventory.DutyChange) error {
			return s.Inventory.ChangeDuties(ctx, p, kind, in)
		})))
	}
	h("GET /api/v1/updates", s.seen(list(updateFilter, s.Inventory.Updates)))
	h("GET /api/v1/updates/export.csv", s.user(export("updates.csv", updateFilter, s.Inventory.ExportUpdates)))
	h("GET /api/v1/changes", s.seen(list(changeFilter, s.Inventory.Changes)))
	h("GET /api/v1/changes/export.csv", s.user(export("changes.csv", changeFilter, func(ctx context.Context, p *auth.Principal, f inventory.ChangeFilter, sep rune, to io.Writer) error {
		return s.Inventory.ExportChanges(ctx, p, f, func(module, field string) string { return fieldName(p, module, field) }, sep, to)
	})))
	h("GET /api/v1/calendar", s.seen(s.calendar))
	h("GET /api/v1/search", s.user(s.search))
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
	if err := numbers(r, map[string]*int64{"network": &f.Network, "list": &f.List}); err != nil {
		return f, err
	}
	var err error
	f.Page, f.Limit, err = paging(r)
	return f, err
}

func changeFilter(r *http.Request) (inventory.ChangeFilter, error) {
	q := r.URL.Query()
	f := inventory.ChangeFilter{Module: q.Get("module"), Field: q.Get("field"), Search: q.Get("q"), From: q.Get("from"), To: q.Get("to")}
	if err := numbers(r, map[string]*int64{"host": &f.Host, "before": &f.Before, "network": &f.Network, "list": &f.List}); err != nil {
		return f, err
	}
	var err error
	f.Days, err = days(r)
	return f, err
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
