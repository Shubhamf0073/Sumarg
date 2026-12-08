-- Parent app queries (docs/04 §parent). Run inside db.InTenantReadOnly for the guardian's session.

-- name: MyChildren :many
-- Parent app → Home: the guardian's children (current links only) with today's routes. One statement for the whole screen.
SELECT st.id, st.name, st.class_name, st.section, st.to_route_id, st.from_route_id, st.to_stop_id, st.from_stop_id,
       sg.relation, sg.is_primary
FROM student_guardians sg
JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
WHERE sg.guardian_id = @guardian_id AND sg.is_active AND st.status = 'active'
ORDER BY st.name;
