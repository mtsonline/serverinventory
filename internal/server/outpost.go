package server

import (
	"net/http"
	"strings"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/remote"
	"github.com/mtsonline/serverinventory/internal/tunnel"
)

const (
	outpostScheme = "Outpost " // the token of an outpost
	ticketScheme  = "Ticket "  // of the collector, for one connection through an outpost
)

// outpostRoutes adds what people do with outposts, what outposts call, and the
// place where the collector meets them.
func (s *Server) outpostRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/outposts", s.user(s.outposts))
	h("POST /api/v1/outposts", s.fresh(s.addOutpost))
	h("PUT /api/v1/outposts/{id}", s.fresh(s.changeOutpost))
	h("DELETE /api/v1/outposts/{id}", s.user(s.deleteOutpost))
	h("POST /api/v1/outposts/{id}/code", s.fresh(s.outpostCode))
	h("POST /api/v1/outposts/{id}/block", s.user(s.blockOutpost)) // at once, also with an older login: it only takes rights away

	h("POST /api/v1/outpost/join", s.limitedTokens(s.outpostJoin))
	h("POST /api/v1/outpost/about", s.token(outpostScheme, s.outpostAbout))
	h("POST /api/v1/outpost/leave", s.token(outpostScheme, s.outpostLeave))
	h("GET /api/v1/outpost/line", s.token(outpostScheme, s.outpostLine))
	h("GET /api/v1/outpost/meet", s.token(ticketScheme, s.outpostMeet))
}

func (s *Server) outposts(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Remote.Outposts(r.Context(), p)
	return answer(w, v, err)
}

type outpostName struct {
	Name string `json:"name"`
}

func (s *Server) addOutpost(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in outpostName
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id, err := s.Remote.AddOutpost(r.Context(), p, in.Name)
	return answer(w, map[string]int64{"id": id}, err)
}

// changeOutpost renames it or changes who logs in; what is not sent stays.
func (s *Server) changeOutpost(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name   *string `json:"name"`
		LogsIn *bool   `json:"logs_in"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Name == nil && in.LogsIn == nil {
		return apperr.BadRequest("err.outpost_name")
	}
	return ok(w, s.Remote.ChangeOutpost(r.Context(), p, id, in.Name, in.LogsIn))
}

func (s *Server) deleteOutpost(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return ok(w, s.Remote.DeleteOutpost(r.Context(), p, id))
}

func (s *Server) outpostCode(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.Remote.OutpostCode(r.Context(), p, id)
	return answer(w, v, err)
}

func (s *Server) blockOutpost(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return ok(w, s.Remote.BlockOutpost(r.Context(), p, id))
}

func (s *Server) outpostJoin(w http.ResponseWriter, r *http.Request) error {
	var in remote.NewOutpost
	if err := readJSON(r, &in); err != nil {
		return err
	}
	v, err := s.Remote.JoinOutpost(r.Context(), in, s.clientIP(r))
	return answer(w, v, err)
}

func (s *Server) outpostAbout(w http.ResponseWriter, r *http.Request, token string) error {
	var in remote.OutpostAbout
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Remote.TellOutpost(r.Context(), token, in))
}

func (s *Server) outpostLeave(w http.ResponseWriter, r *http.Request, token string) error {
	return ok(w, s.Remote.LeaveOutpost(r.Context(), token))
}

// outpostLine holds a connection that an outpost has opened until the collector needs it.
func (s *Server) outpostLine(w http.ResponseWriter, r *http.Request, token string) error {
	id, err := s.Remote.OutpostCaller(r.Context(), token)
	if err != nil {
		return err
	}
	ws, err := tunnel.Accept(w, r)
	if err != nil { // it has answered already
		return nil //nolint:nilerr // see above
	}
	_ = s.Remote.Line(r.Context(), id, token, s.clientIP(r), ws) // however it ends, the outpost comes back
	return nil
}

// outpostMeet gives the collector such a connection.
func (s *Server) outpostMeet(w http.ResponseWriter, r *http.Request, ticket string) error {
	m, err := s.Remote.Ticket(r.Context(), ticket)
	if err != nil {
		return err
	}
	ws, err := tunnel.Accept(w, r)
	if err != nil {
		m.End()
		return nil //nolint:nilerr // it has answered already
	}
	_ = m.Serve(r.Context(), ws)
	return nil
}

// token lets programs in that show a token of their own kind. Whoever tries tokens is slowed down.
func (s *Server) token(scheme string, fn func(w http.ResponseWriter, r *http.Request, token string) error) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), scheme)
		if !ok || token == "" {
			return apperr.Unauthorized(map[bool]string{true: "err.helper_token", false: "err.outpost_token"}[scheme == helperScheme])
		}
		err := fn(w, r, token)
		if err != nil && apperr.As(err).Status == http.StatusUnauthorized && !s.tokens.allow(s.clientIP(r)) {
			w.Header().Set("Retry-After", "60")
			return apperr.RateLimited("err.rate_limited")
		}
		return err
	}
}
