# Fortschritt vom 30. Dezember 2026, Vormittag

## Weitläufige Suchbegriffe (Version 0.18.0, Branch `claude/project-thread-hvka5l`)
- `internal/sources`: `labels.go`, `phrases.go`, `cues.go` neu; `rules.go`, `html.go`, `passages.go`, `visit.go` erweitert.
- `internal/model`: eigene Frage für Seiten von Webseiten (`Passage.Page`), Beispiele `pages.json` und `pages_control.json`.
  Die Frage für Quellen ist unverändert, darum bleibt `model.Version`, und nichts wird neu gefragt.
- Migration `0020_dates.sql`: Vorschläge der Art `created` und `changed`. 0019 gehört zur Testmarkierung (0.17.0), die zuerst kommt.
- Behoben: Unterstriche in Mail-Adressen gingen verloren (max_muster@ wurde maxmuster@).
