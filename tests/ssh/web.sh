#!/bin/sh
# Checks what is found about websites against real installations of nginx, Apache, Tomcat and WordPress in Docker:
#   tests/ssh/web.sh                 all of them
#   tests/ssh/web.sh alpine:3        only this one
# SI_WORDPRESS_URL: another source for the archive; SI_ONLINE=1: compare with the real wordpress.org and endoflife.date.
set -eu
cd "$(dirname "$0")/../.."
[ $# -gt 0 ] || set -- debian:13 rockylinux/rockylinux:10 opensuse/leap:15 alpine:3
tmp=$(mktemp -d)
names=""
trap 'for n in $names; do docker rm -f "$n" >/dev/null 2>&1 || true; done; rm -rf "$tmp"' EXIT INT TERM
version=6.8.3
curl -sSfL --retry 3 "${SI_WORDPRESS_URL:-https://wordpress.org/wordpress-$version.tar.gz}" -o "$tmp/wordpress.tar.gz"
tomcat=11.0.30
curl -sSfL --retry 3 "https://archive.apache.org/dist/tomcat/tomcat-11/v$tomcat/bin/apache-tomcat-$tomcat.tar.gz" -o "$tmp/tomcat.tar.gz"
cp tests/ssh/setup-web.sh tests/ssh/start.sh "$tmp/"
for base in "$@"; do
  name="si-web-$(printf '%s' "${base##*/}" | tr ':' '-')"
  { docker build ${SI_SSH_BUILD_ARGS:-} --build-arg BASE="$base" -t "$name-base" tests/ssh &&
    docker build ${SI_SSH_BUILD_ARGS:-} --build-arg BASE="$name-base" -f tests/ssh/Dockerfile.web -t "$name" "$tmp"; } > "$tmp.log" 2>&1 || { cat "$tmp.log"; exit 1; }
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker run -d --name "$name" "$name" >/dev/null
  names="$names $name"
done
SI_REAL_WEB="$names" go test -count=1 -v -run '^TestRealWebsites$' ./internal/server/
