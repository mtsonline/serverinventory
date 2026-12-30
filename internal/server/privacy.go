package server

import (
	"net/http"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/privacy"
)

// privacyRoutes adds the data protection overview and what people enter for it.
func (s *Server) privacyRoutes(h register) {
	h("GET /api/v1/privacy", s.seen(list(privacyFilter, s.Privacy.List)))
	h("GET /api/v1/privacy/counts", s.seen(counts(privacyFilter, s.Privacy.Shares)))
	h("GET /api/v1/privacy/areas", s.user(show(s.Privacy.Areas)))
	h("GET /api/v1/privacy/export.csv", s.user(export("privacy.csv", privacyFilter, noting(s.Inventory, s.Privacy.Export))))
	h("GET /api/v1/privacy/register", s.user(show(s.Privacy.Records)))
	h("GET /api/v1/privacy/register.csv", s.user(s.exportRegister))
	h("GET /api/v1/privacy/settings", s.user(show(s.Privacy.Settings)))
	h("PUT /api/v1/privacy/settings", s.user(store(s.Privacy.SaveSettings)))
	h("GET /api/v1/privacy/{kind}/{id}", s.user(s.privacyDetail))
	h("POST /api/v1/privacy/{kind}", s.user(s.savePrivacy))
}

func privacyFilter(r *http.Request) (privacy.Filter, error) {
	q := r.URL.Query()
	f := privacy.Filter{Kind: q.Get("kind"), Search: q.Get("q"), Missing: q.Get("missing"), Personal: q.Get("personal"), Data: q.Get("data"), Legal: q.Get("legal"), Subjects: q.Get("subjects"), Transfer: q.Get("transfer"), Activity: q.Get("activity"), Review: q.Get("review"), Test: q.Get("test"), Sort: q.Get("sort")}
	if err := numbers(r, map[string]*int64{"host": &f.Host, "network": &f.Network, "list": &f.List, "contact": &f.Contact}); err != nil {
		return f, err
	}
	var err error
	f.Page, f.Limit, err = paging(r)
	return f, err
}

func (s *Server) privacyDetail(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return showOf(r.PathValue("kind"), s.Privacy.Detail)(w, r, p)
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

func (s *Server) exportRegister(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.Privacy.ExportRecords(r.Context(), s.Inventory, p, separator(r), &csvAnswer{w: w, name: "register.csv"})
}
