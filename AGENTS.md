# Sumarg — Antigravity IDE & `agy` CLI Engineering Charter

Previa Softwares' multi-tenant school-transport platform:
- **Hardware (`Rev R`, `docs/12 §0`, `docs/02 A33–A35`)**: Tapless UHF boarding unit (`ESP32-S3-MINI-1-N8`, `R300` UHF reader on 4 antennas — door + cabin ceiling via `SP4T` switch, `A7670C` 4G modem, `LIS3DH` accelerometer, ignition + door pod; **no GNSS, camera, SD card, or SOS buttons**). Live GPS and stop arrival come from the bus's existing AIS-140 tracker vendor API via the worker (`M8R.2`, server-gated until live). **Phase 1 has no SOS** (`SOS_ENABLED=false`).
- **Clients (`UI-REDESIGN-01`, Hallway & Midnight modes)**: React school portal (`frontend/src/pages/`) + Previa superadmin (`frontend/src/admin/`, lazy) + **one 3-role Expo app** (`mobile/app/(parent)`, `(driver)`, `(staff)`).
- **Commercial & Hosting**: `https://sumarg.previasoftwares.com` · priced at ₹1,000/student/year GST-inclusive on a 12-month package (`docs/10`) · staging on MacBook + Cloudflare Tunnel (`infra/staging/`, `M11`) · production target: Previa in-house ThinkEdge SE100 (`M9.1`).
- **Stack**: Go 1.27 (`chi`, `huma/v2`, `pgx/v5` + `sqlc`, `goose`, embedded `mochi-mqtt`) · PostgreSQL 17 (**forced RLS**) · React + TanStack Query · Expo SDK 54 · PlatformIO C++17 · Docker Compose + Nginx + Cloudflare.

## 1. Single-Prompt Workflow (One Word Per Step)
Drive the entire project with zero-argument slash commands in **Antigravity IDE** or matching `make` targets in **`agy` CLI**—every response automatically updates `.agents/handoff/` and tells you the next command + whether **IDE** or **CLI** is best:

| IDE Slash Command | CLI Command (`agy`) | Model Tier & Agent | What It Does |
| :--- | :--- | :--- | :--- |
| `/status` | `make agy-status` | Local / Any | Milestone `M8R` progress, gate checklist, and open IDE↔CLI tickets |
| `/decide` | `make agy-decide` | **Carbon** (`exec-cpo` + `exec-cto`) | Resolves open product, pricing (`docs/10`), ADR (`docs/02`), or `docs/09` questions |
| `/next` | `make agy-next` | **Neon + Helium** (`mgr-eng-lead` + `sr-*`/`jr-*`) | Builds the next `- [ ]` task in `docs/08-plan.md` with parallel subagents |
| `/break` | `make agy-break` | **Carbon** (`chaos-breaker`) | Challenges 7:15 AM 30-bus surges, DB locks/races, journal floods & Rev R faults |
| `/hack` | `make agy-hack` | **Carbon** (`security-hacker`) | Defensive adversarial code audit across RLS, guardian `404` IDOR, MQTT & DPDP |
| `/verify` | `make agy-verify` | **Carbon** (`sec-auditor` + `qa-verifier`) | 10-invariant audit + `lint`, `sqlc`, `gen-api`, `schema-diff`, integration & simulator |
| `/customer` | `make agy-customer` | **Carbon** (`customer-india`) | Indian market/mentality charter first → role-by-role UAT (IDE `/browser` ready) |
| `/ship` | `make agy-ship` | **Neon** (`mgr-eng-lead`) | Verifies Carbon gates passed, ticks `[x]` in `docs/08-plan.md`, commits, queues next |

## 2. Ten Non-Negotiable Engineering Invariants
1. **Tenant only from the session** (`<tenant_id>.<token>` cookie or bearer, resolved under RLS). For units: tenant and bus come strictly from `bus_units`, never from the MQTT topic.
2. **Database pool boundary**: Tenant/parent/driver requests run in a single `db.InTenant`/`InTenantReadOnly` tx on `sf_app`. Only `/api/admin/*`, `internal/worker`, and `internal/ingest` use `platformdb` (`BYPASSRLS`), naming the tenant explicitly in every query (`depguard` enforced).
3. **Guardian & campus scope**: Every `/parent/*` operation checks student/route/trip membership against the guardian's active children; live position only while that child's trip runs (and `features.live_location` is on). Out-of-scope IDs across schools, campuses, or guardians return `404 not_found`, never `403`.
4. **Tenant schema discipline**: New tenant tables require `tenant_id`, `UNIQUE (tenant_id, id)`, composite FKs, `ENABLE + FORCE ROW LEVEL SECURITY`, `tenant_isolation` policy, and no `DELETE` grant for `sf_app`. Order: `docs/schema.sql` → new goose migration → `make sqlc`.
5. **Zero-loss atomic boarding**: Units journal in flash before publishing; ingest is idempotent on `source_key`; boarding + notifications + alerts commit in one transaction. The server decides board/alight by reconciling door events with cabin scans (`docs/05 §3`); unit hints never override server state. Keep declared absence, non-boarding (`not_on_bus`), missing-rider reports, and empty-bus `left_on_bus` distinct (`DR-01..DR-08`).
6. **Children's data minimization (`docs/07 §3`, DPDP)**: First names only on units and lock-screen pushes; boarding photos off on Rev R; positions and photos expire per school retention; zero analytics/ad SDKs.
7. **Additive v1 device protocol (`/device-protocol`)**: JSON schemas + examples + `docs/13` + firmware codec + ingest + simulator update together; v1 changes are additive only; keys stay short (2–4 chars).
8. **Firmware & hardware safety**: Pins live only in `firmware/include/board_pins.h` (unverified pins stay `#error`); `firmware/src/logic/` stays pure C++17 with host tests (`make fw-test`); never flash or burn eFuses from an agent. Never read or edit KiCad sources (`.kicad_*`)—inspect `hardware/scripts/export.sh` outputs only.
9. **Money & outbound network**: Money is integer paise (`money.Paise`); Previa invoices use `money.SplitInclusive` (GST-inclusive). Zero outbound HTTP inside request handlers except Google Routes API on route save; tracker-vendor calls run in `internal/worker` only.
10. **Secrets & supply chain**: Never read or print `.env*`, `db.env`, `*.pem`, `*.key`, `*.p8`, Firebase configs, or service-account JSONs. Zero unapproved packages—all `go`, `npm`, `tool`, and `pio` additions require human sign-off in `.agents/approved-deps.txt` (`/add-dependency`).

## 3. Previa 16-Agent Org Hierarchy & Surface Routing
- **Carbon (`gemini-4-carbon`)**: `exec-cto`, `exec-cpo` (Higher Management); `chaos-breaker`, `security-hacker` (Adversarial Resilience & AppSec); `sec-auditor`, `qa-verifier` (Assurance); `customer-india` (Indian School Customer Council).
- **Neon (`gemini-4-neon` / `model: pro`)**: `mgr-eng-lead`, `mgr-tpm-release` (Lower Management); `sr-backend-go`, `sr-client-ux`, `sr-firmware-hw` (Senior Engineers).
- **Helium (`gemini-helium` / `model: flash`)**: `jr-test-sim`, `jr-ui-i18n`, `jr-repo-scout` (Junior Engineers); `ops-support` (Onboarding & Field Support).
- **Surface Fit**: Use **Antigravity IDE** for `frontend/` + `mobile/` UI/UX, `/generative_ui`, live `/browser` checks, and `/customer` visual walkthroughs. Use **`agy` CLI** for Go/SQL/Ingest/Firmware builds, `/swarm` worktrees, `/break`, `/hack`, `/verify`, `/preflight`, and `/ship`. Read docs by section (`bash .agents/scripts/docsec.sh <file> "<heading>"`), respect hook step caps (10–35 calls), and always end every response with `### Next Step`.
