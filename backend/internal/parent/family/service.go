package family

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
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// filesPrefix is Nginx's internal location for files (infra/nginx, docs/02 A11).
const filesPrefix = "/_files/"

var (
	errChildNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such child.")
	errTripNotFound  = httpx.NewError(http.StatusNotFound, "not_found", "No such trip.")
	errPhotoNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such photo.")
	errNoTx          = errors.New("family: no request transaction")
)

// start checks the caller is a parent-app session and takes the request transaction.
func start(ctx context.Context) (*auth.Principal, *tenantq.Queries, error) {
	p, err := auth.Require(ctx, perms.Children)
	if err != nil {
		return nil, nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, nil, errNoTx
	}
	return p, tenantq.New(tx), nil
}

// GetHome is the home screen: three statements whatever the number of children.
func GetHome(ctx context.Context) (*ParentHome, error) {
	p, q, err := start(ctx)
	if err != nil {
		return nil, err
	}
	today, err := q.ParentToday(ctx, p.GuardianID)
	if err != nil {
		return nil, fmt.Errorf("parent home: today: %w", err)
	}
	legs, err := q.ParentHomeLegs(ctx, p.GuardianID)
	if err != nil {
		return nil, fmt.Errorf("parent home: children: %w", err)
	}
	ann, err := q.ParentAnnouncements(ctx, p.GuardianID)
	if err != nil {
		return nil, fmt.Errorf("parent home: announcements: %w", err)
	}
	out := &ParentHome{
		Today:               today.Today.Time.Format(time.DateOnly),
		Language:            today.Language,
		UnreadNotifications: today.UnreadNotifications,
		Children:            homeChildren(legs),
		Announcements:       make([]ParentAnnouncement, 0, len(ann)),
	}
	for _, a := range ann {
		out.Announcements = append(out.Announcements, ParentAnnouncement{ID: a.ID, Title: a.Title, Body: a.Body,
			CreatedAt: a.CreatedAt})
	}
	return out, nil
}

// ChildStops lists the stops my active child may ask to change to (the set POST /parent/requests accepts), grouped
// by route: two statements.
func ChildStops(ctx context.Context, id int64) ([]ParentRouteStops, error) {
	p, q, err := start(ctx)
	if err != nil {
		return nil, err
	}
	c, err := q.ParentRequestChild(ctx, id, p.GuardianID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errChildNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("parent child stops: child: %w", err)
	}
	rows, err := q.ParentCampusStops(ctx, c.CampusID)
	if err != nil {
		return nil, fmt.Errorf("parent child stops: %w", err)
	}
	return routeStops(rows), nil
}

// routeStops groups the stops (ordered by route) into routes.
func routeStops(rows []tenantq.ParentCampusStopsRow) []ParentRouteStops {
	out := []ParentRouteStops{}
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].Route.ID != r.RouteID {
			out = append(out, ParentRouteStops{Direction: r.Direction,
				Route: ParentRouteRef{ID: r.RouteID, Code: r.RouteCode, Name: r.RouteName}, Stops: []ParentStopOption{}})
		}
		last := &out[len(out)-1]
		last.Stops = append(last.Stops, ParentStopOption{ID: r.ID, Name: r.Name})
	}
	return out
}

// homeChildren groups the legs (ordered by child, to school first) into children.
func homeChildren(legs []tenantq.ParentHomeLegsRow) []ParentHomeChild {
	out := []ParentHomeChild{}
	for _, l := range legs {
		if len(out) == 0 || out[len(out)-1].ID != l.ID {
			out = append(out, ParentHomeChild{ID: l.ID, Name: l.Name, ClassName: l.ClassName, Section: l.Section,
				Trips: []ParentTodayTrip{}})
		}
		if l.Direction == nil || l.RouteID == nil {
			continue // a child with no route
		}
		status := "none"
		if l.TripStatus != nil {
			status = *l.TripStatus
		}
		t := ParentTodayTrip{
			Direction:    *l.Direction,
			Route:        ParentRouteRef{ID: *l.RouteID, Code: deref(l.RouteCode), Name: deref(l.RouteName)},
			TripID:       l.TripID,
			Status:       status,
			Stage:        legStage(status, l.Absent, l.BoardedAt, l.AlightedAt),
			PlannedStart: clockString(l.PlannedStart),
			StartedAt:    l.StartedAt,
			EndedAt:      l.EndedAt,
			BoardedAt:    l.BoardedAt,
			AlightedAt:   l.AlightedAt,
			Absent:       l.Absent,
			BusLabel:     trimOpt(l.BusLabel),
			BusRegNo:     trimOpt(l.BusRegNo),
			DriverName:   trimOpt(l.DriverName),
		}
		if l.StopID != nil {
			t.Stop = &ParentStopRef{ID: *l.StopID, Name: deref(l.StopName), PlannedOffsetS: deref(l.StopOffsetS)}
		}
		c := &out[len(out)-1]
		c.Trips = append(c.Trips, t)
	}
	return out
}

// GetChild is the child card for one of my active children (else 404).
func GetChild(ctx context.Context, id int64) (*ParentChild, error) {
	p, q, err := start(ctx)
	if err != nil {
		return nil, err
	}
	r, err := q.ParentChild(ctx, id, p.GuardianID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errChildNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("parent child: %w", err)
	}
	// The child is mine: the per-child lists below need no further scope check.
	gs, err := q.ParentChildGuardians(ctx, r.ID, p.GuardianID)
	if err != nil {
		return nil, fmt.Errorf("parent child: guardians: %w", err)
	}
	abs, err := q.ParentChildAbsences(ctx, r.ID)
	if err != nil {
		return nil, fmt.Errorf("parent child: absences: %w", err)
	}
	bs, err := q.ParentChildBoardings(ctx, r.ID)
	if err != nil {
		return nil, fmt.Errorf("parent child: boardings: %w", err)
	}
	out := &ParentChild{ID: r.ID, Name: r.Name, ClassName: r.ClassName, Section: r.Section, Routes: []ParentChildRoute{},
		Guardians: make([]ParentGuardianName, 0, len(gs)), Absences: make([]ParentAbsence, 0, len(abs)),
		Boardings: make([]ParentBoarding, 0, len(bs))}
	if cr := childRoute("to_school", r.ToRouteID, r.ToRouteCode, r.ToRouteName, r.ToPlannedStart, r.ToStopID,
		r.ToStopName, r.ToStopLat, r.ToStopLon, r.ToStopOffsetS); cr != nil {
		out.Routes = append(out.Routes, *cr)
	}
	if cr := childRoute("from_school", r.FromRouteID, r.FromRouteCode, r.FromRouteName, r.FromPlannedStart,
		r.FromStopID, r.FromStopName, r.FromStopLat, r.FromStopLon, r.FromStopOffsetS); cr != nil {
		out.Routes = append(out.Routes, *cr)
	}
	for _, g := range gs {
		out.Guardians = append(out.Guardians, ParentGuardianName{Name: g.Name, Relation: g.Relation, IsPrimary: g.IsPrimary})
	}
	for _, a := range abs {
		out.Absences = append(out.Absences, ParentAbsence{ID: a.ID, OnDate: a.OnDate.Time.Format(time.DateOnly),
			Direction: a.Direction, Reason: a.Reason})
	}
	for _, b := range bs {
		out.Boardings = append(out.Boardings, ParentBoarding{ID: b.ID, TripID: b.TripID, Kind: b.Kind, At: b.At,
			StopName: b.StopName, Method: b.Method, HasPhoto: b.HasPhoto})
	}
	return out, nil
}

func childRoute(dir string, id *int64, code, name *string, start pgtype.Time, stopID *int64, stopName *string,
	lat, lon *float64, offset *int32) *ParentChildRoute {
	if id == nil {
		return nil
	}
	cr := &ParentChildRoute{Direction: dir, Route: ParentRouteRef{ID: *id, Code: deref(code), Name: deref(name)},
		PlannedStart: clockString(start)}
	if stopID != nil && lat != nil && lon != nil {
		cr.Stop = &ParentChildStop{ID: *stopID, Name: deref(stopName), Lat: *lat, Lon: *lon}
		if offset != nil {
			cr.Stop.PlannedOffsetS = *offset
		}
	}
	return cr
}

// GetTrip is the timeline of a recent trip of one of my children (else 404).
func GetTrip(ctx context.Context, id int64) (*ParentTrip, error) {
	p, q, err := start(ctx)
	if err != nil {
		return nil, err
	}
	r, err := q.ParentTrip(ctx, id, p.GuardianID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errTripNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("parent trip: %w", err)
	}
	stops, err := q.ParentTripStops(ctx, r.ID)
	if err != nil {
		return nil, fmt.Errorf("parent trip: stops: %w", err)
	}
	kids, err := q.ParentTripChildren(ctx, p.GuardianID, r.ID)
	if err != nil {
		return nil, fmt.Errorf("parent trip: children: %w", err)
	}
	start := routeStart(r.ServiceDate, r.PlannedStart)
	out := &ParentTrip{ID: r.ID, ServiceDate: r.ServiceDate.Time.Format(time.DateOnly), Status: r.Status,
		StartedAt: r.StartedAt, EndedAt: r.EndedAt,
		Route: ParentTripRoute{ParentRouteRef: ParentRouteRef{ID: r.RouteID, Code: r.RouteCode, Name: r.RouteName}, Direction: r.Direction},
		Bus:   ParentTripBus{Label: r.BusLabel, RegNo: r.RegNo}, Polyline: r.Polyline,
		Stops: make([]ParentTripStop, 0, len(stops)), Children: tripChildren(kids)}
	for _, s := range stops {
		out.Stops = append(out.Stops, ParentTripStop{ID: s.ID, Seq: s.Seq, Name: s.Name, Lat: s.Lat, Lon: s.Lon,
			PlannedAt: start.Add(time.Duration(s.PlannedOffsetS) * time.Second), ArrivedAt: s.ArrivedAt,
			DepartedAt: s.DepartedAt, Skipped: s.Skipped})
	}
	return out, nil
}

// routeStart is the trip's planned start: its service date at the route's start time, IST.
func routeStart(d pgtype.Date, t pgtype.Time) time.Time {
	y, m, day := d.Time.Date()
	return time.Date(y, m, day, 0, 0, 0, 0, clock.IST).Add(time.Duration(t.Microseconds) * time.Microsecond).UTC()
}

// tripChildren groups the rows (ordered by child, then time) into children with their events.
func tripChildren(rows []tenantq.ParentTripChildrenRow) []ParentTripChild {
	out := []ParentTripChild{}
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].ID != r.ID {
			c := ParentTripChild{ID: r.ID, Name: r.Name, Events: []ParentTripEvent{}}
			switch {
			case r.ToRouteID != nil && *r.ToRouteID == r.RouteID:
				c.StopID = r.ToStopID
			case r.FromRouteID != nil && *r.FromRouteID == r.RouteID:
				c.StopID = r.FromStopID
			}
			out = append(out, c)
		}
		if r.BoardingID == nil || r.Kind == nil || r.At == nil {
			continue // on the route, no boarding yet
		}
		c := &out[len(out)-1]
		c.Events = append(c.Events, ParentTripEvent{BoardingID: *r.BoardingID, Kind: *r.Kind, At: *r.At,
			StopID: r.BoardingStopID, Method: deref(r.Method), HasPhoto: r.HasPhoto})
	}
	return out
}

// PhotoPath is the storage key and type of my child's boarding photo while it is kept (else 404). While boarding
// photos are off for the school (config BOARDING_PHOTOS_ENABLED and tenant_settings.photo_on_tap, M8R.11a) every
// photo is a 404, so an old app build or a direct call can't fetch what the apps hide.
func PhotoPath(ctx context.Context, boardingID int64) (key, contentType string, err error) {
	p, q, err := start(ctx)
	if err != nil {
		return "", "", err
	}
	sw, err := auth.SchoolFeatures(ctx)
	if err != nil {
		return "", "", err
	}
	if !sw.BoardingPhotos {
		return "", "", errPhotoNotFound
	}
	r, err := q.ParentBoardingPhoto(ctx, boardingID, p.GuardianID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", errPhotoNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("parent photo: %w", err)
	}
	return r.StorageKey, r.ContentType, nil
}

// ListNotifications is my push history of the last 30 days, newest first, paged by id.
func ListNotifications(ctx context.Context, after int64, limit int32) ([]ParentNotification, *int64, error) {
	p, q, err := start(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.ParentNotifications(ctx, p.GuardianID, after, limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("parent notifications: %w", err)
	}
	var next *int64
	if len(rows) > int(limit) {
		rows = rows[:limit]
		n := rows[limit-1].ID
		next = &n
	}
	out := make([]ParentNotification, 0, len(rows))
	for _, r := range rows {
		n := ParentNotification{ID: r.ID, Event: r.Event, Title: r.Title, Body: r.Body, At: r.CreatedAt,
			Data: map[string]any{}}
		if len(r.Data) > 0 {
			if err := json.Unmarshal(r.Data, &n.Data); err != nil {
				return nil, nil, fmt.Errorf("parent notifications: data of %d: %w", r.ID, err)
			}
		}
		out = append(out, n)
	}
	return out, next, nil
}

func clockString(t pgtype.Time) string {
	if !t.Valid {
		return ""
	}
	m := t.Microseconds / 6e7
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func trimOpt(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	if v == "" {
		return nil
	}
	return &v
}

func legStage(status string, absent bool, boardedAt, alightedAt *time.Time) string {
	if status == "cancelled" {
		return "cancelled"
	}
	if alightedAt != nil && (boardedAt == nil || !boardedAt.After(*alightedAt)) {
		return "completed"
	}
	if boardedAt != nil {
		if status == "completed" {
			return "completed"
		}
		return "boarded"
	}
	if absent {
		return "absent"
	}
	switch status {
	case "completed":
		return "completed"
	case "started":
		return "in_transit"
	case "scheduled":
		return "scheduled"
	default:
		return "none"
	}
}
