package server

import (
	"net/http"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/sources"
)

// sourcesRoutes adds the sources, the suggestions from them and the visits of websites.
func (s *Server) sourcesRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/sources", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		v, err := s.Sources.Sources(r.Context(), p)
		return answer(w, v, err)
	}))
	h("GET /api/v1/model", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		v, err := s.Sources.Model(r.Context(), p)
		return answer(w, v, err)
	}))
	h("POST /api/v1/sources", s.fresh(s.saveSource))
	h("PUT /api/v1/sources/{id}", s.fresh(s.saveSource))
	h("DELETE /api/v1/sources/{id}", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return ok(w, s.Sources.Delete(r.Context(), p, id))
	}))
	h("POST /api/v1/sources/{id}/read", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return ok(w, s.Sources.ReadNow(r.Context(), p, id))
	}))
	h("POST /api/v1/sources/{id}/trust", s.fresh(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			Fingerprint string `json:"fingerprint"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		return ok(w, s.Sources.TrustKey(r.Context(), p, id, in.Fingerprint))
	}))
	h("GET /api/v1/suggestions", s.seen(s.suggestions))
	h("POST /api/v1/suggestions", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in sources.Decision
		if err := readJSON(r, &in); err != nil {
			return err
		}
		v, err := s.Sources.Decide(r.Context(), p, in)
		return answer(w, v, err)
	}))
	h("GET /api/v1/sites/{id}/targets", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		v, err := s.Inventory.SiteTargets(r.Context(), p, id)
		return answer(w, v, err)
	}))
	h("POST /api/v1/sites/{id}/targets", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return ok(w, s.Inventory.AskTargets(r.Context(), p, id))
	}))
	h("GET /api/v1/hosts/{id}/leading", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		v, err := s.Inventory.Leading(r.Context(), p, id)
		return answer(w, v, err)
	}))
	h("GET /api/v1/sites/{id}/visit", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		v, err := s.Sources.SiteVisit(r.Context(), p, id)
		return answer(w, v, err)
	}))
	h("POST /api/v1/sites/{id}/visit", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return ok(w, s.Sources.AskVisit(r.Context(), p, id))
	}))
}

func (s *Server) saveSource(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var id int64
	if r.PathValue("id") != "" {
		var err error
		if id, err = pathID(r, "id"); err != nil {
			return err
		}
	}
	var in sources.Input
	if err := readJSON(r, &in); err != nil {
		return err
	}
	v, err := s.Sources.Save(r.Context(), p, id, in)
	return answer(w, v, err)
}

func (s *Server) suggestions(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	q := r.URL.Query()
	f := sources.Filter{State: q.Get("state"), What: q.Get("what"), Search: q.Get("q")}
	var page, limit int64
	for name, to := range map[string]*int64{"host": &f.Host, "site": &f.Site, "source": &f.Source, "list": &f.List, "network": &f.Net, "page": &page, "limit": &limit} {
		n, err := number(r, name)
		if err != nil {
			return err
		}
		*to = n
	}
	if page < 0 || limit < 0 || limit > 200 || page > 1_000_000 {
		return apperr.BadRequest("err.limit")
	}
	f.Page, f.Limit = int(page), int(limit)
	v, err := s.Sources.List(r.Context(), p, f)
	return answer(w, v, err)
}
