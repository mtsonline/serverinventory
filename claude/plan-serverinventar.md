# Plan Serverinventar

Stand: 27.12.2026, vom Projektinhaber freigegeben (alle Etappen samt Empfehlungen).

Das Serverinventar wird eine eigene App auf dem Grundgerüst von tickytally. Login, Gruppen, Mail, Push und Prüfwerkzeuge sind dort fertig. Inventar, SSH-Zugriff, Warnstufen, Dashboard und Helfer-App müssen neu gebaut werden.

## Entscheidungen

Die Empfehlungen sind freigegeben.

| Nr. | Frage | Empfehlung | Warum |
| --- | --- | --- | --- |
| 1 | Bleibt mtsonline/serverinventory öffentlich? | Ja, wie tickytally. Angaben zu echten Hosts und Netzen kommen nie hinein. | Die Sicherheit darf nicht davon abhängen, dass der Code geheim ist. Privat geht auch, Branch-Schutz braucht dann aber mindestens GitHub Pro ([GitHub](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches)). |
| 2 | Code aus tickytally kopieren oder gemeinsame Bibliothek? | Kopieren, mit vermerktem Ausgangsstand `b009d0f` | tickytally bleibt unverändert. Nachteil: Sicherheitskorrekturen müssen in beide Projekte. |
| 3 | Welche Rechte hat die App auf den Hosts? | Das entscheiden die Admins je Zugang: eigener Benutzer, sudo oder root. Voreinstellung ist der eigene Benutzer mit sudo für feste Lesebefehle. | Vorgabe des Projektinhabers. Die App zeigt je Zugang, was mit diesen Rechten nicht lesbar ist, und schreibt nichts vor. |
| 4 | Was passiert mit neu gefundenen Hosts in einem Netz? | Erst anzeigen, dann einzeln oder gesammelt bestätigen | Ein fremdes Gerät im Netz soll weder Anmeldeversuche bekommen noch ungeprüft Daten liefern. |
| 5 | Login ohne Passwort wie in tickytally? | Ja: Passkey, Mail-Link und optional OIDC | Zusätzlich ein Notfall-Link über die Kommandozeile, falls der Mailserver ausfällt. |

Vorgaben des Projektinhabers vom 27.12.2026:

- **Systeme:** viele verschiedene, Hunderte bis Tausende Hosts.
- **Nutzer:** Auch andere sollen die App einsetzen können. Der Plan nimmt an, dass jede Organisation ihre eigene Installation betreibt.
- **Docker:** Container werden mit Inhalt und Status ausgewertet.
- **Netze:** Helfer-Instanzen lassen sich in Netzen verteilen und dort als Sprungpunkt nutzen.
- **Helfer-App:** Sie kontaktiert den Server, nie umgekehrt.
- **SSH:** Auch root-Keys sind erlaubt. Die App bietet Optionen, die Admins entscheiden.

## Was tickytally wirklich mitbringt

Geprüft ist der Quellcode von Version 0.7.0 (Commit `b009d0f`). Die Tests habe ich dafür nicht ausgeführt.

| Baustein | Stand in tickytally | Für das Serverinventar |
| --- | --- | --- |
| Login mit Mail-Link und Passkey | vorhanden | übernehmen; Passkey-Anmeldungen gelten dort standardmäßig bis zum Abmelden, hier kürzer |
| OIDC mit Gruppen und Abmeldung durch den Anbieter | vorhanden, abschaltbar | übernehmen |
| LDAP und Active Directory | vorhanden: Abgleich nach Zeitplan mit Vorschau | übernehmen |
| Rollen | vorhanden, global oder je Liste | umbauen: Rechte je Host, Hostliste oder Netz |
| Mail und Push | vorhanden, mit Warteschlange und Wiederholung | übernehmen |
| Meldungen in der Web-App | fehlt: Push wird nach dem Versand gelöscht | neu: Meldungsliste mit gelesen und erledigt |
| Warnstufen | fehlt | neu |
| SSH-Keys | fehlt vollständig | neu |
| Liste mit Hinzufügen und Reihenfolge | vorhanden als barrierefreier Baustein, etwa für Antworten | für die Key-Reihenfolge übernehmen |
| API-Schlüssel | vorhanden, aber mit allen Rechten der Person | für die Helfer-App ungeeignet, neues Host-Token |
| Verschlüsselte Geheimnisse | fehlt: OIDC- und LDAP-Geheimnis liegen im Klartext in der Datenbank, außer sie kommen aus der Umgebung | neu, für alle Geheimnisse |
| Protokoll | vorhanden mit Vorher und Nachher, Filter und CSV | übernehmen, Bezug auf Listen ersetzen |
| Oberfläche, Deutsch und Englisch, Dunkelmodus | vorhanden | Grundlage übernehmen, aber ein Modul je Ansicht statt einer Datei mit 3.538 Zeilen |
| Prüfungen | vorhanden: PostgreSQL-Tests, axe, gosec, govulncheck und 55 absichtliche Fehler | übernehmen und erweitern |

Die Listen selbst (Anmeldung, Umfragen, Termine) kommen nicht mit. Sie sind auch in Login, Kontolöschung und Protokoll verwoben und werden dort sauber herausgelöst.

## Architektur

Webteil, Sammler und Außenstellen sind getrennte Prozesse aus demselben Go-Programm. SSH-Keys entschlüsseln können nur Sammler und Außenstellen. Wer den Webteil übernimmt, kommt damit nicht an die gespeicherten Keys.

| Teil | Aufgabe | Verbindung |
| --- | --- | --- |
| Webteil mit API | Ansichten, Verwaltung; kann Keys nur verschlüsseln | Browser und Helfer kommen per HTTPS |
| PostgreSQL | Inventar, verschlüsselte Keys | nur intern |
| Sammler | entschlüsselt Keys und prüft Hosts | SSH zu den Hosts, nur Lesebefehle |
| Außenstelle | prüft Hosts in ihrem Netz | holt Aufträge per HTTPS ab, dort SSH |
| Helfer auf dem Host | meldet den eigenen Host, eigenes Token | HTTPS zum Webteil |

- **Verschlüsselung:** Der Webteil verschlüsselt neue Keys mit einem öffentlichen Schlüssel (HPKE, in Go [enthalten](https://pkg.go.dev/crypto/hpke)). Den Gegenschlüssel hat nur der Sammler, als Datei außerhalb der Datenbank.
- **Außenstellen:** Eine Helfer-Instanz im entfernten Netz sucht dort Hosts und prüft sie per SSH. Sie holt ihre Aufträge selbst per HTTPS ab, der Server muss sie nicht erreichen.
- **Keys für Außenstellen:** Jede hat ein eigenes Schlüsselpaar und bekommt nur die Zugänge, die ein Admin ihr freigibt. Alternativ bleiben Keys nur lokal auf der Außenstelle.
- **Eine Erfassung für alle Wege:** Dieselben Prüfmodule laufen über SSH, in der Außenstelle und in der Helfer-App.
- **Alles registriert:** Jedes Modul meldet in einem Manifest seine Befehle, Dateien, nötigen Rechte und Ergebnisfelder an. Nicht angemeldete Befehle werden abgelehnt. Die Oberfläche zeigt diese Liste an.
- **Große Netze:** Prüfungen laufen über eine Warteschlange, zeitlich verteilt und mit einstellbarer Gleichzeitigkeit. Weitere Sammler lassen sich dazustellen.
- **Verlauf:** Gespeichert werden der aktuelle Stand und jede Änderung mit Zeitpunkt.

## Zugang zu den Hosts

Ein Zugang besteht aus Benutzer, Port, Key und Rechteart. Globale Zugänge haben eine feste Reihenfolge.

- **Rechteart:** normaler Benutzer, sudo ohne Passwort, sudo mit gespeichertem Passwort, doas oder root.
- **Weg:** direkt, über einen SSH-Jump-Host, über eine Außenstelle oder über die Helfer-App.
- **Bei root:** Die App führt dieselben Lesebefehle aus wie sonst. Sie weist auf das höhere Risiko hin, sperrt aber nichts.

Zugang und Weg sind je Host, Hostliste oder Netz wählbar. Es gilt die erste vorhandene Einstellung:

1. Einstellung am Host
2. Einstellung der Hostliste
3. Einstellung des kleinsten passenden Netzes
4. Globale Einstellung

Widersprechen sich zwei gleichrangige Listen, fragt die App nach. Auf der Hostseite steht immer, welche Einstellung gilt und woher sie kommt.

**Reihenfolge der Keys:** Der zuletzt erfolgreiche Key kommt zuerst, dann höchstens drei weitere je Durchlauf. OpenSSH erlaubt standardmäßig 6 Versuche je Verbindung und kann Adressen nach Fehlversuchen [zeitweise sperren](https://man.openbsd.org/sshd_config). Danach wartet die App und meldet „Anmeldung nicht möglich“.

**Netze:** Die Suche prüft einstellbare TCP-Ports mit begrenztem Tempo. Ein Host, der auf keinem dieser Ports antwortet, wird nicht gefunden. IPv6-Hosts trägst du einzeln ein, weil diese Netze zum Absuchen zu groß sind.

**Helfer-App:** Ein kleines Go-Programm ohne weitere Abhängigkeiten. Es meldet sich selbst per HTTPS beim Server, der Host braucht keinen offenen Port. Beliebige Befehle nimmt es nicht an, nur Einstellungen für registrierte Module. Hat ein Host keinen Weg zum Server, kann er über eine Außenstelle melden. Go 1.27 [verlangt](https://go.dev/wiki/MinimumRequirements) mindestens Windows 10 oder Server 2016, macOS 13 oder Linux-Kernel 3.2. Ältere Systeme bleiben nur über SSH erreichbar.

## Was erfasst wird

| Bereich | Erfasst | Grenze |
| --- | --- | --- |
| Betriebssystem | Version, Kernel, Hardware, Speicherplatz, Laufzeit, Supportende | Supportende nur für bekannte Systeme |
| Updates des Systems | fehlende Pakete, Sicherheitsupdates getrennt, nötiger Neustart | Die Paketliste des Hosts kann veraltet sein; ihr Alter steht immer dabei |
| Dienste | Apache, nginx, Tomcat, Datenbanken, alle Programme mit offenen Ports, Dienstkonto | Ohne erhöhte Rechte unvollständig, dann steht „nicht lesbar“ |
| Selbst installierte Programme | Version und Abgleich mit [endoflife.date](https://endoflife.date/tomcat) | Unbekannte Programme zeigen „unbekannt“, nie „aktuell“ |
| Webseiten | Domains, Verzeichnis, Zertifikat, Art: WordPress, andere CMS, PHP, CGI, HTML, Weiterleitung | Eigenentwicklungen erscheinen nur als PHP oder CGI |
| WordPress | Version, Plugins, Themes, Kerndateien gegen offizielle Prüfsummen | Kauf-Plugins haben keine öffentlichen Prüfsummen |
| Verzeichnisse (optional) | neue, geänderte und gelöschte Dateien, Rechte, Besitzer | Prüfung in Abständen, nicht in Echtzeit |

Pakete der Distribution werden nie mit der neuesten Herstellerversion verglichen. Distributionen liefern Sicherheitskorrekturen oft unter alter Versionsnummer. Dort zählt nur die Paketverwaltung.

Versionsdaten lädt der Server als ganze Listen. Hostnamen und Adressen gehen nie nach außen. Die Abfrage von WordPress-Plugins verrät dem Anbieter nur Plugin-Namen und ist abschaltbar.

## Container

Docker und Podman werden wie eigene kleine Hosts unter ihrem Host geführt. Filter und Warnungen gelten für sie genauso.

- **Status:** läuft, gestoppt, Neustart-Schleife, Healthcheck, Laufzeit, Compose-Projekt.
- **Aufbau:** Image mit Version und Digest, Ports, eingebundene Verzeichnisse, Netzwerke, riskante Einstellungen wie privilegierter Modus.
- **Inhalt:** Betriebssystem, Pakete, Dienste und Webseiten im Container, mit denselben Prüfmodulen.
- **Updates:** Gibt es für dieselbe Image-Kennung einen neueren Stand? Zusätzlich gleicht die App Pakete mit den herunterladbaren Lückendaten von [OSV](https://google.github.io/osv.dev/data) ab.

Drei Grenzen gibt es:

- **Rechte:** Zugriff auf Docker bedeutet praktisch root-Rechte, das sagt auch [Docker selbst](https://docs.docker.com/engine/install/linux-postinstall/). Ohne solche Rechte steht dort „nicht lesbar“.
- **Gestoppte Container und Images ohne Shell:** Ihr Inhalt wird nur gelesen, wenn das Dateisystem ohne Start zugänglich ist. Die App startet nie einen Container.
- **Registry-Abfragen:** Sie verraten dem Anbieter die Image-Namen und sind deshalb abschaltbar. Private Registries brauchen eigene Zugangsdaten.

## Kommentare, Zuständige und Datenschutz

Jeder Host, jedes Netz, jede Liste und jede gefundene Angabe kann Kommentare und Zuständige bekommen. Sie bleiben, bis jemand sie bearbeitet oder löscht.

- **Kommentare:** mit Person und Zeitpunkt, frühere Fassungen im Verlauf. Eine neue Prüfung ändert sie nie. Verschwindet die Angabe selbst, etwa eine abgeschaltete Webseite, bleibt der Kommentar bei ihr auffindbar.
- **Zuständige:** Person oder Stelle mit Kontakt, je Host, Netz, Liste oder Webseite. Es gilt die genaueste Angabe.
- **Kommentarquellen:** Verzeichnisse mit Dateien und Git-Repositorys, zum Beispiel auf GitHub. Zuordnen lassen sie sich Netzen, Listen, Hosts, Webseiten und einzelnen Feldern.
- **Suche in den Quellen:** Feste Regeln finden Hostnamen, Domains und Adressen samt den Kommentaren daneben. Ein kleines lokales Modell ordnet Zusammenhänge zu, etwa einen Kommentar bei einer Webseite im Ansible-Eintrag eines Hosts.
- **Webseiten ohne Angaben:** Die App ruft Startseite, Impressum, Kontakt und Datenschutzerklärung ab. Daraus ermittelt sie Eigentümer, Zuständige und Kontakt, zuerst mit festen Regeln, dann mit dem Modell.
- **Fund ist nicht Tatsache:** Automatische Funde sind als Vorschlag mit Fundstelle und Datum gekennzeichnet. Sie stehen getrennt von Kommentaren und überschreiben nie etwas. Eine Person übernimmt oder verwirft sie.
- **Datenschutz-Ansicht:** was läuft wo, wer ist zuständig, welche Angaben fehlen. Mit Filter, Druckansicht und CSV, und als eigene Rolle ohne Zugriff auf technische Einzelheiten. Vorgeschlagene Zusatzfelder: Datenarten, Zweck, Rechtsgrundlage, Löschfrist, Auftragsverarbeiter.

Schutz dabei:

- **Modell nur lokal:** Es läuft in einem Container ohne Netz und ohne Zugriff auf Keys. Ohne Modell funktionieren die festen Regeln weiter. Geplant ist ein kleines Modell, das ohne Grafikkarte im Hintergrund arbeitet; eine GPU lässt sich optional einschalten. Welches Modell reicht, entscheidet ein Test mit deutschen und englischen Beispielen auf reiner CPU.
- **Zugangsdaten in Quellen:** Passwörter und Keys, etwa in Ansible-Dateien, werden vor dem Speichern und vor dem Modell entfernt. Ein Rest-Risiko bleibt bei ungewöhnlichen Schreibweisen, darum sind Dateitypen und Ordner je Quelle einschränkbar.
- **Fremde Inhalte:** Texte aus Quellen und Webseiten gelten als nicht vertrauenswürdig. Das Modell kann nur Vorschläge liefern und nichts auslösen.
- **Webseitenbesuch:** nur lesend, ohne Anmeldung, nur auf bereits erfassten Webseiten, mit begrenzter Seitenzahl und Größe. Er ist je Netz abschaltbar. Im Impressum steht oft die Agentur oder der Konzern, auch deshalb bleibt der Fund ein Vorschlag.
- **Personenbezogene Daten:** Mit Kontaktdaten fällt das Inventar selbst unter die DSGVO. Kontakte haben deshalb ein eigenes Leserecht und Löschregeln.

## Warnungen

Die Farben sind Grün, Gelb, Orange und Rot. Jede Stufe hat zusätzlich ein eigenes Symbol und Text, weil Farbe allein für WCAG nicht reicht und manche Menschen Rot und Grün nicht unterscheiden. Gelb bekommt dunkle Schrift und einen dunklen Rand, damit es auf hellem Grund lesbar bleibt.

| Stufe | Farbe | Vorschlag für den Start |
| --- | --- | --- |
| In Ordnung | Grün | vollständig geprüft, nichts gefunden, Daten aktuell |
| Soft | Gelb | normale Updates fehlen, Neustart nötig, Zertifikat läuft in 30 Tagen ab, Supportende in 90 Tagen |
| Hard | Orange | Sicherheitsupdates fehlen seit 7 Tagen, Zertifikat läuft in 7 Tagen ab, Support beendet, Host mehrmals nicht erreichbar |
| Critical | Rot | SSH-Host-Key geändert, Zertifikat abgelaufen, WordPress-Kerndatei verändert, Datenträger fast voll |
| Unbekannt | Grau | nicht erreichbar, nicht lesbar, nicht unterstützt oder Daten veraltet; zählt nie als in Ordnung |

Alle Schwellen sind global und je Host, Liste oder Netz änderbar. Warnungen lassen sich bestätigen oder mit Grund und Ablaufdatum stummschalten.

Jede Person wählt je Stufe: Web-App, Push, Mail sofort oder Mail als Tagesübersicht. Gemeldet wird beim Auftreten, bei höherer Stufe und bei Behebung, nicht bei jedem Durchlauf. Bleibt der Sammler stehen, meldet das der Webteil.

## Rollen

Rechte gibt es nur über Rollen, wie in tickytally. Eine Rolle gilt global oder für einzelne Hosts, Listen oder Netze. OIDC- und LDAP-Gruppen bekommen Rollen zugewiesen.

- **Ansehen**, getrennt nach Bereich: System, Updates, Dienste, Webseiten, Dateiänderungen
- **Bearbeiten:** Hosts, Zugangswahl, Schwellen, Warnungen bestätigen, Prüfung starten
- **Verwalten:** SSH-Keys, Helfer-Tokens, Benutzer, Rollen, Protokoll

Wer etwas nicht sehen darf, erfährt auch nicht, dass es existiert. Das gilt für Zähler, Filter, Exporte und Mails.

## Ansichten

Nach dem Login steht zuerst, was Aufmerksamkeit braucht. Jede Zahl, Kachel und jeder Diagrammteil führt per Klick zur passend gefilterten Liste.

| Ansicht | Zeigt | Darstellung |
| --- | --- | --- |
| Übersicht | Problemzahlen je Stufe, neue Warnungen, letzte Änderungen | Kacheln, Diagramme |
| Warnungen | offene, bestätigte und behobene Warnungen, zuständige Person | Liste, gruppiert nach Host oder Ursache |
| Server | System, Anwendungen, Updates, Stufe, Alter der Daten | Liste, Kacheln |
| Serverseite | alles zu einem Host mit Containern, Webseiten und Verlauf | Abschnitte |
| Webseiten | Domain, Art und Version, Server, Verzeichnis, Zertifikat | Liste, Kacheln |
| Anwendungen | jede Anwendung mit allen Versionen und wo sie läuft | Liste, Diagramm |
| Container | Status, Image, Host, Compose-Projekt | Liste, Kacheln |
| Updates | welches Update auf welchen Hosts fehlt | nach Paket oder nach Host |
| Netze und Listen | Hosts je Netz, neu gefundene, Außenstellen | Baum, Liste |
| Ablaufkalender | Zertifikate und Supportende nach Datum | Liste, Monatsansicht |
| Änderungen | was sich wann auf welchem Host geändert hat | Zeitverlauf |

- **Diagramme:** Verteilung der Stufen, Probleme je Netz, Verlauf über Wochen, Systeme und Versionen. Zu jedem gibt es dieselben Zahlen als Tabelle.
- **Suche:** ein Feld für Hosts, Adressen, Domains, Anwendungen und Pakete.
- **In jeder Liste:** Spalten wählen, sortieren, gruppieren, filtern, mehrere Einträge zugleich bearbeiten, Export als CSV, Druckansicht.
- **Gespeicherte Ansichten:** Filter, Spalten und Darstellung unter eigenem Namen speichern, als Link teilen oder als Kachel verwenden.
- **Berichte:** eine gespeicherte Ansicht regelmäßig per Mail, zum Beispiel jeden Montag.

### Wer legt fest, was angezeigt wird

Personen richten ihre Ansichten selbst ein, oder Admins geben sie für Personen, Gruppen und Rollen vor. Je Vorgabe wählt der Admin:

- **Verfügbar:** welche Ansichten im Menü erscheinen.
- **Startansicht und Darstellung:** welches Dashboard, welche Spalten, Kacheln oder Liste.
- **Änderbar oder fest:** ob die Person die Vorgabe anpassen darf. „Auf Vorgabe zurücksetzen“ gibt es immer.

Die genaueste Vorgabe gilt: Person vor Gruppe vor Rolle vor allgemein. Bei mehreren Gruppen oder Rollen sind alle deren Ansichten verfügbar, die Startansicht bestimmt eine vom Admin festgelegte Reihenfolge. Admins können vorab ansehen, was eine Person sieht.

Vorgaben ordnen nur die Anzeige. Sie geben nie mehr Rechte, und eine ausgeblendete Ansicht ersetzt keinen Entzug von Rechten.

## Bedienung

- **Einfach zuerst:** Ein Assistent führt vom ersten Zugang über das erste Netz bis zum ersten Ergebnis. Seltene Optionen sind eingeklappt.
- **Menü:** Jede Ansicht, die jemand sehen darf und die für die Person verfügbar ist, steht im Menü.
- **Dashboard:** Kacheln, Listen und Diagramme frei zusammenstellen. Verschieben geht mit Knöpfen, Ziehen ist nur zusätzlich möglich.
- **Filter:** Status, System, Anwendung samt Version, Webseitentyp, Container, Netz, Liste, Schlagwort, Alter der Daten.
- **Alter der Daten:** Jede Anzeige nennt den Zeitpunkt der letzten erfolgreichen Prüfung.
- **Barrierefreiheit:** WCAG 2.2 AA als Pflicht, AAA wo möglich. Jede Ansicht bekommt einen axe-Test sowie Tests für Tastatur, 320 px Breite und Dunkelmodus.
- **Tempo:** Ziel sind unter 200 ms Serverantwort für gefilterte Listen bei 10.000 Test-Hosts. Ein automatischer Test misst das.

## Bedenken und Schutz

Das größte Risiko ist der Server selbst: Er kennt alle Schwachstellen und hat Zugang zu allen Hosts.

| Risiko | Schutz |
| --- | --- |
| Gestohlener SSH-Key | Key auf dem Host auf die Adresse des Sammlers und einen festen Befehl [beschränken](https://man.openbsd.org/sshd). Die App erzeugt dafür fertige Zeilen und neue Keys, deren privater Teil nie angezeigt wird. |
| Falscher Host antwortet | Host-Key wird beim ersten Kontakt bestätigt. Ändert er sich, bricht die Verbindung ab und es gibt eine Critical-Warnung. |
| Übernommener Host schickt manipulierte Daten | Alle Hostdaten gelten als nicht vertrauenswürdig: Größenlimits, strenge Prüfung, nie als HTML ausgegeben. |
| Gestohlenes Helfer-Token | Gilt nur für einen Host, darf nur melden, ist widerrufbar. Einrichtung über einen kurz gültigen Einmalcode. |
| Übernommenes Benutzerkonto | Änderungen an Keys, Rollen und Tokens verlangen eine frische Anmeldung und stehen im Protokoll. |
| Verlust des Schlüssels des Sammlers | Ohne ihn sind gespeicherte SSH-Keys unlesbar. Er braucht eine eigene Sicherung, getrennt von der Datenbank. |
| Bekannte Lücken in Bibliotheken | Neueste Versionen und tägliche Prüfung. Die Go-SSH-Bibliothek bekam 2026 mehrere [Sicherheitskorrekturen](https://openwall.com/lists/oss-security/2026/09/02/5). |

Diese Grenzen bleiben:

- **Übernommene Hosts:** Hat ein Angreifer root auf einem Host, kann er falsche Daten liefern. Die Überwachung ist ein Hinweisgeber und kein Beweis.
- **OIDC-Gruppen:** Sie werden nur bei der Anmeldung aktualisiert. Entzogene Rechte wirken deshalb erst beim nächsten Login, außer der Anbieter meldet die Person ab. Darum kürzere Sitzungen.

- **root-Keys:** Wird der Sammler übernommen, hat der Angreifer root auf allen Hosts mit solchen Keys. Der feste Befehl auf dem Host begrenzt das auch bei root.
- **Außenstellen:** Wird eine übernommen, sind die ihr freigegebenen Keys verloren. Darum bekommt jede nur die Zugänge ihres Netzes und ist einzeln sperrbar.

## Etappen

Jede Etappe ist für sich benutzbar und wird erst nach grünem Precheck und grüner CI gemergt. Rollen gelten ab der ersten Etappe mit Hosts.

1. **Grundgerüst:** Übernahme aus tickytally ohne Listen, Login, OIDC, LDAP, Rollen, Protokoll, Verschlüsselung.
   - Fertig, wenn alle übernommenen Tests laufen und kein Geheimnis im Klartext in der Datenbank steht.
2. **Inventar über SSH:** Hosts, Listen, Netze, Zugänge mit Reihenfolge und Rechteart, Jump-Hosts, Suche im Netz, Systemdaten, Filter, Kommentare und Zuständige.
   - Fertig, wenn echte SSH-Server mit Debian, Ubuntu, Rocky, openSUSE und Alpine richtig erfasst werden, mit normalem Benutzer, sudo und root.
3. **Updates und Warnungen:** fehlende Updates, Regeln, Meldungsliste, Push und Mail.
   - Fertig, wenn ein absichtlich veralteter Test-Host genau eine Meldung auslöst und nach dem Update die Entwarnung.
4. **Anwendungen und Webseiten:** Apache, nginx, Tomcat, offene Ports, Webseitentypen, WordPress, Zertifikate.
   - Fertig, wenn echte Installationen im Test erkannt werden und eine veränderte WordPress-Datei auffällt. Webseiten und Anwendungen nehmen Kommentare und Zuständige auf.
5. **Container:** Docker und Podman mit Status, Aufbau, Inhalt und Updates.
   - Fertig, wenn echte Container mit und ohne Shell richtig erfasst werden und eine Neustart-Schleife warnt.
6. **Helfer-App und Außenstellen:** zuerst Linux und Windows, dann macOS und FreeBSD.
   - Fertig, wenn ein Host ohne offenen Port meldet, eine Außenstelle ein abgetrenntes Testnetz prüft und beide nach Widerruf abgewiesen werden.
7. **Dashboard:** Kacheln, Diagramme, gespeicherte Ansichten, Ablaufkalender, Berichte und Vorgaben durch Admins. Die Listen selbst entstehen schon in den Etappen 2 bis 5.
   - Fertig, wenn alles nur mit Tastatur bedienbar ist, Vorgaben für Person, Gruppe und Rolle richtig greifen und niemand mehr sieht als erlaubt.
8. **Verzeichnisüberwachung:** Verzeichnisse, Ausnahmen, Vergleichsstand, Warnstufe je Verzeichnis.
   - Fertig, wenn neue, geänderte und gelöschte Dateien sowie geänderte Rechte erkannt werden.
8b. **Webserver und Außenstellen** (ergänzt am 27.12.2026): die einzelnen Webseiten von Caddy, lighttpd, Traefik und HAProxy, so wie schon bei nginx, Apache, Tomcat und IIS. Je Außenstelle wählbar: nur weiterleiten (Keys bleiben zentral) oder mit eigenen, freigegebenen Zugängen selbst anmelden.
9. **Quellen und Datenschutz:** Kommentarquellen, Besuch von Webseiten ohne Angaben, lokales Modell, Datenschutz-Ansicht.
   - Fertig, wenn ein Kommentar aus einem Test-Repository der richtigen Webseite zugeordnet wird, kein Passwort aus den Testdateien in der Datenbank oder beim Modell landet und die Ansicht jede Webseite ohne Zuständige zeigt.

Weitere Systeme kommen als eigene Prüfmodule dazu. Ein nicht unterstütztes System erscheint als „nicht unterstützt“ und nie als in Ordnung.

## Weitere Vorschläge

Diese Punkte sind nicht eingeplant, bis du sie freigibst:

- **Sicherheitslücken auch für Hosts:** Der OSV-Abgleich aus der Container-Etappe gilt dann auch für Pakete auf den Hosts.
- **Wartungsfenster**, in denen geplante Neustarts keine Warnung auslösen.
- **Warnungen direkt an Zuständige** eines Hosts oder einer Webseite schicken.
- **Vergleich zweier Zeitpunkte:** Was hat sich an diesem Host seit letzter Woche geändert?

## Später: lokales LLM für verdächtige Änderungen

Machbar als zweite Stufe hinter festen Prüfungen. Das Modell bewertet und erklärt Auffälligkeiten, die Prüfungen vorher gefunden haben. Es durchsucht nicht selbst den ganzen Server.

1. **Feste Prüfungen finden:** Kerndatei weicht von der [offiziellen Prüfsumme](https://developer.wordpress.org/cli/commands/core/verify-checksums/) ab, PHP im Upload-Ordner, neuer Cronjob, neuer SSH-Key, neues Administratorkonto.
2. **Ausschnitt vorbereiten:** nur die auffälligen Stellen, ohne Passwörter und Zugangsdaten.
3. **Modell bewertet:** auf eigener Hardware in einem Container ohne Netz und ohne Zugriff auf Keys. Die Antwort hat ein festes Format: Einschätzung, Begründung, betroffene Stelle.
4. **Mensch entscheidet:** Das Ergebnis ist als Einschätzung der KI gekennzeichnet. Es löst keine Aktion aus und senkt nie eine Warnstufe.

Angreifer können in Dateien Anweisungen an das Modell verstecken, deshalb die strikte Trennung. Welches Modell taugt, entscheidet ein Test mit bekannten Schadcode-Beispielen und sauberen Seiten. Die Etappen 4 und 8 liefern dafür die Daten.
