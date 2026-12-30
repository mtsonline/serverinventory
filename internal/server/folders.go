package server

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

// folderRoutes adds the watched folders: what is set where, and what has changed.
func (s *Server) folderRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/folders", s.seen(s.folderList))
	h("GET /api/v1/folders/counts", s.seen(s.folderCounts))
	h("GET /api/v1/folders/export.csv", s.user(s.exportFolders))
	h("GET /api/v1/folders/{id}", s.user(s.folder))
	h("GET /api/v1/folders/{id}/changes", s.user(s.folderChanges))
	h("POST /api/v1/folders/{id}/accept", s.user(s.acceptFolder))
	h("GET /api/v1/folders/wordpress", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		v, err := s.Folders.WordPress(r.Context(), p)
		return answer(w, v, err)
	}))
	h("PUT /api/v1/folders/wordpress", s.user(s.saveWordPress))
	h("GET /api/v1/sites/{id}/suspects", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		return forHost(w, r, func(id int64) (*folders.Suspects, error) { return s.Folders.Suspects(r.Context(), p, id) })
	}))
	h("POST /api/v1/sites/{id}/suspects/look", s.user(s.lookSuspects))
	for _, kind := range append([]string{""}, inventory.Areas...) {
		at := "/api/v1/watches"
		if kind != "" {
			at = "/api/v1/" + kind + "/{id}/watches"
		}
		h("GET "+at, s.user(s.watches(kind)))
		h("POST "+at, s.user(s.saveWatch(kind)))
		h("PUT "+at+"/{watch}", s.user(s.saveWatch(kind)))
		h("DELETE "+at+"/{watch}", s.user(s.deleteWatch(kind)))
	}
}

func folderFilter(r *http.Request) (folders.Filter, error) {
	q := r.URL.Query()
	f := folders.Filter{Search: q.Get("q"), State: q.Get("state"), Path: q.Get("path"), Sort: q.Get("sort")}
	var err error
	if f.Network, f.List, err = area(r); err != nil {
		return f, err
	}
	for name, set := range map[string]func(int64){
		"level": func(n int64) { l := int(min(n, 100)); f.Level = &l },
		"host":  func(n int64) { f.Host = n },
		"page":  func(n int64) { f.Page = int(min(n, 1_000_001)) },
		"limit": func(n int64) { f.Limit = int(min(n, 1_000_000)) },
	} {
		if v := q.Get(name); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return f, apperr.BadRequest("err.filter")
			}
			set(n)
		}
	}
	if f.Limit != 0 && !slices.Contains(inventory.Limits, f.Limit) {
		return f, apperr.BadRequest("err.limit")
	}
	return f, nil
}

func (s *Server) folderList(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := folderFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Folders.List(r.Context(), p, f)
	return answer(w, v, err)
}

func (s *Server) folderCounts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := folderFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Folders.Shares(r.Context(), p, f, r.URL.Query().Get("by"))
	return answer(w, v, err)
}

func (s *Server) exportFolders(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := folderFilter(r)
	if err != nil {
		return err
	}
	return s.Folders.Export(r.Context(), s.Inventory, p, f, separator(r), &csvAnswer{w: w, name: "folders.csv"})
}

func (s *Server) folder(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return forHost(w, r, func(id int64) (*folders.Folder, error) { return s.Folders.Folder(r.Context(), p, id) })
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
	return forHost(w, r, func(id int64) (*folders.Changes, error) {
		return s.Folders.Changes(r.Context(), p, id, q.Get("state") == "settled", page)
	})
}

func (s *Server) acceptFolder(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in folders.Accepted
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Folders.Accept(r.Context(), p, id, in))
}

func (s *Server) saveWordPress(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in folders.WordPress
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Folders.SaveWordPress(r.Context(), p, in))
}

func (s *Server) lookSuspects(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in folders.Looked
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Folders.Look(r.Context(), p, id, in))
}

func (s *Server) watches(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		at, err := placeID(r, kind)
		if err != nil {
			return err
		}
		v, err := s.Folders.Watches(r.Context(), p, kind, at)
		return answer(w, v, err)
	}
}

// saveWatch adds a folder to a place (POST) or changes it (PUT).
func (s *Server) saveWatch(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		at, err := placeID(r, kind)
		if err != nil {
			return err
		}
		var id int64
		if r.Method == http.MethodPut {
			if id, err = pathID(r, "watch"); err != nil {
				return err
			}
		}
		var in folders.Watch
		if err := readJSON(r, &in); err != nil {
			return err
		}
		id, err = s.Folders.Save(r.Context(), p, kind, at, id, in)
		return answer(w, map[string]int64{"id": id}, err)
	}
}

func (s *Server) deleteWatch(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		at, err := placeID(r, kind)
		if err != nil {
			return err
		}
		id, err := pathID(r, "watch")
		if err != nil {
			return err
		}
		return ok(w, s.Folders.Delete(r.Context(), p, kind, at, id))
	}
}
