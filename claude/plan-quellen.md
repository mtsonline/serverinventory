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

## 9b: Quellen (Entwurf)

- Quelle: Git-Repository (HTTPS oder SSH, mit eigenem Zugang) oder Ordner auf einem Server oder dem Sammler; Dateitypen, Ordner und Größe begrenzt.
- Zugeordnet zu Netz, Liste, Server oder überall. Gelesen vom Sammler, gespeichert wird nur die Fundstelle mit dem bereinigten Ausschnitt.
- Zugangsdaten werden vor dem Speichern und vor dem Modell entfernt; im Zweifel fällt die ganze Zeile weg.
- Webseitenbesuch: nur bekannte Webseiten, wenige Seiten, nur GET, keine Weiterleitung auf fremde Adressen, je Netz abschaltbar.
- Funde sind Vorschläge mit Fundstelle und Datum. Übernehmen oder verwerfen kann sie nur ein Mensch; Verworfenes kommt nicht wieder.

## 9c: Modell (Entwurf)

- Eigener Container ohne Netz und ohne Zugang zur Datenbank; ohne ihn laufen die festen Regeln weiter.
- Auswahl nach einer Messung mit deutschen und englischen Beispielen auf reiner CPU, Ergebnis kommt hierher.

## Fertig, wenn

- ein Kommentar aus einem Test-Repository der richtigen Webseite zugeordnet wird,
- kein Passwort aus Testdateien in Datenbank oder Modell landet,
- die Ansicht jede Webseite ohne Zuständige zeigt.
