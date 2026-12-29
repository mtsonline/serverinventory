# Fortschritt vom 29. Dezember 2026, Abend

## Verarbeitungsverzeichnis (Version 0.16.0, Branch `art30`)
- Migration `0018_register.sql`: neue Spalten in `privacy`, Schalter und Verantwortliche in `settings`, neue Arten von Vorschlägen.
- `internal/privacy/entry.go` neue Angaben, `overview.go` was gilt und fehlt, `register.go` Einstellungen und Verzeichnis.
  Oberfläche: `web/public/js/privacy/register.js`, Einstellung in `admin/settings.js`, Schalter als `state.register`.
- Lücken (`Gaps`): Die neuen zählen nur bei eingeschaltetem Verzeichnis. Auf der Oberfläche dafür `gapNames()` nehmen.
- Tempo: Was auf einem Server gleich gilt, wird einmal gerechnet und geteilt (`Applied`). Es darf nach `fillAll` nicht mehr geändert
  werden. Das Verzeichnis zählt Dinge ohne eigenen Eintrag nur (`tally`), statt sie zu lesen.
- Formular für das Menü: `PAGES` in `layout/editor.js` ist jetzt gleich mit `layout.Pages`, ein Test vergleicht beide. Vorher fehlten
  dort Verzeichnisse, Datenschutz, Vorschläge und Quellen; Vorgaben konnten sie nicht wählen.

## Offen
- Nichts. Neues erst mit dem Projektinhaber besprechen.
