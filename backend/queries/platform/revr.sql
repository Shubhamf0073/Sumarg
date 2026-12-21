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
-- Ingest → SCAN: the trip's previous cabin scan (empty-bus scans aside) before this one.
SELECT id, at, scan_cards, (scan_cards IS NOT NULL)::boolean AS known FROM unit_events
WHERE tenant_id = @tenant_id::bigint AND trip_id = @trip_id::bigint AND kind = 'SCAN' AND result = 'scan'
  AND d->>'why' <> 'empty' AND (at, id) < (@at::timestamptz, @id::bigint)
ORDER BY at DESC, id DESC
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
SELECT coalesce(max(e.at), 'epoch'::timestamptz)::timestamptz AS seen FROM unit_events e
WHERE e.tenant_id = @tenant_id::bigint AND e.trip_id = @trip_id::bigint AND e.kind = 'SCAN' AND e.result = 'scan'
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
