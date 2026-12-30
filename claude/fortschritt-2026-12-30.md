# Fortschritt vom 30. Dezember 2026

## Testsysteme (Version 0.17.0)
- Migration `0019_tests.sql`: `test` an Servern (ja/nein) und an Webseiten, Anwendungen, Containern (leer = wie darüber).
- Die Bedingung steht nur einmal: `inventory.TestSystem(kind, alias)`. Neue Abfragen nehmen diese.
- `privacy.Service.find` lässt Testsysteme weg, `Filter.Test = "yes"` zeigt nur sie. Neue Auswertungen zum Datenschutz über `find` holen.
- Oberfläche: `web/public/js/inventory/tests.js` (Kennzeichen, Dialog, Filter, Gruppe).

## Umgebung
- Lokal PostgreSQL 19 nehmen, wie in der CI. Mit 16 scheitern die Browser-Tests an `LIKE` mit der Sortierung der Namen.
- Die Datenbank-Tests werden ohne `SI_TEST_DATABASE_URL` still übersprungen und melden trotzdem „ok“.

## Eigenes Netz und Ziele (Version 0.19.0)
- Paket `internal/ownnet`: die Liste (`settings.own_net`) und die Frage, ob etwas darin liegt. **Jede neue Verbindung des Sammlers
  muss durch `Collector.dial` oder vorher `ownnet` fragen**; `reach` allein prüft nur, was man ihm mitgibt.
- Bei Namen zählt die Adresse im Moment der Verbindung (`net.Dialer.Control`). Über Jump-Host und Außenstelle geht die Adresse, die
  wir kennen, weil sonst dort jemand den Namen auflöst. Offene Verbindungen zu Jump-Hosts gelten nach einer Änderung nicht weiter.
- Ziele: `internal/targets` (lesen und abfragen), `internal/collect/targets.go` (Schleife), Tabelle `site_targets`, Anzeige in
  `internal/inventory/targets.go` und `web/public/js/inventory/targets.js`.
- nginx `upstream` und Apache `BalancerMember`: Die Befehle mit root stehen wörtlich in den sudo-Regeln der Server und dürfen sich nicht
  ändern, sie liefern die Server der Gruppe daher nicht. Seit 0.19.1 bleibt dafür erhalten, was die Anmeldung selbst lesen konnte
  (`configuration` in `internal/probe/web.go`). Für Dateien, die nur root
  lesen darf, gibt es seit 0.20.0 `nginx_groups` und `apache_groups` mit eigenen, freiwilligen sudo-Regeln (`"extra": true` im
  Manifest): Sie laufen nur, wenn Server fehlen, fragen nur die Dateien mit der Gruppe, und fehlende Rechte werden nicht gemeldet.
- Fallen `own.*` und `target.*`. Im Browser-Test ist alles diese Maschine, darum fragt dort niemand ein Ziel ab; das prüft `TestTargets`.
