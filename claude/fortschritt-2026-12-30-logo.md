# Fortschritt am 30. Dezember 2026, Logo

Martin wünscht ein Logo im Stil von Tickytally: ein kleiner Server im Towergehäuse, der wie auf der Suche Wellen in alle Richtungen aussendet.

- `web/public/icons/logo.svg` (Anmeldeseite, leere Übersicht) mit weißem Rand für hellen und dunklen Hintergrund.
- `web/public/icons/icon.svg` (Kopfzeile, Browser-Tab, App-Symbol) mit weniger Einzelheiten, damit es auch klein erkennbar bleibt.
- Neu: `icon-maskable-512.png` (Android schneidet Symbole rund zu) und `badge-96.png` (einfarbig für die Statusleiste von Android;
  vorher erschien dort nur ein volles Quadrat).
- Version 0.26.1. Martin am 30. Dezember: „lass es gerne mal so, können wir später sonst noch anpassen“.
- Alle PNG-Dateien entstehen aus den Vorlagen mit `node tools/icons.mjs`, danach `node tools/release.mjs`.
- Ein in der Verwaltung hochgeladenes eigenes Logo geht weiterhin vor.
