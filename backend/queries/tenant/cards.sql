-- School portal: RFID cards (docs/04 "School portal", docs/05 §3) and the per-bus roster version (docs/13 §6). RLS
-- limits every query to the session's school; the scope parameter is the campus-scoped user's own campus (null = all
-- campuses), never a tenant filter.

-- name: LockStudentForCard :one
-- Issue/revoke a card: the student row FOR NO KEY UPDATE, so two desks issuing to one student, or a card change
-- racing a student edit, run one after the other. No row = not this school's or out of the user's scope (→ 404).
SELECT name, status, to_route_id, from_route_id
FROM students
WHERE id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint)
FOR NO KEY UPDATE;

-- name: ActiveCard :one
-- The student's current card (at most one: rfid_cards_one_active). No row = none.
SELECT id, uid, issued_at
FROM rfid_cards
WHERE student_id = @student_id AND revoked_at IS NULL;

-- name: CardInUse :one
-- Is this uid the current card of another student of the school? The partial unique index is the backstop for a race.
SELECT EXISTS (SELECT 1 FROM rfid_cards WHERE uid = @uid AND revoked_at IS NULL AND student_id <> @student_id);

-- name: IssueCard :one
-- Issue a card (the student's previous one is revoked first). A uid that is someone's current card → unique
-- violation on rfid_cards_active_uid (409 card_in_use).
INSERT INTO rfid_cards (tenant_id, student_id, uid)
VALUES (app_tenant(), @student_id, @uid)
RETURNING id, uid, issued_at;

-- name: RevokeCard :one
-- Revoke the student's current card (no DELETE; the row stays for the boardings history). No row = no current card.
UPDATE rfid_cards
SET revoked_at = now(), revoke_reason = @reason
WHERE student_id = @student_id AND revoked_at IS NULL
RETURNING id, uid;

-- name: BumpRosters :exec
-- New roster version for the buses of these routes and these vehicles, in the caller's tx. Upserted in vehicle id
-- order so two saves touching the same buses lock them in the same order.
INSERT INTO vehicle_rosters (tenant_id, vehicle_id, ver)
SELECT app_tenant(), v.id, nextval('roster_ver_seq')
FROM (SELECT r.vehicle_id AS id FROM routes r WHERE r.id = ANY(@route_ids::bigint[]) AND r.vehicle_id IS NOT NULL
      UNION
      SELECT unnest(@vehicle_ids::bigint[])) v
ORDER BY v.id
ON CONFLICT (tenant_id, vehicle_id) DO UPDATE SET ver = EXCLUDED.ver, changed_at = now();
