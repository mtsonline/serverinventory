package server

import (
	"net/http"
	"time"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/remote"
)

const (
	// A helper shows its token with this word: it is no API key, and what a
	// person may do is closed to it.
	helperScheme = "Helper "

	reportPath = "/api/v1/helper/report"
	folderPath = "/api/v1/helper/folder"
	textsPath  = "/api/v1/helper/texts"
	maxReport  = 32 << 20 // e.g. the packages of all containers of a server
)

// helperRoutes adds what people do with helpers, and what helpers call.
func (s *Server) helperRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/helpers", s.seen(s.helpers))
	h("POST /api/v1/helper-codes", s.fresh(s.makeHelperCode))
	h("DELETE /api/v1/helper-codes/{id}", s.user(s.deleteHelperCode))
	h("POST /api/v1/helpers/{id}/confirm", s.fresh(s.confirmHelper))
	h("DELETE /api/v1/helpers/{id}", s.user(s.removeHelper)) // at once, also with an older login: it only takes rights away
	h("GET /api/v1/hosts/{id}/helper", s.user(s.hostHelper))

	h("GET /api/v1/helper-programs", s.user(s.helperPrograms))
	h("GET /api/v1/helper/program/{name}", s.helperProgram)

	h("POST /api/v1/helper/join", s.limitedTokens(s.helperJoin))
	h("POST /api/v1/helper/next", s.token(helperScheme, s.helperNext))
	h("POST "+reportPath, s.token(helperScheme, s.helperReport))
	h("POST "+folderPath, s.token(helperScheme, s.helperFolder))
	h("POST /api/v1/helper/backup", s.token(helperScheme, s.helperBackup))
	h("POST "+textsPath, s.token(helperScheme, s.helperTexts))
	h("POST /api/v1/helper/done", s.token(helperScheme, s.helperDone))
	h("GET /api/v1/helper/checksums", s.token(helperScheme, s.helperChecksums))
	h("GET /api/v1/helper/plugin-checksums", s.token(helperScheme, s.helperPluginChecksums))
	h("POST /api/v1/helper/leave", s.token(helperScheme, s.helperLeave))
}

func (s *Server) helpers(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Remote.Overview(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) makeHelperCode(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in remote.NewCode
	if err := readJSON(r, &in); err != nil {
		return err
	}
	v, err := s.Remote.MakeCode(r.Context(), p, in)
	return answer(w, v, err)
}

func (s *Server) deleteHelperCode(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return ok(w, s.Remote.DeleteCode(r.Context(), p, id))
}

func (s *Server) confirmHelper(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		HostID int64 `json:"host_id"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Remote.Confirm(r.Context(), p, id, in.HostID))
}

func (s *Server) removeHelper(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return ok(w, s.Remote.Remove(r.Context(), p, id))
}

func (s *Server) hostHelper(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Remote.OfHost(r.Context(), p, id)
	return answer(w, map[string]any{"helper": v}, err)
}

func (s *Server) helperJoin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code string `json:"code"`
		remote.About
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	token, err := s.Remote.Join(r.Context(), in.Code, in.About, s.clientIP(r))
	return answer(w, map[string]string{"token": token}, err)
}

func (s *Server) helperNext(w http.ResponseWriter, r *http.Request, token string) error {
	var in remote.About
	if err := readJSON(r, &in); err != nil {
		return err
	}
	v, err := s.Remote.Next(r.Context(), token, in, s.clientIP(r))
	return answer(w, v, err)
}

func (s *Server) helperReport(w http.ResponseWriter, r *http.Request, token string) error {
	var in probe.Report
	return s.large(w, r, token, &in, func() error { return s.Remote.Report(r.Context(), token, in) })
}

func (s *Server) helperFolder(w http.ResponseWriter, r *http.Request, token string) error {
	var in probe.Folder
	return s.large(w, r, token, &in, func() error { return s.Remote.Folder(r.Context(), token, in) })
}

func (s *Server) helperTexts(w http.ResponseWriter, r *http.Request, token string) error {
	var in probe.Texts
	return s.large(w, r, token, &in, func() error { return s.Remote.Texts(r.Context(), token, in) })
}

// large reads what a helper found out into in, and lets keep store it. It
// must not be read for somebody unknown, nor too much at once.
func (s *Server) large(w http.ResponseWriter, r *http.Request, token string, in any, keep func() error) error {
	if err := s.Remote.Known(r.Context(), token); err != nil {
		return err
	}
	select {
	case s.reports <- struct{}{}:
		defer func() { <-s.reports }()
	case <-r.Context().Done():
		return r.Context().Err()
	case <-time.After(20 * time.Second):
		w.Header().Set("Retry-After", "30")
		return apperr.RateLimited("err.rate_limited")
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Minute))
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
	if err := readJSON(r, in); err != nil {
		return err
	}
	return ok(w, keep())
}

func (s *Server) helperDone(w http.ResponseWriter, r *http.Request, token string) error {
	var in struct {
		Problem string `json:"problem"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Remote.Done(r.Context(), token, in.Problem))
}

func (s *Server) helperChecksums(w http.ResponseWriter, r *http.Request, token string) error {
	v, err := s.Remote.Checksums(r.Context(), token, r.URL.Query().Get("version"), r.URL.Query().Get("locale"))
	return answer(w, v, err)
}

func (s *Server) helperPluginChecksums(w http.ResponseWriter, r *http.Request, token string) error {
	v, err := s.Remote.PluginChecksums(r.Context(), token, probe.Plugin{Slug: r.URL.Query().Get("slug"), Version: r.URL.Query().Get("version")})
	return answer(w, v, err)
}

func (s *Server) helperLeave(w http.ResponseWriter, r *http.Request, token string) error {
	return ok(w, s.Remote.Leave(r.Context(), token))
}
