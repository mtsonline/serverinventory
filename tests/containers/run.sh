#!/bin/sh
# Starts containers of every kind and checks what the modules read about them:
#   tests/containers/run.sh [docker|podman]
# Needs that engine on this machine (Podman: as root).
set -eu
cd "$(dirname "$0")/../.."
engine=${1:-docker}
hub= # Docker Hub
[ "$engine" = docker ] || hub=docker.io/library/
all="si-plain si-loop si-sick si-risky si-stopped si-distroless si-built si-wordpress si-httpd si-proxy"
conf=$(mktemp -d)
clean() {
  for c in $all; do "$engine" rm -f "$c" >/dev/null 2>&1 || true; done
  "$engine" rmi -f si-own-image >/dev/null 2>&1 || true
}
clean
trap 'clean; rm -rf "$conf"' EXIT INT TERM
printf '# geheim\nserver {\n  listen 8080;\n  server_name shop.example.com;\n  location / {\n    proxy_pass http://127.0.0.1:9000;\n  }\n}\n' > "$conf/shop.conf"
chmod -R a+rX "$conf"
socket=/var/run/docker.sock
[ "$engine" = docker ] || { socket=/run/podman/podman.sock; mkdir -p /run/podman; [ -e $socket ] || touch $socket; }
{
  "$engine" run -d --name si-plain -e PW=geheim -p 127.0.0.1:18080:80 --label com.docker.compose.project=shop --label com.docker.compose.service=web "${hub}nginx:1.29"
  "$engine" run -d --name si-loop --restart always "${hub}alpine:3" sh -c 'sleep 0.2; exit 3'
  "$engine" run -d --name si-sick --health-cmd 'echo geheim; false' --health-interval 1s --health-retries 1 "${hub}alpine:3" sleep 900
  "$engine" run -d --name si-risky --privileged --pid host --network host -v $socket:$socket "${hub}alpine:3" sleep 900
  "$engine" run -d --name si-stopped "${hub}alpine:3" sh -c 'exit 7'
  "$engine" create --name si-distroless gcr.io/distroless/static-debian12 /x geheim # never started, without a shell
  mkdir "$conf/own" && printf 'FROM %salpine:3\nLABEL own=1\n' "$hub" > "$conf/own/Dockerfile" && "$engine" build -t si-own-image "$conf/own"
  "$engine" create --name si-built si-own-image true
  "$engine" run -d --name si-wordpress -e WORDPRESS_DB_PASSWORD=geheim "${hub}wordpress:6-apache"
  "$engine" create --name si-httpd "${hub}httpd:2.4"
  "$engine" run -d --name si-proxy -v "$conf/shop.conf:/etc/nginx/conf.d/default.conf:ro" "${hub}nginx:1.29"
} > "$conf/log" 2>&1 || { cat "$conf/log"; exit 1; }
sleep 10
# Podman lets systemd run the health checks, which is not everywhere
[ "$engine" = docker ] || "$engine" healthcheck run si-sick >/dev/null 2>&1 || true
SI_REAL_CONTAINERS=$engine go test -count=1 -v -run '^TestRealContainers$' ./internal/collect/
