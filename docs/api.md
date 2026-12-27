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
curl -sf -H "$H" -X PUT $B/me -d '{"name":"Anna Berger","lang":"de","notify_mail":true,"notify_push":true}'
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

Ändern geht nur mit frischer Anmeldung (siehe oben): `POST /users`, `PUT /users/{uid}`, `POST /groups`,
`PUT` und `DELETE /groups/{gid}`, `POST /roles`, `PUT` und `DELETE /roles/{rid}`.

- Rechte vergibt man nur über Rollen; welche es gibt, nennt `GET /site` (`permissions`).
- Neue Konten bekommen eine Willkommensmail; erneut senden: `POST /users/{uid}/welcome`.
## Einstellungen (Recht `core.admin`)

Aufbewahrungsfristen in Tagen, für Protokoll und Mail-Protokoll:

```sh
curl -sf -H "$H" $B/retention
curl -sf -H "$H" -X PUT $B/retention -d '{"audit_days":730,"mail_days":90}'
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
