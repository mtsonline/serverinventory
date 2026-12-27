# Etappe 5: Container (gebaut am 2026-12-27, Abweichungen vom Entwurf unten)

Ziel laut Plan: Docker und Podman mit Status, Aufbau, Inhalt und Updates. Fertig, wenn echte Container mit und ohne
Shell richtig erfasst werden und eine Neustart-Schleife warnt.

## Lesen (Modul `containers`)
- `docker ps -aq --no-trunc`, dann `docker inspect --format …` für die gefundenen Nummern, dasselbe für Podman. Zuerst ohne
  root (Gruppe `docker`, eigenes Podman), sonst mit root; `{each}` bekommt dafür die strenge Form `^[0-9a-f]{64}$`.
- Umgebungsvariablen, Befehlszeile und Labels können Passwörter enthalten und werden nie gelesen. Ausnahme sind einzelne
  Labels mit festem Namen: Compose-Projekt und -Dienst, `org.opencontainers.image.version` und `.source`.
- Aufbau: Image, Kennung (Digest), Ports, eingebundene Verzeichnisse, Netzwerke, Neustart-Regel; riskant sind privilegiert,
  Netz oder Prozesse des Hosts und ein eingebundener Docker-Socket.

## Inhalt
- `docker cp -L <Nummer>:<Datei> -` liest Dateien als tar. Das geht ohne Shell im Image, auch bei gestoppten Containern,
  und führt im Container nichts aus. `docker exec` wird nicht verwendet; die App startet nie einen Container.
- Gelesen werden `/etc/os-release`, die Paketlisten von dpkg (auch `status.d` bei distroless) und apk sowie die
  Konfiguration der Webserver. Die rpm-Datenbank ist binär: solche Pakete stehen als „nicht lesbar“ da, nie als „keine“.
- Die vorhandenen Auswertungen für Programme und Webseiten werden mit diesen Dateien weiterverwendet.

## Speichern und zeigen
- Tabelle `containers` mit fester Nummer je Server, Laufzeit und Name, dazu `gone_at`; Kommentare und Zuständige wie bei
  Webseiten. `apps` und `sites` bekommen `container_id` (leer: direkt auf dem Server). Rechte sind die des Servers.
- Liste mit Filtern, Detailseite, Abschnitt auf der Serverseite.

## Warnen
- Neustart-Schleife: Zustand „restarting“ oder mehr als die eingestellte Zahl Neustarts seit der letzten Prüfung.
- Healthcheck „unhealthy“; beendet mit Fehler trotz Neustart-Regel; Supportende im Container über die vorhandene Regel.

## Updates
- Registry nach dem Digest für dieselbe Kennung fragen (nur öffentliche, abschaltbar, macht der Webteil); Vergleich mit dem
  Digest des laufenden Images. Ohne Antwort „unbekannt“.
- OSV: ganze Listen je Distribution laden, Abgleich im Webteil. Paketnamen gehen nie hinaus.

## Ausprobiert (Docker 29)
- `docker cp -L` liest `/etc/os-release` und `/var/lib/dpkg/status.d` auch aus einem nie gestarteten distroless-Container.
- `docker ps -a --no-trunc --format {{.ID}}/{{.Status}}` nennt den Healthcheck („(unhealthy)“) bei Docker und Podman gleich.
  `{{json .State}}` enthält dagegen Ausgaben des Healthchecks und wird darum nicht gelesen.
- `docker inspect` mit einem JSON-Feld aus einzelnen Angaben (`[{{json .Id}},{{json .Name}},…]`) passt in 500 Zeichen und
  enthält weder Umgebungsvariablen noch Befehlszeilen.

## Was anders wurde als im Entwurf
- Webseiten im Container haben ein eigenes Modul (`container_web`, alle 12 Stunden). Gefragt wird nur, wo ein passendes
  Programm im Container ist.
- Podman wird nur mit root gefragt. `podman cp` kennt kein `-L`. Bei einem gestoppten Podman-Container liefert es für eine
  einzeln eingebundene Datei den Stand aus dem Image; darum zeigt die App dort keine Webseiten und sagt auch nicht, dass sie weg sind.
- Docker 29 gibt auch am Server gebauten Images einen Registry-Namen. Nur der Vermerk `.Identity.Pull` beweist, dass ein Image
  aus einer Registry stammt. Namen eigener Images gehen nie hinaus.
- Neustart-Schleife: Zustand `restarting` oder Zahl der Neustarts in 24 Stunden (`restart_marks`), weil Docker nur zählt.
- Pakete anderer Hersteller (nginx.org, PGDG …) werden nicht mit den Lücken der Distribution verglichen, das Quellpaket `linux` auch nicht.
- Für Befehle mit wechselnden Werten gibt es sudo-Regeln mit regulärem Ausdruck (`internal/collect/sudo.go`, ab sudo 1.9.10).
  sudo-rs (Standard in Ubuntu ab 25.10) kennt keine regulären Ausdrücke: Dort gelten nur die Regeln ohne Werte. Die
  Anleitung in der App nennt den Wechsel zu `sudo.ws`; beides prüft `tests/ssh/sudo.sh` mit echtem sudo.

## Grenzen
- Images mit rpm: Pakete nicht lesbar. Ubuntu: nicht verglichen, die Liste von OSV ist rund 1 GB groß.
- Private Registries werden nie gefragt. Zertifikate in Containern werden nicht gelesen. Konfiguration wird nur in den üblichen
  Ordnern gesucht, WordPress nur in `/var/www/html`.
- Podman ohne root (je Benutzer) wird nicht gefunden.
- Seit Etappe 8b werden für Traefik einzelne Angaben aus Befehlszeile und Labels gelesen (`--entrypoints…address`,
  `traefik.http.routers.…rule` und wenige mehr). Ein `grep` am Server lässt nur diese durch, siehe `plan-webserver.md`.
