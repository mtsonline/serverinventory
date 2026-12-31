# Serverinventar

Barrierefreie Web-App, die Server im eigenen Netz erfasst: Betriebssystem, fehlende Updates,
laufende Anwendungen, Webseiten und Container, mit Warnungen und einstellbaren Ansichten.
Oberfläche auf Deutsch und Englisch, WCAG 2.2 AA.

**Stand: im Aufbau.** Fertig ist, was unten steht. Es fehlen noch Quellen für Kommentare
(Ordner, Git), der Besuch von Webseiten und das lokale Modell dafür. Plan:
[claude/plan-serverinventar.md](claude/plan-serverinventar.md).

## Was es schon gibt

- **Server, Netze und Listen:** anlegen, aus Text importieren (mit Vorschau), suchen, filtern, sortieren, mehrere
  gemeinsam ändern, als CSV exportieren. Tabelle oder Karten mit wählbaren Spalten; der Filter steht in der Adresse und
  lässt sich als Lesezeichen speichern. Zu einem Netz gehört ein Server von selbst über seine IP-Adresse (IPv4 und IPv6).
  Gelöschte Server liegen im Papierkorb, bis die einstellbare Frist abläuft.
- **Fehlende Updates:** apt, dnf, yum, zypper, apk und pacman, mit Sicherheitsupdates, zurückgehaltenen Paketen, nötigem
  Neustart und dem Stand der Paketliste. Fehlt die Liste, steht das dort und nie „aktuell“.
- **Webseiten:** alle Domains aus Apache, nginx, Caddy, lighttpd, HAProxy, Traefik, Tomcat und IIS mit Art (WordPress, Joomla, Drupal, TYPO3, Nextcloud, PHP,
  HTML, CGI, Java, Weiterleitung, Anwendung dahinter …), Version, Verzeichnis, Ports und Ablauf des Zertifikats.
- **WordPress:** Plugins und Themes mit Versionen; die Kerndateien werden mit den Prüfsummen von wordpress.org
  verglichen, ebenso die Dateien der Plugins. Veränderte, fehlende und fremde Dateien werden gemeldet. Der Inhalt von
  `wp-config.php` wird nie ausgewertet; ist das Verzeichnis überwacht, bildet der Server nur ihre Prüfsumme.
- **Verdächtige Dateien in WordPress:** Programme zwischen den Bildern, veränderte Plugins und typische Muster von Schadcode, mit dem,
  was zur selben Zeit geändert wurde, und Spuren aus den Protokollen (Webserver, SSH, FTP). Das ist ein Verdacht und kein Beweis.
  IP-Adressen sieht nur, wer das Recht dazu hat; sie werden nach 14 Tagen gelöscht (einstellbar).
- **Container** von Docker und Podman: Zustand, Healthcheck, Neustarts, Image, Ports, Verzeichnisse, Netz und riskante
  Einstellungen, dazu System, Pakete, Programme und Webseiten im Container. Das geht auch bei gestoppten Containern und
  bei Images ohne Shell. In einem Container wird nie etwas ausgeführt. Umgebungsvariablen werden nie
  gelesen, weil dort oft Passwörter stehen. Von Befehlszeilen und Labels verlassen nur einzelne Angaben mit festem Namen
  den Server, etwa die Ports und Domains von Traefik.
- **Bekannte Sicherheitslücken** in den Paketen der Server und Container und in den Plugins und Themes von WordPress laut
  [OSV](https://osv.dev), für Debian, Ubuntu, Alpine, Rocky Linux, AlmaLinux und openSUSE. Die App lädt die ganzen Listen und vergleicht
  selbst. Alles andere, etwa Red Hat Enterprise Linux, ist „nicht verglichen“ und nie „keine Lücken“. Die Suche nach einer CVE-Nummer
  zeigt alle betroffenen Server. Korrekturen, die es nur mit Ubuntu Pro gibt, sind gekennzeichnet.
- **Neuere Images:** Die App fragt öffentliche Registries, was sie für denselben Namen gerade ausliefern. Images, die am
  Server gebaut wurden oder aus einer eigenen Registry stammen, nennt sie niemandem.
- **Anwendungen,** Dienste und offene Ports, mit Supportende laut [endoflife.date](https://endoflife.date). Pakete des
  Betriebssystems werden nie mit der neuesten Version des Herstellers verglichen. Ohne Daten steht „unbekannt“, nie
  „aktuell“. Die App lädt ganze Listen; Namen und Adressen von Servern gehen nie hinaus, und alles ist abschaltbar.
- **Warnungen in drei Stufen** (Soft, Hard, Critical) zu Zertifikaten, Supportende, veränderten und verdächtigen WordPress-Dateien, Lücken in Plugins, neuen Admin-Konten, SSH-Keys und Zeitplänen, alten und fehlenden Sicherungen, Updates, Lücken ohne angebotenes Update,
  Neustart, vollen Dateisystemen, Containern (Neustart-Schleife, Healthcheck, Absturz, bekannte Lücken, neueres Image), geänderten Host-Keys, überwachten Verzeichnissen, Erreichbarkeit, Anmeldung, alten Paketlisten und falscher Uhr. Schwellen für alles oder je Netz, Liste und Server.
  Warnungen lassen sich bestätigen oder mit Grund stummschalten. Was nicht prüfbar war, zählt nie als in Ordnung.
- **Wartungsfenster,** einmalig, täglich, wöchentlich oder monatlich, für alles, ein Netz, eine Liste oder einen Server: Warnungen entstehen
  weiter, die Meldungen warten bis zum Ende. Gemeldet wird dann nur, was noch offen ist; auf Wunsch kommt Critical trotzdem sofort.
- **Warnungen per Mail an Zuständige,** auch ohne Konto, je Kontakt ab einer Stufe. Die Adresse muss zuerst zustimmen, jede Mail hat einen
  Link zum Abbestellen, und das Einschalten braucht ein eigenes Recht, weil die Angaben die App verlassen.
- **Überwachte Verzeichnisse,** für WordPress von selbst (abschaltbar), sonst freiwillig für alles, ein Netz, eine Liste oder einen Server: neue, geänderte und gelöschte
  Dateien, geänderte Rechte und Besitzer, mit Prüfsummen, Ausnahmen und Warnstufe je Verzeichnis. Änderungen bleiben offen, bis
  sie jemand übernimmt. Gelesen wird in Abständen; das ist ein Hinweis und kein Beweis, denn wer root ist, kann auch die Antwort fälschen.
- **Admin-Konten, SSH-Keys und Zeitpläne** der Linux-Server: wer alles darf (Nummer 0, sudo, doas, Gruppen wie docker), welcher Key bei
  welchem Konto gilt, was cron und systemd zu festen Zeiten starten. Der erste Stand gilt als bekannt, alles Neue wird gemeldet, bis es
  jemand bestätigt. Die Suche nach einem Fingerabdruck zeigt alle Server, auf denen ein Key gilt. Befehle stehen ohne das da, was geheim
  sein könnte. Ohne Rechte von root ist oft nur ein Teil lesbar; dann steht das dabei.
- **Sicherungen,** wenn du es einschaltest (Vorgabe: aus, weil viele Server schon zentral gesichert und dort überwacht werden): Du legst fest,
  wo sie liegen und wie alt die letzte höchstens sein darf, für alles, ein Netz, eine Liste oder einen Server, auch auf einem Server, der
  die Sicherungen anderer sammelt. Dienste von systemd, die dem Namen nach sichern, findet die App von selbst und meldet, wenn sie
  fehlschlagen oder verschwinden. Gelesen werden nur Name, Größe und Zeit, nie der Inhalt. Ob sich eine Sicherung zurückspielen lässt,
  kann nur eine Probe zeigen; das steht auch in der App.
- **Datenschutz:** je Webseite, Anwendung, Container und Server Zuständige, Datenarten, Zweck, Rechtsgrundlage, Löschfrist und
  Auftragsverarbeiter, betroffene Personen, Empfänger, Drittland und Schutzmaßnahmen, eingetragen von Menschen und auch für ganze Netze und Listen. Die Übersicht zeigt, was fehlt, mit Filtern,
  CSV und Druck, auf Wunsch über eine eigene Rolle ohne technische Einzelheiten. „Nicht bekannt“ zählt nie als „nein“.
- **Testsysteme:** Server, Webseiten, Anwendungen und Container lassen sich als Test markieren, einzeln oder mehrere zugleich. Was auf einem
  Testserver läuft, zählt mit, sofern dort nichts anderes steht. Sie fehlen in Datenschutz-Übersicht, Verarbeitungsverzeichnis und Vorschlägen; geprüft und gewarnt wird weiter.
- **Verarbeitungsverzeichnis** nach Art. 30 DSGVO, in der Verwaltung ein- und ausschaltbar: Tätigkeiten nach Zweck mit Verantwortlichen, zum
  Drucken und als CSV. Es kennt nur, was im Inventar steht, und prüft nicht, ob eine Angabe rechtlich stimmt.
- **Quellen und Vorschläge:** Git-Repositorys (https oder SSH), Ordner beim Sammler und Ordner auf Servern, in denen Notizen stehen.
  Daraus liest die App mit festen Regeln, deutsch und englisch und in vielen Schreibweisen, wer zuständig ist, Zweck, Rechtsgrundlage, Löschfrist, Auftragsverarbeiter,
  betroffene Personen, Empfänger, Schutzmaßnahmen, Notizen und Kommentare, seit wann es etwas gibt und wann es zuletzt geändert wurde. Bei Webseiten ohne
  Zuständige liest sie Impressum, Kontakt und Teamseite und findet auch Institut oder Abteilung (abschaltbar). Alles bleibt ein Vorschlag mit
  Fundstelle, bis ihn jemand übernimmt. Zeilen mit Passwörtern und Schlüsseln fallen weg, bevor etwas gespeichert wird.
- **Meldungen,** wenn eine Warnung auftritt, steigt oder behoben ist, nicht bei jeder Prüfung: in der App, als Mitteilung
  auf Geräten (Web Push), per Mail sofort oder als Tagesübersicht, je Person und Stufe. Vieles auf einmal kommt gesammelt.
  Steht der Sammler still, meldet das die Webanwendung.
- **Systemdaten über SSH:** Betriebssystem, Kernel, Prozessor, Speicher, Dateisysteme, Netzwerkadressen und mehr, mit
  Verlauf der Änderungen. Es werden nur Lesebefehle ausgeführt, die in einem Manifest stehen; die App zeigt sie alle
  samt passender sudo-Regel. Was nicht lesbar war, ist gekennzeichnet und behält den letzten Wert.
- **Netze durchsuchen,** auf Wunsch oder in festem Abstand, direkt oder über einen Jump-Host, mit einstellbaren Ports und
  begrenztem Tempo. Die Suche meldet sich nirgends an. Gefundenes wird erst ein Server, wenn es jemand übernimmt.
- **Eigenes Netz:** eine globale Liste aus Namen, IP-Adressen und Netzen. Steht dort etwas, verbindet sich der Sammler nur damit, auch über
  Jump-Hosts und Außenstellen; Server außerhalb sind so gekennzeichnet. Vor dem Speichern zeigt die App, was außerhalb liegen würde.
- **Ziele von Weiterleitungen und Proxys:** Die App zeigt, wohin eine Webseite führt, welcher Server das ist, was dort läuft und was er
  antwortet, und am Zielserver umgekehrt, welche Webseiten zu ihm führen. Abgefragt wird nur die Startseite und nur im eigenen Netz.
  Auch Lastverteiler (nginx `upstream`, Apache `balancer://`); darf nur root deren Datei lesen, hilft eine freiwillige sudo-Regel.
- **Mehrere SSH-Zugänge in fester Reihenfolge,** für alles oder je Netz, Liste und Server, mit Schlüssel oder Passwort, als
  normaler Benutzer, mit sudo, doas oder root, direkt oder über Jump-Hosts. Vor der ersten Anmeldung muss jemand den
  Host-Key bestätigen; zeigt ein Server später einen anderen, meldet sich niemand mehr an.
- **Helfer-App** für Server, an denen kein Port offen sein soll: ein kleines Programm für Linux, Windows, macOS und FreeBSD, das
  sich selbst per HTTPS meldet. Es nimmt nie Befehle an, sondern führt nur die Lesebefehle aus, die fest darin stehen.
- **Außenstellen** für Netze, die der Server nicht erreicht: dasselbe Programm baut von dort eine Verbindung auf, und der Sammler
  meldet sich durch sie hindurch per SSH an. Auf Wunsch meldet sie sich selbst an, mit Zugängen, die nur sie lesen kann. Sie
  verbindet nur in die Netze, die am Ort selbst eingestellt sind.
- **Auswertungen:** jede Liste als Tabelle, Karten oder Diagramm, mit Gruppen, wählbaren Spalten, CSV und Druck; fehlende
  Updates nach Paket, Änderungen aller Server, Ablaufkalender für Zertifikate und Support, Verlauf der Stufen je Tag und ein
  Suchfeld über alles. Jede Zahl entsteht mit denselben Bedingungen wie die Liste, zu der sie führt, und zeigt nie mehr, als
  die Person sehen darf.
- **Eigene Übersicht und Ansichten:** Jede Liste lässt sich mit Filter, Spalten und Darstellung als Ansicht speichern, teilen, als
  Kachel auf die Übersicht legen und als Bericht regelmäßig per Mail schicken. Admins geben Menü, Startseite und Darstellung für
  Personen, Gruppen, Rollen oder alle vor, änderbar oder fest, und sehen in einer Vorschau, was eine Person sieht.
- **Kommentare** zu Servern, Webseiten, Anwendungen, Containern, Netzen, Listen und jeder einzelnen Angabe. Sie bleiben, bis sie jemand ändert oder löscht;
  frühere Fassungen bleiben lesbar.
- **Zuständige** für Technik, Fachliches und Datenschutz, an Webseite, Anwendung, Container, Server, an einer Liste oder an einem Netz. Es gilt der
  genaueste Eintrag. Namen und Kontaktdaten sieht nur, wer das Recht dazu hat.
- **Rechte für alles oder nur für einen Server, eine Liste oder ein Netz.** Was jemand nicht sehen darf, erscheint
  nirgends, auch nicht in Zahlen, Filtern oder im Export.
- **Anmeldung ohne Passwort:** Passkeys (Fingerabdruck, Gesicht, Geräte-PIN) und Anmelde-Link per Mail. Der Link gilt
  einmal und 15 Minuten und wird erst durch einen Klick auf der Seite eingelöst, damit Mail-Scanner ihn nicht verbrauchen.
- **Konten legen Admins an**, oder sie kommen aus OpenID Connect, einem Proxy, dem Verzeichnis oder über SCIM. Ein neues Konto
  hat keine Rechte, bis es eine Rolle bekommt. Frei registrieren kann sich niemand.
- **Wichtige Änderungen verlangen eine frische Anmeldung** (höchstens 15 Minuten alt): Benutzer, Gruppen, Rollen,
  Anmelde-Einstellungen, Passkeys und API-Schlüssel. Die App fragt dann nach, ohne dass Eingaben verloren gehen.
- **Single Sign-on (Verwaltung > Anmeldung):** OpenID Connect (Keycloak, Microsoft Entra ID, Authentik …; Code-Flow mit
  PKCE, Nonce, an den Browser gebundenem State) und Anmeldung über einen vorgeschalteten Proxy (Kopfzeile wie
  `Remote-User`, nur von eingetragenen Adressen). Gruppen aus einem Claim werden bei jeder Anmeldung übernommen.
  Adressen für den Anbieter: Redirect `<SI_BASE_URL>/api/v1/auth/oidc/callback`, nach dem Abmelden `<SI_BASE_URL>/`,
  Back-Channel Logout `<SI_BASE_URL>/api/v1/auth/oidc/backchannel-logout`.
- **Verzeichnis-Abgleich (Verwaltung > Verzeichnis):** Personen und Gruppen aus LDAP oder Active Directory, nur über
  ldaps:// oder StartTLS. Mit Vorschau, Zeitplan und Obergrenze, wie viele Konten ein Lauf sperren darf.
- **Identitätsanbieter über SCIM 2.0 (Verwaltung > Identitätsanbieter):** Entra ID, Okta und andere legen Personen und
  Gruppen selbst an, ändern und sperren sie. Adresse für den Anbieter: `<SI_BASE_URL>/scim/v2`, dazu ein Token aus der
  Verwaltung. Der Anbieter sieht nur seine eigenen Personen und Gruppen, kann Gesperrtes der Admins nicht entsperren und
  die letzte Administration nicht sperren. Einzelheiten: `docs/api.md`.
- **Rollen:** frei anlegbar, für Personen und Gruppen. Die letzte Administration lässt sich nicht entfernen.
- **Geheimnisse verschlüsselt:** Client-Secret, Verzeichnis-Passwort, Texte wartender Mails und weitere Geheimnisse
  liegen nur verschlüsselt in der Datenbank (AES-256-GCM). Der Schlüssel steht außerhalb der Datenbank.
- **SSH-Zugänge kann nur der Sammler lesen:** Er ist ein eigener Dienst mit eigenem Schlüssel. Die Webanwendung kann
  Zugänge verschlüsseln, aber nicht lesen (HPKE mit X-Wing, also auch gegen künftige Quantencomputer).
- **Protokoll:** wer wann was geändert hat (vorher und nachher) und welche Mails an wen gingen, mit Filtern und CSV.
  Auch das Einsehen wird protokolliert.
- **Mailvorlagen,** Name, Logo und Farben (mit Kontrastprüfung).
- **Datenschutz:** eigene Daten herunterladen, Konto löschen, einstellbare Aufbewahrungsfristen.
- **API** unter `/api/v1` mit API-Schlüsseln, beschrieben in `/api/v1/openapi.json` und [docs/api.md](docs/api.md).

## Ausprobieren auf dem eigenen Rechner

Braucht nur Docker mit Compose. Keine Domain, kein Mailserver: Mails landen als Dateien im Ordner `mails`.

1. `docker-compose.local.yml` in einen leeren Ordner legen und dort ein Terminal öffnen. Unter Linux vorher
   `mkdir -m 777 mails`.
2. `docker compose -f docker-compose.local.yml up -d`
3. **http://localhost:8087** öffnen (genau diese Adresse), `admin@example.com` eingeben und „Anmelde-Link senden“ wählen.
4. Im Ordner `mails` die neueste `.eml`-Datei öffnen und den Link anklicken.

Beenden: `docker compose -f docker-compose.local.yml down`, samt allen Daten: zusätzlich `-v`.

## Helfer und Außenstellen

Beides ist ein Programm, `serverinventory-helper`. Es liegt im Image, die App bietet es zum Herunterladen an und zeigt die
fertigen Befehle samt Prüfsumme. Nach außen braucht es nur HTTPS zur Adresse der App, eingehend nichts.

**Helfer:** auf der Seite eines Servers „Helfer einrichten“ wählen. Für viele Server gibt es unter „Helfer“ einen Sammelcode; was
sich damit meldet, muss dort erst jemand bestätigen.

```bash
sudo ./serverinventory-helper setup --server https://inventar.example.com   # fragt nach dem Code
serverinventory-helper commands                # jeder Befehl, den er hier ausführen kann
sudo ./serverinventory-helper update           # neue Version an die Stelle der alten
sudo serverinventory-helper remove
```

- Er läuft mit allen Rechten, damit er alles lesen kann. Mit `--user NAME` läuft er als vorhandener Benutzer, mit `--sudo` oder
  `--doas` zusätzlich mit den Regeln, die die App anzeigt (nicht unter Windows).
- `--ca DATEI` nimmt zusätzlich eine eigene Zertifizierungsstelle an, `--no-service` legt keinen Dienst an.
- Er aktualisiert sich nicht selbst. Seine Version steht auf der Seite des Servers.

**Außenstelle:** unter „Außenstellen“ anlegen und auf einem Rechner im entfernten Netz einrichten, danach bei der Verbindung eines
Netzes, einer Liste oder eines Servers den Weg „Über eine Außenstelle“ wählen.

```bash
sudo ./serverinventory-helper outpost setup --server https://inventar.example.com --networks 192.0.2.0/24 --ports 22
sudo serverinventory-helper outpost allow --networks 192.0.2.0/24,198.51.100.0/24   # später ändern, nur am Ort
sudo serverinventory-helper outpost remove
```

- Je Außenstelle wählst du unter „Anmeldung ändern“, wer sich an den Servern dahinter anmeldet:
  - **Sammler, durch sie hindurch** (Vorgabe): SSH ist vom Sammler bis zum Server verschlüsselt. Weder die Außenstelle noch die
    Webanwendung kann mitlesen. Alle Zugänge bleiben beim Sammler.
  - **Außenstelle selbst:** Lege unter „Verbindungen“ Zugänge nur für sie an und trage sie wie andere ein. Lesen kann sie nur
    diese Außenstelle, auch der Sammler nicht. Wird die Zentrale übernommen, sind diese Schlüssel also nicht dabei. Wird die
    Außenstelle übernommen, sind nur ihre eigenen betroffen. Sie führt damit nur Befehle aus ihren eigenen Prüfmodulen aus.
    Halte darum ihr Programm auf dem Stand der App (`sudo ./serverinventory-helper update`); was sie nicht kennt, ist als nicht
    lesbar gekennzeichnet.
- Sammler und Außenstelle erkennen einander an Schlüsseln. Nach dem Start gibt das Programm alle Rechte ab.
- Wird eine Außenstelle gestohlen oder übernommen: sperren, löschen, neu anlegen und ihre Schlüssel auf den Servern entfernen.
- Ein eigener Reverse Proxy muss WebSocket durchlassen. Bei nginx sind das
  `proxy_http_version 1.1;`, `proxy_set_header Upgrade $http_upgrade;` und `proxy_set_header Connection "upgrade";` für
  `/api/v1/outpost/line`.
- Bekommt der Sammler einen neuen Schlüssel, müssen die Außenstellen neu eingerichtet werden.

„Sperren“ in der App wirkt bei beiden sofort.

## Betrieb auf dem Server

Voraussetzungen: Linux-Server mit Docker und Compose, eine Domain, deren DNS auf den Server zeigt, ein Mail-Zugang
(SMTP) und entweder freie Ports 80 und 443 oder ein vorhandener Reverse Proxy.

```bash
git clone https://github.com/mtsonline/serverinventory.git && cd serverinventory
./scripts/setup-server.sh   # fragt alles Nötige ab und legt .env an
docker compose up -d
```

Dann `https://<SI_HOST>` öffnen und mit der Adresse des Administrators anmelden. Das Skript lässt sich jederzeit
erneut ausführen: Bisherige Werte sind die Vorgaben, die alte `.env` wird gesichert, Datenbank-Passwort und
Schlüssel bleiben gleich.

- **Ohne eigenen Reverse Proxy:** Caddy holt das HTTPS-Zertifikat automatisch.
- **Mit eigenem Reverse Proxy:** die Domain auf `http://127.0.0.1:8087` weiterleiten (Port: `SI_PORT`), mit den Headern
  `Host` und `X-Forwarded-For`. Passkeys brauchen HTTPS und einen Domainnamen.
- **Mailserver auf demselben Server:** Das Skript fragt danach und lässt seinen Namen im Container auf den Server
  zeigen. Er muss auch auf der Docker-Brücke lauschen, und die Firewall muss die Docker-Netze zulassen.
- **Container:** Die App läuft ohne root und ohne Shell, mit schreibgeschütztem Dateisystem und ohne Capabilities.
  Die Datenbank hängt nur im internen Docker-Netz. Der Sammler ist ein eigener Container; er muss die
  Server im Netz über SSH erreichen, die App nicht.

**Updates:** `git pull && docker compose up -d`. Änderungen an der Datenbank laufen beim Start von selbst.

### Sprachmodell (freiwillig)

Ein kleines Sprachmodell liest in „Quellen“ und beim Besuch von Webseiten auch gewöhnliche Sätze, in denen feste Regeln
nichts erkennen, deutsch und englisch. Es läuft nur auf dem eigenen Rechner, in einem Container ohne Netz und ohne Zugang
zur Datenbank, und sieht nur Text, aus dem Zeilen mit Passwörtern und Schlüsseln entfernt sind. Alles, was es findet, ist
ein Vorschlag mit Fundstelle. Auf Webseiten wird es gefragt, wenn die Regeln keinen Namen finden, zum Beispiel bei einer
Teamseite mit vielen Adressen: Dort sucht es Institut oder Abteilung und die Leitung.

- **Einschalten:** `./scripts/setup-server.sh` fragt danach, dann `docker compose up -d`. Beim ersten Mal lädt es das
  Modell (Qwen3.5 mit 4 Milliarden Parametern, Apache 2.0, 2,7 GB) von Docker Hub und prüft die Prüfsumme.
- **Bedarf:** etwa 5 GB Arbeitsspeicher, keine Grafikkarte. Auf vier Prozessorkernen dauert ein Absatz etwa 5 Sekunden.
  Die Absätze warten in der Datenbank und werden nacheinander gelesen, jeder nur einmal. `SI_MODEL_THREADS` begrenzt die Kerne.
- **Mit NVIDIA-Grafikkarte:** `COMPOSE_FILE=docker-compose.yml:docker-compose.gpu.yml` in `.env` eintragen (nötig ist das
  NVIDIA Container Toolkit). Für andere Karten lässt sich mit `SI_MODEL_IMAGE` ein anderes Image von llama.cpp wählen.
- **Ausschalten:** `docker compose --profile model rm -sf model model-file`, dann das Skript erneut ausführen und
  `docker compose up -d`. Die festen Regeln gelten weiter.

Wie gut es ist und wie es ausgewählt wurde, steht in `claude/plan-modell.md`; `tests/model/run.sh` misst es nach.

### Sicherung

Drei Dinge sichern, und zwar **getrennt voneinander**:

1. **Datenbank:** `docker compose exec -T db pg_dump -U serverinventory -Fc serverinventory > serverinventory.dump`
   (zurückspielen mit `pg_restore`).
2. **`.env`**, vor allem `SI_SECRET_KEY`, zum Beispiel im Passwort-Manager. Ohne diesen Schlüssel sind die
   gespeicherten Geheimnisse verloren, und die App startet mit der alten Datenbank nicht.
3. **Schlüssel des Sammlers:** `docker compose cp collector:/keys/collector.key collector.key`, danach die Kopie an einen
   sicheren Ort verschieben. Er entsteht beim ersten Start und ändert sich nicht. Zurückspielen:
   `docker compose cp -a collector.key collector:/keys/collector.key`, die Datei muss dabei dem Benutzer 65532 gehören
   und darf nur für ihn lesbar sein (`chown 65532:65532`, `chmod 600`). Dann `docker compose restart collector`.

   Fehlt der Schlüssel, startet der Sammler nicht, solange Zugänge gespeichert sind. Ist er endgültig verloren, legt
   `docker compose run --rm collector collector-key` einen neuen an; alle Zugänge müssen dann neu eingegeben werden.

### Schlüssel wechseln

1. In `.env` den bisherigen Wert von `SI_SECRET_KEY` nach `SI_SECRET_KEY_OLD` kopieren und bei `SI_SECRET_KEY` einen
   neuen eintragen (`openssl rand -base64 32`).
2. `docker compose up -d`. Beim Start wird alles neu verschlüsselt; das Log meldet
   `secrets encrypted with the new key`.
3. `SI_SECRET_KEY_OLD` wieder leeren, den neuen Schlüssel sichern, nochmals `docker compose up -d`.

### Niemand kommt mehr hinein

Wenn Mail oder Single Sign-on ausfallen, gibt die Kommandozeile einen Anmelde-Link für ein vorhandenes Konto aus:

```bash
docker compose exec app /serverinventory login-link admin@example.com
```

Gibt es gar kein Administrator-Konto mehr: `docker compose exec app /serverinventory admin admin@example.com "Name"`.
Beides steht im Protokoll.

### Einstellungen (Umgebungsvariablen)

| Variable | Bedeutung |
|---|---|
| `SI_DATABASE_URL` | PostgreSQL-Verbindung |
| `SI_BASE_URL` | öffentliche Adresse, `https://…` (http nur für `localhost`) |
| `SI_SECRET_KEY` | Schlüssel für die Geheimnisse in der Datenbank, 32 Byte als base64 (Pflicht); oder `SI_SECRET_KEY_FILE` mit dem Pfad einer Datei |
| `SI_SECRET_KEY_OLD` | nur beim Wechsel: der bisherige Schlüssel; oder `SI_SECRET_KEY_OLD_FILE` |
| `SI_SMTP_URL` | `smtp://user:pass@host:587` (STARTTLS Pflicht) oder `smtps://…:465`; `file:///ordner` nur zum Entwickeln |
| `SI_MAIL_FROM` | Absender, z. B. `Serverinventar <inventar@example.com>` |
| `SI_MAIL_NAME` | optional: Name des Absenders (ersetzt den aus `SI_MAIL_FROM`) |
| `SI_ADMIN_EMAIL` | wird beim Start Administrator, solange es noch keinen gibt |
| `SI_TRUST_PROXY` | `true` hinter einem Reverse Proxy (Adresse für Begrenzungen aus `X-Forwarded-For`) |
| `SI_LISTEN` | Adresse des Servers, Standard `:8080` |
| `SI_OIDC_CLIENT_SECRET` | optional: gilt statt des Secrets aus der Verwaltung |
| `SI_LDAP_BIND_PASSWORD` | optional: gilt statt des Passworts aus der Verwaltung |
| `SI_ENDOFLIFE_URL`, `SI_WORDPRESS_URL` | optional: eigene Spiegel von `https://endoflife.date` (Supportzeiträume) und `https://api.wordpress.org` (Prüfsummen, Versionen der Plugins und Themes) |
| `SI_WORDPRESS_DOWNLOADS_URL` | optional: eigener Spiegel von `https://downloads.wordpress.org` (Prüfsummen der Plugins) |
| `SI_OSV_URL`, `SI_DOCKERHUB_URL` | optional: eigene Spiegel für die Listen bekannter Sicherheitslücken von OSV und für Docker Hub (z. B. ein Pull-Through-Cache) |
| `SI_COLLECTOR_KEY_FILE` | nur Sammler: Datei mit seinem Schlüssel (dazu braucht er nur noch `SI_DATABASE_URL`) |
| `SI_SOURCES_DIR` | nur Sammler: Verzeichnis mit den Ordnern für „Quellen“, Standard `/sources` |
| `SI_MODEL_SOCKET` | nur Sammler: Socket des Sprachmodells, leer: keines |
| `SI_APP_URL` | nur Sammler: Adresse der App, über die er die Außenstellen erreicht, Standard `http://app:8080` |
| `SI_HELPER_DIR` | Ordner mit den Helfer-Programmen zum Herunterladen, Standard `/helpers` (im Image vorhanden) |
| `SI_SOURCES` | nur in `.env` für Compose: dieser Ordner des Rechners wird zu `/sources`, Standard `./sources` |
| `SI_MODEL_THREADS`, `SI_MODEL_IMAGE` | nur in `.env` für Compose: Prozessorkerne und Image für das Sprachmodell |
| `SI_HOST`, `SI_PORT`, `SI_SMTP_ON_HOST`, `SI_DB_PASSWORD` | nur in `.env` für Compose (siehe `.env.example`) |

## Entwicklung und Tests

Voraussetzungen: Go, Node.js LTS und PostgreSQL, jeweils in der neuesten Version. Für die Tests des
Verzeichnis-Abgleichs zusätzlich OpenLDAP (`slapd`).

```bash
export SI_TEST_DATABASE_URL='postgres://si:si@localhost:5432/si?sslmode=disable'  # darf Datenbanken anlegen
npm ci && npx playwright install chromium
scripts/precheck.sh        # alle Prüfungen vor einem Pull Request
node tools/release.mjs     # nächste Version (patch); auch minor, major oder X.Y.Z
```

Die CI prüft jeden Pull Request: Formatierung, Go-Tests mit Race-Detector und echtem PostgreSQL, bekannte
Schwachstellen (govulncheck, npm audit), Sicherheitsanalyse (gosec), Mindestalter neuer npm-Versionen, Browser-Tests
ganzer Abläufe mit axe (auch dunkel, auf Englisch und mit 320 px Breite) und den Docker-Build. Renovate hält alles aktuell.

Auch die Tests selbst werden geprüft:

- `tools/traps` baut absichtlich Fehler an sicherheitskritischen Stellen ein und erwartet, dass die Tests scheitern.
  Jede neue sicherheitskritische Stelle bekommt eine Falle.
- `tests/ssh/run.sh` startet mit Docker echte SSH-Server (Debian, Ubuntu, Rocky, openSUSE, Alpine) und vergleicht, was
  der Sammler mit normalem Benutzer, sudo und root liest, mit den Angaben des Servers. `SI_TEST_PACE=200ms go test -v
  -run TestPace ./internal/server` misst die Antwortzeiten mit 10.000 Servern (die CI erlaubt 500 ms, weil ihre
  Maschinen langsamer sind).
- `tests/ssh/web.sh` richtet auf echten Servern nginx, Apache, Caddy, HAProxy, lighttpd, Traefik, Tomcat und WordPress ein, vergleicht die gefundenen Webseiten und
  verändert dann Dateien von WordPress und legt ein fremdes Programm ab, die auffallen müssen, samt der Spur im Protokoll. In der CI mit den echten Daten aus dem Internet.
- `tests/containers/run.sh docker` (oder `podman`) startet echte Container aller Art, auch ohne Shell, gestoppt und in einer
  Neustart-Schleife, und vergleicht, was gelesen wird.
- `tests/ssh/sudo.sh` fragt ein echtes sudo, ob die angezeigten Regeln genau die Befehle der Prüfmodule erlauben.
- `tests/helper/run.sh` richtet den Helfer auf echten Systemen mit systemd und OpenRC ein, `tests/helper/outpost.sh` eine
  Außenstelle vor einem abgeschotteten Netz, `tests/helper/freebsd.sh` beides auf FreeBSD. Windows und macOS prüft die CI.
- `tools/uicoverage` prüft, dass die Browser-Tests jede API-Route der Oberfläche erfolgreich benutzen.
- `web/texts_test.go` prüft, dass jeder benutzte Text auf Deutsch und Englisch da ist und keiner unbenutzt herumliegt.

## Aufbau

```
cmd/serverinventory/  Programm: serve, collect, collector-key, admin, login-link, version
cmd/helper/           Helfer und Außenstelle: das Programm auf den Servern
internal/db/          PostgreSQL und Migrationen
internal/secret/      Verschlüsselung der Geheimnisse in der Datenbank
internal/auth/        Anmeldung, Sitzungen, API-Schlüssel, Benutzer, Gruppen, Rollen, Protokoll
internal/directory/   Verzeichnis-Abgleich (LDAP)
internal/scim/        SCIM 2.0 für Identitätsanbieter
internal/manage/      Aufbewahrung, Mailvorlagen, eigene Daten
internal/inventory/   Server, Netze, Listen, Kommentare, Zuständige
internal/layout/      Gespeicherte Ansichten, eigene Einrichtung, Vorgaben, Berichte per Mail
internal/connect/     SSH-Zugänge, Verbindungseinstellungen, Host-Keys
internal/probe/       Prüfmodule mit Manifest (`modules/*.json`), Auswertung, Ablauf einer Prüfung; ohne Datenbank und SSH
internal/collect/     Sammler: Warteschlange, SSH, Netzsuche, Speichern
internal/hostlogin/   SSH-Anmeldung an einem Server und Ausführen der Prüfbefehle, für Sammler und Außenstelle
internal/helper/      Helfer und Außenstelle: Einrichten, Dienst, Melden, Weiterleiten
internal/remote/      Gegenstelle der Helfer und Außenstellen im Webteil
internal/tunnel/      Verbindung zwischen Sammler und Außenstelle über WebSocket
internal/plaintext/   Texte bereinigen: Zeilen mit Passwörtern und Schlüsseln fallen weg
internal/sources/     Quellen, feste Regeln, Vorschläge, Besuch von Webseiten
internal/versions/    Supportzeiträume, Prüfsummen und Versionen aus dem Internet
internal/vault/       Verschlüsselung der Zugänge für den Sammler oder eine Außenstelle
internal/plugin/      Manifeste: angemeldete Rechte (nicht angemeldete werden abgelehnt)
internal/mail, push/  Versand von Mails und Mitteilungen
internal/server/      REST-API /api/v1, Sicherheits-Header, CSRF-Schutz, Begrenzungen
web/public/           Oberfläche: ein Modul je Ansicht, ohne Framework und Build-Schritt
web/openapi.json      API-Beschreibung (ein Test prüft, dass sie zu den Routen passt)
tests/e2e/            Browser-Tests
```

Grundlage ist der Code von [tickytally](https://github.com/mtsonline/tickytally) 0.7.0.

## Lizenz

Apache License 2.0, siehe [LICENSE](LICENSE). Copyright 2026 mtsonline.
