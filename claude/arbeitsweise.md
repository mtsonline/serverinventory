# Arbeitsweise in diesem Repository

Für alle, die hier weiterbauen (Menschen und Claude). Überblick über die App: `README.md`.

## Grundsätze
- Sicherheit zuerst; nichts darf verloren gehen; keine Funktion, die nur so tut als ob.
- Das Repository ist öffentlich: nie echte Hosts, Netze, Kundendaten, Geheimnisse; Beispiele mit `example.com`.
- WCAG in der neuesten Version, mindestens AA. Jede neue Ansicht bekommt im Browser-Test einen axe-Check und
  steht in der Liste für 320 px Breite. Farbe nie allein: immer mit Symbol und Text.
- Immer die neuesten Versionen von Go, PostgreSQL, Node und Bibliotheken.
- Entscheidungen, Plan und Fortschritt stehen in `claude/`: vor der Arbeit lesen, eigenen Stand dort festhalten.

## Datenbank
- Migrationen (`internal/db/migrations/`) laufen beim Start, nur vorwärts, mit Prüfsumme. Eine gemergte
  Migration nie ändern, immer eine neue Datei anlegen.
- Neue Geheimnisse nur über `internal/secret` speichern und die Spalte in `secret.Columns` eintragen;
  `TestSecretsEncrypted` prüft jede eingetragene Spalte.
- Neue Tabellen mit Personenbezug in „Meine Daten“ (`internal/manage/mydata.go`) und Kontolöschung
  (`internal/auth/delete.go`) aufnehmen.

## Server
- Neue Rechte im Manifest anmelden, neue Routen in `web/openapi.json` beschreiben.
- Änderungen, die dauerhaften Zugang geben, brauchen eine frische Anmeldung (`s.fresh(...)` in `server.go`).
- Jede sicherheitskritische Stelle bekommt eine Falle in `tools/traps/traps.go`.

## Oberfläche
- Ein Modul je Ansicht, kein `innerHTML`: alles über `h()` aus `dom.js`.
- Texte in `web/public/i18n/de.json` und `en.json`, alphabetisch; `web/texts_test.go` prüft Vollständigkeit.
- Nach Änderungen `node tools/release.mjs` (neue Versionsnummer für die Zwischenspeicher).

## Git
- Ein Branch pro Aufgabe, nur ein offener Pull Request, Squash-Merge, nur mit grünem Precheck und grüner CI.
- Nie `git commit -a`, nie Force-Push.
