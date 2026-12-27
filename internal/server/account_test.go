package server_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/manage"
)

func (e *env) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func TestExportMine(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	u := e.client()
	u.login("anna@example.com")
	u.must("POST", "/me/apikeys", map[string]string{"name": "Skript"}, nil, 201)
	var d manage.MyData
	u.must("GET", "/me/export", nil, &d, 200)
	if d.Account["email"] != "anna@example.com" || len(d.Sessions) != 1 || len(d.APIKeys) != 1 || len(d.Activity) != 1 {
		t.Fatalf("export: %+v", d)
	}
	raw, _ := json.Marshal(d)
	for _, s := range []string{"token", "credential", "admin@example.com"} {
		if strings.Contains(string(raw), s) {
			t.Fatalf("export contains %q: %s", s, raw)
		}
	}
	var ad manage.MyData
	a.must("GET", "/me/export", nil, &ad, 200)
	if len(ad.Roles) != 1 || ad.Roles[0]["role"] != "admin" {
		t.Fatalf("admin export: %+v", ad)
	}
	e.client().must("GET", "/me/export", nil, nil, 401)
}

func TestDeleteSelf(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	a.must("DELETE", "/me", map[string]string{"confirm": "admin@example.com"}, nil, 409) // last admin
	u := e.client()
	u.login("anna@example.com")
	u.must("PUT", "/me", map[string]any{"name": "Anna", "lang": "de", "time_zone": "Europe/Berlin"}, nil, 200)
	u.must("POST", "/me/apikeys", map[string]string{"name": "Skript"}, nil, 201)
	e.exec(`UPDATE users SET username='anna.a' WHERE email='anna@example.com'`)
	u.must("DELETE", "/me", map[string]string{"confirm": "bert@example.com"}, nil, 400)
	u.must("DELETE", "/me", map[string]string{"confirm": " Anna@Example.com "}, nil, 200)
	var after struct{ User *auth.Principal }
	u.must("GET", "/me", nil, &after, 200)
	if after.User != nil {
		t.Fatalf("still logged in: %+v", after.User)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE email='anna@example.com' OR (kind='deleted' AND (name<>'' OR time_zone<>'' OR username IS NOT NULL))`); n != 0 {
		t.Fatalf("user data left: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM api_keys`) + e.count(`SELECT count(*) FROM mail_outbox WHERE to_addr='anna@example.com'`); n != 0 {
		t.Fatalf("keys or addresses left: %d", n)
	}
	// the anonymous account goes once the change log no longer mentions it
	if err := e.manage.Purge(t.Context()); err != nil || e.count(`SELECT count(*) FROM users WHERE kind='deleted'`) != 1 {
		t.Fatalf("purged too early: %v", err)
	}
	e.exec(`UPDATE audit_log SET at = now() - interval '10 years'`)
	if err := e.manage.Purge(t.Context()); err != nil || e.count(`SELECT count(*) FROM users WHERE kind='deleted'`) != 0 || e.count(`SELECT count(*) FROM audit_log`) != 0 {
		t.Fatalf("not purged: %v", err)
	}
}

// TestRetention: limits, and only what is older than the periods goes.
func TestRetention(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	u := e.client()
	u.login("anna@example.com")
	u.must("GET", "/retention", nil, nil, 403)
	u.must("PUT", "/retention", manage.Retention{AuditDays: 30, MailDays: 1, TrashDays: 30}, nil, 403)
	for _, bad := range []manage.Retention{{AuditDays: 29, MailDays: 1, TrashDays: 30}, {AuditDays: 30, MailDays: 0, TrashDays: 30}, {AuditDays: 3651, MailDays: 1, TrashDays: 30}, {AuditDays: 30, MailDays: 3651, TrashDays: 30}, {AuditDays: 30, MailDays: 1}} {
		a.must("PUT", "/retention", bad, nil, 400)
	}
	a.must("PUT", "/retention", manage.Retention{AuditDays: 30, MailDays: 10, TrashDays: 30}, nil, 200)
	var r manage.Retention
	a.must("GET", "/retention", nil, &r, 200)
	if r != (manage.Retention{AuditDays: 30, MailDays: 10, TrashDays: 30}) {
		t.Fatalf("retention: %+v", r)
	}
	e.exec(`DELETE FROM mail_outbox`)
	e.exec(`DELETE FROM audit_log`)
	e.exec(`INSERT INTO mail_outbox (to_addr, subject, body, sent_at, created_at) VALUES
		('a@example.com', 'alt', '', now() - interval '11 days', now()), ('a@example.com', 'neu', '', now() - interval '9 days', now()),
		('a@example.com', 'aufgegeben', '', NULL, now() - interval '11 days'), ('a@example.com', 'wartet', 'x', NULL, now() - interval '11 days')`)
	e.exec(`INSERT INTO audit_log (action, entity, at) VALUES ('role.save', 'alt', now() - interval '31 days'), ('role.save', 'neu', now() - interval '29 days')`)
	if err := e.manage.Purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	var mails, log string
	if err := e.pool.QueryRow(t.Context(), `SELECT (SELECT string_agg(subject, ' ' ORDER BY subject) FROM mail_outbox), (SELECT string_agg(entity, ' ') FROM audit_log)`).Scan(&mails, &log); err != nil || mails != "neu wartet" || log != "neu" {
		t.Fatalf("left: %q %q %v", mails, log, err)
	}
}

// TestFreshLogin: changes that give lasting access need a login a short
// while ago; reading and other changes do not.
func TestFreshLogin(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var role, group struct{ ID int64 }
	a.must("POST", "/roles", map[string]any{"name": "Revision", "perms": []string{"core.audit.read"}}, &role, 200)
	a.must("POST", "/groups", map[string]any{"name": "Technik"}, &group, 200)
	e.exec(`UPDATE sessions SET created_at = now() - interval '16 minutes'`)
	rp, gp := fmt.Sprintf("/roles/%d", role.ID), fmt.Sprintf("/groups/%d", group.ID)
	for _, c := range [][2]string{
		{"POST", "/users"}, {"PUT", "/users/1"}, {"POST", "/users/1/welcome"}, {"POST", "/roles"}, {"PUT", rp}, {"DELETE", rp},
		{"POST", "/groups"}, {"PUT", gp}, {"DELETE", gp}, {"PUT", "/login-settings"}, {"PUT", "/directory"}, {"PUT", "/session-days"},
		{"POST", "/me/apikeys"}, {"POST", "/me/passkeys/begin"}, {"POST", "/me/passkeys/finish"}, {"DELETE", "/me/passkeys/00"}, {"DELETE", "/me"},
		{"POST", "/credentials"}, {"PUT", "/credentials/1"}, {"DELETE", "/credentials/1"}, {"POST", "/host-keys/decide"},
		{"PUT", "/connection"}, {"PUT", "/hosts/1/connection"}, {"PUT", "/lists/1/connection"}, {"PUT", "/networks/1/connection"},
	} {
		var fail struct{ Error struct{ Code string } }
		a.must(c[0], c[1], map[string]any{}, &fail, 403)
		if fail.Error.Code != "fresh_login" {
			t.Errorf("%s %s: %+v", c[0], c[1], fail)
		}
	}
	a.must("GET", "/users", nil, nil, 200)
	a.must("PUT", "/branding", map[string]string{"name": "Inventar"}, nil, 200)
	// logging in again in the same browser replaces the session
	a.login("admin@example.com")
	a.must("POST", "/groups", map[string]any{"name": "Netz"}, nil, 200)
	if n := e.count(`SELECT count(*) FROM sessions`); n != 1 {
		t.Fatalf("sessions: %d", n)
	}
}

// TestLastAdmin: no way takes the last administrator away.
func TestLastAdmin(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var users []auth.User
	a.must("GET", "/users", nil, &users, 200)
	var roles []auth.Role
	a.must("GET", "/roles", nil, &roles, 200)
	admin := roles[slices.IndexFunc(roles, func(r auth.Role) bool { return r.Builtin == "admin" })].ID
	var g struct{ ID int64 }
	a.must("POST", "/groups", map[string]any{"name": "Admins", "roles": []int64{admin}}, &g, 200)
	me, group := fmt.Sprintf("/users/%d", users[0].ID), fmt.Sprintf("/groups/%d", g.ID)
	a.must("PUT", me, map[string]any{"name": "Admin"}, nil, 409)
	a.must("PUT", me, map[string]any{"name": "Admin", "roles": []int64{admin}, "disabled": true}, nil, 409)
	a.must("PUT", me, map[string]any{"name": "Admin", "groups": []int64{g.ID}}, nil, 200) // from now on through the group only
	a.must("DELETE", group, nil, nil, 409)
	a.must("PUT", group, map[string]any{"name": "Admins", "roles": []int64{}}, nil, 409)
	a.must("DELETE", fmt.Sprintf("/roles/%d", admin), nil, nil, 409)
	a.must("GET", "/users", nil, nil, 200)
}

// TestRoles: names, unknown permissions, built-in roles.
func TestRoles(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var r struct{ ID int64 }
	a.must("POST", "/roles", map[string]any{"name": "Revision", "perms": []string{"core.audit.read"}}, &r, 200)
	a.must("POST", "/roles", map[string]any{"name": "REVISION", "perms": []string{}}, nil, 409)
	a.must("POST", "/roles", map[string]any{"name": " ", "perms": []string{}}, nil, 400)
	a.must("POST", "/roles", map[string]any{"name": "X", "perms": []string{"made.up"}}, nil, 400)
	u := e.client()
	u.login("anna@example.com")
	for _, p := range []string{"/audit", "/roles", "/users", "/groups"} {
		u.must("GET", p, nil, nil, 403)
	}
	var roles []auth.Role
	a.must("GET", "/roles", nil, &roles, 200)
	every := roles[slices.IndexFunc(roles, func(r auth.Role) bool { return r.Builtin == "everyone" })]
	if len(every.Perms) != 0 {
		t.Fatalf("a new account has rights without a role: %+v", every)
	}
	// the role for all accounts applies at once
	ep := fmt.Sprintf("/roles/%d", every.ID)
	a.must("PUT", ep, map[string]any{"perms": []string{"core.audit.read"}}, nil, 200)
	u.must("GET", "/audit", nil, nil, 200)
	a.must("PUT", ep, map[string]any{"perms": []string{}}, nil, 200)
	u.must("GET", "/audit", nil, nil, 403)
	a.must("DELETE", ep, nil, nil, 409)
	a.must("DELETE", fmt.Sprintf("/roles/%d", r.ID), nil, nil, 200)
	a.must("DELETE", fmt.Sprintf("/roles/%d", r.ID), nil, nil, 404)
}

// TestDisabledAccount: disabling ends the sessions, stops API keys, and a
// link mailed before no longer logs in.
func TestDisabledAccount(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	u := e.client()
	u.login("anna@example.com")
	var key struct{ Token string }
	u.must("POST", "/me/apikeys", map[string]string{"name": "Skript"}, &key, 201)
	u.must("POST", "/auth/link", map[string]string{"email": "anna@example.com"}, nil, 200)
	tok := e.lastLink("anna@example.com")
	id := e.count(`SELECT id FROM users WHERE email='anna@example.com'`)
	a.must("PUT", fmt.Sprintf("/users/%d", id), map[string]any{"disabled": true}, nil, 200)
	u.must("GET", "/me/passkeys", nil, nil, 401)
	tool := e.client()
	tool.bearer = key.Token
	tool.must("GET", "/me/passkeys", nil, nil, 401)
	u.must("POST", "/auth/link/consume", map[string]string{"token": tok}, nil, 403)
	u.must("GET", "/me/passkeys", nil, nil, 401)
}

// TestEmergencyLink: the login link from the command line.
func TestEmergencyLink(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	link, err := e.auth.EmergencyLink(t.Context(), " Admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	m := linkRe.FindStringSubmatch(link)
	if m == nil {
		t.Fatalf("link %q", link)
	}
	c := e.client()
	c.must("POST", "/auth/link/consume", map[string]string{"token": m[1]}, nil, 200)
	c.must("GET", "/users", nil, nil, 200)
	c.must("POST", "/auth/link/consume", map[string]string{"token": m[1]}, nil, 400)
	var bert struct{ ID int64 }
	a.must("POST", "/users", map[string]any{"email": "bert@example.com"}, &bert, 200)
	a.must("PUT", fmt.Sprintf("/users/%d", bert.ID), map[string]any{"disabled": true}, nil, 200)
	for _, bad := range []string{"nobody@example.com", "bert@example.com", "kein-mail"} {
		if _, err := e.auth.EmergencyLink(t.Context(), bad); err == nil {
			t.Fatalf("link for %s", bad)
		}
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action='user.emergency_link'`); n != 1 {
		t.Fatalf("change log: %d", n)
	}
}
