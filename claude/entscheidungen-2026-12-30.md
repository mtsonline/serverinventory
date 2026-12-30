# Entscheidungen vom 30. Dezember 2026

Vom Projektinhaber gewünscht:

- Server und Webseiten lassen sich als Testsystem markieren und stehen dann nicht in der Datenschutz-Ansicht.
- Die Ziele von Weiterleitungen und Proxys sollen gesondert abgefragt werden, aber nie außerhalb des eigenen Netzes. Dafür eine
  globale Einstellung mit Hosts, IPs und Netzen (Version 0.19.0).

So umgesetzt (Testsysteme, Version 0.17.0), Annahmen von Claude:

- Auch Anwendungen und Container sind markierbar. Es gilt, was am Eintrag selbst steht, sonst der Container, sonst der Server.
  So kann auf einem Testserver eine echte Webseite stehen und umgekehrt.
- Testsysteme fehlen in Datenschutz-Übersicht, Verarbeitungsverzeichnis, CSV und Vorschlägen. Ihre Zahl steht dabei, und
  man kann sie ansehen: Nichts verschwindet still. Webseiten von Testsystemen werden nicht von selbst besucht.
- Geprüft und gewarnt wird weiter. Ein ungepflegter Testserver ist auch ein Risiko.
- Die Markierung löscht keine Angaben. Sind personenbezogene Daten eingetragen, sagt die Seite das deutlich.
- Markieren darf, wer den Eintrag bearbeiten darf. Jede Änderung steht im Protokoll.

So umgesetzt (eigenes Netz und Ziele, Version 0.19.0), Annahmen von Claude:

- Leere Liste: Eingetragene Server werden geprüft wie bisher, Ziele von Weiterleitungen und Proxys aber nicht abgefragt. Eine
  Einstellung am Webserver allein ist kein Grund, sich irgendwohin zu verbinden.
- Steht etwas in der Liste, gilt sie für alles, was der Sammler auf Servern und in Netzen anspricht, auch für schon eingetragene Server.
  Die zeigen dann „Außerhalb des eigenen Netzes“ und geben keine Warnung. Vor dem Speichern steht da, welche das wären.
- Ein eingetragener Name gilt immer, egal zu welcher Adresse er führt.
- Die Liste ändern nur Admins, mit frischer Anmeldung und Eintrag im Protokoll.
- Vom Ziel wird nur die Startseite abgerufen, einmal am Tag, ohne Umleitungen zu folgen. Nie abgefragt werden der Sammler selbst,
  Nachbaradressen (169.254.0.0/16, fe80::/10) und Ports von Diensten ohne Webseiten.
- Ein unbekannter Server hinter einem Ziel kommt unter „Neu gefunden“; aufgenommen wird er erst von einem Menschen.
- Helfer melden sich selbst und bleiben unberührt. Git-Quellen und Versionslisten aus dem Internet ebenso.

Vom Projektinhaber entschieden (Version 0.20.0):

- Eine zusätzliche sudo-Regel für die Server hinter Lastverteilern kommt als freiwillige Option. Ihr Nachteil steht in der App dabei:
  Der Pfad ist in der Regel nicht festgelegt.
