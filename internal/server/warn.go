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
func (s *Server) warnRoutes(h register) {
	h("GET /api/v1/warnings", s.seen(list(warningFilter, s.Warn.List)))
	h("GET /api/v1/warnings/summary", s.seen(show(s.Warn.Summary)))
	h("GET /api/v1/warnings/{id}/events", s.user(showOne(s.Warn.Events)))
	h("POST /api/v1/warnings/handle", s.user(store(s.Warn.Handle)))
	h("GET /api/v1/hosts/{id}/health", s.user(showOne(s.Warn.Health)))
	h("GET /api/v1/maintenance", s.user(list(func(r *http.Request) (int64, error) { return number(r, "host") }, s.Warn.Windows)))
	h("POST /api/v1/maintenance", s.user(entry(s.Warn.SaveWindow)))
	h("PUT /api/v1/maintenance/{id}", s.user(entry(s.Warn.SaveWindow)))
	h("DELETE /api/v1/maintenance/{id}", s.user(act(s.Warn.DeleteWindow)))
	h("PUT /api/v1/contacts/{id}/mail", s.user(storeOne(s.Inventory.SaveContactMail)))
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
	h("GET /api/v1/warning-rules", s.user(showOf("", s.Warn.Settings)))
	h("PUT /api/v1/warning-rules/{rule}", s.user(s.saveWarningRule("")))
	h("DELETE /api/v1/warning-rules/{rule}", s.user(s.saveWarningRule("")))
	for _, kind := range inventory.Areas {
		h("GET /api/v1/"+kind+"/{id}/warning-rules", s.user(showOf(kind, s.Warn.Settings)))
		h("PUT /api/v1/"+kind+"/{id}/warning-rules/{rule}", s.user(s.saveWarningRule(kind)))
		h("DELETE /api/v1/"+kind+"/{id}/warning-rules/{rule}", s.user(s.saveWarningRule(kind)))
	}
}

// warningFilter: the level is a number, "at least this", or a word, "exactly this".
func warningFilter(r *http.Request) (warn.Filter, error) {
	q := r.URL.Query()
	f := warn.Filter{State: q.Get("state"), Rule: q.Get("rule")}
	if err := numbers(r, map[string]*int64{"host": &f.Host, "network": &f.Network, "list": &f.List}); err != nil {
		return f, err
	}
	if v := q.Get("level"); v != "" {
		if i := slices.Index(warn.LevelNames, v); i > 0 {
			f.Level, f.Only = i, true
		} else if n, err := strconv.ParseUint(v, 10, 8); err == nil {
			f.Level = int(n)
		} else {
			return f, apperr.BadRequest("err.filter")
		}
	}
	var err error
	f.Page, f.Limit, err = pagingOf(r)
	return f, err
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
