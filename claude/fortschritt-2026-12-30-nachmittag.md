# Fortschritt am 30. Dezember 2026, Nachmittag

- WordPress-Schutz (0.21.0) gebaut, siehe `plan-schutz.md`. Der Test mit echtem WordPress (`tests/ssh/web.sh`) findet eine
  eingeschleuste Datei samt der Spur ihres Aufrufs und meldet an einer unberührten Seite nichts.
- Bekannte Sicherheitslücken in Paketen der Server und in WordPress-Plugins (0.22.0) gebaut.
- Admin-Konten, SSH-Keys und Zeitpläne (0.23.0) gebaut; der Test an echten Servern findet einen gelegten Rückweg und sein Verschwinden.
- Sicherungen (0.24.0) gebaut: Orte mit höchstem Alter, Dienste von systemd, Warnungen beim gesicherten Server.
- Warnungen an Zuständige und Wartungsfenster (0.25.0) gebaut. Dabei gefunden: Wer nur für eine Webseite zuständig ist, erfuhr nichts von
  Sicherheitslücken in ihren Plugins; behoben.
