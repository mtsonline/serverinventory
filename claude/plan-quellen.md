# Etappe 9: Quellen und Datenschutz

Aufgeteilt, damit jeder Teil für sich geprüft und genutzt werden kann:

| Teil | Version | Inhalt |
|---|---|---|
| 9a | 0.13.0 | Datenschutz-Angaben, Ansicht für DSGVO/DSB, Löschregel für Kontakte |
| 9b | 0.14.0 | Kommentarquellen (Ordner, Git), Besuch von Webseiten, feste Regeln, Vorschläge |
| 9c | 0.15.0 | kleines lokales Modell für Zusammenhänge, ohne Grafikkarte, GPU zuschaltbar |

## 9a: Datenschutz-Angaben

**Angaben** (bestätigt vom Projektinhaber), alle von Menschen eingetragen, an Webseite, Anwendung, Container, Server, Liste oder Netz:

- personenbezogene Daten: ja, nein, nicht bekannt
- Datenarten: feste Liste, besondere Kategorien (Art. 9 DSGVO) und Straftaten (Art. 10) gekennzeichnet, dazu Freitext
- Zweck
- Rechtsgrundlage: Art. 6 Abs. 1 lit. a bis f, mehrere möglich
- Löschfrist als Text
- Auftragsverarbeiter: keine, oder Name mit Leistung und Stand des Vertrags (Art. 28)
- Anmerkung, zuletzt geprüft am und von

**Was gilt:** je Angabe einzeln der genaueste Ort: Webseite oder Anwendung, ihr Container, Server, Liste, kleinstes Netz. Nur ausgefüllte Angaben
zählen, eine leere verdeckt nie die eines weiteren Orts. Sagen zwei Listen eines Servers Verschiedenes, gilt keine davon: Die Angabe steht als
Widerspruch da und zählt als fehlend. Bei jeder geltenden Angabe steht, woher sie kommt.

**Was fehlt:** immer Zuständige und „personenbezogen ja/nein". Bei „ja" auch Datenarten, Zweck, Rechtsgrundlage, Löschfrist und Auftragsverarbeiter,
und je Auftragsverarbeiter der Vertrag. Bei „nein" sonst nichts. „Nicht bekannt" zählt als fehlend, nie als „nein".

**Rechte:** `privacy.view` und `privacy.edit`, auch nur für ein Netz, eine Liste, einen Server. Die Ansicht braucht kein `inventory.view` und zeigt
dann nur, was etwas ist, wie es heißt, auf welchem Server und in welchen Listen und Netzen, wer zuständig ist und die Angaben; keine Adressen,
Versionen, Pfade, Warnungen. Namen von Zuständigen nur mit `inventory.contacts.read`, sonst „eingetragen". Die Vorlage für eine Rolle
„Datenschutz" legt die Verwaltung mit einem Knopf an; sie ist danach eine gewöhnliche Rolle.

**Rechnen:** Es gibt wenige Einträge und viele Server. Die App liest die Einträge und die sichtbaren Dinge und ordnet im Speicher zu
(`internal/privacy`); Filter, Zahlen, CSV und Kacheln nutzen dieselbe Rechnung und können sich nicht widersprechen.

**Kontakte:** Wer nirgends mehr als zuständig eingetragen ist, kann nach einer einstellbaren Zahl von Tagen gelöscht werden. Vorgabe: aus,
damit nichts ungefragt verschwindet. Das Protokoll nennt die Löschung.

## 9b: Quellen und Vorschläge

**Quellen** (`internal/sources`, Recht `sources.edit`), gelesen vom Sammler, alle 1 bis 720 Stunden:

- Git-Repository über https (öffentlich, Passwort oder Token) oder SSH (Schlüssel, den die App erzeugt, oder Passwort). Nur der letzte Stand, nur im
  Arbeitsspeicher, mit Grenzen für Paket, Inhalt und Dateien. Bei SSH muss ein Mensch den Schlüssel des Git-Servers bestätigen. Das Passwort ist an
  Adresse und Benutzer gebunden. Umleitungen auf andere Adressen werden abgelehnt.
- Ordner beim Sammler unter `SI_SOURCES_DIR`; Links nach außen werden nicht verfolgt.
- Ordner auf einem Server: gelesen mit der nächsten Prüfung über SSH oder Helfer (Modul `texts.json`), nie mit root-Rechten.

Je Datei 256 KB, je Quelle 5000 Dateien und 64 MB; nur bekannte Endungen. Zugeordnet wird eine Quelle überall, einem Server, einer Liste, einem
Netz oder einer Webseite. „Überall“ zählt nur, was der Text selbst nennt.

**Bereinigen** (`internal/plaintext`): Zeilen mit Passwörtern, Schlüsseln, Tokens und Adressen mit Zugangsdaten fallen ganz weg, auch was darunter als Wert
steht. Das geschieht beim Lesen (beim Helfer schon auf dem Server), also vor Speichern und Modell. Grenze: Ein Passwort mitten in einem gewöhnlichen
Satz ist nicht sicher erkennbar; das steht auch in der Anleitung.

**Regeln** (`rules.go`): Bezeichnung und Wert in einer Zeile, darunter, in Tabellen und in Konfigurationen, deutsch und englisch. Wozu etwas gehört,
sagen Zeile, Einrückung, Absatz, Überschrift, Datei, in dieser Reihenfolge. Nennt ein Absatz Verschiedenes, gibt es keinen Vorschlag.

**Vorschläge:** Gespeichert sind nur Aussage, Fundstelle und kurzer Ausschnitt. Offene ohne Fundstelle verschwinden, Verworfenes kommt nicht wieder.
Vorschläge mit Personen verschwinden auch entschieden, sobald sie nirgends mehr stehen. Was nicht lesbar war, behält seine Fundstellen. Übernehmen
läuft über dieselben Wege, Rechte und Prüfungen wie das Eintragen von Hand; steht dort schon etwas anderes, bleibt der Vorschlag offen, bis jemand
ausdrücklich ersetzt.

**Besuch von Webseiten** (`visit.go`): nur Webseiten ohne Zuständige oder auf Wunsch, nur nach erfolgreicher Prüfung des Servers. Verbunden wird immer
mit dem bekannten Server, nie mit dem, was DNS sagt; höchstens fünf Seiten, nur GET, keine fremden Adressen. Ohne gültiges Zertifikat steht das am
Vorschlag. Übernommen werden nur Zuständige. Schalter `visit` je Server, Liste, Netz oder überall. Webseiten in Containern werden nicht besucht:
Sie sind meist über einen Proxy erreichbar, der selbst als Webseite erscheint.

**Weitläufige Begriffe (0.18.0):** `labels.go` hat die Bezeichnungen, `phrases.go` Sätze ohne Doppelpunkt („betreut von", „erstellt am"), Daten und
einzelne Mail-Adressen. Neue Wörter dort eintragen und in `TestLabels` ergänzen.

- Weit gefasst sind nur die Bezeichnungen. Was dahinter steht, muss passen: ein Name, eine Stelle oder eine Adresse, ein Datum, ein Satz.
  Systeme, Wochentage und Verweise sind keine Namen (`noName`). „Früher", „nicht", „ehemalig" davor hebt die Angabe auf.
- Schwache Bezeichnungen (`weak`: Leitung, Vorstand, Abteilung, Mail-Adresse allein) zählen nur, wo nichts Besseres steht, und gar nicht,
  wenn es mehr als drei sind.
- Wer einen Text verfasst hat („Erstellt von", „Autor"), gilt nicht als zuständig.
- Erstellt und geändert: je Text und Ding nur das früheste und das letzte Datum, ohne Namen. Übernommen wird es als Kommentar.
- Zeilen, aus denen keine Regel etwas macht, bekommt weiterhin das Modell, auch wenn eine Bezeichnung darin steht.
- Tempo: `cues.go` prüft zuerst die Wortanfänge; ohne das wäre das Lesen mehr als sechsmal so langsam (`BenchmarkRead`).

**Webseiten (0.18.0):** Dazu kommt die Teamseite, weiterhin höchstens fünf Seiten. Ohne Bezeichnung zählt die Stelle, die sich in Titel, erster
Überschrift, neben dem © oder als `publisher` nennt, und eine einzelne Adresse wie office@ oder webmaster@. Stehen unter einer Überschrift
drei oder mehr Personen, nimmt keine Regel eine davon.

## 9c: Modell

Gebaut, siehe `plan-modell.md`.

## Fertig, wenn

- ein Kommentar aus einem Test-Repository der richtigen Webseite zugeordnet wird,
- kein Passwort aus Testdateien in Datenbank oder Modell landet,
- die Ansicht jede Webseite ohne Zuständige zeigt.
