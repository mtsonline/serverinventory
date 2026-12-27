package plaintext

import (
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	const canary = "geheimXY7"
	for name, text := range map[string]string{
		"label":        "Passwort: geheimXY7",
		"next line":    "Password:\n\ngeheimXY7\nweiter",
		"no colon":     "Kennwort\ngeheimXY7",
		"in a comment": "# password is\n# geheimXY7\nport 80",
		"fence":        "Zugang mit Passwort:\n```\ngeheimXY7\n```\n",
		"section":      "# Server\n\n## Zugangsdaten\n\nmax geheimXY7\n\n### mehr\n\neva geheimXY7\n\n## Danach\n\nText",
		"underlined":   "Logins\n------\n\nmax geheimXY7\n\nanna geheimXY7",
		"table":        "| Server | Login | Wert |\n|---|---|---|\n| web01 | max | geheimXY7 |",
		"csv":          "server;user;x\nweb01;max;geheimXY7",
		"yaml":         "db:\n  password: >\n    geheimXY7\n    geheimXY7\n  port: 1",
		"yaml list":    "secrets:\n  - geheimXY7\n\n  - geheimXY7\nport: 1",
		"url":          "backup nach https://max:geheimXY7@example.com/",
		"key":          "-----BEGIN PRIVATE KEY-----\nabc\ngeheimXY7\n-----END PRIVATE KEY-----",
		"root":         "root / geheimXY7",
		"admin":        "Admin: geheimXY7",
		"random":       "Wert aGeheimXY7bQ9zR4 geheimXY7",
	} {
		got := Clean(text, "doc")
		if strings.Contains(got, canary) {
			t.Errorf("%s: a secret is left:\n%s", name, got)
		}
		if strings.Count(got, "\n") != strings.Count(text, "\n") {
			t.Errorf("%s: the number of lines changed", name)
		}
	}
	for _, text := range []string{"## Danach", "Betreuer: Max Muster <max.muster@example.com>, Tel. +43 1 234567-89", "Administrator: Max Muster", "server_name shop.example.com www.shop.example.com;",
		"Die Seite https://shop.example.com/de/ueber-uns läuft auf web01.example.com (192.0.2.17, 2001:db8::17).", "Rechtsgrundlage: Art. 6 Abs. 1 lit. b DSGVO", "purpose: Newsletter der Stadtbibliothek-Zweigstelle"} {
		if got := Clean(text, "doc"); got != text {
			t.Errorf("%q became %q", text, got)
		}
	}
	if got := Clean("# Server\n\n## Zugangsdaten\n\nx\n\n## Danach\n\nText", "doc"); !strings.HasSuffix(got, "## Danach\n\nText") {
		t.Errorf("too much went: %q", got)
	}
	if got := Clean("## a\n\nroot geheimXY7\n\n## b\n\n## Token b\n\nx", "doc"); got != "## a\n\n[…]\n\n## b\n\n## […]\n\n[…]" {
		t.Errorf("headings: %q", got)
	}
	if got := Clean("db:\n  password: x\n  port: 1", "config"); !strings.HasSuffix(got, "port: 1") {
		t.Errorf("too much went: %q", got)
	}
}

func TestWanted(t *testing.T) {
	for name, want := range map[string]bool{"README.md": true, "docs/web01.txt": true, "sites-available/shop.example.com": true, "Caddyfile": true, "hosts.yml": true, "README": true,
		".env": false, "a/.env.local": false, "id_ed25519": false, "tls/server.key": false, "wp-config.php": false, "secrets.yml": false, "passwords.txt": false, "Kennwörter.md": false, "vault/x.md": false,
		"dump.sql": false, "a.png": false, ".git/config": false, ".gitignore": false, "node_modules/x/README.md": false, "main.go": false} {
		if Wanted(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}
