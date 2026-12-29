// Package dashboard is the portal's home command center (docs/04 "School portal", M6.1, M8R.34): summary counts,
// rider accountability, empty-bus sweep & Rev R antenna health, 30-day compliance rollups, today's operational trips,
// 30-min IST boarding activity buckets, and top open alerts — all in <= 4 SQL statements inside the caller's scope.
package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// Path is the dashboard's route.
const Path = "/api/school/dashboard"

// Register adds the dashboard operation.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "dashboard-get", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "The interactive dashboard aggregates in my scope (<= 4 SQL statements)",
		Errors: []int{
			http.StatusUnauthorized, http.StatusForbidden,
			http.StatusNotFound, http.StatusUnprocessableEntity,
		},
	}, get)
}

// RiderSummary aggregates today's leg-level rider counts across non-cancelled trips in scope.
type RiderSummary struct {
	ExpectedToday int32 `json:"expected_today"`
	BoardedToday  int32 `json:"boarded_today"`
	AlightedToday int32 `json:"alighted_today"`
	AbsentToday   int32 `json:"absent_today"`
	NotOnBusToday int32 `json:"not_on_bus_today"`
}

// SweepSummary reports empty-bus sweep completions, open left-on-bus alerts, and Rev R antenna/reader warnings.
type SweepSummary struct {
	EmptyScansClear  int32 `json:"empty_scans_clear"`
	LeftOnBusOpen    int32 `json:"left_on_bus_open"`
	UnitsAntennaWarn int32 `json:"units_antenna_warn"`
}

// ComplianceSummary tracks active vehicles and crew with documents/licences expiring within 30 days (or expired).
type ComplianceSummary struct {
	VehicleDocsExpiring30d  int32 `json:"vehicle_docs_expiring_30d"`
	CrewLicencesExpiring30d int32 `json:"crew_licences_expiring_30d"`
}

// ActiveTrip is one row in today's interactive operations board (max 120).
type ActiveTrip struct {
	TripID          int64      `json:"trip_id"`
	RouteID         int64      `json:"route_id"`
	RouteCode       string     `json:"route_code"`
	RouteName       string     `json:"route_name"`
	Direction       string     `json:"direction" enum:"to_school,from_school"`
	Status          string     `json:"status" enum:"scheduled,started,completed,cancelled"`
	PlannedStart    string     `json:"planned_start" doc:"HH:MM, IST"`
	StartedAt       *time.Time `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at"`
	StartedBy       *string    `json:"started_by"`
	VehicleID       int64      `json:"vehicle_id"`
	BusLabel        string     `json:"bus_label"`
	BusRegNo        string     `json:"bus_reg_no"`
	UnitUID         *string    `json:"unit_uid"`
	UnitOnline      bool       `json:"unit_online"`
	ExpectedRiders  int32      `json:"expected_riders"`
	BoardedCount    int32      `json:"boarded_count"`
	AlightedCount   int32      `json:"alighted_count"`
	AbsentCount     int32      `json:"absent_count"`
	NotOnBusCount   int32      `json:"not_on_bus_count"`
	EmptySweepClear bool       `json:"empty_sweep_clear"`
	StopsTotal      int32      `json:"stops_total"`
	StopsDone       int32      `json:"stops_done"`
	NextStopSeq     *int32     `json:"next_stop_seq"`
	NextStopName    *string    `json:"next_stop_name"`
	ETANextAt       *time.Time `json:"eta_next_at"`
	LastEventAt     *time.Time `json:"last_event_at"`
}

// ActivityBucket holds non-voided boarding/alighting counts for a 30-minute IST slot today.
type ActivityBucket struct {
	BucketIST string `json:"bucket_ist" doc:"HH:MM, IST (30-min slot start)"`
	Boards    int32  `json:"boards"`
	Alights   int32  `json:"alights"`
}

// OpenAlert is one row in the top-10 triage rail (critical -> high -> normal, newest first).
type OpenAlert struct {
	ID           int64     `json:"id"`
	Kind         string    `json:"kind"`
	Severity     string    `json:"severity" enum:"critical,high,normal"`
	Status       string    `json:"status" enum:"open,acknowledged"`
	Message      string    `json:"message"`
	At           time.Time `json:"at"`
	VehicleLabel *string   `json:"vehicle_label"`
	RouteCode    *string   `json:"route_code"`
	TripID       *int64    `json:"trip_id"`
}

// Dashboard is the home screen's counts and interactive command-center payloads.
type Dashboard struct {
	Alerts struct {
		Open     int32 `json:"open" doc:"not resolved"`
		Critical int32 `json:"critical"`
		High     int32 `json:"high"`
	} `json:"alerts"`
	Trips struct {
		Scheduled int32 `json:"scheduled"`
		Started   int32 `json:"started"`
		Completed int32 `json:"completed"`
		Cancelled int32 `json:"cancelled"`
	} `json:"trips" doc:"today (IST)"`
	Buses struct {
		Active int32 `json:"active" doc:"not retired"`
		Online int32 `json:"online" doc:"the unit's last state"`
	} `json:"buses"`
	IncidentsOpen   int32             `json:"incidents_open" doc:"open or in progress"`
	RequestsOpen    int32             `json:"requests_open"`
	AbsencesToday   int32             `json:"absences_today"`
	Riders          RiderSummary      `json:"riders"`
	Sweeps          SweepSummary      `json:"sweeps"`
	Compliance      ComplianceSummary `json:"compliance"`
	ActiveTrips     []ActiveTrip      `json:"active_trips"`
	ActivityBuckets []ActivityBucket  `json:"activity_buckets"`
	OpenAlerts      []OpenAlert       `json:"open_alerts"`
}

type dashboardIn struct {
	CampusID int64 `query:"campus_id" minimum:"0" doc:"optional campus filter (0 or absent = all in scope); out-of-scope or unknown campus returns 404"`
}

type out struct{ Body Dashboard }

var (
	errNoTx           = errors.New("dashboard: no request transaction")
	errCampusNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such campus.")
)

func get(ctx context.Context, in *dashboardIn) (*out, error) {
	p, err := auth.Require(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	scope := p.Scope()
	if in != nil && in.CampusID > 0 {
		if scope != nil && in.CampusID != *scope {
			return nil, errCampusNotFound
		}
		cid := in.CampusID
		scope = &cid
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	q := tenantq.New(tx)
	r, err := q.Dashboard(ctx, scope)
	if err != nil {
		return nil, fmt.Errorf("dashboard: summary: %w", err)
	}
	if !r.CampusFound {
		return nil, errCampusNotFound
	}
	tripRows, err := q.DashboardActiveTrips(ctx, scope)
	if err != nil {
		return nil, fmt.Errorf("dashboard: active trips: %w", err)
	}
	bucketRows, err := q.DashboardActivityBuckets(ctx, scope)
	if err != nil {
		return nil, fmt.Errorf("dashboard: activity buckets: %w", err)
	}
	alertRows, err := q.DashboardOpenAlerts(ctx, scope)
	if err != nil {
		return nil, fmt.Errorf("dashboard: open alerts: %w", err)
	}

	var d Dashboard
	d.Alerts.Open, d.Alerts.Critical, d.Alerts.High = r.AlertsOpen, r.AlertsCritical, r.AlertsHigh
	d.Trips.Scheduled, d.Trips.Started, d.Trips.Completed, d.Trips.Cancelled = r.TripsScheduled, r.TripsStarted,
		r.TripsCompleted, r.TripsCancelled
	d.Buses.Active, d.Buses.Online = r.BusesActive, r.BusesOnline
	d.IncidentsOpen, d.RequestsOpen, d.AbsencesToday = r.IncidentsOpen, r.RequestsOpen, r.AbsencesToday
	d.Riders = RiderSummary{
		ExpectedToday: r.ExpectedToday,
		BoardedToday:  r.BoardedToday,
		AlightedToday: r.AlightedToday,
		AbsentToday:   r.AbsentToday,
		NotOnBusToday: r.NotOnBusToday,
	}
	d.Sweeps = SweepSummary{
		EmptyScansClear:  r.EmptyScansClear,
		LeftOnBusOpen:    r.LeftOnBusOpen,
		UnitsAntennaWarn: r.UnitsAntennaWarn,
	}
	d.Compliance = ComplianceSummary{
		VehicleDocsExpiring30d:  r.VehicleDocsExpiring30d,
		CrewLicencesExpiring30d: r.CrewLicencesExpiring30d,
	}

	d.ActiveTrips = make([]ActiveTrip, 0, len(tripRows))
	for _, tr := range tripRows {
		d.ActiveTrips = append(d.ActiveTrips, mapActiveTrip(tr))
	}

	d.ActivityBuckets = make([]ActivityBucket, 0, len(bucketRows))
	for _, b := range bucketRows {
		d.ActivityBuckets = append(d.ActivityBuckets, ActivityBucket{
			BucketIST: b.BucketIst,
			Boards:    b.Boards,
			Alights:   b.Alights,
		})
	}

	d.OpenAlerts = make([]OpenAlert, 0, len(alertRows))
	for _, a := range alertRows {
		d.OpenAlerts = append(d.OpenAlerts, OpenAlert{
			ID:           a.ID,
			Kind:         a.Kind,
			Severity:     a.Severity,
			Status:       a.Status,
			Message:      alertMessage(a.Kind, a.VehicleLabel, a.RouteCode, a.Details),
			At:           a.At,
			VehicleLabel: a.VehicleLabel,
			RouteCode:    a.RouteCode,
			TripID:       a.TripID,
		})
	}
	return &out{Body: d}, nil
}

func mapActiveTrip(tr tenantq.DashboardActiveTripsRow) ActiveTrip {
	return ActiveTrip{
		TripID:          tr.TripID,
		RouteID:         tr.RouteID,
		RouteCode:       tr.RouteCode,
		RouteName:       tr.RouteName,
		Direction:       tr.Direction,
		Status:          tr.Status,
		PlannedStart:    clockString(tr.PlannedStart),
		StartedAt:       tr.StartedAt,
		EndedAt:         tr.EndedAt,
		StartedBy:       tr.StartedBy,
		VehicleID:       tr.VehicleID,
		BusLabel:        tr.BusLabel,
		BusRegNo:        tr.BusRegNo,
		UnitUID:         tr.UnitUid,
		UnitOnline:      tr.UnitOnline,
		ExpectedRiders:  tr.ExpectedRiders,
		BoardedCount:    tr.BoardedCount,
		AlightedCount:   tr.AlightedCount,
		AbsentCount:     tr.AbsentCount,
		NotOnBusCount:   tr.NotOnBusCount,
		EmptySweepClear: tr.EmptySweepClear,
		StopsTotal:      tr.StopsTotal,
		StopsDone:       tr.StopsDone,
		NextStopSeq:     tr.NextStopSeq,
		NextStopName:    tr.NextStopName,
		ETANextAt:       tr.EtaNextAt,
		LastEventAt:     latestTime(tr.LastBoardingAt, tr.LastUnitEventAt),
	}
}

func clockString(t pgtype.Time) string {
	if !t.Valid {
		return ""
	}
	m := t.Microseconds / 6e7
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func latestTime(a, b *time.Time) *time.Time {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case b.After(*a):
		return b
	default:
		return a
	}
}

func alertMessage(kind string, vehicleLabel, routeCode *string, details []byte) string {
	where := ""
	switch {
	case vehicleLabel != nil && *vehicleLabel != "":
		where = " on " + *vehicleLabel
	case routeCode != nil && *routeCode != "":
		where = " on " + *routeCode
	}
	switch kind {
	case "sos":
		return "SOS triggered" + where
	case "left_on_bus":
		return "Empty-bus scan found card/child" + where
	case "not_on_bus":
		var meta struct {
			StudentIDs []int64 `json:"student_ids"`
		}
		if len(details) > 0 && json.Unmarshal(details, &meta) == nil && len(meta.StudentIDs) > 0 {
			if len(meta.StudentIDs) == 1 {
				return "1 student not on bus" + where
			}
			return fmt.Sprintf("%d students not on bus%s", len(meta.StudentIDs), where)
		}
		return "Student not on bus" + where
	case "overspeed":
		return "Overspeed alert" + where
	case "route_deviation":
		return "Route deviation" + where
	case "late_start":
		return "Late trip start" + where
	case "delay":
		return "Trip delay" + where
	case "unit_offline":
		return "Unit offline" + where
	case "power_cut":
		return "Unit power cut" + where
	case "tamper":
		return "Unit tamper detected" + where
	case "not_dropped":
		return "Rider not dropped" + where
	case "unknown_card":
		return "Unknown card read" + where
	case "inspection_failed":
		return "Pre-trip inspection failed" + where
	default:
		return kind + where
	}
}
