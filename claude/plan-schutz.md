# Plan: Schutz und Warnungen

Vom Projektinhaber am 30. Dezember 2026 freigegeben, alle fünf Punkte in dieser Reihenfolge, je ein Pull Request.

| Punkt | Version | Stand |
| --- | --- | --- |
| 1. WordPress-Schutz mit Spurensuche | 0.21.0, Migration 0022 | gemergt (PR 22) |
| 2. Bekannte Sicherheitslücken in Paketen der Server und in WordPress-Plugins | 0.22.0, Migration 0023 | gemergt (PR 23) |
| 3. Neue Admin-Konten, SSH-Keys und Cronjobs melden | 0.23.0, Migration 0024 | gemergt (PR 24) |
| 4. Prüfen, ob Sicherungen laufen und wie alt die letzte ist | 0.24.0, Migration 0025 | gemergt (PR 25) |
| 5. Warnungen an die Zuständigen, dazu Wartungsfenster | 0.25.0, Migration 0026 | gemergt (PR 26) |
| 4b. Sicherungen als Option, Vorgabe aus | 0.26.0, Migration 0027 | fertig (PR 27) |

Nicht dabei: Bewertung verdächtiger Dateien durch das Sprachmodell (später).

## 1. WordPress-Schutz

- Verzeichnisse von WordPress werden von selbst überwacht (Vorgabe: an, nur anzeigen, alle 6 Stunden). Eigene Einträge gehen vor.
- Plugins werden mit den Prüfsummen von wordpress.org verglichen. Die Listen lädt der Webteil, nie der Sammler. Ein Update, dessen
  Dateien genau den offiziellen entsprechen, wird in automatisch überwachten Verzeichnissen von selbst übernommen und steht im Verlauf.
- Verdächtig: Programme in `uploads`, Muster von Schadcode, veränderte oder fremde Dateien in WordPress und in Plugins.
- Spuren: Aufrufe der Datei, Anfragen kurz davor, Anmeldungen über SSH und Übertragungen mit FTP. Was hinter dem `?` einer
  Anfrage steht, wird nie gelesen. Spuren sieht nur, wer `folders.traces` hat; Löschung nach 14 Tagen (1 bis 90).
- Als verschwunden gilt eine Datei nur, wenn alles gelesen und verglichen wurde. Sonst sagt es ein Mensch mit „Ist entfernt“.

Grenzen, die auch in der App stehen: gepackte Protokolle werden nicht durchsucht, auch keine, in denen mehr als 16 MB an Aufrufen stehen; für Themes und gekaufte
Plugins gibt es keine offiziellen Prüfsummen; was zur selben Zeit geändert wurde, ist nur 30 Tage zurück bekannt. Wer root ist, kann
Protokolle und Antworten fälschen.

## 2. Bekannte Sicherheitslücken

- Das Modul `packages` liest alle 6 Stunden, was installiert ist (dpkg, rpm, apk). Der Webteil lädt die ganzen Listen von OSV und
  vergleicht; nach außen geht kein Paketname. Von Ubuntu wird nur der Teil mit den Meldungen geladen, stückweise.
- Debian und Alpine nennen jede Lücke, Ubuntu, Rocky, AlmaLinux und openSUSE veröffentlichen Meldungen mit Korrekturen. Dort sind
  Lücken ohne Korrektur nicht bekannt.
- Red Hat und SUSE Linux Enterprise sind bewusst „nicht verglichen“: Welche Korrektur gilt, hängt vom Abonnement ab.
- Vom Kernel zählt nur der neueste installierte. Pakete anderer Hersteller zählen nicht, weil die Listen nichts über sie sagen.
- Die Regel `flaws` warnt nur bei Lücken, deren Korrektur der Server nicht anbietet (nach 7 Tagen Soft, 30 Tagen Hard): Angebotene
  Sicherheitsupdates meldet schon `security`. `wordpress_flaws` warnt sofort (Hard, nach 14 Tagen Critical).
- WordPress selbst steht kaum in den Listen; dort zählen Supportende und neueste Version.

## 3. Admin-Konten, SSH-Keys und Zeitpläne

- Modul `access`, nur Linux. Was beim ersten Lesen da ist, gilt als bekannt, ebenso, was beim ersten vollständigen Lesen (mit root)
  dazukommt. Alles Spätere bleibt offen, bis es jemand bestätigt: `admins` und `keys` warnen Hard, `jobs` Soft.
- Von selbst bekannt: Keys dieser App, und Zeitpläne in einer neuen Datei, die laut Paketverwaltung zu einem Paket gehört. Eine neue
  Zeile in einer schon bekannten Datei wird gemeldet.
- Schaltet ein Paket seinen eigenen Timer ein, zählt die Datei des Pakets, auf die der Link zeigt. Sobald am Timer oder an seinem Dienst
  etwas unter `/etc/systemd/system` geschrieben wurde, steht diese Datei dort, und sie gehört zu keinem Paket.
- Konten ohne Anmeldung (`nologin`), die sich das Home mit einem anderen teilen (operator und root bei Red Hat), zählen nicht als zweiter
  Zugang mit demselben Key.
- Wieder offen: was weg war und zurück ist, und ein Konto, das mehr Rechte bekommt. Verschwunden ist etwas nur, wenn alles gelesen wurde.
- Von Befehlen bleiben nur Programme, Pfade und Namen von Optionen; der Rest steht als „…“ da. Damit eine Änderung darin auffällt,
  gehen 12 Bit einer Prüfsumme in die Kennung ein: zu wenig, um den Inhalt zu erraten.
- Grenzen, die auch in der App stehen: keine Konten aus Verzeichnisdiensten, keine Jobs von `at`, keine Timer einzelner Personen, von
  systemd nur `/etc/systemd/system`. `AuthorizedKeysCommand` steht als Hinweis beim Server.

## 4. Sicherungen

- Menschen legen Orte fest (Pfad, Name mit `*`, höchstes Alter, Mindestgröße), für alles, ein Netz, eine Liste oder einen Server. Bei
  einem Server lässt sich sagen, dass dort ein anderer gesichert wird; Zustand und Warnung stehen dann bei diesem.
- Dienste von systemd mit Namen wie backup, restic oder borg kommen von selbst (Modul `backups`). Nach einem Neustart weiß systemd nichts
  mehr vom letzten Lauf; dann bleibt, was bekannt war. Ein verschwundener Dienst bleibt offen, bis es jemand bestätigt.
- Gelesen werden nur Name, Größe und Zeit. Dateien, deren Zeit mehr als einen Tag in der Zukunft liegt, zählen nicht.
- „Aktuell“ gilt nur, solange nachgesehen wird: Zwei Tage über das höchste Alter hinaus ohne Blick heißt „nicht prüfbar“.
- Regeln: `backup` (überfällig, sofort Soft, nach 2 Tagen Hard), `backup_failed` (Hard), `backup_unread` (nach 1 Tag Soft, 7 Tagen Hard),
  `backup_none` (Server ohne bekannte Sicherung; von sich aus aus, weil sonst am ersten Tag jeder Server warnt).
- Grenzen, die auch in der App stehen: Ob sich eine Sicherung zurückspielen lässt, sagt die App nie. Zeitpläne, die nach Sicherung
  aussehen, sind nur ein Hinweis.

- Seit 0.26.0 eine Option (Verwaltung, „Prüfung von Sicherungen“), Vorgabe aus: Dann gibt es dazu nichts im Menü, bei den Servern, in den Regeln und
  bei den Warnungen, und auf den Servern läuft kein Befehl dafür (auch nicht in den Regeln für sudo). Ausschalten löscht nichts. Nach dem
  Einschalten gilt nichts Altes als „aktuell“; fehlgeschlagene und verschwundene Dienste bleiben offen.

## 5. Warnungen an Zuständige und Wartungsfenster

- Kontakte ohne Konto bekommen Warnungen per Mail, wenn es jemand mit dem Recht `warnings.duty` je Kontakt einschaltet (ab einer Stufe,
  Deutsch oder Englisch) und die Adresse zustimmt. Jede Mail hat einen Link zum Abbestellen. Von den Links bleibt nur die Prüfsumme.
- Eine neue Adresse muss selbst zustimmen; ändern darf sie bei eingeschalteten Mails nur, wer das Recht hat. Nachgefragt wird höchstens
  einmal je Stunde.
- Wer mit derselben Adresse ein Konto hat und die Warnung dort sehen darf, bekommt sie nur so, wie im Profil eingestellt.
- Es zählt dieselbe Zuständigkeit wie überall: der genaueste Eintrag, dazu Webseiten, Anwendungen und Container. Entwarnung bekommt, wer
  die Warnung bekommen hat.
- Wartungsfenster halten Meldungen zurück, nicht Warnungen. Nach dem Ende wird je Warnung höchstens einmal gemeldet, mit der Stufe von dann;
  was kam und ging, gar nicht. Ein laufendes Fenster steht oben auf der Seite des Servers.
- Damit nichts dauerhaft still bleibt: täglich höchstens 20 Stunden, wöchentlich höchstens 6 Tage, sonst höchstens 14 Tage.
- Der Ausfall des Sammlers wird auch während einer Wartung gemeldet.
