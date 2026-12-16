#!/usr/bin/env bash
# Exercise the published images on an internal network with a fresh, disposable volume.
set -euo pipefail
cd "$(dirname "$0")"
umask 077
pilot_dir=$(mktemp -d)
project=cfpilot-$(openssl rand -hex 8)
export POSTGRES_DB=pilot POSTGRES_USER=pilot
export CERTFLOW_ADMIN_EMAIL=admin@example.test CERTFLOW_1PANEL_WRITE_IDS=''
export POSTGRES_PASSWORD CERTFLOW_ENCRYPTION_KEY CERTFLOW_ADMIN_PASSWORD PILOT_PASSWORD
POSTGRES_PASSWORD=$(openssl rand -hex 16)
CERTFLOW_ENCRYPTION_KEY=$(openssl rand -base64 32)
CERTFLOW_ADMIN_PASSWORD=$(openssl rand -hex 20)
PILOT_PASSWORD=$(openssl rand -hex 20)
unset DATABASE_URL COMPOSE_PROFILES
export CERTFLOW_CONTROL_PLANE_IMAGE CERTFLOW_CONSOLE_IMAGE

stable() {
  CERTFLOW_CONTROL_PLANE_IMAGE=ghcr.io/jaysonwu524/certflow-control-plane@sha256:19f204811da27decedbffc70827aaae8a789ad8fbe2fc2305e22e2d8b227ab94
  CERTFLOW_CONSOLE_IMAGE=ghcr.io/jaysonwu524/certflow-console@sha256:1bb6b23b05e0d4b6728314126903a310bca060b65404283d0d83b7ac39fe9b18
}

previous_candidate() {
  CERTFLOW_CONTROL_PLANE_IMAGE=ghcr.io/jaysonwu524/certflow-control-plane@sha256:2650970740a85a0cfc554ee7097600f1b7e0f200206780a1687141bf55145fb0
  CERTFLOW_CONSOLE_IMAGE=ghcr.io/jaysonwu524/certflow-console@sha256:d95de614c253f3c1d3c3b1a27b3795ba20ef7d63aff8c28e4759d54994101a75
}

candidate() {
  CERTFLOW_CONTROL_PLANE_IMAGE=ghcr.io/jaysonwu524/certflow-control-plane@sha256:db7e4254ae679b2868a2e84770d4e92686d1699798caff67b99eb6545fcf4ec1
  CERTFLOW_CONSOLE_IMAGE=ghcr.io/jaysonwu524/certflow-console@sha256:d53004658b82f4e0b547a81d8beb28ef3188136b1ffadb92034c2b76d2d8cee1
}

compose() {
  docker compose --env-file /dev/null -p "$project" -f ../compose/docker-compose.prod.yml -f compose.yml "$@"
}

cleanup() {
  if [[ -n "${observer:-}" ]]; then
    docker rm -f "$observer" >/dev/null || true
  fi
  rm -f "$pilot_dir/watchdog" "$pilot_dir/agent" "$pilot_dir"/{site,console}.{key,pem}
  compose down --volumes --timeout 10
  rm -f "$pilot_dir/legacy.dump" "$pilot_dir/rc1.dump"
  rmdir "$pilot_dir"
}

db() {
  compose exec -T postgres psql -X -v ON_ERROR_STOP=1 -Atq -U pilot -d "$POSTGRES_DB" "$@"
}

restore_backup() {
  compose exec -T postgres createdb -U pilot "$1"
  compose exec -T postgres pg_restore -U pilot --exit-on-error --single-transaction -d "$1" < "$pilot_dir/$2.dump"
}

probe() {
  PILOT_INITIAL="$CERTFLOW_ADMIN_PASSWORD" compose exec -T -e PILOT_PASSWORD -e PILOT_INITIAL \
    console node --input-type=module - "$1" < probe.mjs
}

verify() {
  local result
  result=$(db -c "SELECT version,dirty,(SELECT count(*) FROM jobs),
    (SELECT count(*) FROM automation_runs),
    (SELECT count(*) FROM certificate_site_links WHERE auto_deploy),
    (SELECT count(*) FROM certificate_site_links WHERE NOT auto_deploy),
    (SELECT count(*) FROM automation_tasks WHERE NOT enabled AND name='paused')
    FROM schema_migrations")
  if [[ "$result" != "$1|f|0|0|2|1|1" ]]; then
    echo "Unexpected database state $result for migration $1" >&2
    return 1
  fi
  echo "Verified schema $1, policy counts, no unexpected runs or jobs"
}

await_watchdog() {
  local deadline=$((SECONDS + $2))
  while (( SECONDS < deadline )); do
    if docker logs "$observer" 2>&1 | grep -Fx "$1" >/dev/null; then
      echo "Watchdog milestone $1"
      return
    fi
    [[ "$(docker inspect --format '{{.State.Running}}' "$observer")" == true ]] || break
    sleep 2
  done
  docker logs "$observer"
  echo "Watchdog milestone missing: $1" >&2
  return 1
}

test_watchdog() {
  local arch
  arch=$(docker version --format '{{.Server.Arch}}')
  (cd ../../apps/control-plane && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOWORK=off \
    go build -o "$pilot_dir/watchdog" ./cmd/watchdog)
  observer=$(docker run -d --network "${project}_default" \
    --mount "type=bind,src=$pilot_dir/watchdog,dst=/pilot-watchdog,readonly" \
    --mount "type=bind,src=$PWD/watchdog.mjs,dst=/pilot.mjs,readonly" \
    --entrypoint node "$CERTFLOW_CONSOLE_IMAGE" /pilot.mjs)
  await_watchdog STOP_CONTROL 45
  compose stop control-plane
  await_watchdog START_CONTROL 320
  compose start control-plane
  await_watchdog WATCHDOG_PASS 140
  docker logs "$observer"
  [[ "$(docker wait "$observer")" == 0 ]]
  docker rm "$observer" >/dev/null
  observer=''
  [[ "$(db -c 'SELECT count(*) FROM monitor_incidents')" == 0 ]]
  echo "Isolated outage, webhook retry, deduplication and recovery passed"
}

test_agent() {
  local arch name san fingerprint
  arch=$(docker version --format '{{.Server.Arch}}')
  (cd ../../apps/agent && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOWORK=off \
    go build -o "$pilot_dir/agent" ./cmd/certflow-agent)
  chmod 755 "$pilot_dir/agent"
  for name in site console; do
    san=DNS:agent.example.test
    if [[ "$name" == console ]]; then san=IP:127.0.0.1; fi
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 60 \
      -subj "/CN=pilot-$name" -addext "subjectAltName=$san" \
      -keyout "$pilot_dir/$name.key" -out "$pilot_dir/$name.pem"
  done
  fingerprint=$(openssl x509 -in "$pilot_dir/site.pem" -outform DER | openssl dgst -sha256 -r | cut -d' ' -f1)
  [[ "$fingerprint" =~ ^[0-9a-f]{64}$ ]]
  db -v fingerprint="$fingerprint" < agent.sql
  observer="${project}-agent"
  docker run --name "$observer" --init --network "${project}_default" -e PILOT_PASSWORD \
    --mount "type=bind,src=$pilot_dir/agent,dst=/pilot-agent,readonly" \
    --mount "type=bind,src=$pilot_dir/site.pem,dst=/site.pem,readonly" \
    --mount "type=bind,src=$pilot_dir/site.key,dst=/site.key,readonly" \
    --mount "type=bind,src=$pilot_dir/console.pem,dst=/console.pem,readonly" \
    --mount "type=bind,src=$pilot_dir/console.key,dst=/console.key,readonly" \
    --mount "type=bind,src=$PWD/agent.mjs,dst=/pilot.mjs,readonly" \
    --entrypoint node "$CERTFLOW_CONSOLE_IMAGE" /pilot.mjs
  docker rm "$observer" >/dev/null
  observer=''
  [[ "$(db -c "SELECT string_agg(state, ',' ORDER BY created_at) FROM agent_checks")" == verified,verified,cancelled ]]
}

observer=''
stable
trap cleanup EXIT
compose config --format json | jq -e '.networks.default.internal == true and
  ([.services[].ports[]?] | length == 0) and
  (.volumes["certflow-postgres"].name == (.name + "_certflow-postgres"))' >/dev/null
compose up -d --wait --wait-timeout 100
probe bootstrap
db < seed.sql
probe baseline
compose stop console control-plane
verify 27
compose exec -T postgres pg_dump -Fc -U pilot -d pilot > "$pilot_dir/legacy.dump"

# Upgrade a copy through rc.1 first. Keep the original 027 database for
# the direct route and leave the PostgreSQL container running throughout.
restore_backup via_rc1 legacy
export POSTGRES_DB=via_rc1
verify 27
previous_candidate
compose up -d --no-deps control-plane console
probe previous
compose stop console control-plane
verify 45
compose exec -T postgres pg_dump -Fc -U pilot -d via_rc1 > "$pilot_dir/rc1.dump"
candidate
compose up -d --no-deps control-plane console
probe migrated
verify 46
compose stop console control-plane

restore_backup restored_rc1 rc1
export POSTGRES_DB=restored_rc1
previous_candidate
verify 45
compose up -d --no-deps control-plane console
probe restored_rc1
compose stop console control-plane
verify 45

export POSTGRES_DB=pilot
candidate
verify 27
compose up -d --force-recreate --no-deps control-plane console
probe candidate
verify 46
if [[ "${PILOT_WATCHDOG:-0}" == 1 ]]; then
  test_watchdog
else
  compose restart control-plane
fi
probe candidate
if [[ "${PILOT_AGENT:-0}" == 1 ]]; then
  test_agent
fi
compose stop console control-plane
verify 46

# Roll back into a different database. The upgraded one remains intact until cleanup.
restore_backup restored legacy
stable
export POSTGRES_DB=restored
verify 27
compose up -d --no-deps control-plane console
probe restored
verify 27
echo "Image upgrade and restore passed"
