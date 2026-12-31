package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
)

// auditFilter reads the filter of the change log from the query:
// from and to as RFC 3339 times, person and page as numbers, area as text.
func auditFilter(r *http.Request) (auth.AuditFilter, error) {
	q := r.URL.Query()
	var f auth.AuditFilter
	var err error
	if f.From, f.To, err = timeRange(q.Get("from"), q.Get("to")); err != nil {
		return f, err
	}
	if v := q.Get("person"); v != "" {
		if f.Person, err = strconv.ParseInt(v, 10, 64); err != nil || f.Person < 1 {
			return f, apperr.BadRequest("err.audit_filter")
		}
	}
	f.Area = q.Get("area")
	f.Email = strings.TrimSpace(q.Get("email"))
	if len([]rune(f.Email)) > 320 {
		return f, apperr.BadRequest("err.audit_filter")
	}
	f.Page, err = pageParam(q.Get("page"))
	return f, err
}

func timeRange(from, to string) (time.Time, time.Time, error) {
	var a, b time.Time
	var err error
	if from != "" {
		if a, err = time.Parse(time.RFC3339, from); err != nil {
			return a, b, apperr.BadRequest("err.audit_filter")
		}
	}
	if to != "" {
		if b, err = time.Parse(time.RFC3339, to); err != nil {
			return a, b, apperr.BadRequest("err.audit_filter")
		}
	}
	if !a.IsZero() && !b.IsZero() && !b.After(a) {
		return a, b, apperr.BadRequest("err.audit_range")
	}
	return a, b, nil
}

func pageParam(v string) (int, error) {
	if v == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 100000 {
		return 0, apperr.BadRequest("err.audit_filter")
	}
	return n, nil
}

func (s *Server) auditExport(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	lang := "de"
	if r.URL.Query().Get("lang") == "en" {
		lang = "en"
	}
	return export("serverinventar-protokoll.csv", auditFilter, func(ctx context.Context, p *auth.Principal, f auth.AuditFilter, sep rune, to io.Writer) error {
		var buf bytes.Buffer // an error on the way still gets its own status
		if err := s.Auth.AuditExport(ctx, p, f, sep, lang, s.auditLabel(lang), &buf); err != nil {
			return err
		}
		_, err := buf.WriteTo(to)
		return err
	})(w, r, p)
}

func mailLogFilter(r *http.Request) (auth.MailLogFilter, error) {
	q := r.URL.Query()
	f := auth.MailLogFilter{Search: q.Get("q")}
	var err error
	if f.From, f.To, err = timeRange(q.Get("from"), q.Get("to")); err != nil {
		return f, err
	}
	f.Page, err = pageParam(q.Get("page"))
	return f, err
}

var (
	auditLabelsOnce sync.Once
	auditLabels     map[string]map[string]string // lang -> action -> text
)

// auditLabel turns an action key into the text the interface shows
// (audit.action.<key> in the translation files); unknown keys stay as they are.
func (s *Server) auditLabel(lang string) func(string) string {
	auditLabelsOnce.Do(func() {
		auditLabels = map[string]map[string]string{}
		for _, l := range []string{"de", "en"} {
			m := map[string]string{}
			if b, err := fs.ReadFile(s.Web, "i18n/"+l+".json"); err == nil {
				var all map[string]string
				if json.Unmarshal(b, &all) == nil {
					for k, v := range all {
						if a, ok := strings.CutPrefix(k, "audit.action."); ok {
							m[a] = v
						}
					}
				}
			}
			auditLabels[l] = m
		}
	})
	return func(action string) string {
		if v, ok := auditLabels[lang][action]; ok {
			return v
		}
		return action
	}
}
