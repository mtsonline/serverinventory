package server

import (
	"net/http"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/notice"
)

// noticeRoutes adds the own notices and how they come.
func (s *Server) noticeRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/me/notices", s.user(s.notices))
	h("GET /api/v1/me/notices/count", s.user(s.noticeCount))
	h("POST /api/v1/me/notices", s.user(s.markNotices))
	h("GET /api/v1/me/notice-settings", s.user(s.noticeSettings))
	h("PUT /api/v1/me/notice-settings", s.user(s.saveNoticeSettings))
}

func (s *Server) notices(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	page := 1
	if v := r.URL.Query().Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return apperr.BadRequest("err.filter")
		}
		page = n
	}
	v, err := s.Notice.List(r.Context(), p, r.URL.Query().Get("state"), page)
	return answer(w, v, err)
}

func (s *Server) noticeCount(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Notice.Count(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) markNotices(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in notice.Marking
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Notice.Mark(r.Context(), p, in))
}

func (s *Server) noticeSettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Notice.Settings(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) saveNoticeSettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in notice.Settings
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Notice.Save(r.Context(), p, in))
}
