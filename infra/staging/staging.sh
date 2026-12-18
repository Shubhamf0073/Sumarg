#!/usr/bin/env bash
# Staging on the MacBook (docs/06 §10): build, migrate, start / stop / logs.
#   infra/staging/staging.sh up      build both images, start Postgres, run migrations, start the stack
#   infra/staging/staging.sh down    stop the stack (data kept: Postgres volume + DATA_DIR)
#   infra/staging/staging.sh logs    follow the logs
#   infra/staging/staging.sh ps      container status
# Refuses to run unless infra/staging/.env says APP_ENV=staging. Never use it against production.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
infra="$(dirname "$here")"

log() { printf 'staging: %s\n' "$*"; }
die() { printf 'staging: %s\n' "$*" >&2; exit 1; }

# Only the local Docker engine and this project name: never a remote DOCKER_HOST/context or another project.
unset COMPOSE_PROJECT_NAME DOCKER_HOST
case "$(docker context show 2>/dev/null || echo default)" in
  desktop-linux|default|colima) ;;
  *) die "docker context must be the local engine (desktop-linux, colima or default), not $(docker context show)" ;;
esac

# The production file requires API_IMAGE, IMAGE_TAG and MQTT_HOST for interpolation; staging overrides every place
# they are used (local image, no Let's Encrypt mounts), so these placeholders only satisfy the parser. They are not
# passed into the containers (those read infra/staging/.env).
dc() {
  API_IMAGE=sumarg-staging-backend IMAGE_TAG=local MQTT_HOST=staging.invalid \
  docker compose -p sumarg-staging --project-directory "$here" \
    -f "$infra/docker-compose.yml" -f "$here/docker-compose.staging.yml" "$@"
}

# Reads one variable from a dotenv file without sourcing it (the value is never printed).
getvar() { grep -E "^$2=" "$1" | tail -n1 | cut -d= -f2- | sed 's/[[:space:]]*#.*$//; s/[[:space:]]*$//' || true; }

check_files() {
  [ -f "$here/.env" ] || die "missing infra/staging/.env (copy .env.example, fill it, chmod 600)"
  [ -f "$here/db.env" ] || die "missing infra/staging/db.env (copy db.env.example, fill it, chmod 600)"
  [ "$(getvar "$here/.env" APP_ENV)" = "staging" ] || die "infra/staging/.env must set APP_ENV=staging"
}

case "${1:-}" in
  up)
    check_files
    data_dir="$(getvar "$here/.env" DATA_DIR)"
    data_dir="${data_dir:-../../.data/staging}"
    case "$data_dir" in /*) ;; *) data_dir="$here/$data_dir" ;; esac
    if [ ! -d "$data_dir/files" ]; then
      mkdir -p "$data_dir/files"
      log "created $data_dir/files"
    fi

    log "building images (backend, web)"
    dc build api web

    log "starting Postgres"
    dc up -d --wait db

    # Only this one-off container gets the schema-owner URL (password via the environment, not argv).
    owner_pw="$(getvar "$here/db.env" DB_OWNER_PASSWORD)"
    [ -n "$owner_pw" ] || die "DB_OWNER_PASSWORD missing in infra/staging/db.env"
    db_name="$(getvar "$here/.env" DB_NAME)"
    DATABASE_URL="postgres://sf_owner:${owner_pw}@db:5432/${db_name:-schoolfleet}?sslmode=disable"
    export DATABASE_URL
    dc run --rm --no-deps -e SVC_NAME=migrate -e DATABASE_URL --entrypoint /app/migrate api up
    unset DATABASE_URL owner_pw
    log "migrations applied"

    dc up -d --wait --remove-orphans
    web_port="$(getvar "$here/.env" WEB_PORT)"
    log "up: http://127.0.0.1:${web_port:-8730} (public once the tunnel runs: cloudflared tunnel run sumarg-staging)"
    ;;
  down)
    dc down
    log "stopped (data kept)"
    ;;
  logs)
    shift
    dc logs -f --tail=200 "$@"
    ;;
  ps)
    dc ps
    ;;
  config)
    check_files
    dc config --quiet
    log "compose files are valid"
    ;;
  *)
    die "usage: staging.sh up|down|logs [service]|ps|config"
    ;;
esac
