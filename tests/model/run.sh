#!/bin/sh
# Prüft das echte Sprachmodell so, wie docker-compose.yml es startet: laden, ohne Netz laufen, Beispiele beantworten.
#   tests/model/run.sh        braucht Docker, 3 GB Platz und das Image serverinventory:ci
set -eu
cd "$(dirname "$0")/../.."
dir=$(mktemp -d)
export COMPOSE_PROJECT_NAME=si-model-test COMPOSE_PROFILES=model
export SI_HOST=inventar.example.com SI_DB_PASSWORD=test SI_SMTP_URL=smtp://a:b@mail.example.com:587 SI_MAIL_FROM=a@example.com SI_SECRET_KEY=test
cat > "$dir/ci.yml" <<'Y'
services:
  model-file: { image: "serverinventory:ci", pull_policy: never }
Y
compose() { docker compose -f docker-compose.yml -f "$dir/ci.yml" "$@"; }
end() {
  code=$?
  [ "$code" = 0 ] || compose logs --tail 40 || true
  compose down -v >/dev/null 2>&1 || true
  rm -rf "$dir"
  exit "$code"
}
trap end EXIT
trap 'exit 1' INT TERM

compose up -d model
id=$(compose ps -q model)
[ "$(docker inspect -f '{{.HostConfig.NetworkMode}} {{.Config.User}} {{.HostConfig.ReadonlyRootfs}}' "$id")" = "none 65532:65532 true" ] || { echo "Das Modell läuft nicht abgeschottet." >&2; exit 1; }

CGO_ENABLED=0 go build -o "$dir/modelbench" ./tools/modelbench
chmod 755 "$dir" "$dir/modelbench"
cp internal/model/testdata/control.json internal/model/testdata/pages_control.json "$dir/"
chmod 644 "$dir/control.json" "$dir/pages_control.json"
# wie der Sammler: anderer Container, derselbe Socket, kein Netz nötig
bench() {
  docker run --rm --network none --user 65532:65532 --cap-drop ALL --read-only -v si-model-test_model-socket:/run/model -v "$dir:/bench:ro" \
    --entrypoint /bench/modelbench serverinventory:ci -socket /run/model/model.sock -wait 3m -v "$@"
}
bench -examples /bench/control.json -precision 80 -recall 65
bench -examples /bench/pages_control.json -precision 85 -recall 75 # Seiten von Webseiten: wer steht dahinter?
