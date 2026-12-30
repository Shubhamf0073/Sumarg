# 06 — DevOps

Same server, tooling and habits as Previa Cargo (`previa-cargo/docs/06-devops.md`); this page lists only what differs.

## 1. Where it runs
The shared GoDaddy VPS (4 vCPU / 8 GB / 200 GB), as a **separate compose project** `/srv/schoolfleet/compose`
(api, worker, ingest, db) next to Previa Cargo. Host Nginx serves both products (`limit_req` zones and upstreams
are prefixed per product; both configs pass `nginx -t` together). Ports: API `127.0.0.1:8720`, MQTT `0.0.0.0:8883`.
The API must stay reachable **only through Nginx**. It believes `X-Forwarded-For` (which Nginx overwrites with the
client address) only on connections from `TRUSTED_PROXIES` — the compose network's gateway `172.30.231.1`, pinned
in `docker-compose.yml` — and uses it for session audit and the per-IP sign-in limits; from any other peer the
connection's own address counts. Never publish the API port on a public interface. After a deploy, check that new
sessions record real client IPs (not `172.30.231.1`); if they don't, the hop arrives from another address (e.g.
Docker's userland proxy is off) and `TRUSTED_PROXIES` must name that one — otherwise every client shares one
per-IP bucket (60 sign-ins per 10 min for everyone).

Deploy checklist for the proxy hop (M1.2b):
- **Before the first deploy:** `docker network ls` and `docker network inspect <each> --format '{{.Name}}
  {{range .IPAM.Config}}{{.Subnet}}{{end}}'` on the VPS — `172.30.231.0/24` must not overlap Previa Cargo's (or any)
  network; if it does, pick a free /24 in `docker-compose.yml` and `TRUSTED_PROXIES` together.
- **After it:** sign in once from a phone on mobile data, then
  `SELECT ip FROM sessions ORDER BY id DESC LIMIT 5` — real public addresses, never `172.30.231.1`.

## 2. DNS, certificates, firewall
| Record | Cloudflare | Points to | Used by |
|---|---|---|---|
| `sumarg.previasoftwares.com` | **proxied** (orange) | server | portal, apps' API, admin |
| `devices.sumarg.previasoftwares.com` | **DNS-only** (grey) | server | units: MQTT :8883, OTA `/fw/` on 443 |

- App vhost: Cloudflare Origin certificate (Full strict) *(Cargo)*.
- `devices.`: Let's Encrypt via `certbot certonly --webroot` (HTTP-01 on port 80 for that host) or DNS-01 with a
  Cloudflare API token limited to the zone; `certbot.timer` renews; a deploy hook touches the cert so the ingest
  process reloads it (it watches the file mtime) and runs `nginx -s reload`.
- Firewall (ufw): 22 (key only), 80, 443, 8883 open; 443 on the app vhost restricted to Cloudflare ranges via Nginx
  `allow` list (`update-cf-ips.sh`) because the origin IP is public through `devices.` (docs/07 S10).

## 3. Images and deploy
One image `ghcr.io/<org>/schoolfleet-backend` (≈ 25 MB, distroless): `schoolfleet` + `migrate`. `deploy.sh`:
unpack portal SPA → pull → `migrate up` as sf_owner → `up -d api worker ingest` → `/api/healthz` → switch SPA or roll
back *(Cargo)*. Ingest restart drops unit connections for a few seconds; units reconnect with persistent sessions and
replay from the journal — deploy outside trip windows (09:00–12:00 or 16:00–21:00 IST) anyway.

## 4. Firmware releases
`/release-firmware`: CI builds unsigned `sb_c1` and `sb_proto` images (`sb_r1` once it exists) on tag `fw-vX.Y.Z` → human signs on the offline
machine (`espsecure sign_data` for Secure Boot + ECDSA P-256 OTA signature) → upload in `/admin → Firmware` → files in
`/srv/schoolfleet/data/files/firmware/` → channel dev → beta (5 % of units, 48 h, no rollbacks) → stable. The admin
screen shows per-version online/rollback counts.

## 5. Mobile releases
EAS Build (Android AAB + iOS IPA) from `mobile/`; EAS Submit to Play internal testing / TestFlight → production.
Secrets in EAS (Maps keys, `google-services.json`, `GoogleService-Info.plist`). OTA JS updates (EAS Update) only for
UI fixes; anything touching auth or the API version ships as a store build. Store listings need the privacy policy
URL and a demo login for reviewers (a demo school tenant with fake data). Profiles in `mobile/eas.json`: `preview`
(internal APK + ad-hoc iOS), `production` (AAB + IPA, submit to Play internal testing as a draft / TestFlight) and
`staging` (the viewers' demo APK against staging, §10).
Privacy and support pages are static files in `frontend/public/` (`/privacy.html`, `/support.html`). Listing text,
privacy answers and the release runbook: `mobile/store/listing.md`.

## 6. Local development
```
make dev-db migrate seed   # Postgres + roles; seed: Previa admin, 2 demo schools, routes, students, cards
make run                   # api + worker + ingest in one process (MQTT on :1883 plain + :8883 with a dev cert)
make sim                   # tools/simulator: virtual buses run Rev R door/cabin/empty-bus UHF scenarios over MQTT (SCENARIO=rev-r-*)
make web                   # portal on :5173
make app                   # Expo dev server (scan with Expo Go / dev build)
make fw-test               # firmware logic tests on the host (pio test -e native)
```
Admin passkeys (`/admin`) work locally only on `http://localhost:5173`: with `APP_DOMAIN` empty the RP ID is
`localhost`, which browsers refuse on `127.0.0.1`; setting `APP_DOMAIN` locally makes it the RP ID and breaks Vite.

## 7. Capacity (shared box)
RAM caps ≈ 1.65 GB (docs/02 §4) + Cargo ≈ 1.45 GB + existing apps ≈ 2.6 GB → ≈ 5.7 GB of 8 GB. Disk: Rev R has no
boarding photos (`docs/02 A33`), so file storage is incident photos only (negligible); alert at 70 % disk. Move Sumarg
to its own VPS at ~100 schools or ~3,000 units (`docs/10 §6`).

## 8. Backups
Postgres nightly encrypted dump to R2 *(Cargo)*, including `positions` partitions of the last 2 days only (older
positions are not worth backing up; trip paths are in `trips`). Photos are not backed up off-site (30-day evidence,
regenerated never — accepted). Firmware images and signing records are backed up separately.

## 9. Runbook additions
| Symptom | Check | Fix |
|---|---|---|
| Many units offline at once | `docker compose logs ingest`, cert expiry (`openssl s_client -connect devices.…:8883`), ufw 8883 | renew cert / restart ingest |
| One unit offline | admin → unit → last status (CSQ, battery, power cut) | call school; installer visit |
| Taps but no pushes | worker logs, FCM errors (`UNREGISTERED` → token cleanup), `notifications` queue depth | restart worker; check FCM service account |
| Wrong boarding direction | trip boarding history, unit reboot events | void + re-mark; check `minRideS` |
| Admins get "Too many attempts" at sign-in; log `alert=admin_ceremonies_full` | api logs for a burst of `/api/admin/auth/*/begin` from many addresses | passkey ceremonies live in api memory (2,000 max, 5 min each): it clears itself within 5 min; block the sources at Cloudflare. A restart also drops ceremonies in progress (admins just retry) |
| `passkey.clone_refused` in `platform_audit_log` | which staff member and passkey; did they copy or restore the authenticator? | if not explained, revoke that passkey and issue a new enrolment link (`migrate create-admin`) |
| Data breach suspected | freeze deploys, rotate secrets, preserve logs | notify affected schools within 24 h (docs/07 §3) |

## 10. Staging on the MacBook
Staging (docs/02 A37, docs/09 V36) runs the production compose with the override in `infra/staging/` on Shubham's
MacBook, with demo data only. The local Docker engine (Colima today, or Docker Desktop) builds the images for Apple
silicon. The `sumarg-staging` Cloudflare named tunnel publishes **https://staging-sumarg.previasoftwares.com**, with
no open ports. Staging is up only while the Mac is awake and online. The host is one level under the zone because
Cloudflare's free Universal SSL covers only `*.previasoftwares.com`: `staging.sumarg.…` fails the TLS handshake
(2026-12-18).

**What is different from production.** `APP_ENV=staging` makes the Go config refuse a real SMS provider and any FCM
settings: pushes go only to the worker's log (`make staging-logs SVC=worker`), so staging never reaches a real
person. **Zero 2FA on staging (`STAGING_DISABLE_2FA=true`, `docs/02 A46`, `docs/16 §0`, `M12.0`):** 2FA, WebAuthn
passkey prompts on `/admin`, portal 2FA, and multi-step OTP challenges on demo mobile `Parent`/`Student` logins are
completely removed on staging (hard-refused at start-up in `APP_ENV=production`). For Maintenance Bill OCR (`M12.8`,
`FR-083`), paste `MISTRAL_API_KEY=<key>` (and `MISTRAL_OCR_MODEL=mistral-ocr-latest`) into `infra/staging/.env`; only
`internal/worker` calls Mistral's OCR API on uploaded supplier bills. Maps keys are optional (without them, routes save without a path). There are no units and no MQTT over TLS.
Plain MQTT is published on the Mac's `127.0.0.1:1884` only, for the simulator. The API has no published port. The
tunnel reaches only the `web` container (portal and `/api`, on `127.0.0.1:8730`). Postgres data lives in the
`sumarg-staging_pg` volume, and files live in `.data/staging/` (git-ignored). Memory caps total about 1 GB.

**Once (Shubham).**
1. Install Colima (or Docker Desktop) and `cloudflared` (`brew install cloudflared`). Keep `cloudflared` current with
   `brew upgrade cloudflared`.
2. The tunnel already exists (`sumarg-staging`, id `a8b40709-…`). Its credentials JSON stays in `~/.cloudflared/` and
   never enters the repo. Route the host to it:
   `cloudflared tunnel route dns sumarg-staging staging-sumarg.previasoftwares.com`.
3. Copy `infra/staging/cloudflared.example.yml` to `~/.cloudflared/sumarg-staging.yml` and put your user name in
   the credentials path. Use that dedicated name, not the default `config.yml`: another Previa tunnel on this Mac
   (`com.previa.stockstatement.cloudflared`, token-based) runs `cloudflared tunnel run` and would pick up a default
   config file on its next restart. The template sets `protocol: http2` and `edge-ip-version: "4"`: with QUIC, some
   tunnel connections stalled on this network and about half of the requests hung for ~12 s (2026-12-19). If the
   apps spin on sign-in, time a few `curl` calls to `/api/healthz`; any taking seconds point at the tunnel.
4. Run `bash infra/staging/staging.sh init`. It writes the two env files from the `*.example` files, with fresh
   `openssl rand` secrets and matching app and platform passwords in both, mode 600. It never prints the secrets and
   never overwrites an existing file. Keep `APP_ENV=staging`, `SMS_PROVIDER=stub` and the FCM lines empty.

**Start.** Run `make staging-up`. It builds the backend and web images, starts Postgres, runs the migrations as
`sf_owner`, then starts api, worker, ingest and web, and waits for their health checks. Then, in another terminal,
run `cloudflared --config ~/.cloudflared/sumarg-staging.yml tunnel run` (or rely on the login service below). Check
that
`curl -s https://staging-sumarg.previasoftwares.com/api/healthz` answers and the portal opens. Run
`infra/staging/staging.sh config` to check the compose files and `infra/staging/staging.sh ps` to see container
status. `up` also marks the database as staging (`migrate mark-staging`), which the demo seed needs.
After the first sign-in, `SELECT ip FROM sessions ORDER BY id DESC LIMIT 5` must show real public addresses. If it
shows a private address (`172.30.231.1`, `192.168.x`), cloudflared's connection arrives from a peer that nginx
doesn't trust yet: add it to `set_real_ip_from` in `infra/staging/nginx.conf`.

**Demo data (M11.2).** Run `make staging-seed` once, after `make staging-up`. It loads one demo school (code
`demo`, Ahmedabad, `is_demo`). The school has 2 campuses, 4 buses and 8 routes (morning `R-01`–`R-04`, afternoon
`R-01P`–`R-04P`, 5 stops each), 64 students with cards and 88 guardians, staff and crew, and the last 5 school days
of completed trips with boardings. It also adds absences, 5 alerts (yesterday's still open), 3 incidents,
4 parent requests and 3 announcements. Every person is a role label (Owner, Driver 2, Student-7, Parent A of
Student-7), never a realistic name. Run again, it changes nothing. To reload,
wipe the volume (Stop, below), then run `up` and `seed`. The seed refuses unless `APP_ENV=staging`, the database
carries the staging marker, and no live (non-demo) school exists. For a fresh trip today, run
`make staging-sim ROUTE=R-02` (default `R-01`). The simulator installs a simulator unit on that route's bus, starts
today's trip and taps every rider on and off over MQTT. It then checks the trip's boardings and the bus's live
position, and retires the unit. Each route runs once a day; a run that would cross midnight IST is refused.
On school days the worker schedules all 8 routes at 00:30, and a trip not started 10 minutes after its planned
time raises a `late_start` alert. `make staging-schedule ACTION=install` stops those alerts piling up. It installs
a launchd agent of your user (`com.previa.sumarg-staging-sim`, no sudo) that runs `staging.sh sim-day` Mon–Fri at
06:50, for the morning routes, and at 13:20, for the afternoon routes. The log is
`~/Library/Logs/com.previa.sumarg-staging-sim.log`. Use `ACTION=status` to check it and `ACTION=remove` to remove
it. The Mac must be awake and staging up at those times: launchd runs a missed job once on wake, which may be too
late to stop the alerts. It
needs Go on the Mac and reaches staging's Postgres on `127.0.0.1:5433` and MQTT on `127.0.0.1:1884` (loopback
only).

Logins, at **https://staging-sumarg.previasoftwares.com**, school code `demo` (and `demo-uni` for the university demo tenant). The password and PIN are
`DEMO_PASSWORD` and `DEMO_PIN` in the staging app env file. `staging.sh init` generates them, or the first `seed`
does for an older env file. Read them yourself with `grep ^DEMO_` on that file, and share them only with the
people watching the demo. An env file copied by hand still holds the example's placeholder. `seed` replaces it with a fresh value
before loading, and the Go seed refuses it anyway. **Staging zero-2FA (`STAGING_DISABLE_2FA=true`, `docs/02 A46`, `M12.0`):**
`migrate seed --staging-demo` idempotently seeds active superadmin `admin@staging.sumarg.previasoftwares.com` for direct `/admin`
sign-in with `DEMO_PASSWORD` (no passkey prompt). Portal login stays 1-step (`school_code` + `mobile` + `DEMO_PASSWORD`).
Parent and Student mobile apps issue sessions directly in 1 step on `is_demo` tenants when passing `install_id` (or `X-Install-Id`)
to `POST /api/auth/app/otp` or `POST /api/student/auth/otp/send` (no OTP SMS/WhatsApp wait; `GET /api/auth/config` reports
`staging_disable_2fa`). Creating non-demo schools via `POST /api/admin/schools` is refused while `STAGING_DISABLE_2FA=true`.

| Who | Mobile | Signs in with |
|-----|--------|---------------|
| Owner | 9800000001 | portal, `DEMO_PASSWORD` |
| Admin | 9800000002 | portal, `DEMO_PASSWORD` |
| Transport Manager 1 (Bopal campus) | 9800000003 | portal, `DEMO_PASSWORD` |
| Transport Manager 2 (Satellite campus) | 9800000004 | portal, `DEMO_PASSWORD` |
| Driver 1–4 (Bus 1–4) | 9800000101–9800000104 | driver app, `DEMO_PIN` |
| Attendant 1–4 (Bus 1–4) | 9800000201–9800000204 | driver app, `DEMO_PIN` |
| Parents (e.g. Parent A of Student-1) | 9100000001, 9100000002, 9100000005, 9100000006, 9100000007, … (Parent A = 2n+1, Parent B = 2n+2 for every other family; siblings share their parents, so e.g. 9100000003 does not exist) | parent app, OTP |

Parents sign in with an OTP. Staging sends no SMS: the worker logs the code (`make staging-logs SVC=worker`, line
`stub sms: login code`, mobile shown by its last 4 digits). The demo school's codes are logged only with this stub
sender; a real SMS gateway skips a demo school (its mobiles are made up). A fixed demo
OTP for viewers comes with M9.3. Known gap until M8R: the demo shows boardings as card taps (`rfid`). The Rev R
unit is tapless. The demo has no boarding photos, `unknown_card` alerts or SOS, as on Rev R. M9.3's importer-based
demo replaces this seed.

**Apps for viewers (M11.3).** The `staging` profile in `mobile/eas.json` builds an internal-distribution Android APK
that talks to `https://staging-sumarg.previasoftwares.com`. `APP_VARIANT=staging` makes `mobile/app.config.ts` name
it "Sumarg Staging" with the app id `com.previasoftwares.sumarg.staging`, so it installs next to the real app. It
also leaves Firebase out, so push is off. Staging sends no pushes anyway, and the production Firebase files match
only the production id. The profile reads the EAS **preview** environment, never *production*, so no production
secret goes into a demo build. Without Maps keys there, the map stays blank, and the live map is hidden anyway. The
feature switches are the production ones (`mobile/src/features.ts`, docs/09 V38). Once (Shubham): `cd mobile &&
eas login && eas init` links the project to the `previasoftwares-in` organization (commit the `extra.eas.projectId` it
writes into `app.json`). Each time: `eas build --profile staging --platform android`. EAS prints a page link at the
end; anyone with the link can install the APK. iOS: an internal build needs the Apple Developer account (docs/15
R2) and each iPhone registered (`eas device:create`), so use TestFlight once R2 exists and screen recordings until
then. Share `infra/staging/demo-note.md` with the APK link filled in. It holds the portal link and the logins
without the password and PIN, which go in a separate message.

**While demoing.** Keep the Mac awake and on power: run `caffeinate -dims` in a terminal for as long as the demo
runs, with the lid open (or an external display). Start Docker at login (`brew services start colima`, or Docker
Desktop's setting), in case the Mac restarts.
`cloudflared tunnel run` stops when its terminal (or the Claude session that started it) closes. Before sharing the
link, run `cloudflared service install` **without sudo**: it installs the launch agent
`~/Library/LaunchAgents/com.cloudflare.cloudflared.plist`, which starts at login. As installed, that agent runs bare
`cloudflared`, which exits at once for a named tunnel. Point it at our config, then reload it:
`plutil -replace ProgramArguments -json '["/opt/homebrew/bin/cloudflared","--config","'"$HOME"'/.cloudflared/sumarg-staging.yml","tunnel","run"]' ~/Library/LaunchAgents/com.cloudflare.cloudflared.plist`,
then `launchctl bootout gui/$(id -u)/com.cloudflare.cloudflared; launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.cloudflare.cloudflared.plist`.
Logs are in `~/Library/Logs/com.cloudflare.cloudflared.err.log`; look for `Registered tunnel connection`. Running
`service install` again resets the arguments. `sudo` would install a boot-time daemon that reads `/etc/cloudflared/`
instead.

**Stop.** Run `make staging-down` and stop `cloudflared`. Data is kept. To wipe it:
`docker volume rm sumarg-staging_pg` and `rm -rf .data/staging`.

**Later: the Hostinger KVM 1 VPS (V36).** Use the same compose and the same `infra/staging/` files:
1. Clone the repo on the VPS.
2. Set `STAGING_PLATFORM=linux/amd64` in the staging app env file.
3. Copy the env files over by hand (never through git).
4. Move the tunnel: copy the credentials JSON and `sumarg-staging.yml` to the VPS, install `cloudflared` there as a
   service, and stop it on the Mac.
5. Run `make staging-up`. The memory caps (about 1 GB) fit in 4 GB with room for the OS.
6. Back up the `sumarg-staging_pg` volume only if the demo data matters.
