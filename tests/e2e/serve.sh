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
go build -o /tmp/serverinventory-e2e ./cmd/serverinventory
# OpenID provider for the login test, on 127.0.0.1:8092 (another site than localhost)
go build -o /tmp/si-fakeidp ./tests/e2e/fakeidp
/tmp/si-fakeidp &
/tmp/serverinventory-e2e admin admin@example.com "Ada Admin"
exec /tmp/serverinventory-e2e serve
