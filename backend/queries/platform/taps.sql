-- Ingest events (M3.4): every unit event into unit_events once, taps → boardings + parent notices or an
-- unknown_card alert, SOS → alert, tap photos → files. Platform pool (BYPASSRLS): tenant, unit and bus come from
-- bus_units (invariant 1) and every query names the tenant. One transaction per telemetry batch (invariant 5).

-- name: UnitPlacement :one
-- Ingest → events: where the unit is now (bus_units), to bound a replayed journal like positions: events before
-- allocated_at are refused, before installed_at stored without bus. No row = the unit left u's school.
SELECT vehicle_id, allocated_at, installed_at FROM bus_units
WHERE id = @unit_id::bigint AND tenant_id = @tenant_id::bigint AND status IN ('allocated', 'installed');

-- name: InsertUnitEvent :one
-- Ingest → telemetry event: stored once per source_key "<uid>:<seq>"; a resent event returns no row (already done).
INSERT INTO unit_events (tenant_id, unit_id, vehicle_id, seq, kind, at, lat, lon, d, source_key, received_at)
VALUES (@tenant_id::bigint, @unit_id::bigint, sqlc.narg(vehicle_id)::bigint, @seq::bigint, @kind::text,
        @at::timestamptz, sqlc.narg(lat)::double precision, sqlc.narg(lon)::double precision, @d::jsonb,
        @source_key::text, @received_at::timestamptz)
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING id;

-- name: SetEventOutcome :exec
-- Ingest → what the server made of the event (TAP: board/alight/duplicate/unknown_card/no_trip; SOS: alert).
UPDATE unit_events SET result = @result::text, trip_id = sqlc.narg(trip_id)::bigint
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint;

-- name: TripAtTap :one
-- Ingest → TAP/SOS: the trip running on the bus at `at` (started by then, not ended before), on the event's IST day
-- or the one before. The unit's trip id only breaks a tie between such trips: a stale, scheduled or other bus's id
-- is ignored (the server decides). None → no boarding (the tap stays an event, result no_trip; M4.2 re-checks).
SELECT t.id, t.route_id, v.label AS bus, t.started_at, r.direction, t.not_on_bus_judged_at
FROM trips t
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE t.tenant_id = @tenant_id::bigint AND t.vehicle_id = @vehicle_id::bigint
  AND t.service_date BETWEEN @day_before::date AND @day::date
  AND t.status IN ('started', 'completed') AND t.started_at <= @at::timestamptz
  AND (t.ended_at IS NULL OR t.ended_at >= @at::timestamptz)
ORDER BY CASE WHEN t.id = sqlc.narg(hint)::bigint THEN 0 ELSE 1 END, t.started_at DESC NULLS LAST, t.id DESC
LIMIT 1;

-- name: CardAtTap :one
-- Ingest → TAP: the student whose card this was at the tap's time (a replay may arrive after a revoke or reissue).
SELECT c.student_id FROM rfid_cards c
WHERE c.tenant_id = @tenant_id::bigint AND c.uid = @uid::text AND c.issued_at <= @at::timestamptz
  AND (c.revoked_at IS NULL OR c.revoked_at > @at::timestamptz)
ORDER BY c.issued_at DESC
LIMIT 1;

-- name: LockStudentTaps :exec
-- Ingest → TAP: serialises board/alight decisions for one student (two units, or a live batch and a replay). Manual
-- marks (M5.2) must take the same lock: key space 1 = boardings, key = student id mod 2^31−1 (Go: tapLockKey).
SELECT pg_advisory_xact_lock(1, @lock_key::int);

-- name: LastBoardingBefore :one
-- Ingest → TAP: the student's latest boarding on this trip up to the tap (board/alight decision, docs/05 §3).
SELECT kind, at FROM boardings
WHERE tenant_id = @tenant_id::bigint AND trip_id = @trip_id::bigint AND student_id = @student_id::bigint
  AND voided_at IS NULL AND at <= @at::timestamptz
ORDER BY at DESC, id DESC
LIMIT 1;

-- name: NearestStop :one
-- Ingest → TAP: the route's nearest active stop whose radius holds the tap (none = off-stop, shown amber).
SELECT id FROM (
    SELECT s.id, s.radius_m,
           2 * 6371000 * asin(sqrt(power(sin(radians(s.lat - @lat::double precision) / 2), 2)
               + cos(radians(@lat::double precision)) * cos(radians(s.lat))
                 * power(sin(radians(s.lon - @lon::double precision) / 2), 2))) AS dist_m
    FROM stops s
    WHERE s.tenant_id = @tenant_id::bigint AND s.route_id = @route_id::bigint AND s.is_active
) n
WHERE n.dist_m <= n.radius_m
ORDER BY n.dist_m
LIMIT 1;

-- name: InsertTapBoarding :one
-- Ingest → TAP: the boarding (source_key "<uid>:<seq>", idempotent), with the tap's photo if it arrived first.
INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, stop_id, lat, lon, photo_file_id, unit_id,
                       source_key)
VALUES (@tenant_id::bigint, @trip_id::bigint, @student_id::bigint, @kind::text, 'rfid', @at::timestamptz,
        sqlc.narg(stop_id)::bigint, sqlc.narg(lat)::double precision, sqlc.narg(lon)::double precision,
        (SELECT f.id FROM files f WHERE f.tenant_id = @tenant_id::bigint AND f.source_key = @source_key::text
           AND f.deleted_at IS NULL),
        @unit_id::bigint, @source_key::text)
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING id;

-- name: QueueBoardingNotices :execrows
-- Ingest → TAP, same tx as the boarding: one 'boarded'/'alighted' push per linked guardian of that child (docs/05
-- §6), if the school has it on (notify_board / notify_alight). English text; the sender (M4.4) renders the language
-- and adds "(delayed update)" from data.at. Only this child's first name goes in it.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT b.tenant_id, sg.guardian_id,
       CASE b.kind WHEN 'board' THEN 'boarded' ELSE 'alighted' END, 'push',
       CASE b.kind WHEN 'board' THEN 'On the bus' ELSE 'Off the bus' END,
       split_part(s.name, ' ', 1)
         || CASE WHEN b.kind = 'board' THEN ' boarded ' || v.label
                 WHEN st.name IS NOT NULL THEN ' got off at ' || st.name
                 ELSE ' got off ' || v.label END
         || ' at ' || to_char(b.at AT TIME ZONE 'Asia/Kolkata', 'FMHH12:MI AM'),
       jsonb_build_object('screen', 'child', 'student_id', b.student_id, 'trip_id', b.trip_id,
                          'boarding_id', b.id, 'kind', b.kind, 'at', b.at, 'bus', v.label, 'stop', st.name,
                          'first_name', split_part(s.name, ' ', 1)),
       CASE b.kind WHEN 'board' THEN 'boarded:' ELSE 'alighted:' END || b.id || ':' || sg.guardian_id
FROM boardings b
JOIN trips t    ON t.tenant_id = b.tenant_id AND t.id = b.trip_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
JOIN students s ON s.tenant_id = b.tenant_id AND s.id = b.student_id
LEFT JOIN tenant_settings ts ON ts.tenant_id = b.tenant_id   -- every school has one; defaults if not
JOIN student_guardians sg ON sg.tenant_id = b.tenant_id AND sg.student_id = b.student_id AND sg.is_active
LEFT JOIN stops st ON st.tenant_id = b.tenant_id AND st.id = b.stop_id
WHERE b.tenant_id = @tenant_id::bigint AND b.id = @boarding_id::bigint
  AND coalesce(CASE b.kind WHEN 'board' THEN ts.notify_board ELSE ts.notify_alight END, true)
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: QueueFromSchoolStarted :execrows
-- Ingest → TAP, same tx as the boarding (M4.4b, docs/05 §6): a board on a running from-school trip → one
-- 'trip_started' push per linked guardian of that child, once per trip (dedupe; a re-board or a sibling adds
-- nothing). Taps made at school before the start become boardings when the trip starts (no_trip re-check), so they
-- land here too. A trip already ended (a late replay) sends nothing. No child's name goes in it.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT b.tenant_id, sg.guardian_id, 'trip_started', 'push', 'Bus started',
       v.label || ' (' || r.code || ') has started',
       jsonb_build_object('screen', 'tracking', 'trip_id', t.id, 'at', b.at, 'bus', v.label, 'route', r.code),
       'trip_started:' || t.id || ':' || sg.guardian_id
FROM boardings b
JOIN trips t    ON t.tenant_id = b.tenant_id AND t.id = b.trip_id AND t.status = 'started'
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id AND r.direction = 'from_school'
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
LEFT JOIN tenant_settings ts ON ts.tenant_id = b.tenant_id
JOIN student_guardians sg ON sg.tenant_id = b.tenant_id AND sg.student_id = b.student_id AND sg.is_active
WHERE b.tenant_id = @tenant_id::bigint AND b.id = @boarding_id::bigint AND b.kind = 'board' AND b.voided_at IS NULL
  AND coalesce(ts.notify_trip_started, true)
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: InsertUnitAlert :one
-- Ingest → unknown card (normal) or SOS (critical) from a unit (docs/05 §3, §4, §7): one per source_key, with the
-- tap's photo if it arrived first. An SOS then queues its staff pushes (QueueSOSPush, M4.5).
INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, lat, lon, details, source, source_key,
                    photo_file_id)
VALUES (@tenant_id::bigint, @kind::text, @severity::text, @vehicle_id::bigint, sqlc.narg(trip_id)::bigint,
        @at::timestamptz, sqlc.narg(lat)::double precision, sqlc.narg(lon)::double precision, @details::jsonb,
        'unit', @source_key::text,
        (SELECT f.id FROM files f WHERE f.tenant_id = @tenant_id::bigint AND f.source_key = @source_key::text
           AND f.deleted_at IS NULL))
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING id;

-- name: UnitPhotoKey :one
-- Ingest → photo/{seq}: the file already stored for this tap (a resend writes nothing).
SELECT id FROM files WHERE tenant_id = @tenant_id::bigint AND source_key = @source_key::text;

-- name: InsertUnitPhoto :one
-- Ingest → photo/{seq}: the tap photo's files row, expiring after the school's photo_retention_days (docs/05 §9).
-- No row = the unit is no longer in this school (or the photo is already stored).
INSERT INTO files (tenant_id, kind, storage_key, content_type, bytes, sha256, expires_at, source_key)
SELECT u.tenant_id, 'boarding_photo', @storage_key::text, 'image/jpeg', @bytes::int, @sha256::bytea,
       (@received_at::timestamptz) + (coalesce(ts.photo_retention_days, 30) * interval '1 day'), @source_key::text
FROM bus_units u
LEFT JOIN tenant_settings ts ON ts.tenant_id = u.tenant_id   -- a photo is never lost over a missing row
WHERE u.id = @unit_id::bigint AND u.tenant_id = @tenant_id::bigint AND u.status IN ('allocated', 'installed')
ON CONFLICT (tenant_id, source_key) WHERE source_key IS NOT NULL DO NOTHING
RETURNING id;

-- name: AttachUnitPhoto :execrows
-- Ingest → photo/{seq}, same tx as its files row: the tap's boarding or unknown_card alert, if it arrived first.
WITH b AS (
    UPDATE boardings SET photo_file_id = @file_id::bigint
    WHERE tenant_id = @tenant_id::bigint AND source_key = @source_key::text AND photo_file_id IS NULL
    RETURNING 1
), a AS (
    UPDATE alerts SET photo_file_id = @file_id::bigint
    WHERE tenant_id = @tenant_id::bigint AND source_key = @source_key::text AND photo_file_id IS NULL
    RETURNING 1
)
SELECT (SELECT count(*) FROM b) + (SELECT count(*) FROM a);

-- name: ListReplayRejects :many
-- Ingest start → replay: telemetry parked for its events (M3.3) or refused as invalid (a parser fix may accept it
-- now), oldest first, for units still in a school. Keyset by id.
SELECT r.id, r.payload, r.received_at, u.id AS unit_id, u.uid, u.tenant_id, u.vehicle_id, u.status
FROM unit_rejects r
JOIN bus_units u ON u.id = r.unit_id
WHERE r.replayed_at IS NULL AND r.channel = 'telemetry' AND r.reason IN ('pending_events', 'invalid')
  AND r.id > @after::bigint AND u.tenant_id IS NOT NULL AND u.status IN ('allocated', 'installed')
ORDER BY r.id
LIMIT @lim::int;

-- name: MarkRejectReplayed :exec
-- Ingest → replay: the row's data is stored (kept until the M3.7 purge).
UPDATE unit_rejects SET replayed_at = @at::timestamptz WHERE id = @id::bigint AND replayed_at IS NULL;

-- name: TapIsSchools :one
-- Ingest → photo/{seq}: the photo's TAP is stored for this school (so it was taken after the unit's allocation).
SELECT EXISTS (SELECT 1 FROM unit_events
               WHERE tenant_id = @tenant_id::bigint AND source_key = @source_key::text AND kind = 'TAP');

-- name: HoldPhoto :exec
-- Ingest → photo/{seq} before its TAP: held platform-side (never in a school's files) until the TAP is stored; a
-- resend holds nothing new.
INSERT INTO unit_rejects (unit_id, channel, reason, payload, received_at, photo_seq)
VALUES (@unit_id::bigint, 'photo', 'pending_tap', @payload::bytea, @received_at::timestamptz, @photo_seq::bigint)
ON CONFLICT (unit_id, photo_seq) WHERE reason = 'pending_tap' DO NOTHING;

-- name: TakeHeldPhoto :one
-- Ingest → TAP stored for a school, same tx: the photo that came before it, if any, to move into the school's files —
-- only one received during the unit's current allocation to this school (a photo held under a previous school, or
-- before this allocation, is never released to it, whatever seq a later TAP carries).
UPDATE unit_rejects r SET replayed_at = @at::timestamptz
FROM bus_units u
WHERE r.unit_id = @unit_id::bigint AND r.photo_seq = @photo_seq::bigint AND r.reason = 'pending_tap'
  AND r.replayed_at IS NULL
  AND u.id = r.unit_id AND u.tenant_id = @tenant_id::bigint AND u.status IN ('allocated', 'installed')
  AND r.received_at >= u.allocated_at
RETURNING r.payload, r.received_at;
