# Fortschritt am 30. Dezember 2026, Nacht

Auftrag von Martin: den ganzen Code noch einmal durchgehen (zu kompliziert? zusammenfassbar?) und danach
Barrierefreiheit und Funktion von allem noch einmal sicherstellen, besonders als installierte Webapp.
Gebaut, noch nicht gemergt; kommt nach den Sicherungen als Option (0.26.0) und dem Logo.

## Zusammengefasst
- Server: Routen entstehen aus Bausteinen in `internal/server/routes.go`, die Zeilen für Berichte stehen in
  `rows.go`; Abfragen für Listen laufen über `db.List`, die Postausgänge (Mail, Mitteilungen) über `db.Drain`. Nummern im
  Pfad heißen überall `{id}`. An der Schnittstelle nach außen ändert sich nichts.
- Oberfläche: rund vierzig gleich gebaute Dialoge über `formDialog`, Karten mit eigenem Stand über `liveCard`,
  gekürzte Listen über `firstOf`. Wie man die Bausteine verwendet, steht in `arbeitsweise.md`.
- Entfernt wurde nur, was nirgends mehr verwendet war (Reste der Vorlage: `formBar`, `toDayInput`,
  `fromDayInput`, `editsPrivacy`).

## Beim Durchprobieren gefunden und behoben
- Dialoge: Enter speichert überall (nicht in Dialogen, die etwas löschen), ein Doppelklick speichert nicht zweimal.
- Start ohne Verbindung: eine Meldung mit „Erneut versuchen“ statt einer leeren Seite; geht von selbst weiter,
  sobald die Verbindung wieder da ist.
- Installierte Webapp: Abstand zu Kamera-Aussparung und Gestenleiste, nichts Fokussiertes hinter den festen
  Leisten, eine Zeile oben bei 320 px, Dialoge passen auch bei offener Bildschirmtastatur.
- Starke Kontraste (Windows): Flächen und Markierungen bleiben sichtbar; Fokusrahmen auch bei Datumsfeldern.
- Platzhalter in Texten werden in einem Durchgang ersetzt: ein Name wie `{n}` bringt nichts mehr durcheinander.

## Tests
- Neu: `tests/e2e/webapp.spec.js` (Webapp-Ansicht bei 320 px mit Tastatur und axe auf 16 Seiten, Dialoge, Start
  ohne Verbindung, starke Kontraste).
- Zwei Tests hingen von der Geschwindigkeit ab: `TestTargets` wartet jetzt, bis der unbekannte Server notiert ist;
  im SSH-Test geht `ssh1` nicht mehr über einen Server, der später im Papierkorb liegt.
