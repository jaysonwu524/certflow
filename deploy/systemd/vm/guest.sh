#!/usr/bin/env bash
# Only run from the disposable guest's NoCloud seed. Never reboot the runner.
set -euo pipefail
[[ "$0" == /run/cf-seed/guest.sh && $(cat /sys/class/dmi/id/product_serial) == cf-agent-reboot-pilot ]]
[[ "$(systemd-detect-virt --vm)" =~ ^(kvm|qemu)$ ]]
cd /run/cf-seed
log() { echo "CF_VM $*" > /dev/ttyS0; }
trap 'log "failed at line $LINENO"; systemctl --no-block poweroff' ERR
current=$(cat /proc/sys/kernel/random/boot_id)
home=/home/cfpilot
state="$home/.local/state/certflow-agent"
unit=certflow-agent.service
origin=https://example.com:8443
if [[ -e /var/lib/cf-first-boot ]]; then
  boot=second
  test "$current" != "$(cat /var/lib/cf-first-boot)"
else
  boot=first
  echo '192.0.2.1 example.com' >> /etc/hosts
fi
log "$boot boot $current"
test -z "$(ip route show default)"
openssl s_server -accept 127.0.0.1:8443 -cert "$boot.pem" -key "$boot.key" -www -quiet >/dev/null 2>&1 &
site=$!
expected=$(openssl x509 -in "$boot.pem" -outform DER | sha256sum | cut -d' ' -f1)
if [[ "$boot" == second ]]; then
  test "$expected" != "$(cat /var/lib/cf-first-leaf)"
fi
if [[ "$boot" == first ]]; then
  useradd --create-home --user-group --shell /usr/sbin/nologin cfpilot
  units="$home/.config/systemd/user"
  runuser -u cfpilot -- install -d -m 0700 "$state" "$units/$unit.d" "$units/default.target.wants" "$home/.local/bin"
  install -m 0755 certflow-agent "$home/.local/bin/certflow-agent"
  install -m 0644 "$unit" "$units/"
  cat ca.pem first.pem second.pem > "$state/roots.pem"
  chmod 0644 "$state/roots.pem"
  printf '[Service]\nEnvironment=SSL_CERT_FILE=%s/roots.pem\n' "$state" > "$units/$unit.d/trust.conf"
  ln -s "../$unit" "$units/default.target.wants/$unit"
  runuser -u cfpilot -- "$home/.local/bin/certflow-agent" -state "$state/agent.json" \
    -ca "$state/roots.pem" -origin "$origin" -host agent.example.test -port 8443 enroll < code.secret
  loginctl enable-linger cfpilot
fi

# On the second boot, only observe. A fresh signed poll must contain the
# second site's leaf, even when the Agent starts before this test listener.
for _ in {1..90}; do
  kill -0 "$site"
  observed=$(curl -fsS --max-time 3 --cacert ca.pem "$origin/observed" || true)
  if [[ "$observed" == "$expected" ]]; then break; fi
  sleep 1
done
test "$observed" = "$expected"
test "$(stat -c '%a:%U' "$state/agent.json")" = 600:cfpilot
test "$(loginctl show-user cfpilot -p Linger --value)" = yes
log "$boot fingerprint verified"
if [[ "$boot" == first ]]; then
  echo "$current" > /var/lib/cf-first-boot
  echo "$expected" > /var/lib/cf-first-leaf
  sync
  systemctl --no-block reboot
else
  log "reboot verified"
  systemctl --no-block poweroff
fi
