#!/bin/sh
# Starts Serverinventar for the browser tests on a fresh database.
# SI_E2E_ADMIN_URL: PostgreSQL connection of a user that may create databases.
set -eu
ADMIN_URL="${SI_E2E_ADMIN_URL:-postgres://si:si@localhost:5432/si?sslmode=disable}"
DB_URL=$(printf '%s' "$ADMIN_URL" | sed 's#/[^/?]*?#/si_e2e?#')
psql -q "$ADMIN_URL" -c "DROP DATABASE IF EXISTS si_e2e WITH (FORCE)" -c "CREATE DATABASE si_e2e"
rm -rf "${SI_E2E_MAILDIR:-/tmp/si-e2e-mail}"
if [ -n "${SI_E2E_UI_REQUESTS:-}" ]; then rm -f "$SI_E2E_UI_REQUESTS"; fi
export SI_SECRET_KEY="${SI_SECRET_KEY:-$(head -c 32 /dev/urandom | base64)}"
export SI_DATABASE_URL="$DB_URL" SI_BASE_URL="http://localhost:8091" SI_LISTEN="localhost:8091" \
  SI_SMTP_URL="file://${SI_E2E_MAILDIR:-/tmp/si-e2e-mail}" SI_MAIL_FROM="Serverinventar <noreply@example.com>"
# what is fetched from the internet comes from fakessh, too
export SI_ENDOFLIFE_URL="http://127.0.0.1:8094" SI_WORDPRESS_URL="http://127.0.0.1:8094" SI_WORDPRESS_DOWNLOADS_URL="http://127.0.0.1:8094" SI_OSV_URL="http://127.0.0.1:8094" SI_DOCKERHUB_URL="http://127.0.0.1:8094"
go build -o /tmp/serverinventory-e2e ./cmd/serverinventory
scripts/build-helpers.sh /tmp/si-helpers e2e linux/amd64 windows/amd64
export SI_HELPER_DIR=/tmp/si-helpers
# texts about the servers of fakessh, for the sources
rm -rf /tmp/si-e2e-sources && mkdir -p /tmp/si-e2e-sources/doku /tmp/si-e2e-sources/notiz
cat > /tmp/si-e2e-sources/doku/web.md <<'EOF'
# Webseiten

## shop.example.com

- Ansprechpartner: Sina Shop (sina@example.com)
- Zweck: Bestellungen annehmen
- Rechtsgrundlage: Art. 6 Abs. 1 lit. b DSGVO
- Auftragsverarbeiter: Hoster Beispiel GmbH
- In Betrieb seit: März 2021

Admin-Passwort: Kakadu-4711-Sofa
EOF
printf '# shop.example.com\n\nNora Notiz hält das am Laufen.\n' > /tmp/si-e2e-sources/notiz/shop.md
export SI_SOURCES_DIR=/tmp/si-e2e-sources
# fakessh also plays the language model, once a test starts it
export SI_MODEL_SOCKET=/tmp/si-e2e-model.sock
rm -f "$SI_MODEL_SOCKET"
# OpenID provider for the login test, on 127.0.0.1:8092 (another site than localhost)
go build -o /tmp/si-fakeidp ./tests/e2e/fakeidp
/tmp/si-fakeidp &
go build -o /tmp/si-e2e-outpost ./tests/e2e/outpost
# servers for the collector, on 127.0.0.1:8093, 127.0.0.2:8093, 127.0.0.9:8093 and 127.0.0.10:8093
go build -o /tmp/si-fakessh ./tests/e2e/fakessh
/tmp/si-fakessh &
/tmp/serverinventory-e2e admin admin@example.com "Ada Admin"
KEY_DIR=$(mktemp -d)
SI_COLLECTOR_KEY_FILE="$KEY_DIR/key" SI_APP_URL=http://localhost:8091 /tmp/serverinventory-e2e collect &
exec /tmp/serverinventory-e2e serve
