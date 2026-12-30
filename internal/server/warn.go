package server

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/warn"
)

// warnRoutes adds the warnings and their thresholds.
func (s *Server) warnRoutes(h func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)) {
	h("GET /api/v1/warnings", s.seen(s.warnings))
	h("GET /api/v1/warnings/summary", s.seen(s.warningSummary))
	h("GET /api/v1/warnings/{id}/events", s.user(s.warningEvents))
	h("POST /api/v1/warnings/handle", s.user(s.handleWarnings))
	h("GET /api/v1/hosts/{id}/health", s.user(s.hostHealth))
	h("GET /api/v1/maintenance", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		host, err := number(r, "host")
		if err != nil {
			return err
		}
		v, err := s.Warn.Windows(r.Context(), p, host)
		return answer(w, v, err)
	}))
	h("POST /api/v1/maintenance", s.user(s.saveWindow))
	h("PUT /api/v1/maintenance/{id}", s.user(s.saveWindow))
	h("DELETE /api/v1/maintenance/{id}", s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return ok(w, s.Warn.DeleteWindow(r.Context(), p, id))
	}))
	h("PUT /api/v1/contacts/{id}/mail", s.user(s.saveContactMail))
	h("POST /api/v1/contact-mail/look", s.limitedTokens(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Token string `json:"token"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		v, err := s.Notice.ContactMail(r.Context(), in.Token)
		return answer(w, v, err)
	}))
	h("POST /api/v1/contact-mail", s.limitedTokens(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Token string `json:"token"`
			Yes   bool   `json:"yes"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		v, err := s.Notice.AnswerContactMail(r.Context(), in.Token, in.Yes)
		return answer(w, v, err)
	}))
	h("GET /api/v1/warning-rules", s.user(s.warningRules("")))
	h("PUT /api/v1/warning-rules/{rule}", s.user(s.saveWarningRule("")))
	h("DELETE /api/v1/warning-rules/{rule}", s.user(s.saveWarningRule("")))
	for _, kind := range inventory.Areas {
		h("GET /api/v1/"+kind+"/{id}/warning-rules", s.user(s.warningRules(kind)))
		h("PUT /api/v1/"+kind+"/{id}/warning-rules/{rule}", s.user(s.saveWarningRule(kind)))
		h("DELETE /api/v1/"+kind+"/{id}/warning-rules/{rule}", s.user(s.saveWarningRule(kind)))
	}
}

// warningFilter: the level is a number, "at least this", or a word, "exactly this".
func warningFilter(r *http.Request) (warn.Filter, error) {
	q := r.URL.Query()
	f := warn.Filter{State: q.Get("state"), Rule: q.Get("rule")}
	var err error
	if f.Network, f.List, err = area(r); err != nil {
		return f, err
	}
	if i := slices.Index(warn.LevelNames, q.Get("level")); i > 0 {
		f.Level, f.Only = i, true
		q.Del("level")
	}
	for name, set := range map[string]func(int64){
		"level": func(n int64) { f.Level = int(min(n, 100)) },
		"host":  func(n int64) { f.Host = n },
		"page":  func(n int64) { f.Page = int(min(n, 1_000_001)) },
		"limit": func(n int64) { f.Limit = int(min(n, 1_000_000)) },
	} {
		if v := q.Get(name); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return f, apperr.BadRequest("err.filter")
			}
			set(n)
		}
	}
	if f.Limit != 0 && !slices.Contains(inventory.Limits, f.Limit) {
		return f, apperr.BadRequest("err.limit")
	}
	return f, nil
}

func (s *Server) warnings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	f, err := warningFilter(r)
	if err != nil {
		return err
	}
	v, err := s.Warn.List(r.Context(), p, f)
	return answer(w, v, err)
}

func (s *Server) warningSummary(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	v, err := s.Warn.Summary(r.Context(), p)
	return answer(w, v, err)
}

func (s *Server) warningEvents(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return forHost(w, r, func(id int64) ([]warn.Event, error) { return s.Warn.Events(r.Context(), p, id) })
}

func (s *Server) handleWarnings(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in warn.Handling
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Warn.Handle(r.Context(), p, in))
}

func (s *Server) hostHealth(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return forHost(w, r, func(id int64) (*warn.HostHealth, error) { return s.Warn.Health(r.Context(), p, id) })
}

func (s *Server) warningRules(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := placeID(r, kind)
		if err != nil {
			return err
		}
		v, err := s.Warn.Settings(r.Context(), p, kind, id)
		return answer(w, v, err)
	}
}

// saveWarningRule sets a rule at a place (PUT) or takes the setting away (DELETE).
func (s *Server) saveWarningRule(kind string) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		id, err := placeID(r, kind)
		if err != nil {
			return err
		}
		var in *warn.Thresholds
		if r.Method == http.MethodPut {
			in = &warn.Thresholds{}
			if err := readJSON(r, in); err != nil {
				return err
			}
		}
		return ok(w, s.Warn.SaveSetting(r.Context(), p, kind, id, r.PathValue("rule"), in))
	}
}

// saveWindow adds a maintenance window (POST) or changes one (PUT).
func (s *Server) saveWindow(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := optID(r, "id")
	if err != nil {
		return err
	}
	var in warn.Window
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id, err = s.Warn.SaveWindow(r.Context(), p, id, in)
	return answer(w, map[string]int64{"id": id}, err)
}

// saveContactMail sets from which level on warnings go to a contact by mail.
func (s *Server) saveContactMail(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in inventory.MailInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Inventory.SaveContactMail(r.Context(), p, id, in))
}
