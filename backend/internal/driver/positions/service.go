package positions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

const (
	earthRadiusM          = 6371000.0
	maxAccuracyM  float32 = 200
	preStartGrace         = 5 * time.Minute
	maxFixAge             = 24 * time.Hour
)

// haversineM returns the great-circle distance in metres between two WGS84 coordinates (matching the SQL formula).
func haversineM(lat1, lon1, lat2, lon2 float64) float64 {
	const rad = math.Pi / 180
	dLat := (lat2 - lat1) * rad / 2
	dLon := (lon2 - lon1) * rad / 2
	a := math.Sin(dLat)*math.Sin(dLat) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon)*math.Sin(dLon)
	if a < 0 {
		a = 0
	} else if a > 1 {
		a = 1
	}
	return 2 * earthRadiusM * math.Asin(math.Sqrt(a))
}

// anyFixInCampus reports whether at least one valid fix lies within the campus geofence radius.
func anyFixInCampus(fixes []cleanFix, campusLat, campusLon float64, geofenceM int32) bool {
	limit := float64(geofenceM)
	for _, f := range fixes {
		if haversineM(campusLat, campusLon, f.Lat, f.Lon) <= limit {
			return true
		}
	}
	return false
}

var (
	errNotFound    = httpx.NewError(http.StatusNotFound, "not_found", "No such trip.")
	errNotStarted  = httpx.NewError(http.StatusConflict, "trip_not_started", "This trip isn't running.")
	errRateLimited = httpx.NewError(http.StatusTooManyRequests, "rate_limited", "Too many location updates.")
	errNoTx        = errors.New("crew positions: no request transaction")
)

type cleanFix struct {
	At        time.Time `json:"at"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	AccuracyM *float32  `json:"accuracy_m,omitempty"`
}

// filterFixes keeps plausible, accurate, in-window fixes for the running trip and deduplicates by timestamp (UTC),
// preferring the sharper accuracy when two fixes share the exact same timestamp. Pure: host-tested.
func filterFixes(in []FixIn, now time.Time, startedAt *time.Time) []cleanFix {
	now = now.UTC()
	oldest := now.Add(-maxFixAge)
	if startedAt != nil {
		if grace := startedAt.UTC().Add(-preStartGrace); grace.After(oldest) {
			oldest = grace
		}
	}
	byAt := make(map[int64]int, len(in))
	out := make([]cleanFix, 0, len(in))
	rawAt := make([]time.Time, 0, len(in))
	for _, f := range in {
		if f.At.IsZero() {
			continue
		}
		if math.IsNaN(f.Lat) || math.IsInf(f.Lat, 0) || math.IsNaN(f.Lon) || math.IsInf(f.Lon, 0) {
			continue
		}
		if f.Lat < -90 || f.Lat > 90 || f.Lon < -180 || f.Lon > 180 || (f.Lat == 0 && f.Lon == 0) {
			continue
		}
		if f.AccuracyM != nil {
			a := float64(*f.AccuracyM)
			if math.IsNaN(a) || math.IsInf(a, 0) || *f.AccuracyM < 0 || *f.AccuracyM > maxAccuracyM {
				continue
			}
		}
		orig := f.At.UTC()
		at := orig
		if at.After(now) {
			at = now
		}
		if at.Before(oldest) {
			continue
		}
		cf := cleanFix{At: at, Lat: f.Lat, Lon: f.Lon, AccuracyM: f.AccuracyM}
		key := at.UnixNano()
		if idx, exists := byAt[key]; exists {
			switch {
			case orig.After(rawAt[idx]):
				// Multiple fast-clock fixes clamped to now: prefer the chronologically newest fix.
				out[idx] = cf
				rawAt[idx] = orig
			case orig.Equal(rawAt[idx]):
				prev := out[idx].AccuracyM
				if cf.AccuracyM != nil && (prev == nil || *cf.AccuracyM < *prev) {
					out[idx] = cf
				}
			}
			continue
		}
		byAt[key] = len(out)
		out = append(out, cf)
		rawAt = append(rawAt, orig)
	}
	return out
}

func rateKey(tenantID, userID int64) string {
	return strconv.FormatInt(tenantID, 10) + ":" + strconv.FormatInt(userID, 10)
}

func report(ctx context.Context, tripID int64, in ReportRequest) (*ReportResult, error) {
	p, err := auth.RequireWrite(ctx, perms.CrewTrips)
	if err != nil {
		return nil, err
	}
	d := getDeps(ctx)
	if d.limit != nil && !d.limit.Allow(rateKey(p.TenantID, p.UserID)) {
		return nil, errRateLimited
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	q := tenantq.New(tx)
	t, err := q.CrewPositionTrip(ctx, p.UserID, tripID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("crew positions: trip: %w", err)
	}
	if t.Status != "started" {
		return nil, errNotStarted
	}

	now := d.clk.Now().UTC()
	valid := filterFixes(in.Fixes, now, t.StartedAt)
	if len(valid) == 0 {
		return &ReportResult{Stored: 0, Ignored: len(in.Fixes)}, nil
	}
	payload, err := json.Marshal(valid)
	if err != nil {
		return nil, fmt.Errorf("crew positions: marshal: %w", err)
	}
	stored, err := q.InsertTripCrewPositions(ctx, tripID, t.CrewID, now, payload)
	if err != nil {
		return nil, fmt.Errorf("crew positions: insert: %w", err)
	}
	if stored > 0 && anyFixInCampus(valid, t.CampusLat, t.CampusLon, t.CampusGeofenceM) {
		if err := q.NotifyTrips(ctx); err != nil {
			return nil, fmt.Errorf("crew positions: notify trips: %w", err)
		}
	}
	return &ReportResult{Stored: int(stored), Ignored: len(in.Fixes) - int(stored)}, nil
}
