package sources

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/plaintext"
)

func say(list []Found) string {
	out := []string{}
	for _, f := range list {
		out = append(out, fmt.Sprintf("%d %s%d %s %s%s%s%s%s%s", f.Line, f.Thing.Kind[:1], f.Thing.ID, f.What, f.Value.Duty, or(" ", f.Value.Name), or(" ", f.Value.Email), or(" ", f.Value.Phone), or(" ", f.Value.Text), or(" ", strings.Join(f.Value.Legal, ""))))
	}
	return strings.Join(out, "\n")
}

func or(sep, s string) string {
	if s == "" {
		return ""
	}
	return sep + strings.ReplaceAll(s, "\n", "/")
}

func TestRead(t *testing.T) {
	x := NewIndex([]Thing{
		{"sites", 1, []string{"shop.example.com", "www.shop.example.com"}},
		{"sites", 2, []string{"wiki.example.com"}},
		{"sites", 3, []string{"example.com/blog"}},
		{"sites", 4, []string{"example.com"}},
		{"sites", 5, []string{"xn--mller-kva.example"}},
		{"hosts", 1, []string{"web01", "web01.example.com", "192.0.2.17"}},
		{"hosts", 2, []string{"mail", "2001:db8::17"}},
	})
	at := []*Thing{{Kind: "sites", ID: 9}}
	for _, c := range []struct{ name, kind, text, want string }{
		{"heading", "doc", "# Webseiten\n\n## shop.example.com\n\nBetreuer: Max Muster <max@example.com>\nZweck: Bestellungen annehmen\n\n## wiki.example.com\n\n- **Fachlich zuständig:** Eva Beispiel, Tel. +43 1 234567\n",
			"5 s1 contact technical Max Muster max@example.com\n6 s1 purpose  Bestellungen annehmen\n10 s2 contact business Eva Beispiel +43 1 234567"},
		{"below a heading that had to go", "doc", "## shop.example.com\n\n## wiki.example.com Token abc\n\n## Danach\n\nKontakt: Max Muster", "7 s9 contact business Max Muster"},
		{"list", "doc", "- shop.example.com: Owner: Max Muster\n- wiki.example.com\n  Kontakt: Team Netz\n", "1 s1 contact business Max Muster\n3 s2 contact business Team Netz"},
		{"two things, no guess", "doc", "shop.example.com\nwiki.example.com\nKontakt: Max Muster\n", ""},
		{"table", "doc", "| Seite | Zuständig | Löschfrist |\n|---|---|---|\n| shop.example.com | Max Muster | 7 Jahre |\n| wiki.example.com | – | 30 Tage |\n",
			"3 s1 contact business Max Muster\n3 s1 retention  7 Jahre\n4 s2 retention  30 Tage"},
		{"small table", "doc", "## web01\n\n| Technik | Max Muster |\n|---|---|\n", "3 h1 contact technical Max Muster"},
		{"yaml", "config", "sites:\n  - name: shop.example.com\n    owner: max@example.com\n    legal basis: Art. 6 (1) (b)\n  - name: wiki.example.com\n    owner: Eva Beispiel\n",
			"3 s1 contact business max@example.com max@example.com\n4 s1 legal  b\n6 s2 contact business Eva Beispiel"},
		{"nginx", "config", "server {\n  # Betreuer: Max Muster\n  listen 80;\n  server_name shop.example.com;\n}\n\n# Kontakt: Eva Beispiel\nserver {\n  server_name wiki.example.com;\n}\n",
			"2 s1 contact technical Max Muster\n7 s2 contact business Eva Beispiel"},
		{"below", "doc", "# web01.example.com\n\n### Ansprechpartner\n\nMax Muster\nmax@example.com\nTel.: 01 234567\n", "3 h1 contact business Max Muster max@example.com 01 234567"},
		{"folder of a domain", "doc", "https://example.com/blog/2026: Kontakt: Max Muster\n\nhttps://example.com/: Kontakt: Eva Beispiel", "1 s3 contact business Max Muster\n3 s4 contact business Eva Beispiel"},
		{"address, idn", "doc", "192.0.2.17 Wartung: Team Netz\n\nmüller.example Zweck: Vereinsseite\n\n2001:db8::17 Kontakt: Max Muster", "1 h1 contact technical Team Netz\n3 s5 purpose  Vereinsseite\n5 h2 contact business Max Muster"},
		{"common word is no server", "doc", "mail Kontakt: Max Muster", "1 s9 contact business Max Muster"},
		{"file", "doc", "Rechtsgrundlage: Einwilligung\nAuftragsverarbeiter: Hoster GmbH\nKontakt: siehe Wiki\nZweck: tbd", "1 s9 legal  a\n2 s9 processor  Hoster GmbH"},
		{"for the records", "doc", "Betroffene Personen: Kunden und Zusteller\nEmpfänger der Daten: Bank Beispiel\nTechnische und organisatorische Maßnahmen: Sicherung jede Nacht", "1 s9 subjects  Kunden und Zusteller\n2 s9 recipient  Bank Beispiel\n3 s9 measures  Sicherung jede Nacht"},
		{"for the records, in English", "doc", "Data subjects: customers\nCategories of recipients: none\nSecurity measures (Art. 32): nightly backup", "1 s9 subjects  customers\n3 s9 measures  nightly backup"},
		{"recipient of mails", "doc", "Empfänger: root@example.com\nRecipient: Max Muster", ""},
		{"comment", "doc", "Der Server web01 steht im Keller und wird jeden Montag um drei Uhr neu gestartet.\n\nNur ein Satz ohne Bezug, der hier einfach so steht und nichts sagt.", "1 h1 comment  Der Server web01 steht im Keller und wird jeden Montag um drei Uhr neu gestartet."},
		{"comment in a configuration", "config", "# shop.example.com wird im Sommer durch das neue System abgelöst\nserver_name shop.example.com;\n# listen 80;", "1 s1 comment  shop.example.com wird im Sommer durch das neue System abgelöst"},
		{"mail and telephone below the name", "html", "Impressum\n\nMedieninhaber: Verein Beispiel\n\nHauptstraße 1\n\nUID: ATU12345678\n\nFax: +43 1 999999\n\nTel.: +43 1 234567\n\nE-Mail: verein@example.com\n\nE-Mail: presse@example.com",
			"3 s9 contact business Verein Beispiel verein@example.com +43 1 234567"},
		{"of somebody else", "html", "Medieninhaber: Verein Beispiel\n\nWebdesign: Agentur Muster\n\nE-Mail: agentur@example.com", "1 s9 contact business Verein Beispiel"},
		{"not over other lines in a text", "doc", "Kontakt: Max Muster\nTel. 01 234567\nSiehe auch\nE-Mail: eva@example.com", "1 s9 contact business Max Muster 01 234567"},
		{"yaml, the next entry", "config", "- site: wiki.example.com\n  owner: Eva Beispiel\n- mail: max@example.com\n", "2 s2 contact business Eva Beispiel"},
		{"several in one line", "doc", "shop.example.com – Technik: Max Muster, Fachlich zuständig: Eva Beispiel und Team Verkauf", "1 s1 contact technical Max Muster\n1 s1 contact business Eva Beispiel\n1 s1 contact business Team Verkauf"},
	} {
		if got := say(Read(x, c.kind, plaintext.Clean(c.text, c.kind), at)); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, got, c.want)
		}
	}
}
