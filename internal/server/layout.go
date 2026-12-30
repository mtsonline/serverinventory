package server

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
)

// layoutRoutes adds saved views, the own arrangement, presets and reports.
func (s *Server) layoutRoutes(h register) {
	h("GET /api/v1/views/{id}", s.user(showOne(s.Layout.View)))
	h("POST /api/v1/views", s.user(entry(s.Layout.SaveView)))
	h("PUT /api/v1/views/{id}", s.user(entry(s.Layout.SaveView)))
	h("DELETE /api/v1/views/{id}", s.user(act(s.Layout.DeleteView)))
	h("GET /api/v1/me/layout", s.user(show(s.Layout.Own)))
	h("PUT /api/v1/me/layout", s.user(store(s.Layout.SaveOwn)))
	h("GET /api/v1/me/reports", s.user(show(s.Layout.Reports)))
	h("POST /api/v1/me/reports", s.user(entry(s.Layout.SaveReport)))
	h("PUT /api/v1/me/reports/{id}", s.user(entry(s.Layout.SaveReport)))
	h("DELETE /api/v1/me/reports/{id}", s.user(act(s.Layout.DeleteReport)))
	h("POST /api/v1/me/reports/{id}/send", s.user(s.sendReport))
	h("GET /api/v1/presets", s.user(show(s.Layout.Presets)))
	h("POST /api/v1/presets", s.user(entry(s.Layout.SavePreset)))
	h("PUT /api/v1/presets/{id}", s.user(entry(s.Layout.SavePreset)))
	h("DELETE /api/v1/presets/{id}", s.user(act(s.Layout.DeletePreset)))
	h("GET /api/v1/presets/preview", s.user(s.previewLayout))
}

// seen is user for what can be on a start page: with ?as=<number of a
// person> an admin gets it as that person would.
func (s *Server) seen(fn personFunc) handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if r.URL.Query().Has("as") {
			uid, err := number(r, "as")
			if err != nil {
				return err
			}
			if p, err = s.Layout.As(r.Context(), p, uid); err != nil {
				return err
			}
		}
		return fn(w, r, p)
	})
}

func (s *Server) sendReport(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if !s.sending.allow(strconv.FormatInt(p.UserID, 10)) {
		return apperr.RateLimited("err.rate_limited")
	}
	return showOne(func(ctx context.Context, p *auth.Principal, id int64) (map[string]string, error) {
		state, err := s.Layout.SendNow(ctx, p, id)
		return map[string]string{"state": state}, err
	})(w, r, p)
}

func (s *Server) previewLayout(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	uid, err := number(r, "user")
	if err != nil {
		return err
	}
	v, err := s.Layout.PreviewOf(r.Context(), p, uid)
	return answer(w, v, err)
}

// checkView refuses a filter the list itself would refuse. Somebody without
// the right for the list may keep a view of it: it shows nothing.
func (s *Server) checkView(ctx context.Context, p *auth.Principal, kind string, q url.Values) error {
	_, err := s.rows(ctx, p, kind, q, 25)
	if err != nil && apperr.As(err).Status == http.StatusForbidden {
		return nil
	}
	return err
}
