# Plan: Schutz und Warnungen

Vom Projektinhaber am 30. Dezember 2026 freigegeben, alle fünf Punkte in dieser Reihenfolge, je ein Pull Request.

| Punkt | Version | Stand |
| --- | --- | --- |
| 1. WordPress-Schutz mit Spurensuche | 0.21.0, Migration 0022 | gebaut, in Prüfung |
| 2. Bekannte Sicherheitslücken in Paketen der Server und in WordPress-Plugins | | offen |
| 3. Neue Admin-Konten, SSH-Keys und Cronjobs melden | | offen |
| 4. Prüfen, ob Sicherungen laufen und wie alt die letzte ist | | offen |
| 5. Warnungen an die Zuständigen, dazu Wartungsfenster | | offen |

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
