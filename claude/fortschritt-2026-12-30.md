# Fortschritt vom 30. Dezember 2026

## Testsysteme (Version 0.17.0)
- Migration `0019_tests.sql`: `test` an Servern (ja/nein) und an Webseiten, Anwendungen, Containern (leer = wie darüber).
- Die Bedingung steht nur einmal: `inventory.TestSystem(kind, alias)`. Neue Abfragen nehmen diese.
- `privacy.Service.find` lässt Testsysteme weg, `Filter.Test = "yes"` zeigt nur sie. Neue Auswertungen zum Datenschutz über `find` holen.
- Oberfläche: `web/public/js/inventory/tests.js` (Kennzeichen, Dialog, Filter, Gruppe).

## Umgebung
- Lokal PostgreSQL 19 nehmen, wie in der CI. Mit 16 scheitern die Browser-Tests an `LIKE` mit der Sortierung der Namen.
- Die Datenbank-Tests werden ohne `SI_TEST_DATABASE_URL` still übersprungen und melden trotzdem „ok“.

## Offen
- Eigenes Netz als globale Liste, danach Ziele von Proxys und Weiterleitungen abfragen (0.18.0).
