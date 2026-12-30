package sources

import (
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/plaintext"
)

// TestLabels: what administrators write before a name, a date or a text.
func TestLabels(t *testing.T) {
	at := []*Thing{{Kind: "hosts", ID: 9}}
	const who = " Max Muster"
	for want, l := range map[string]struct{ value, labels string }{
		"contact technical Max Muster": {who, `Admin|Admins|admin|Administrator|Administratorin|Administration|Server-Admin|Serveradmin|server_admin|Sysadmin|Systemadministrator|Webadmin|Web-Admin|Netzwerkadministrator|DB-Admin|Linux-Admin|IT-Admin|Zuständiger Admin|Admin-Kontakt|Admin Contact|site admin|
			Technik|Techniker|Technischer Ansprechpartner|Technische Ansprechperson|Technischer Kontakt|Technische Leitung|Technischer Betrieb|Technisch zuständig|Technisch betreut von|Verantwortlich für Technik|Zuständig für den Server|
			Betreuer|Betreuerin|Betreuung|Betreut von|Betreut durch|Gewartet von|Gepflegt von|Verwaltet von|Verwalter|Administriert von|Betrieben von|Pflege|Wartung|Serverbetreuung|Webseitenbetreuer|IT-Verantwortlicher|IT-Support|IT-Abteilung|EDV-Betreuer|Systembetreuer|Systemverantwortlicher|
			Support|Support-Kontakt|Helpdesk|Hotline|Störungen an|Störungen bitte melden an|Bei Problemen|Bei Störungen bitte anrufen|Bereitschaft|Rufbereitschaft|Notfallkontakt|Eskalation|On-Call|Emergency contact|Escalation contact|In case of problems contact|
			Webmaster|Hostmaster|Maintainer|Maintainers|Maintained by|Managed by|Operated by|Administered by|Supported by|Run by|Looked after by|Technical contact|Technical owner|Tech lead|System manager|Operator|Operations|Caretaker|DevOps`},
		"contact business Max Muster": {who, `Ansprechpartner|Ansprechpartnerin|Ansprechperson|Ansprechpersonen|Hauptansprechpartner|Fachlicher Ansprechpartner|Fachverantwortliche|Fachlich verantwortlich|Inhaltlich verantwortlich|Redaktionell verantwortlich|Kontakt|Kontakte|Kontaktperson|Kontaktdaten|Kontaktinfo|Hauptkontakt|
			Zuständig|Zuständige|Zuständiger|Zuständigkeit|Zuständige Person|zust.|Verantwortlich|Verantwortliche|Verantwortlicher|Hauptverantwortlicher|Verantwortung|Verantwortlich für den Inhalt|Verantwortlich im Sinne des § 18 Abs. 2 MStV|Verantwortlich i.S.d. § 55 RStV|V.i.S.d.P.|Für den Inhalt verantwortlich|Inhaltlich verantwortlich gemäß § 5|
			Eigentümer|Systemeigentümer|Dateneigentümer|Besitzer|Inhaber|Inhaberin|Gehört|Gehört zu|Auftraggeber|Kunde|Medieninhaber|Medieninhaber und Herausgeber|Medieninhaber, Herausgeber|Herausgeber|Betreiber|Seitenbetreiber|Diensteanbieter|Anbieter|Projektleitung|Projektleiter|Produktverantwortlicher|Fragen an|Bei Fragen|Rückfragen an|
			Owner|owner|Owners|site_owner|Service owner|Product owner|Business owner|Owned by|Belongs to|Contact|contacts|Contact person|Main contact|Contact info|Point of contact|Responsible|Responsible person|Person responsible|Responsible for the content|Accountable|Project lead|Project manager|Customer|Publisher|Published by|Questions to|
			Leitung|Leiterin|Leiter der Abteilung|Institutsleitung|Abteilungsleiter|Institutsvorstand|Geschäftsführer|Geschäftsführung|Vertreten durch|Vorstand|Vorsitzende|Obmann|Obfrau|Direktorin|Sekretariat|Redaktion|Head of department|Director|CEO|Chair|Represented by|Editor-in-chief`},
		"contact privacy Max Muster":    {who, `Datenschutz|Data protection|Datenschutzbeauftragter|Datenschutzbeauftragte|Externer Datenschutzbeauftragter|Datenschutzkoordinator|Datenschutzkontakt|Kontakt für Datenschutz|DSB|DPO|Data Protection Officer|Data protection contact|Privacy contact|Privacy officer`},
		"comment läuft nur im Winter":   {" läuft nur im Winter", `Kommentar|Kommentare|Anmerkung|Anmerkungen|Bemerkung|Notiz|Notizen|Hinweis|Hinweise|Wichtiger Hinweis|Info|Infos|Zusatzinfo|Beschreibung|Kurzbeschreibung|Erläuterung|Details|Besonderheiten|Zusammenfassung|Wichtig|Achtung|Zu beachten|Vermerk|Memo|Bekannte Probleme|Offene Punkte|TODO|Comment|Comments|Note|Notes|Remark|Remarks|Description|description|desc|Annotation|Additional info|Information|Summary|Important|Please note|Known issues`},
		"purpose Buchung der Räume":     {" Buchung der Räume", `Zweck|Verwendungszweck|Einsatzzweck|Nutzungszweck|Zweck des Servers|Aufgabe|Funktion|Rolle|Serverrolle|Verwendung|Verwendet für|Genutzt für|Einsatz|Wofür|Dient als|Purpose|Main purpose|Purpose of the server|Used for|Intended use|Use case`},
		"retention 90 Tage":             {" 90 Tage", `Löschfrist|Löschfristen|Aufbewahrungsfrist|Aufbewahrungsdauer|Aufbewahrung|Speicherdauer|Speicherfrist|Vorhaltezeit|Löschung nach|Gelöscht nach|Wird gelöscht nach|Retention|retention_days|Retention policy|Data retention|Storage period|Deleted after|Kept for`},
		"processor Hoster GmbH":         {" Hoster GmbH", `Auftragsverarbeiter|Auftragsdatenverarbeiter|Auftragsverarbeitung durch|Hoster|Hosting-Anbieter|Hosting-Provider|Gehostet bei|Hosted by|Dienstleister|Externer Dienstleister|Processor|Data processor|Service provider|Cloud-Anbieter`},
		"subjects Mitglieder":           {" Mitglieder", `Betroffene Personen|Betroffene Personengruppen|Betroffenengruppen|Kategorien betroffener Personen|Personengruppen|Personenkreis|Data subjects|Affected persons`},
		"recipient Bank Beispiel":       {" Bank Beispiel", `Empfänger der Daten|Datenempfänger|Weitergabe an|Weitergabe der Daten an|Data recipients|Shared with|Disclosed to`},
		"measures Sicherung jede Nacht": {" Sicherung jede Nacht", `Technische und organisatorische Maßnahmen|Technisch-organisatorische Maßnahmen|TOMs|Schutzmaßnahmen|Sicherheitsmaßnahmen|Security measures|Security controls`},
		"legal a":                       {" Art. 6 Abs. 1 lit. a DSGVO", `Rechtsgrundlage|Rechtliche Grundlage|Gesetzliche Grundlage|Rechtsgrund|Legal basis|Lawful basis|Legal grounds`},
	} {
		for _, w := range strings.Split(l.labels, "|") {
			w = strings.TrimSpace(w)
			for _, form := range []string{w + ":" + l.value, "- **" + w + ":**" + l.value, "# " + w + " =" + l.value, w + " –" + l.value} {
				kind := "doc"
				if strings.HasPrefix(form, "#") {
					kind = "config"
				}
				got := say(Read(Index{}, kind, plaintext.Clean(form, kind), at))
				if got = strings.Join(strings.Fields(strings.TrimPrefix(got, "1 h9 ")), " "); got != want {
					t.Errorf("%q: %q, want %q", form, got, want)
				}
			}
		}
	}
	for want, words := range map[string]string{
		"created": `Erstellt|Erstellt am|Erstellungsdatum|Erstelldatum|Angelegt am|Anlagedatum|Eingerichtet am|Installiert am|Installationsdatum|Aufgesetzt am|Inbetriebnahme|In Betrieb seit|In Betrieb genommen am|Online seit|Läuft seit|Datum der Erstellung|Baujahr|Go-Live|Created|created_at|Created on|Creation date|Date created|Installed on|Install date|Set up on|Deployed|Launched|In service since|Running since`,
		"changed": `Geändert|Geändert am|Zuletzt geändert|Zuletzt geändert am|Letzte Änderung|Letzte Änderung am|Änderungsdatum|Aktualisiert|Zuletzt aktualisiert am|Letzte Aktualisierung|Letztes Update|Bearbeitet am|Überarbeitet am|Letzte Wartung|Stand|Datenstand|Stand vom|Changed|Modified|last_modified|Last modified|Last updated|Last updated on|Last change|Updated at|Last edited|Last reviewed|Revision date|As of|Date modified`,
	} {
		for _, w := range strings.Split(words, "|") {
			for _, d := range []string{"12.03.2024", "2024-03-12", "12. März 2024", "March 12, 2024", "03/2024", "2024"} {
				for _, form := range []string{w + ": " + d, "- **" + w + ":** " + d + " von Max Muster", w + " " + d, "| Server | " + w + " |\n|---|---|\n| x | " + d + " |"} {
					x := Index{}
					if strings.HasPrefix(form, "|") {
						x = Index{"x": at}
					}
					l := Read(x, "doc", plaintext.Clean(form, "doc"), at)
					if len(l) != 1 || l[0].What != want || !strings.HasSuffix(l[0].Value.Text, d) || !strings.HasPrefix(l[0].Value.Text, w) || strings.Contains(l[0].Value.Text, "Muster") {
						t.Errorf("%q: %s, want %s", form, say(l), want)
					}
				}
			}
		}
	}
}

func TestRules(t *testing.T) {
	at := []*Thing{{Kind: "hosts", ID: 9}}
	for _, c := range []struct{ name, kind, text, want string }{
		// sentences
		{"looked after", "doc", "Der Server wird betreut von Max Muster und steht im Keller.", "1 h9 contact technical Max Muster"},
		{"in English", "doc", "This box is maintained by the Team Netz.", "1 h9 contact technical Team Netz"},
		{"is", "doc", "Zuständig ist Frau Eva Beispiel, Montag bis Freitag.", "1 h9 contact business Eva Beispiel"},
		{"an address", "doc", "Fragen bitte an eva@example.com", "1 h9 contact business eva@example.com eva@example.com"},
		{"written so that machines do not see it", "doc", "Kontakt: Max Muster, max.muster [at] example [dot] com\n", "1 h9 contact business Max Muster max.muster@example.com"},
		{"in the past", "doc", "Der Server wurde früher betreut von Max Muster.\nBis 2020 verwaltet von Eva Beispiel\nMaintained by Max Muster until May", ""},
		{"not he", "doc", "Nicht zuständig: Max Muster\nFrüherer Admin: Eva Beispiel\nFormer owner: Max Muster\nehemals zuständig: Eva Beispiel", ""},
		{"a system is nobody", "doc", "Verwaltet von Ansible Tower\nTechnik: Debian Linux\nWartung: Jeden Montag\nSupport: Red Hat\nKontakt: siehe Wiki", ""},
		{"surnames like other words", "doc", "Zuständig: Sina Shop\nAdmin: Max Freitag, Montag bis Donnerstag\nBetreut von Eva March", "1 h9 contact business Sina Shop\n2 h9 contact technical Max Freitag\n3 h9 contact technical Eva March"},
		{"surname first", "doc", "Betreuer: Muster, Max (max_muster@example.com)", "1 h9 contact technical Max Muster max_muster@example.com"},
		{"now", "doc", "Aufgesetzt 2019 von Huber, Admin ist jetzt Eva Beispiel (DW 12).\nVerantwortung liegt bei Max Muster.", "1 h9 created  Aufgesetzt 2019\n1 h9 contact technical Eva Beispiel\n2 h9 contact business Max Muster"},
		{"in case of problems", "doc", "Bei Problemen bitte an it-support@example.com wenden.", "1 h9 contact technical it-support@example.com it-support@example.com"},
		{"only the name of a department", "doc", "Abteilung: Einkauf\nTeam: siehe Wiki", "1 h9 contact business Abteilung Einkauf"},
		{"a block in YAML", "config", "host:\n  notes: >\n    startet montags\n    neu\n  port: 80", "2 h9 comment  startet montags neu"},
		{"a department", "doc", "Abteilung: Personalabteilung\nLeitung: Max Muster", "1 h9 contact business Personalabteilung\n2 h9 contact business Max Muster"},
		{"better than the head", "doc", "Leitung: Max Muster\nAnsprechpartner: Eva Beispiel", "2 h9 contact business Eva Beispiel"},
		{"too many heads", "doc", "Leitung: Max Muster\nLeitung: Eva Beispiel\nLeitung: Rosa Probe\nLeitung: Otto Test", ""},
		// addresses
		{"only an address", "doc", "Etwas Text\n\nE-Mail: webmaster@example.com", "3 h9 contact technical webmaster@example.com webmaster@example.com"},
		{"only an address, but somebody is named", "doc", "Zuständig: Max Muster\n\nE-Mail: info@example.com", "1 h9 contact business Max Muster"},
		{"admin_email", "config", "admin_email: ops@example.com\nsmtp_from: noreply@example.com\nemail_from: x@example.com", "1 h9 contact technical ops@example.com ops@example.com"},
		{"Apache", "config", "<VirtualHost *:80>\n  ServerAdmin admin@example.com\n  ServerAdmin webmaster@localhost\n</VirtualHost>", "2 h9 contact technical admin@example.com admin@example.com"},
		// comments
		{"a comment over several lines", "doc", "Hinweis: Der Server startet montags neu und\nbraucht dann eine halbe Stunde.\nZweck: Buchung", "1 h9 comment  Der Server startet montags neu und braucht dann eine halbe Stunde.\n3 h9 purpose  Buchung"},
		{"a comment in a configuration", "config", "# Notiz: nur im Winter\n# in Betrieb\nlisten 80;", "1 h9 comment  nur im Winter in Betrieb"},
		{"a heading", "doc", "## Anmerkungen\n\nLäuft nur im Winter.\n\n## Anderes", "1 h9 comment  Läuft nur im Winter."},
		{"no comment", "doc", "Info: ok\nHinweis: –\nlog level = info", ""},
		// dates
		{"dates in a sentence", "doc", "Erstellt am 3.2.2020 von Max Muster, zuletzt geändert am 5. Mai 2024.", "1 h9 created  Erstellt am 3.2.2020\n1 h9 changed  zuletzt geändert am 5. Mai 2024"},
		{"the last change and the first day", "doc", "Geändert: 01.02.2023\nGeändert: 2024-01-05\nGeändert: 03.12.2023\nErstellt: 2021\nErstellt: 2019", "2 h9 changed  Geändert: 2024-01-05\n5 h9 created  Erstellt: 2019"},
		{"no date", "doc", "Stand: läuft wieder\nErstellt: von Hand\nStand 80 Prozent, Version 2024x", ""},
		{"purpose is no number", "doc", "Verwendung: 80 %", ""},
		// pages
		{"cards of a team", "html", "# Team\n\nEva Beispiel\n\nInstitutsleitung\n\neva@example.com\n\nMax Muster\n\nmax@example.com", "5 h9 contact business Eva Beispiel eva@example.com"},
		{"above or below", "html", "Eva Beispiel\n\nLeitung\n\nMax Muster\n\nSekretariat\n\nRosa Probe", ""},
		{"a list of staff", "html", "# Kontakt\n\nMax Muster\n\nmax@example.com\n\nEva Beispiel\n\neva@example.com\n\nRosa Probe\n\nrosa@example.com", ""},
	} {
		if got := say(Read(Index{}, c.kind, plaintext.Clean(c.text, c.kind), at)); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, got, c.want)
		}
	}
}

func TestDayOf(t *testing.T) {
	for s, want := range map[string]string{"12.03.2024": "2024-03-12", "2024-03-12": "2024-03-12", "2024/3/12": "2024-03-12", "12. März 2024": "2024-03-12", "March 12, 2024": "2024-03-12", "1st of May 2023": "2023-05-01", "Jänner 2024": "2024-01-00",
		"03/2024": "2024-03-00", "3/25/2024": "2024-03-25", "2.1.24": "2024-01-02", "2019": "2019-00-00", "99.99.2020": "", "bald": ""} {
		if got := dayOf(s); got != want {
			t.Errorf("%s: %q, want %q", s, got, want)
		}
	}
}
