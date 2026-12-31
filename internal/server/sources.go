package server

import (
	"context"
	"net/http"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/sources"
)

// sourcesRoutes adds the sources, the suggestions from them and the visits of websites.
func (s *Server) sourcesRoutes(h register) {
	h("GET /api/v1/sources", s.user(show(s.Sources.Sources)))
	h("GET /api/v1/model", s.user(show(s.Sources.Model)))
	h("POST /api/v1/sources", s.fresh(change(s.Sources.Save)))
	h("PUT /api/v1/sources/{id}", s.fresh(change(s.Sources.Save)))
	h("DELETE /api/v1/sources/{id}", s.user(act(s.Sources.Delete)))
	h("POST /api/v1/sources/{id}/read", s.user(act(s.Sources.ReadNow)))
	h("POST /api/v1/sources/{id}/trust", s.fresh(storeOne(func(ctx context.Context, p *auth.Principal, id int64, in struct {
		Fingerprint string `json:"fingerprint"`
	}) error {
		return s.Sources.TrustKey(ctx, p, id, in.Fingerprint)
	})))
	h("GET /api/v1/suggestions", s.seen(list(suggestionFilter, s.Sources.List)))
	h("POST /api/v1/suggestions", s.user(ask(s.Sources.Decide)))
	h("GET /api/v1/sites/{id}/targets", s.user(showOne(s.Inventory.SiteTargets)))
	h("POST /api/v1/sites/{id}/targets", s.user(act(s.Inventory.AskTargets)))
	h("GET /api/v1/hosts/{id}/leading", s.user(showOne(s.Inventory.Leading)))
	h("GET /api/v1/sites/{id}/visit", s.user(showOne(s.Sources.SiteVisit)))
	h("POST /api/v1/sites/{id}/visit", s.user(act(s.Sources.AskVisit)))
}

func suggestionFilter(r *http.Request) (sources.Filter, error) {
	q := r.URL.Query()
	f := sources.Filter{State: q.Get("state"), What: q.Get("what"), Search: q.Get("q")}
	if err := numbers(r, map[string]*int64{"host": &f.Host, "site": &f.Site, "source": &f.Source, "list": &f.List, "network": &f.Net}); err != nil {
		return f, err
	}
	var err error
	if f.Page, f.Limit, err = paging(r); err == nil && f.Limit > 200 {
		err = apperr.BadRequest("err.limit")
	}
	return f, err
}
