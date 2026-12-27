# Fortschritt 27.12.2026 (nachts)

## Etappe 1: Grundgerüst (Version 0.1.0)
- Übernommen aus tickytally 0.7.0 ohne Listen, Gäste, freie Registrierung, private Gruppen.
- Neu gegenüber der Vorlage: Geheimnisse in der Datenbank verschlüsselt (mit Schlüsselwechsel), frische Anmeldung
  für wichtige Änderungen, Notfall-Link über die Kommandozeile, Oberfläche in Modulen, eigene Seite je
  Verwaltungsbereich, Textprüfung.
- Behoben gegenüber der Vorlage: letzte Administration über eine Gruppe löschbar; Benutzername blieb nach
  Kontolöschung stehen; gespeichertes Passwort wurde an eine geänderte Serveradresse geschickt; Verwaltung bei
  320 px zu breit; ein fehlender Fehlertext.

PR 1 ist gemergt.

## Etappe 2, Teil 1: Inventar von Hand (Version 0.2.0, Branch `inventar-daten`)
- Paket `internal/inventory`, Migration `0002_inventory.sql`, Oberfläche in `web/public/js/inventory/`.
- Rollen gelten global oder nur für ein Netz, eine Liste oder einen Server (`role_members.network_id/list_id/host_id`).
  Begrenzt wirken nur Rechte, die im Manifest `"scoped": true` tragen, nie `core.*`. Unsichtbares ist „nicht gefunden“.
- Anlegen und Löschen von Netzen und Listen sowie das Ändern des Adressbereichs brauchen das Recht für alles, sonst
  könnte sich jemand den eigenen Bereich vergrößern.
- Zuständigkeit: genauester Eintrag je Aufgabe (Server, Listen, kleinstes Netz).
- Browser-Tests melden sich mit `loginByCommand` an (Anmelde-Link über die Kommandozeile, zählt nicht zur Grenze von
  5 Links pro Stunde).

PR 2 ist gemergt.

## Etappe 2, Teil 2: SSH-Zugänge und Sammler (Version 0.3.0, Branch `ssh-sammler`)
- Pakete `internal/connect` (Zugänge, Einstellungen, Host-Keys), `internal/collect` (Sammler, Module), `internal/vault`
  (HPKE), Migration `0003_connect.sql`, Oberfläche in `web/public/js/connect/`. Eigener Prozess: `serverinventory collect`.
- Die App hat nur den öffentlichen Schlüssel. Eine fehlende Schlüsseldatei wird nur neu erzeugt, solange keine Zugänge
  gespeichert sind. Passwörter sind im verschlüsselten Wert an Benutzer und Adressbereiche gebunden.
- Vor der Bestätigung des Host-Keys gibt es keine Anmeldung. Ein bestätigter Schlüssel je Server.
- Je Prüfung der zuletzt erfolgreiche Zugang und höchstens drei weitere; danach wachsende Pausen, damit niemand gesperrt wird.
- Nicht Lesbares behält den letzten Wert und steht mit Grund in `unread`; es zählt nie als „in Ordnung“ oder „weg“.
- Neue Befehle nur über `internal/collect/modules/*.json`; der Sammler kann nichts anderes ausführen.
- `internal/sshtest` spielt SSH-Server für Go- und Browser-Tests (`tests/e2e/fakessh`), führt aber nie etwas aus.

PR 3 ist gemergt.

## Etappe 2, Teil 3: Netzsuche, echte SSH-Server, Tempo (Version 0.4.0, Branch `netzsuche`)
- Migration `0004_scan.sql`, `internal/connect/scan.go`, `internal/collect/scan.go`, `web/public/js/connect/scan.js`,
  Recht `connect.scan`. IPv4 ab /16, IPv6 ab /112. Die Suche nimmt den Weg, der für das Netz gilt (auch Jump-Host), und
  liest nur, wie sich der SSH-Dienst vorstellt. Gefundenes (`found_hosts`) wird erst durch Übernehmen ein Server.
- Eine Suche, die nicht möglich war, meldet das und nie „nichts gefunden“. Nach einem Neustart geht sie weiter.
- `tests/ssh/run.sh`: echte SSH-Server aus neun Linux-Versionen, eigener CI-Job.
- `TestPace`: alle Listen mit 10.000 Servern unter 200 ms. Rechte für einzelne Netze prüft die Datenbank jetzt über ein
  Feld mit Adressbereichen (`ranges` in `internal/inventory`), vorher einmal je Server und damit bis zu 340 ms.
- `checkA11y` im Browser-Test findet jetzt auch vergessene Werte („null“, „undefined“) in der Ansicht.

## Etappe 3, Teil 1: Fehlende Updates (Version 0.5.0, Branch `warnungen`)
- Modul `internal/collect/modules/updates.json` mit `updates.go`. Neu im Manifest: `with` (nur wenn ein anderer Befehl
  möglich war), `nothing` (Exit-Code für „nichts gefunden“) und der Typ `choice` mit übersetzten Werten.
- Gelesen wird nur, was die Paketverwaltung des Servers schon kennt; der Sammler lädt dort nichts herunter.
  Ohne Paketliste gibt es keine Zahl. dnf und yum brauchen dafür root (sudo-Regel auf der Seite „Verbindungen“).
- Sicherheitsupdates bei apt auch dann, wenn die neueste Version keine ist, aber eine dazwischen. Tumbleweed, Alpine,
  Arch und CentOS kennzeichnen Sicherheitsupdates nicht; dann steht „nicht erkennbar“ statt 0.
- `tests/ssh/run.sh` vergleicht die Zahl mit der Paketverwaltung, installiert alle Updates und erwartet danach 0.

## Etappe 3, Teil 2: Warnungen (Branch `warnungen`)
- `internal/warn` (Migration `0005_warnings.sql`): neun Regeln in `judge.go`. Der Sammler liest nur, bewertet wird im
  Webprozess, sofort nach jeder Änderung (Trigger setzen `host_health.due_at`) und stündlich.
- „Unbekannt“ (`host_health.unknown`) zählt nie als in Ordnung. Eine Regel, die nicht beurteilbar war, lässt ihre
  Warnungen stehen.
- `warning_events` ist Verlauf und zugleich Auftrag zum Melden (`told_at` leer = noch nicht gemeldet).
- Eine höhere Stufe hebt die Bestätigung auf. Stummschalten braucht einen Grund.

## Etappe 3, Teil 3: Meldungen (Branch `warnungen`)
- `internal/notice` (Migration `0006_notices.sql`), Oberfläche `web/public/js/warn/notices.js`. Vorgabe: Soft nur in der
  App; Hard App, Geräte und Tagesübersicht; Critical App, Geräte und Mail sofort.
- Gemeldet wird beim Auftreten, bei höherer Stufe, nach dem Ende einer Stummschaltung und bei Behebung (an alle, die
  für die höchste Stufe der Warnung eine Meldung wollten). Eine niedrigere Stufe ist keine Meldung.
- Was binnen 15 Sekunden zusammenkommt, geht gemeinsam hinaus; danach je Person höchstens alle 10 Minuten eine Mail und
  eine Mitteilung, bei Critical jede Minute. Nichts geht dabei verloren, es wartet in `notices`.
- Eine Meldung speichert keine Daten über den Server. Angezeigt und verschickt wird mit den Rechten von dann.
- Die frühere Wahl „per Mail“ und „auf meinen Geräten“ (für alles) ist in die Wahl je Stufe übergegangen.
- Texte in Mails kommen aus denselben Sprachdateien wie die Oberfläche (`internal/notice/text.go`).
- Steht der Sammler 10 Minuten still, erfahren es alle mit `connect.view`; ebenso, wenn er wieder läuft.

PR 5 ist gemergt.

## Etappe 4: Anwendungen und Webseiten (Version 0.6.0, Branch `anwendungen`)
- Module `services.json`, `web.json`, `wordpress.json`. Neu im Manifest: `each` (ein Befehl für Werte, die vorher gefunden
  wurden, nur in strenger Form), `single`, `errors`, `hours`. Der Sammler geht nicht ins Internet.
- Funde bekommen in `sites` und `apps` eine feste Nummer (`internal/collect/found.go`), damit Kommentare und Zuständige
  daran hängen. Verschwundenes bleibt mit `gone_at`, und nur, wenn alles lesbar war.
- `internal/versions` lädt endoflife.date und die Daten von wordpress.org; Spiegel über `SI_ENDOFLIFE_URL` und
  `SI_WORDPRESS_URL`. Eine leere oder fehlerhafte Antwort löscht nie, was bekannt ist.
- Warnregeln Zertifikat, Supportende, WordPress. Wer nur an einer Webseite oder Anwendung zuständig ist, bekommt deren
  Warnungen auch mit „nur wofür ich zuständig bin“ (`inventory.ResponsibleItem`).
- Schleifen über Objekte mit eigenen Rechten nehmen `inventory.Areas`, nicht `inventory.Kinds`: Webseiten und Anwendungen
  haben keine eigenen Rechte, es gelten die ihres Servers.
- `tests/ssh/web.sh`: echte nginx-, Apache- und WordPress-Installationen. `sshtest.Shop` und `sshtest.Internet` spielen
  beides für die übrigen Tests.

## Etappe 5: Container (Version 0.7.0, Branch `container`)
- Module `containers.json` und `container_web.json`, Migration `0008_containers.sql`, Lücken und Images in `internal/versions`
  (`flaws.go`, `images.go`, `compare.go`), fünf neue Warnregeln. Einzelheiten und Grenzen: `plan-container.md`.
- Ein Container ist die feste Nummer für Kommentare und Zuständige; `apps` und `sites` darin haben `container_id`.
- Die Zahl der Lücken steht in `containers.flaws_fixed` und `flaws_open`, damit die Liste auch mit 40.000 Containern schnell ist.
- `tests/containers/run.sh docker|podman` und `tests/ssh/sudo.sh` prüfen mit echten Programmen, `SI_ONLINE=1` mit echten Listen.

PR 7 ist gemergt.

## Etappe 6: Helfer-App und Außenstellen (Version 0.8.0, Branch `helfer`, PR 8)
- Migrationen `0009_helpers.sql` und `0010_outposts.sql`, Pakete `internal/helper`, `internal/remote`, `internal/tunnel`, Programm
  `cmd/helper`. Die Prüfmodule liegen jetzt in `internal/probe` und haben Befehle für Windows, macOS und FreeBSD.
- Entwurf, Grenzen und offene Fragen: `plan-helfer.md`.

## Etappe 7a: Auswertungen und Listen (Version 0.9.0, Branch `dashboard`)
- Migration `0011_figures.sql`. Abfragen in `internal/inventory/figures.go`, `overview.go`, `export.go`, `internal/warn/figures.go`,
  Texte des Servers über `internal/words`. Zählungen nehmen immer das `where` der Liste.
- Oberfläche: `web/public/js/lists/`. `list.js` ist der gemeinsame Rahmen aller langen Listen (Filter in der Adresse, Gruppen,
  Diagramm, Spalten, Auswahl, CSV, Druck); neue Listen bitte damit bauen. Ein Diagramm ist immer auch eine Tabelle.
- Browser-Tests: `tests/e2e/views.spec.js` legt seine Daten mit `sql()` an.

## Etappe 7b: Dashboard, Ansichten, Vorgaben, Berichte (Version 0.10.0, Branch `ansichten`)
- Migration `0012_layout.sql`, Paket `internal/layout` (Auflösung in `resolve`, Prüfung in `clean`), Routen in `internal/server/layout.go`.
  `GET /me` liefert unter `layout`, was für die Person gilt. Listen und Zahlen der Übersicht laufen über `s.seen` (`?as=` für die Vorschau).
- Oberfläche: `web/public/js/layout/` (`common.js` Ansichten, `tiles.js` Kacheln, `editor.js` Formular für Personen und Vorgaben,
  `pages.js` Seiten), `admin/presets.js`, `lists/kinds.js` (was jede Liste an Spalten und Gruppen hat).
- Neue Listen: Teile als `…Parts()` ausgeben und in `lists/kinds.js` eintragen, dann gehen Kacheln und Vorgaben von selbst.

## Etappe 8: Überwachung von Verzeichnissen (Version 0.11.0, Branch `verzeichnisse`)
- Migration `0013_folders.sql`: `watches` (was festgelegt ist) und `host_folders` (was je Server gilt). `sync_folders` leitet das
  zweite aus dem ersten ab und läuft über Trigger; nie von Hand in `host_folders` schreiben, was in `watches` gehört.
- Gelesen wird mit dem Modul `files.json` (`internal/probe/folders.go`), verglichen und gespeichert in `internal/folders`.
  Vergleichsstand und letzter Stand liegen gepackt in `base` und `latest`.
- Warnregel `folders` mit der Einheit `own`: Die Stufe kommt vom Verzeichnis. Neues Ereignis `more`, wenn etwas dazukommt.
- Oberfläche: `web/public/js/folders/`. Entwurf und Grenzen: `plan-verzeichnisse.md`.

## Etappe 8b: Webserver und Außenstellen (Version 0.12.0, Branch `webserver`)
- Einzelne Webseiten von Caddy, lighttpd, HAProxy und Traefik, auch in Containern: `plan-webserver.md`. Keine Migration.
- Schalter je Außenstelle (weiterleiten oder selbst anmelden): Migration `0014_outpost_logins.sql`, Paket `internal/hostlogin` (aus
  `internal/collect/ssh.go` herausgelöst, damit Außenstelle und Sammler denselben Code verwenden). Entwurf und Grenzen: `plan-helfer.md`.

## Etappe 9a: Datenschutz (Version 0.13.0, Branch `datenschutz`)
- Migration `0015_privacy.sql`, Paket `internal/privacy` (`entry.go` Angaben und Prüfung, `overview.go` was gilt und was fehlt), Routen in
  `internal/server/privacy.go`, Oberfläche `web/public/js/privacy/`. Entwurf: `plan-quellen.md`.
- Die Seite geht ohne `inventory.view`. Auf ihr nie technische Einzelheiten (Adressen, Versionen, Verzeichnisse) ergänzen.
- Kontakte, die nirgends mehr zuständig sind: `settings.contact_days`, stündlich in `PurgeContacts`.

## Etappe 9b: Quellen und Vorschläge (Version 0.14.0, Branch `quellen`)
- Migration `0016_sources.sql`, Pakete `internal/plaintext` und `internal/sources`, Schleifen in `internal/collect/sources.go`, Routen in
  `internal/server/sources.go`, Oberfläche `web/public/js/sources/`. Entwurf und Grenzen: `plan-quellen.md`.
- Jeder neue Weg für Texte muss durch `plaintext.Clean`, bevor er `sources.Store` erreicht.
- Neues, das Vorschläge einträgt, geht über die Dienste mit `db.Within`, nie direkt in die Tabellen.

## Etappe 9c: Sprachmodell (Version 0.15.0, Branch `modell`)
- Migration `0017_model.sql`, Pakete `internal/model` (Client, Anweisung, Prüfung, Download) und `internal/modeltest` (Attrappe für Tests),
  Absätze und Warteschlange in `internal/sources/passages.go` und `questions.go`, Profil `model` in `docker-compose.yml`. Messung und Grenzen: `plan-modell.md`.
- Wer die Anweisung ändert, erhöht `model.Version`, misst mit `tools/modelbench` nach und trägt das Ergebnis in den Plan ein.

## Als Nächstes
- Alle Etappen des Plans sind gebaut. Offene Vorschläge an den Projektinhaber: weitere Angaben für das Verzeichnis nach Art. 30 DSGVO.

## Browser-Test „watched folders": keine Abmeldung, sondern ein zu früher Klick
- Die Fehlerseite auf GitHub zeigte „Anmelden". Sie gehörte aber zu einem Fenster, das ein früherer
  Test offen gelassen hatte (Playwright nimmt das erste offene Fenster). Erkennbar an „Mit Firmenkonto
  anmelden", das zu dem Zeitpunkt ausgeschaltet war. Tests schließen darum jedes eigene Fenster.
- Ursache: Nach `page.goto('/#/…')` steht die alte Seite noch da, bis die neue geladen ist. Hat sie
  denselben Knopf, trifft der Klick die alte. Darum erst auf die Überschrift der neuen Seite warten.
  Mit verzögerter Antwort des Servers nachgestellt.
