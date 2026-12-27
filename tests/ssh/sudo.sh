#!/bin/sh
# Asks the sudo of this machine whether the rules the app shows allow every command of the modules
# and nothing near it. Needs root (or sudo), and sudo from version 1.9.10.
set -eu
cd "$(dirname "$0")/../.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM
go test -c -o "$tmp/collect.test" ./internal/collect/
as=; [ "$(id -u)" = 0 ] || as="sudo -n"
$as env SI_REAL_SUDO=nobody "$tmp/collect.test" -test.count=1 -test.v -test.run '^TestRealSudo$'
