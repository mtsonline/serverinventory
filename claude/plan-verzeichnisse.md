# Etappe 8: Überwachung von Verzeichnissen (Stand 2026-12-27)

Ziel laut Plan: Verzeichnisse, Ausnahmen, Vergleichsstand, Warnstufe je Verzeichnis. Fertig, wenn neue, geänderte und gelöschte
Dateien sowie geänderte Rechte erkannt werden. Freiwillig: ohne Eintrag wird nichts überwacht.

## Was eingestellt wird
- Ein Eintrag gilt für einen Server, eine Liste, ein Netz oder überall: Verzeichnis, Ausnahmen, Inhalt vergleichen (Prüfsumme),
  Warnstufe (nur anzeigen, Soft, Hard, Critical), Abstand in Stunden, Notiz, ein/aus.
- Alle Einträge rund um einen Server gelten zusammen. Dasselbe Verzeichnis mehrfach: der genaueste Ort zählt (Server, Liste,
  kleinstes Netz, größere Netze, überall). „Aus“ am Server nimmt ihn aus. Sagen zwei Listen Verschiedenes, gilt das Strengere.
- Pfade nur in strenger Form (`probe.Watch`). Ausnahme mit `/` am Anfang: Pfad im Verzeichnis; sonst Name überall darunter.
  `*` steht für beliebig viele Zeichen.

## Lesen
- Prüfmodul `files` (`internal/probe/modules/files.json`): `find` mit `stat` und `sha256sum`, unter Windows PowerShell. Befehle stehen
  fest im Manifest, nur Verzeichnis und Ausnahmen werden eingesetzt. Es verlässt nie Inhalt den Server, nur Name, Art, Rechte,
  Besitzer, Größe, Zeit und Prüfsumme.
- Mit niedriger Priorität (`nice`), nur im selben Dateisystem (`-xdev`), höchstens 5 Minuten und 50.000 Einträge je Verzeichnis.
  Dateien über 50 MB werden nach Größe und Zeit verglichen.
- Derselbe Weg für SSH und Helfer. Der Helfer bekommt die Verzeichnisse mit dem Auftrag und meldet jedes für sich.

## Vergleichen (`internal/folders`)
- `host_folders`: je Server und Verzeichnis, was gilt (von `sync_folders()` in der Datenbank aus `watches` abgeleitet), dazu der
  Vergleichsstand (`base`) und der letzte gelesene Stand (`now`), gepackt.
- Der erste gelesene Stand ist der Vergleichsstand, auch „gibt es nicht“: Entsteht das Verzeichnis später, fällt es auf. Danach zählt jeder Unterschied: neu, geändert, gelöscht, Rechte, Besitzer, Art.
  Nur ein neuer Zeitstempel bei gleicher Prüfsumme ist keine Änderung.
- Was nicht lesbar war, bleibt beim letzten Stand und gilt nie als gelöscht. Ein nicht lesbares Verzeichnis macht den Server „Unbekannt“.
- Änderungen bleiben offen, bis jemand sie übernimmt (einzeln oder alle) oder die Datei wieder wie vorher ist. Beides bleibt im Verlauf.
  Übernommen wird nur, was die Person gesehen hat: Hat sich inzwischen etwas geändert, lehnt der Server ab.
- Fällt ein Eintrag weg, bleiben Stand und Verlauf liegen und gelten weiter, wenn er wiederkommt.

## Warnung
- Regel `files`, Stufe vom Verzeichnis. Kommt nach dem Bestätigen etwas dazu, ist die Warnung wieder neu (Ereignis `more`).

## Grenzen (stehen auch in der Anleitung)
- Prüfung in Abständen, nicht in Echtzeit. Wer root auf dem Server hat, kann falsche Angaben liefern: ein Hinweis, kein Beweis.
- Ohne Prüfsumme fällt eine Änderung nicht auf, die Größe und Zeit erhält.
