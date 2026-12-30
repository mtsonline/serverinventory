package server

import (
	"net/http"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/versions"
)

func itemFilter(r *http.Request) (inventory.ItemFilter, error) {
	q := r.URL.Query()
	f := inventory.ItemFilter{Search: q.Get("q"), Kind: q.Get("kind"), Name: q.Get("name"), Version: q.Get("version"), Support: q.Get("support"),
		Certificate: q.Get("certificate"), Core: q.Get("core"), Suspects: q.Get("suspects"), Expires: q.Get("expires"), OS: q.Get("os"), State: q.Get("state"), ImageState: q.Get("image_state"), Flaws: q.Get("flaws"), Risk: q.Get("risk"), Project: q.Get("project"), Test: q.Get("test"), Gone: q.Get("gone") == "true", Sort: q.Get("sort")}
	var page, limit int64
	for name, to := range map[string]*int64{"host": &f.Host, "container": &f.Container, "network": &f.Network, "list": &f.List, "contact": &f.Contact, "page": &page, "limit": &limit} {
		n, err := number(r, name)
		if err != nil {
			return f, err
		}
		*to = n
	}
	if page < 0 || limit < 0 || limit > 1000 || page > 1_000_000 {
		return f, apperr.BadRequest("err.limit")
	}
	f.Page, f.Limit = int(page), int(limit)
	return f, nil
}

func (s *Server) sites(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := itemFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Inventory.Sites(r.Context(), p, f)
	return answer(w, v, err)
}

func (s *Server) apps(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := itemFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Inventory.Apps(r.Context(), p, f)
	return answer(w, v, err)
}

func (s *Server) containers(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := itemFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Inventory.Containers(r.Context(), p, f)
	return answer(w, v, err)
}

func (s *Server) container(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return forHost(w, r, func(id int64) (*inventory.ContainerDetail, error) { return s.Inventory.Container(r.Context(), p, id) })
}

func (s *Server) website(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return forHost(w, r, func(id int64) (*inventory.SiteDetail, error) { return s.Inventory.Site(r.Context(), p, id) })
}

func (s *Server) app(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return forHost(w, r, func(id int64) (*inventory.App, error) { return s.Inventory.App(r.Context(), p, id) })
}

func (s *Server) siteKinds(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Inventory.SiteKinds(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) appVersions(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Inventory.AppVersions(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) itemDuties(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		return forHost(w, r, func(id int64) ([]inventory.Duty, error) { return s.Inventory.ItemDuties(r.Context(), p, kind, id) })
	}
}

func (s *Server) forget(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return ok(w, s.Inventory.Forget(r.Context(), p, kind, id))
	}
}

func (s *Server) online(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Versions.Online(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) saveOnline(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in versions.Choice
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Versions.SaveOnline(r.Context(), p, in))
}
