package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/live"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
)

// InPlatform runs fn in one read-write platform-pool (BYPASSRLS) transaction; main binds it to
// platformdb.InPlatform.
type InPlatform func(ctx context.Context, fn func(pgx.Tx) error) error

// DBPipeline is the PipelineStore on the platform pool. Every query names the tenant (or the unit, for the
// platform-only bus_units and unit_rejects): tenant and unit come from bus_units at CONNECT.
type DBPipeline struct {
	DB       InPlatform
	FilesDir string // FILES_DIR: tap photos go under <tenant_id>/boarding_photo/… (docs/02 A11)
	// NoSOS: a unit SOS is stored as an event (result ignored) but raises no alert and no push — SOS is off for every
	// school in Phase 1 (config SOS_ENABLED=false, human decision 2026-12-18, docs/05 §7). Zero value: SOS on.
	NoSOS bool
}

// pgNoPartition is what Postgres raises for a row with no positions partition for its day.
const pgNoPartition = "23514"

func (s DBPipeline) StoreFixes(ctx context.Context, u Unit, tripID *int64, fixes []Fix, mustStoreAfter time.Time,
	notice *live.Notice, visits []StopVisit, alerts []AlertOp) (FixResult, error) {
	var res FixResult
	err := s.DB(ctx, func(tx pgx.Tx) error {
		res = FixResult{}
		p := platformq.InsertPositionsParams{TenantID: u.TenantID, UnitID: u.ID, VehicleID: u.VehicleID,
			TripID: tripID}
		row, err := insertFixes(ctx, tx, p, fixes)
		if isNoPartition(err) {
			// Rare (a unit replaying days-old fixes, or a clock fault): keep what fits, one fix per savepoint. A
			// recent fix must not be skipped: its partition is missing because the server is behind.
			for _, f := range fixes {
				r, err := insertFixes(ctx, tx, p, []Fix{f})
				switch {
				case isNoPartition(err) && !f.At.Before(mustStoreAfter):
					return ErrNoPartition
				case isNoPartition(err):
					res.NoPartition++
				case err != nil:
					return err
				default:
					res.BeforeAllocation += int(r.BeforeAllocation)
					row = r
				}
			}
			if res.NoPartition == len(fixes) { // nothing stored, so nothing learnt about the unit: no notice
				return nil
			}
			err = nil
		} else if err == nil {
			res.BeforeAllocation = int(row.BeforeAllocation)
		}
		if err != nil {
			return err
		}
		if !row.Found || !sameTrip(row.VehicleID, u.VehicleID) {
			res.Moved = true
			return nil
		}
		if len(visits) > 0 && tripID != nil && u.VehicleID != nil {
			b, err := json.Marshal(visits)
			if err != nil {
				return err
			}
			if _, err := platformq.New(tx).UpsertTripStops(ctx, b, u.TenantID, *tripID, *u.VehicleID); err != nil {
				return fmt.Errorf("trip stops: %w", err)
			}
		}
		if len(alerts) > 0 && u.VehicleID != nil && row.InstalledAt != nil {
			if err := writeAlertOps(ctx, platformq.New(tx), u.TenantID, *u.VehicleID, *row.InstalledAt,
				alerts); err != nil {
				return fmt.Errorf("alerts: %w", err)
			}
		}
		if notice != nil && (row.InstalledAt == nil || notice.At < row.InstalledAt.Unix()) {
			return nil // the newest fix predates the unit's install on this bus: stored without bus, not live
		}
		res.Notified = notice != nil
		return notify(ctx, tx, notice)
	})
	if errors.Is(err, ErrNoPartition) {
		return FixResult{}, err
	}
	if err != nil {
		return FixResult{}, fmt.Errorf("store fixes: %w", err)
	}
	return res, nil
}

// insertFixes inserts in a savepoint, so a missing partition doesn't abort the transaction.
func insertFixes(ctx context.Context, tx pgx.Tx, p platformq.InsertPositionsParams,
	fixes []Fix) (platformq.InsertPositionsRow, error) {
	b, err := json.Marshal(fixes)
	if err != nil {
		return platformq.InsertPositionsRow{}, err
	}
	p.Fixes = b
	sp, err := tx.Begin(ctx)
	if err != nil {
		return platformq.InsertPositionsRow{}, err
	}
	row, err := platformq.New(sp).InsertPositions(ctx, p)
	if err != nil {
		_ = sp.Rollback(ctx)
		return platformq.InsertPositionsRow{}, err
	}
	return row, sp.Commit(ctx)
}

func isNoPartition(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == pgNoPartition
}

func notify(ctx context.Context, tx pgx.Tx, n *live.Notice) error {
	if n == nil {
		return nil
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	return platformq.New(tx).NotifyLive(ctx, string(b))
}

func (s DBPipeline) TripStops(ctx context.Context, tenantID, vehicleID, tripID int64) (TripStopsState, error) {
	var out TripStopsState
	err := s.DB(ctx, func(tx pgx.Tx) error {
		rows, err := platformq.New(tx).TripStopsForDetect(ctx, tenantID, tripID, vehicleID)
		if err != nil {
			return err
		}
		out = TripStopsState{}
		for _, r := range rows {
			if r.StartedAt == nil {
				continue
			}
			out.Found, out.StartedAt = true, *r.StartedAt
			out.Stops = append(out.Stops, StopGeo{ID: r.ID, Lat: r.Lat, Lon: r.Lon, RadiusM: float64(r.RadiusM),
				OffsetS: int(r.OffsetS)})
			out.Arrived = append(out.Arrived, timeOrZero(r.ArrivedAt))
			out.Departed = append(out.Departed, timeOrZero(r.DepartedAt))
		}
		return nil
	})
	if err != nil {
		return TripStopsState{}, fmt.Errorf("trip stops: %w", err)
	}
	return out, nil
}

func timeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func (s DBPipeline) StartedTrip(ctx context.Context, tenantID, vehicleID int64, since time.Time) (*int64, error) {
	var id *int64
	err := s.DB(ctx, func(tx pgx.Tx) error {
		n, err := platformq.New(tx).StartedTripForVehicle(ctx, tenantID, vehicleID,
			pgtype.Date{Time: since, Valid: true})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		id = &n
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("started trip: %w", err)
	}
	return id, nil
}

func (s DBPipeline) SaveStatus(ctx context.Context, u Unit, at time.Time, status []byte, fw *string,
	notice *live.Notice) (bool, error) {
	var ok bool
	err := s.DB(ctx, func(tx pgx.Tx) error {
		n, err := platformq.New(tx).SaveUnitStatus(ctx, platformq.SaveUnitStatusParams{Status: status, At: at,
			FwVersion: fw, UnitID: u.ID, TenantID: u.TenantID})
		if err != nil || n == 0 {
			return err
		}
		ok = true
		return notify(ctx, tx, notice)
	})
	if err != nil {
		return false, fmt.Errorf("save unit status: %w", err)
	}
	return ok, nil
}

func (s DBPipeline) MarkOffline(ctx context.Context, u Unit, notice *live.Notice) (bool, error) {
	var ok bool
	err := s.DB(ctx, func(tx pgx.Tx) error {
		n, err := platformq.New(tx).MarkUnitOffline(ctx, u.ID, u.TenantID)
		if err != nil || n == 0 {
			return err
		}
		ok = true
		return notify(ctx, tx, notice)
	})
	if err != nil {
		return false, fmt.Errorf("mark unit offline: %w", err)
	}
	return ok, nil
}

func (s DBPipeline) MarkOnline(ctx context.Context, u Unit, at time.Time, notice *live.Notice) (bool, error) {
	var ok bool
	err := s.DB(ctx, func(tx pgx.Tx) error {
		n, err := platformq.New(tx).MarkUnitOnline(ctx, at, u.ID, u.TenantID)
		if err != nil || n == 0 {
			return err
		}
		ok = true
		return notify(ctx, tx, notice)
	})
	if err != nil {
		return false, fmt.Errorf("mark unit online: %w", err)
	}
	return ok, nil
}

func (s DBPipeline) SaveReject(ctx context.Context, r Reject) error {
	var loc *string
	if r.Location != "" {
		loc = &r.Location
	}
	err := s.DB(ctx, func(tx pgx.Tx) error {
		return platformq.New(tx).InsertUnitReject(ctx, platformq.InsertUnitRejectParams{UnitID: r.Unit.ID,
			Channel: r.Channel, Reason: r.Reason, Location: loc, Payload: r.Payload, ReceivedAt: r.Received})
	})
	if err != nil {
		return fmt.Errorf("save unit reject: %w", err)
	}
	return nil
}

// liveRow is a vehicle_live row as UpsertVehicleLive's jsonb_to_recordset reads it.
type liveRow struct {
	TenantID  int64     `json:"tenant_id"`
	VehicleID int64     `json:"vehicle_id"`
	UnitID    int64     `json:"unit_id"`
	TripID    *int64    `json:"trip_id"`
	At        time.Time `json:"at"`
	Lat       float64   `json:"la"`
	Lon       float64   `json:"lo"`
	Speed     *float64  `json:"sp"`
	Heading   *int      `json:"hd"`
	Online    bool      `json:"online"`
}

func (s DBPipeline) Flush(ctx context.Context, rows []live.Notice, seen []UnitSeen) error {
	lr := make([]liveRow, len(rows))
	for i, n := range rows {
		lr[i] = liveRow{TenantID: n.TenantID, VehicleID: n.VehicleID, UnitID: n.UnitID, TripID: n.TripID,
			At: time.Unix(n.At, 0).UTC(), Lat: n.Lat, Lon: n.Lon, Speed: n.SpeedKmh, Heading: n.Heading,
			Online: n.Online}
	}
	rb, err := json.Marshal(lr)
	if err != nil {
		return err
	}
	sb, err := json.Marshal(seen)
	if err != nil {
		return err
	}
	err = s.DB(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		if len(lr) > 0 {
			if _, err := q.UpsertVehicleLive(ctx, rb); err != nil {
				return err
			}
		}
		if len(seen) > 0 {
			if _, err := q.TouchUnitsSeen(ctx, sb); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("flush live: %w", err)
	}
	return nil
}

func (s DBPipeline) EnsurePartitions(ctx context.Context) error {
	return s.DB(ctx, func(tx pgx.Tx) error { return platformq.New(tx).EnsurePositionPartitions(ctx) })
}

func (s DBPipeline) SweepOffline(ctx context.Context, connected []int64) ([]live.Notice, []int64, error) {
	var out []live.Notice
	var units []int64
	err := s.DB(ctx, func(tx pgx.Tx) error {
		out = out[:0]
		q := platformq.New(tx)
		var err error
		if units, err = q.SweepOfflineUnits(ctx, connected); err != nil {
			return err
		}
		rows, err := q.SweepOfflineVehicles(ctx, connected)
		if err != nil {
			return err
		}
		for _, r := range rows {
			n := live.Notice{TenantID: r.TenantID, VehicleID: r.VehicleID, TripID: r.TripID, At: r.At.Unix(),
				Lat: r.Lat, Lon: r.Lon, Online: false}
			if r.UnitID != nil {
				n.UnitID = *r.UnitID
			}
			if r.SpeedKmh != nil {
				sp := float64(*r.SpeedKmh)
				n.SpeedKmh = &sp
			}
			if r.Heading != nil {
				hd := int(*r.Heading)
				n.Heading = &hd
			}
			if err := notify(ctx, tx, &n); err != nil {
				return err
			}
			out = append(out, n)
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("sweep offline: %w", err)
	}
	return out, units, nil
}
