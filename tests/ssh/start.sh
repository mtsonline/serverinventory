#!/bin/sh
set -eu
mkdir -p /run/sshd
rm -f /run/nologin
exec "$(command -v sshd || echo /usr/sbin/sshd)" -D -e -o PasswordAuthentication=yes -o PermitRootLogin=prohibit-password
