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

candidate() {
  CERTFLOW_CONTROL_PLANE_IMAGE=ghcr.io/jaysonwu524/certflow-control-plane@sha256:2650970740a85a0cfc554ee7097600f1b7e0f200206780a1687141bf55145fb0
  CERTFLOW_CONSOLE_IMAGE=ghcr.io/jaysonwu524/certflow-console@sha256:d95de614c253f3c1d3c3b1a27b3795ba20ef7d63aff8c28e4759d54994101a75
}

compose() {
  docker compose --env-file /dev/null -p "$project" -f ../compose/docker-compose.prod.yml -f compose.yml "$@"
}

cleanup() {
  compose down --volumes --timeout 10
  rm -f "$pilot_dir/legacy.dump"
  rmdir "$pilot_dir"
}

db() {
  compose exec -T postgres psql -X -v ON_ERROR_STOP=1 -Atq -U pilot -d "$POSTGRES_DB" "$@"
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

candidate
compose up -d --wait --wait-timeout 100
probe candidate
verify 45
compose restart control-plane
probe candidate
compose stop console control-plane
verify 45

# Roll back into a different database. The upgraded one remains intact until cleanup.
compose exec -T postgres createdb -U pilot restored
compose exec -T postgres pg_restore -U pilot --exit-on-error --single-transaction -d restored < "$pilot_dir/legacy.dump"
stable
export POSTGRES_DB=restored
verify 27
compose up -d --no-deps control-plane console
probe restored
verify 27
echo "Image upgrade and restore passed"
