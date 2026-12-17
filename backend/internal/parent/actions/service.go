package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errChildNotFound        = httpx.NewError(http.StatusNotFound, "not_found", "No such child.")
	errAbsenceNotFound      = httpx.NewError(http.StatusNotFound, "not_found", "No such absence.")
	errAnnouncementNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such announcement.")
	errCutoff               = httpx.NewError(http.StatusConflict, "absence_cutoff",
		"It's too late to change that day: to-school until 6:00 AM, from-school until 12:00 noon.")
	errAbsenceExists = httpx.NewError(http.StatusConflict, "absence_exists",
		"Your child is already marked absent for that day.")
	errTooFar = httpx.NewError(http.StatusUnprocessableEntity, "date_invalid",
		"An absence can be marked for today or up to 30 days ahead.")
	errRequestOpen = httpx.NewError(http.StatusConflict, "request_open",
		"Your child already has an open request of this kind (see Requests).")
	errValue = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the values isn't accepted. Check the form and try again.")
	errStop = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"That stop isn't on a route of your child's campus in that direction.")
	errNoTx = errors.New("actions: no request transaction")
)

// begin checks the caller is a parent-app session that may write and takes the request transaction.
func begin(ctx context.Context) (*auth.Principal, *tenantq.Queries, error) {
	p, err := auth.RequireWrite(ctx, perms.Children)
	if err != nil {
		return nil, nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, nil, errNoTx
	}
	return p, tenantq.New(tx), nil
}

// ── absences ──

// CreateAbsence marks my active child absent for a day and direction before its cutoff, queues the absence_ack
// pushes to the child's guardians and records it in the audit log, all in the request transaction.
func CreateAbsence(ctx context.Context, in ParentAbsenceFields) (*ParentMarkedAbsence, error) {
	day, err := time.Parse(time.DateOnly, in.Date)
	if err != nil {
		return nil, errValue.Wrap(err)
	}
	p, q, err := begin(ctx)
	if err != nil {
		return nil, err
	}
	c, err := q.ParentAbsenceChild(ctx, in.StudentID, p.GuardianID) // locks the child: overlap check below is safe
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errChildNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("absence: child: %w", err)
	}
	switch {
	case !absenceOpen(day, c.NowIst.Time, in.Direction):
		return nil, errCutoff
	case absenceTooFar(day, c.NowIst.Time):
		return nil, errTooFar
	}
	reason := strings.TrimSpace(in.Reason)
	r, err := q.CreateAbsence(ctx, tenantq.CreateAbsenceParams{StudentID: c.ID, OnDate: pgtype.Date{Time: day, Valid: true},
		Direction: in.Direction, GuardianID: p.GuardianID, Reason: reason})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errAbsenceExists
	}
	if err != nil {
		return nil, fmt.Errorf("absence: insert: %w", err)
	}
	if _, err := q.QueueAbsenceAck(ctx, r.ID); err != nil {
		return nil, fmt.Errorf("absence: ack pushes: %w", err)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "absence.created", Entity: "absence", EntityID: r.ID,
		Summary: fmt.Sprintf("Parent marked student %d absent on %s (%s)", c.ID, in.Date, in.Direction),
		Changes: map[string]any{"after": map[string]any{"student_id": c.ID, "on_date": in.Date,
			"direction": in.Direction, "reason": reason}}}); err != nil {
		return nil, err
	}
	return &ParentMarkedAbsence{ID: r.ID, StudentID: c.ID, OnDate: r.OnDate.Time.Format(time.DateOnly), Direction: r.Direction,
		Reason: r.Reason}, nil
}

// CancelAbsence cancels a standing absence of my active child before its cutoff (the row is kept).
func CancelAbsence(ctx context.Context, id int64) error {
	p, q, err := begin(ctx)
	if err != nil {
		return err
	}
	a, err := q.ParentAbsenceForCancel(ctx, id, p.GuardianID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errAbsenceNotFound
	}
	if err != nil {
		return fmt.Errorf("absence cancel: %w", err)
	}
	if !absenceOpen(a.OnDate.Time, a.NowIst.Time, a.Direction) {
		return errCutoff
	}
	n, err := q.CancelAbsence(ctx, a.ID)
	if err != nil {
		return fmt.Errorf("absence cancel: update: %w", err)
	}
	if n == 0 {
		return errAbsenceNotFound // locked above: not reached
	}
	day := a.OnDate.Time.Format(time.DateOnly)
	return audit.Record(ctx, q, p, audit.Entry{Action: "absence.cancelled", Entity: "absence", EntityID: a.ID,
		Summary: fmt.Sprintf("Parent cancelled student %d's absence on %s (%s)", a.StudentID, day, a.Direction),
		Changes: map[string]any{"before": map[string]any{"student_id": a.StudentID, "on_date": day,
			"direction": a.Direction}}})
}

// ── requests ──

// requestDetails builds the stored details of a request of kind from the fields the parent sent: only the
// fields that kind takes, each required one present (human decision 2026-12-17).
func requestDetails(kind string, d ParentRequestDetails) (map[string]any, error) {
	note := strings.TrimSpace(d.Note)
	out := map[string]any{"note": note}
	switch kind {
	case "stop_change":
		if d.Direction == "" || (d.StopID == nil && note == "") {
			return nil, errValue
		}
		out["direction"] = d.Direction
		if d.StopID != nil {
			out["stop_id"] = *d.StopID
		}
	case "pickup_person":
		name := strings.TrimSpace(d.Name)
		if name == "" || d.Mobile == "" || d.Relation == "" {
			return nil, errValue
		}
		out["name"], out["mobile"], out["relation"] = name, d.Mobile, d.Relation
	case "contact":
		if note == "" {
			return nil, errValue
		}
		if d.Mobile != "" {
			out["mobile"] = d.Mobile
		}
	case "other":
		if note == "" {
			return nil, errValue
		}
	default:
		return nil, errValue
	}
	return out, nil
}

// CreateRequest files a request to the school for my active child; one open request per child per kind.
func CreateRequest(ctx context.Context, in ParentRequestFields) (*ParentRequest, error) {
	details, err := requestDetails(in.Kind, in.Details)
	if err != nil {
		return nil, err
	}
	p, q, err := begin(ctx)
	if err != nil {
		return nil, err
	}
	c, err := q.ParentRequestChild(ctx, in.StudentID, p.GuardianID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errChildNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("request: child: %w", err)
	}
	if in.Kind == "stop_change" && in.Details.StopID != nil {
		s, err := q.ParentRequestStop(ctx, *in.Details.StopID, c.CampusID, in.Details.Direction)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errStop
		}
		if err != nil {
			return nil, fmt.Errorf("request: stop: %w", err)
		}
		details["stop_name"] = s.Name
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return nil, fmt.Errorf("request: details: %w", err)
	}
	r, err := q.CreateRequest(ctx, c.ID, p.GuardianID, in.Kind, raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errRequestOpen
	}
	if err != nil {
		return nil, fmt.Errorf("request: insert: %w", err)
	}
	// The pickup person's mobile stays in the request; the audit row names the kind only.
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "request.created", Entity: "request", EntityID: r.ID,
		Summary: fmt.Sprintf("Parent sent a %s request for student %d", in.Kind, c.ID),
		Changes: map[string]any{"after": map[string]any{"student_id": c.ID, "kind": in.Kind}}}); err != nil {
		return nil, err
	}
	return &ParentRequest{ID: r.ID, StudentID: c.ID, SentBy: p.Name, Kind: in.Kind, Details: details, Status: r.Status, CreatedAt: r.CreatedAt}, nil
}

// ListRequests is every request of the last 90 days for my active children, whoever of the child's guardians sent
// it, newest first.
func ListRequests(ctx context.Context) ([]ParentRequest, error) {
	p, err := auth.Require(ctx, perms.Children)
	if err != nil {
		return nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	rows, err := tenantq.New(tx).ParentRequests(ctx, p.GuardianID)
	if err != nil {
		return nil, fmt.Errorf("requests: %w", err)
	}
	out := make([]ParentRequest, 0, len(rows))
	for _, r := range rows {
		x := ParentRequest{ID: r.ID, StudentID: r.StudentID, StudentName: r.StudentName, SentBy: r.SentBy, Kind: r.Kind,
			Details: map[string]any{}, Status: r.Status, Response: r.Response, CreatedAt: r.CreatedAt, HandledAt: r.HandledAt}
		if err := json.Unmarshal(r.Details, &x.Details); err != nil {
			return nil, fmt.Errorf("requests: details of %d: %w", r.ID, err)
		}
		out = append(out, x)
	}
	return out, nil
}

// ── settings, announcements ──

// SetLanguage sets my app and push language; the same language again changes nothing and isn't audited.
func SetLanguage(ctx context.Context, lang string) error {
	p, q, err := begin(ctx)
	if err != nil {
		return err
	}
	before, err := q.SetGuardianLanguage(ctx, lang, p.GuardianID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("settings: language: %w", err)
	}
	return audit.Record(ctx, q, p, audit.Entry{Action: "guardian.language_changed", Entity: "guardian",
		EntityID: p.GuardianID, Summary: "Parent changed the app language to " + lang,
		Changes: map[string]any{"before": map[string]any{"language": before}, "after": map[string]any{"language": lang}}})
}

// MarkAnnouncementRead records that I have read one of my announcements (whole school, or a campus/route of one of
// my children); again is a no-op. Not audited: it changes nothing anyone else sees.
func MarkAnnouncementRead(ctx context.Context, id int64) error {
	p, q, err := begin(ctx)
	if err != nil {
		return err
	}
	found, err := q.MarkAnnouncementRead(ctx, id, p.GuardianID)
	if err != nil {
		return fmt.Errorf("announcement read: %w", err)
	}
	if !found {
		return errAnnouncementNotFound
	}
	return nil
}
