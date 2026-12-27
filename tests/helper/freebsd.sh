#!/bin/sh
# Prüft Helfer und Außenstelle auf einem echten FreeBSD in einer virtuellen Maschine:
#   tests/helper/freebsd.sh [Version]
# Nimmt das Abbild von freebsd.org. Braucht qemu-system-x86_64, xorriso, xz und für brauchbares Tempo /dev/kvm.
set -eu
cd "$(dirname "$0")/../.."
version=${1:-15.1}
tmp=$(mktemp -d)
vm=""
trap '[ -z "$vm" ] || kill "$vm" 2>/dev/null || true; rm -rf "$tmp"' EXIT INT TERM
from="https://download.freebsd.org/releases/VM-IMAGES/$version-RELEASE/amd64/Latest"
image="FreeBSD-$version-RELEASE-amd64-BASIC-CLOUDINIT-ufs.qcow2.xz"
(cd "$tmp" && curl -fsSL --retry 3 -O "$from/$image" && curl -fsSL --retry 3 -O "$from/CHECKSUM.SHA512" &&
  want=$(sed -n "s/^SHA512 ($image) = //p" CHECKSUM.SHA512) && echo "${want:?no checksum}  $image" | sha512sum -c && xz -dT0 "$image") &
image=${image%.xz}
export CGO_ENABLED=0 GOOS=freebsd GOARCH=amd64
scripts/build-helpers.sh "$tmp/helpers" real freebsd/amd64
go test -c -o "$tmp/helper.test" ./internal/helper
unset CGO_ENABLED GOOS GOARCH
wait $!

ssh-keygen -q -t ed25519 -N '' -f "$tmp/key"
mkdir "$tmp/seed"
echo 'instance-id: test' > "$tmp/seed/meta-data"
cat > "$tmp/seed/user-data" <<EOF
#!/bin/sh
mkdir -p /root/.ssh && chmod 700 /root/.ssh
echo '$(cat "$tmp/key.pub")' > /root/.ssh/authorized_keys
echo 'PermitRootLogin prohibit-password' >> /etc/ssh/sshd_config
sysrc sshd_enable=YES
service sshd restart || service sshd start
EOF
xorriso -as mkisofs -quiet -V cidata -J -r -o "$tmp/seed.iso" "$tmp/seed" 2>/dev/null
accel=tcg
[ ! -w /dev/kvm ] || accel=kvm
qemu-system-x86_64 -accel $accel -m 2048 -smp 2 -display none -serial file:"$tmp/console" -device virtio-rng-pci \
  -drive file="$tmp/$image",if=virtio,format=qcow2 -drive file="$tmp/seed.iso",media=cdrom,format=raw \
  -netdev user,id=n,hostfwd=tcp:127.0.0.1:2299-:22 -device virtio-net-pci,netdev=n &
vm=$!
at() { ssh -q -i "$tmp/key" -p 2299 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile="$tmp/known" -o ConnectTimeout=5 root@127.0.0.1 "$@"; }
tries=0
until at true; do
  tries=$((tries + 1))
  if [ $tries -ge 90 ] || ! kill -0 "$vm"; then
    tail -n 60 "$tmp/console"
    exit 1
  fi
  sleep 3
done
at uname -a
scp -q -i "$tmp/key" -P 2299 -o UserKnownHostsFile="$tmp/known" "$tmp/helper.test" "$tmp/helpers/serverinventory-helper-freebsd-amd64" root@127.0.0.1:/root/
at 'cd /root && SI_REAL_SYSTEM=1 SI_REAL_SERVICE=/root/serverinventory-helper-freebsd-amd64 ./helper.test -test.v -test.run "^TestReal"'
