# Fortschritt am 31. Dezember 2026, Nachmittag

Version 0.28.1, ohne Migration: Der Abgleich mit LDAP hebt keine Sperre mehr auf, die Admins gesetzt haben, bevor er das Konto verknüpfte.
Vorher hielt er sie für seine eigene, wenn die Person beim Verknüpfen auch im Verzeichnis gesperrt war. Den anderen Weg zum selben Fehler
schloss 0.28.0. Gefunden beim Übertragen nach tickytally.

- Hat SCIM das Konto gesperrt, merkt sich LDAP seine Sperre wie bisher zusätzlich.
- Test `TestDirectoryKeepsAdminLock`, Falle `ldap.older-lock`.
