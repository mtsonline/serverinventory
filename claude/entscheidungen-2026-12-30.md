# Entscheidungen vom 30. Dezember 2026

Vom Projektinhaber gewünscht:

- Server und Webseiten lassen sich als Testsystem markieren und stehen dann nicht in der Datenschutz-Ansicht.
- Die Ziele von Weiterleitungen und Proxys sollen gesondert abgefragt werden, aber nie außerhalb des eigenen Netzes. Dafür eine
  globale Einstellung mit Hosts, IPs und Netzen. Kommt mit Version 0.18.0.

So umgesetzt (Testsysteme, Version 0.17.0), Annahmen von Claude:

- Auch Anwendungen und Container sind markierbar. Es gilt, was am Eintrag selbst steht, sonst der Container, sonst der Server.
  So kann auf einem Testserver eine echte Webseite stehen und umgekehrt.
- Testsysteme fehlen in Datenschutz-Übersicht, Verarbeitungsverzeichnis, CSV und Vorschlägen. Ihre Zahl steht dabei, und
  man kann sie ansehen: Nichts verschwindet still. Webseiten von Testsystemen werden nicht von selbst besucht.
- Geprüft und gewarnt wird weiter. Ein ungepflegter Testserver ist auch ein Risiko.
- Die Markierung löscht keine Angaben. Sind personenbezogene Daten eingetragen, sagt die Seite das deutlich.
- Markieren darf, wer den Eintrag bearbeiten darf. Jede Änderung steht im Protokoll.
