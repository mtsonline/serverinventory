package server

import (
	"net/http"
	"slices"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/probe"
)

// backupRoutes adds the backups of the servers: where they are, and how old the last one is.
func (s *Server) backupRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/backups", s.seen(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		f, err := backupFilter(r)
		if err != nil {
			return err
		}
		v, err := s.Backups.List(r.Context(), p, f)
		return answer(w, v, err)
	}))
	h("GET /api/v1/backups/counts", s.seen(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		f, err := backupFilter(r)
		if err != nil {
			return err
		}
		v, err := s.Backups.Shares(r.Context(), p, f, r.URL.Query().Get("by"))
		return answer(w, v, err)
	}))
	h("GET /api/v1/backups/export.csv", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		f, err := backupFilter(r)
		if err != nil {
			return err
		}
		return s.Backups.Export(r.Context(), s.Inventory, p, f, separator(r), &csvAnswer{w: w, name: "backups.csv"})
	}))
	h("GET /api/v1/backups/settings", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		v, err := s.Backups.Settings(r.Context(), p)
		return answer(w, v, err)
	}))
	h("PUT /api/v1/backups/settings", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in backups.Settings
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, s.Backups.SaveSettings(r.Context(), p, in))
	}))
	h("DELETE /api/v1/backups/{id}", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return ok(w, s.Backups.Forget(r.Context(), p, id))
	}))
	h("GET /api/v1/hosts/{id}/backups", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		return forHost(w, r, func(id int64) (*backups.OfHost, error) { return s.Backups.Host(r.Context(), p, id) })
	}))
	for _, kind := range append([]string{""}, inventory.Areas...) {
		at := "/api/v1/backup-places"
		if kind != "" {
			at = "/api/v1/" + kind + "/{id}/backup-places"
		}
		h("GET "+at, s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
			id, err := placeID(r, kind)
			if err != nil {
				return err
			}
			v, err := s.Backups.Places(r.Context(), p, kind, id)
			return answer(w, v, err)
		}))
		h("POST "+at, s.user(s.saveBackupPlace(kind)))
		h("PUT "+at+"/{place}", s.user(s.saveBackupPlace(kind)))
		h("DELETE "+at+"/{place}", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
			id, err := placeID(r, kind)
			if err != nil {
				return err
			}
			place, err := pathID(r, "place")
			if err != nil {
				return err
			}
			return ok(w, s.Backups.Delete(r.Context(), p, kind, id, place))
		}))
	}
}

// saveBackupPlace adds a place with backups (POST) or changes one (PUT).
func (s *Server) saveBackupPlace(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		at, err := placeID(r, kind)
		if err != nil {
			return err
		}
		var id int64
		if r.Method == http.MethodPut {
			if id, err = pathID(r, "place"); err != nil {
				return err
			}
		}
		var in backups.Place
		if err := readJSON(r, &in); err != nil {
			return err
		}
		id, err = s.Backups.Save(r.Context(), p, kind, at, id, in)
		return answer(w, map[string]int64{"id": id}, err)
	}
}

// helperBackup takes what a helper found in a place with backups.
func (s *Server) helperBackup(w http.ResponseWriter, r *http.Request, token string) error {
	var in probe.Backed
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Remote.Backup(r.Context(), token, in))
}

func backupFilter(r *http.Request) (backups.Filter, error) {
	q := r.URL.Query()
	f := backups.Filter{Search: q.Get("q"), Kind: q.Get("kind"), State: q.Get("state"), Sort: q.Get("sort")}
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
