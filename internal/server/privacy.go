package server

import (
	"net/http"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/privacy"
)

// privacyRoutes adds the data protection overview and what people enter for it.
func (s *Server) privacyRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/privacy", s.seen(s.privacyList))
	h("GET /api/v1/privacy/counts", s.seen(s.privacyCounts))
	h("GET /api/v1/privacy/areas", s.user(s.privacyAreas))
	h("GET /api/v1/privacy/export.csv", s.user(s.exportPrivacy))
	h("GET /api/v1/privacy/register", s.user(s.register))
	h("GET /api/v1/privacy/register.csv", s.user(s.exportRegister))
	h("GET /api/v1/privacy/settings", s.user(s.privacySettings))
	h("PUT /api/v1/privacy/settings", s.user(s.savePrivacySettings))
	h("GET /api/v1/privacy/{kind}/{id}", s.user(s.privacyDetail))
	h("POST /api/v1/privacy/{kind}", s.user(s.savePrivacy))
}

func privacyFilter(r *http.Request) (privacy.Filter, error) {
	q := r.URL.Query()
	f := privacy.Filter{Kind: q.Get("kind"), Search: q.Get("q"), Missing: q.Get("missing"), Personal: q.Get("personal"), Data: q.Get("data"), Legal: q.Get("legal"), Subjects: q.Get("subjects"), Transfer: q.Get("transfer"), Activity: q.Get("activity"), Review: q.Get("review"), Test: q.Get("test"), Sort: q.Get("sort")}
	var page, limit int64
	for name, to := range map[string]*int64{"host": &f.Host, "network": &f.Network, "list": &f.List, "contact": &f.Contact, "page": &page, "limit": &limit} {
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

func (s *Server) privacyList(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := privacyFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Privacy.List(r.Context(), p, f)
	return answer(w, v, err)
}

func (s *Server) privacyCounts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := privacyFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Privacy.Shares(r.Context(), p, f, r.URL.Query().Get("by"))
	return answer(w, v, err)
}

func (s *Server) privacyAreas(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Privacy.Areas(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) exportPrivacy(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := privacyFilter(r)
	if err != nil {
		return err
	}
	return s.Privacy.Export(r.Context(), s.Inventory, p, f, separator(r), &csvAnswer{w: w, name: "privacy.csv"})
}

func (s *Server) privacyDetail(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Privacy.Detail(r.Context(), p, r.PathValue("kind"), id)
	return answer(w, v, err)
}

func (s *Server) savePrivacy(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	kind := r.PathValue("kind")
	if _, known := inventory.Kinds[kind]; !known {
		return apperr.NotFound("err.not_found")
	}
	var in privacy.Change
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Privacy.Save(r.Context(), p, kind, in))
}

func (s *Server) register(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Privacy.Records(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) exportRegister(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.Privacy.ExportRecords(r.Context(), s.Inventory, p, separator(r), &csvAnswer{w: w, name: "register.csv"})
}

func (s *Server) privacySettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Privacy.Settings(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) savePrivacySettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in privacy.Settings
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Privacy.SaveSettings(r.Context(), p, in))
}
