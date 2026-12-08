---
name: simulate
description: Run or write device-simulator scenarios (virtual buses over MQTT that drive routes, tap roster cards, press SOS, lose power or signal) and check the platform's results — boardings, pushes, alerts, live positions.
---

# Simulator (`tools/simulator`, ported from Previa Fleet in M3.6)

- Run: `make dev-db migrate`, `make run` in one terminal, then `make sim SCENARIO=<name>` (default `morning-route`).
  `--dry-run` (`cd tools/simulator && go run ./cmd/sim --scenario <name> --dry-run`) prints the unit's messages
  with no database or broker. Long runs → `test-runner` subagent.
- Scenarios: `tools/simulator/scenarios/<name>.json` (JSON, stdlib only; unknown fields refused). `route.path` is the
  polyline as waypoints, some named stops (`radius_m`, default 60), `detour: true` = driven but left out of the
  route's stored path (route deviation); `students` (card UID, stop, guardians);
  `actions` at a stop + `offset_s` within the dwell: `tap` (student), `uid` (unknown card), `sos` (+ `clear_after_s`),
  `photo` (default true); `faults`: `power_cut` / `offline` with `at_s`, `dur_s`; `expect`: `boardings` (student,
  kind, stop, in order), `tap_results`, `alerts` (kind, severity, photo), `photos`, `live`.
- Each run seeds the scenario into **two new demo schools** (`sim-<name>-a|b-<hex>`, `is_demo`, local database only,
  as sf_platform) with the same cards, retires earlier sim units (`hw_rev 'sim'`, never deleted), and starts the
  route's trip just before the timeline, which is placed in the recent past so ingest's time bounds hold.
- The unit logs in with its fresh secret, subscribes to `config`/`cmd` under `_pool`, waits for the retained config
  (roster + trip), then takes `config.tk` (docs/13 §2) and sends exactly the v1 payloads the firmware does
  (schema-checked; host tests compare event shapes with `telemetry.v1.tap.json` / `.sos.json`). Taps come from the
  roster it received; the server decides board/alight.
- Checks per school: boardings, one push per linked guardian per boarding, TAP results, alerts, filed photos, every
  position/event stored once with **no seq gap** (also after the offline replay), nothing of the unit in another
  school, and `vehicle_live` reaching the last fix. Exit 1 on any failure.
- Time is compressed: the timeline is timestamped but published as fast as the PUBACKs come, so `offline` drops the
  connection (Last Will) and replays the journal at once — it tests replay and seq order, not offline detection or
  thresholds (M3.7 / M4.3 need a real wait). Units of a run are retired when it ends; a guard refuses a non-local
  database URL (host, `host=`, fallbacks, `hostaddr`) and any database with a live (`active`, non-demo) school.
- Every change on the tap/live/alert path adds or updates a scenario.
