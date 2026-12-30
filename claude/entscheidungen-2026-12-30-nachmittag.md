# Entscheidungen vom 30. Dezember 2026, Nachmittag

Vom Projektinhaber entschieden: Alle fünf Punkte aus `plan-schutz.md` werden gebaut.

Annahmen von Claude zum ersten Punkt (Version 0.21.0):

- Die automatische Überwachung ist an, zeigt Änderungen aber nur an. Verdächtige Dateien warnen mit der Stufe Hard.
- Von `wp-config.php` bildet der Server bei überwachten Verzeichnissen eine Prüfsumme. Vorher hieß es „wird nie gelesen“. Ihr Inhalt
  verlässt den Server weiterhin nie und wird auch nicht durchsucht.
- IP-Adressen aus Protokollen sind personenbezogen: eigenes Recht, Löschfrist 14 Tage.
- Nur geänderte Inhalte offizieller Plugins werden von selbst übernommen, nie geänderte Rechte oder Besitzer.

Annahmen von Claude zum zweiten Punkt (Version 0.22.0): Schwellen und Umfang wie in `plan-schutz.md`, Abschnitt 2. Korrekturen, die
nur mit Ubuntu Pro zu haben sind, zählen als „ohne Korrektur“ und sind gekennzeichnet.

Annahmen von Claude zum fünften Punkt (Version 0.25.0):

- Mails an Zuständige ohne Konto sind von sich aus aus, brauchen ein eigenes Recht (Vorgabe: nur Admins) und die Zustimmung der Adresse.
- Während einer Wartung warten alle Meldungen, auch Critical; je Fenster lässt sich das für Critical abschalten.
- Wartungsfenster planen darf, wer dort Warnungen stummschalten darf.
