# 13 — Unit ↔ cloud protocol (v1)

Base: **Previa Fleet protocol v1** (`backend/platform/protocol`, schemas in `backend/platform/protocol/schemas`,
reused unchanged where possible — docs/11). The JSON Schemas win if this page disagrees with them. Change both together
with `/device-protocol` (the `protocol-guardian` review applies).

> **Rev R (human decision 2026-12-18, docs/02 A33/A34):** the unit we build has no GNSS, camera or SOS buttons and
> reads UHF cards without a tap. It will send door events (board/alight hints), after-stop cabin-scan lists (as
> changes), empty-bus scan results and stopped/moving/ignition state; it sends no GPS fixes and no photos. Position and
> stops come from the bus tracker's vendor API, not from this protocol; Phase 1 has no SOS (docs/02 A34): a unit
> `SOS` event is acked and stored (result `ignored`) but raises no alert while `SOS_ENABLED` is false. Those changes are **additive v1
> changes made in M8R.3 through `/device-protocol`** (schemas, examples, this page, firmware codec, ingest, simulator
> together — CLAUDE.md invariant 7); until then this page describes v1 as built.

## 1. Transport

- MQTT 3.1.1 over TLS 1.2+, `devices.sumarg.previasoftwares.com:8883` (provisioning value; overridable by
  `config.broker`). Keep-alive 120 s, clean session **false**, QoS 1.
- Client ID = username = unit uid (`SB-1A2B3C`, `^SB-[0-9A-F]{6}$`; also `telemetry.did` — Previa Fleet's `PV-…`
  ids are refused); password = the unit's 32-char secret (encrypted NVS).
- CA: ISRG Root X1 pinned in firmware (Let's Encrypt). Certificates rotate every 60–90 days; the root does not.
- Last Will: `…/status` `{"v":1,"online":false}`, retained, QoS 1.
- Time: `t` = Unix seconds UTC from GNSS (network time before first fix, `tq`:1).

## 2. Topics

`{tk}` = tenant key (`_pool` until allocated; the server ignores it and uses the DB), `{id}` = unit uid.

| Dir | Topic | QoS | Retained | Payload |
|---|---|---|---|---|
| ↑ | `v1/t/{tk}/d/{id}/telemetry` | 1 | no | `telemetry.v1.json` — position records + events |
| ↑ | `v1/t/{tk}/d/{id}/status` | 1 | yes | `status.v1.json` — birth/health; LWT offline |
| ↑ | `v1/t/{tk}/d/{id}/ack` | 1 | no | `ack.v1.json` |
| ↑ | `v1/t/{tk}/d/{id}/photo/{seq}` | 1 | no | **binary JPEG** (≤ 60 KB) for the TAP event with the same `seq` — Sumarg addition |
| ↓ | `v1/t/{tk}/d/{id}/config` | 1 | yes | `config.v1.json` — full desired config incl. **roster** and **trip** (Sumarg additions) |
| ↓ | `v1/t/{tk}/d/{id}/cmd` | 1 | no | `command.v1.json` — OTA, REBOOT, TRIP_START, TRIP_END, SELFTEST |

Down topics (M3.5): the unit subscribes to its `config` and `cmd` topics on **every** connect, with the `{tk}` it holds
(`_pool` until its first config names its school — `config.tk`). Retained messages match exact topics, so the server
publishes the config on the config topic(s) the unit is subscribed to, whatever their `{tk}`, and clears the retained
config of any topic it no longer subscribes to (or of every topic once the unit leaves its school). A session holds `_pool`
and **one** school `tk` per channel: subscribing to `config`/`cmd` under a new school `tk` (after a reallocation) drops
the session's topics of that channel under the previous one, and their retained config is cleared. One SUBSCRIBE
can't add more than two topics per channel (the rest get SUBACK 0x80). {tk} is free-form, so this bounds the retained
copies a unit can cause.

## 3. Telemetry

Same envelope as Previa Fleet: `{"v":1,"did","fw","bt","recs":[…],"evs":[…]}` (example:
`testdata/examples/telemetry.v1.bus.json`). Records use `s,t,la,lo,sp,hd,al,
sa,hp,ig,mv,vi,vb,cq` (mining-only keys `w,fu,dm,tl` are simply absent). Batching: 6 records, or 60 s while moving,
or at once on a priority event.

Sumarg event kinds (`k`, in the schema enum since M3.3 — additive, so v1 stays; examples
`telemetry.v1.tap.json`, `telemetry.v1.sos.json`):

| `k` | `d` | Meaning |
|---|---|---|
| `TAP` | **required** `{"uid":"04A1B2C3D4E5F6","r":"B"\|"A"\|"D"\|"U"\|"N","trip":123,"ph":1}` | card tap; `uid` uppercase hex of 4/7/10 bytes; `r` = unit decision Board/Alight/Duplicate/Unknown card/No trip; `trip` absent with `N`; `ph`=1 → a photo follows on `photo/{s}` |
| `SOS` | `{"src":"btn1"}` (optional) | SOS button pressed (latched until cleared). `src` is free text ≤ 16, not an enum: an SOS is never refused over it |
| `SOS_CLEAR` | `{"by":"key"\|"cmd"}` (optional) | cleared at the unit (key switch) or by command |
| `TRIP_START` / `TRIP_END` | **required** `{"trip":123,"by":"btn"\|"cmd"\|"geo"}` | trip boundaries seen by the unit (`by` optional) |
| `IGN_ON`, `IGN_OFF`, `POWER_CUT`, `POWER_RESTORE`, `TAMPER`, `GPS_LOST`, `GPS_FIX`, `BOOT`, `SD_ERROR`, `OVERSPEED_LOCAL` | as Previa Fleet | |

The server is authoritative: it recomputes board/alight from the trip's boarding history and may disagree with `r`
(e.g. the unit rebooted mid-trip). `D`/`N` taps are stored as events, not boardings. An unknown card is a `TAP`
with `r:"U"` (there is no separate event kind).

Ingest (M3.4) stores every event in `unit_events` once (key `<uid>:<seq>`; a resend is a no-op) in one transaction
per batch, after the batch's positions; a database error withholds the PUBACK. Events before the unit's allocation
are refused (a batch holding such a `TAP`/`SOS` is kept raw in `unit_rejects`, reason `before_allocation`, for Previa
staff — never handed to the new school), before its install on the current bus stored without bus (no boarding or
alert), like positions. Photos: ≤ 240 per unit per hour, beyond that no PUBACK. A new
`TAP` → boarding + parent notices, or an `unknown_card` alert (docs/05 §3); `SOS` → a critical alert whose urgent staff
pushes repeat every minute until acknowledged (portal siren meanwhile, M4.5, docs/05 §7); `SOS_CLEAR` → `cleared_at`/
`cleared_by` (`d.by`, else `unit`) on the bus's unit SOS alerts of the last day, which stay open; `TRIP_START` / `TRIP_END` start/end the unit's own bus's trip at the event's time (M4.2, docs/05 §1;
result `trip_start` / `trip_end`, or `ignored` for another bus's or stale trip, one already started/ended, an end
before the start); `TAMPER` → a `tamper` alert, `POWER_CUT` within a trip window → a `power_cut` alert,
`POWER_RESTORE` → its `restored_at` (M4.3a, docs/05 §4; result `alert` when one is raised); other kinds are stored
only. An event time more than 5 min ahead
is taken as the time it was received. The photo on `photo/{seq}` (a JPEG ≤ 60 KB, anything else is dropped) is
written to disk and `files` before its PUBACK and attached to the tap's boarding or alert — but only once its `TAP`
is stored for the unit's school (so it was taken after the unit's allocation). A photo that comes before its `TAP`
is held platform-side (`unit_rejects`, `pending_tap`) and moved into the school's files with the `TAP`; the photo of
a previous school's tap never reaches the new school.
From M3.3 to M3.4 such batches were parked in `unit_rejects` (`pending_events`); ingest replays those rows at start.

## 4. Status (birth), retained

Previa Fleet `status.v1` plus `"rdr":{"ok":true}` (reader), `"cam":{"ok":true}`, `"roster":{"ver":17,"n":38}`
(`n` ≤ 128), `"trip":123` (absent when no trip runs) — example `status.v1.bus-birth.json`. Sent on connect and every 30 min. Missing reader/camera → unit-health warning on the admin screen.

## 5. Commands

Previa Fleet commands (`REBOOT`, `PING`, `BUZZER_TEST`, `REQUEST_STATUS`, `SET_SEQ_FLOOR`, `RESEND`, `CAPTURE`,
`OTA`, `FACTORY_RESET`) plus `TRIP_START` `p:{"trip":id,"route":id}` / `TRIP_END` `p:{"trip":id}` (sent when the
driver starts/ends in the app, or a trip is ended by a new start; both fields required — queued by ingest's trip
follow-up on NOTIFY `sf_trips`, once per unit and trip, `exp` 10 min after the start/end, and sent at once). The unit
acks and ignores a `TRIP_END` for a trip it isn't running and a `TRIP_START` for the trip it already runs (e.g. the
TRIP_END of a trip the unit's own start ended) and `SOS_CLEAR` (no `p`). Examples `command.v1.trip-start.json`,
`…trip-end.json`, `…sos-clear.json`. Every command has `id`; the unit acks with `ack.v1` (`ok`/`err` + detail). `SOS_CLEAR` is
queued by the same follow-up when a portal user asks to clear a unit SOS (M6.1; once per request, `exp` 10 min after
it).

Queue (M3.5): `unit_commands` (platform-only). `ingest.EnqueueCommand` validates the command and requires `exp`
(at most 7 days ahead). Ingest sends a unit's queued commands, oldest first, on its `cmd` topic within 10 s while it is
connected and subscribed (`id` = `c<row id>`), marks them `sent`, and never sends one whose `exp` has passed
(`expired`). The `ack` with that id marks it `acked` (`ok`) or `failed`; an ack for another unit's command, an unknown
id or a second ack changes nothing. An invalid ack is kept raw in `unit_rejects` like status.

## 6. Config (retained, full document)

Previa Fleet `config.v1` (`cfgVer`, report policy, broker, APN, OTA channel…) plus:

```json
{ "v": 1, "cfgVer": 18, "tk": "acme",
  "report": { "movingS": 10, "movingM": 150, "headingDeg": 30, "idleS": 120, "offS": 1800, "batch": 6, "maxBatchS": 60 },
  "school": { "tz": "Asia/Kolkata", "speedKmh": 40 },
  "routes": [ { "id": 9, "code": "R-03", "dir": "to_school", "start": "06:50", "trip": 123,
                "geo": [ [23.04021, 72.51033, 150], [23.05110, 72.52240, 120] ] } ],
  "roster": { "ver": 17, "cards": [ ["04A1B2C3D4E5F6", "Aarav"], ["0A1B2C3D", "Diya"] ] },
  "tap":    { "dedupeS": 5, "minRideS": 90, "photo": true, "jpegQ": 12, "frame": "VGA" },
  "trip":   { "id": 123, "route": 9 } }
```
(full example `config.v1.bus.json`.) `roster.cards` holds card uid (as in `TAP.d.uid`) + **first name only**, 1–15
characters (shown on the unit's display; the unit keeps at most 15 bytes, cut on a UTF-8 boundary). Max 128 cards per
unit, `ver` required. `routes` ≤ 16, each `geo` = stops in order as `[la, lo, radius m]` (10–2000 m, ≤ 64 stops);
`start` is school-local `HH:MM`. `routes[].id` and `routes[].trip` are ≤ 2³¹−1 like every trip/route id the unit
holds (the publisher leaves out a route whose id is larger, and a larger `routes[].trip`; the unit refuses a config
holding either).

`routes[].trip` (optional, M4.2b) is the route's trip the unit may start itself (button, `geo`): the one running on
the route, else today's (IST) scheduled one; absent when the route has neither (cancelled, completed, no trip
today). The unit's own `TRIP_START` carries this id; the server still decides (docs/05 §1).

`tap`: `dedupeS` 1–60, `minRideS` 0–3600, `jpegQ` 4–63, `frame` `QVGA`/`VGA`.

Top-level `trip` (`id` + `route`, both required, ≤ 2³¹−1) is the trip running now and is absent otherwise: the
command starts a trip at once, the retained config lets a unit that rebooted or was offline at the start pick it up.

Publisher (M3.5, `internal/ingest/downlink.go`): ingest rebuilds every allocated/installed unit's config from the
database every 10 s and at start. Data: `tk` = school code; `school.speedKmh` = `tenant_settings.speed_limit_kmph`,
`tz` Asia/Kolkata; `tap.photo` = `photo_on_tap`, `minRideS` = the server's (90), `dedupeS` 5, `jpegQ` 12, `VGA`;
`report` as the example. Installed units only: `routes` = the bus's active routes with their active stops (cut to
16 / 64) and `trip` as above (the IST day moves it, so a config changes at midnight), `roster` = `vehicle_rosters.ver` + current cards of active transport students on those routes (first word of
the name, ≤ 15 characters; uids of other lengths left out), `trip` = the bus's started trip. `cfgVer` is
`bus_units.cfg_ver`: it moves only when the config (without cfgVer) changes, so a restart republishes the same one.
The config is validated before publishing; one that fails, or a roster over 128 cards, is not published (the unit
keeps the previous one; logged). A unit whose school, bus or status changes while connected is disconnected and
reconnects with its new allocation.

## 7. Versioning

Previa Fleet rules apply (docs reference in `platform/protocol` doc comments): additive optional fields within v1;
never tighten an existing field once units ship; breaking changes → `v2/…` topics, ingest supports N and N-1 for
6 months. Every change updates schema, examples, this page, firmware codec, ingest parser and the simulator.

Exception, recorded: `telemetry.did` was narrowed from Previa Fleet's `^PV-[0-9A-F]{6,12}$` to `^SB-[0-9A-F]{6}$`
before any Sumarg unit shipped (M3.2); it is frozen from M3.3. `status.did` has no pattern: ingest only compares it
with the connection's uid.

Ingest (M3.2) validates every telemetry and status message against its schema. One that fails — or whose `did`
names another unit, or a status over 8 KB — is stored raw in `unit_rejects` and acknowledged (a batch may hold a
TAP or SOS, which is never lost; the unit's journal must not stall on it). Fixes without `la`/`lo`, more than 5 min
ahead of the server clock, or older than 48 h with no daily partition for their day are skipped; the rest of the
batch is stored. A fix from the last 48 h with no partition means the server is behind: the batch is not
acknowledged and the unit resends it (ingest ensures partitions hourly, and within a minute after this). Fixes
recorded before the unit's current allocation are refused; before its install on the current bus, stored without bus
or trip (docs/05 §13).

## 8. Data budget (per bus, 22 school days)

| Traffic | Assumption | MB/month |
|---|---|---|
| Positions | 4 h/day on trips at 10 s, ~170 B/record + overhead | ≈ 12 |
| Idle/heartbeat/status | 2-min idle reports, status every 30 min | ≈ 3 |
| Taps | 30 students × 4 taps/day × ~120 B | < 1 |
| **Photos** | 120 taps/day × ~35 KB (VGA, q≈12) | ≈ 92 |
| OTA | one 1.5 MB image every ~2 months | ≈ 1 |
| **Total** | | **≈ 110 MB** (plan for 250 MB with retries and margin) |

Photos dominate: `tap.photo=false` or `frame:"QVGA"` per school halves the bill if a SIM plan is tight.
