# Fortschritt am 31. Dezember 2026, Vormittag

Martin wünscht SCIM zusätzlich zu den vorhandenen Wegen, Personen und Gruppen abzugleichen (LDAP, OpenID Connect, Proxy). Version 0.28.0,
Migration 0028. An den vorhandenen Wegen ändert sich nichts, außer den beiden Punkten unter „Nebenbei“.

- `internal/scim/`: SCIM 2.0 als Server unter `/scim/v2`; der Identitätsanbieter legt an, ändert und sperrt. Eigene Token, nur als Hash
  gespeichert; Sitzungen und API-Schlüssel gelten dort nicht. Beschrieben in `docs/api.md`.
- Verwaltung, „Identitätsanbieter (SCIM)“: ein- und ausschalten (Vorgabe aus), vorhandene Konten verknüpfen (Vorgabe an), Token.
- `internal/server/scim_test.go` stellt die Anfragen von Entra ID, Okta und nach dem Standard nach; ein echter Anbieter wurde nicht
  angebunden. Zehn Fallen `scim.*` in `tools/traps`.

## Annahmen von Claude (von Martin noch nicht bestätigt)
- Entfernt der Anbieter eine Person, wird das Konto gesperrt, nicht gelöscht. Entfernt er eine Gruppe, bleibt sie ohne Mitglieder.
- Gruppen der Verwaltung mit gleichem Namen werden nie übernommen (wie bei LDAP), vorhandene Konten schon (abschaltbar).
- Neue Konten bekommen wie bei LDAP keine Willkommensmail.
- Die letzte Person mit Verwaltungsrecht kann der Anbieter nicht sperren.

## Nebenbei
- Sperrt oder entsperrt ein Admin ein Konto von Hand, vergessen LDAP und SCIM ihre eigene Sperre. Vorher konnte der Abgleich mit LDAP ein
  Konto entsperren, das ein Admin nach einer früheren Sperre durch den Abgleich gesperrt hatte.
- Kennen LDAP und SCIM dieselbe Person, ist sie nur aktiv, wenn keiner von beiden sie gesperrt hat.
- Der Browser-Test zur Anleitung hing von der Geschwindigkeit ab (Neuladen, bevor die App die Version verglichen hatte) und wartet jetzt darauf.

## Nachtrag, Version 0.28.2
- Eine Person kann mehrere Einträge im LDAP-Verzeichnis haben (alter ersetzt durch neuen). Der Abgleich entscheidet jetzt einmal je
  Konto (`standing` in `internal/directory/sync.go`), nach dem Verknüpfen: Ein im Verzeichnis gesperrter Eintrag sperrt immer, ein
  fehlender nur, wenn kein anderer da ist. Vorher wurde so ein Konto abwechselnd gesperrt und freigegeben. Test
  `TestDirectoryReplacedEntry`, Fallen `ldap.replaced` und `ldap.off-wins`. In tickytally derselbe Fehler, dort 0.11.3.
- Die Grenze „höchstens so viel Prozent sperren“ wird erst nach dem Verknüpfen geprüft und zählt Konten, auch solche, die der Lauf gerade
  erst verknüpft. Ein abgelehnter Lauf ändert nichts. Test `TestDirectoryLimit`.
- Aus der Durchsicht von CodeRabbit (nur auf dessen Webseite zu lesen, nicht am PR):
  - Ein neuer Eintrag mit der Adresse oder dem Benutzernamen eines Kontos, das der Abgleich gesperrt hat, bekommt dieses Konto nicht mehr:
    Es könnte jemand anderes mit einer neu vergebenen Adresse sein. Der Lauf zählt ihn unter „nicht übernommen, Konto gesperrt“. Ist es
    dieselbe Person, entsperrt ein Admin das Konto, der nächste Lauf verknüpft es (ein noch vorhandener gesperrter alter Eintrag muss
    vorher aus dem Verzeichnis). Falle `ldap.handover`.
  - LDAP, SCIM und Admins warten aufeinander, wenn sie dasselbe Konto gleichzeitig sperren oder entsperren (`auth.LockAccount`), und die
    Prozentgrenze zählt den Stand danach. Test `TestSCIMAndDirectoryAtOnce`, Fallen `ldap.at-once` und `account.at-once`.
  - Offen: Für jemand anderen mit derselben Adresse legt der Abgleich kein Konto an, solange das alte sie hat; ein Admin kann die
    Adresse eines Kontos bisher nicht ändern. Und SCIM gibt einer neu angelegten Person mit der Adresse einer entfernten deren Konto zurück.

## Nachtrag, Version 0.28.3 (Martin am 2. Jänner 2027: „ja gerne“, übrige Funde von CodeRabbit beheben; in tickytally 0.11.7)
- `sw.js`: Eine neue Version wird ganz installiert oder gar nicht (fehlende Datei, Seite einer anderen Version). Bisher wurde eine
  unvollständige übernommen und die alte gelöscht, die App startete dann ohne Verbindung nicht.
- `settingsForm` in `ui.js` für die Einstellungen der Verwaltung: speichert nacheinander und fragt beim Verlassen mit ungespeicherten
  Änderungen (bisher gingen sie still verloren). `page()` meldet das Formular selbst dafür an. Für Formulare, die danach weiterführen
  (Vorgaben, eigene Anordnung), gibt es `saveOnce`: „Speichern“ und gleich „Speichern und verlassen“ legte eine Vorgabe doppelt an.
- `page()` ersetzt nie ein Formular mit ungespeicherten Änderungen (`typedMeanwhile`, `Left`): Wer noch tippt, während die nächste Seite
  lädt, wird gefragt; eine verspätete ältere Seite ändert nichts.
- Aussehen: Logo hochladen oder entfernen verwirft Getipptes nicht mehr. SCIM: nach Token-Änderungen wird nur deren Tabelle neu gezeichnet.
- Gespeichert bleibt gespeichert, auch wenn danach nur das Neuladen von Name, Aussehen oder Menü scheitert.
- API-Schlüssel mit Ablauf gibt es hier nicht; Einladungen, Konten und Zugänge verlangen ohnehin eine frische Anmeldung (`s.fresh`).
- Offen: Formulare ohne Verlassen-Frage (z. B. Profil) schützt das nicht.
