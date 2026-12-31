# Serverinventar-API (`/api/v1`)

Für andere Programme. Die vollständige Beschreibung aller Routen mit allen Feldern steht maschinenlesbar
unter `/api/v1/openapi.json` (OpenAPI 3.1). Diese Anleitung zeigt mit Beispielen, wie man damit arbeitet.

Alle Beispiele in den `sh`-Blöcken laufen bei jedem Test der Reihe nach gegen einen echten Server
(Test `TestAPIDocs`); sie stimmen also mit dem Stand des Codes überein.

## Anmeldung mit API-Schlüssel

1. Im Profil unter „API-Schlüssel“ einen Schlüssel anlegen (er wird nur einmal angezeigt, beginnt mit `si_`).
   Per API geht das mit `POST /me/apikeys` und `{"name":"Wiki"}`, wenn man schon angemeldet ist.
2. Bei jeder Anfrage mitschicken: `Authorization: Bearer si_…`.

Der Schlüssel handelt mit den Rechten der Person, der er gehört. Für andere Programme am besten ein eigenes
technisches Konto mit passender Rolle anlegen. Schlüssel nur serverseitig speichern, nie im Browser. Mit
Schlüssel ist kein CSRF-Header nötig; Anfragen aus dem Browser mit Sitzung brauchen
`X-Requested-With: serverinventory`.
Schlüssel löschen: `DELETE /me/apikeys/{id}` (die IDs liefert `GET /me/apikeys`).

## Was mit einem Schlüssel nicht geht

Änderungen, die dauerhaft Zugang geben, verlangen eine Anmeldung vor höchstens 15 Minuten. Ein Schlüssel
kann sie nie ausführen; so wird aus einem gestohlenen Schlüssel kein neuer Zugang. Die Antwort ist dann 403
mit dem Code `fresh_login`. Das betrifft: Konten, Rollen und Gruppen ändern, Anmelde- und
Verzeichniseinstellungen, Anmeldedauer, API-Schlüssel anlegen, Passkeys anlegen oder löschen, das eigene
Konto löschen. In `openapi.json` steht bei diesen Routen „fresh login“. Lesen geht mit Schlüssel immer, wenn
die Person das Recht hat.

## Antworten und Fehler

- JSON, Zeiten in RFC 3339 (UTC), IDs sind Zahlen. Neu Angelegtes kommt mit seiner ID zurück, z. B. `{"id":12}`.
- Fehler: HTTP-Status und `{"error": {"code": "bad_request", "message": "err.…"}}`; `message` ist ein
  Übersetzungsschlüssel aus `web/public/i18n/de.json` bzw. `en.json`. Häufig: 400 (Eingabe falsch),
  401 (nicht angemeldet oder Schlüssel ungültig), 403 (kein Recht), 404 (gibt es nicht oder nicht sichtbar),
  409 (Zustand passt nicht, z. B. Name schon vergeben), 429 (zu viele Anfragen, mit `Retry-After`).
- Begrenzungen: Anmeldungen und Anfragen mit Mail-Versand sind pro Konto bzw. IP begrenzt.

## Vorbereitung

Die Beispiele nutzen `curl` und `jq`. `-f` lässt `curl` bei einem Fehler abbrechen, `-s` macht es leise.

```sh
H='Authorization: Bearer si_EXAMPLE'
B=https://inventar.example.com/api/v1
curl -sf $B/site                              # Version, Aussehen, Anmeldewege, Rechte
curl -sf -H "$H" $B/me                        # wer bin ich
```

## Eigenes Konto

```sh
curl -sf -H "$H" -X PUT $B/me -d '{"name":"Anna Berger","lang":"de"}'
curl -sf -H "$H" $B/me/passkeys               # eigene Passkeys
curl -sf -H "$H" $B/me/apikeys                # eigene API-Schlüssel (ohne die Schlüssel selbst)
curl -sf -H "$H" $B/me/export                 # alle eigenen Daten als JSON
```

- Mitteilungen aufs Gerät (Web Push) laufen nur über den Browser (`/push/key`, `/me/push`).
- Konto löschen: `DELETE /me` (frische Anmeldung nötig). Im Protokoll bleiben Änderungen ohne Namen und
  Mail-Adresse stehen, bis die Aufbewahrungsfrist abläuft.

## Konten, Gruppen und Rollen (Recht `core.admin`)

```sh
curl -sf -H "$H" $B/users                     # alle Konten mit ihren Gruppen und Rollen
curl -sf -H "$H" $B/groups                    # Gruppen mit ihren Rollen
curl -sf -H "$H" $B/roles                     # Rollen mit ihren Rechten
```

Ändern geht nur mit frischer Anmeldung (siehe oben): `POST /users`, `PUT /users/{id}`, `POST /groups`,
`PUT` und `DELETE /groups/{id}`, `POST /roles`, `PUT` und `DELETE /roles/{id}`.

- Rechte vergibt man nur über Rollen; welche es gibt, nennt `GET /site` (`permissions`).
- Neue Konten bekommen eine Willkommensmail; erneut senden: `POST /users/{id}/welcome`.

## Inventar: Server, Netze und Listen

Rechte: `inventory.view` (ansehen), `inventory.edit` (ändern), `inventory.comment` (kommentieren),
`inventory.contacts.read` (Zuständige mit Namen sehen), `inventory.contacts.edit` (Zuständige pflegen). Eine
Rolle kann für alles gelten oder nur für ein Netz, eine Liste oder einen Server; was jemand nicht sehen darf,
gibt es für diese Person nicht (404). `GET /me` nennt unter `perms` die Rechte für alles und unter `scoped`
die für einzelne Bereiche.

```sh
NET=$(curl -sf -H "$H" $B/networks -d '{"name":"Büro","cidr":"10.1.0.0/16"}' | jq .id)
LIST=$(curl -sf -H "$H" $B/lists -d '{"name":"Kunden"}' | jq .id)
HOST=$(curl -sf -H "$H" $B/hosts -d '{"name":"web1","address":"10.1.0.11","tags":["php"],"lists":['$LIST']}' | jq .id)
curl -sf -H "$H" "$B/hosts?q=web&network=$NET&limit=100" | jq '.total, .hosts[].name'
curl -sf -H "$H" "$B/hosts?contact=none"      # Server, für die niemand zuständig ist
curl -sf -H "$H" $B/hosts/$HOST               # ein Server, mit Netz und Listen
```

- Adresse ist ein DNS-Name oder eine IP-Adresse, jede nur einmal. Namen löst der Server auf (beim Speichern
  und danach stündlich). Zu einem Netz gehört ein Server von selbst, wenn seine IP-Adresse darin liegt.
- `PUT /hosts/{id}` ersetzt alle Angaben: vorher lesen, ändern, ganz zurückschicken.

Viele auf einmal, erst zur Probe (`dry_run`), dann mehrere gemeinsam ändern:

```sh
curl -sf -H "$H" $B/hosts/import -d '{"text":"10.1.0.12; web2; php, prod\n10.1.0.13","dry_run":true}'
curl -sf -H "$H" $B/hosts/import -d '{"text":"10.1.0.12; web2; php, prod\n10.1.0.13","lists":['$LIST']}'
curl -sf -H "$H" $B/hosts/change -d '{"ids":['$HOST'],"add_tags":["prod"],"remove_tags":["php"]}'
curl -sf -H "$H" $B/hosts/change -d '{"ids":['$HOST'],"trash":true}'      # in den Papierkorb
curl -sf -H "$H" $B/hosts/change -d '{"ids":['$HOST'],"restore":true}'    # und zurück
curl -sf -H "$H" $B/hosts/test -d '{"ids":['$HOST'],"test":true}'       # Testsystem, zurück mit false
curl -sf -H "$H" $B/hosts/test -d '{"ids":['$HOST'],"test":false}'
curl -sf -H "$H" $B/tags                      # alle Schlagworte
curl -sf -H "$H" "$B/hosts/export.csv?tag=prod&sep=semicolon"
```

- `POST /hosts/test` (auch `sites`, `apps`, `containers`) markiert Testsysteme, der Filter `test=yes` oder `test=no` findet sie. `null` heißt: wie
  der Container oder Server, auf dem es läuft; nur dort steht dann `test_own: null`.
- Ist beim Import eine Zeile falsch, wird nichts gespeichert; die Antwort nennt je Zeile das Ergebnis.
- Der Papierkorb wird nach `trash_days` geleert. Netze und Listen löscht `DELETE` sofort; die Server bleiben.

## Kommentare und Zuständige

```sh
curl -sf -H "$H" $B/hosts/$HOST/comments -d '{"field":"address","body":"Wechselt im März."}'
curl -sf -H "$H" $B/networks/$NET/comments -d '{"body":"Nur für das Büro."}'
curl -sf -H "$H" $B/hosts/$HOST/comments
CON=$(curl -sf -H "$H" $B/contacts -d '{"kind":"unit","name":"IT-Betrieb","email":"it@example.com"}' | jq .id)
curl -sf -H "$H" -X PUT $B/networks/$NET/duties -d '[{"duty":"technical","contact_id":'$CON'}]'
curl -sf -H "$H" $B/hosts/$HOST/responsible   # vom Netz übernommen
```

- `field` nennt die Angabe, zu der ein Kommentar gehört; leer = zum Ganzen. Beim Ändern (`PUT /comments/{id}`)
  bleibt der alte Text als Fassung erhalten.
- Aufgaben: `technical`, `business`, `privacy`. Je Aufgabe gilt der genaueste Eintrag: Server, dann Listen,
  dann das kleinste Netz.
- Rollen nur für einen Bereich setzt `PUT /{hosts|lists|networks}/{id}/access` (Recht `core.admin`, frische
  Anmeldung nötig).

## Webseiten und Anwendungen

Sie werden bei jeder Prüfung gefunden; anlegen lassen sie sich nicht. Es gelten die Rechte für ihren Server.

```sh
curl -sf -H "$H" "$B/sites?kind=wordpress&version=6"             # WordPress 6 und alle 6.x
curl -sf -H "$H" "$B/sites?certificate=soon&sort=certificate"    # Zertifikate, die binnen 30 Tagen enden
curl -sf -H "$H" "$B/sites?core=changed"                         # WordPress mit veränderten Kerndateien
curl -sf -H "$H" "$B/sites?flaws=any"                            # WordPress mit bekannten Lücken in Plugins oder Themes
curl -sf -H "$H" "$B/apps?support=ended"                         # Anwendungen ohne Support
curl -sf -H "$H" "$B/apps?host=$HOST"                            # was auf einem Server ist
curl -sf -H "$H" $B/site-kinds                                   # Arten mit Version und Anzahl
curl -sf -H "$H" $B/app-versions                                 # Anwendungen mit Version und Zahl der Server
curl -sf -H "$H" "$B/hosts?app=nginx"                            # Server mit dieser Anwendung
curl -sf -H "$H" $B/online                                       # was aus dem Internet geladen wird
```

- `support` ist `package`, wenn das Betriebssystem das Programm pflegt, und `unknown`, wenn nichts bekannt ist.
- `GET /sites/{id}` nennt bei WordPress auch Plugins, Themes und die Dateien, die nicht dem Original entsprechen.
- Kommentare und Zuständige: dieselben Aufrufe wie bei Servern unter `/sites/{id}` und `/apps/{id}`.
- Nicht mehr Gefundenes liefert `gone=true`. Nur das lässt sich mit `DELETE` entfernen; sonst antwortet die API mit 409.

## Container

```sh
curl -sf -H "$H" "$B/containers?state=restarting"                # startet immer wieder neu
curl -sf -H "$H" "$B/containers?flaws=fixed&sort=-flaws"         # bekannte Lücken, für die es eine Korrektur gibt
curl -sf -H "$H" "$B/containers?image_state=newer"               # die Registry liefert ein neueres Image
curl -sf -H "$H" "$B/containers?risk=any"                        # mit riskanten Einstellungen
curl -sf -H "$H" "$B/containers?host=$HOST"                      # was auf einem Server ist
```

- `flaws` ist `null`, wenn nicht verglichen wurde; `0` heißt verglichen und nichts gefunden. Das gilt auch bei Servern und Webseiten. `packages` ist `null`, wenn die
  Pakete nicht lesbar waren.
- `GET /containers/{id}` nennt die Lücken einzeln. Was darin läuft, liefern `GET /apps?container={id}` und
  `GET /sites?container={id}`.
- Kommentare, Zuständige, `gone=true` und `DELETE` sind wie bei Webseiten.

## Bekannte Sicherheitslücken

```sh
curl -sf -H "$H" "$B/hosts?flaw=CVE-2026-1234"                   # Server mit dieser Lücke, in Paketen, Containern oder WordPress
curl -sf -H "$H" "$B/hosts?flaws=fixed&sort=-flaws"              # Server mit Lücken, für die es eine Korrektur gibt
curl -sf -H "$H" $B/hosts/$HOST/flaws                            # die Lücken in den Paketen eines Servers
```

- `state` sagt, ob verglichen wurde: `compared`, `waiting` (die Liste fehlt noch), `unsupported` (für dieses System gibt es keine),
  `unread` (die Pakete sind nicht bekannt) oder `off` (abgeschaltet).
- `fixed` ist die Version mit der Korrektur, leer heißt: noch keine. `paid` steht für Korrekturen, die ein Abonnement brauchen,
  `offered` dafür, dass der Server das Update schon in seiner Liste hat. `advisory` ist die Meldung der Distribution.

## Verbindungen, Host-Keys und Ergebnisse

Rechte: `connect.view` (Verbindungen und Zugänge ansehen, nie die Geheimnisse), `connect.edit` (ändern, nur für alles),
`connect.trust` (Host-Keys bestätigen), `connect.check` (Prüfung starten). Zugänge und Einstellungen ändern sowie
Host-Keys bestätigen verlangt eine frische Anmeldung und geht darum nicht mit einem API-Schlüssel.

```sh
curl -sf -H "$H" $B/collector                 # läuft der Sammler, was ist fällig
curl -sf -H "$H" $B/credentials               # Zugänge ohne Geheimnisse
curl -sf -H "$H" $B/hosts/$HOST/effective     # was für diesen Server gilt und woher es kommt
curl -sf -H "$H" $B/hosts/$HOST/status        # Zustand, Host-Keys, gelesene Daten
curl -sf -H "$H" $B/hosts/$HOST/changes       # was sich geändert hat
curl -sf -H "$H" $B/hosts/check -d '{"ids":['$HOST']}'   # bald prüfen
curl -sf -H "$H" "$B/hosts?state=trouble"     # Server, bei denen die Prüfung nicht klappt
curl -sf -H "$H" $B/host-keys                 # Host-Keys, die auf eine Entscheidung warten
curl -sf -H "$H" $B/modules                   # alle Befehle, die auf Servern ausgeführt werden
curl -sf -H "$H" $B/systems                   # Betriebssysteme mit Zahl der Server
```

Netze durchsuchen (Recht `connect.scan`, übernehmen zusätzlich `inventory.edit`):

```sh
curl -sf -H "$H" -X PUT $B/networks/$NET/scan -d '{"ports":[22],"every_hours":24,"per_second":50}'
curl -sf -H "$H" -X POST $B/networks/$NET/scan/start
curl -sf -H "$H" $B/networks/$NET/scan        # läuft sie, wie weit, wie viel gefunden
curl -sf -H "$H" "$B/found?network=$NET"      # Gefundenes, das noch kein Server ist
curl -sf -H "$H" $B/found/adopt -d '{"ids":[1,2],"tags":["neu"]}'
curl -sf -H "$H" $B/found/ignore -d '{"ids":[3],"ignored":true}'
```

- `status.results[].unread` nennt Angaben, die nicht lesbar waren, mit Grund. Ihr Wert in `data` ist der letzte bekannte.
- Einstellungen gelten einzeln vom Genauesten zum Allgemeinen: Server, Listen, kleinstes Netz, größere Netze, alle.
  Widersprechen sich zwei Listen, ist der Zustand `conflict` und es wird nicht geprüft, bis am Server entschieden ist.

## Helfer und Außenstellen

Ansehen mit `connect.view`, sperren und löschen mit `connect.edit`. Codes erzeugen, bestätigen, anlegen und umbenennen
verlangt eine frische Anmeldung und geht darum nicht mit einem API-Schlüssel.

```sh
curl -sf -H "$H" $B/helpers                   # Sammelcodes, wartende Helfer, wie viele sich melden
curl -sf -H "$H" $B/hosts/$HOST/helper        # der Helfer eines Servers, sonst null
curl -sf -H "$H" $B/helper-programs           # Programme zum Herunterladen, mit Prüfsumme
curl -sf -H "$H" $B/outposts                  # Außenstellen: Zustand, erlaubte Netze und Ports
```

- `DELETE /helpers/{id}` und `POST /outposts/{id}/block` sperren sofort.
- `PUT /outposts/{id}` mit `{"logs_in":true}`: Die Außenstelle meldet sich selbst an den Servern an. Dann zählen dort nur Zugänge
  mit ihrer `outpost_id`, sonst nur solche ohne. `409`, solange `can_log_in` falsch ist.
- Was unter `/helper/…` und `/outpost/…` liegt, rufen nur die Programme selbst auf, mit einem eigenen Token.

## Einstellungen (Recht `core.admin`)

Aufbewahrungsfristen in Tagen, für Protokoll, Mail-Protokoll und Papierkorb:

```sh
curl -sf -H "$H" $B/retention
curl -sf -H "$H" -X PUT $B/retention -d '{"audit_days":730,"mail_days":90,"trash_days":90}'
```

Aussehen: Name und Akzentfarben. Farben mit zu wenig Kontrast lehnt der Server ab.

```sh
curl -sf -H "$H" -X PUT $B/branding -d '{"name":"Serverinventar Nord","accent":"#0b5cad","accent_dark":""}'
```

Mailtexte: `GET` nennt je Text die erlaubten Platzhalter und den mitgelieferten Text.

```sh
curl -sf -H "$H" $B/mail-templates
curl -sf -H "$H" -X PUT $B/mail-templates/login/de -d '{"subject":"Anmelden bei {{site}}","body":"{{link}}"}'
curl -sf -H "$H" -X DELETE $B/mail-templates/login/de   # wieder der mitgelieferte Text
```

Dringlichkeit der Mitteilungen, wenn ein Gerät nichts Eigenes eingestellt hat:

```sh
curl -sf -H "$H" -X PUT $B/push-urgency -d '{"urgency":"normal"}'
curl -sf -H "$H" $B/push-urgency
```

Anmeldung und Verzeichnis lesen:

```sh
curl -sf -H "$H" $B/session-days              # wie lange Anmeldungen halten
curl -sf -H "$H" $B/login-settings            # Knopftexte, OpenID Connect, Proxy
curl -sf -H "$H" $B/directory                 # Verzeichnis-Abgleich (LDAP)
curl -sf -H "$H" $B/directory/runs            # letzte Läufe
curl -sf -H "$H" $B/scim                      # SCIM: Stand, Adresse und Token (ohne die Token selbst)
```

- Anmeldung ändern: `PUT /login-settings` mit dem ganzen Datensatz aus `GET` (Secrets leer lassen, dann
  bleiben die gespeicherten; ändert sich die Adresse des Anbieters, muss das Secret neu mit). Für OpenID Connect nennt `GET` die Adressen, die beim Anbieter einzutragen sind:
  `oidc_redirect_uri`, `oidc_logout_uri` (Rückkehr nach dem Abmelden) und `oidc_backchannel_uri`.
- Benutzername (`username`) ist freiwillig: bis 100 Zeichen, Buchstaben, Ziffern und `. _ - @ \`, eindeutig ohne
  Rücksicht auf Groß- und Kleinschreibung (sonst `409 err.username_taken`). Anmelden kann man sich damit nicht direkt;
  er dient der Zuordnung bei OpenID Connect und Proxy-Login.
- Zuordnung beim ersten Anmelden: `oidc_match` bzw. `proxy_match` ist `email` (Standard, über die bestätigte
  Mail-Adresse) oder `username` (über den Benutzernamen; bei OIDC aus dem Claim `oidc_claim_username`, Standard
  `preferred_username`; beim Proxy aus der Kopfzeile, die Mail-Adresse für neue Konten optional aus
  `proxy_email_header`). Bringt der Anbieter einen Benutzernamen mit, bekommt ihn ein Konto ohne Benutzernamen, wenn
  ihn niemand sonst hat; ein vorhandener wird nie überschrieben.
- Gruppen von OpenID Connect: `oidc_claim_groups` (z. B. `groups`) und optional `oidc_groups_allowed`. Solche
  Gruppen (in `GET /groups` mit `"synced":true,"source":"oidc"`) haben schreibgeschützte Namen und Mitglieder.
- `POST /auth/logout` antwortet bei eingeschaltetem `oidc_single_logout` und einer OIDC-Sitzung mit `redirect`:
  dorthin den Browser schicken, der Anbieter leitet danach zur Startseite zurück.
- Verzeichnis: `attr_username` (z. B. `uid` oder `sAMAccountName`, leer = keiner) übernimmt den Benutzernamen aus
  dem Verzeichnis; hat ihn schon ein anderes Konto, bleibt er weg und der Lauf nennt das in `notes`.
- Verzeichnis: `PUT /directory` (ganzer Datensatz), Vorschau ohne Änderungen mit
  `POST /directory/run` und `{"preview":true}`, sofort abgleichen mit `{"preview":false}`.

## SCIM 2.0 für Identitätsanbieter

Über SCIM (RFC 7643, RFC 7644) legt ein Identitätsanbieter Personen und Gruppen an, ändert und sperrt sie. Die
Schnittstelle liegt unter `<SI_BASE_URL>/scim/v2`, nicht unter `/api/v1`, und hat eigene Token: API-Schlüssel und
Sitzungen gelten dort nicht, und mit einem SCIM-Token kommt niemand in die übrige API.

Einrichten:

1. In der Verwaltung unter „Identitätsanbieter (SCIM)“ einschalten und einen Token erzeugen (`PUT /scim`,
   `POST /scim/tokens`, beides nur mit frischer Anmeldung).
2. Beim Anbieter Adresse und Token eintragen. Entra ID: Unternehmensanwendung, Bereitstellung, „Mandanten-URL“ und „Geheimes
   Token“. Okta: SCIM 2.0 mit „HTTP Header“ (Bearer), eindeutiges Feld `userName`.
3. Den Gruppen, die danach in der Verwaltung stehen, Rollen geben. Ohne Rolle hat niemand Rechte.

Was unterstützt wird:

- `/Users` und `/Groups` mit `GET`, `POST`, `PUT`, `PATCH` und `DELETE`; `/ServiceProviderConfig`, `/ResourceTypes`, `/Schemas`.
- Filter mit allen Operatoren, `and`, `or`, `not`, Klammern und Wertpfaden wie `emails[type eq "work"].value`; seitenweise mit
  `startIndex` und `count` (höchstens 200); `attributes` und `excludedAttributes`. Nicht: Sortieren, ETag, Bulk,
  Gruppen in Gruppen.
- Gespeichert werden `userName`, `externalId`, `displayName`, `name`, `active` und eine Mail-Adresse (die primäre, sonst die vom
  Typ `work`, sonst die erste; ohne `emails` muss `userName` eine Adresse sein). Alles andere wird angenommen, aber nicht
  gespeichert; `/Schemas` nennt genau, was bleibt.

Was dabei gilt:

- Der Anbieter sieht nur, was von ihm kommt oder mit ihm verknüpft ist. Gibt es zu Mail-Adresse oder Benutzername schon ein
  Konto, wird es verknüpft; das lässt sich abschalten (`link_existing`), dann kommt `409`.
- `active: false` sperrt das Konto und beendet seine Sitzungen. `DELETE` sperrt es ebenfalls; gelöscht wird nichts. Kommt die Person
  zurück, bekommt sie dasselbe Konto mit neuer Kennung.
- Wen Admins oder der Verzeichnis-Abgleich gesperrt haben, den entsperrt der Anbieter nicht.
- Eine Gruppe, deren Name in der Verwaltung schon vergeben ist, wird nicht übernommen (`409`), damit niemand über den Anbieter an ihre
  Rollen kommt. Nach `DELETE` bleibt eine Gruppe ohne Mitglieder mit ihren Rollen stehen; Admins können sie löschen.
- Würde niemand mit Verwaltungsrecht übrig bleiben, lehnt die App mit `403` ab.

## Warnungen und Meldungen

```sh
curl -sf -H "$H" $B/warnings/summary                             # Server je Stufe, neue und bestätigte Warnungen
curl -sf -H "$H" "$B/warnings?level=2"                           # offene Warnungen ab Hard, die dringendsten zuerst
curl -sf -H "$H" "$B/warnings?state=resolved&rule=security"      # behobene
curl -sf -H "$H" "$B/hosts?level=critical"                       # Server mit dieser höchsten Stufe
curl -sf -H "$H" $B/warning-rules                                # Schwellen für alle Server
curl -sf -H "$H" -X PUT $B/warning-rules/disk -d '{"enabled":true,"soft":75,"hard":85,"critical":95}'
curl -sf -H "$H" -X DELETE $B/warning-rules/disk                 # zurück zur Vorgabe der App
curl -sf -H "$H" $B/me/notices/count                             # ungelesene eigene Meldungen
curl -sf -H "$H" "$B/me/notices?state=new"
curl -sf -H "$H" -X POST $B/me/notices -d '{"all":true,"action":"read"}'
curl -sf -H "$H" $B/me/notice-settings
curl -sf -H "$H" $B/maintenance -d '{"kind":"hosts","at":'$HOST',"title":"Updates einspielen","starts":"2030-01-08T03:00","zone":"Europe/Vienna","minutes":120,"every":"month","until":"","critical":false}'
curl -sf -H "$H" "$B/maintenance?host=$HOST"                     # was für diesen Server gilt, auch über Listen und Netze
FIRMA=$(curl -sf -H "$H" $B/contacts -d '{"kind":"unit","name":"Dienstleister","email":"dienst@example.com"}' | jq .id)
curl -sf -H "$H" -X PUT $B/contacts/$FIRMA/mail -d '{"level":2,"lang":"de"}'   # Warnungen ab Hard per Mail; die Adresse wird zuerst gefragt
```

- Stufen: 1 Soft, 2 Hard, 3 Critical. `level` 0 bei einem Server heißt nur dann „in Ordnung“, wenn `unknown` leer ist.
- `POST /warnings/handle` mit `ids` und `action` `ack`, `unack`, `mute` oder `unmute`. `mute` braucht `note` (Grund);
  `until` ist das Ende (RFC 3339) oder `null` für „ohne Ende“. Es gilt für alle genannten Warnungen oder für keine.
- Schwellen je Netz, Liste oder Server: dieselben Aufrufe unter `/networks/{id}`, `/lists/{id}` und `/hosts/{id}`.
  `null` lässt eine Stufe weg. Eine Regel überschreibt die allgemeinere immer ganz.
- Eine Meldung nennt die Warnung mit dem Stand von jetzt (`warning`). Verliert jemand das Recht für den Server,
  verschwinden auch die Meldungen dazu.
- Wartungsfenster: `kind` ist `hosts`, `lists`, `networks` oder leer (alle Server), `starts` die Uhrzeit in `zone`. `every` ist leer (einmalig),
  `day`, `week` oder `month` (derselbe Wochentag im Monat, hier der 2. Dienstag). `running_until` und `next` rechnet die App aus. `DELETE
  /maintenance/{id}` beendet ein laufendes Fenster sofort.
- `mail.state` eines Kontakts ist `off`, `ask` (die Anfrage geht gleich hinaus), `asked`, `on` oder `stopped` (abgelehnt oder abbestellt).

## Überwachte Verzeichnisse

```sh
curl -sf -H "$H" "$B/folders?state=changed"                       # Verzeichnisse mit offenen Änderungen
curl -sf -H "$H" "$B/folders/counts?by=state"
WATCH=$(curl -sf -H "$H" "$B/hosts/$HOST/watches" -d '{"path":"/etc","excludes":["*.log","/cups"],"content":true,"level":2,"hours":6,"active":true}' | jq .id)
curl -sf -H "$H" "$B/hosts/$HOST/watches"                         # was für diesen Server selbst festgelegt ist
FOLDER=$(curl -sf -H "$H" "$B/folders?host=$HOST" | jq '.folders[0].id')
curl -sf -H "$H" "$B/folders/$FOLDER"                             # Zustand; seq ist der Stand, den diese Antwort zeigt
curl -sf -H "$H" "$B/folders/$FOLDER/changes?state=settled"       # Verlauf; ohne state: offene Änderungen
curl -sf -H "$H" -X DELETE "$B/hosts/$HOST/watches/$WATCH"
```

- Festlegen lässt sich ein Verzeichnis für alle Server (`/watches`) oder unter `/networks/{id}`, `/lists/{id}` und `/hosts/{id}`.
  Dasselbe Verzeichnis mehrfach: Der genaueste Ort zählt ganz. `"active":false` nimmt es an einem Ort aus.
- `level` ist die Stufe der Warnung (1 bis 3), 0 zeigt Änderungen nur an.
- `POST /folders/{id}/accept` mit `{"seq":…,"changes":[…],"note":"…"}` übernimmt Änderungen in den Vergleichsstand, mit
  `"changes":null` alle. Hat sich seit `seq` wieder etwas geändert, antwortet die API mit 409 und ändert nichts.
- WordPress-Verzeichnisse kommen von selbst dazu (`"automatic":true`), wenn `GET /folders/wordpress` `watch` nennt; ändern mit
  `PUT /folders/wordpress`. Eigene Einträge gehen vor.
- `GET /sites/{id}/suspects` nennt verdächtige Dateien einer WordPress-Seite mit Gründen und, mit dem Recht `folders.traces`,
  Spuren aus den Protokollen. `POST /sites/{id}/suspects/look` hält fest, dass eine Datei geprüft (`"as":"fine"`) oder
  entfernt (`"as":"removed"`) ist, mit `seq` wie beim Übernehmen. `GET /sites?suspects=open` findet die betroffenen Seiten.
- `state` `partly`, `unread` und `new` heißen: Es ist nicht (ganz) bekannt, ob sich etwas geändert hat.

## Admin-Konten, SSH-Keys und Zeitpläne

```sh
curl -sf -H "$H" "$B/doors?state=open"                            # neu und noch von niemandem bestätigt
curl -sf -H "$H" "$B/doors?kind=key&q=SHA256:..."                 # auf welchen Servern ein Key gilt
curl -sf -H "$H" "$B/doors/counts?by=kind"                        # wie viele von jeder Art; by=state, account, network, list
curl -sf -H "$H" "$B/hosts/$HOST/doors"                           # Stand eines Servers und was dort offen ist
curl -sf -H "$H" "$B/doors/export.csv?kind=admin"                 # alle Admin-Konten
```

- `kind` ist `admin`, `key` oder `job`. `what` ist beim Key der Fingerabdruck, beim Zeitplan die Zeit; `name` ist die Bezeichnung des Keys
  oder der Befehl ohne das, was geheim sein könnte.
- `POST /doors/look` mit `{"ids":[…],"seq":…,"as":"fine","note":"…"}` bestätigt Einträge, `"as":"removed"` hält fest, dass sie am Server
  gelöscht sind, `"as":"open"` lässt sie wieder melden. `seq` ist der höchste Stand davon, den man gesehen hat; hat sich seither etwas
  geändert, antwortet die API mit 409 und ändert nichts.
- `whole` `false` bei `GET /hosts/{id}/doors` heißt: Nicht alles war lesbar, es kann mehr geben. Dann gilt auch nichts als verschwunden.

## Sicherungen

Von sich aus kümmert sich die App nicht um Sicherungen. Solange das so ist, antworten alle Adressen hier und der Filter `backup` der
Server mit 404. Ein- und ausschalten dürfen es Admins; Ausschalten löscht nichts, und nach dem Einschalten ist alles „noch nicht geprüft“.

```sh
curl -sf -H "$H" -X PUT "$B/backups/settings" -d '{"on":true}'     # einschalten; GET zeigt, wie es ist
curl -sf -H "$H" "$B/backups?state=bad"                           # zu alt, nicht da, fehlgeschlagen oder verschwunden
curl -sf -H "$H" "$B/backups/counts?by=state"                     # wie viele in welchem Zustand; by=kind, network, list
curl -sf -H "$H" "$B/hosts/$HOST/backups"                         # wie ein Server gesichert wird
curl -sf -H "$H" "$B/hosts?backup=none"                           # Server, für die keine Sicherung bekannt ist
curl -sf -H "$H" "$B/backups/export.csv"                          # alles
NAS=$(curl -sf -H "$H" $B/hosts -d '{"name":"nas","address":"10.1.0.20"}' | jq .id)
curl -sf -H "$H" -X POST "$B/hosts/$NAS/backup-places" -d '{"kind":"files","path":"/backup/shop","pattern":"*.sql.gz","hours":26,"bytes":1000000,"covers":{"id":'$HOST'},"active":true,"note":""}'
```

- Orte legst du unter `/backup-places` (alle Server) oder `/hosts|lists|networks/{id}/backup-places` fest; es gilt der genaueste. Bei
  `kind` `files` zählt die neueste Datei in jeder Tiefe, bei `folders` das neueste Verzeichnis direkt darin, `stated` ist nur eine Angabe.
- `covers` (nur bei einem Server) nennt den Server, der dort gesichert wird. Zustand und Warnungen stehen dann bei diesem.
- `state` `unread` heißt: Niemand konnte nachsehen, oder schon lange nicht mehr. `stated` prüft niemand. Beides ist nie „aktuell“ (`ok`).
- `DELETE /backups/{id}` bestätigt, dass ein verschwundener Dienst (`gone`) gewollt weg ist.

## Datenschutz

```sh
curl -sf -H "$H" "$B/privacy?missing=any"                         # Webseiten, bei denen etwas fehlt; kind=hosts, apps, containers
curl -sf -H "$H" "$B/privacy/counts?by=missing"                   # was wie oft fehlt
curl -sf -H "$H" "$B/privacy/export.csv?missing=responsible"      # Webseiten ohne Zuständige
curl -sf -H "$H" "$B/privacy/hosts/$HOST"                         # own: hier eingetragen; thing.applies: was gilt, thing.from: woher
curl -sf -H "$H" "$B/privacy/hosts" -d "{\"ids\":[$HOST],\"fields\":[\"personal\",\"purpose\"],\"entry\":{\"personal\":\"yes\",\"purpose\":\"Kurse\"}}"
```

- `fields` sagt, welche Angaben gesetzt werden; alle anderen bleiben. Ohne `fields` wird nur vermerkt, dass jemand geprüft hat.
- Je Angabe gilt der genaueste Ort: Eintrag, Container, Server, Liste, kleinstes Netz. Sagen zwei Listen Verschiedenes, steht das Feld
  in `conflicts` und in `missing`.
- Testsysteme fehlen hier überall; nur sie zeigt `test=yes`. Markiert werden sie mit `POST /hosts/test` (siehe oben).
- Verarbeitungsverzeichnis nach Art. 30 DSGVO: Admins schalten es mit `PUT /privacy/settings` ein oder aus (`on`, dazu `controller`,
  `joint`, `representative`, `officer`). `GET /privacy/register` und `/privacy/register.csv` fassen zusammen, was denselben `purpose` hat;
  ausgeschaltet antworten sie mit 404. Der `key` einer Tätigkeit ist der Filter `activity` von `/privacy`.
- `missing` kennt `subjects`, `recipients`, `transfer`, `safeguard` und `measures` nur, solange das Verzeichnis eingeschaltet ist (`register` in `/me`).
- Das Recht `privacy.view` reicht ohne `inventory.view`. Namen von Zuständigen gibt es nur mit `inventory.contacts.read`.

## Quellen und Vorschläge

```sh
curl -sf -H "$H" "$B/sources"                                     # Quellen mit Zustand (Recht sources.edit)
curl -sf -H "$H" "$B/model"                                       # Zustand des Sprachmodells (Recht sources.edit)
curl -sf -H "$H" "$B/suggestions?what=contact&network=$NET"       # offene Vorschläge; state=accepted, dismissed
curl -sf -H "$H" "$B/suggestions?host=$HOST"                      # für einen Server und seine Webseiten; site=…: nur eine
```

- Anlegen und Ändern einer Quelle (`POST /sources`, `PUT /sources/{id}`) und das Bestätigen eines Git-Servers brauchen eine frische
  Anmeldung, gehen also nicht mit einem API-Schlüssel. `POST /sources/{id}/read` liest sie, sobald der Sammler Zeit hat.
- `POST /suggestions` mit `{"ids":[…],"action":"accept"}` übernimmt, `dismiss` verwirft, `reopen` holt Verworfenes zurück. Übernehmen
  braucht dieselben Rechte wie das Eintragen von Hand. Die Antwort nennt `done` und `left`: Dort ist schon etwas anderes eingetragen,
  oder mehrere Kontakte passen. Mit `"replace":true` wird es ersetzt, mit `contact_id` gewählt, wer gemeint ist (0: neu anlegen).
- Vorschläge zu Zuständigen und alle Ausschnitte gibt es nur mit `inventory.contacts.read`.
- `created` und `changed` (seit wann es etwas gibt, zuletzt geändert) werden beim Übernehmen ein Kommentar und brauchen `inventory.comment`.
- `POST /sites/{id}/visit` liest Impressum, Kontakt und Teamseite einer Webseite neu; `GET` zeigt, wie der letzte Besuch ausging.

## Eigenes Netz und Ziele von Webseiten

```sh
curl -sf -H "$H" "$B/own-net"                                     # die Liste und was außerhalb liegt (nur Admins)
curl -sf -H "$H" "$B/hosts/$HOST/leading"                         # Webseiten auf anderen Servern, die hierher führen
```

- `POST /own-net/try` mit `{"entries":["10.0.0.0/8","*.example.com"]}` sagt, was mit dieser Liste außerhalb läge, ohne zu speichern.
  `PUT /own-net` speichert sie und braucht eine frische Anmeldung. Eine leere Liste heißt: keine Grenze, aber Ziele werden nicht abgefragt.
- `GET /sites/{id}/targets` zeigt, wohin eine Webseite führt und was dort ist; `POST` lässt die Ziele neu abfragen (Recht `connect.check`).

## Auswertungen

```sh
curl -sf -H "$H" "$B/hosts/counts?by=os"                          # Verteilung, mit allen Filtern der Liste
curl -sf -H "$H" "$B/sites/counts?by=certificate&network=$NET"
curl -sf -H "$H" "$B/warnings/counts?by=rule"
curl -sf -H "$H" "$B/warnings/history?days=30"                    # Server je Stufe und Tag
curl -sf -H "$H" "$B/updates?kind=security"                       # fehlende Updates nach Paket
curl -sf -H "$H" "$B/hosts?update=openssl"                        # Server, denen dieses Paket fehlt
curl -sf -H "$H" "$B/changes?module=system&from=2026-01-01"       # Änderungen aller Server, die neuesten zuerst
curl -sf -H "$H" "$B/calendar?from=2026-01-01&to=2027-12-31"      # was wann abläuft
curl -sf -H "$H" "$B/search?q=web"                                # ein Feld über alles
curl -sf -H "$H" "$B/updates/export.csv?sep=semicolon"
```

- `value` in einer Verteilung ist der Wert für den gleichnamigen Filter der Liste und führt zu genau so vielen Einträgen.
  Was mehrere Werte hat (zwei Listen, zwei Netze), zählt bei jedem; `total` zählt jeden Eintrag einmal.
- `/changes` blättert mit `before=<id des letzten Eintrags>`.
- Der Verlauf beginnt mit dem Tag, an dem diese Version installiert wurde, und zählt nur Server, die es jetzt gibt.
- `POST /sites/duties` (auch `/apps`, `/containers`) trägt für mehrere zugleich eine Zuständigkeit ein oder, mit `remove`, aus:
  `{"ids":[…],"duty":"technical","contact_id":…,"remove":false}`. Es gilt für alle genannten oder für keine.

## Ansichten, Vorgaben und Berichte

```sh
curl -sf -H "$H" "$B/me"                                         # layout: was für diese Person gilt, samt ihren Ansichten
curl -sf -H "$H" -X POST "$B/views" -d '{"name":"Kritisch","kind":"hosts","query":"level=critical&view=cards","shared":true}'
curl -sf -H "$H" -X PUT "$B/me/layout" -d '{"start":"view:critical","tiles":[{"type":"number","view":"new"},{"type":"share","view":"hosts","by":"os","rows":8}]}'
REPORT=$(curl -sf -H "$H" -X POST "$B/me/reports" -d '{"view":"new","rhythm":"weekly","day":1,"hour":7,"skip_empty":true}' | jq .id)
curl -sf -H "$H" -X POST "$B/me/reports/$REPORT/send"             # sofort senden
ROLE=$(curl -sf -H "$H" "$B/roles" | jq '.[0].id')
curl -sf -H "$H" -X POST "$B/presets" -d "{\"role_id\":$ROLE,\"fixed\":true,\"settings\":{\"pages\":[\"hosts\",\"sites\"]}}"  # nur Admins
curl -sf -H "$H" "$B/presets/preview?user=1"                     # nur Admins: was diese Person sieht
```

- `query` ist, was in der Adresse der Liste steht: Filter, `sort`, `view`, `group`, `columns`, `limit`.
- Eine Ansicht wird mit ihrer Nummer genannt oder, wenn sie mitgeliefert ist, mit ihrem Kürzel (`layout.supplied`).
- `PUT /me/layout` ersetzt die ganze eigene Einrichtung; was darin fehlt, folgt wieder der Vorgabe.
- Nichts davon gibt ein Recht: Jede Liste, jede Kachel und jeder Bericht zeigt nur, was die Person zu diesem Zeitpunkt sehen darf.
- Mit `?as=<Personennummer>` liefern die Listen und Zahlen der Übersicht Admins das, was diese Person sieht.

## Protokoll (Recht `core.audit.read`, Admins immer)

```sh
curl -sf -H "$H" "$B/audit?area=user"                          # Änderungen an Konten, neueste zuerst, je 50
curl -sf -H "$H" "$B/audit?email=bea@example.com&page=2"         # was diese Person getan hat oder was an ihrem Konto geändert wurde
curl -sf -H "$H" "$B/audit?from=2026-12-01T00:00:00Z&to=2027-01-01T00:00:00Z"
curl -sf -H "$H" "$B/audit/export.csv?area=retention&sep=semicolon&lang=de" -o protokoll.csv
curl -sf -H "$H" "$B/mail-log?q=bea@example.com"                 # gesendete Mails: Empfänger und Betreff
```

- Filter (alle freiwillig): `from`, `to` (RFC 3339, `to` ausschließlich), `person` (Konto-Nr.) oder `email`
  (handelnd oder betroffen), `area` (erster Teil der Aktion, z. B. `user`, `role`, `audit`),
  `page` (je 50, `more` sagt, ob es weitergeht).
- Jeder Eintrag hat `action` (z. B. `user.save`), `entity`, `entity_id`, die Person (`actor_*`), bei Konten
  `target_*` sowie `before` und `after` (Geheimnisse sind nie gespeichert).
- Wer die erste Seite abruft oder exportiert, steht selbst im Protokoll (`audit.view`, `audit.export`,
  `mail_log.view`, mit dem Filter). Der CSV-Export umfasst höchstens 100.000 Zeilen.
- `GET /mail-log` nennt nie den Mailtext; `status` ist `sent`, `pending` oder `failed`.

Aufräumen nach dem Beispiel:

```sh
curl -sf -H "$H" -X PUT $B/branding -d '{"name":"","accent":"","accent_dark":""}'
```

## Änderungen

Innerhalb von v1 kommt nur Neues dazu; nichts wird umbenannt. Entfernt wurde bisher nichts.
