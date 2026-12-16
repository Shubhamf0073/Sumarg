package sos

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such trip.")
	errPosition = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "Send lat and lon together.")
	errNoTx     = errors.New("crew sos: no request transaction")
)

// sourceKey makes the Idempotency-Key the alert's: per user, so two phones can't collide.
func sourceKey(userID int64, key string) string {
	return "app-sos:" + strconv.FormatInt(userID, 10) + ":" + key
}

// raise records the crew member's SOS on their trip (a given one, else the running one, else today's nearest; none →
// no trip or bus) with the phone's position or the bus's last fix, and queues the first round of staff pushes in the
// same transaction (docs/05 §7). A retry with the same key returns the first alert and queues nothing.
func raise(ctx context.Context, key string, in Request) (*Alert, error) {
	if (in.Lat == nil) != (in.Lon == nil) {
		return nil, errPosition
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
	sk := sourceKey(p.UserID, key)
	var tripID, busID *int64
	t, err := q.CrewSOSTrip(ctx, in.TripID, p.UserID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if in.TripID != nil {
			return nil, errNotFound
		}
	case err != nil:
		return nil, fmt.Errorf("crew sos: trip: %w", err)
	default:
		tripID, busID = &t.ID, &t.VehicleID
	}
	id, err := q.RaiseCrewSOS(ctx, tenantq.RaiseCrewSOSParams{VehicleID: busID, TripID: tripID, Lat: in.Lat,
		Lon: in.Lon, UserID: p.UserID, SourceKey: sk})
	fresh := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("crew sos: raise: %w", err)
	}
	if fresh {
		if _, err := q.QueueCrewSOSPush(ctx, id); err != nil {
			return nil, fmt.Errorf("crew sos: push: %w", err)
		}
		if err := audit.Record(ctx, q, p, audit.Entry{Action: "alert.sos", Entity: "alert", EntityID: id,
			Summary: "SOS from the driver app", Changes: map[string]any{"trip_id": tripID}}); err != nil {
			return nil, err
		}
	}
	a, err := q.CrewSOSByKey(ctx, sk)
	if err != nil {
		return nil, fmt.Errorf("crew sos: read: %w", err)
	}
	return &Alert{ID: a.ID, At: a.At, TripID: a.TripID, Status: a.Status}, nil
}
