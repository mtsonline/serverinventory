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

## Als Nächstes
- Teil 2: SSH-Zugänge (Reihenfolge, Rechteart), Sammler als eigener Prozess, Host-Keys bestätigen, Jump-Hosts, Systemdaten.
- Teil 3: Netzsuche, Test mit echten SSH-Servern, Tempo-Test mit 10.000 Servern.
