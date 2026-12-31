package server_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/quotedprintable"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/connect"
	_ "github.com/mtsonline/serverinventory/internal/core"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/directory"
	"github.com/mtsonline/serverinventory/internal/doors"
	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/layout"
	"github.com/mtsonline/serverinventory/internal/mail"
	"github.com/mtsonline/serverinventory/internal/mailtpl"
	"github.com/mtsonline/serverinventory/internal/manage"
	"github.com/mtsonline/serverinventory/internal/notice"
	"github.com/mtsonline/serverinventory/internal/privacy"
	"github.com/mtsonline/serverinventory/internal/push"
	"github.com/mtsonline/serverinventory/internal/remote"
	"github.com/mtsonline/serverinventory/internal/scim"
	"github.com/mtsonline/serverinventory/internal/secret"
	"github.com/mtsonline/serverinventory/internal/server"
	"github.com/mtsonline/serverinventory/internal/sources"
	"github.com/mtsonline/serverinventory/internal/versions"
	"github.com/mtsonline/serverinventory/internal/warn"
	"github.com/mtsonline/serverinventory/web"
)

// env is a running server on a fresh database.
type env struct {
	layout   *layout.Service
	t        *testing.T
	srv      *httptest.Server
	pool     *pgxpool.Pool
	auth     *auth.Service
	manage   *manage.Service
	sender   *mail.Sender
	push     *push.Service
	mails    string
	inv      *inventory.Service
	versions *versions.Service
	dir      *fakeDir // the directory the sync reads (TestDirectorySync)
}

// emptyDatabase needs SI_TEST_DATABASE_URL (a PostgreSQL user that may create databases).
func emptyDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	admin := os.Getenv("SI_TEST_DATABASE_URL")
	if admin == "" {
		t.Skip("SI_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("si_test_%d", time.Now().UnixNano())
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(admin)
	u.Path = "/" + name
	pool, err := db.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = conn.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
		_ = conn.Close(context.Background())
	})
	return pool
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool, ctx := emptyDatabase(t), context.Background()
	err := secret.Use(bytes.Repeat([]byte{7}, secret.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, []db.Source{db.CoreSource()}); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, pool: pool, mails: t.TempDir()}
	e.srv = httptest.NewUnstartedServer(nil)
	_, port, _ := strings.Cut(e.srv.Listener.Addr().String(), ":")
	base, _ := url.Parse("http://localhost:" + port)
	if e.sender, err = mail.NewSender(pool, "file://"+e.mails, "Serverinventar <noreply@example.com>", "example.com"); err != nil {
		t.Fatal(err)
	}
	if e.auth, err = auth.New(pool, e.sender, base); err != nil {
		t.Fatal(err)
	}
	if err := e.auth.EnsureRoles(ctx); err != nil {
		t.Fatal(err)
	}
	e.manage = &manage.Service{Pool: pool}
	e.push = push.New(pool, base.String())
	e.dir = &fakeDir{}
	e.inv = inventory.New(pool)
	e.inv.Lookup = func(_ context.Context, name string) ([]netip.Addr, error) { // no real DNS in the tests
		if ip, ok := testNames[name]; ok {
			return []netip.Addr{netip.MustParseAddr("2001:db8::99"), netip.MustParseAddr(ip)}, nil
		}
		return nil, errors.New("no such name")
	}
	s := &server.Server{Auth: e.auth, Manage: e.manage, Web: web.Public(), OpenAPI: web.OpenAPI, Version: "test", Wake: func() {}, Push: e.push, Inventory: e.inv,
		Directory: &directory.Service{Pool: pool, Reader: e.dir}}
	s.Connect = &connect.Service{Pool: pool}
	s.Remote = &remote.Service{Pool: pool}
	s.SCIM = &scim.Service{Pool: pool, BaseURL: base}
	s.Helpers = os.Getenv("SI_HELPER_DIR")
	s.Warn = &warn.Service{Pool: pool}
	s.Folders = &folders.Service{Pool: pool}
	s.Doors = &doors.Service{Pool: pool}
	s.Backups = &backups.Service{Pool: pool}
	s.Privacy = &privacy.Service{Pool: pool}
	s.Sources = &sources.Service{Pool: pool, Inventory: e.inv, Privacy: s.Privacy}
	s.Versions = versions.New(pool)
	s.Versions.EndOfLife, s.Versions.WordPress, s.Versions.Downloads = "http://127.0.0.1:1", "http://127.0.0.1:1", "http://127.0.0.1:1"
	s.Versions.OSV, s.Versions.DockerHub = "http://127.0.0.1:1", "http://127.0.0.1:1" // the tests bring their own
	e.versions = s.Versions
	s.Notice = &notice.Service{Pool: pool, Auth: e.auth, BaseURL: base.String()}
	s.Layout = &layout.Service{Pool: pool, Auth: e.auth, BaseURL: base.String()}
	e.layout = s.Layout
	e.srv.Config.Handler = s.Handler()
	e.srv.Start()
	t.Cleanup(e.srv.Close)
	return e
}

// testNames is the DNS of the tests.
var testNames = map[string]string{"web1.example.com": "10.1.0.11", "web2.example.com": "10.1.0.12", "db.example.com": "10.1.5.5", "far.example.com": "192.168.7.7"}

// client is one browser (own cookie jar).
type client struct {
	e      *env
	hc     *http.Client
	bearer string
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, hc: &http.Client{Jar: jar}}
}

func (c *client) do(method, path string, body any, out any) int {
	c.e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.e.srv.URL+"/api/v1"+path, r)
	req.Header.Set("Content-Type", "application/json")
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	} else {
		req.Header.Set("X-Requested-With", "serverinventory")
	}
	res, err := c.hc.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			c.e.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
	}
	return res.StatusCode
}

func (c *client) must(method, path string, body any, out any, want int) {
	c.e.t.Helper()
	var raw json.RawMessage
	got := c.do(method, path, body, &raw)
	if got != want {
		c.e.t.Fatalf("%s %s: status %d, want %d: %s", method, path, got, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			c.e.t.Fatal(err)
		}
	}
}

var linkRe = regexp.MustCompile(`#/login/([\w-]+)`)

// lastLink sends the outbox and returns the newest login token for an address.
func (e *env) lastLink(email string) string {
	e.t.Helper()
	if _, err := e.sender.SendDue(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(e.mails, "*.eml"))
	token := ""
	for _, f := range files {
		b, _ := os.ReadFile(f)
		head, body, _ := strings.Cut(string(b), "\r\n\r\n")
		if !strings.Contains(head, "To: <"+email+">") {
			continue
		}
		dec, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
		if m := linkRe.FindStringSubmatch(string(dec)); m != nil {
			token = m[1]
		}
	}
	return token
}

// mailsTo sends the outbox and returns the decoded bodies of all mails to an address.
func (e *env) mailsTo(email string) []string {
	e.t.Helper()
	if _, err := e.sender.SendDue(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(e.mails, "*.eml"))
	var out []string
	for _, f := range files {
		b, _ := os.ReadFile(f)
		head, body, _ := strings.Cut(string(b), "\r\n\r\n")
		if strings.Contains(head, "To: <"+email+">") {
			dec, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
			out = append(out, string(dec))
		}
	}
	return out
}

// login logs a client in by e-mail link; the account is made if it is missing.
func (c *client) login(email string) {
	c.e.t.Helper()
	if _, err := c.e.pool.Exec(context.Background(), `INSERT INTO users (email) VALUES ($1) ON CONFLICT DO NOTHING`, email); err != nil {
		c.e.t.Fatal(err)
	}
	c.must("POST", "/auth/link", map[string]string{"email": email}, nil, 200)
	tok := c.e.lastLink(email)
	if tok == "" {
		c.e.t.Fatalf("no link mailed to %s", email)
	}
	c.must("POST", "/auth/link/consume", map[string]string{"token": tok}, nil, 200)
}

func (e *env) admin() *client {
	if _, err := e.auth.Bootstrap(context.Background(), "admin@example.com", "Admin"); err != nil {
		e.t.Fatal(err)
	}
	c := e.client()
	c.login("admin@example.com")
	return c
}

func TestLoginLink(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var me struct {
		User  *auth.Principal `json:"user"`
		Admin bool            `json:"admin"`
	}
	a.must("GET", "/me", nil, &me, 200)
	if me.User == nil || me.User.Email != "admin@example.com" || !me.Admin {
		t.Fatalf("me: %+v", me)
	}
	// unknown address same answer, but no mail
	c := e.client()
	c.must("POST", "/auth/link", map[string]string{"email": "nobody@example.com"}, nil, 200)
	if e.lastLink("nobody@example.com") != "" {
		t.Fatal("link mailed to unknown address")
	}
	// a link works only once
	c.must("POST", "/auth/link", map[string]string{"email": "admin@example.com"}, nil, 200)
	tok := e.lastLink("admin@example.com")
	c.must("POST", "/auth/link/consume", map[string]string{"token": tok}, nil, 200)
	c.must("POST", "/auth/link/consume", map[string]string{"token": tok}, nil, 400)
	// sent mails keep no body (the link must not stay in the database)
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM mail_outbox WHERE sent_at IS NOT NULL AND body <> ''`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("mail bodies kept: %d %v", n, err)
	}
	// logout ends the session
	c.must("POST", "/auth/logout", nil, nil, 200)
	c.must("GET", "/me/passkeys", nil, nil, 401)
	// at most 5 links an hour per address, with the same answer
	for range 7 {
		c.must("POST", "/auth/link", map[string]string{"email": "admin@example.com"}, nil, 200)
	}
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM login_links WHERE email='admin@example.com' AND created_at > now() - interval '1 hour'`).Scan(&n); err != nil || n != 5 {
		t.Fatalf("links in the last hour: %d %v", n, err)
	}
}

func TestCSRF(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/me/push-asked", strings.NewReader(`{}`))
	res, err := a.hc.Do(req) // cookie, but no CSRF header
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("without header: %d", res.StatusCode)
	}
	req, _ = http.NewRequest("POST", e.srv.URL+"/api/v1/me/push-asked", strings.NewReader(`{}`))
	req.Header.Set("X-Requested-With", "serverinventory")
	req.Header.Set("Origin", "https://evil.example.com")
	res, err = a.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("foreign origin: %d", res.StatusCode)
	}
}

func TestAPIKey(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var k struct {
		ID    int64
		Token string
	}
	a.must("POST", "/me/apikeys", map[string]string{"name": "Wiki"}, &k, 201)
	tool := e.client()
	tool.bearer = k.Token
	tool.must("PUT", "/retention", manage.Retention{AuditDays: 400, MailDays: 20, TrashDays: 30}, nil, 200) // no CSRF header needed with a key
	tool.must("POST", "/me/apikeys", map[string]string{"name": "Noch einer"}, nil, 403)                     // a stolen key cannot make itself last
	tool.bearer = "si_wrong"
	tool.must("GET", "/me/passkeys", nil, nil, 401)
	tool.must("GET", "/site", nil, nil, 401) // refused, not treated as no login
	other := e.client()
	other.login("anna@example.com")
	other.must("DELETE", fmt.Sprintf("/me/apikeys/%d", k.ID), nil, nil, 404) // only the own keys
	a.must("DELETE", fmt.Sprintf("/me/apikeys/%d", k.ID), nil, nil, 200)
	tool.bearer = k.Token
	tool.must("GET", "/me/passkeys", nil, nil, 401)
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action='apikey.delete' AND entity='api_key' AND entity_id=$1`, k.ID); n != 1 {
		t.Fatalf("deleting a key in the change log: %d", n)
	}
}

func TestSecurityHeadersAndStatic(t *testing.T) {
	e := newEnv(t)
	res, err := http.Get(e.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Security-Policy"), "script-src 'self'") || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers: %d %v", res.StatusCode, res.Header)
	}
	res, err = http.Get(e.srv.URL + "/api/v1/unknown")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatalf("unknown api: %d", res.StatusCode)
	}
}

// TestOpenAPICoversRoutes: every route is described in openapi.json and
// every described operation exists (the description is the contract).
func TestOpenAPICoversRoutes(t *testing.T) {
	srv := &server.Server{}
	srv.Handler()
	routes := map[string]bool{}
	for _, p := range srv.Routes() {
		method, path, _ := strings.Cut(p, " ")
		routes[method+" "+strings.TrimPrefix(path, "/api/v1")] = true
	}
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(web.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	described, ids := map[string]bool{}, map[string]bool{}
	for p, ops := range doc.Paths {
		for m, op := range ops {
			if o, ok := op.(map[string]any); ok && o["operationId"] != nil { // tools name their functions after it
				id := o["operationId"].(string)
				if ids[id] {
					t.Errorf("two routes are called %s", id)
				}
				ids[id] = true
			}
			described[strings.ToUpper(m)+" "+p] = true
		}
	}
	for r := range routes {
		if !described[r] {
			t.Errorf("route %s missing in openapi.json", r)
		}
	}
	for r := range described {
		if !routes[r] {
			t.Errorf("openapi.json describes %s, which does not exist", r)
		}
	}
	if len(routes) < 30 {
		t.Fatalf("only %d routes found", len(routes))
	}
}

// TestOpenAPIWarningRules: every rule for warnings is described, wherever the
// description lists them, and has its texts.
func TestOpenAPIWarningRules(t *testing.T) {
	var want []string
	for _, r := range warn.Rules {
		want = append(want, r.ID)
	}
	slices.Sort(want)
	for _, lang := range []string{"de", "en"} {
		b, err := os.ReadFile("../../web/public/i18n/" + lang + ".json")
		if err != nil {
			t.Fatal(err)
		}
		texts := map[string]string{}
		if err := json.Unmarshal(b, &texts); err != nil {
			t.Fatal(err)
		}
		for _, id := range want {
			for _, k := range []string{"warn.rule_", "warn.about_"} {
				if texts[k+id] == "" {
					t.Errorf("%s: no text %s", lang, k+id)
				}
			}
		}
	}
	var doc any
	if err := json.Unmarshal(web.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	lists := 0
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case map[string]any:
			if enum, ok := x["enum"].([]any); ok && slices.Contains(enum, any("host_key")) && slices.Contains(enum, any("folders")) {
				lists++
				var have []string
				for _, v := range enum {
					have = append(have, fmt.Sprint(v))
				}
				if slices.Sort(have); !slices.Equal(have, want) {
					t.Errorf("rules described: %v, there are: %v", have, want)
				}
			}
			for _, v := range x {
				walk(v)
			}
		case []any:
			for _, v := range x {
				walk(v)
			}
		}
	}
	if walk(doc); lists < 6 {
		t.Fatalf("only %d lists of rules found", lists)
	}
}

func TestBootstrapFirst(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if made, err := e.auth.BootstrapFirst(ctx, " First@Example.com "); err != nil || !made {
		t.Fatalf("first: %v %v", made, err)
	}
	if made, err := e.auth.BootstrapFirst(ctx, "second@example.com"); err != nil || made {
		t.Fatalf("second: %v %v", made, err)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE email IN ('first@example.com', 'second@example.com')`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("users: %d %v", n, err)
	}
	if _, err := e.auth.BootstrapFirst(ctx, "kein-mail"); err != nil {
		t.Fatalf("invalid address must not matter once an admin exists: %v", err)
	}
}

func TestMailTemplates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.admin()
	anna := e.client()
	anna.login("anna@example.com")
	anna.must("GET", "/mail-templates", nil, nil, 403)
	anna.must("PUT", "/mail-templates/login/de", map[string]string{"subject": "S", "body": "{{link}}"}, nil, 403)
	var all []manage.MailTemplate
	a.must("GET", "/mail-templates", nil, &all, 200)
	if len(all) != 2*len(mailtpl.Kinds) || all[0].Key != "login" || all[0].Custom || all[0].Text != all[0].Default {
		t.Fatalf("templates: %+v", all)
	}
	a.must("PUT", "/mail-templates/login/de", map[string]string{"subject": "S", "body": "ohne Link"}, nil, 400)
	a.must("PUT", "/mail-templates/login/de", map[string]string{"subject": "S", "body": "{{title}} {{link}}"}, nil, 400)
	a.must("PUT", "/mail-templates/nope/de", map[string]string{"subject": "S", "body": "{{link}}"}, nil, 404)
	a.must("PUT", "/mail-templates/login/fr", map[string]string{"subject": "S", "body": "{{link}}"}, nil, 404)
	a.must("PUT", "/mail-templates/login/de", map[string]string{"subject": "Willkommen bei {{nope}}", "body": "{{link}}"}, nil, 400)
	a.must("PUT", "/mail-templates/login/de", map[string]string{"subject": "Dein Zugang zum Inventar", "body": "Servus,\n\n{{link}}\n\nDein Team\n"}, nil, 200)

	// the changed text is used, and logging in still works with it
	bea := e.client()
	bea.login("bea@example.com")
	var subj string
	if err := e.pool.QueryRow(ctx, `SELECT subject FROM mail_outbox WHERE to_addr='bea@example.com' ORDER BY id DESC LIMIT 1`).Scan(&subj); err != nil {
		t.Fatal(err)
	}
	if subj != "Dein Zugang zum Inventar" {
		t.Fatalf("login mail: %q", subj)
	}
	// values are never read as placeholders, and the subject stays one line
	a.must("PUT", "/mail-templates/welcome/de", map[string]string{"subject": "Hallo {{name}}", "body": "{{expires}}: {{link}}"}, nil, 200)
	e.exec(`UPDATE users SET name='{{link}} Fest' WHERE email='anna@example.com'`)
	subj, body, err := mailtpl.Render(ctx, e.pool, "welcome", "de", "anna@example.com", map[string]string{"expires": "{{link}}\r\n", "link": "L"})
	if err != nil || subj != "Hallo {{link}} Fest" || body != "{{link}}\r\n: L" {
		t.Fatalf("welcome: %q %q %v", subj, body, err)
	}
	// common placeholders: name and address of the recipient, name of the app
	a.must("PUT", "/mail-templates/welcome/en", map[string]string{"subject": "{{site}}: {{email}}", "body": "Hi {{name}} ({{email}}), {{link}}"}, nil, 200)
	a.must("PUT", "/me", map[string]any{"name": "Ada Admin"}, nil, 200)
	subj, body, err = mailtpl.Render(ctx, e.pool, "welcome", "en", "admin@example.com", map[string]string{"link": "L"})
	if err != nil || subj != "Serverinventar: admin@example.com" || body != "Hi Ada Admin (admin@example.com), L" {
		t.Fatalf("common vars: %q %q %v", subj, body, err)
	}
	a.must("PUT", "/mail-templates/login/en", map[string]string{"subject": "Login", "body": "{{link}} {{expires}}"}, nil, 200)
	a.must("PUT", "/mail-templates/login/en", map[string]string{"subject": "Login", "body": "{{link}} {{owner}}"}, nil, 400)
	a.must("DELETE", "/mail-templates/login/en", nil, nil, 200)
	a.must("DELETE", "/mail-templates/welcome/en", nil, nil, 200)
	a.must("GET", "/mail-templates", nil, &all, 200)
	if !all[0].Custom || all[0].Text.Subject != "Dein Zugang zum Inventar" || all[1].Custom {
		t.Fatalf("after save: %+v", all[:2])
	}

	// reset brings back the default; both changes are in the change log
	a.must("DELETE", "/mail-templates/login/de", nil, nil, 200)
	a.must("GET", "/mail-templates", nil, &all, 200)
	if all[0].Custom || all[0].Text != all[0].Default {
		t.Fatalf("after reset: %+v", all[0])
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action IN ('mailtpl.save','mailtpl.reset')`).Scan(&n); err != nil || n != 7 { // 3 + 2 saves and 2 resets of the placeholder check
		t.Fatalf("audit: %d %v", n, err)
	}
}

func TestBranding(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	anna := e.client()
	anna.login("anna@example.com")
	anna.must("PUT", "/branding", map[string]string{"name": "X"}, nil, 403)
	anna.must("PUT", "/branding/logo", map[string]string{"data": ""}, nil, 403)
	a.must("PUT", "/branding", map[string]string{"accent": "blue"}, nil, 400)
	a.must("PUT", "/branding", map[string]string{"accent": "#ffff00"}, nil, 400)      // too light on white
	a.must("PUT", "/branding", map[string]string{"accent_dark": "#202020"}, nil, 400) // too dark on dark
	a.must("PUT", "/branding", map[string]string{"name": strings.Repeat("x", 61)}, nil, 400)
	a.must("PUT", "/branding", map[string]string{"name": "  Rechenzentrum   Nord ", "accent": "#005A32", "accent_dark": "#9be7b4"}, nil, 200)
	var site struct {
		Brand      map[string]any `json:"brand"`
		BrandName  string         `json:"brand_name"`
		ThemeColor string         `json:"theme_color"`
	}
	anna.must("GET", "/site", nil, &site, 200)
	if site.BrandName != "Rechenzentrum Nord" || site.ThemeColor != "#005a32" || site.Brand["logo"] != float64(0) {
		t.Fatalf("site: %+v", site)
	}
	get := func(path string) (int, string, []byte) {
		res, err := http.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header.Get("Content-Type"), b
	}
	if code, ct, css := get("/theme.css"); code != 200 || !strings.HasPrefix(ct, "text/css") || !strings.Contains(string(css), "--accent: #005a32;") {
		t.Fatalf("theme.css: %d %s %s", code, ct, css)
	}
	if code, _, _ := get("/logo.png"); code != 404 {
		t.Fatalf("logo without upload: %d", code)
	}

	// logo: only real PNG/JPEG within the limits; it is stored again as PNG
	pngOf := func(w, h int) string {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	a.must("PUT", "/branding/logo", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("<svg onload=alert(1)>"))}, nil, 400)
	a.must("PUT", "/branding/logo", map[string]string{"data": "kein base64"}, nil, 400)
	a.must("PUT", "/branding/logo", map[string]string{"data": pngOf(2000, 20)}, nil, 400)
	a.must("PUT", "/branding/logo", map[string]string{"data": pngOf(64, 32)}, nil, 200)
	code, ct, img := get("/logo.png")
	if code != 200 || ct != "image/png" {
		t.Fatalf("logo: %d %s", code, ct)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(img)); err != nil || cfg.Width != 64 || cfg.Height != 32 {
		t.Fatalf("logo image: %+v %v", cfg, err)
	}
	anna.must("GET", "/site", nil, &site, 200)
	if site.Brand["logo"] != float64(1) {
		t.Fatalf("logo version: %+v", site.Brand)
	}
	a.must("DELETE", "/branding/logo", nil, nil, 200)
	if code, _, _ := get("/logo.png"); code != 404 {
		t.Fatalf("logo after delete: %d", code)
	}
	// back to the defaults
	a.must("PUT", "/branding", map[string]string{"name": "", "accent": "", "accent_dark": ""}, nil, 200)
	anna.must("GET", "/site", nil, &site, 200)
	if site.BrandName != "Serverinventar" || site.ThemeColor != "#2f2a8f" {
		t.Fatalf("defaults: %+v", site)
	}
}

func TestSessionDays(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.admin()
	anna := e.client()
	anna.login("anna@example.com")
	anna.must("GET", "/session-days", nil, nil, 403)
	var d auth.SessionDays
	a.must("GET", "/session-days", nil, &d, 200)
	if d != (auth.SessionDays{Passkey: 30, Link: 7}) {
		t.Fatalf("defaults: %+v", d)
	}
	a.must("PUT", "/session-days", map[string]int{"passkey_days": -1, "link_days": 7}, nil, 400)
	a.must("PUT", "/session-days", map[string]int{"passkey_days": 0, "link_days": 0}, nil, 200)
	bert := e.client()
	bert.login("bert@example.com")
	var exp time.Time
	if err := e.pool.QueryRow(ctx, `SELECT max(s.expires_at) FROM sessions s JOIN users u ON u.id=s.user_id WHERE u.email='bert@example.com'`).Scan(&exp); err != nil || time.Until(exp) < 50*365*24*time.Hour {
		t.Fatalf("unlimited session: %v %v", exp, err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT max(s.expires_at) FROM sessions s JOIN users u ON u.id=s.user_id WHERE u.email='anna@example.com'`).Scan(&exp); err != nil || time.Until(exp) > 7*24*time.Hour+time.Minute {
		t.Fatalf("7-day session: %v %v", exp, err)
	}
	// log out everywhere: all sessions of anna end, others stay
	anna2 := e.client()
	anna2.login("anna@example.com")
	anna.must("POST", "/auth/logout-all", nil, nil, 200)
	anna2.must("GET", "/me/passkeys", nil, nil, 401)
	bert.must("GET", "/me/passkeys", nil, nil, 200)
	// an expired session no longer logs in
	if _, err := e.pool.Exec(ctx, `UPDATE sessions SET expires_at = now() - interval '1 second' WHERE user_id=(SELECT id FROM users WHERE email='bert@example.com')`); err != nil {
		t.Fatal(err)
	}
	bert.must("GET", "/me/passkeys", nil, nil, 401)
}

// A login that cannot be checked is an error: nobody may look logged out, and
// no key wrong, only because the database did not answer.
func TestLoginNotChecked(t *testing.T) {
	e := newEnv(t)
	anna := e.client()
	anna.login("anna@example.com")
	var key struct {
		Token string `json:"token"`
	}
	anna.must("POST", "/me/apikeys", map[string]string{"name": "x"}, &key, 201)
	app := e.client()
	app.bearer = key.Token
	for _, table := range []string{"sessions", "api_keys"} {
		if _, err := e.pool.Exec(context.Background(), `ALTER TABLE `+table+` RENAME TO away`); err != nil {
			t.Fatal(err)
		}
		c := map[string]*client{"sessions": anna, "api_keys": app}[table]
		c.must("GET", "/me", nil, nil, 500)
		if _, err := e.pool.Exec(context.Background(), `ALTER TABLE away RENAME TO `+table); err != nil {
			t.Fatal(err)
		}
		c.must("GET", "/me/passkeys", nil, nil, 200)
	}
}

func TestPushNotifications(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	anna := e.client()
	anna.login("anna@example.com")

	// fake push service: answers with the next status and keeps what it got
	var mu sync.Mutex
	status := http.StatusCreated
	var got []*http.Request
	var bodies [][]byte
	ps := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		got, bodies = append(got, r), append(bodies, b)
		w.WriteHeader(status)
	}))
	defer ps.Close()
	e.push.Client = ps.Client()
	e.push.AllowEndpoint = func(u string) bool { return strings.HasPrefix(u, ps.URL+"/") }

	var key struct{ Key string }
	anna.must("GET", "/push/key", nil, &key, 200)
	if k, err := base64.RawURLEncoding.DecodeString(key.Key); err != nil || len(k) != 65 {
		t.Fatalf("key: %q %v", key.Key, err)
	}
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)
	sub := func(endpoint string) map[string]any { // as PushSubscription.toJSON() sends it
		return map[string]any{"endpoint": endpoint, "expirationTime": nil, "keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(secret)}}
	}
	anna.must("POST", "/me/push", sub("https://example.com/push/1"), nil, 400) // not a push service
	anna.must("POST", "/me/push", sub(ps.URL+"/push/1"), nil, 200)
	var st struct {
		Devices int
		This    bool
	}
	anna.must("POST", "/me/push/status", map[string]string{"endpoint": ps.URL + "/push/1"}, &st, 200)
	if st.Devices != 1 || !st.This {
		t.Fatalf("status: %+v", st)
	}

	mails := func(subject string) int {
		var n int
		if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM mail_outbox WHERE to_addr='anna@example.com' AND subject=$1`, subject).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	instead := ""
	notify := func(subject string) {
		t.Helper()
		if err := push.Enqueue(ctx, e.pool, int64(e.count(`SELECT id::int FROM users WHERE email='anna@example.com'`)), "anna@example.com", subject, instead, "https://inventar.example.com/#/profile"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.push.SendDue(ctx); err != nil {
			t.Fatal(err)
		}
	}

	notify("Eins")
	if mails("Eins") != 0 || len(got) != 1 {
		t.Fatalf("device: mails %d, pushes %d", mails("Eins"), len(got))
	}
	r := got[0]
	if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("TTL") == "" {
		t.Fatalf("headers: %v", r.Header)
	}
	if r.Header.Get("Urgency") != "high" { // the default: at once, also in power saving
		t.Fatalf("urgency: %q", r.Header.Get("Urgency"))
	}
	var msg struct{ Title, Body, URL string }
	if err := json.Unmarshal(decryptPush(t, ua, secret, bodies[0]), &msg); err != nil || msg.Title != "Eins" || msg.Body != "" || msg.URL != "https://inventar.example.com/#/profile" {
		t.Fatalf("message: %+v %v", msg, err)
	}

	// the mail that would go instead is not needed when a device got the message
	instead = "Text"
	notify("Zwei")
	if mails("Zwei") != 0 || len(got) != 2 {
		t.Fatalf("push only: mails %d, pushes %d", mails("Zwei"), len(got))
	}

	// urgency: the admin sets the default, each device may choose its own
	var ust struct {
		Urgency        string
		DefaultUrgency string `json:"default_urgency"`
	}
	anna.must("POST", "/me/push/status", map[string]string{"endpoint": ps.URL + "/push/1"}, &ust, 200)
	if ust.Urgency != "" || ust.DefaultUrgency != "high" {
		t.Fatalf("urgency status: %+v", ust)
	}
	a := e.admin()
	anna.must("GET", "/push-urgency", nil, nil, 403)
	anna.must("PUT", "/push-urgency", map[string]string{"urgency": "normal"}, nil, 403)
	a.must("PUT", "/push-urgency", map[string]string{"urgency": "sofort"}, nil, 400)
	a.must("PUT", "/push-urgency", map[string]string{"urgency": "normal"}, nil, 200)
	var pu auth.PushUrgency
	a.must("GET", "/push-urgency", nil, &pu, 200)
	if pu.Urgency != "normal" {
		t.Fatalf("default urgency: %+v", pu)
	}
	urgency := func() string { t.Helper(); mu.Lock(); defer mu.Unlock(); return got[len(got)-1].Header.Get("Urgency") }
	notify("Zwei b")
	if u := urgency(); u != "normal" {
		t.Fatalf("default normal: %q", u)
	}
	anna.must("POST", "/me/push/urgency", map[string]string{"endpoint": ps.URL + "/push/1", "urgency": "sofort"}, nil, 400)
	anna.must("POST", "/me/push/urgency", map[string]string{"endpoint": ps.URL + "/push/9", "urgency": "high"}, nil, 404)
	anna.must("POST", "/me/push/urgency", map[string]string{"endpoint": ps.URL + "/push/1", "urgency": "high"}, nil, 200)
	anna.must("POST", "/me/push/status", map[string]string{"endpoint": ps.URL + "/push/1"}, &ust, 200)
	if ust.Urgency != "high" || ust.DefaultUrgency != "normal" {
		t.Fatalf("own urgency: %+v", ust)
	}
	notify("Zwei c")
	if u := urgency(); u != "high" {
		t.Fatalf("own high: %q", u)
	}
	anna.must("POST", "/me/push/urgency", map[string]string{"endpoint": ps.URL + "/push/1", "urgency": ""}, nil, 200) // back to the default
	notify("Zwei d")
	if u := urgency(); u != "normal" {
		t.Fatalf("back to default: %q", u)
	}
	a.must("PUT", "/push-urgency", map[string]string{"urgency": "high"}, nil, 200)
	// the device is gone: it is removed and the mail goes instead
	status = http.StatusGone
	notify("Drei")
	if mails("Drei") != 1 {
		t.Fatal("no mail after the device was gone")
	}
	anna.must("POST", "/me/push/status", map[string]string{"endpoint": ps.URL + "/push/1"}, &st, 200)
	if st.Devices != 0 {
		t.Fatalf("device not removed: %+v", st)
	}
	// without devices the mail goes
	notify("Vier")
	if mails("Vier") != 1 || len(got) != 6 {
		t.Fatalf("no device: mails %d, pushes %d", mails("Vier"), len(got))
	}
	// the push service is busy: try again later; nothing waits with a token after giving up
	status = http.StatusCreated
	anna.must("POST", "/me/push", sub(ps.URL+"/push/2"), nil, 200)
	status = http.StatusServiceUnavailable
	notify("Fünf")
	var waiting int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM push_outbox WHERE attempts=1`).Scan(&waiting); err != nil || waiting != 1 {
		t.Fatalf("retry: %d %v", waiting, err)
	}
	// remove the device; the one offer is noted; the data export lists devices
	anna.must("POST", "/me/push/remove", map[string]string{"endpoint": ps.URL + "/push/2"}, nil, 200)
	anna.must("POST", "/me/push-asked", nil, nil, 200)
	var me struct{ User auth.Principal }
	anna.must("GET", "/me", nil, &me, 200)
	if !me.User.PushAsked {
		t.Fatalf("me: %+v", me.User)
	}
}

// decryptPush reads an aes128gcm message as a browser does (RFC 8291).
func decryptPush(t *testing.T, ua *ecdh.PrivateKey, secret, msg []byte) []byte {
	t.Helper()
	salt, idlen := msg[:16], int(msg[20])
	asPub := msg[21 : 21+idlen]
	as, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := ua.ECDH(as)
	info := append(append([]byte("WebPush: info\x00"), ua.PublicKey().Bytes()...), asPub...)
	ikm, _ := hkdf.Key(sha256.New, shared, secret, string(info), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, msg[21+idlen:], nil)
	if err != nil || plain[len(plain)-1] != 2 {
		t.Fatalf("decrypt: %v", err)
	}
	return plain[:len(plain)-1]
}

func TestWelcomeMail(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	ctx := context.Background()
	var created struct{ ID int64 }
	a.must("POST", "/users", map[string]any{"email": "neu@example.com", "name": "Neu"}, &created, 200)
	first := e.lastLink("neu@example.com")
	mails := e.mailsTo("neu@example.com")
	if first == "" || len(mails) != 1 || !strings.Contains(mails[0], "Hallo Neu,") || !strings.Contains(mails[0], "neu@example.com") {
		t.Fatalf("welcome mail: %q", mails)
	}
	var exp time.Time
	if err := e.pool.QueryRow(ctx, `SELECT expires_at FROM login_links WHERE email='neu@example.com' AND welcome`).Scan(&exp); err != nil || time.Until(exp) < 6*24*time.Hour {
		t.Fatalf("welcome link expiry: %v %v", exp, err)
	}
	confirmed := func() bool {
		var users []auth.User
		a.must("GET", "/users", nil, &users, 200)
		for _, u := range users {
			if u.ID == created.ID {
				return u.Confirmed
			}
		}
		t.Fatal("user missing")
		return false
	}
	if confirmed() {
		t.Fatal("new account counts as confirmed")
	}
	// sending again replaces the link
	a.must("POST", fmt.Sprintf("/users/%d/welcome", created.ID), nil, nil, 200)
	second := e.lastLink("neu@example.com")
	if second == "" || second == first {
		t.Fatal("no new welcome link")
	}
	u := e.client()
	u.must("POST", "/auth/link/consume", map[string]string{"token": first}, nil, 400)
	u.must("POST", "/auth/link/consume", map[string]string{"token": second}, nil, 200)
	u.must("POST", "/auth/link/consume", map[string]string{"token": second}, nil, 400)
	if !confirmed() {
		t.Fatal("not confirmed after login")
	}
	a.must("POST", fmt.Sprintf("/users/%d/welcome", created.ID), nil, nil, 409)
	u.must("POST", fmt.Sprintf("/users/%d/welcome", created.ID), nil, nil, 403)
	a.must("POST", "/users/999999/welcome", nil, nil, 404)
	// at most 5 links an hour
	a.must("POST", "/users", map[string]any{"email": "viel@example.com"}, &created, 200)
	for range 4 {
		a.must("POST", fmt.Sprintf("/users/%d/welcome", created.ID), nil, nil, 200)
	}
	a.must("POST", fmt.Sprintf("/users/%d/welcome", created.ID), nil, nil, 429)
	// cleanup keeps welcome links until they expire
	if _, err := e.pool.Exec(ctx, `UPDATE login_links SET created_at = now() - interval '3 days' WHERE email='viel@example.com'`); err != nil {
		t.Fatal(err)
	}
	if err := e.auth.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM login_links WHERE email='viel@example.com' AND expires_at > now()`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("valid welcome links after cleanup: %d %v", n, err)
	}
}

func TestTimeZone(t *testing.T) {
	e := newEnv(t)
	anna := e.client()
	anna.login("anna@example.com")
	for _, bad := range []string{"Mars/Olympus", "../etc/passwd", "/etc/localtime", "Local", strings.Repeat("A", 65)} {
		anna.must("PUT", "/me", map[string]any{"name": "Anna", "lang": "de", "time_zone": bad}, nil, 400)
	}
	anna.must("PUT", "/me", map[string]any{"name": "Anna", "lang": "de", "time_zone": "America/New_York"}, nil, 200)
	anna.must("PUT", "/me", map[string]any{"name": "Anna", "lang": "de"}, nil, 200) // missing = unchanged
	var me struct {
		User struct {
			TimeZone string `json:"time_zone"`
		}
	}
	anna.must("GET", "/me", nil, &me, 200)
	if me.User.TimeZone != "America/New_York" {
		t.Fatalf("time zone %q", me.User.TimeZone)
	}
	// mails name times in the person's zone
	a := e.admin()
	a.must("PUT", "/mail-templates/login/de", map[string]string{"subject": "Link", "body": "{{link}} bis {{expires}}"}, nil, 200)
	anna.must("POST", "/auth/link", map[string]string{"email": "anna@example.com"}, nil, 200)
	mails := e.mailsTo("anna@example.com")
	if m := mails[len(mails)-1]; !strings.Contains(m, "(EST)") && !strings.Contains(m, "(EDT)") {
		t.Errorf("chosen zone not used:\n%s", m)
	}
	// back to automatic
	anna.must("PUT", "/me", map[string]any{"name": "Anna", "lang": "de", "time_zone": ""}, nil, 200)
	anna.must("GET", "/me", nil, &me, 200)
	if me.User.TimeZone != "" {
		t.Fatalf("time zone %q", me.User.TimeZone)
	}
}
