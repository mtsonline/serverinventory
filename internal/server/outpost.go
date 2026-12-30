package server

import (
	"context"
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
func (s *Server) outpostRoutes(h register) {
	h("GET /api/v1/outposts", s.user(show(s.Remote.Outposts)))
	h("POST /api/v1/outposts", s.fresh(ask(s.addOutpost)))
	h("PUT /api/v1/outposts/{id}", s.fresh(storeOne(s.changeOutpost)))
	h("DELETE /api/v1/outposts/{id}", s.user(act(s.Remote.DeleteOutpost)))
	h("POST /api/v1/outposts/{id}/code", s.fresh(showOne(s.Remote.OutpostCode)))
	h("POST /api/v1/outposts/{id}/block", s.user(act(s.Remote.BlockOutpost))) // at once, also with an older login: it only takes rights away

	h("POST /api/v1/outpost/join", s.limitedTokens(s.outpostJoin))
	h("POST /api/v1/outpost/about", s.token(outpostScheme, s.outpostAbout))
	h("POST /api/v1/outpost/leave", s.token(outpostScheme, s.outpostLeave))
	h("GET /api/v1/outpost/line", s.token(outpostScheme, s.outpostLine))
	h("GET /api/v1/outpost/meet", s.token(ticketScheme, s.outpostMeet))
}

func (s *Server) addOutpost(ctx context.Context, p *auth.Principal, in struct {
	Name string `json:"name"`
}) (map[string]int64, error) {
	id, err := s.Remote.AddOutpost(ctx, p, in.Name)
	return map[string]int64{"id": id}, err
}

// changeOutpost renames it or changes who logs in; what is not sent stays.
func (s *Server) changeOutpost(ctx context.Context, p *auth.Principal, id int64, in struct {
	Name   *string `json:"name"`
	LogsIn *bool   `json:"logs_in"`
}) error {
	if in.Name == nil && in.LogsIn == nil {
		return apperr.BadRequest("err.outpost_name")
	}
	return s.Remote.ChangeOutpost(ctx, p, id, in.Name, in.LogsIn)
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
func (s *Server) token(scheme string, fn func(w http.ResponseWriter, r *http.Request, token string) error) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), scheme)
		if !ok || token == "" {
			return apperr.Unauthorized(map[bool]string{true: "err.helper_token", false: "err.outpost_token"}[scheme == helperScheme])
		}
		err := fn(w, r, token)
		if err != nil && apperr.As(err).Status == http.StatusUnauthorized && !s.tokens.allow(s.clientIP(r)) {
			return slowDown(w, 60)
		}
		return err
	}
}
