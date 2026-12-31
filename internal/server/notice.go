package server

import (
	"net/http"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
)

// noticeRoutes adds the own notices and how they come.
func (s *Server) noticeRoutes(h register) {
	h("GET /api/v1/me/notices", s.user(s.notices))
	h("GET /api/v1/me/notices/count", s.user(show(s.Notice.Count)))
	h("POST /api/v1/me/notices", s.user(store(s.Notice.Mark)))
	h("GET /api/v1/me/notice-settings", s.user(show(s.Notice.Settings)))
	h("PUT /api/v1/me/notice-settings", s.user(store(s.Notice.Save)))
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
