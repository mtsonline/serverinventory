#!/bin/sh
# Übersetzt das Helfer-Programm für alle Systeme, die unterstützt werden:
#   scripts/build-helpers.sh ORDNER VERSION [SYSTEM/ARCHITEKTUR ...]
# Der Webteil bietet sie zum Herunterladen an (SI_HELPER_DIR, im Image /helpers).
set -eu
out=$1 version=$2
shift 2
[ $# -gt 0 ] || set -- linux/amd64 linux/arm64 linux/arm linux/386 linux/riscv64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64 freebsd/amd64 freebsd/arm64
cd "$(dirname "$0")/.."
mkdir -p "$out"
for t in "$@"; do
  os=${t%/*} arch=${t#*/} ext=
  [ "$os" != windows ] || ext=.exe
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$out/serverinventory-helper-$os-$arch$ext" ./cmd/helper
done
