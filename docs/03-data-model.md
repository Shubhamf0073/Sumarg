# 03 — Data model

Authoritative DDL: **`docs/schema.sql`** — 44 tables (incl. the partitioned `positions`), forced RLS on the 34 that
hold tenant data. Baseline migration `backend/migrations/00001_init.sql` = schema.sql verbatim; isolation tests
(`go test -tags integration ./platform/db`) pass on it with two schools.

## 1. Entities

```
tenants (school org) ─┬─ tenant_settings
                      ├─ campuses ─┬─ users (owner, admin, transport_manager, driver, attendant) ── crew
                      │            ├─ vehicles ── bus_units (our hardware; tenant_id null = Previa stock)
                      │            ├─ routes ── stops
                      │            └─ students ─┬─ rfid_cards
                      │                         └─ student_guardians ── guardians (parents)
                      ├─ trips ─┬─ trip_stops · inspections · boardings (+ files: photos)
                      │         └─ positions (daily partitions) · vehicle_live (latest) · unit_events (every unit event)
                      ├─ alerts · incidents · notifications (outbox) · announcements · requests · absences
                      ├─ sessions · otp_challenges · push_tokens · files · audit_log
                      └─ subscriptions · platform_invoices · agent_commissions        (platform-managed)
platform: platform_users/passkeys/enrolments/sessions/audit_log · agents · platform_counters · firmware_releases ·
          unit_commands · system_state
```

## 2. Isolation layers
1. RLS forced on every tenant table and the `positions` parent (partitions are reached only through the parent;
   sf_app has no grant on partitions).
2. Composite FKs: a boarding can't point at another school's trip, student, photo or unit.
3. `bus_units` is shared inventory: sf_app can only SELECT rows allocated to its tenant; ingest (sf_platform) writes.
4. Parent scope on top of RLS: `student_guardians` decides which students, routes and trips a guardian may see.
5. Ingest never trusts the topic's tenant key; tenant and vehicle come from `bus_units`.
6. Exception to composite FKs: `unit_events.unit_id` has no FK (a `bus_units` row moves to other schools; the
   school's events stay). Ingest writes it from `bus_units` only.

## 3. Volumes (per school, 30 buses, 750 transport students)
| Table | Per day | Kept |
|---|---|---|
| positions | ≈ 45,000 rows once `M8R.2` tracker-vendor GPS is live (30 buses × 4 h × 360/h); 0 from Rev R units | 30 days (daily partitions) |
| boardings | ≈ 3,000 | package + 1 year |
| files (photos) | Incident photos only (negligible — Rev R has no boarding photos, `docs/02 A33`) | 30 days |
| notifications | ≈ 6,000 | 90 days (worker deletes sent rows older than 90 days — platform role) |
At 30 schools: positions ≈ 1.35 M rows/day (~40 M kept once `M8R.2` is live); without boarding photos, file storage is
small (incident photos only, `docs/06 §7`, `docs/10 §6`).

## 4. Derived values
- `vehicle_live`: written by ingest ≤ every 30 s; the API serves live data from memory (`internal/shared/live.Map`,
  fed by `NOTIFY sf_live`, payload `live.Notice`), each school warmed from `vehicle_live` by its first live request
  after the api's LISTEN (re)starts (sf_app, RLS).
- `unit_rejects` (platform-only): unit messages ingest refused (schema, wrong `did`, oversized status), kept raw so a
  fixed parser can replay them — a refused batch may hold taps or SOS (invariant 5). ≤ 60 per unit per hour; beyond
  that the PUBACK is withheld and they stay in the unit's journal. Also, until M3.4, valid batches holding
  TAP/SOS/TRIP_* events (reason `pending_events`, ≤ 200 per unit per hour, replayed by M3.4). Purged with the unit's school's
  positions (held tap photos: its photos), and when the unit leaves that school (M3.7).
- `stops.learned_offset_s`: recomputed nightly from `trip_stops` (median of last 10 arrivals, NULL until 3; docs/05 §5).
- `trip_stops`: written by ingest from the running trip's fixes (arrival/departure, first wins) and marked `skipped`
  after the trip completes; read by the parent/crew live views for `next_stop` / `eta_my_stop` (M4.2b).
- `trips.path`: simplified polyline written at trip end (Douglas-Peucker, 10 m), kept after positions expire.
- `trips`: at most one `started` trip per bus (`trips_one_running`); `started_by`/`ended_by` say who
  (`driver_app`/`unit`/`auto`/`admin`); `inspection_ok` follows the driver's latest inspection and
  `inspection_override_*` records the school letting a failed one start (docs/05 §1).
- Tenants carry `onboarding_stage` / `go_live_on` for the `/admin` onboarding board (onboarding/README.md) and
  `is_demo` (the demo school: no SMS/push to real numbers, never invoiced, no commission).
- `agent_commissions.package_no`: 1 = first package, 2+ = renewals; one row per paid invoice (docs/10 §5).
- Billable students: count of active students with transport and an active card, sampled daily by the worker into
  `system_state` for invoices.
