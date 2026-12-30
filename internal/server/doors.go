package server

import (
	"net/http"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/doors"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"slices"
)

// doorRoutes adds the administrator accounts, SSH keys and scheduled jobs of the servers.
func (s *Server) doorRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/doors", s.seen(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		f, err := doorFilter(r)
		if err != nil {
			return err
		}
		v, err := s.Doors.List(r.Context(), p, f)
		return answer(w, v, err)
	}))
	h("GET /api/v1/doors/counts", s.seen(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		f, err := doorFilter(r)
		if err != nil {
			return err
		}
		v, err := s.Doors.Shares(r.Context(), p, f, r.URL.Query().Get("by"))
		return answer(w, v, err)
	}))
	h("GET /api/v1/doors/export.csv", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		f, err := doorFilter(r)
		if err != nil {
			return err
		}
		return s.Doors.Export(r.Context(), s.Inventory, p, f, separator(r), &csvAnswer{w: w, name: "doors.csv"})
	}))
	h("POST /api/v1/doors/look", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in doors.Looked
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, s.Doors.Look(r.Context(), p, in))
	}))
	h("GET /api/v1/hosts/{id}/doors", s.seen(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		return forHost(w, r, func(id int64) (*doors.OfHost, error) { return s.Doors.Host(r.Context(), p, id) })
	}))
}

func doorFilter(r *http.Request) (doors.Filter, error) {
	q := r.URL.Query()
	f := doors.Filter{Search: q.Get("q"), Kind: q.Get("kind"), State: q.Get("state"), Account: q.Get("account"), Sort: q.Get("sort")}
	var err error
	if f.Network, f.List, err = area(r); err != nil {
		return f, err
	}
	if f.Host, err = number(r, "host"); err != nil {
		return f, err
	}
	if f.Page, f.Limit, err = paging(r); err != nil {
		return f, err
	}
	if f.Limit != 0 && !slices.Contains(inventory.Limits, f.Limit) {
		return f, apperr.BadRequest("err.limit")
	}
	return f, nil
}
