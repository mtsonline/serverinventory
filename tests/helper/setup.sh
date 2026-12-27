#!/bin/sh
# Richtet im Abbild ein, was ein gewöhnlicher Server hat: Dienstverwalter, sudo, einen Benutzer.
set -eu
if command -v apt-get > /dev/null; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q
  apt-get install -y -q --no-install-recommends systemd systemd-sysv dbus sudo iproute2 ca-certificates
elif command -v dnf > /dev/null; then
  dnf install -y -q systemd sudo iproute
elif command -v zypper > /dev/null; then
  zypper -q --non-interactive install --no-recommends systemd sudo iproute2 shadow
else
  apk add --no-cache openrc sudo iproute2 shadow
  # im Container fehlt manches, was OpenRC sonst erwartet
  sed -i 's/^#\?rc_sys=.*/rc_sys="docker"/' /etc/rc.conf
  echo 'rc_provide="net"' >> /etc/rc.conf
  sed -i '/^tty/d' /etc/inittab
fi
useradd -r -m monitor
