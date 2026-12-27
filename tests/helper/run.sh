#!/bin/sh
# Richtet den Helfer auf echten Systemen mit systemd und OpenRC ein und prüft, was er meldet:
#   tests/helper/run.sh                 alle
#   tests/helper/run.sh ubuntu:26.04    nur dieses
# Braucht Docker auf diesem Rechner und SI_TEST_DATABASE_URL (wie die anderen Tests).
set -eu
cd "$(dirname "$0")/../.."
[ $# -gt 0 ] || set -- debian:13 ubuntu:26.04 rockylinux/rockylinux:10 opensuse/tumbleweed alpine:3
tmp=$(mktemp -d)
names=""
trap 'for n in $names; do docker rm -f "$n" >/dev/null 2>&1 || true; done; rm -rf "$tmp"' EXIT INT TERM
scripts/build-helpers.sh "$tmp/helpers" real "linux/$(go env GOARCH)"
pids=""
for base in "$@"; do
  name="si-helper-$(printf '%s' "${base##*/}" | tr ':' '-')"
  docker build ${SI_SSH_BUILD_ARGS:-} --build-arg BASE="$base" -t "$name" tests/helper > "$tmp/$name.log" 2>&1 &
  pids="$pids $!:$name"
done
failed=""
for p in $pids; do wait "${p%%:*}" || { cat "$tmp/${p#*:}.log"; failed="$failed ${p#*:}"; }; done
[ -z "$failed" ] || { echo "building failed:$failed"; exit 1; }
for p in $pids; do
  name=${p#*:}
  docker rm -f "$name" >/dev/null 2>&1 || true
  # no port is published: only the helper itself makes connections
  docker run -d --name "$name" --privileged --cgroupns=private --tmpfs /run --tmpfs /tmp:exec --add-host example.com:host-gateway "$name" >/dev/null
  names="$names $name"
done
SI_REAL_HELPER="$names" SI_HELPER_DIR="$tmp/helpers" go test -count=1 -v -run '^TestRealHelper$' ./internal/server/
