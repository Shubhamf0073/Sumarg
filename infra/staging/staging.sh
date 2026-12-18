#!/usr/bin/env bash
# Staging on the MacBook (docs/06 §10): build, migrate, start / stop / logs.
#   infra/staging/staging.sh up      build both images, start Postgres, run migrations, start the stack
#   infra/staging/staging.sh down    stop the stack (data kept: Postgres volume + DATA_DIR)
#   infra/staging/staging.sh logs    follow the logs
#   infra/staging/staging.sh ps      container status
#   infra/staging/staging.sh init    once: write the two env files from the examples with fresh secrets (never printed)
#   infra/staging/staging.sh seed    M11.2: load the demo school and a week of its history (a no-op once loaded)
#   infra/staging/staging.sh sim [R-01]  M11.2: a fresh trip today on a demo route, driven by the simulator
#   infra/staging/staging.sh sim-day     the four morning routes (before noon) or the four afternoon ones
#   infra/staging/staging.sh schedule install|remove|status   run sim-day on weekdays at 06:50 and 13:20 (launchd)
# Refuses to run unless infra/staging/.env says APP_ENV=staging. Never use it against production.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
infra="$(dirname "$here")"

log() { printf 'staging: %s\n' "$*"; }
die() { printf 'staging: %s\n' "$*" >&2; exit 1; }

# Only the local Docker engine and this project name: never a remote DOCKER_HOST/context or another project.
unset COMPOSE_PROJECT_NAME DOCKER_HOST
# Compose prefers the shell's variables over infra/staging/.env when it interpolates, and `make` exports dev values
# (MQTT_PLAIN_PORT=1883, …): drop every variable the compose files interpolate, so they come from .env only.
unset API_PORT DATA_DIR DB_APP_PASSWORD DB_HOST_PORT DB_NAME DB_PLATFORM_PASSWORD MQTT_PLAIN_PORT MQTT_PORT \
  POSTGRES_USER STAGING_PLATFORM WEB_GID WEB_PORT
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

# The owner URL for one-off migrate containers (password via the environment, not argv).
owner_url() {
  local owner_pw db_name
  owner_pw="$(getvar "$here/db.env" DB_OWNER_PASSWORD)"
  [ -n "$owner_pw" ] || die "DB_OWNER_PASSWORD missing in infra/staging/db.env"
  db_name="$(getvar "$here/.env" DB_NAME)"
  printf 'postgres://sf_owner:%s@db:5432/%s?sslmode=disable' "$owner_pw" "${db_name:-schoolfleet}"
}

demo_password() { openssl rand -base64 18 | tr -d '/+=\n'; }
demo_pin() { printf '%06d' "$(( 0x$(openssl rand -hex 4) % 1000000 ))"; }

# An .env written before M11.2 has no demo logins, and one copied by hand still holds the example's placeholder
# (published in the repo): append fresh values (never printed; the last line of a variable wins, for getvar and
# for compose's env_file alike).
ensure_demo_logins() {
  case "$(getvar "$here/.env" DEMO_PASSWORD)" in
    ''|__*)
      printf '\nDEMO_PASSWORD=%s\n' "$(demo_password)" >> "$here/.env"
      log "set DEMO_PASSWORD in infra/staging/.env (not shown)"
      ;;
  esac
  case "$(getvar "$here/.env" DEMO_PIN)" in
    ''|__*)
      printf 'DEMO_PIN=%s\n' "$(demo_pin)" >> "$here/.env"
      log "set DEMO_PIN in infra/staging/.env (not shown)"
      ;;
  esac
}

schedule_label="com.previa.sumarg-staging-sim"

# Drives one route of the demo school with the simulator, on this Mac (Go toolchain), against staging's
# loopback-only Postgres and MQTT ports. The platform password goes in the environment only.
run_sim() {
  local route="$1" plat_pw db_name db_port mqtt_port
  plat_pw="$(getvar "$here/.env" DB_PLATFORM_PASSWORD)"
  [ -n "$plat_pw" ] || die "DB_PLATFORM_PASSWORD missing in infra/staging/.env"
  db_name="$(getvar "$here/.env" DB_NAME)"
  db_port="$(getvar "$here/.env" DB_HOST_PORT)"
  mqtt_port="$(getvar "$here/.env" MQTT_PLAIN_PORT)"
  log "$(date '+%F %T') driving route $route of the demo school"
  (
    export SIM_DATABASE_URL="postgres://sf_platform:${plat_pw}@127.0.0.1:${db_port:-5433}/${db_name:-schoolfleet}?sslmode=disable"
    cd "$infra/../tools/simulator" && go run ./cmd/sim --attach demo --route "$route" --broker "127.0.0.1:${mqtt_port:-1884}"
  )
}

check_files() {
  [ -f "$here/.env" ] || die "missing infra/staging/.env (copy .env.example, fill it, chmod 600)"
  [ -f "$here/db.env" ] || die "missing infra/staging/db.env (copy db.env.example, fill it, chmod 600)"
  [ "$(getvar "$here/.env" APP_ENV)" = "staging" ] || die "infra/staging/.env must set APP_ENV=staging"
}

case "${1:-}" in
  init)
    # Idempotent: an existing file is never overwritten. App and platform passwords are the same in both files.
    if [ -e "$here/.env" ] || [ -e "$here/db.env" ]; then
      log "env files already exist; nothing changed (delete both to start over, then wipe the Postgres volume)"
      exit 0
    fi
    umask 077
    app_pw="$(openssl rand -hex 24)"
    plat_pw="$(openssl rand -hex 24)"
    sed -e "s/^SECRETS_KEY=__GENERATE_KEY__/SECRETS_KEY=$(openssl rand -hex 32)/" \
        -e "s/^DB_APP_PASSWORD=__GENERATE__/DB_APP_PASSWORD=$app_pw/" \
        -e "s/^DB_PLATFORM_PASSWORD=__GENERATE__/DB_PLATFORM_PASSWORD=$plat_pw/" \
        -e "s/^DEMO_PASSWORD=__GENERATE_DEMO__/DEMO_PASSWORD=$(demo_password)/" \
        -e "s/^DEMO_PIN=__GENERATE_PIN__/DEMO_PIN=$(demo_pin)/" \
        "$here/.env.example" > "$here/.env"
    sed -e "s/^POSTGRES_PASSWORD=__GENERATE__/POSTGRES_PASSWORD=$(openssl rand -hex 24)/" \
        -e "s/^DB_OWNER_PASSWORD=__GENERATE__/DB_OWNER_PASSWORD=$(openssl rand -hex 24)/" \
        -e "s/^DB_APP_PASSWORD=__SAME_AS_ENV__/DB_APP_PASSWORD=$app_pw/" \
        -e "s/^DB_PLATFORM_PASSWORD=__SAME_AS_ENV__/DB_PLATFORM_PASSWORD=$plat_pw/" \
        "$here/db.env.example" > "$here/db.env"
    unset app_pw plat_pw
    if grep -qE "=__(GENERATE|SAME_AS_ENV)" "$here/.env" "$here/db.env"; then
      die "a placeholder was left unfilled; check the example files"
    fi
    log "wrote infra/staging/.env and infra/staging/db.env (mode 600, secrets not shown)"
    ;;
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

    # Only these one-off containers get the schema-owner URL (password via the environment, not argv).
    DATABASE_URL="$(owner_url)"
    export DATABASE_URL
    dc run --rm --no-deps -e SVC_NAME=migrate -e DATABASE_URL --entrypoint /app/migrate api up
    log "migrations applied"
    # The marker `migrate seed --staging-demo` requires (M11.2); mark-staging itself insists on APP_ENV=staging.
    dc run --rm --no-deps -e SVC_NAME=migrate -e DATABASE_URL --entrypoint /app/migrate api mark-staging
    unset DATABASE_URL

    dc up -d --wait --remove-orphans
    web_port="$(getvar "$here/.env" WEB_PORT)"
    log "up: http://127.0.0.1:${web_port:-8730} (public through the tunnel login service, docs/06 §10)"
    ;;
  seed)
    # Run after `up` (the images exist and the database is marked). The demo password and PIN go to this one
    # container only, through the environment.
    check_files
    ensure_demo_logins
    DATABASE_URL="$(owner_url)"
    DEMO_PASSWORD="$(getvar "$here/.env" DEMO_PASSWORD)"
    DEMO_PIN="$(getvar "$here/.env" DEMO_PIN)"
    export DATABASE_URL DEMO_PASSWORD DEMO_PIN
    dc run --rm --no-deps -e SVC_NAME=migrate -e DATABASE_URL -e DEMO_PASSWORD -e DEMO_PIN \
      --entrypoint /app/migrate api seed --staging-demo
    unset DATABASE_URL DEMO_PASSWORD DEMO_PIN
    ;;
  sim)
    check_files
    run_sim "${2:-R-01}"
    ;;
  sim-day)
    # The weekday schedule's job (staging.sh schedule install): before noon the four morning routes, after it the
    # four afternoon ones, each driven before its late_start alert (planned start + 10 min) would fire. A route
    # that fails doesn't stop the others; the exit status says whether all passed.
    check_files
    suffix=""
    [ "$(date +%H)" -lt 12 ] || suffix="P"
    failed=0
    for n in 1 2 3 4; do
      run_sim "R-0$n$suffix" || { failed=1; log "route R-0$n$suffix failed"; }
    done
    [ "$failed" -eq 0 ] || die "sim-day: a route failed (see above)"
    log "sim-day: all routes driven"
    ;;
  schedule)
    # A launchd agent of this user (no sudo) that runs sim-day at 06:50 and 13:20, Monday to Friday (Mac local time,
    # IST), so the demo school's daily trips run instead of raising late_start alerts. Needs the Mac awake then;
    # launchd runs a missed job once on wake, which may be too late to prevent the alert.
    plist="$HOME/Library/LaunchAgents/$schedule_label.plist"
    case "${2:-status}" in
      install)
        go_bin="$(command -v go || true)"
        [ -n "$go_bin" ] || die "go not found in PATH: install Go first"
        mkdir -p "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"
        {
          printf '<?xml version="1.0" encoding="UTF-8"?>\n'
          printf '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n'
          printf '<plist version="1.0"><dict>\n'
          printf '  <key>Label</key><string>%s</string>\n' "$schedule_label"
          printf '  <key>ProgramArguments</key><array><string>/bin/bash</string><string>%s</string><string>sim-day</string></array>\n' "$here/staging.sh"
          printf '  <key>EnvironmentVariables</key><dict><key>PATH</key><string>%s:/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin</string></dict>\n' "$(dirname "$go_bin")"
          printf '  <key>StandardOutPath</key><string>%s</string>\n' "$HOME/Library/Logs/$schedule_label.log"
          printf '  <key>StandardErrorPath</key><string>%s</string>\n' "$HOME/Library/Logs/$schedule_label.log"
          printf '  <key>StartCalendarInterval</key><array>\n'
          for wd in 1 2 3 4 5; do
            printf '    <dict><key>Weekday</key><integer>%d</integer><key>Hour</key><integer>6</integer><key>Minute</key><integer>50</integer></dict>\n' "$wd"
            printf '    <dict><key>Weekday</key><integer>%d</integer><key>Hour</key><integer>13</integer><key>Minute</key><integer>20</integer></dict>\n' "$wd"
          done
          printf '  </array>\n</dict></plist>\n'
        } > "$plist"
        plutil -lint "$plist" >/dev/null || die "the generated plist is invalid: $plist"
        launchctl bootout "gui/$(id -u)/$schedule_label" 2>/dev/null || true
        launchctl bootstrap "gui/$(id -u)" "$plist"
        log "installed $plist: sim-day at 06:50 and 13:20, Mon–Fri; log ~/Library/Logs/$schedule_label.log"
        ;;
      remove)
        launchctl bootout "gui/$(id -u)/$schedule_label" 2>/dev/null || true
        rm -f "$plist"
        log "removed the weekday schedule"
        ;;
      status)
        if launchctl print "gui/$(id -u)/$schedule_label" >/dev/null 2>&1; then
          log "the weekday schedule is installed ($plist)"
        else
          log "the weekday schedule is not installed (staging.sh schedule install)"
        fi
        ;;
      *) die "usage: staging.sh schedule install|remove|status" ;;
    esac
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
    die "usage: staging.sh init|up|seed|sim [route]|sim-day|schedule install|remove|status|down|logs [service]|ps|config"
    ;;
esac
