#!/bin/sh
# Installs OpenSSH, sudo and the accounts of the test: plain (no rights), sudoer (the rule the app
# shows), sudopw (sudo with a password, only in this throwaway container) and root.
set -eu
if command -v apt-get >/dev/null; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q
  apt-get install -qy --no-install-recommends openssh-server sudo iproute2
  apt-get -dqy dist-upgrade # the test installs the updates later, perhaps without a network
elif command -v apk >/dev/null; then
  apk update
  apk add openssh-server sudo doas
elif command -v dnf >/dev/null; then
  dnf install -qy openssh-server sudo iproute findutils
elif command -v zypper >/dev/null; then
  zypper -nq install openssh-server sudo iproute2
fi
mkdir -p /run/sshd /etc/sudoers.d /etc/ssh/sshd_config.d
ssh-keygen -A
for u in plain sudoer sudopw; do
  if command -v useradd >/dev/null; then useradd -m -s /bin/sh "$u"; else adduser -D -s /bin/sh "$u"; fi
done
printf 'plain:plain-pw\nsudoer:unused-pw\nsudopw:sudo-pw\nroot:unused-pw\n' | chpasswd
# the file of the serial number does not exist in every container: a stand-in proves that sudo works
# openSUSE asks for the password of root without !targetpw
printf '%s\n' 'Defaults:sudopw !targetpw' 'sudoer ALL=(root) NOPASSWD: /usr/bin/cat /sys/class/dmi/id/product_serial, /bin/cat /sys/class/dmi/id/product_serial, /usr/bin/dnf -C -q check-update, /usr/bin/dnf -C -q --security check-update, /usr/bin/ss -Hltunp, /bin/ss -Hltunp, /usr/sbin/ss -Hltunp, /sbin/ss -Hltunp, /bin/netstat -ltunp' 'sudopw ALL=(root) ALL' > /etc/sudoers.d/test
chmod 440 /etc/sudoers.d/test
visudo -cf /etc/sudoers.d/test
