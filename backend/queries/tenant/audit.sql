-- name: RecordAudit :exec
-- Every school-portal write (docs/04 "School portal": all writes are audited): who, what, before/after.
INSERT INTO audit_log (tenant_id, user_id, guardian_id, student_id, action, entity, entity_id, summary, changes, ip, request_id)
VALUES (app_tenant(), sqlc.narg(user_id), sqlc.narg(guardian_id), sqlc.narg(student_id), @action, @entity, sqlc.narg(entity_id), @summary,
        sqlc.narg(changes), sqlc.narg(ip), sqlc.narg(request_id));
