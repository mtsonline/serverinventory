// Package server is the HTTP API (/api/v1) and serves the frontend.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/branding"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/directory"
	"github.com/mtsonline/serverinventory/internal/doors"
	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/layout"
	"github.com/mtsonline/serverinventory/internal/mailtpl"
	"github.com/mtsonline/serverinventory/internal/manage"
	"github.com/mtsonline/serverinventory/internal/notice"
	"github.com/mtsonline/serverinventory/internal/plugin"
	"github.com/mtsonline/serverinventory/internal/privacy"
	"github.com/mtsonline/serverinventory/internal/push"
	"github.com/mtsonline/serverinventory/internal/remote"
	"github.com/mtsonline/serverinventory/internal/scim"
	"github.com/mtsonline/serverinventory/internal/sources"
	"github.com/mtsonline/serverinventory/internal/versions"
	"github.com/mtsonline/serverinventory/internal/warn"
)

const (
	cookieName = "si_session"
	csrfHeader = "X-Requested-With"
	csrfValue  = "serverinventory"
	maxBody    = 1 << 20
)

type Server struct {
	Auth       *auth.Service
	Manage     *manage.Service
	Web        fs.FS
	OpenAPI    []byte
	Version    string
	TrustProxy bool
	Wake       func() // mail and push senders
	Push       *push.Service
	Inventory  *inventory.Service
	Connect    *connect.Service
	Remote     *remote.Service
	Warn       *warn.Service
	Folders    *folders.Service
	Doors      *doors.Service
	Backups    *backups.Service
	Privacy    *privacy.Service
	Sources    *sources.Service
	Notice     *notice.Service
	Layout     *layout.Service
	Versions   *versions.Service
	Directory  *directory.Service // sync with LDAP (nil: off)
	SCIM       *scim.Service      // an identity provider creates and changes accounts and groups
	limiter    *limiter           // requests that send mails (login links)
	tokens     *limiter           // other requests without login that check a token
	devices    *limiter           // adding devices for notifications, per account
	sending    *limiter           // reports a person asks for at once, per account

	Helpers  string // folder with the helper programs to download
	programs func() ([]Program, error)
	reports  chan struct{} // reports of helpers read at the same time

	routes []string // patterns of the API
}

type ctxKey struct{}

func principal(r *http.Request) *auth.Principal {
	p, _ := r.Context().Value(ctxKey{}).(*auth.Principal)
	return p
}

// Routes lists the patterns of the API that Handler registered.
func (s *Server) Routes() []string { return s.routes }

// Handler builds the routes.
func (s *Server) Handler() http.Handler {
	s.limiter = newLimiter(30, time.Minute)
	// Several people behind one address (e.g. an office) must not block each other;
	// the tokens themselves are far too long to guess.
	s.tokens = newLimiter(300, time.Minute)
	s.devices = newLimiter(20, time.Minute)
	s.sending = newLimiter(10, time.Minute)
	s.reports = make(chan struct{}, 8)
	if s.Layout != nil {
		s.Layout.Check, s.Layout.Rows = s.checkView, s.rows
	}
	s.programs = sync.OnceValues(func() ([]Program, error) { return readPrograms(s.Helpers) })
	m := http.NewServeMux()
	s.routes = nil
	h := func(pattern string, fn handler) {
		s.routes = append(s.routes, pattern)
		m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := fn(w, r); err != nil {
				writeErr(w, r, err)
			}
		})
	}
	h("GET /api/v1/site", s.site)
	h("GET /api/v1/me", s.me)
	h("PUT /api/v1/me", s.updateMe)
	h("GET /api/v1/push/key", s.user(s.pushKey))
	h("POST /api/v1/me/push", s.user(s.pushSubscribe))
	h("POST /api/v1/me/push/status", s.user(s.pushStatus))
	h("POST /api/v1/me/push/remove", s.user(s.pushUnsubscribe))
	h("POST /api/v1/me/push/urgency", s.user(s.pushSetUrgency))
	h("POST /api/v1/me/push-asked", s.user(s.pushAsked))
	h("DELETE /api/v1/me", s.fresh(s.deleteMe))
	h("POST /api/v1/auth/link", s.limited(s.requestLink))
	h("POST /api/v1/auth/link/consume", s.limitedTokens(s.consumeLink))
	h("POST /api/v1/auth/logout-all", s.user(s.logoutAll))
	h("GET /api/v1/session-days", s.user(show(s.Auth.GetSessionDays)))
	h("PUT /api/v1/session-days", s.fresh(store(s.Auth.SaveSessionDays)))
	h("GET /api/v1/push-urgency", s.user(show(s.Auth.GetPushUrgency)))
	h("PUT /api/v1/push-urgency", s.user(store(s.Auth.SavePushUrgency)))
	h("POST /api/v1/auth/logout", s.logout)
	h("GET /api/v1/directory", s.user(s.synced(show(s.Directory.Get))))
	h("PUT /api/v1/directory", s.fresh(s.synced(store(s.Directory.Save))))
	h("GET /api/v1/directory/runs", s.user(s.synced(show(s.Directory.Runs))))
	h("POST /api/v1/directory/run", s.user(s.synced(ask(s.directoryRun))))
	h("GET /api/v1/scim", s.user(show(s.SCIM.Get)))
	h("PUT /api/v1/scim", s.fresh(store(s.SCIM.Save)))
	h("POST /api/v1/scim/tokens", s.fresh(ask(s.SCIM.AddToken)))
	h("DELETE /api/v1/scim/tokens/{id}", s.user(act(s.SCIM.DeleteToken)))
	h("GET /api/v1/login-settings", s.user(show(s.Auth.GetLoginSettings)))
	h("PUT /api/v1/login-settings", s.fresh(store(s.Auth.SaveLoginSettings)))
	h("GET /api/v1/auth/oidc/start", s.limited(s.oidcStart))
	h("GET /api/v1/auth/oidc/callback", s.limitedTokens(s.oidcCallback))
	h("POST /api/v1/auth/proxy", s.limited(s.proxyLogin))
	h("POST /api/v1/auth/oidc/backchannel-logout", s.limited(s.oidcBackchannel)) // = auth.OIDCBackchannelPath
	h("POST /api/v1/auth/passkey/begin", s.limitedTokens(s.passkeyLoginBegin))
	h("POST /api/v1/auth/passkey/finish", s.limitedTokens(s.passkeyLoginFinish))
	h("GET /api/v1/me/export", s.user(s.exportMine))
	h("GET /api/v1/me/passkeys", s.user(show(s.Auth.Passkeys)))
	h("POST /api/v1/me/passkeys/begin", s.fresh(s.passkeyRegisterBegin))
	h("POST /api/v1/me/passkeys/finish", s.fresh(s.passkeyRegisterFinish))
	h("DELETE /api/v1/me/passkeys/{id}", s.fresh(s.deletePasskey))
	h("GET /api/v1/me/apikeys", s.user(show(s.Auth.APIKeys)))
	h("POST /api/v1/me/apikeys", s.fresh(s.newAPIKey))
	h("DELETE /api/v1/me/apikeys/{id}", s.user(act(s.Auth.DeleteAPIKey)))
	h("GET /api/v1/retention", s.user(show(s.Manage.Retention)))
	h("PUT /api/v1/retention", s.user(store(s.Manage.SaveRetention)))
	h("PUT /api/v1/branding", s.user(s.saveBranding))
	h("PUT /api/v1/branding/logo", s.user(s.saveLogo))
	h("DELETE /api/v1/branding/logo", s.user(s.deleteLogo))
	h("GET /api/v1/mail-templates", s.user(show(s.Manage.MailTemplates)))
	h("PUT /api/v1/mail-templates/{key}/{lang}", s.user(s.saveMailTemplate))
	h("DELETE /api/v1/mail-templates/{key}/{lang}", s.user(s.resetMailTemplate))
	h("GET /api/v1/audit", s.user(list(auditFilter, s.Auth.AuditLog)))
	h("GET /api/v1/audit/export.csv", s.user(s.auditExport))
	h("GET /api/v1/mail-log", s.user(list(mailLogFilter, s.Auth.MailLog)))
	h("GET /api/v1/users", s.user(show(s.Auth.Users)))
	h("POST /api/v1/users", s.fresh(entry(s.Auth.SaveUser)))
	h("PUT /api/v1/users/{id}", s.fresh(entry(s.Auth.SaveUser)))
	h("POST /api/v1/users/{id}/welcome", s.fresh(act(s.Auth.SendWelcome)))
	h("GET /api/v1/roles", s.user(show(s.Auth.Roles)))
	h("POST /api/v1/roles", s.fresh(entry(s.Auth.SaveRole)))
	h("PUT /api/v1/roles/{id}", s.fresh(entry(s.Auth.SaveRole)))
	h("DELETE /api/v1/roles/{id}", s.fresh(act(s.Auth.DeleteRole)))
	h("GET /api/v1/groups", s.user(show(s.Auth.Groups)))
	h("POST /api/v1/groups", s.fresh(entry(s.saveGroup)))
	h("PUT /api/v1/groups/{id}", s.fresh(entry(s.saveGroup)))
	h("DELETE /api/v1/groups/{id}", s.fresh(act(s.Auth.DeleteGroup)))
	s.inventoryRoutes(h)
	s.connectRoutes(h)
	s.helperRoutes(h)
	s.outpostRoutes(h)
	s.warnRoutes(h)
	s.folderRoutes(h)
	s.doorRoutes(h)
	s.backupRoutes(h)
	s.privacyRoutes(h)
	s.sourcesRoutes(h)
	s.figuresRoutes(h)
	s.noticeRoutes(h)
	s.layoutRoutes(h)
	s.routes = append(s.routes, "GET /api/v1/openapi.json")
	m.HandleFunc("GET /api/v1/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(s.OpenAPI)
	})
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeErr(w, r, apperr.NotFound("err.not_found")) })
	m.HandleFunc("GET /theme.css", s.themeCSS)
	m.HandleFunc("GET /logo.png", s.logo)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") })
	m.Handle("/", s.static())
	return s.wrap(m)
}

// wrap sets security headers, limits the body, authenticates and checks CSRF.
func (s *Server) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		hd.Set("Cross-Origin-Opener-Policy", "same-origin")
		hd.Set("Cross-Origin-Resource-Policy", "same-origin")
		if s.Auth.BaseURL.Scheme == "https" {
			hd.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		}
		// the identity provider has its own access and its own answers; a session
		// or an API key does not count there, so there is no CSRF either
		if r.URL.Path == scim.Path || strings.HasPrefix(r.URL.Path, scim.Path+"/") {
			s.SCIM.Serve(w, r, func() bool { return s.tokens.allow(s.clientIP(r)) })
			return
		}
		limit := int64(maxBody)
		if r.URL.Path == reportPath || r.URL.Path == folderPath || r.URL.Path == textsPath {
			limit = maxReport
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		safe := r.Method == http.MethodGet || r.Method == http.MethodHead
		var p *auth.Principal
		if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			var err error
			if p, err = s.Auth.FromAPIKey(r.Context(), bearer); err != nil {
				if errors.Is(err, auth.ErrNoLogin) {
					err = apperr.Unauthorized("err.api_key")
				}
				writeErr(w, r, err)
				return
			}
		} else {
			// Cookie or no login: writes need the CSRF header (a cross-site
			// form cannot set it) and, when sent, a matching Origin. The
			// provider posts logout tokens from its server: the token is
			// signed, the handler uses no login.
			if !safe && strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != auth.OIDCBackchannelPath {
				if r.Header.Get(csrfHeader) != csrfValue || !s.sameOrigin(r) {
					writeErr(w, r, apperr.Forbidden("err.csrf"))
					return
				}
			}
			if c, err := r.Cookie(cookieName); err == nil && c.Value != "" {
				var err error
				p, err = s.Auth.FromSession(r.Context(), c.Value)
				// a login that could not be checked is an error, not "logged out";
				// the files of the web app need no login and load anyway
				if err != nil && !errors.Is(err, auth.ErrNoLogin) && strings.HasPrefix(r.URL.Path, "/api/") {
					writeErr(w, r, err)
					return
				}
			}
		}
		if p != nil {
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, p))
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && u.Scheme == s.Auth.BaseURL.Scheme && u.Host == s.Auth.BaseURL.Host
}

func (s *Server) static() http.Handler {
	files := http.FileServerFS(s.Web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Always ask the server (ETag makes it cheap): updates arrive at once.
		w.Header().Set("Cache-Control", "no-cache")
		if r.URL.Path == "/sw.js" {
			w.Header().Set("Cache-Control", "no-cache, no-store")
		}
		files.ServeHTTP(w, r)
	})
}

// user requires a login.
func (s *Server) user(fn personFunc) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		p := principal(r)
		if p == nil {
			return apperr.Unauthorized("err.login_needed")
		}
		return fn(w, r, p)
	}
}

// fresh requires a login a short while ago (auth.FreshFor): for changes that
// would give someone with a stolen session or API key lasting access.
func (s *Server) fresh(fn personFunc) handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if !p.Fresh() {
			return apperr.FreshLogin("err.fresh_login")
		}
		return fn(w, r, p)
	})
}

func (s *Server) clientIP(r *http.Request) string {
	if s.TrustProxy {
		if f := r.Header.Get("X-Forwarded-For"); f != "" {
			parts := strings.Split(f, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limited applies the per-address limit for login requests.
func (s *Server) limited(fn handler) handler { return s.perAddress(s.limiter, fn) }

// limitedTokens is limited like limited, with the larger budget for token checks.
func (s *Server) limitedTokens(fn handler) handler { return s.perAddress(s.tokens, fn) }

func (s *Server) perAddress(l *limiter, fn handler) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		if !l.allow(s.clientIP(r)) {
			return slowDown(w, 60)
		}
		return fn(w, r)
	}
}

// slowDown refuses a request for now.
func slowDown(w http.ResponseWriter, seconds int) error {
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	return apperr.RateLimited("err.rate_limited")
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	e := apperr.As(err)
	if e.Code == "internal" {
		slog.Error("request failed", "method", r.Method, "route", r.Pattern, "err", err) // pattern: no tokens in the log
	}
	_ = writeJSON(w, e.Status, map[string]any{"error": map[string]string{"code": e.Code, "message": e.Message}})
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return apperr.BadRequest("err.too_large")
		}
		return apperr.BadRequest("err.json")
	}
	return nil
}

// limiter is a fixed-window counter per key (in memory, per instance).
type limiter struct {
	mu     sync.Mutex
	n      int
	window time.Duration
	start  time.Time
	counts map[string]int
}

func newLimiter(n int, window time.Duration) *limiter {
	return &limiter{n: n, window: window, start: time.Now(), counts: map[string]int{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.start) > l.window {
		l.start, l.counts = time.Now(), map[string]int{}
	}
	l.counts[key]++
	return l.counts[key] <= l.n
}

// --- handlers ---

func (s *Server) site(w http.ResponseWriter, r *http.Request) error {
	b, err := s.brand().Get(r.Context())
	if err != nil {
		return err
	}
	login, err := s.Auth.Public(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]any{
		"version": s.Version, "permissions": plugin.Permissions(),
		"brand": b, "brand_name": b.DisplayName(), "theme_color": b.ThemeColor(), "login": login,
	})
}

func (s *Server) brand() *branding.Service { return &branding.Service{Pool: s.Auth.Pool} }

// themeCSS serves the accent colours set by admins (after app.css).
func (s *Server) themeCSS(w http.ResponseWriter, r *http.Request) {
	b, err := s.brand().Get(r.Context())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, b.CSS())
}

// logo serves the uploaded logo (always a PNG made by the server).
func (s *Server) logo(w http.ResponseWriter, r *http.Request) {
	img, err := s.brand().Logo(r.Context())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if img == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(img)
}

func (s *Server) saveBranding(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in branding.Branding
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.brand().Save(r.Context(), p, in))
}

func (s *Server) saveLogo(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Data string `json:"data"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.brand().SetLogo(r.Context(), p, in.Data))
}

func (s *Server) deleteLogo(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return ok(w, s.brand().DeleteLogo(r.Context(), p))
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if p == nil {
		return writeJSON(w, 200, map[string]any{"user": nil})
	}
	if c, err := r.Cookie(cookieName); err == nil && c.Value != "" && r.Header.Get("Authorization") == "" {
		s.setSession(w, r, c.Value) // keeps long sessions alive in the browser
	}
	l, err := s.Layout.For(r.Context(), p)
	if err != nil {
		return err
	}
	register, err := s.Privacy.On(r.Context())
	if err != nil {
		return err
	}
	backed, err := backups.On(r.Context(), s.Auth.Pool)
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]any{"user": p, "perms": p.Perms(), "scoped": p.Scoped(), "admin": p.Admin(), "layout": l, "register": register, "backups": backed})
}

// pushKey is the server key the browser needs to allow notifications.
func (s *Server) pushKey(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	k, err := s.Push.PublicKey(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]string{"key": k})
}

// pushSubscribe stores this device for notifications (rate limited per account).
func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if !s.devices.allow(strconv.FormatInt(p.UserID, 10)) {
		return slowDown(w, 60)
	}
	var in push.Subscription
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Push.Subscribe(r.Context(), p.UserID, in))
}

// pushStatus tells how many devices get notifications and whether this one does.
func (s *Server) pushStatus(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct{ Endpoint string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	n, this, urgency, def, err := s.Push.Devices(r.Context(), p.UserID, in.Endpoint)
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]any{"devices": n, "this": this, "urgency": urgency, "default_urgency": def})
}

// pushSetUrgency sets how urgent notifications to this device are ("" = the default).
func (s *Server) pushSetUrgency(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct{ Endpoint, Urgency string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Push.SetUrgency(r.Context(), p.UserID, in.Endpoint, in.Urgency))
}

// pushUnsubscribe removes this device (the endpoint is sent in the body, not the address).
func (s *Server) pushUnsubscribe(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct{ Endpoint string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Push.Unsubscribe(r.Context(), p.UserID, in.Endpoint))
}

func (s *Server) pushAsked(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return ok(w, s.Auth.PushAsked(r.Context(), p))
}

func (s *Server) updateMe(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if p == nil {
		return apperr.Unauthorized("err.login_needed")
	}
	var in struct { // a missing time zone stays unchanged
		Name, Lang string
		TimeZone   *string `json:"time_zone"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Auth.UpdateProfile(r.Context(), p, auth.Profile{Name: in.Name, Lang: in.Lang, TimeZone: in.TimeZone}))
}

func (s *Server) requestLink(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email, Next string
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.Auth.RequestLink(r.Context(), in.Email, in.Next); err != nil {
		return err
	}
	s.Wake()
	return writeJSON(w, 200, map[string]bool{"ok": true})
}

// maxCookieAge is the longest cookie life browsers accept (400 days); for
// longer sessions the cookie is renewed when the app loads (GET /me).
const maxCookieAge = 400 * 24 * time.Hour

// setCookie sets a cookie no script can read; age in seconds, -1 deletes it.
func (s *Server) setCookie(w http.ResponseWriter, name, value, path string, site http.SameSite, age int) {
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure with https (SI_BASE_URL); plain http only for local development
		Name: name, Value: value, Path: path, HttpOnly: true, SameSite: site, Secure: s.Auth.BaseURL.Scheme == "https", MaxAge: age,
	})
}

func (s *Server) setSession(w http.ResponseWriter, r *http.Request, token string) {
	exp, err := s.Auth.SessionExpiry(r.Context(), token)
	if err != nil {
		return
	}
	age := min(time.Until(exp), maxCookieAge)
	if age <= 0 {
		return
	}
	// logging in again replaces the session of this browser
	if c, err := r.Cookie(cookieName); err == nil && c.Value != "" && c.Value != token {
		if err := s.Auth.Logout(r.Context(), c.Value); err != nil {
			slog.Error("old session not removed", "err", err)
		}
	}
	s.setCookie(w, cookieName, token, "/", http.SameSiteStrictMode, int(age.Seconds()))
}

func (s *Server) logoutAll(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if err := s.Auth.LogoutAll(r.Context(), p); err != nil {
		return err
	}
	s.setCookie(w, cookieName, "", "/", http.SameSiteStrictMode, -1)
	return ok(w, nil)
}

// synced is for the routes of the sync with LDAP, which may be off.
func (s *Server) synced(fn personFunc) personFunc {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if s.Directory == nil {
			return apperr.NotFound("err.not_found")
		}
		return fn(w, r, p)
	}
}

func (s *Server) directoryRun(ctx context.Context, p *auth.Principal, in struct {
	Preview bool `json:"preview"`
	Force   bool `json:"force"`
}) (*directory.Report, error) {
	rep, err := s.Directory.RunNow(ctx, p, in.Preview, in.Force)
	if err == nil && rep.Status == "ok" {
		s.Wake()
	}
	return rep, err
}

// oidcCookie binds a started OIDC login to the browser. SameSite=Lax: the
// provider sends the browser back with a top-level GET from its own site.
const (
	oidcCookie = "si_oidc"
	oidcPath   = "/api/v1/auth/oidc/"
)

func (s *Server) oidcStart(w http.ResponseWriter, r *http.Request) error {
	to, browser, err := s.Auth.OIDCStart(r.Context(), r.URL.Query().Get("next"), r.URL.Query().Get("fresh") == "1")
	if err != nil {
		s.loginErrorRedirect(w, r, err)
		return nil
	}
	s.setCookie(w, oidcCookie, browser, oidcPath, http.SameSiteLaxMode, int(auth.OIDCStateTTL.Seconds()))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, to, http.StatusSeeOther) // #nosec G710 -- the authorization endpoint of the configured provider, not from the request
	return nil
}

func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) error {
	browser := ""
	if c, err := r.Cookie(oidcCookie); err == nil {
		browser = c.Value
	}
	s.setCookie(w, oidcCookie, "", oidcPath, http.SameSiteLaxMode, -1)
	q := r.URL.Query()
	token, next, err := s.Auth.OIDCCallback(r.Context(), browser, q.Get("state"), q.Get("code"), q.Get("error"))
	if err != nil {
		s.loginErrorRedirect(w, r, err)
		return nil
	}
	s.setSession(w, r, token)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/#"+next, http.StatusSeeOther) // #nosec G710 -- next went through auth.SafeNext (local paths only)
	return nil
}

// loginErrorRedirect sends the browser back to the login page with the
// error key (the page shows it as text; only keys of err.*).
func (s *Server) loginErrorRedirect(w http.ResponseWriter, r *http.Request, err error) {
	e := apperr.As(err)
	if e.Status >= 500 {
		slog.Error("external login", "err", err)
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/?login_error="+url.QueryEscape(e.Message)+"#/", http.StatusSeeOther)
}

func (s *Server) proxyLogin(w http.ResponseWriter, r *http.Request) error {
	token, err := s.Auth.ProxyLogin(r.Context(), r.RemoteAddr, r.Header)
	if err != nil {
		return err
	}
	s.setSession(w, r, token)
	return writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) consumeLink(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Token string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	token, next, err := s.Auth.ConsumeLink(r.Context(), in.Token)
	if err != nil {
		return err
	}
	s.setSession(w, r, token)
	return writeJSON(w, 200, map[string]string{"next": next})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	out := map[string]any{"ok": true}
	if c, err := r.Cookie(cookieName); err == nil {
		// single logout: the browser goes on to the provider (only after the session is gone here)
		if to := s.Auth.LogoutRedirect(r.Context(), c.Value); to != "" {
			out["redirect"] = to
		}
		if err := s.Auth.Logout(r.Context(), c.Value); err != nil {
			return err
		}
	}
	s.setCookie(w, cookieName, "", "/", http.SameSiteStrictMode, -1)
	return writeJSON(w, 200, out)
}

// oidcBackchannel: the provider ends sessions (OpenID Connect Back-Channel
// Logout 1.0, form field logout_token). No login, no CSRF header.
func (s *Server) oidcBackchannel(w http.ResponseWriter, r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return apperr.BadRequest("err.bad_request")
	}
	if _, err := s.Auth.OIDCBackchannel(r.Context(), r.PostForm.Get("logout_token")); err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	return nil
}

func (s *Server) passkeyLoginBegin(w http.ResponseWriter, r *http.Request) error {
	opts, ch, err := s.Auth.PasskeyLoginBegin(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]any{"options": opts, "challenge": ch})
}

func (s *Server) passkeyLoginFinish(w http.ResponseWriter, r *http.Request) error {
	token, err := s.Auth.PasskeyLoginFinish(r.Context(), r.Header.Get("X-Challenge"), r)
	if err != nil {
		return err
	}
	s.setSession(w, r, token)
	return writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) passkeyRegisterBegin(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	opts, ch, err := s.Auth.PasskeyRegisterBegin(r.Context(), p)
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]any{"options": opts, "challenge": ch})
}

func (s *Server) passkeyRegisterFinish(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	name, _ := url.QueryUnescape(r.Header.Get("X-Passkey-Name"))
	if err := s.Auth.PasskeyRegisterFinish(r.Context(), p, r.Header.Get("X-Challenge"), name, r); err != nil {
		return err
	}
	return writeJSON(w, 201, map[string]bool{"ok": true})
}

func (s *Server) deletePasskey(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return ok(w, s.Auth.DeletePasskey(r.Context(), p, r.PathValue("id")))
}

func (s *Server) newAPIKey(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct{ Name string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id, token, err := s.Auth.NewAPIKey(r.Context(), p, in.Name)
	if err != nil {
		return err
	}
	return writeJSON(w, 201, map[string]any{"id": id, "token": token})
}

func (s *Server) saveGroup(ctx context.Context, p *auth.Principal, id int64, in struct {
	Name  string  `json:"name"`
	Roles []int64 `json:"roles"`
}) (int64, error) {
	return s.Auth.SaveGroup(ctx, p, id, in.Name, in.Roles)
}

func (s *Server) exportMine(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	d, err := s.Manage.ExportMine(r.Context(), p)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Disposition", `attachment; filename="serverinventory-meine-daten.json"`)
	return writeJSON(w, 200, d)
}

func (s *Server) deleteMe(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in struct {
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.Auth.DeleteSelf(r.Context(), p, in.Confirm); err != nil {
		return err
	}
	s.setCookie(w, cookieName, "", "/", http.SameSiteStrictMode, -1)
	return writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) saveMailTemplate(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var in mailtpl.Text
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return ok(w, s.Manage.SaveMailTemplate(r.Context(), p, r.PathValue("key"), r.PathValue("lang"), in))
}

func (s *Server) resetMailTemplate(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return ok(w, s.Manage.ResetMailTemplate(r.Context(), p, r.PathValue("key"), r.PathValue("lang")))
}
