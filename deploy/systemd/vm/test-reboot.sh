#!/usr/bin/env bash
# Build the NoCloud seed on a disposable runner. QEMU and the fixture run
# without privileges in a separate namespace with no path to the Internet.
set -euo pipefail
[[ "${GITHUB_ACTIONS:-}" == true && "${PILOT_RUNNER:-}" == github-hosted ]]
umask 077
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
GOWORK=off CGO_ENABLED=0 go -C apps/agent build -o "$tmp/agent" ./cmd/certflow-agent
go build -o "$tmp/fixture" deploy/systemd/fixture.go
cd "$tmp"
image=ubuntu-24.04-minimal-cloudimg-amd64.img
curl -fsSL --retry 3 --max-time 150 -o guest.img \
  "https://cloud-images.ubuntu.com/minimal/releases/noble/release-20261211/$image"
echo '998917f30f02a11770923b651ee0b8526b54096b375981b4b3d1fbf232e59b60  guest.img' | sha256sum -c -
qemu-img resize -f qcow2 guest.img 4G
mkdir seed
install -m 0755 agent seed/certflow-agent
cp "$here/../certflow-agent.service" "$here/guest.sh" seed/
for boot in first second; do
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 2 \
    -subj "/CN=agent.example.test" -addext "subjectAltName=DNS:agent.example.test" \
    -keyout "seed/$boot.key" -out "seed/$boot.pem"
done
printf 'instance-id: cf-reboot-test\nlocal-hostname: cf-reboot-test\n' > seed/meta-data
cat > seed/network-config <<'NET'
version: 2
ethernets:
  pilot:
    match:
      macaddress: "52:54:00:cf:00:02"
    dhcp4: false
    dhcp6: false
    addresses: [192.0.2.2/30]
NET
cat > seed/user-data <<'CLOUD'
#cloud-config
users: []
write_files:
  - path: /var/lib/cloud/scripts/per-boot/cf-test
    permissions: '0700'
    content: |
      #!/bin/bash
      set -eu
      mkdir -p /run/cf-seed
      chmod 0700 /run/cf-seed
      mount -o ro /dev/sr0 /run/cf-seed
      exec bash /run/cf-seed/guest.sh
CLOUD

# No bridge, forwarding, shared host directories, host ports or SSH session.
# Use hardware acceleration where available, with a CPU emulation fallback.
accel=tcg
group=$(id -g)
if [[ -c /dev/kvm && -r /dev/kvm && -w /dev/kvm ]]; then
  accel=kvm
elif [[ -c /dev/kvm && $(stat -c %G /dev/kvm) == kvm ]]; then
  group=$(stat -c %g /dev/kvm)
  accel=kvm
fi
sudo unshare --net bash -euc '
  ip link set lo up
  ip tuntap add dev cf0 mode tap user "$1"
  ip addr add 192.0.2.1/30 dev cf0
  ip link set cf0 up
  exec setpriv --reuid="$1" --regid="$2" --clear-groups --no-new-privs bash "$3/run-vm.sh" "$4"
' bash "$(id -u)" "$group" "$here" "$accel"
