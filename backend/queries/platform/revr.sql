-- Ingest → Rev R reconciliation (M8R.4, docs/05 §3): door events and cabin scans become boardings. Platform pool
-- (BYPASSRLS): tenant and bus come from bus_units (invariant 1) and every query names the tenant. Same transaction
-- as the batch's events (invariant 5). Whether a child is on the bus is the trip's boardings (manual marks and
-- voids included); a door "got off" waiting for its scan is its DOOR event with result 'pending'.

-- name: ScanCardsOf :one
-- Ingest → SCAN with pv: the full card set of the unit's earlier scan scan_id on this bus in the last day (null
-- = not known: its own pv wasn't on record). No row = that scan isn't on record either.
SELECT scan_cards, (scan_cards IS NOT NULL)::boolean AS known FROM unit_events
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND unit_id = @unit_id::bigint
  AND kind = 'SCAN' AND d->>'id' = @scan_id::text   -- as text: no cast that could fail on another kind's d
  AND at <= @at::timestamptz AND at > @since::timestamptz
ORDER BY at DESC, id DESC
LIMIT 1;

-- name: SetScanResult :exec
-- Ingest → SCAN: processed, with its rebuilt card set (null = not known) and the trip it was read on.
UPDATE unit_events SET result = 'scan', trip_id = sqlc.narg(trip_id)::bigint,
                       scan_cards = sqlc.narg(scan_cards)::text[]
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint;

-- name: CardsStudentsAt :many
-- Ingest → SCAN: the student each card was issued to at that time (cards of no student are left out).
SELECT DISTINCT ON (c.uid) c.uid, c.student_id FROM rfid_cards c
WHERE c.tenant_id = @tenant_id::bigint AND c.uid = ANY(@uids::text[]) AND c.issued_at <= @at::timestamptz
  AND (c.revoked_at IS NULL OR c.revoked_at > @at::timestamptz)
ORDER BY c.uid, c.issued_at DESC;

-- name: TripRiders :many
-- Ingest → SCAN: each student's latest boarding on the trip up to at (not voided): kind 'board' = on the bus.
SELECT DISTINCT ON (student_id) student_id, kind, at FROM boardings
WHERE tenant_id = @tenant_id::bigint AND trip_id = @trip_id::bigint AND voided_at IS NULL AND at <= @at::timestamptz
ORDER BY student_id, at DESC, id DESC;

-- name: PendingDoors :many
-- Ingest → SCAN: the bus's door "got off" events still waiting for a cabin scan (last day, before the scan), with the
-- student whose card it was at the door's time. Every one is settled by the next scan, whichever trip it was on.
SELECT e.id, e.trip_id, e.at, e.source_key, e.unit_id, c.student_id
FROM unit_events e
JOIN LATERAL (
    SELECT rc.student_id FROM rfid_cards rc
    WHERE rc.tenant_id = e.tenant_id AND rc.uid = e.d->>'uid' AND rc.issued_at <= e.at
      AND (rc.revoked_at IS NULL OR rc.revoked_at > e.at)
    ORDER BY rc.issued_at DESC
    LIMIT 1
) c ON true
WHERE e.tenant_id = @tenant_id::bigint AND e.vehicle_id = @vehicle_id::bigint AND e.kind = 'DOOR'
  AND e.result = 'pending' AND e.trip_id IS NOT NULL
  AND e.at <= @at::timestamptz AND e.at > @since::timestamptz
ORDER BY e.at, e.id;

-- name: PrevTripScan :one
-- Ingest → SCAN: the trip's previous cabin scan (empty-bus scans aside) before this one. Scans from before the trip
-- started (campus scans the follow-up attached, M8R.13a) don't count: reconciliation is as if they had no trip
-- (human decision 2026-12-23).
SELECT e.id, e.at, e.scan_cards, (e.scan_cards IS NOT NULL)::boolean AS known FROM unit_events e
JOIN trips t ON t.tenant_id = e.tenant_id AND t.id = e.trip_id
WHERE e.tenant_id = @tenant_id::bigint AND e.trip_id = @trip_id::bigint AND e.kind = 'SCAN' AND e.result = 'scan'
  AND e.d->>'why' <> 'empty' AND e.at >= t.started_at AND (e.at, e.id) < (@at::timestamptz, @id::bigint)
ORDER BY e.at DESC, e.id DESC
LIMIT 1;

-- name: LastStopBefore :one
-- Ingest → SCAN: when the bus last stopped in (after, before] — the stop a card found by scan boarded at.
SELECT at FROM unit_events
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND kind = 'STOPPED'
  AND at > @after::timestamptz AND at <= @before::timestamptz
ORDER BY at DESC, id DESC
LIMIT 1;

-- name: FirstStopAfter :one
-- Ingest → SCAN: the bus's first stop in (after, before] — "the stop after the last sighting" (docs/05 §3 row 5).
SELECT at FROM unit_events
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND kind = 'STOPPED'
  AND at > @after::timestamptz AND at <= @before::timestamptz
ORDER BY at, id
LIMIT 1;

-- name: LastSeenOnTrip :one
-- Ingest → SCAN: the latest of the trip's scans that found a card issued to the student at that scan (epoch = none).
-- Scans from before the trip started don't count (as PrevTripScan; M8R.13a).
SELECT coalesce(max(e.at), 'epoch'::timestamptz)::timestamptz AS seen FROM unit_events e
JOIN trips t ON t.tenant_id = e.tenant_id AND t.id = e.trip_id
WHERE e.tenant_id = @tenant_id::bigint AND e.trip_id = @trip_id::bigint AND e.kind = 'SCAN' AND e.result = 'scan'
  AND e.at >= t.started_at
  AND e.scan_cards && ARRAY(SELECT c.uid FROM rfid_cards c
                            WHERE c.tenant_id = @tenant_id::bigint AND c.student_id = @student_id::bigint
                              AND c.issued_at <= e.at AND (c.revoked_at IS NULL OR c.revoked_at > e.at));

-- name: InsertUnitBoarding :one
-- Ingest → DOOR / SCAN: a Rev R boarding (method door or scan; flagged = got off judged from two absent scans).
-- source_key "<uid>:<seq>" for a door event, "<uid>:<seq>:<student id>" for a scan; idempotent.
INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, unit_id, source_key, flagged)
VALUES (@tenant_id::bigint, @trip_id::bigint, @student_id::bigint, @kind::text, @method::text, @at::timestamptz,
        @unit_id::bigint, @source_key::text, @flagged::boolean)
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING id;

-- name: SettleDoor :execrows
-- Ingest → SCAN: a pending door "got off" decided by the scan: 'alight' (card gone), 'withdrawn' (card still found)
-- or 'duplicate' (an earlier door read of the same child at the stop). Only while still pending.
UPDATE unit_events SET result = @outcome::text
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND result = 'pending';

-- name: UpsertTripArrived :exec
-- Ingest → SCAN on a to-school trip (docs/05 §3, M8R.13): the trip's "arrived with" list is its last moving scan —
-- a later scan replaces it (a late journal batch's older scan doesn't, nor does a partial scan — set unknown — replace
-- a full one). Students = the cards' holders at the scan's
-- time; found cards of no student are counted.
WITH c AS (
    SELECT (SELECT rc.student_id FROM rfid_cards rc
            WHERE rc.tenant_id = @tenant_id::bigint AND rc.uid = u.uid AND rc.issued_at <= @at::timestamptz
              AND (rc.revoked_at IS NULL OR rc.revoked_at > @at::timestamptz)
            ORDER BY rc.issued_at DESC LIMIT 1) AS student_id
    FROM unnest(@cards::text[]) AS u(uid)
)
INSERT INTO trip_scan_lists (tenant_id, trip_id, kind, event_id, at, student_ids, unknown_cards, known)
SELECT @tenant_id::bigint, @trip_id::bigint, 'arrived', @event_id::bigint, @at::timestamptz,
       coalesce((SELECT array_agg(DISTINCT student_id ORDER BY student_id) FROM c WHERE student_id IS NOT NULL),
                '{}')::bigint[],
       (SELECT count(*) FROM c WHERE student_id IS NULL)::int, @known::boolean
ON CONFLICT (tenant_id, trip_id) WHERE kind = 'arrived' DO UPDATE
SET event_id = excluded.event_id, at = excluded.at, student_ids = excluded.student_ids,
    unknown_cards = excluded.unknown_cards, known = excluded.known
WHERE trip_scan_lists.at < excluded.at AND (excluded.known OR NOT trip_scan_lists.known);

-- name: InsertTripDeparture :exec
-- Ingest → SCAN on a from-school trip at the campus (why camp — at boarding, once most riders are read — or dep,
-- moving off; docs/05 §3, M8R.13): one row per scan in the trip's departure list. Students as UpsertTripArrived.
WITH c AS (
    SELECT (SELECT rc.student_id FROM rfid_cards rc
            WHERE rc.tenant_id = @tenant_id::bigint AND rc.uid = u.uid AND rc.issued_at <= @at::timestamptz
              AND (rc.revoked_at IS NULL OR rc.revoked_at > @at::timestamptz)
            ORDER BY rc.issued_at DESC LIMIT 1) AS student_id
    FROM unnest(@cards::text[]) AS u(uid)
)
INSERT INTO trip_scan_lists (tenant_id, trip_id, kind, event_id, at, student_ids, unknown_cards, known)
SELECT @tenant_id::bigint, @trip_id::bigint, @kind::text, @event_id::bigint, @at::timestamptz,
       coalesce((SELECT array_agg(DISTINCT student_id ORDER BY student_id) FROM c WHERE student_id IS NOT NULL),
                '{}')::bigint[],
       (SELECT count(*) FROM c WHERE student_id IS NULL)::int, @known::boolean
ON CONFLICT (tenant_id, trip_id, event_id) DO NOTHING;

-- name: LeftOnBusTrip :one
-- Ingest → empty-bus SCAN that found cards (M8R.13): the bus's trip the children were on — running at the scan, or
-- the latest one ended since @ended_since (2 h before it) — with its attendant and driver (crew ids). No row = no such trip.
SELECT t.id, t.attendant_crew_id, t.driver_crew_id FROM trips t
WHERE t.tenant_id = @tenant_id::bigint AND t.vehicle_id = @vehicle_id::bigint
  AND t.service_date BETWEEN @day_before::date AND @day::date
  AND t.status IN ('started', 'completed') AND t.started_at <= @at::timestamptz
  AND (t.ended_at IS NULL OR t.ended_at >= @ended_since::timestamptz)
ORDER BY t.started_at DESC, t.id DESC
LIMIT 1;

-- name: LockBusLeftOnBus :exec
-- Ingest → empty-bus SCAN that found cards (M8R.13a): serialises one bus's left_on_bus raise-or-update, so two
-- concurrent scans with no open alert can't both raise. Key space 3, key = vehicle id mod 2^31−1 (Go: locks.BusLeftOnBus).
SELECT pg_advisory_xact_lock(3, @lock_key::int);

-- name: LastIgnOff :one
-- Ingest → empty-bus SCAN that found cards (M8R.13a): the ignition-off the scan follows — the bus's latest IGN_OFF
-- at or before it, since @since (the longest emptyM, 60 min). No row = not on record (the scan's time stands in).
SELECT at FROM unit_events
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND kind = 'IGN_OFF'
  AND at <= @at::timestamptz AND at >= @since::timestamptz
ORDER BY at DESC, id DESC
LIMIT 1;

-- name: OpenLeftOnBus :one
-- Ingest → empty-bus SCAN that found cards: the bus's left_on_bus alert still open (not resolved) whose ignition-off
-- (details ign_off_at; raised before M8R.13a: its time) lies within @ign_from–@ign_to, an hour either side of the scan's
-- ignition-off — the same ignition-off's 10-min scan, or a second ignition-off within the hour, updates it instead
-- of raising another (human decision 2026-12-22, M8R.13a). Read under LockBusLeftOnBus.
SELECT id, details FROM alerts
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND kind = 'left_on_bus'
  AND status <> 'resolved'
  AND coalesce((details->>'ign_off_at')::timestamptz, at) BETWEEN @ign_from::timestamptz AND @ign_to::timestamptz
ORDER BY at DESC, id DESC
LIMIT 1
FOR UPDATE;

-- name: InsertLeftOnBusAlert :one
-- Ingest → empty-bus SCAN that found cards: a left_on_bus alert (high; docs/05 §3, §4), one per scan event; the
-- student when the cards are one child's.
INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, student_id, at, details, source, source_key)
VALUES (@tenant_id::bigint, 'left_on_bus', 'high', @vehicle_id::bigint, sqlc.narg(trip_id)::bigint,
        sqlc.narg(student_id)::bigint, @at::timestamptz, @details::jsonb, 'unit', @source_key::text)
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING id;

-- name: PatchLeftOnBus :execrows
-- Ingest → a later empty-bus scan of the same ignition-off that still finds cards: its findings into the open alert.
UPDATE alerts SET details = details || @patch::jsonb
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND kind = 'left_on_bus' AND status <> 'resolved';

-- name: QueueAlertCrewPush :execrows
-- Ingest → left_on_bus (M8R.13, docs/09 V25), same transaction: one 'alert' push to the trip's attendant, or its
-- driver when it has none, if active — besides the staff pushes (QueueAlertStaffPush). Once per alert and user.
INSERT INTO notifications (tenant_id, user_id, event, channel, title, body, data, dedupe_key)
SELECT a.tenant_id, u.id, 'alert', 'push', 'Child or card left on bus',
       v.label || ': check the bus — a card was read after ignition off at '
         || to_char(a.at AT TIME ZONE 'Asia/Kolkata', 'HH24:MI'),
       jsonb_build_object('screen', 'alert', 'alert_id', a.id, 'kind', a.kind, 'severity', a.severity,
                          'bus', v.label, 'trip_id', a.trip_id),
       'alert:' || a.id || ':' || u.id
FROM alerts a
JOIN trips t    ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
JOIN crew c     ON c.tenant_id = t.tenant_id AND c.id = coalesce(t.attendant_crew_id, t.driver_crew_id)
JOIN users u    ON u.tenant_id = c.tenant_id AND u.id = c.user_id AND u.is_active
WHERE a.tenant_id = @tenant_id::bigint AND a.id = @alert_id::bigint
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;
