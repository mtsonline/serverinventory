#!/bin/sh
# Starts containers of every kind and checks what the modules read about them:
#   tests/containers/run.sh [docker|podman]
# Needs that engine on this machine (Podman: as root).
set -eu
cd "$(dirname "$0")/../.."
engine=${1:-docker}
hub= # Docker Hub
[ "$engine" = docker ] || hub=docker.io/library/
all="si-plain si-loop si-sick si-risky si-stopped si-distroless si-built si-wordpress si-httpd si-proxy si-caddy si-haproxy si-traefik si-routed"
conf=$(mktemp -d)
clean() {
  for c in $all; do "$engine" rm -f "$c" >/dev/null 2>&1 || true; done
  "$engine" rmi -f si-own-image >/dev/null 2>&1 || true
}
clean
trap 'clean; rm -rf "$conf"' EXIT INT TERM
printf '# geheim\nserver {\n  listen 8080;\n  server_name shop.example.com;\n  location / {\n    proxy_pass http://127.0.0.1:9000;\n  }\n}\n' > "$conf/shop.conf"
mkdir "$conf/caddy" "$conf/haproxy"
printf 'admin.example.com {\n\tbasic_auth {\n\t\tgeheim $2a$14$Zkx19XLiW6VYouLHR5NmfOFU0z2GTNmpkT/5qqR7hx4IjWJPDhjvG\n\t}\n\treverse_proxy app:3000\n}\nimport sites/*\n' > "$conf/caddy/Caddyfile"
mkdir "$conf/caddy/sites" && printf 'files.example.com {\n\troot * /srv\n\tfile_server\n}\n' > "$conf/caddy/sites/files"
printf 'defaults\n  mode http\nfrontend web\n  bind :8080\n  stats auth admin:geheim\n  use_backend %%[req.hdr(host),lower,map(/usr/local/etc/haproxy/names.map,app)]\nbackend app\n  server a 127.0.0.1:1\nbackend blog\n  server b 127.0.0.1:2\n' > "$conf/haproxy/haproxy.cfg"
echo 'blog.example.com blog' > "$conf/haproxy/names.map"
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
  "$engine" run -d --name si-caddy -v "$conf/caddy:/etc/caddy:ro" "${hub}caddy:2"
  "$engine" run -d --name si-haproxy -v "$conf/haproxy:/usr/local/etc/haproxy:ro" "${hub}haproxy:lts"
  "$engine" run -d --name si-traefik "${hub}traefik:v3" --entryPoints.web.address=:80 --entrypoints.websecure.address=:443 --providers.redis.password=geheim
  "$engine" create --name si-routed --label 'traefik.http.routers.app.rule=Host(`app.example.com`) && PathPrefix(`/`)' --label traefik.http.routers.app.entrypoints=websecure --label traefik.http.routers.app.tls.certresolver=le \
    --label 'traefik.http.routers.key.rule=Host(`key.example.com`) && Header(`X-Key`, `geheim`)' --label traefik.http.middlewares.login.basicauth.users=admin:geheim --label traefik.http.services.app.loadbalancer.server.port=3000 "${hub}alpine:3" true
} > "$conf/log" 2>&1 || { cat "$conf/log"; exit 1; }
sleep 10
# Podman lets systemd run the health checks, which is not everywhere
[ "$engine" = docker ] || "$engine" healthcheck run si-sick >/dev/null 2>&1 || true
SI_REAL_CONTAINERS=$engine go test -count=1 -v -run '^TestRealContainers$' ./internal/probe/
