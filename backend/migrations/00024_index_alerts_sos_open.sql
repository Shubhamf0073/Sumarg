-- M4.5: the worker's minute check repeats the pushes of every school's SOS still open (docs/05 §7) in one statement;
-- alerts_open leads with tenant_id and covers every kind, so this small partial index serves the cross-school scan.
-- No school is live yet: a plain CREATE INDEX holds its SHARE lock only briefly. RLS, policies and grants unchanged.

-- +goose Up
CREATE INDEX alerts_sos_open ON alerts (id) WHERE kind = 'sos' AND status = 'open';

-- +goose Down
DROP INDEX alerts_sos_open;
