package live

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/eta"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/live"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errRouteNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such route.")
	errTripNotFound  = httpx.NewError(http.StatusNotFound, "not_found", "No such trip.")
	errNoTrip        = httpx.NewError(http.StatusConflict, "no_trip", "The bus isn't on this trip right now.")
	errNoTx          = errors.New("live: no request transaction")
)

type mapKey struct{}

// Provide makes the api's live map available to the live services (mounted next to auth.Provide). Not mounted (or
// nil) = an empty map: every bus shows no position.
func Provide(m *live.Map) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mapKey{}, m)))
		})
	}
}

func mapFrom(ctx context.Context) *live.Map {
	m, _ := ctx.Value(mapKey{}).(*live.Map)
	return m
}

// start checks the permission, takes the request transaction and makes sure the school is warm in the map.
func start(ctx context.Context, perm string) (*auth.Principal, *tenantq.Queries, *live.Map, error) {
	p, err := auth.Require(ctx, perm)
	if err != nil {
		return nil, nil, nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, nil, nil, errNoTx
	}
	q := tenantq.New(tx)
	m := mapFrom(ctx)
	if err := warm(ctx, q, m, p.TenantID); err != nil {
		return nil, nil, nil, err
	}
	return p, q, m, nil
}

// warm loads the school's vehicle_live rows into m once per LISTEN connection (live.Map explains the order).
func warm(ctx context.Context, q *tenantq.Queries, m *live.Map, tenant int64) error {
	done, gen := m.Warmed(tenant)
	if done {
		return nil
	}
	rows, err := q.LiveRows(ctx)
	if err != nil {
		return err
	}
	ns := make([]live.Notice, 0, len(rows))
	for _, r := range rows {
		n := live.Notice{TenantID: tenant, VehicleID: r.VehicleID, TripID: r.TripID, At: r.At.Unix(),
			Lat: r.Lat, Lon: r.Lon, Online: r.Online}
		if r.UnitID != nil {
			n.UnitID = *r.UnitID
		}
		if r.SpeedKmh != nil {
			s := float64(*r.SpeedKmh)
			n.SpeedKmh = &s
		}
		if r.Heading != nil {
			h := int(*r.Heading)
			n.Heading = &h
		}
		ns = append(ns, n)
	}
	m.Warm(tenant, gen, ns)
	return nil
}

// position is the bus's latest fix, if any at or after since (a trip's start: nothing from before it is shown).
// Online is not taken from here: a bus's online state is its installed unit's (the queries' online, M8R.12), and a
// Rev R unit sends no fixes.
func position(m *live.Map, tenant, vehicle int64, since *time.Time) *Position {
	n, ok := m.Get(tenant, vehicle)
	if !ok || (since != nil && n.At < since.Unix()) {
		return nil
	}
	return &Position{At: time.Unix(n.At, 0).UTC(), Lat: n.Lat, Lon: n.Lon, SpeedKmh: n.SpeedKmh,
		Heading: n.Heading}
}

// GetBoard is the live board: every bus in the user's campus scope.
func GetBoard(ctx context.Context) (*Board, error) {
	p, q, m, err := start(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	rows, err := q.LiveBoard(ctx, p.Scope())
	if err != nil {
		return nil, err
	}
	out := &Board{Items: make([]BoardBus, 0, len(rows)), MapsKey: routes.BrowserKey(ctx)}
	for _, r := range rows {
		b := BoardBus{Bus: Bus{ID: r.ID, Label: r.Label, RegNo: r.RegNo}, CampusID: r.CampusID, Status: r.Status}
		if r.TripID != nil && r.RouteID != nil {
			b.Trip = &BoardTrip{ID: *r.TripID, StartedAt: r.StartedAt, Route: BoardRoute{ID: *r.RouteID,
				Code: deref(r.RouteCode), Name: deref(r.RouteName), Direction: deref(r.Direction)}}
		}
		b.Online, b.Position = r.Online, position(m, p.TenantID, r.ID, nil)
		out.Items = append(out.Items, b)
	}
	return out, nil
}

// ForParent is the tracking screen for a route carrying one of the guardian's children (else 404), only while the
// route's trip runs (else 409 no_trip; docs/07 S2). While live location is off for the school (config
// LIVE_LOCATION_ENABLED and tenant_settings.live_location, M8R.11a) every route is a 404, so an old app build or a
// direct call can't read positions the apps hide.
func ForParent(ctx context.Context, routeID int64) (*ParentLive, error) {
	p, q, m, err := start(ctx, perms.Children)
	if err != nil {
		return nil, err
	}
	sw, err := auth.SchoolFeatures(ctx)
	if err != nil {
		return nil, err
	}
	if !sw.LiveLocation {
		return nil, errRouteNotFound
	}
	r, err := q.ParentLiveRoute(ctx, routeID, p.GuardianID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errRouteNotFound
	}
	if err != nil {
		return nil, err
	}
	if r.TripID == nil || r.VehicleID == nil {
		return nil, errNoTrip
	}
	out := &ParentLive{TripLive: TripLive{TripID: *r.TripID,
		Bus: Bus{ID: *r.VehicleID, Label: deref(r.VehicleLabel), RegNo: deref(r.RegNo)}}}
	out.Online, out.Position = r.Online, position(m, p.TenantID, *r.VehicleID, r.StartedAt)
	out.NextStop, out.EtaMyStop, err = progress(ctx, q, *r.TripID, r.StartedAt, &p.GuardianID)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ForStudent is the tracking screen for one of the student's own active routes (else 404), only while live_location
// is on and a trip on that route is currently 'started' (else 404, matching anti-enumeration rules; M8R.33).
func ForStudent(ctx context.Context, routeID int64) (*ParentLive, error) {
	p, q, m, err := start(ctx, perms.Self)
	if err != nil {
		return nil, err
	}
	sw, err := auth.SchoolFeatures(ctx)
	if err != nil {
		return nil, err
	}
	if !sw.LiveLocation {
		return nil, errRouteNotFound
	}
	r, err := q.StudentLiveRoute(ctx, routeID, p.StudentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errRouteNotFound
	}
	if err != nil {
		return nil, err
	}
	if r.TripID == nil || r.VehicleID == nil {
		return nil, errRouteNotFound
	}
	out := &ParentLive{TripLive: TripLive{TripID: *r.TripID,
		Bus: Bus{ID: *r.VehicleID, Label: deref(r.VehicleLabel), RegNo: deref(r.RegNo)}}}
	out.Online, out.Position = r.Online, position(m, p.TenantID, *r.VehicleID, r.StartedAt)
	out.NextStop, out.EtaMyStop, err = studentProgress(ctx, q, *r.TripID, r.StartedAt, p.StudentID)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func studentProgress(ctx context.Context, q *tenantq.Queries, tripID int64, started *time.Time,
	studentID int64) (*StopRef, *time.Time, error) {
	if started == nil {
		return nil, nil, nil
	}
	rows, err := q.StudentTripEtaStops(ctx, studentID, tripID)
	if err != nil || len(rows) == 0 {
		return nil, nil, err
	}
	stops := make([]eta.Stop, len(rows))
	for i, r := range rows {
		stops[i] = eta.Stop{ID: r.ID, OffsetS: int(r.OffsetS), Arrived: r.ArrivedAt, Departed: r.DepartedAt,
			Skipped: r.Skipped}
	}
	plan := eta.Compute(stops, *started, rows[0].Now)
	var next *StopRef
	if plan.Next >= 0 {
		next = &StopRef{ID: rows[plan.Next].ID, Name: rows[plan.Next].Name}
	}
	var mine *time.Time
	for i, r := range rows {
		if e := plan.ETA[i]; r.Mine && e != nil && (mine == nil || e.Before(*mine)) {
			v := e.UTC()
			mine = &v
		}
	}
	return next, mine, nil
}

// ForCrew is the caller's own trip's bus (else 404) while the trip runs (else 409 no_trip).
func ForCrew(ctx context.Context, tripID int64) (*TripLive, error) {
	p, q, m, err := start(ctx, perms.CrewTrips)
	if err != nil {
		return nil, err
	}
	r, err := q.CrewLiveTrip(ctx, tripID, p.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errTripNotFound
	}
	if err != nil {
		return nil, err
	}
	if r.Status != "started" {
		return nil, errNoTrip
	}
	out := &TripLive{TripID: r.ID, Bus: Bus{ID: r.VehicleID, Label: r.VehicleLabel, RegNo: r.RegNo}}
	out.Online, out.Position = r.Online, position(m, p.TenantID, r.VehicleID, r.StartedAt)
	out.NextStop, _, err = progress(ctx, q, r.ID, r.StartedAt, nil)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// progress is the running trip's next stop and, for a guardian, the earliest ETA at a stop where one of their
// children gets on or off that is still ahead of the bus (docs/05 §5; nil = none ahead).
func progress(ctx context.Context, q *tenantq.Queries, tripID int64, started *time.Time,
	guardian *int64) (*StopRef, *time.Time, error) {
	if started == nil {
		return nil, nil, nil
	}
	rows, err := q.TripEtaStops(ctx, guardian, tripID)
	if err != nil || len(rows) == 0 {
		return nil, nil, err
	}
	stops := make([]eta.Stop, len(rows))
	for i, r := range rows {
		stops[i] = eta.Stop{ID: r.ID, OffsetS: int(r.OffsetS), Arrived: r.ArrivedAt, Departed: r.DepartedAt,
			Skipped: r.Skipped}
	}
	plan := eta.Compute(stops, *started, rows[0].Now)
	var next *StopRef
	if plan.Next >= 0 {
		next = &StopRef{ID: rows[plan.Next].ID, Name: rows[plan.Next].Name}
	}
	var mine *time.Time
	for i, r := range rows {
		if e := plan.ETA[i]; r.Mine && e != nil && (mine == nil || e.Before(*mine)) {
			v := e.UTC()
			mine = &v
		}
	}
	return next, mine, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
