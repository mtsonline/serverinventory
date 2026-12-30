package server

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

// folderRoutes adds the watched folders: what is set where, and what has changed.
func (s *Server) folderRoutes(h register) {
	h("GET /api/v1/folders", s.seen(list(folderFilter, s.Folders.List)))
	h("GET /api/v1/folders/counts", s.seen(counts(folderFilter, s.Folders.Shares)))
	h("GET /api/v1/folders/export.csv", s.user(export("folders.csv", folderFilter, noting(s.Inventory, s.Folders.Export))))
	h("GET /api/v1/folders/{id}", s.user(showOne(s.Folders.Folder)))
	h("GET /api/v1/folders/{id}/changes", s.user(s.folderChanges))
	h("POST /api/v1/folders/{id}/accept", s.user(storeOne(s.Folders.Accept)))
	h("GET /api/v1/folders/wordpress", s.user(show(s.Folders.WordPress)))
	h("PUT /api/v1/folders/wordpress", s.user(store(s.Folders.SaveWordPress)))
	h("GET /api/v1/sites/{id}/suspects", s.user(showOne(s.Folders.Suspects)))
	h("POST /api/v1/sites/{id}/suspects/look", s.user(storeOne(s.Folders.Look)))
	for _, kind := range append([]string{""}, inventory.Areas...) {
		at := "/api/v1/watches"
		if kind != "" {
			at = "/api/v1/" + kind + "/{id}/watches"
		}
		h("GET "+at, s.user(showOf(kind, s.Folders.Watches)))
		h("POST "+at, s.user(entryAt(kind, "watch", s.Folders.Save)))
		h("PUT "+at+"/{watch}", s.user(entryAt(kind, "watch", s.Folders.Save)))
		h("DELETE "+at+"/{watch}", s.user(actAt(kind, "watch", s.Folders.Delete)))
	}
}

func folderFilter(r *http.Request) (folders.Filter, error) {
	q := r.URL.Query()
	f := folders.Filter{Search: q.Get("q"), State: q.Get("state"), Path: q.Get("path"), Sort: q.Get("sort")}
	if err := numbers(r, map[string]*int64{"host": &f.Host, "network": &f.Network, "list": &f.List}); err != nil {
		return f, err
	}
	if v := q.Get("level"); v != "" { // 0 is a level, too
		n, err := strconv.ParseUint(v, 10, 8)
		if err != nil {
			return f, apperr.BadRequest("err.filter")
		}
		level := int(n)
		f.Level = &level
	}
	var err error
	f.Page, f.Limit, err = pagingOf(r)
	return f, err
}

func (s *Server) folderChanges(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	q := r.URL.Query()
	page := 1
	if v := q.Get("page"); v != "" {
		var err error
		if page, err = strconv.Atoi(v); err != nil {
			return apperr.BadRequest("err.filter")
		}
	}
	if !slices.Contains([]string{"", "open", "settled"}, q.Get("state")) {
		return apperr.BadRequest("err.filter")
	}
	return showOne(func(ctx context.Context, p *auth.Principal, id int64) (*folders.Changes, error) {
		return s.Folders.Changes(ctx, p, id, q.Get("state") == "settled", page)
	})(w, r, p)
}
