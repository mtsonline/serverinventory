# Etappe 6: Helfer-App und Außenstellen (Stand 2026-12-27)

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
- Dasselbe Programm (`serverinventory-helper outpost …`), eigener Dienst `serverinventory-outpost`, eigener Zustand. Es liest seinen
  Zustand als root und gibt dann alle Rechte ab (Benutzer `nobody`; unter Windows ein eigenes Dienstkonto).
- **Weg:** Die Außenstelle hält eine WebSocket-Verbindung zum Webteil offen (`/outpost/line`). Der Sammler schreibt ein Ticket in
  die Datenbank (gilt einmal, eine Minute) und holt sich damit im Webteil diese Verbindung (`/outpost/meet`). Darüber spricht
  er SSH mit der Außenstelle und lässt sie Verbindungen ins Netz öffnen (`direct-tcpip`), sonst nichts. Im Sammler ist sie
  damit dasselbe wie ein Jump-Host (`internal/collect/jump.go`, `via`), auch für die Netzsuche.
- **Vertrauen:** Beim Einrichten tauschen beide ihre öffentlichen Schlüssel. Der Schlüssel des Sammlers folgt aus seiner
  Schlüsseldatei (`vault.Signer`). Der Webteil dazwischen kann weder mitlesen noch sich als eine Seite ausgeben.
- Netze und Ports stehen nur am Ort in der Konfiguration. Die App zeigt sie an, kann sie aber nicht ändern. Geprüft wird die
  aufgelöste Adresse, und genau mit ihr wird verbunden.
- **Widerruf:** Token und Schlüssel weg, offene Verbindungen enden sofort. Eine verwendete Außenstelle lässt sich nicht löschen.
- Zustand am Server: `outpost` mit `offline`, `not_set_up`, `not_allowed`, `other_key`, `gone` oder `no_app`. Ist die Außenstelle
  wieder da, werden die betroffenen Server von selbst geprüft.
- Die offenen Verbindungen kennt nur der eine Webteil-Prozess. Mehrere Webteile nebeneinander bräuchten hier eine Ergänzung.

## Außenstelle meldet sich selbst an (ab 0.12.0, Entscheidung vom 2026-12-27: „Beides, je Außenstelle wählbar“)
- Schalter `outposts.logs_in`. Vorgabe bleibt Weiterleiten.
- **Eigenes Schlüsselpaar:** Die Außenstelle hat neben ihrem SSH-Schlüssel einen für Zugänge (`vault`, wie der Sammler). Der Webteil
  kennt nur den öffentlichen Teil. Ein Zugang gehört entweder dem Sammler oder genau einer Außenstelle (`credentials.outpost_id`)
  und ist nur für sie verschlüsselt.
- **Bewusst kein Umverschlüsseln vorhandener Zugänge durch den Sammler:** Sonst könnte, wer nur die Datenbank ändern kann, eine
  eigene „Außenstelle“ eintragen und bekäme alle Schlüssel. Darum gibt ein Mensch Zugänge für die Außenstelle eigens ein oder
  lässt sie neu erzeugen. Den Besitzer eines Zugangs zu wechseln verlangt das Geheimnis neu.
- **Ablauf:** Der Sammler steuert weiter (Warteschlange, Host-Key, Reihenfolge, Auswertung). Je Anmeldung öffnet er einen Kanal
  `login@serverinventory` in seiner SSH-Verbindung zur Außenstelle und schickt Adresse, bestätigten Host-Key und den verschlüsselten
  Zugang. Die Außenstelle speichert keine Zugänge: Löschen in der App wirkt mit der nächsten Prüfung.
- **Befehle** gehen als Name aus dem Manifest plus Werte und Prüfsumme hinaus (`probe.Recipe`), nie als Text. Die Außenstelle baut
  den Befehl aus ihren eigenen Manifesten und führt nur aus, was genau übereinstimmt; sonst `old_program` (nicht lesbar, letzter
  Wert bleibt).
- Netze und Ports am Ort gelten auch hier; Adressbereiche eines Zugangs prüft die Außenstelle an der echten Adresse.
- Neu einrichten auf demselben Rechner behält den Schlüssel, auf einem anderen sind die Zugänge neu einzugeben. Mit dem Token allein
  lässt sich der Schlüssel nicht tauschen, nur mit einem neuen Code.
- **Grenzen:** Ein Server, an dem sich eine Außenstelle selbst anmeldet, taugt nicht als Jump-Host (`own_login`). Weiterleiten kann
  sie immer noch, für die Netzsuche. Eine übernommene Außenstelle kann über die Server hinter ihr Falsches melden. Schlüssel, die
  nie im Webteil waren (am Ort erzeugt), gibt es nicht; selbst mitgebrachte gehen durch den Webteil und werden dort sofort verschlüsselt.

## Offen
- Dieselben privaten Adressen in zwei entfernten Netzen (etwa zweimal 192.168.1.0/24) gehen noch nicht: Netze und Adressen sind
  in der Datenbank eindeutig. Vor einem Umbau besprechen.

## Prüfung
- `tests/helper/run.sh`, `outpost.sh`, `freebsd.sh`; Windows und macOS in der CI (`internal/helper/real_test.go`).
- `internal/server/helper_test.go`, `outpost_test.go`, `outpost_login_test.go`, Fallen `helper.*` und `outpost.*`, Browser-Tests in `ssh.spec.js`.
