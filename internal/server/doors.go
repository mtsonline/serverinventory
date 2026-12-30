package server

import (
	"net/http"

	"github.com/mtsonline/serverinventory/internal/doors"
)

// doorRoutes adds the administrator accounts, SSH keys and scheduled jobs of the servers.
func (s *Server) doorRoutes(h register) {
	h("GET /api/v1/doors", s.seen(list(doorFilter, s.Doors.List)))
	h("GET /api/v1/doors/counts", s.seen(counts(doorFilter, s.Doors.Shares)))
	h("GET /api/v1/doors/export.csv", s.user(export("doors.csv", doorFilter, noting(s.Inventory, s.Doors.Export))))
	h("POST /api/v1/doors/look", s.user(store(s.Doors.Look)))
	h("GET /api/v1/hosts/{id}/doors", s.seen(showOne(s.Doors.Host)))
}

func doorFilter(r *http.Request) (doors.Filter, error) {
	q := r.URL.Query()
	f := doors.Filter{Search: q.Get("q"), Kind: q.Get("kind"), State: q.Get("state"), Account: q.Get("account"), Sort: q.Get("sort")}
	if err := numbers(r, map[string]*int64{"host": &f.Host, "network": &f.Network, "list": &f.List}); err != nil {
		return f, err
	}
	var err error
	f.Page, f.Limit, err = pagingOf(r)
	return f, err
}
