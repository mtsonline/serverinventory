# Etappe 6: Helfer-App und Außenstellen (Entwurf, 2026-12-27)

Ziel laut Plan: zuerst Linux und Windows, dann macOS und FreeBSD. Fertig, wenn ein Host ohne offenen Port meldet, eine
Außenstelle ein abgetrenntes Testnetz prüft und beide nach Widerruf abgewiesen werden.

## Aufteilung im Code
- `internal/probe` (neu, aus `internal/collect` herausgelöst): Prüfmodule, Auswertung, Ablauf einer Prüfung über eine
  Schnittstelle „führe diesen eingetragenen Befehl aus“. Ohne Datenbank und ohne SSH, damit der Helfer klein bleibt.
- `internal/collect`: SSH-Weg, Warteschlange, Speichern. `internal/helper`: der Teil am Host. `cmd/helper`: das Programm.

## Helfer am Host
- Er fragt jede Minute per HTTPS, ob etwas zu tun ist, und meldet Ergebnisse. Der Server ruft ihn nie an.
- Vom Server nimmt er nur „jetzt prüfen“ und den Abstand an, nie einen Befehl. Er führt nur aus, was in seinen eigenen
  Manifesten steht.
- **Einrichten:** Ein Mensch erzeugt am Host in der App einen Code (einmal, 1 Stunde). Der Helfer tauscht ihn gegen ein
  Token, das nur für diesen Host gilt. In der Datenbank liegt nur der Hash. Für viele Hosts gibt es einen Code mit
  Obergrenze und Ablauf; was sich damit meldet, muss erst jemand bestätigen.
- **Widerruf:** Token weg, Anfragen bekommen 401. Der Helfer hört auf zu melden und sagt das in seinem Protokoll.
- Der Server prüft jede Meldung mit denselben Manifesten (`Module.check`) und Größengrenzen. Ein übernommener Host kann nur
  über sich selbst falsche Angaben machen.
- Bleibt ein Helfer stumm, wird der Host „nicht erreichbar“, wie bei SSH.
- `connections.method` bekommt `helper`; Vorrang wie bisher Host, Liste, Netz, überall.

## Windows
- Dieselben Module, zusätzliche Befehle mit `"system": "Windows"` (PowerShell, nur lesend). Geprüft auf echtem Windows in der CI.

## Außenstellen
- Weiterleiten: Die Außenstelle öffnet eine Verbindung zum Webteil. Der Sammler geht durch sie hindurch zum Host; SSH ist von
  Ende zu Ende verschlüsselt, der Host-Key wird zentral geprüft. Die Außenstelle bekommt keine Keys.
- Sie verbindet nur zu den Netzen, die am Ort selbst in ihrer Konfiguration stehen.
- Ob es zusätzlich eigene Keys in der Außenstelle gibt, ist gefragt (Projektinhaber, 2026-12-27) und noch offen.
