-- Announcements in the portal (M6.1; docs/05 §4). The parent app reads them in parent.sql (ParentAnnouncements);
-- the push recipients here are the same guardians.

-- name: ListAnnouncements :many
-- Portal → Announcements: newest first, paged by id (before; limit+1); a campus user gets their campus's and its
-- routes' (not school-wide ones).
SELECT a.id, a.title, a.body, a.created_at, c.id AS campus_id, c.name AS campus_name, a.route_id, r.code AS route_code,
       r.name AS route_name, a.created_by, u.name AS creator_name
FROM announcements a
JOIN users u        ON u.tenant_id = a.tenant_id AND u.id = a.created_by
LEFT JOIN routes r  ON r.tenant_id = a.tenant_id AND r.id = a.route_id
LEFT JOIN campuses c ON c.tenant_id = a.tenant_id AND c.id = coalesce(a.campus_id, r.campus_id)
WHERE (sqlc.narg(before)::bigint IS NULL OR a.id < sqlc.narg(before)::bigint)
  AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(a.campus_id, r.campus_id) = sqlc.narg(scope)::bigint)
ORDER BY a.id DESC
LIMIT @lim::int;

-- name: AnnouncementRoute :one
-- Portal → new announcement for a route: the route of the caller's scope (no row → 404) and its campus, locked
-- FOR SHARE with is_active (nothing goes on an inactive campus).
SELECT r.id, c.id AS campus_id, c.is_active AS campus_active
FROM routes r
JOIN campuses c ON c.tenant_id = r.tenant_id AND c.id = r.campus_id
WHERE r.id = @id::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint)
FOR SHARE OF c;

-- name: AnnouncementCampus :one
-- Portal → new announcement for a campus: the campus of the caller's scope (no row → 404), locked FOR SHARE.
SELECT c.id, c.is_active
FROM campuses c
WHERE c.id = @id::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR c.id = sqlc.narg(scope)::bigint)
FOR SHARE;

-- name: CreateAnnouncement :one
-- Portal → new announcement. campus_id stays null for a route's (the route names its campus).
INSERT INTO announcements (tenant_id, campus_id, route_id, title, body, created_by)
VALUES (app_tenant(), sqlc.narg(campus_id)::bigint, sqlc.narg(route_id)::bigint, @title::text, @body::text,
        @user_id::bigint)
RETURNING id, created_at;

-- name: QueueAnnouncementPush :execrows
-- Portal → new announcement, same tx: one 'announcement' push (as typed; deep link home) per guardian with an
-- active link to an active student in its scope — the whole school, the campus's students, or the route's riders
-- (either direction).
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT DISTINCT ON (sg.guardian_id) a.tenant_id, sg.guardian_id, 'announcement', 'push', a.title,
       left(a.body, 180),
       jsonb_build_object('screen', 'home', 'announcement_id', a.id, 'at', a.created_at),
       'announcement:' || a.id || ':' || sg.guardian_id
FROM announcements a
JOIN students s ON s.tenant_id = a.tenant_id AND s.status = 'active'
JOIN student_guardians sg ON sg.tenant_id = s.tenant_id AND sg.student_id = s.id AND sg.is_active
WHERE a.id = @id::bigint
  AND ((a.campus_id IS NULL AND a.route_id IS NULL)
       OR a.route_id IN (s.to_route_id, s.from_route_id)
       OR (a.route_id IS NULL AND a.campus_id = s.campus_id))
ORDER BY sg.guardian_id
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;
