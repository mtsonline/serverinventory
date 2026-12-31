package server

import (
	"net/http"

	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/probe"
)

// backupRoutes adds the backups of the servers: where they are, and how old the last one is.
func (s *Server) backupRoutes(h register) {
	h("GET /api/v1/backups", s.seen(list(backupFilter, s.Backups.List)))
	h("GET /api/v1/backups/counts", s.seen(counts(backupFilter, s.Backups.Shares)))
	h("GET /api/v1/backups/export.csv", s.user(export("backups.csv", backupFilter, noting(s.Inventory, s.Backups.Export))))
	h("GET /api/v1/backups/settings", s.user(show(s.Backups.Settings)))
	h("PUT /api/v1/backups/settings", s.user(store(s.Backups.SaveSettings)))
	h("DELETE /api/v1/backups/{id}", s.user(act(s.Backups.Forget)))
	h("GET /api/v1/hosts/{id}/backups", s.user(showOne(s.Backups.Host)))
	for _, kind := range append([]string{""}, inventory.Areas...) {
		at := "/api/v1/backup-places"
		if kind != "" {
			at = "/api/v1/" + kind + "/{id}/backup-places"
		}
		h("GET "+at, s.user(showOf(kind, s.Backups.Places)))
		h("POST "+at, s.user(entryAt(kind, "place", s.Backups.Save)))
		h("PUT "+at+"/{place}", s.user(entryAt(kind, "place", s.Backups.Save)))
		h("DELETE "+at+"/{place}", s.user(actAt(kind, "place", s.Backups.Delete)))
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
	if err := numbers(r, map[string]*int64{"host": &f.Host, "network": &f.Network, "list": &f.List}); err != nil {
		return f, err
	}
	var err error
	f.Page, f.Limit, err = pagingOf(r)
	return f, err
}
