package marks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/notonbus"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errNotFound   = httpx.NewError(http.StatusNotFound, "not_found", "No such trip.")
	errNotStarted = httpx.NewError(http.StatusConflict, "trip_not_started", "This trip isn't running.")
	errNoStudent  = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"Choose the student, or scan the QR on their ID card.")
	errNoQR = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"Scan the QR on the student's ID card.")
	errPosition  = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "Send lat and lon together.")
	errQR        = httpx.NewError(http.StatusUnprocessableEntity, "qr_invalid", "This isn't a student ID card of this school.")
	errNotRoster = httpx.NewError(http.StatusUnprocessableEntity, "not_on_roster", "This student isn't on this trip.")
	errNoTx      = errors.New("crew marks: no request transaction")
)

// sourceKey makes the Idempotency-Key the boarding's: per user, so two phones can't collide (docs/schema.sql).
func sourceKey(userID int64, key string) string {
	return "app:" + strconv.FormatInt(userID, 10) + ":" + key
}

// parseQR splits an ID card's QR "<school code>:<admission no>" and checks the school (codes are lower case).
func parseQR(qr, school string) (string, bool) {
	code, adm, ok := strings.Cut(strings.TrimSpace(qr), ":")
	adm = strings.TrimSpace(adm)
	if !ok || adm == "" || !strings.EqualFold(strings.TrimSpace(code), school) {
		return "", false
	}
	return adm, true
}

// decide is the tap rule (docs/05 §3) for a mark after the student's last boarding on the trip (nil = none):
// within MinRideS of it (recent) → duplicate, after a board → alight, else board.
func decide(last *tenantq.CrewLastBoardingRow) string {
	switch {
	case last == nil:
		return "board"
	case last.Recent:
		return "duplicate"
	case last.Kind == "board":
		return "alight"
	default:
		return "board"
	}
}

// mark records the crew's manual mark on their running trip, decided by the tap rule, with the parents' pushes in the
// same transaction. A retry with the same key returns the first boarding and writes nothing.
func mark(ctx context.Context, tripID int64, key string, in MarkRequest) (*MarkResult, error) {
	if (in.Lat == nil) != (in.Lon == nil) {
		return nil, errPosition
	}
	if in.Reason == "qr" && in.QR == nil {
		return nil, errNoQR
	}
	if in.Reason != "qr" && in.StudentID == nil {
		return nil, errNoStudent
	}
	p, err := auth.RequireWrite(ctx, perms.CrewTrips)
	if err != nil {
		return nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	q := tenantq.New(tx)
	t, err := q.CrewMarkTrip(ctx, tripID, p.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("crew marks: trip: %w", err)
	}
	sk := sourceKey(p.UserID, key)
	if b, err := q.ManualBoardingByKey(ctx, sk); err == nil {
		return &MarkResult{Result: b.Kind, Boarding: &MarkedBoarding{ID: b.ID, Kind: b.Kind, At: b.At, Method: b.Method,
			StopID: b.StopID}}, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("crew marks: retry: %w", err)
	}
	if t.Status != "started" {
		return nil, errNotStarted
	}

	var adm *string
	if in.QR != nil {
		code, err := q.SchoolCode(ctx)
		if err != nil {
			return nil, fmt.Errorf("crew marks: school code: %w", err)
		}
		a, ok := parseQR(*in.QR, code)
		if !ok {
			return nil, errQR
		}
		adm = &a
	}
	student, err := q.CrewRosterStudent(ctx, tripID, in.StudentID, adm)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotRoster
	}
	if err != nil {
		return nil, fmt.Errorf("crew marks: roster: %w", err)
	}

	if err := q.LockStudentBoardings(ctx, locks.StudentBoardings(student)); err != nil {
		return nil, fmt.Errorf("crew marks: lock: %w", err)
	}
	var last *tenantq.CrewLastBoardingRow
	l, err := q.CrewLastBoarding(ctx, locks.MinRideS, tripID, student)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("crew marks: last: %w", err)
	default:
		last = &l
	}
	kind := decide(last)
	if kind == "duplicate" {
		return &MarkResult{Result: kind, Boarding: &MarkedBoarding{ID: last.ID, Kind: last.Kind, At: last.At,
			Method: last.Method, StopID: last.StopID}}, nil
	}

	var stop *int64
	if in.Lat != nil {
		id, err := q.CrewNearestStop(ctx, *in.Lat, *in.Lon, t.RouteID)
		switch {
		case errors.Is(err, pgx.ErrNoRows): // off-stop
		case err != nil:
			return nil, fmt.Errorf("crew marks: stop: %w", err)
		default:
			stop = &id
		}
	}
	b, err := q.InsertManualBoarding(ctx, tenantq.InsertManualBoardingParams{TripID: tripID, StudentID: student,
		Kind: kind, StopID: stop, Lat: in.Lat, Lon: in.Lon, SourceKey: sk, UserID: p.UserID})
	if err != nil {
		return nil, fmt.Errorf("crew marks: insert: %w", err)
	}
	if _, err := q.QueueManualBoardingNotices(ctx, b.ID); err != nil {
		return nil, fmt.Errorf("crew marks: notices: %w", err)
	}
	if _, err := q.QueueManualFromSchoolStarted(ctx, b.ID); err != nil {
		return nil, fmt.Errorf("crew marks: trip started: %w", err)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "boarding.manual", Entity: "boarding", EntityID: b.ID,
		Summary: "Manual " + kind + " from the driver app", Changes: map[string]any{"trip_id": tripID,
			"student_id": student, "kind": kind, "reason": in.Reason}}); err != nil {
		return nil, err
	}
	if err := clearNotOnBus(ctx, q, p.TenantID, student, t.VehicleID, tripID, b.At); err != nil {
		return nil, err
	}
	return &MarkResult{Result: kind, Boarding: &MarkedBoarding{ID: b.ID, Kind: b.Kind, At: b.At, Method: b.Method,
		StopID: b.StopID}}, nil
}

// clearNotOnBus clears any open M8R.14 trip_not_boarded row for the student on the same service day and direction,
// strictly under advisory lock space 4 (taken at the end of mark, after LockStudentBoardings space 1).
func clearNotOnBus(ctx context.Context, q *tenantq.Queries, tenantID, studentID, vehicleID, tripID int64,
	at time.Time) error {
	if err := q.LockTenantNotOnBus(ctx, locks.TenantNotOnBus(tenantID)); err != nil {
		return fmt.Errorf("crew marks: not_on_bus lock: %w", err)
	}
	rows, err := q.ClearOpenNotOnBusOnTrip(ctx, at, vehicleID, tripID, studentID)
	if err != nil {
		return fmt.Errorf("crew marks: not_on_bus clear: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	tripIDs := make([]int64, 0, len(rows))
	for _, r := range rows {
		tripIDs = append(tripIDs, r.TripID)
	}
	slices.Sort(tripIDs)
	tripIDs = slices.Compact(tripIDs)
	tid := tripID
	entry := []notonbus.ClearedEntry{{StudentID: studentID, VehicleID: vehicleID, TripID: &tid, At: at}}
	for _, affectedTripID := range tripIDs {
		alert, err := q.LockNotOnBusAlert(ctx, affectedTripID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("crew marks: not_on_bus alert: %w", err)
		}
		updated, sid, rem, changed, err := notonbus.ApplyClearance(alert.Details, entry)
		if err != nil {
			return fmt.Errorf("crew marks: not_on_bus details: %w", err)
		}
		if !changed {
			continue
		}
		if err := q.UpdateNotOnBusAlert(ctx, tenantq.UpdateNotOnBusAlertParams{
			ID:         alert.ID,
			StudentID:  sid,
			Details:    updated,
			Resolve:    rem == 0,
			At:         at,
			Resolution: notonbus.ResolutionAuto,
		}); err != nil {
			return fmt.Errorf("crew marks: not_on_bus update: %w", err)
		}
	}
	return nil
}
