#!/bin/sh
# Starts containers of every kind and checks what the module "containers" reads about them.
# Needs Docker on this machine.
set -eu
cd "$(dirname "$0")/../.."
all="si-plain si-loop si-sick si-risky si-stopped si-distroless si-built"
clean() { docker rm -f $all >/dev/null 2>&1 || true; docker rmi -f si-own-image >/dev/null 2>&1 || true; }
clean
trap clean EXIT INT TERM
{
  docker run -d --name si-plain -e PW=geheim -p 127.0.0.1:18080:80 --label com.docker.compose.project=shop --label com.docker.compose.service=web nginx:1.29
  docker run -d --name si-loop --restart always alpine:3 sh -c 'exit 3'
  docker run -d --name si-sick --health-cmd 'echo geheim; false' --health-interval 1s --health-retries 1 alpine:3 sleep 900
  docker run -d --name si-risky --privileged --pid host --network host -v /var/run/docker.sock:/var/run/docker.sock alpine:3 sleep 900
  docker run -d --name si-stopped alpine:3 sh -c 'exit 7'
  docker create --name si-distroless gcr.io/distroless/static-debian12 /x geheim # never started, without a shell
  printf 'FROM alpine:3\nLABEL own=1\n' | docker build -t si-own-image -
  docker create --name si-built si-own-image true
} >/dev/null 2>&1
sleep 6
SI_REAL_CONTAINERS=1 go test -count=1 -v -run '^TestRealContainers$' ./internal/collect/
