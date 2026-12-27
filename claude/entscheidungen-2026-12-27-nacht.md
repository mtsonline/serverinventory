# Entscheidungen vom 27.12.2026 (nachts)

Vom Projektinhaber freigegeben: alle acht Etappen aus `plan-serverinventar.md`. Es wird ohne
Rückfrage weitergebaut, auch wenn Antworten später kommen.

- Das Repository bleibt öffentlich. Nie echte Hosts, Netze oder Kundendaten hinein.
- Der Code startet als Kopie von tickytally, Stand `b009d0f` (0.7.0). tickytally wird nicht verändert.
- Neu gefundene Hosts werden erst bestätigt, dann erst wird dort eine Anmeldung versucht.
- Login ohne Passwort: Passkey, Mail-Link, optional OIDC. Notfall-Link über die Kommandozeile.
- Jede Organisation betreibt ihre eigene Installation.
- Root-Keys sind erlaubt. Das entscheiden die Admins; die App bietet Optionen und sperrt nichts.
- Helfer und Außenstellen kontaktieren den Server, nie umgekehrt.
- Warnstufen: Grün, Gelb (Soft), Orange (Hard), Rot (Critical), Grau (unbekannt); immer mit Symbol und Text.
- Ansichten richten Personen selbst ein, oder Admins geben sie je Person, Gruppe oder Rolle vor.
- Nachtrag des Projektinhabers: Kommentare an allem, Kommentarquellen (Verzeichnisse, Git-Repositorys),
  Webseiten ohne Angaben mit einem kleinen lokalen Modell erforschen, Ansicht für den Datenschutz.
  Kommentare und Zuständige kommen mit Etappe 2 und 4, der Rest als Etappe 9.
- Das Modell läuft lokal und muss ohne Grafikkarte gut laufen; eine GPU ist optional einschaltbar. Es muss Deutsch und Englisch verstehen. Seine Funde
  sind Vorschläge mit Fundstelle. Datenschutz-Ansicht mit Datenarten, Zweck, Rechtsgrundlage, Löschfrist und
  Auftragsverarbeiter (von Menschen eingetragen) und einer Liste „Zuständigkeit ungeklärt“.

## Beim Herauslösen der Listen (Etappe 1)

Diese Teile von tickytally kommen bewusst nicht mit, weil sie zum Inventar nicht passen:

- Listen, Umfragen, Termine, Checklisten und alles, was nur dafür da ist (Kalender-Abo, Prüf-Mails, Einladungen).
- Eingeschränkte Konten (Gäste) und das freie Registrieren. Konten entstehen durch Admins, OIDC,
  Proxy-Login oder den Verzeichnis-Abgleich.
- Private Gruppen und die Personensuche dafür. Gruppen legen Admins an oder sie kommen aus OIDC und LDAP.
