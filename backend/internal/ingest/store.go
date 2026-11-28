package ingest

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
)

// InPlatformRead runs fn in one read-only platform-pool (BYPASSRLS) transaction; main binds it to
// platformdb.InPlatformReadOnly.
type InPlatformRead func(ctx context.Context, fn func(pgx.Tx) error) error

// DBUnits is the UnitStore on the platform pool: one indexed read (bus_units.uid is UNIQUE) per CONNECT.
type DBUnits struct{ DB InPlatformRead }

func (s DBUnits) UnitForAuth(ctx context.Context, uid string) (UnitRecord, error) {
	var rec UnitRecord
	err := s.DB(ctx, func(tx pgx.Tx) error {
		r, err := platformq.New(tx).UnitForAuth(ctx, uid)
		if err != nil {
			return err
		}
		rec = UnitRecord{ID: r.ID, UID: r.Uid, SecretHash: r.SecretHash, TenantID: r.TenantID,
			VehicleID: r.VehicleID, Status: r.Status}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return UnitRecord{}, ErrUnknownUnit
	}
	if err != nil {
		return UnitRecord{}, fmt.Errorf("unit for auth: %w", err)
	}
	return rec, nil
}
