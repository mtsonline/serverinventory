#!/bin/sh
# Eine Außenstelle auf einem echten System, dahinter ein Server in einem Netz, das dieser Rechner nicht erreicht:
#   tests/helper/outpost.sh [Abbild der Außenstelle] [Abbild des Servers]
# Braucht Docker auf diesem Rechner und SI_TEST_DATABASE_URL (wie die anderen Tests).
set -eu
cd "$(dirname "$0")/../.."
base=${1:-debian:13} inner=${2:-debian:13}
tmp=$(mktemp -d)
clean() {
  docker rm -f si-outpost si-outpost-inside >/dev/null 2>&1 || true
  docker network rm si-outpost-lan >/dev/null 2>&1 || true
}
trap 'clean; rm -rf "$tmp"' EXIT INT TERM
clean
scripts/build-helpers.sh "$tmp/helpers" real "linux/$(go env GOARCH)" &
docker build -q ${SI_SSH_BUILD_ARGS:-} --build-arg BASE="$base" -t si-outpost tests/helper > "$tmp/a.log" 2>&1 & a=$!
docker build -q ${SI_SSH_BUILD_ARGS:-} --build-arg BASE="$inner" -t si-outpost-inside tests/ssh > "$tmp/b.log" 2>&1 & b=$!
wait $a || { cat "$tmp/a.log"; exit 1; }
wait $b || { cat "$tmp/b.log"; exit 1; }
wait
# internal: kein Weg hinaus; inhibit_ipv4: auch dieser Rechner hat dort keine Adresse
docker network create --internal --subnet 10.213.0.0/24 -o com.docker.network.bridge.inhibit_ipv4=true si-outpost-lan >/dev/null
docker run -d --name si-outpost-inside --network si-outpost-lan --ip 10.213.0.10 si-outpost-inside >/dev/null
docker run -d --name si-outpost --privileged --cgroupns=private --tmpfs /run --tmpfs /tmp:exec --add-host example.com:host-gateway si-outpost >/dev/null
docker network connect --ip 10.213.0.2 si-outpost-lan si-outpost
SI_REAL_OUTPOST=1 SI_HELPER_DIR="$tmp/helpers" go test -count=1 -v -run '^TestRealOutpostNetwork$' ./internal/server/
