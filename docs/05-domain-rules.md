# 05 — Domain rules

## 1. Trips
- Trips are created by the worker at 00:30 IST (and when the worker starts, to make up a missed run) for every
  active `regular` route with a vehicle, on an active campus, of every school that isn't cancelled, on school days.
  One trip per route per day (`UNIQUE (route, date)`, so a second run adds nothing and a cancelled trip stays
  cancelled). The trip takes the route's vehicle, driver and attendant and the unit installed on that vehicle.
  `half_day` and `activity` routes get no automatic trips — trips for them are added by hand on the Trips page
  (`transport`), today up to 30 days ahead, for any active route with a vehicle (a regular one too, e.g. on a day the
  job skipped); weekdays and holidays don't apply to a hand-added trip. It takes the route's vehicle, crew and unit
  when it is added (a later route change doesn't reach it: cancel and add again). Adding a trip for a route and day
  whose trip was cancelled brings that trip back (`scheduled`, current vehicle/crew/unit). A route added or switched
  on during the day gets its first automatic trip on the next school day.
- Cancel (Trips page, `transport`): only a `scheduled` trip, with a reason (1–200 chars, stored in `cancel_reason`;
  a holiday stores `holiday`). A started trip is ended, not cancelled. Every cancel (by hand or by a holiday) queues `trip_cancelled`
  for the riders' guardians in the same transaction (§6), except a cancel ticked "replaced" (a half-day/activity
  bus takes those children; staff tell parents the new time themselves); bringing a trip back sends nothing.
- School days (calendar, `GET /school/calendar`): the school's weekdays (`tenant_settings.school_days`, ISO, default
  Mon–Fri; a school open on Saturdays adds 6) minus the holidays the owner/admin enters (school-wide, one per date,
  today up to 400 days ahead). A holiday added for today cancels today's trips that haven't started; removing a
  holiday never brings cancelled trips back. Changing the weekdays applies from the next run.
- Start: driver app (after inspection; failed inspection → alert, trip can still start with admin override), the
  school on the Trips page (`transport`, M8R.16), or the unit (`geo` rule, docs/14 §4; Rev R sends none). End: driver
  app, the school, unit, or auto (docs/14 §4). Times are stored in UTC, shown in IST.
  Rules (M4.2a, human decisions 2026-12-08):
  - Only the trip's **driver** inspects, starts and ends it in the app (the attendant can't). Inspection: seven
    checks ok/fail on today's scheduled trip; the latest counts; a failure raises the trip's `inspection_failed`
    alert (a passing re-check resolves it). The app start needs a passed inspection or the school's override
    (`transport`, with a reason; resolves the alert). Any new inspection ends the override, and a new failure
    reopens the alert: the school decides again (human decision 2026-12-08, after the security review). The **unit's** `TRIP_START` is never gated: the bus is
    already moving with children on it.
  - **Automatic trip start** (M8R.26; human decisions 2026-12-18 V21, 2026-12-26 V37): if nobody started today's
    scheduled trip, the server starts it (`started_by` `auto`, not gated on `inspection_failed`) once its
    `planned_start` has arrived (up to `+2 h`, and no newer non-cancelled trip window on the same bus is active at
    `planned_start − 30 min`) and the bus has a qualifying Rev R active-school card read (`DOOR` or non-`empty`
    `SCAN` matching an issued `rfid_cards` UID; v1 `TAP` units keep `TRIP_START`, and unknown cards, 0-card scans, and
    `empty` scans never start a trip) in
    `[planned_start − 30 min, planned_start + 2 h]`. Evaluated in a `StoreEvents` pre-pass before any boarding/alert
    lock (`trips row → space 2 → 1 → 3 → 4`; `started_at` = the read's time) and in ingest's `TripFollowUp` every 10 s
    (`started_at` = `GREATEST(planned_start, first_read_at)`). Reads in an upcoming trip's pre-start window
    `[planned_start − 30 min, planned_start)` also auto-end an older still-running trip on the bus (`ended_by` `auto`).
    Runs under `locks.BusTrips` (after locking the scheduled trip row), refreshing `trips.unit_id` to the currently
    installed unit, auto-ending any older still-running trip on the bus (`ended_by` `auto`), queuing unit `TRIP_START`
    and `trip_started` pushes (and `arrived_school` if a position matches).
  - **Automatic trip end** (M8R.29; human decisions 2026-12-18 V37, 2026-12-26 V37): a running trip ends
    automatically (`ended_by` `auto`, `ended_at` = `GREATEST(started_at, scan_at, fix_at)` clamped `<= now`) under
    `locks.BusTrips` (taken before locking the running trip row, preserving `Row(T_scheduled) → BusTrips →
    Row(T_started)`) when an unbroken known 0-card cabin scan (`SCAN` `why` `stop` or `empty`, `scan_cards = '{}'`,
    excluding unattached `empty` scans whose preceding `IGN_OFF` occurred before `started_at`, after settling pending
    door reads and rechecking pre-start `no_trip` reads; an ending `empty` scan links `trip_id`) pairs with an
    unbroken per-crew in-campus `trip_crew_positions` visit from the trip's currently assigned, active driver or
    attendant (`<= geofence_m`, no newer fix outside `geofence_m` for that crew member, not contradicted by another
    active assigned crew member's latest fix outside `geofence_m + 100 m` at/after campus entry, `scan_at <=
    fix_latest + 10 min`), once the trip has departed/operated (`from_school`: prior fix by that crew member outside
    `geofence_m + 100 m` and no rider's latest non-voided boarding is `board`; `to_school`: a non-voided boarding —
    with no boarding after campus entry when that phone never left campus, and requiring prior departure + campus
    entry after latest boarding if a cardless manual rider is on board — or a prior fix by that crew member outside
    `geofence_m + 100 m`; a scan older than `fix_onset − 10 min` also requires no rider's latest non-voided boarding
    to be `board`). Evaluated in a post-commit transaction after `StoreEvents` stores a
    0-card scan and in ingest's `TripFollowUp` (woken on `sf_trips` when `POST /api/crew/trips/{id}/positions` stores
    an in-geofence fix), queuing unit `TRIP_END` and `arrived_school` pushes (using the campus fix); trips without
    phone GPS or parked off-campus still end in the 00:30 IST stale sweep.
  - The **school** (Trips page, `transport`; human decisions 2026-12-18 V21, 2026-12-21) starts today's scheduled
    trip or ends a started one (any day's) with the page's version, `started_by` / `ended_by admin`, under the
    driver's rules below (one running trip per bus — the user confirms ending it —, the trip pushes, the unit's
    commands). No inspection yet doesn't stop it (on Rev R the driver may not use the app); a **failed** one not
    yet allowed does: the user allows it first (the override above, with its reason). A campus-scoped user whose
    bus is running another campus's trip gets 409 `trip_running_elsewhere` (the route isn't named; no confirm ends
    it): an all-campus user or that trip's driver ends it (M8R.16a).
  - A bus runs **one trip at a time** (`trips_one_running`). An app start while another trip runs on the bus asks
    the driver first (409 `trip_running`); once confirmed, the running trip is completed (`ended_by auto`). A unit
    `TRIP_START` ends the running trip at the event's time (auto) if that trip started before it; else it is ignored.
  - The unit's `TRIP_START` / `TRIP_END` act only on its own bus's trip of the event's IST day or the day before,
    at the event's time (start: a `scheduled` trip; end: the `started` one, not before it started); anything else
    is stored as `ignored`. The server decides; the unit's event is a hint.
  - A trip started or ended in the app or the portal (or auto) makes ingest queue `TRIP_START` / `TRIP_END` for the bus's unit,
    once per trip, valid 10 min (the retained config carries the running trip for a unit that missed it).
  - The worker (00:30 IST) completes trips of earlier days left running (`ended_by auto`) at the bus's last moving
    fix on the trip (≥ 5 km/h), or at their start without one.
- Late start: not started 10 min after `planned_start` → `late_start` alert. Delay: ETA at the next stop later than
  plan by ≥ `delay_alert_minutes` → `delay` alert + parent push for the remaining stops (once per trip per stop).
  As built (M4.3b, worker every minute; human decisions 2026-12-16): `late_start` is **high** (staff pushed — a bus
  that never leaves the depot must reach someone's phone), one per trip, at planned start + 10 min, for a scheduled
  trip of today that existed by then (a trip added by hand for a time already past isn't late); once the trip starts,
  `started_at` goes into its details. **Delay** is judged only on a started trip whose bus's live position is on it and
  under 2 min old (a unit replaying its backlog isn't taken for a late bus): the plan of a stop is the route's planned
  start + its offset (learned, else planned — the same offset the ETA uses, so a route's habitual pace isn't a delay);
  the ETA is §5's. When the next stop not reached yet is late by ≥ `delay_alert_minutes`, the trip's one `delay` alert
  (normal) is raised or its details follow that stop (`stop_id`, `late_min`, `eta`, `planned`), and every stop ahead
  that late queues one parent `delay` row per trip, stop and guardian (dedupe `delay:<trip>:<stop>:<guardian>`) — to
  the linked guardians of the active transport students who get on/off there on this route, not absent that day.

## 2. Roles and permissions

| Permission (code name) | owner | admin | transport_manager | driver | attendant | parent |
|---|---|---|---|---|---|---|
| School settings, campuses, users, package view (`settings`) | ✓ | ✓ | — | — | — | — |
| Buses, routes, stops, students, cards, guardians (`transport`) | ✓ | ✓ | campus | — | — | — |
| Live board, alerts, absences, requests (`live`) | ✓ | ✓ | campus | — | — | — |
| Own trips: start/end, inspection, manual mark, SOS, incidents (`crew_trips`) | — | — | — | assigned | assigned | — |
| Children's live bus, notifications, absence, requests (`children`) | — | — | — | — | — | own children |
| Reports, audit (`reports`) | ✓ | ✓ | campus | — | — | — |
| Alerts inbox in the staff app: list, acknowledge, resolve (`staff_alerts`) | ✓ | ✓ | campus | — | — | — |

Each permission is used from one client: `settings`, `transport`, `live`, `reports` from the portal (`web`),
`crew_trips` from the driver app, `children` from the parent app and `staff_alerts` from the staff app (M8R.27,
human decision 2026-12-21: a staff phone reaches the alerts inbox only, not all of `live` — the live board, absences
and parents' requests stay on the portal). The code names are what `internal/tenant/perms` checks and what `GET /api/me` returns in `permissions` (the portal
hides menu items with it; the API is what enforces). A permission the role lacks → 403 `forbidden`.

Campus-scoped users (`users.campus_id` set, whatever the role) see only their campus (`scope`): another campus's
row → 404, as if it didn't exist. Campuses are listed for anyone with `settings` or `transport` (a campus user sees
only their own); only an all-campus `settings` user adds or edits campuses. A campus is never deleted: it is
deactivated, and only while no active user, vehicle, route or student is on it (409 `campus_in_use`).
Nothing is attached to an inactive campus (409 `campus_inactive`): a write that puts a row on a campus first locks
the campus row `FOR SHARE` and reads `is_active`, so it serialises with a deactivation racing it (whichever goes
second sees the other). Vehicles are managed by `transport` (a campus user on their own campus only); a vehicle is
never deleted — status `active` / `off_road` / `retired` (retired can be undone); document expiries (fitness,
insurance, permit, PUC) are dates the portal flags as expired / due within 30 days (IST).
Crew compliance records (`crew`, at most one per driver/attendant user) are managed by `transport`; the record is on
its user's campus (a crew user with no campus is reached only by all-campus users). `kind` is the user's role and
follows a driver ↔ attendant change in the same transaction; a driver needs a licence number and expiry (an
attendant made a driver without one → 422 `licence_required`). Never deleted — status `active` / `on_leave` /
`left`; the licence expiry is flagged like a vehicle document. The photo comes with file uploads (later).
A crew user can exist with no record (a new login doesn't make one): the portal lists them as "no record". Nothing
blocks such a driver yet — whether assigning to a route or starting a trip needs an active record with a
valid licence is decided in M2.1/M3 (docs/09).
Users (staff and crew) are managed by `settings` (owner, admin; a campus-scoped admin only on their campus).
Rank owner > admin > transport_manager > driver/attendant: nobody makes or edits a user above their own role (so
only an owner makes, edits or demotes an owner; an admin may manage admins — accepted: an admin who issues
another admin a set-password link sees it and could take that login over; `user.password_link_issued` is audited). Nobody changes their own role, campus
or active state. An owner covers every campus. A user stays in their family (portal roles ↔ crew → 422; add a new
user). The last active owner can't be demoted or deactivated (409 `last_owner`; the active owners are locked
`FOR UPDATE` first, so two owners demoting each other at once can't both succeed). Users are never deleted:
deactivation ends their sessions and spends their links in the same transaction.
Parent access is always through `student_guardians`; any id outside the guardian's children → 404.
Reports and audit (M6.2, human decision 2026-12-18): a campus user's reports hold their campus's rows; their audit
trail shows only entries made by users of their campus (`audit_log` has no campus column; entries by all-campus
staff, guardians and Previa support are seen by all-campus users only). A student's data export (a parent's rights
request, docs/07 §3) needs `reports` and is itself audited (`student.exported`).

## 3. Attendance (boardings)
**Rev R (human decision 2026-12-18, docs/02 A33; rows 1–6 built in M8R.4, the empty-bus alert and campus lists in M8R.13, row 7 in M8R.14):**
no taps. The unit watches the door at stops (antennas D + C1, low power) and scans the cabin 20 s after the bus moves
off (all four antennas, 12 s). It keeps one state per card per trip (OUT / AT_DOOR / IN; a door count needs 2 reads
in 3 s or one strong read; 60 s hold-off between changes) and sends only changes plus each scan's list. The server
decides, the unit's view is a hint:

| Door event | Cabin scan after the stop | Recorded as | Told |
|---|---|---|---|
| boarded | card found | boarded at this stop | parent "boarded" at once |
| none | found, not on the last scan | boarded here, **found by scan** | parent "boarded", a minute later |
| got off | card absent | got off at this stop | parent "dropped at …" |
| none | absent once, was on the last scan | unsure: wait for the next scan | nothing yet |
| none | absent twice in a row | got off at the stop after the last sighting, **by scan** | parent "dropped", flagged |
| got off | card still found | still on board (the door read was someone else's movement) | nothing; event withdrawn |
| none | on the route list, never seen | not on the bus | transport desk at once |

Ignition off at campus or depot → empty-bus scans at 2 and 10 min; any card found = "child or card left on the bus"
alert to the attendant and the desk. At the campus the last moving scan is the "arrived with" list; leaving campus,
the first scan is the departure list against the route. Stop names come from the tracker's position (A34); until the vendor API is live there is none ("boarded" /
"dropped" without the stop), and no live map, ETA or "approaching" push for Rev R schools. Cards
never read on any scan are listed daily for the attendant. Manual marks in the driver app stay. No photo is taken.

As built (M8R.4; human decisions 2026-12-22): ingest decides on the trip running on the bus at the event (as a tap).
"On the bus" is the child's latest boarding on the trip (not voided; manual marks count), under the same per-student
lock as taps and manual marks. A `DOOR` for a child not on the bus is a board at once (`method` door, parent told;
row 1); for a child on the bus it waits as `pending` for the bus's next cabin scan, which settles it — card gone →
got off at the door's time (row 3), card found → `withdrawn` (row 6); a door read within `minRideS` of the child's
last boarding is a duplicate; a card of no student → `unknown_card` alert, no trip → `no_trip`, as a tap. Each `SCAN`'s
full set is rebuilt from scan `pv` (`unit_events.scan_cards`; if `pv` isn't on record only its `in` cards count as
found and no absence is judged; a found card of a child who already got off on this trip boards no one until a scan
whose set is known — human decision 2026-12-22, M8R.4a). On the scan's trip: found and not on the bus → board `method` scan at the bus's last
stop since the previous scan (row 2; the push goes when the scan arrives — no extra delay); on the bus, absent, and on
the previous scan (or boarded since, or no previous scan) → nothing (row 4); absent twice in a row → got off at the
bus's first stop after the child was last seen (latest scan that found them, or their board), `method` scan,
`flagged` (row 5; parent push as any got-off, the flag is for staff). A door board followed by absent scans is not
withdrawn: the absence rule applies. The **empty-bus scan** after ignition off settles pending door events too (so a
to-school trip's drops at the campus are decided ~2 min after ignition off) but boards or drops no one by itself.
A from-school trip ended before its last door reads are settled still raises `not_dropped`; the later scan records
the drop and staff check. Boardings from one scan use `source_key` `<uid>:<seq>:<student id>`.

As built (M8R.13; human decisions 2026-12-22): an **empty-bus scan** (`why` empty) that finds any card — a
student's or not — raises `left_on_bus` (high) on the bus, with the trip running at the scan or the bus's latest
trip ended in the 2 h before it (none → no trip), `student_id` when the cards are one child's, and in its details
`cards`, `student_ids`, `unknown_cards`, `scans`, `last_scan_at`, `ign_off_at`, `last_ign_off_at`. Pushed in the scan's transaction to the desk as
any high alert (§4) and to the trip's attendant, or its driver when it has none (no trip → the desk only; once trips
auto-start in M8R.26, `LeftOnBusTrip` links the alert to the auto-started trip and pushes the crew). The alert is
keyed on the ignition-off the scan follows (the bus's `IGN_OFF` in the hour before it; none on record → the scan's
own time): a later empty-bus scan of the bus while that alert is open — the same ignition-off's 10-min scan, or a
second ignition-off within an hour of the alert's — updates its details: no second alert, no second push (M8R.13a).
After it is resolved, the next scan that finds a card raises a new one. One bus's raise-or-update runs under its
advisory lock (key space 3), so concurrent scans make one alert. **Campus lists** are kept with the trip (`trip_scan_lists`, for the trip's whole
retention, not the 30 days of unit events): on a to-school trip each moving scan becomes its "arrived with" list,
replaced by a later one (so it ends as the last before the trip ended; a partial scan never replaces a full one); on a from-school trip each campus scan
(`camp` at boarding and once most riders are read, `dep` moving off) is a row of its departure list. Campus scans
read before the trip started (no trip yet) join it when it starts — the trip follow-up, within the trip's window as
for `no_trip` taps (30 min before the route's planned start) — as list rows only, boarding no one; the scan event then carries the trip (M8R.13a), but scans from before the
trip's start are never its "previous scan" or a sighting for the absence rules (human decision 2026-12-23). Students are the
cards' holders at the scan's time; a scan whose full set isn't known keeps only its new cards (`known` false). The
portal's trip detail shows each list with the route's students not read (`GET /school/trips/{id}/scans`).

As built (M8R.14; human decisions 2026-12-25, docs/09 V22): **not on the bus** (`trip_not_boarded`, distinct from
parent-declared `absences`) records every active transport student of a trip's route who is not declared absent for
that day and direction and was not found on **any** of the school's buses for that IST service day and direction
(across non-voided `boardings`, `trip_scan_lists`, and `no_trip` card reads in `[planned_start − 30 min, judged_at +
2 h]` on buses not running an opposite-direction trip). **To-school** trips are judged in ingest's trip follow-up when
completed on their own IST service day (skipping next-day `00:30 IST` stale sweeps) only when the trip has attendance
evidence (`trip_scan_lists` with `known` or non-empty `student_ids`, a non-voided `boardings` row, or a linked
empty-bus scan / `left_on_bus` alert), so a dead unit or unknown-baseline empty scan never mass-marks a route absent.
**From-school** trips are judged both at the end of a `SCAN` batch and in the trip follow-up (after
`AttachCampusScans`) once the trip has `>= 3` `camp`/`dep` scan lists including at least one `dep` list (so parked
reboot `camp` scans never fire before departure), or a `dep` list plus a post-`dep` moving cabin scan, or ends
same-day with a `trip_scan_lists` row (`known` or non-empty `student_ids`) or non-voided `boardings`. Each trip is
stamped `trips.not_on_bus_judged_at` once judged (even when zero students are missing), so clean trips are evaluated
at most once. One `high`
`not_on_bus` alert is raised per trip (`source_key` `not_on_bus:<trip>`, `student_id` set when one student else null,
`details`: `direction`, `student_ids`, `cleared`), pushing only the campus's transport desk (owners, admins,
transport managers; count only, no child names, zero parent or crew push). A later qualifying read of a listed student
(non-`empty` `DOOR`/`TAP`/`SCAN`, including `no_trip` reads within `[planned_start − 30 min, judged_at + 4 h]` on a
bus not running an opposite-direction trip, or a driver-app manual `board`/`alight` mark) sets `cleared_at`,
`cleared_vehicle_id`, and `cleared_trip_id` on `trip_not_boarded`, moves the student from `student_ids` to `cleared`
in the alert's `details`, updates `student_id`, and auto-resolves the alert (`Read on another bus`) once no missing
students remain. Judgment and clearance serialise per school under advisory lock key space 4 (`locks.TenantNotOnBus`,
always taken after key spaces 1–3). `GET /school/trips/{id}/scans` returns `not_boarded` alongside the scan lists.

- RFID tap → server recomputes direction from the student's last boarding on the trip before the tap: none →
  `board`; less than `minRideS` (90 s, `ingest.MinRideS`) after a board **or an alight** → duplicate (stored as an
  event, no boarding — a second tap when getting off must not put the child back on the bus); an open board → `alight`;
  else `board` again. Unit's `r` is a hint only, and so is its trip id: the tap's trip is the one running on the bus
  at the tap's time (started by then, not ended before; that day or the day before); the unit's id only breaks a tie
  between such trips. No trip → the tap is stored as an event only (`no_trip`). When a trip of the bus starts (any source), its
  `no_trip` taps of the trip's IST day (or the day before) are decided again on that trip, oldest first, through
  the same rule — boarding and parent notices (late) — if they fall in the trip's window: from 30 min before the
  route's planned start (or the start, if earlier) to the trip's end, and after the bus's previous trip ended (human
  decision 2026-12-08: covers a driver who starts late). Taps before the window stay `no_trip`. The card is
  the one issued to the student at the tap's time (a replay may come after a revoke). On Rev R (M8R.26), the same
  oldest-first re-check also re-decides pre-start `no_trip` `DOOR` events and non-campus/non-`empty` `SCAN` events
  through the shared door/scan reconciliation logic (`camp`/`dep` scans stay list-only in `AttachCampusScans`).
- Each boarding stores trip, student, kind, time, nearest stop within its radius (else null = "off-stop", shown in
  amber), photo, unit, `source_key` = `<uid>:<seq>` (idempotent replays).
- Manual mark (driver app) needs a reason (card forgotten / reader fault / QR) and is audited; QR on the ID card
  encodes `<school code>:<admission no>` and is checked against the trip's roster. Human decisions 2026-12-17: the
  driver or attendant marks only a student on the running trip's roster (absent ones too), the server decides
  board/alight/duplicate by the tap rule above under the same per-student lock (the app sends no direction), and a
  manual board/alight sends parents the same push as a tap.
- Unknown card → `unknown_card` alert (normal severity) with the photo (`alerts.photo_file_id`). Every unit event
  (taps that make no boarding too) is kept in `unit_events`, once per `<uid>:<seq>`.
- Card for a student not on this route → boarding accepted (child is on the bus), `route_mismatch` shown to the
  manager — never block a child.
- End of a from-school trip: any student with `board` and no `alight` → `not_dropped` alert (high) + push to the
  transport manager; parents are not told until a human checks. As built (M4.3b; human decision 2026-12-16): one
  alert per trip and student whose latest boarding on the trip (not voided) is a board, at the trip's end, raised by
  ingest's trip follow-up whoever ended it; the push goes to every owner/admin/transport manager of the campus, as for
  any high alert (§4). A tap replayed after the trip ended doesn't undo it: staff check.
- Corrections: admin voids a boarding with a reason (row kept, `voided_at`).

## 4. Alerts
Severity: `sos` critical; `not_dropped`, `left_on_bus` (M8R.13), `not_on_bus` (M8R.14), `power_cut`, `tamper`, `route_deviation`,
`inspection_failed`, `late_start`, and `unit_offline` on a started trip high (`late_start`, `unit_offline`: human decisions 2026-12-16); others normal.
Overspeed: speed > `speed_limit_kmph` for ≥ 20 s (unit pre-filters, server confirms) — one alert per episode.
Route deviation: > 300 m from the route polyline for ≥ 2 min during a trip. Unit offline: no message for 10 min
during a trip window. Critical/high alerts push to owner/admin/transport manager; acknowledge + resolve with notes.
Resolve (M6.1; human decision 2026-12-17): from open or acknowledged, with a resolution (1–500; an open one is stamped
acknowledged too); resolved is final. Incidents: open → in progress → resolved (or open → resolved, resolution
required), resolved is final; `from_status` guards a race (409 `incident_changed`). Announcements (human decision 2026-12-17): posted by
the owner or an admin only (transport managers read them); school-wide only by an all-campus user; each pushes `announcement` to the guardians of the active students in scope.

As built (M4.3a; human decisions 2026-12-08):
- An alert whose condition clears **stays open** until staff resolve it; the clear time goes into its details
  (`ended_at` for an episode, `restored_at` for a power cut). Exception (M8R.14): a `not_on_bus` alert auto-resolves
  (`Read on another bus`) once a later read clears every student in its `student_ids`.
- **Overspeed / route deviation** (ingest, in the positions' transaction, per bus): an *episode* starts at the first
  fix over the school's `speed_limit_kmph` (fixes without a speed are skipped) / more than 300 m from the route's
  stored road path, and is confirmed — one alert, `source_key`
  `<kind>:<bus>:<start unix>`, at the start's time and place — once it has held 20 s / 2 min with no gap over 2 min
  between fixes. It goes on (details `max` km/h or metres, `last_at`) until 60 s of fixes within limits (one good fix
  doesn't end it) or 10 min without fixes; then `ended_at` = its last bad fix. Overspeed counts whenever the unit
  sends fixes on its bus; deviation only on the bus's running trip, **from the trip's start** (a start at a depot
  off the route alerts after 2 min); a trip change ends the old trip's deviation. A route with no stored path (not
  computed, or unreadable) gets **no deviation check** — straight lines between stops would put a bending road off
  the route (human decision 2026-12-08, after review). After an ingest restart an
  unended episode raised in the last 30 min goes on (no second alert); an unconfirmed one starts again.
- **`TAMPER`** → `tamper` (high) any time the unit is on a bus; **`POWER_CUT`** → `power_cut` (high) only in a trip's
  window — from 30 min before the route's planned start (or the start, if earlier) to the trip's end, a trip not
  started yet only on its own IST day — else stored only (a battery switched off at night); **`POWER_RESTORE`** sets
  `restored_at` on the bus's power cuts of the last day without one. `OVERSPEED_LOCAL` is stored only (the server
  confirms from fixes).
- **Portal bell** (M8R.28; human decisions 2026-12-21): every portal screen of a `live` user shows the open alerts of
  their scope — "unread" means open, not yet acknowledged by anyone (no per-user read marks) — 20 of them ("20+"
  beyond), high/critical first, then newest (M8R.28a), polled every 10 s, also in a background tab; acknowledge in place or open the inbox. A high/critical alert
  chimes once per tab (one short chime, not repeated; ones already open when the portal loads chime too); the SOS
  siren stays the only alarm that rings until acknowledged. Because urgent ones come first, open normal alerts can't
  push a high/critical one off the list; only beyond 20 open high/critical ones does an older one show only in the
  inbox. Read-only users see no Acknowledge.
  Browsers play sound only after a click or key press on the page (a tab that reloaded or reopened by itself counts as
  untouched), so the portal checks the sound on load and shows "Alert sounds are off — click to turn them on" in the
  top bar until then; a chime due before that plays at the first click or key press. Staff app pushes don't depend on it.
- A critical/high alert queues, in its transaction, one `alert` push (`notifications.user_id`, dedupe
  `alert:<alert id>:<user id>`) per active owner/admin/transport manager whose campus is the trip's route campus
  (else the bus's) or all; M4.4 sends them. SOS pushes its own way (urgent, repeated until acknowledged: §7).

As built (M4.3b; human decisions 2026-12-16):
- **Unit offline** (worker, every minute): the unit installed on a trip's bus has sent nothing for 10 min within the
  trip's window — from the route's planned start (or the trip's start, if earlier) to its end; a trip not started
  yet only on its own day, and only until 2 h after its planned start or until another trip of the bus starts
  (human decision 2026-12-16, after review: a skipped trip never ends, and `late_start` covers it). One
  `unit_offline` alert per trip and silence — **high** on a started trip, so staff are pushed (human decision
  2026-12-16: delay isn't judged while the unit is silent, so a human calls the driver; parents aren't told
  automatically), normal on a trip not started yet (`late_start` is the high one there) — at its start (the later of the last message and the
  window's start); heard again → `back_at` in its details; a later silence is a new alert.
- **Late start, delay** (§1) and **not dropped** (§3).
- **`inspection_failed`** queues the staff pushes in the inspection's transaction (under RLS) when it is raised and
  again each time a new failure reopens it (the school must decide again).

## 5. ETA
Per stop: `learned_offset_s` = median of the last 10 completed trips (planned offset until 3 trips exist).
ETA(next stops) = now + (learned_offset(stop) − learned_offset(last passed stop)) × slowdown factor (actual/learned
time since trip start, clamped 0.8–2.0). No external API. "Approaching" push when ETA ≤ `approach_minutes` or the bus
is within 1.5 km of the stop, once per trip per student.

As built (M4.2b):
- **Arrival/departure** (`trip_stops`, ingest, in the positions' transaction): from the running trip's fixes after its
  start. A stop is reached when a fix — or the line between two fixes ≤ 2 min and ≤ 3 km apart — comes within its
  radius (times interpolated along that line, so a bus passing between two fixes still counts); it is left once a
  fix is more than radius + 30 m away (departure = the last time it was within the radius). Stops are reached in
  route order: only the first stop not yet reached after the last one reached, or one of the next 3 (a loop route's
  last stop beside its first, or a later stop on the same road, isn't taken early); a stop further on also counts
  once the trip has run half its offset (learned, else planned; > 0), so a detour past more stops doesn't end
  detection for the trip (human decision 2026-12-08). The first arrival and departure
  count; a second visit changes nothing. Only the trip's own route's active stops, within the trip's time. Limits
  (Phase 1): fixes not newer than the last one seen for the trip (a late, out-of-order journal batch) aren't looked
  at for stops; after an ingest restart a bus already at a stop departs at its recorded arrival time.
- **Skipped**: once a trip is completed (by the app, the unit or auto), its active stops never reached are marked
  `skipped` (ingest trip follow-up).
- **Learned offset** (worker, nightly after the trip run): median of arrival − trip start over the stop's last 10
  arrivals on completed trips of the last 60 days; NULL (planned offset applies) until 3 exist.
- **ETA** (`internal/shared/eta`; human decision 2026-12-08: counted from the arrival at the last stop reached, not
  from now, so it counts down between stops): the reference is the last stop reached in route order (else the trip start, offset
  0): ETA(s) = arrival(ref) + (offset(s) − offset(ref)) × factor, factor = (arrival(ref) − start) / offset(ref)
  clamped 0.8–2.0 (1 without one), never earlier than now (so before the first stop a late-started trip shows "now"
  for stops whose offset has already passed). Unreached stops before the reference are behind the bus.
  `next_stop` = the stop the bus is at (reached, not left) or the first one ahead; `eta_my_stop` = the earliest ETA
  among the stops ahead where one of the guardian's children gets on/off on this route (null when all are behind).
- The "approaching" push and the `delay` alert (§1) use this ETA from M4.4 / M4.3.
- **Approaching** (M4.4, worker every minute, with the delay check: only while the bus's live position is on the trip and
  < 2 min old): a stop not reached yet whose ETA is within `approach_minutes`, or — for the next stop not reached yet
  only (human decision 2026-12-16, after review: a loop route's later stop beside the start isn't "near") — that the
  bus is within 1.5 km of (equirectangular distance), queues one 'approaching' row per trip, stop and guardian ("about N min" = the ETA
  rounded up, at least 1) for the linked guardians of the active transport students who get on/off there, not absent,
  if `notify_approach`. A student has one stop per direction, so this is at most once per trip per student; a
  guardian with two children at one stop gets one push.

## 6. Notifications to parents
| Event | When | Text (en) |
|---|---|---|
| trip_started | trip starts (from-school: when the child boards) | "Bus 12 (R-03) has started" |
| approaching | §5 | "Bus 12 is about 5 min from Maple Street" |
| boarded / alighted | boarding row | "Aarav boarded Bus 12 at 7:42" / "Aarav got off at Maple Street at 2:51" |
| arrived_school | to-school trip ends in campus geofence | "Bus 12 reached school at 8:05" |
| delay | §1 | "Bus 12 is running ~12 min late" |
| absence_ack | parent marked absent — to every active guardian of the child (M5.1b) | "Noted: Aarav won't travel on 21 Nov" (to/from school: "won't take the bus to school / home on 21 Nov") |
| trip_cancelled | a scheduled trip is cancelled (Trips page, unless ticked "replaced", or a holiday for the day) — to the guardians (active links) of the active transport students on that route in its direction, once per guardian per trip; a trip brought back and cancelled again sends nothing more | "Bus 12 (R-03) won't run today: Bus breakdown" / "… on 3 Dec: school holiday" |
Language per guardian (en/gu/hi). Delivered via FCM; dedupe key per event+guardian; late updates (> 10 min old)
say "(delayed update)". SMS only if `sms_fallback` and the guardian has no push token (costs, docs/10). Rows are queued as `push` with
English text and the facts in `data`; the sender (M4.4) renders the guardian's language and picks push, SMS fallback or skip.

Trip pushes (M4.4b, queued in the trip change's or the boarding's transaction; human decisions 2026-12-16):
- `trip_started`, **to-school**: when the trip starts (app or unit), to the linked guardians of the route's riders
  (active transport students on it in its direction) not marked absent that day. **From-school**: in the transaction
  of the child's `board` on the running trip (a tap at school before the start becomes a boarding when the trip
  starts, so it is sent then) to that child's guardians; a trip already ended sends nothing. Once per trip per
  guardian (dedupe `trip_started:<trip>:<guardian>`); `data.at` = the start (to-school) or the board (from-school).
- `arrived_school`: when a to-school trip ends — app, unit, or auto when a new start ends it; not the 00:30 end of
  trips left running — with the bus inside its campus's `geofence_m`. The bus is where the unit's `TRIP_END` (or the
  new `TRIP_START`) puts it, else its last fix in the 10 min before the end; no position → no push. To the guardians
  of the children who boarded it (a board not voided), once per trip; the time shown is the trip's end.
- Both always on (no school setting); gu/hi rendered from `data` like the others.

Sender (M4.4, worker, every 2 s; human decision 2026-12-16: iOS registers an **FCM** token like Android — the app adds
the Firebase iOS messaging SDK in M5.3 — so FCM HTTP v1 is the only sender path, A10):
- A 'push' row goes to every valid token of the recipient's **live** app sessions (the newest 10): a guardian's
  parent-app sessions, a staff user's app sessions; not revoked, not expired, not read-only (M1.3a). If one device got
  it, it is `sent`. Title/body are cut to 200/1000 characters (FCM's 4 KB limit).
- Text: English rows keep the queued text; gu/hi are rendered from `data` (boarded, alighted, delay, approaching,
  trip_cancelled, trip_started, arrived_school), falling back to English if a fact is missing. Staff pushes (`alert`) are English (users have no
  language). An event older than 10 min when sent (`data.at`, else queued time) ends "(delayed update)".
- Payload: title/body + `data` = `event`, `notification_id` and the deep link's `screen` and ids only (no names).
  Android channels `trip` (default), `alerts` (staff), `sos` (high, sound) — the app creates them (M5.3); iOS
  `interruption-level` time-sensitive for SOS only.
- No live token, or the guardian's app switched off / the user inactive → `skipped` with the reason (the SMS fallback
  needs a DLT template per event, none exists yet — docs/08 follow-up). FCM `UNREGISTERED`, `SENDER_ID_MISMATCH`, or
  `INVALID_ARGUMENT` whose field violation is `message.token` → that token gets `invalid_at` (an old APNs token from
  before M5.3 ends here); an `INVALID_ARGUMENT` about anything else is our message's fault and never retires a token,
  nor does a 404 without an FCM error code (a wrong project). The sender not authorised (Google's token endpoint
  refusing or unreachable, FCM 401 / `THIRD_PARTY_AUTH_ERROR`) → the row comes back in 2 min **without counting a try**
  and an error is logged (human decision 2026-12-16, after review). Any other failure retries after 30 s → 2 min →
  10 min; the 4th failed try is `failed`. Delivery is at least once: a crash between FCM's answer and the row's
  settle sends it again after the 3 min lease.

## 7. SOS
**Phase 1 has no SOS (human decision 2026-12-18, docs/02 A34):** Rev R units have no SOS buttons, tracker SOS is not
used, and the crew app's SOS button and the portal's SOS siren are hidden for every school (`features.sos` from `GET /api/me` is false:
config `SOS_ENABLED`, M8R.11), and the server refuses `POST /crew/sos` with 403 `sos_disabled` (config
`SOS_ENABLED`, default false) so an older app build can't raise one; a unit `SOS` event is still stored in `unit_events` (result `ignored`,
never lost) but raises no alert and no push. The rules below describe the code
as built (M4.5) and stay dormant until SOS comes back.

Unit button or driver app → `sos` alert (critical) with live location; push + portal siren to owner, admins and the
campus's transport managers; repeats every 60 s until acknowledged. Clear: key switch at the unit, or by an admin
(command `SOS_CLEAR`). Parents are not notified automatically (a human decides what to tell them).

As built (M4.5; human decisions 2026-12-16):
- **Raise:** the unit's `SOS` event (ingest, at the event's time and fix) or `POST /crew/sos` from the driver app —
  the trip's driver **or attendant**, on a trip of theirs dated today (IST) or still running (a given `trip_id`
  otherwise → 404; none given → their running trip, else today's whose planned start is nearest; none at all → an
  alert without trip or bus, seen and pushed only to all-campus staff). Position: the phone's, else the bus's last
  fix (`details.position` = `app`/`bus`, `pos_at`), else none. Once per `Idempotency-Key` per user.
- **Push:** in the raising transaction, one urgent `sos` push (Android channel `sos`) per active owner/admin/
  transport manager who sees the alert's campus (the trip's route campus, else the bus's). The worker's minute
  clock pushes the same staff again ("SOS — not acknowledged") once the last round is ≥ 55 s old, while the alert
  is `open` — **no cap**; `details.pushed_at`/`pushes` count the rounds (dedupe `sos:<alert>:<user>:<round>`).
- **Siren:** every portal screen of a `live` user polls the open SOS alerts of their scope every 10 s and, while
  any is listed, shows a full-screen alarm with a Web Audio siren (the browser needs one click on the page before
  it plays) and **Acknowledge**; acknowledging (`POST /school/alerts/{id}/acknowledge`) stops the siren and the
  repeats for everyone.
- **Clear at the unit** (`SOS_CLEAR`, key switch) records `cleared_at`/`cleared_by` on the bus's unit SOS alerts of
  the last day; the alert **stays open and keeps ringing** until a human acknowledges (a driver under duress can't
  silence it).
- **Clear from the portal** (M6.1; human decision 2026-12-17): a `live` user asks the bus's installed unit to clear
  a unit SOS (`POST /school/alerts/{id}/clear-unit` → `details.clear_requested_at/by`); ingest queues one `SOS_CLEAR`
  command for it within ~10 s (expiring 10 min after the request) and the unit's `SOS_CLEAR` event records
  `cleared_at` as above. Clearing does **not** acknowledge: only Acknowledge stops the siren and the repeats.
- **Open (decide before the first school):** owners, admins and transport managers can't sign in to the app, so they
  have no push tokens and every staff push (SOS and other alerts) is skipped "no live push token" — today the portal
  siren is the only alarm, and only in an open tab. Options: SOS SMS/voice fallback to staff (needs a DLT template)
  or staff sign-in in the app (M5).

## 8. Absences and requests
Absence for a date/direction (until 06:00 for morning, 12:00 for afternoon, configurable later): the student is
greyed in the driver's list; a tap still records a boarding. Parent rules (human decisions 2026-12-17): today up to
30 days ahead; today's to-school or both-ways absence only before 06:00, from-school before 12:00 IST (a past day
never); cancelling follows the same cutoff; no two absences overlap (same direction, or either is both-ways); each
new absence pushes `absence_ack` to every active guardian of the child. Requests (stop change, pickup person,
contact, other) → a `live` user approves or rejects with a response (rejecting needs one); every active guardian of
the child gets a `request_update` push; audited. Approving changes nothing by itself (human decision 2026-12-17):
staff make the change on the student or guardian by hand. One open request per child per kind,
whichever guardian sent it; every guardian of the child sees the child's requests (sender by name).

Student self-absence (M8R.33, docs/02 A40; human decision 2026-12-27):
- Gated behind **both** `tenant_settings.student_login_enabled` and `tenant_settings.student_self_absence` (both default
  `false` so K-12 primary schools stay guardian-only until explicitly turned on).
- Follows the exact same date window (`today .. today + 30 days` IST), `06:00` morning / `12:00` afternoon IST cutoff,
  and non-overlapping direction rule as parent absences. Recorded with `absences.by_student = true` and
  `guardian_id = NULL`.
- Cancel boundary: a student may cancel only their own student-marked absence (`by_student = true`); attempting to
  cancel a parent-marked absence returns `409 parent_marked_absence`. Guardians and transport staff may cancel either.
- Co-notification: creating or cancelling a student self-absence atomically queues localized (`en`/`gu`/`hi`)
  attribution pushes (`"(marked by student)"`) to every active linked guardian of that student in the same transaction.

## 9. Retention (docs/07 §3)
*(Rev R, 2026-12-18: units take no boarding photos; `photo_retention_days` then covers incident photos only.)*
Boarding photos `photo_retention_days` (default 30; a shortened setting applies to photos already kept); raw
positions and unit events `position_retention_days` (default 30; daily partitions dropped after the longest school's
setting, each school's older rows deleted hourly by the worker); `unit_rejects` with the unit's school, and at once
when the unit leaves it; trip paths, boardings, alerts kept for the package term + 1 year; `left` students anonymised 1 year after
`left_on` (name → "Former student #id", photo deleted, cards revoked). Parent-login OTP challenges (mobile, IP) and
settled code-SMS rows are deleted by the worker after 24 h (the sealed code is wiped as soon as the SMS settles).

## 10. Sessions and login
- Portal: school code + mobile + password, `__Host-sf_sid` cookie `<tenant_id>.<token>`, SameSite=Strict, idle 12 h,
  absolute 7 days, CSRF double-submit + Origin *(Cargo)*.
- Apps: `Authorization: Bearer <tenant_id>.<token>`; 90-day session bound to `install_id`, renewed on use; one
  active driver session per user (a new phone logs out the old one).
- Staff app (M8R.27, docs/02 A36): owners, admins and transport managers sign in to the same app with their portal
  password (`/auth/app/password`) → client `staff_app`, bound to `install_id` like crew, one per user, **7 days from
  sign-in, not renewed** (the portal's absolute end; human decision 2026-12-21 — no pushes after it ends until they
  sign in again). Backoff and the daily cap are the portal's (one count per user); a known device is an install that
  has had a staff app session. A password an admin set (`must_change_secret`) gets no app session (403
  `secret_change_required` after it verifies) and a live one reaches only `/me` and logout: it is changed on the
  portal. A reset, a password change or deactivation ends the staff app session with the others.
- Parent OTP: 6 digits, 5 min, max 5 attempts, max 3 OTPs per mobile per hour and 10 SMS per school per minute —
  **60 per minute in the launch window** (school not live yet, or `go_live_on` within the last 14 days, IST), when
  every parent signs in at once. SMS only ever go to invited numbers, so the school limit caps cost, not toll fraud.
  Same response and the same work for unknown mobiles (no oracle) — only invited guardians receive an SMS; the one
  residual difference is the outbox insert in the same commit. Verify is identical for every mobile until the code
  matches. School codes are not secret (printed on invites and QR codes), so an unknown code may answer faster.
- Push tokens: at most 20 registrations per session per hour (429), so one session can't fill `push_tokens`.
- Driver PIN: 6 digits, exponential backoff after 5 failures, reset by an admin.
- Backoff (passwords and PINs) is per school code + mobile + client address (IPv6: its /64), so an attacker's
  failures slow down only their own address: from the 5th failure the next try waits 30 s, doubling to 15 min, and
  one address gets at most 10 failures a day per mobile; during backoff even the right secret gets the same 401.
  Unknown mobiles back off the same way (no oracle). Over every address together a user gets at most 50 failures
  per 24 h (counted in the database, survives restarts; successes don't count, but don't reset it), after which every try gets the
  same 401 until the window ends and a warning is logged (once per user per 24 h). A 6-digit PIN is then one chance
  in 20,000 a day. Closing the cap (5 addresses, or one IPv6 range's /64s) doesn't lock the user out of their own
  device: a **known device** — a driver install that has had a session for that user, or a portal browser holding
  the `__Host-sf_dev` cookie (HMAC-signed for school + user, 180 days, refreshed on each sign-in) — keeps trying
  past the cap at a reduced rate (from the 3rd failure 1 min, doubling to 1 h, at most 10 a day per device; in
  process). Its tries aren't counted in the database. The install id is an identifier, not a secret (sent as
  `X-Install-Id`, stored in `sessions`; never logged — the API logs route patterns, Nginx the default format): someone
  who has it gains at most ~10 PIN guesses a day per API restart (1 in 10⁶ each), still behind the per-address
  backoff — accepted; a signed app device token can replace it if that ever matters. A full in-process backoff table lets new keys through
  (fail open) and logs a warning. Per address, at most 60 sign-ins per 10 min (429). There is no
  per-school sign-in limit: it would let one attacker close a whole school's login. A cancelled school → 423 after the secret verifies; a suspended school signs in
  read-only. Login revokes any session the client presents for the same school (no fixation); a token for another
  school is left to expire — it is under that school's RLS and can't be fixed onto this one.
- Set-password links (portal staff): Previa's onboarding wizard creates the owner with an unusable password and a
  one-time link `https://<APP_DOMAIN>/set-password#<tenant_id>.<token>` (32 random bytes; only sha256 stored in
  `user_secret_links`; 72 h; single use; a new link for the user spends the older ones). Using it sets the password
  (10–128 chars), clears the failure counters, ends every session of the user and writes `audit_log`. The link is
  shown once in /admin and handed to the person directly (their own WhatsApp/SMS), never to a group. School-issued
  links for their own staff come from Settings → Users (M1.5c), the same way: a new portal user gets an unusable
  password and a link, shown once to the owner/admin who made it.
- Crew PINs: a new driver/attendant, or a PIN reset, gets a random 6-digit PIN (crypto/rand) shown once, with
  `must_change_secret`; a reset clears the failure counters and ends the user's sessions. The app shows only the
  change-PIN screen while `must_change_secret` is set, and the server refuses that session everything but `/me`,
  `/crew/me/pin`, push-token and logout (403 `secret_change_required`): the admin saw the PIN.
- Changing one's own secret (crew PIN in the app, staff password in the portal) needs the current one. Each try is
  claimed against the user's daily sign-in cap before Argon2 and backs off per user like sign-in; a wrong current
  secret, the backoff and the cap all get the same 422. Success clears `must_change_secret` and the failure run,
  ends the user's other sessions (this one stays), spends unused set-password links, and writes `audit_log`.
- Support view: Previa support gets a 30-min read-only session (`InTenantReadOnly`), shown in the school's audit.
- Multi-institution vocabulary & 4th mobile role `student` (M8R.32–M8R.33, docs/02 A40; human decision 2026-12-27):
  - `tenants.institution_kind IN ('school','university','trust')` (default `'school'`, exposed on `GET /api/me`) adapts
    post-login UI labels (`To school` → `To campus`, `Admission no.` → `Enrollment no.`, `Class` → `Dept / Sem`) across
    `en`/`gu`/`hi` while keeping `/api/school/*` wire paths, `school_code`, and SQL enums (`to_school`, `from_school`,
    `arrived_school`, `school_days`) frozen.
  - Student OTP sign-in (`POST /api/student/auth/otp/{send,verify}`) requires all three gates:
    `tenant_settings.student_login_enabled = true`, `students.status = 'active' AND students.transport AND students.app_access`,
    and a partial-unique 10-digit Indian `students.mobile`. Challenges use `otp_challenges.scope = 'student'` (domain-separated
    HMAC from parent OTPs while sharing the per-mobile hourly SMS rate cap) and answer identically (`200` on send) for
    unknown or ineligible mobiles (no oracle). Verified sessions (`client = 'student_app'`, 90 days, install-bound)
    reach only self-scoped `/api/student/*` endpoints (`404 not_found` on any foreign student/route/trip or disabled
    switch) and are revoked immediately whenever `student_login_enabled`, `app_access`, `transport`, `status`, or
    `students.mobile` changes.

## 11. Packages and billing (Previa → school)
- Package = 12 months from `period_start`; `students_committed` × `price_per_student_paise` (GST-inclusive by
  default, docs/10). Billed **annually in advance** (option: 2 instalments) — hardware cost is recovered in year one.
- Billable students = active students with `transport = true` (and an active card) — measured monthly; if the 30-day
  average exceeds the committed number by > 5 %, a top-up invoice for the extra students prorated to the package end.
- Minimum billing per bus: 20 students × price (covers the unit, SIM and install on low-occupancy buses).
- Hardware stays Previa's property (`hardware_model = 'included'`); damage beyond wear is charged at cost.
- Suspension: unpaid 30 days after due → `past_due` banner; 45 days → `suspended` (portal read-only, parent app shows
  "service paused by school", units keep logging to the journal); data is never deleted for non-payment.

## 12. Previa invoices (GST)
GST-inclusive back-calculation exactly as Previa Cargo (`money.SplitInclusive`, `HalveTax`): taxable =
round_half_up(gross × 100/118); intra-state CGST = floor(tax/2), SGST = rest; inter-state IGST = tax. One rounding
per invoice. Numbers `PS/{FY}/{n:05}`. Agent commission is computed when an invoice is paid, on the first package
**and every renewal** (`commission_mode = 'recurring'`), one `agent_commissions` row per paid invoice with its
`package_no`; never negative; voided with a credit note (docs/10 §5).

## 13. Units
Lifecycle `stock → allocated (school) → installed (bus) → repair → retired`. One installed unit per bus. Replacing a
unit moves the bus's routes to the new uid; the old unit's open trip (if any) is closed by the server. Secrets can be
rotated by command + re-provision; a stolen unit is `retired` (connect refused). A unit replays unsent fixes from its
journal after reconnecting, so ingest bounds them by `bus_units.allocated_at` (joined its current school: earlier
fixes are refused, never handed to the new school) and `installed_at` (on its current bus: earlier fixes are kept for
the school without bus or trip). Every allocation sets `allocated_at`, every install `installed_at`; a unit returned
to stock has its journal wiped at re-provisioning.
Admin (M6.3, human decisions 2026-12-18): returning a unit to stock needs the new secret from re-provisioning; a
replaced or retired unit's running trip is ended by the server (`ended_by admin`, no "arrived" push: the children may
still be on board) and the bus's open trips from today move to the new unit (or to none). Trips and boardings keep
naming the physical unit (FK on `bus_units.id` only), so a unit can serve another school after repair. Admin commands
expire 24 h after queueing; FACTORY_RESET and retire are superadmin only. A unit's history is its
`platform_audit_log` rows (no separate table).

## 14. Route setup
Stops placed on the map (or imported); on save the server calls Google Routes once for the ordered stops →
polyline, distance, planned offsets (overridable). Max 25 stops per route in Phase 1. Students assigned to stops;
a stop with no students is skipped in ETA pushes but kept on the map.
