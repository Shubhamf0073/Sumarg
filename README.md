# Sumarg

> *Every child, on the right path.* — by Previa Softwares · internal code name `school-fleet` (name: docs/01 §0)

School-transport product by **Previa Softwares**: a **tapless UHF boarding unit, Rev R** (`ESP32-S3-MINI-1-N8`, `R300` UHF reader across 4 antennas — door + cabin ceiling, `A7670C` 4G modem, `LIS3DH` + ignition + door pod; GPS from the bus's existing AIS-140 tracker vendor API, no SOS in Phase 1 — `docs/12 §0`, `docs/02 A33–A35`) in every bus, a school portal, and one 3-role app (`parent`, `driver/attendant`, `school staff`) — multi-tenant, with Previa's superadmin.

- App/portal: `https://sumarg.previasoftwares.com` · staging: `https://staging-sumarg.previasoftwares.com` · units: `devices.sumarg.previasoftwares.com:8883`
- Pricing (proposed, docs/10): ₹1,000 per student per year, GST included, 12-month package, hardware included
- Stack: Go 1.27 · PostgreSQL 17 (forced RLS) · React portal (Hallway & Midnight modes) · Expo app · PlatformIO firmware · Compose + Nginx + Cloudflare

## Single-Prompt Workflow (Antigravity IDE & `agy` CLI)
1. Install Go 1.27, Node 22, Docker/Colima, PlatformIO (`pipx install platformio`), and Antigravity (`Antigravity IDE` + `agy` CLI); run `make tools` and `make dev-db migrate test test-integration`.
2. Drive the entire build with **one-word commands**—every response automatically updates `.agents/handoff/` and ends with `### Next Step` recommending whether to run the next command in **Antigravity IDE** or **`agy` CLI**:

| Antigravity IDE Prompt | `agy` CLI Target | Tier & Lead Agent | Purpose |
|---|---|---|---|
| `/status` | `make agy-status` | Local / Any | Current milestone `M8R`, gate statuses, open IDE↔CLI tickets & quota |
| `/decide` | `make agy-decide` | **Carbon** (`exec-cpo` + `exec-cto`) | Resolve open product, pricing (`docs/10`), ADR (`docs/02`), or `docs/09` questions |
| `/next` | `make agy-next` | **Neon + Helium** (`mgr-eng-lead`) | Build the next `- [ ]` task in `docs/08-plan.md` using parallel subagents |
| `/break` | `make agy-break` | **Carbon** (`chaos-breaker`) | Challenge 7:15 AM 30-bus surges, DB locks/races, journal floods & Rev R faults |
| `/hack` | `make agy-hack` | **Carbon** (`security-hacker`) | Defensive adversarial code audit across RLS, guardian `404` IDOR, MQTT & DPDP |
| `/verify` | `make agy-verify` | **Carbon** (`sec-auditor` + `qa-verifier`) | 10-invariant audit + `lint`, `sqlc`, `gen-api`, `schema-diff`, integration & simulator |
| `/customer` | `make agy-customer` | **Carbon** (`customer-india`) | Indian market & mentality charter first → role-by-role UAT (IDE `/browser` ready) |
| `/ship` | `make agy-ship` | **Neon** (`mgr-eng-lead`) | Confirm Carbon gates passed, tick `[x]` in `docs/08-plan.md`, commit & queue next |

3. Local `/admin` WebAuthn passkeys work on **`http://localhost:5173`** only (RP ID `localhost`, not `127.0.0.1`, with `APP_DOMAIN` unset locally; `docs/06 §6`). Hardware tasks (**[hw]**) run at the bench via `/hw-bringup` (`hardware/rev-r-rig/`).

## Antigravity Multi-Agent & Quota Architecture (`AGENTS.md` + `.agents/`)
| Lever | How it works |
|---|---|
| **Gemini Carbon (`gemini-4-carbon`)** | Executive decisions (`exec-cto`, `exec-cpo`), resilience/traffic challenger (`chaos-breaker`), AppSec threat auditor (`security-hacker`), compliance/QA gates (`sec-auditor`, `qa-verifier`), and 2-stage Indian customer verification (`customer-india`) |
| **Gemini Neon (`gemini-4-neon`)** | Delivery orchestration (`mgr-eng-lead`, `mgr-tpm-release`) and senior multi-file coding (`sr-backend-go`, `sr-client-ux`, `sr-firmware-hw`) |
| **Gemini Helium (`gemini-helium`)** | Fast, low-quota execution: two-school tests & simulator scenarios (`jr-test-sim`), `en`/`gu`/`hi` i18n & codegen (`jr-ui-i18n`), fast repo search (`jr-repo-scout`), and school onboarding/support (`ops-support`) |
| **Limit-based hooks (`.agents/hooks.json`)** | Enforces per-agent tool-call caps (10–35 steps), Carbon model gates, secret/KiCad/flashing/lockfile blocks, manifest supply-chain vetting (`.agents/approved-deps.txt`), auto-formatting, incremental Stop checks, and **auto-updated `.agents/handoff/`** sync |
| **IDE ↔ CLI sync (`.agents/handoff/`)** | `STATE.json`, `HANDOFF.md`, and `MAILBOX.md` (`/handoff-surface`) keep Antigravity IDE and `agy` CLI synchronized without writer collisions |
| **Docs by section** | `bash .agents/scripts/docsec.sh docs/13-device-protocol.md "3. Telemetry"` |

## What's decided where
| File | Contents |
|---|---|
| `docs/01-scope.md` | roles, Phase 1 features, Phase 2/3, demo differences, go-live acceptance |
| `docs/02-architecture.md` | system diagram and ADRs (stack, broker, Rev R UHF attendance, AIS-140 vendor GPS, auth, firmware, children's data, edge hosting) |
| `docs/schema.sql` · `docs/03-data-model.md` | schema with forced RLS, entities, volumes, retention |
| `docs/04-api.md` · `docs/05-domain-rules.md` | API for portal, parent app, crew app, staff app, admin; trips, Rev R reconciliation, alerts, notifications |
| `docs/06-devops.md` · `docs/07-security.md` | MacBook Cloudflare Tunnel staging + ThinkEdge SE100 production, firmware + app releases; security floor, DPDP |
| `docs/08-plan.md` · `docs/09-open-questions.md` | milestones M0–M11 & current `M8R` with `[opus]`/`[carbon]`, `[review]`, `[hw]`, `[human]` tags; open questions |
| `docs/10-costs.md` · `docs/11-reuse.md` | cost per bus/student, ₹1,000/student/yr economics; code reused from Previa Cargo, Previa Fleet and eSwasthay |
| `docs/12-hardware.md` · `docs/13-device-protocol.md` · `docs/14-firmware.md` | Rev R UHF bus unit (`docs/12 §0`), MQTT protocol v1, ESP32-S3-MINI-1-N8 firmware design |
| `docs/15-accounts-and-registrations.md` | D-U-N-S, Apple, Google Play, EAS, Firebase, Maps keys, DLT + SMS, M2MSP + IoT SIMs, DNS — order, costs, waits |
| `hardware/` · `onboarding/` | Rev R bench rig (`rev-r-rig/`), specs, checklists, kicad-cli export scripts; school onboarding templates, `validate.py`, quick cards (`en`/`gu`/`hi`) |
| `backend/` `frontend/` `mobile/` `firmware/` `infra/` `tools/` `AGENTS.md` `.agents/` | application code, configs, simulator, `agy` CLI launcher, and Antigravity multi-agent setup |

## Needed from outside the code
Registrations in `docs/15` (D-U-N-S → Apple/Google organization accounts; Firebase + APNs key; Maps keys; DLT entity, header and templates + SMS provider; M2MSP registration → IoT SIM contract; DNS) · KSV tracker vendor API docs/credentials (`M8R.1`) · Rev R PCB supplier design & quotes (`M8R.7`) · ThinkEdge SE100 server (`M9.1`) · lawyer review of agreement, DPA and privacy notice (`L1`) · schools signed through `onboarding/`.
