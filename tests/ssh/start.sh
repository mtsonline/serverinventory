#!/bin/sh
set -eu
mkdir -p /run/sshd
rm -f /run/nologin
# the web servers of tests/ssh/web.sh
if command -v nginx >/dev/null; then nginx || echo "nginx does not start"; fi
if command -v apache2ctl >/dev/null; then apache2ctl start || echo "Apache does not start"; elif command -v httpd >/dev/null; then httpd || echo "Apache does not start"; fi
for f in /opt/apache-tomcat-*/bin/startup.sh; do if [ -e "$f" ]; then "$f"; fi; done
exec "$(command -v sshd || echo /usr/sbin/sshd)" -D -e -o PasswordAuthentication=yes -o PermitRootLogin=prohibit-password
