---
name: simulate
description: "Run or author tools/simulator MQTT virtual-bus scenarios (Rev R door/cabin/empty-bus UHF reconciliation and v1 regression scenarios) and verify two-school database outcomes."
---
# Virtual Bus MQTT Simulator (`/simulate`)

Best run in **`agy` CLI** (`jr-test-sim` on `Helium` or `sr-backend-go` on `Neon`).

- **Dry-Run (No DB/Broker)**: `cd tools/simulator && go run ./cmd/sim --scenario <name> --dry-run`
- **Full Two-School Live Run**: Ensure `make dev-db migrate` and `make run` are up, then run `make sim SCENARIO=<name>` (or `make staging-sim` against staging demo school).
- **Rev R Scenarios (`"rev_r": true`, `tools/simulator/scenarios/rev-r-*.json`)**:
  - Simulates a fix-less, photo-less, SOS-less UHF unit sending `STOPPED`/`MOVING`, `DOOR` (`dir`: `in`/`out`, `missed: true`, `ghost: true`), cabin `SCAN` (20 s after departure, delta against `pv`), campus departure scans, and 2 + 10 min post-`IGN_OFF` empty-bus scans.
  - Verifies reconciled boardings (`method: door|scan`, `flagged`), guardian pushes, `left_on_bus` (`M8R.13`) / `not_on_bus` (`M8R.14`) alerts, unit online/offline presence (`M8R.12`), zero `seq` gaps across offline journal replays, and strict two-school isolation.
- Keep legacy `TAP` scenarios (`morning-route`, `offline-replay`, `unit-trip`, `alerts-route`, `not-dropped`) green as v1 additive regression tests. Every ingest/alert change adds or updates a scenario. End with `### Next Step`.
