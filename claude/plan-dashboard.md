# Entwurf Etappe 7: Dashboard, Ansichten, Vorgaben, Berichte

Stand: 27.12.2026. Grundlage: `plan-serverinventar.md`, Abschnitt „Ansichten“. Zwei Pull Requests nacheinander:

- **7a, Auswertungen (Version 0.9.0):** Updates nach Paket, Änderungen, Ablaufkalender, Suche über alles, Verteilungen,
  Verlauf der Stufen; alle Listen mit Spaltenwahl, Gruppen, Kacheln, CSV und Druck.
- **7b, Dashboard (Version 0.10.0):** gespeicherte Ansichten, eigene Dashboards, Vorgaben für Person, Gruppe, Rolle, alle;
  Berichte per Mail.

## Regeln für alles

- Jede Zahl entsteht mit denselben Bedingungen wie die Liste, zu der sie führt (`where` von Hosts, Webseiten, Anwendungen,
  Container, Warnungen). Zahl und Liste stimmen darum immer überein, und niemand erfährt über eine Zahl mehr als über die Liste.
- Zu jedem Diagramm stehen dieselben Zahlen als Tabelle; Farben immer mit Zeichen und Text.
- „Unbekannt“ hat immer einen eigenen Balken.
- Vorgaben und gespeicherte Ansichten ordnen nur die Anzeige. Sie geben nie Rechte.

## 7a: Daten

- `host_updates`: ein fehlendes Update je Zeile (Server, Paket, Art, installiert, verfügbar, seit wann). Kommt aus dem Modul
  `updates` in derselben Transaktion; war die Liste nicht lesbar, bleibt der letzte Stand.
- `level_history`: je Server die Zeiträume je Stufe, geschrieben nur bei einem Wechsel. Tageszahlen entstehen daraus beim Abfragen,
  darum gelten auch für den Verlauf die Rechte der Person. Der Verlauf beginnt mit dem Tag der Installation dieser Version.

## 7a: Abfragen

| Route | Liefert |
| --- | --- |
| `/{hosts,sites,apps,containers,warnings}/counts?by=…` | Verteilung nach einer Eigenschaft, mit allen Filtern der Liste |
| `/warnings/history?days=…` | Server je Stufe und Tag |
| `/updates` | Pakete mit Zahl der Server; `/hosts?update=paket` zeigt, wo es fehlt |
| `/changes` | Änderungen aller sichtbaren Server, mit Filter |
| `/calendar` | Ablauf von Zertifikaten und Support nach Datum |
| `/search?q=…` | ein Feld über Server, Adressen, Domains, Anwendungen, Container, Pakete, Netze, Listen |
| `/{sites,apps,containers,warnings,updates,changes}/export.csv` | die gefilterte Liste |

- **Gruppen:** Die Liste zeigt je Gruppe eine aufklappbare Überschrift mit Zahl aus `…/counts`; der Inhalt lädt beim Aufklappen.
- **Mehrere zugleich:** Zuständige für mehrere Webseiten, Anwendungen und Container auf einmal eintragen oder wegnehmen.
- **Netze:** Bei der Verteilung nach Netz zählt ein Server in jedem Netz, in dem er liegt, genau wie beim Filter „Netz“.

## 7b: Ansichten und Dashboard

- **Ansicht (`views`):** Name, Art der Liste, Filter, Sortierung, Spalten, Darstellung, Gruppe. Gehört einer Person oder (von Admins)
  allen. Teilen: Die Person gibt sie frei, dann öffnet sie jeder mit Anmeldung über den Link. Gezeigt wird immer nur, was die
  öffnende Person sehen darf.
- **Dashboard (`dashboards`):** geordnete Kacheln: Zahl, Liste, Verteilung, Verlauf, Warnungen, Änderungen, Ablauf. Jede Kachel
  zeigt eine gespeicherte Ansicht oder eine mitgelieferte. Verschieben mit Knöpfen, Ziehen zusätzlich. Ohne eigenes gilt das mitgelieferte.
- **Vorgabe (`presets`):** für Person, Gruppe, Rolle oder alle; genau eine Zeile je Ziel, mit Rang für mehrere Gruppen oder Rollen.
  Inhalt: verfügbare Ansichten, Startansicht, Dashboard, Darstellung je Liste, änderbar oder fest. Die Auflösung ist eine reine
  Funktion (`resolve`) mit eigenen Tests: Person vor Gruppe vor Rolle vor allen; die verfügbaren Ansichten mehrerer Gruppen oder
  Rollen gelten zusammen.
- **Vorschau für Admins:** zeigt Menü, Start und Dashboard einer Person, ohne sich als sie anzumelden. Zahlen darin entstehen mit
  den Rechten der betrachteten Person **und** denen des Admins.
- **Bericht (`reports`):** eine Ansicht zu festen Zeiten per Mail. Rechte gelten zum Zeitpunkt des Versands; verliert die Person sie,
  steht nichts mehr darin. Höchstens 100 Zeilen im Text, dazu die Gesamtzahl und der Link.

## 7b: wie umgesetzt

- Statt einer eigenen Tabelle für Dashboards steht alles, was eine Person einrichtet, in `layouts`; Vorgaben haben dieselbe Form.
- Eine Kachel, ein Bericht oder eine Startansicht nennt ihre Ansicht nur. Wird die gelöscht, bleibt der Rest stehen und sagt es.
- Darstellung einer Liste: Adresse vor fester Vorgabe vor Gerät vor änderbarer Vorgabe vor Standard der App.
- Vorschau: Admins haben jedes Recht, darum ist, was die Person sieht, immer auch in den Rechten des Admins.

## Fertig, wenn

Alles nur mit Tastatur bedienbar ist, Vorgaben für Person, Gruppe und Rolle richtig greifen und niemand mehr sieht als erlaubt;
jede neue Abfrage bleibt bei 10.000 Test-Hosts unter 200 ms (`TestPace`).
