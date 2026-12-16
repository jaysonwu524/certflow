#!/usr/bin/env bash
# Only for disposable GitHub-hosted Ubuntu VMs. Never restart a preexisting manager.
set -euo pipefail
[[ "${GITHUB_ACTIONS:-}" == true && "${PILOT_RUNNER:-}" == github-hosted ]]
umask 077
tmp=$(mktemp -d)
account="cfpilot$(openssl rand -hex 5)"
pilot_home="/home/$account"
unit=certflow-agent.service
state="$pilot_home/.local/state/certflow-agent"
units="$pilot_home/.config/systemd/user"
agent="$pilot_home/.local/bin/certflow-agent"

cleanup() {
  if [[ -n "${fixture:-}" ]]; then
    kill "$fixture" 2>/dev/null || true
    wait "$fixture" || true
  fi
  if [[ -n "${manager:-}" ]]; then
    sudo loginctl disable-linger "$account"
    sudo systemctl stop "$manager"
    sudo userdel --remove "$account"
  fi
  rm -f "$tmp"/{ca.pem,code.secret,port,events,fixture,agent,trust.conf}
  rmdir "$tmp"
}
trap cleanup EXIT

GOWORK=off go -C apps/agent build -o "$tmp/agent" ./cmd/certflow-agent
go build -o "$tmp/fixture" deploy/systemd/fixture.go
sudo useradd --create-home --user-group --shell /usr/sbin/nologin "$account"
uid=$(id -u "$account")
manager="user@$uid.service"
as_user() {
  sudo -H -u "$account" env -i --chdir="$pilot_home" HOME="$pilot_home" USER="$account" \
    PATH=/usr/bin:/bin XDG_RUNTIME_DIR="/run/user/$uid" "$@"
}
ctl() {
  as_user systemctl --user "$@"
}
wait_for() {
  for _ in {1..40}; do
    if "$@"; then return; fi
    sleep 0.5
  done
  echo "Timed out: $1" >&2
  return 1
}
polls() {
  kill -0 "$fixture"
  [[ $(grep -cx poll "$tmp/events") == "$1" ]]
}
active() {
  ctl is-active --quiet "$unit"
}
as_user install -d -m 0700 "$state" "$units" "$units/$unit.d" "$pilot_home/.local/bin"
sudo install -m 0755 "$tmp/agent" "$agent"
sudo install -m 0644 "deploy/systemd/$unit" "$units/$unit"
(cd "$tmp" && exec ./fixture > events) &
fixture=$!
wait_for test -s "$tmp/port"
port=$(cat "$tmp/port")
sudo install -m 0644 "$tmp/ca.pem" "$state/ca.pem"
# Test CA only. The distributed unit uses the normal system trust store.
echo "[Service]" > "$tmp/trust.conf"
echo "Environment=SSL_CERT_FILE=$state/ca.pem" >> "$tmp/trust.conf"
sudo install -m 0644 "$tmp/trust.conf" "$units/$unit.d/trust.conf"
rm "$tmp/trust.conf"
as_user "$agent" -state "$state/agent.json" -ca "$state/ca.pem" \
  -origin "https://127.0.0.1:$port" -host example.com -port "$port" enroll < "$tmp/code.secret"
rm "$tmp/code.secret"
[[ "$(sudo stat -c '%a:%u' "$state/agent.json")" == "600:$uid" ]]

echo "Enabling the unit before the first user manager startup"
as_user install -d -m 0700 "$units/default.target.wants"
as_user ln -s "../$unit" "$units/default.target.wants/$unit"
sudo loginctl enable-linger "$account"
wait_for sudo systemctl is-active --quiet "$manager"
wait_for polls 1
wait_for active
as_user systemd-analyze --user verify "$units/$unit"
ctl is-enabled --quiet "$unit"
first=$(ctl show -p MainPID --value "$unit")
[[ "$first" -gt 1 && "$(ps -o euid= -p "$first" | tr -d ' ')" == "$uid" ]]
echo "User manager started the enrolled Agent without an interactive login"

as_user /bin/kill -KILL "$first"
wait_for polls 2
wait_for active
second=$(ctl show -p MainPID --value "$unit")
[[ "$second" -gt 1 && "$first" != "$second" ]]
[[ "$(ctl show -p NRestarts --value "$unit")" == 1 ]]
echo "Automatic restart produced a signed TLS observation from the original device"

ctl stop "$unit"
sleep 7
[[ "$(ctl show -p ActiveState --value "$unit")" == inactive ]]
polls 2
ctl disable "$unit"
[[ "$(ctl is-enabled "$unit")" == disabled ]]
as_user test ! -L "$units/default.target.wants/$unit"
[[ "$(ctl show -p ActiveState --value "$unit")" == inactive ]]
polls 2
echo "Explicit stop prevented automatic recovery and disable removed the startup link"
