#!/usr/bin/env bash
set -euo pipefail
[[ $EUID -ne 0 && -z $(ip route show default) ]]
./fixture -vm > events &
pid=$!
trap 'kill "$pid" 2>/dev/null || true; wait "$pid" || true' EXIT
for _ in {1..100}; do
  [[ -s port ]] && break
  sleep 0.1
done
[[ $(cat port) == 8443 ]]
cp code.secret ca.pem seed/
genisoimage -quiet -output seed.iso -volid cidata -joliet -R -uid 0 -gid 0 seed
echo "Booting private Ubuntu guest with $1"
# Only emit test milestones. Cloud-init can print unrelated machine data.
trap 'grep -aE "CF_VM |Failed to start|[Pp]anic|cloud-init.*WARNING" serial.log | tail -30 || true' ERR
timeout 420 qemu-system-x86_64 -accel "$1" -m 1536 -smp 2 \
  -smbios type=1,serial=cf-agent-reboot-pilot -display none -monitor none -serial file:serial.log -boot order=c \
  -drive file=guest.img,format=qcow2,if=virtio -cdrom seed.iso \
  -netdev tap,id=pilot,ifname=cf0,script=no,downscript=no \
  -device virtio-net-pci,netdev=pilot,mac=52:54:00:cf:00:02,romfile=
kill -0 "$pid"
[[ $(grep -cx register events) == 1 && $(grep -cx poll events) -ge 2 ]]
grep -aF 'CF_VM first fingerprint verified' serial.log
grep -aF 'CF_VM second fingerprint verified' serial.log
grep -aF 'CF_VM reboot verified' serial.log
echo "One registration and signed observations across two Ubuntu boots passed"
