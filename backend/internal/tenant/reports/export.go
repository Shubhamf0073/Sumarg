package reports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

type exportIn struct {
	ID int64 `path:"id" minimum:"1"`
}

var errStudent = httpx.NewError(http.StatusNotFound, "not_found", "No such student.")

// export is a parent's request for their child's records (docs/07 §3): every kept boarding with its trip's times.
// It writes student.exported in the same tx, so the export and its audit row stand or fall together.
func export(ctx context.Context, in *exportIn) (*csvOut, error) {
	p, err := auth.RequireWrite(ctx, perms.Reports)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	s, err := q.ExportStudent(ctx, in.ID, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errStudent
	}
	if err != nil {
		return nil, fmt.Errorf("reports: export student: %w", err)
	}
	rs, err := q.ExportStudentBoardings(ctx, s.ID, maxRows+1)
	if err != nil {
		return nil, fmt.Errorf("reports: export boardings: %w", err)
	}
	body, err := table([]string{"date", "route", "direction", "trip_id", "trip_status", "trip_started_at",
		"trip_ended_at", "event", "method", "time", "stop", "voided_at", "void_reason"}, len(rs), func(i int) []string {
		r := rs[i]
		return []string{r.Day, r.Route, r.Direction, strconv.FormatInt(r.TripID, 10), r.TripStatus, r.TripStartedAt,
			r.TripEndedAt, r.Kind, r.Method, r.At, str(r.Stop), r.VoidedAt, str(r.VoidReason)}
	})
	if err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "student.exported", Entity: "student", EntityID: s.ID,
		Summary: "Records exported for " + s.AdmissionNo, Changes: map[string]any{"rows": len(rs)}}); err != nil {
		return nil, err
	}
	return download("student_"+fileSafe(s.AdmissionNo)+".csv", body), nil
}

// AuditActor is who made an audited change.
type AuditActor struct {
	Kind string `json:"kind" enum:"user,guardian,previa,system"`
	ID   *int64 `json:"id,omitempty" doc:"the user or guardian; absent for previa and system"`
	Name string `json:"name"`
}

// AuditEntry is one audit_log row.
type AuditEntry struct {
	ID       int64      `json:"id"`
	At       time.Time  `json:"at"`
	Actor    AuditActor `json:"actor"`
	Action   string     `json:"action"`
	Entity   string     `json:"entity"`
	EntityID *int64     `json:"entity_id"`
	Summary  string     `json:"summary"`
	Changes  any        `json:"changes" doc:"what changed (JSON), null if nothing recorded"`
}

type auditIn struct {
	Before   int64  `query:"before" minimum:"0" doc:"cursor from the previous page's next"`
	Entity   string `query:"entity" maxLength:"40"`
	EntityID int64  `query:"entity_id" minimum:"0"`
	Action   string `query:"action" maxLength:"60"`
	Limit    int32  `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type auditOut struct {
	Body struct {
		Items []AuditEntry `json:"items"`
		Next  *int64       `json:"next" doc:"null on the last page"`
	}
}

func nonZero[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

func actor(r tenantq.ListAuditRow) AuditActor {
	switch {
	case r.UserID != nil:
		return AuditActor{Kind: "user", ID: r.UserID, Name: str(r.UserName)}
	case r.GuardianID != nil:
		return AuditActor{Kind: "guardian", ID: r.GuardianID, Name: str(r.GuardianName)}
	case r.PlatformUserID != nil:
		return AuditActor{Kind: "previa", Name: "Previa support"}
	default:
		return AuditActor{Kind: "system", Name: "System"}
	}
}

func auditList(ctx context.Context, in *auditIn) (*auditOut, error) {
	p, err := auth.Require(ctx, perms.Reports)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	rs, err := q.ListAudit(ctx, tenantq.ListAuditParams{Before: nonZero(in.Before), Entity: nonZero(in.Entity),
		EntityID: nonZero(in.EntityID), Action: nonZero(in.Action), Scope: p.Scope(), Lim: in.Limit + 1})
	if err != nil {
		return nil, fmt.Errorf("reports: audit: %w", err)
	}
	out := &auditOut{}
	out.Body.Items = make([]AuditEntry, 0, len(rs))
	for _, r := range rs {
		e := AuditEntry{ID: r.ID, At: r.At, Actor: actor(r), Action: r.Action, Entity: r.Entity, EntityID: r.EntityID,
			Summary: r.Summary}
		if len(r.Changes) > 0 {
			if err := json.Unmarshal(r.Changes, &e.Changes); err != nil {
				return nil, fmt.Errorf("reports: audit changes: %w", err)
			}
		}
		out.Body.Items = append(out.Body.Items, e)
	}
	if len(out.Body.Items) > int(in.Limit) {
		out.Body.Items = out.Body.Items[:in.Limit]
		n := out.Body.Items[in.Limit-1].ID
		out.Body.Next = &n
	}
	return out, nil
}

// fileSafe keeps a filename part to letters, digits, '-' and '_' (an admission number like "2024/117" → "2024_117").
func fileSafe(s string) string {
	b := []byte(s)
	for i, c := range b {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			b[i] = '_'
		}
	}
	return string(b)
}
