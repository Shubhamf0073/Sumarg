package today

import (
	"context"
	"errors"
	"fmt"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
)

var errNoTx = errors.New("crew today: no request transaction")

// list reads my trips, their stops and rosters: three queries whatever the number of trips.
func list(ctx context.Context) (*CrewToday, error) {
	p, err := auth.Require(ctx, perms.CrewTrips)
	if err != nil {
		return nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	q := tenantq.New(tx)
	trips, err := q.CrewToday(ctx, p.UserID)
	if err != nil {
		return nil, fmt.Errorf("crew today: trips: %w", err)
	}
	out := &CrewToday{Trips: []CrewTrip{}}
	if len(trips) == 0 {
		return out, nil
	}
	ids := make([]int64, len(trips))
	for i, t := range trips {
		ids[i] = t.ID
	}
	stops, err := q.CrewTodayStops(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("crew today: stops: %w", err)
	}
	roster, err := q.CrewTodayRoster(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("crew today: roster: %w", err)
	}
	return assemble(trips, stops, roster), nil
}

// assemble puts each student under the stop of the trip's direction (a stop not on the route, or none → off_stop).
func assemble(trips []tenantq.CrewTodayRow, stops []tenantq.CrewTodayStopsRow,
	roster []tenantq.CrewTodayRosterRow) *CrewToday {
	type key struct{ trip, stop int64 }
	at := map[key]*CrewStop{}
	byTrip := map[int64]*CrewTrip{}
	out := &CrewToday{Trips: make([]CrewTrip, len(trips))}
	for i, t := range trips {
		out.Trips[i] = CrewTrip{ID: t.ID, Status: t.Status, ServiceDate: t.ServiceDate.Time.Format("2006-01-02"),
			PlannedStart: t.PlannedStart, Role: t.Role,
			Route: CrewRoute{ID: t.RouteID, Code: t.RouteCode, Name: t.RouteName, Direction: t.Direction},
			Bus:   t.Bus, InspectionOK: t.InspectionOk, Overridden: t.Overridden, StartedAt: t.StartedAt,
			EndedAt: t.EndedAt, CancelReason: t.CancelReason, Stops: []CrewStop{}, OffStop: []CrewStudent{}}
	}
	for i := range out.Trips {
		byTrip[out.Trips[i].ID] = &out.Trips[i]
	}
	for _, s := range stops {
		t := byTrip[s.TripID]
		t.Stops = append(t.Stops, CrewStop{ID: s.ID, Seq: s.Seq, Name: s.Name, Lat: s.Lat, Lon: s.Lon,
			PlannedOffsetS: s.PlannedOffsetS, Students: []CrewStudent{}})
	}
	for _, t := range out.Trips { // pointers only after the slices stop growing
		for j := range byTrip[t.ID].Stops {
			st := &byTrip[t.ID].Stops[j]
			at[key{t.ID, st.ID}] = st
		}
	}
	for _, r := range roster {
		s := CrewStudent{ID: r.ID, FirstName: r.FirstName, ClassName: r.ClassName, Section: r.Section,
			SpecialNeeds: r.SpecialNeedsNote, HasPhoto: r.HasPhoto, Absent: r.Absent}
		if r.LastKind != nil && r.LastAt != nil && r.LastMethod != nil {
			s.Last = &CrewLast{Kind: *r.LastKind, At: *r.LastAt, Method: *r.LastMethod}
		}
		stop := r.FromStopID
		if r.Direction == "to_school" {
			stop = r.ToStopID
		}
		if stop != nil {
			if st, ok := at[key{r.TripID, *stop}]; ok {
				st.Students = append(st.Students, s)
				continue
			}
		}
		t := byTrip[r.TripID]
		t.OffStop = append(t.OffStop, s)
	}
	return out
}
