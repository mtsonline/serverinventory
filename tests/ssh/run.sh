#!/bin/sh
# Checks the collector against real OpenSSH servers of several distributions in Docker:
#   tests/ssh/run.sh                 all of them
#   tests/ssh/run.sh alpine:3        only this one
# Needs Docker on this machine and SI_TEST_DATABASE_URL (as for the other tests).
set -eu
cd "$(dirname "$0")/../.."
[ $# -gt 0 ] || set -- debian:13 debian:12 ubuntu:26.04 ubuntu:22.04 rockylinux/rockylinux:10 rockylinux/rockylinux:8 opensuse/tumbleweed opensuse/leap:15 alpine:3
tmp=$(mktemp -d)
names=""
trap 'for n in $names; do docker rm -f "$n" >/dev/null 2>&1 || true; done; rm -rf "$tmp"' EXIT INT TERM
pids=""
for base in "$@"; do
  name="si-ssh-$(printf '%s' "${base##*/}" | tr ':' '-')"
  docker build ${SI_SSH_BUILD_ARGS:-} --build-arg BASE="$base" -t "$name" tests/ssh > "$tmp/$name.log" 2>&1 &
  pids="$pids $!:$name"
done
failed=""
for p in $pids; do wait "${p%%:*}" || { cat "$tmp/${p#*:}.log"; failed="$failed ${p#*:}"; }; done
[ -z "$failed" ] || { echo "building failed:$failed"; exit 1; }
for p in $pids; do
  name=${p#*:}
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker run -d --name "$name" "$name" >/dev/null
  names="$names $name"
done
# every system installs all its updates: how long that takes depends on the mirrors
SI_REAL_SSH="$names" go test -count=1 -timeout 30m -v -run '^TestRealServers$' ./internal/server/
