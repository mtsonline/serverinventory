package server_test

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/mail"
	"github.com/mtsonline/serverinventory/internal/push"
	"github.com/mtsonline/serverinventory/internal/secret"
)

// TestSecretsEncrypted: no secret can be read in a copy of the database,
// and a new key takes over the values of the previous one.
func TestSecretsEncrypted(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	a := e.admin()
	idp := newIdP(t)
	var l, d map[string]any
	a.must("GET", "/login-settings", nil, &l, 200)
	l["oidc_enabled"], l["oidc_issuer"], l["oidc_client_id"], l["oidc_client_secret"], l["oidc_new_accounts"] = true, idp.srv.URL, "serverinventory", "GEHEIM-oidc", "user"
	l["oidc_single_logout"] = true // keeps the ID token of a session
	a.must("PUT", "/login-settings", l, nil, 200)
	a.must("GET", "/directory", nil, &d, 200)
	d["url"], d["base_dn"], d["bind_password"] = "ldaps://ldap.example.com", "dc=example,dc=com", "GEHEIM-ldap"
	a.must("PUT", "/directory", d, nil, 200)
	idp.claims = idp.person("s-1", "olga@example.com", true)
	if to := idp.login(e.client(), "/"); to != "/#/" {
		t.Fatalf("login: %s", to)
	}
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := hc.Get(e.srv.URL + "/api/v1/auth/oidc/start") // a login that is not finished
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if _, err := e.push.PublicKey(ctx); err != nil {
		t.Fatal(err)
	}
	if err := mail.Enqueue(ctx, e.pool, "a@example.com", "x", "GEHEIM-mail"); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET notify_mail=false WHERE email='admin@example.com'`)
	e.exec(`INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth) SELECT id, 'https://example.com/x', '', '' FROM users WHERE email='admin@example.com'`)
	if err := push.Notify(ctx, e.pool, "admin@example.com", "x", "GEHEIM-push", "/"); err != nil {
		t.Fatal(err)
	}
	check := func() { // every column has values, all encrypted with the current key
		t.Helper()
		sample, err := secret.MailBody.Seal("x")
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range secret.Columns {
			var n, bad int
			if err := e.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE NOT starts_with(`+c.Name+`, $1)) FROM `+c.Table+` WHERE `+c.Name+` <> ''`,
				sample[:12]).Scan(&n, &bad); err != nil || n == 0 || bad != 0 {
				t.Errorf("%s.%s: %d values, %d not encrypted with the key, %v", c.Table, c.Name, n, bad, err)
			}
		}
	}
	check()
	// nothing anywhere else: search every text of the whole database
	rows, err := e.pool.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema='public'`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) < 20 {
		t.Fatalf("tables: %d %v", len(tables), err)
	}
	for _, x := range tables {
		if n := e.count(`SELECT count(*) FROM ` + pgx.Identifier{x}.Sanitize() + ` x WHERE x::text LIKE '%GEHEIM%'`); n != 0 {
			t.Errorf("%s: %d rows with a readable secret", x, n)
		}
	}
	// a changed server address must not get the stored password
	l["oidc_client_secret"], l["oidc_issuer"] = "", "https://other.example.com"
	a.must("PUT", "/login-settings", l, nil, 400)
	d["bind_password"], d["url"] = "", "ldaps://other.example.com"
	a.must("PUT", "/directory", d, nil, 400)

	// a new key without the old one: refused, nothing changes
	oldKey, newKey := bytes.Repeat([]byte{7}, secret.KeySize), bytes.Repeat([]byte{8}, secret.KeySize)
	use := func(cur []byte, old ...[]byte) {
		t.Helper()
		if err := secret.Use(cur, old...); err != nil {
			t.Fatal(err)
		}
	}
	defer use(oldKey)
	use(newKey)
	if _, err := secret.Renew(ctx, e.pool); err == nil {
		t.Fatal("started with a wrong key")
	}
	use(oldKey)
	check()
	use(newKey, oldKey)
	if n, err := secret.Renew(ctx, e.pool); err != nil || n < len(secret.Columns) {
		t.Fatalf("renewed: %d %v", n, err)
	}
	check()
	use(newKey) // the old key is no longer needed
	if n, err := secret.Renew(ctx, e.pool); err != nil || n != 0 {
		t.Fatalf("second time: %d %v", n, err)
	}
	var stored string
	if err := e.pool.QueryRow(ctx, `SELECT bind_password FROM directory_settings`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if p, err := secret.LDAPBindPassword.Open(stored); err != nil || p != "GEHEIM-ldap" {
		t.Fatalf("after the change: %q %v", p, err)
	}
}
