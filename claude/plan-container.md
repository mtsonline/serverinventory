# Etappe 5: Container (Entwurf, 2026-12-27)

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
