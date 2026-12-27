# Etappe 8b, erster Teil: Webseiten von Caddy, lighttpd, HAProxy und Traefik

Wunsch des Projektinhabers vom 27.12.2026: Diese Webserver sollen wie nginx, Apache, Tomcat und IIS jede Webseite einzeln zeigen.

## Wie gelesen wird
- Module `web` und `container_web`, Auswertung in `internal/probe/{gateways,caddy,lighttpd,haproxy,traefik}.go`.
- `web_options` holt aus der Prozessliste nur Angaben, die sagen, wo die Konfiguration liegt (`--config`, `-f`, `--configFile`,
  `--entrypoints.…address`, `--providers.file.…`, `--resume`), nie die ganze Befehlszeile.
- Anders als bei nginx und Apache filtert schon das `grep` am Server auf Teile von Zeilen (`-o`). In diesen Dateien stehen oft
  Passwörter (`basic_auth`, `stats auth`, `basicAuth`, Tokens für DNS). Die Tests legen in jede Datei „geheim“ und führen die
  Befehle des Manifests wirklich aus; kommt das Wort im Ergebnis vor, sind sie rot.
- Befehle im Manifest dürfen jetzt innerhalb von einfachen Anführungszeichen auch `$` und `` ` `` enthalten. Außerhalb bleibt
  alles verboten, was eine Shell ausführt. Bei Befehlen für root mit Filter gilt die sudo-Regel nur für den Teil vor `|`.
- Eine sudo-Regel mit regulärem Ausdruck darf maskiert nicht länger als etwa 1.000 Zeichen sein, sonst passt sie nie.
  `tests/ssh/sudo.sh` fällt dann auf.

## Was erkannt wird
- **Caddy:** Caddyfile mit Snippets, Importen samt Argumenten, mehreren Adressen, `handle`/`route` und Hosts in Matchern (eigene
  Webseite je Name unter einer Wildcard); mit `--resume` oder JSON die gespeicherte laufende Konfiguration.
- **lighttpd:** `$HTTP["host"]`, `$SERVER["socket"]`, Variablen, `include`, Weiterleitung und Proxy.
- **HAProxy:** `use_backend` mit ACLs und Bedingungen, Host-Listen und Map-Dateien, Weiterleitungen, SNI bei `mode tcp`. TCP ohne Namen ist
  keine Webseite.
- **Traefik:** Dateien (YAML, TOML) und Labels an Containern. Eine Webseite aus Labels gehört zum Container mit den Labels.
- Regeln nur für einen Pfad ergeben keine eigene Webseite, wenn der Name schon ganz vorkommt.

## Grenzen
- Nicht gelesen: Einstellungen aus Umgebungsvariablen, Labels an Swarm-Diensten, Kubernetes, Consul/Redis/etcd, `defaultRule` von
  Traefik, `simple-vhost`/`evhost` von lighttpd, YAML in geschweiften Klammern in einer Zeile.
- Dateiordner von Traefik in einem Container nur unter `/etc/traefik`.
- Entry Points in YAML-Listen werden nur mit üblichen Namen erkannt (web, https, …). Sonst fehlen die Ports; sie werden nie geraten.
