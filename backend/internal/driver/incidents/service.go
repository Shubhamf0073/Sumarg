package incidents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/filestore"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// maxPhotoBytes is S11's limit (docs/07): photos are JPEGs of at most 64 KB.
const maxPhotoBytes = 64 << 10

var (
	errNotFound  = httpx.NewError(http.StatusNotFound, "not_found", "No such trip.")
	errTooMany   = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "Send at most 4 photos.")
	errPhoto     = httpx.NewError(http.StatusUnprocessableEntity, "photo_invalid", "Each photo must be a JPEG of at most 64 KB.")
	errDesc      = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "Describe what happened (up to 1000 characters).")
	errNoTx      = errors.New("crew incidents: no request transaction")
	errNoFileDir = errors.New("crew incidents: FILES_DIR not provided")
)

// sourceKey makes the Idempotency-Key the incident's: per user, so two phones can't collide.
func sourceKey(userID int64, key string) string {
	return "app-incident:" + strconv.FormatInt(userID, 10) + ":" + key
}

// readPhoto reads one upload whole and checks it is a JPEG of at most 64 KB (magic bytes, not the header's type).
func readPhoto(f huma.FormFile) ([]byte, error) {
	if f.File == nil || f.Size > maxPhotoBytes {
		return nil, errPhoto
	}
	b, err := io.ReadAll(io.LimitReader(f.File, maxPhotoBytes+1))
	if err != nil {
		return nil, fmt.Errorf("crew incidents: read photo: %w", err)
	}
	if len(b) == 0 || len(b) > maxPhotoBytes || !bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}) {
		return nil, errPhoto
	}
	return b, nil
}

// report stores the crew's incident on their trip (as SOS: a given one, else the running one, else today's nearest,
// else none) with its photos. A retry with the same key returns the first incident and stores nothing. A photo is
// written to disk before the transaction commits; its path is fixed per key and index, so a retry after a failed
// commit rewrites the same file instead of leaving another.
func report(ctx context.Context, key string, in IncidentForm) (*CrewIncident, error) {
	if len(in.Photos) > MaxPhotos {
		return nil, errTooMany
	}
	if len([]rune(in.Description)) > 1000 || in.Description == "" {
		return nil, errDesc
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
	if r, err := q.IncidentByKey(ctx, sk); err == nil {
		return &CrewIncident{ID: r.ID, At: r.At, Kind: r.Kind, Status: r.Status, TripID: r.TripID,
			Photos: int(r.Photos)}, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("crew incidents: retry: %w", err)
	}

	var given *int64
	if in.TripID > 0 {
		given = &in.TripID
	}
	var tripID, busID *int64
	t, err := q.CrewSOSTrip(ctx, given, p.UserID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if given != nil {
			return nil, errNotFound
		}
	case err != nil:
		return nil, fmt.Errorf("crew incidents: trip: %w", err)
	default:
		tripID, busID = &t.ID, &t.VehicleID
	}

	photos := make([][]byte, len(in.Photos))
	for i, f := range in.Photos {
		if photos[i], err = readPhoto(f); err != nil {
			return nil, err
		}
	}
	ids := make([]int64, 0, len(photos))
	if len(photos) > 0 {
		dir := filesDir(ctx)
		if dir == "" {
			return nil, errNoFileDir
		}
		for i, b := range photos {
			storage := fmt.Sprintf("%d/incident_photo/%d/%s-%d.jpg", p.TenantID, p.UserID, key, i)
			if err := filestore.WriteDurably(filepath.Join(dir, filepath.FromSlash(storage)), b); err != nil {
				return nil, fmt.Errorf("crew incidents: write photo: %w", err)
			}
			sum := sha256.Sum256(b)
			id, err := q.InsertIncidentPhoto(ctx, storage, int32(len(b)), sum[:], sk+":"+strconv.Itoa(i)) //nolint:gosec // ≤ 64 KB
			if err != nil {
				return nil, fmt.Errorf("crew incidents: photo row: %w", err)
			}
			ids = append(ids, id)
		}
	}
	id, err := q.InsertIncident(ctx, tenantq.InsertIncidentParams{TripID: tripID, VehicleID: busID, Kind: in.Kind,
		Description: in.Description, PhotoFileIds: ids, UserID: p.UserID, SourceKey: sk})
	if errors.Is(err, pgx.ErrNoRows) { // a concurrent request with the same key made it first
		return byKey(ctx, q, sk)
	}
	if err != nil {
		return nil, fmt.Errorf("crew incidents: insert: %w", err)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "incident.reported", Entity: "incident", EntityID: id,
		Summary: "CrewIncident reported from the driver app", Changes: map[string]any{"trip_id": tripID,
			"kind": in.Kind, "photos": len(ids)}}); err != nil {
		return nil, err
	}
	return byKey(ctx, q, sk)
}

func byKey(ctx context.Context, q *tenantq.Queries, sk string) (*CrewIncident, error) {
	r, err := q.IncidentByKey(ctx, sk)
	if err != nil {
		return nil, fmt.Errorf("crew incidents: read: %w", err)
	}
	return &CrewIncident{ID: r.ID, At: r.At, Kind: r.Kind, Status: r.Status, TripID: r.TripID, Photos: int(r.Photos)}, nil
}
