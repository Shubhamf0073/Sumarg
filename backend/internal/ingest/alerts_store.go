package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

// SpeedLimit is PipelineStore.SpeedLimit.
func (s DBPipeline) SpeedLimit(ctx context.Context, tenantID int64) (int, error) {
	var lim int32
	err := s.DB(ctx, func(tx pgx.Tx) error {
		var err error
		lim, err = platformq.New(tx).SpeedLimit(ctx, tenantID)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("speed limit: %w", err)
	}
	return int(lim), nil
}

// TripShape is PipelineStore.TripShape.
func (s DBPipeline) TripShape(ctx context.Context, tenantID, vehicleID, tripID int64) (TripShape, error) {
	var out TripShape
	err := s.DB(ctx, func(tx pgx.Tx) error {
		r, err := platformq.New(tx).TripRouteShape(ctx, tenantID, tripID, vehicleID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if r.StartedAt == nil {
			return nil
		}
		out = shapeFrom(*r.StartedAt, r.Polyline)
		return nil
	})
	if err != nil {
		return TripShape{}, fmt.Errorf("trip shape: %w", err)
	}
	return out, nil
}

// OpenEpisode is PipelineStore.OpenEpisode.
func (s DBPipeline) OpenEpisode(ctx context.Context, tenantID, vehicleID int64, kind string, trip *int64,
	since time.Time) (OpenEpisode, error) {
	var out OpenEpisode
	err := s.DB(ctx, func(tx pgx.Tx) error {
		r, err := platformq.New(tx).OpenEpisodeAlert(ctx, platformq.OpenEpisodeAlertParams{TenantID: tenantID,
			VehicleID: vehicleID, Kind: kind, Since: since, TripID: trip})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if r.SourceKey != nil {
			out = openEpisodeFrom(*r.SourceKey, r.At, r.Details)
		}
		return nil
	})
	if err != nil {
		return OpenEpisode{}, fmt.Errorf("open episode: %w", err)
	}
	return out, nil
}

// writeAlertOps writes a batch's episode changes in the fixes' transaction. A raise from before the unit's install
// on this bus is dropped (those fixes are stored without bus); a high alert queues the staff pushes with it.
func writeAlertOps(ctx context.Context, q *platformq.Queries, tenantID, vehicleID int64, installed time.Time,
	ops []AlertOp) error {
	for _, op := range ops {
		d, err := json.Marshal(op.Details)
		if err != nil {
			return err
		}
		if !op.Raise {
			if _, err := q.PatchEpisodeAlert(ctx, d, tenantID, op.Key, vehicleID); err != nil {
				return err
			}
			continue
		}
		if op.At.Before(installed) {
			continue
		}
		id, err := q.InsertEpisodeAlert(ctx, platformq.InsertEpisodeAlertParams{TenantID: tenantID, Kind: op.Kind,
			Severity: op.Severity, VehicleID: vehicleID, TripID: op.TripID, At: op.At, Lat: op.Lat, Lon: op.Lon,
			Details: d, SourceKey: op.Key})
		if errors.Is(err, pgx.ErrNoRows) {
			continue // raised by an earlier copy of this batch
		}
		if err != nil {
			return err
		}
		if _, err := q.QueueAlertStaffPush(ctx, tenantID, id); err != nil {
			return err
		}
	}
	return nil
}

// unitAlarm handles TAMPER, POWER_CUT and POWER_RESTORE from a unit on its bus (M4.3a, docs/05 §4; human decisions
// 2026-12-08): TAMPER → a high alert any time; POWER_CUT → a high alert only within a trip's window (else stored
// only); POWER_RESTORE → restored_at on the bus's power_cut alerts without one (they stay open for staff).
func unitAlarm(ctx context.Context, q *platformq.Queries, ev storedEvent, res *EventResult) error {
	var tripID *int64
	var kind string
	switch ev.Kind {
	case protocol.KindPowerRestore:
		patch, err := json.Marshal(map[string]time.Time{"restored_at": ev.At})
		if err != nil {
			return err
		}
		_, err = q.PowerRestored(ctx, platformq.PowerRestoredParams{Patch: patch, TenantID: ev.tenant,
			VehicleID: ev.bus, Since: ev.At.Add(-24 * time.Hour), RestoredAt: ev.At})
		return err
	case protocol.KindTamper:
		kind = "tamper"
		t, err := tripAt(ctx, q, ev, nil)
		if err != nil {
			return err
		}
		if t != nil {
			tripID = &t.ID
		}
	case protocol.KindPowerCut:
		kind = "power_cut"
		day := serviceDate(ev.At)
		id, err := q.TripWindowAt(ctx, platformq.TripWindowAtParams{TenantID: ev.tenant, VehicleID: ev.bus,
			DayBefore: pgtype.Date{Time: day.AddDate(0, 0, -1), Valid: true},
			Day:       pgtype.Date{Time: day, Valid: true}, At: ev.At})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // outside every trip window: stored only (a battery switched off for the night)
		}
		if err != nil {
			return err
		}
		tripID = &id
	default:
		return nil
	}
	id, err := q.InsertUnitAlert(ctx, platformq.InsertUnitAlertParams{TenantID: ev.tenant, Kind: kind,
		Severity: "high", VehicleID: ev.bus, TripID: tripID, At: ev.At, Lat: ev.Lat, Lon: ev.Lon,
		Details: []byte("{}"), SourceKey: ev.key})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // can't happen: the event was new
	}
	if err != nil {
		return err
	}
	if _, err := q.QueueAlertStaffPush(ctx, ev.tenant, id); err != nil {
		return err
	}
	res.Alerts++
	return q.SetEventOutcome(ctx, resultAlert, tripID, ev.tenant, ev.id)
}
