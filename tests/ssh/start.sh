#!/bin/sh
set -eu
mkdir -p /run/sshd
rm -f /run/nologin
# the web servers of tests/ssh/web.sh
if command -v nginx >/dev/null; then nginx; fi
if command -v apache2ctl >/dev/null; then apache2ctl start; elif command -v httpd >/dev/null; then httpd; fi
for f in /opt/apache-tomcat-*/bin/startup.sh; do if [ -e "$f" ]; then "$f"; fi; done
exec "$(command -v sshd || echo /usr/sbin/sshd)" -D -e -o PasswordAuthentication=yes -o PermitRootLogin=prohibit-password
