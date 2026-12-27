// Package audit records school-side writes in audit_log (docs/04 "School portal": all writes are audited), inside
// the request's tenant transaction: if the change rolls back, so does its audit row.
package audit

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// Entry is one audited change. Changes is marshalled to JSON (e.g. {"before": …, "after": …}); never put secrets,
// tokens or hashes in it.
type Entry struct {
	Action   string // "campus.created"
	Entity   string // "campus"
	EntityID int64
	Summary  string // one line for the audit screen
	Changes  any
}

// Record writes e for the request's principal (user or guardian), with its client IP and request id.
func Record(ctx context.Context, q *tenantq.Queries, p *auth.Principal, e Entry) error {
	var raw []byte
	if e.Changes != nil {
		var err error
		if raw, err = json.Marshal(e.Changes); err != nil {
			return fmt.Errorf("audit: changes: %w", err)
		}
	}
	params := tenantq.RecordAuditParams{Action: e.Action, Entity: e.Entity, Summary: e.Summary, Changes: raw,
		Ip: p.IP}
	if p.UserID != 0 {
		params.UserID = &p.UserID
	}
	if p.GuardianID != 0 {
		params.GuardianID = &p.GuardianID
	}
	if p.StudentID != 0 {
		params.StudentID = &p.StudentID
	}
	if e.EntityID != 0 {
		params.EntityID = &e.EntityID
	}
	if rid := httpx.RequestID(ctx); rid != "" {
		params.RequestID = &rid
	}
	if err := q.RecordAudit(ctx, params); err != nil {
		return fmt.Errorf("audit: %s: %w", e.Action, err)
	}
	return nil
}
