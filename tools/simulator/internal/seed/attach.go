package seed

// Attach mode (M11.2): instead of seeding new schools, drive one route of an existing demo school (the staging demo,
// `migrate seed --staging-demo`) so it gets a fresh trip today. The scenario is built from the school's own route,
// stops and riders: every rider taps on at their stop and off at the gate (to_school), or on at the gate and off at
// their stop (from_school). Only demo schools are accepted; the unit is a simulator unit, retired after the run.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/devicesecret"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/scenario"
)

// AttachName is the scenario name of an attach run.
const AttachName = "attach"

// LoadAttach loads route routeCode of the demo school `code` and builds its scenario. The School it returns has
// everything but Trip and Unit, which AttachUnit fills.
func LoadAttach(ctx context.Context, pool *pgxpool.Pool, code, routeCode string) (*scenario.Scenario, School, error) {
	t := School{Label: code, Code: code, Stops: map[string]int64{}, Students: map[string]int64{},
		Guardians: map[int64]int{}}
	s := &t
	sc := scenario.Scenario{Name: AttachName, Description: "fresh trip on " + code + " " + routeCode,
		Expect: scenario.Expect{TapResults: map[string]int{}, Live: true}}
	sc.Route = scenario.Route{Code: routeCode, SpeedKmh: 25, DwellS: 60}
	err := platformdb.InPlatformReadOnly(ctx, pool, func(tx pgx.Tx) error {
		var demo bool
		err := tx.QueryRow(ctx, `SELECT id, is_demo FROM tenants WHERE code = $1`, code).Scan(&s.TenantID, &demo)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("no school with code %q (run staging.sh seed first)", code)
		}
		if err != nil {
			return err
		}
		if !demo {
			return fmt.Errorf("school %q is not a demo school: the simulator drives demo schools only", code)
		}
		var vehicle *int64
		err = tx.QueryRow(ctx, `SELECT id, direction, vehicle_id FROM routes
			WHERE tenant_id = $1 AND code = $2 AND is_active`, s.TenantID, routeCode).
			Scan(&s.Route, &sc.Route.Direction, &vehicle)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("school %q has no active route %q", code, routeCode)
		}
		if err != nil {
			return err
		}
		if vehicle == nil {
			return fmt.Errorf("route %q has no bus", routeCode)
		}
		s.Vehicle = *vehicle
		rows, err := tx.Query(ctx, `SELECT id, name, lat, lon, radius_m FROM stops
			WHERE tenant_id = $1 AND route_id = $2 AND is_active ORDER BY seq`, s.TenantID, s.Route)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var w scenario.Waypoint
			if err := rows.Scan(&id, &w.Stop, &w.At[0], &w.At[1], &w.RadiusM); err != nil {
				return err
			}
			s.Stops[w.Stop] = id
			sc.Route.Path = append(sc.Route.Path, w)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		routeCol, stopCol := "to_route_id", "to_stop_id"
		if sc.Route.Direction == "from_school" {
			routeCol, stopCol = "from_route_id", "from_stop_id"
		}
		rows, err = tx.Query(ctx, `SELECT s.id, s.name, c.uid, st.name,
				(SELECT count(*) FROM student_guardians g WHERE g.tenant_id = s.tenant_id AND g.student_id = s.id
				   AND g.is_active)
			FROM students s
			JOIN rfid_cards c ON c.tenant_id = s.tenant_id AND c.student_id = s.id AND c.revoked_at IS NULL
			JOIN stops st ON st.tenant_id = s.tenant_id AND st.id = s.`+stopCol+`
			WHERE s.tenant_id = $1 AND s.`+routeCol+` = $2 AND s.status = 'active' AND s.transport
			ORDER BY st.seq, s.id`, s.TenantID, s.Route)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var st scenario.Student
			if err := rows.Scan(&id, &st.Name, &st.Card, &st.Stop, &st.Guardians); err != nil {
				return err
			}
			s.Students[st.Name] = id
			s.Guardians[id] = st.Guardians              // the checks count pushes per real link
			st.Guardians = max(1, min(st.Guardians, 4)) // the scenario's own bounds
			sc.Students = append(sc.Students, st)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, t, fmt.Errorf("attach %s: %w", code, err)
	}
	if len(sc.Route.Path) < 2 || len(sc.Students) == 0 {
		return nil, t, fmt.Errorf("attach %s: route %s needs two stops and a rider with a card", code, routeCode)
	}
	planTaps(&sc)
	// Round-trip through Parse: the scenario gets the same validation and defaults as a file.
	b, err := json.Marshal(sc)
	if err != nil {
		return nil, t, err
	}
	out, err := scenario.Parse(b)
	if err != nil {
		return nil, t, fmt.Errorf("attach %s: %w", code, err)
	}
	return out, t, nil
}

// planTaps adds a tap on and off for every rider and the boardings they must produce, in time order. The gate is
// the last stop (to_school) or the first (from_school); taps at one stop are 3 s apart, without photos.
func planTaps(sc *scenario.Scenario) {
	stops := sc.StopNames()
	gate := stops[len(stops)-1]
	if sc.Route.Direction == "from_school" {
		gate = stops[0]
	}
	noPhoto := false
	perStop := map[string]int{}
	tap := func(stop, name, kind string) {
		off := 5 + 3*perStop[stop]
		perStop[stop]++
		sc.Actions = append(sc.Actions, scenario.Action{Stop: stop, OffsetS: off, Tap: name, Photo: &noPhoto})
		sc.Expect.Boardings = append(sc.Expect.Boardings, scenario.Boarding{Student: name, Kind: kind, Stop: stop})
		sc.Expect.TapResults[kind]++
	}
	// Riders are ordered by their stop's seq, so walking the stops in order gives the boardings in time order.
	for _, stop := range stops {
		for _, st := range sc.Students {
			switch {
			case sc.Route.Direction == "to_school" && st.Stop == stop && stop != gate:
				tap(stop, st.Name, "board")
			case sc.Route.Direction == "from_school" && stop == gate:
				tap(stop, st.Name, "board")
			case sc.Route.Direction == "from_school" && st.Stop == stop && stop != gate:
				tap(stop, st.Name, "alight")
			}
		}
		if sc.Route.Direction == "to_school" && stop == gate {
			for _, st := range sc.Students {
				tap(stop, st.Name, "alight")
			}
		}
	}
}

// RetireAttached retires the simulator units still allocated in the demo school tenantID: of an earlier attach
// run that crashed, or (only) this run's unit once it ends.
func RetireAttached(ctx context.Context, pool *pgxpool.Pool, tenantID int64, only []int64) (int64, error) {
	var n int64
	err := platformdb.InPlatform(ctx, pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE bus_units u SET status = 'retired' FROM tenants t
			WHERE t.id = u.tenant_id AND t.is_demo AND u.tenant_id = $1 AND u.hw_rev = $2 AND u.status <> 'retired'
			  AND ($3::bigint[] IS NULL OR u.id = ANY($3))`, tenantID, HWRev, only)
		n = tag.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("attach: retire units: %w", err)
	}
	return n, nil
}

// AttachUnit installs a fresh simulator unit on the route's bus and starts the route's trip of serviceDate (the IST
// date the run ends on: a run that starts before midnight still belongs to the new day) with it a minute before
// runStart: the worker's scheduled trip when it is there, or the trip an earlier attach run left started (its unit
// retired), else a new one. A trip that a real crew or unit started, or that completed, is refused.
func AttachUnit(ctx context.Context, pool *pgxpool.Pool, s *School, runStart time.Time, serviceDate string) error {
	secret, err := devicesecret.Generate()
	if err != nil {
		return fmt.Errorf("attach: %w", err)
	}
	hash, err := devicesecret.Hash(secret)
	if err != nil {
		return fmt.Errorf("attach: %w", err)
	}
	s.Unit.Secret = secret
	err = platformdb.InPlatform(ctx, pool, func(tx pgx.Tx) error {
		for range 5 { // a random uid may already exist
			uidHex, err := randHex(3)
			if err != nil {
				return err
			}
			s.Unit.UID = "SB-" + strings.ToUpper(uidHex)
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bus_units WHERE uid = $1)`, s.Unit.UID).
				Scan(&exists); err != nil {
				return err
			}
			if !exists {
				break
			}
		}
		if err := tx.QueryRow(ctx, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status,
			allocated_at, installed_at, last_seen_at) VALUES ($1, $2, $3, $4, $5, 'installed', $6, $6, now())
			RETURNING id`, s.Unit.UID, HWRev, hash, s.TenantID, s.Vehicle, runStart.Add(-30*time.Minute)).
			Scan(&s.Unit.ID); err != nil {
			return fmt.Errorf("unit: %w", err)
		}
		// A new trip takes the route's crew, as the worker's daily trips do (a Saturday run has no scheduled trip).
		err := tx.QueryRow(ctx, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id, status,
				started_at, started_by, driver_crew_id, attendant_crew_id)
			SELECT $1, $2, $6::date, $4, $5, 'started', $3, 'unit', r.driver_crew_id, r.attendant_crew_id
			FROM routes r WHERE r.tenant_id = $1 AND r.id = $2
			ON CONFLICT (tenant_id, route_id, service_date) DO UPDATE
				SET status = 'started', started_at = EXCLUDED.started_at, started_by = 'unit',
				    unit_id = EXCLUDED.unit_id, vehicle_id = EXCLUDED.vehicle_id, ended_at = NULL, ended_by = NULL,
				    driver_crew_id = COALESCE(trips.driver_crew_id, EXCLUDED.driver_crew_id),
				    attendant_crew_id = COALESCE(trips.attendant_crew_id, EXCLUDED.attendant_crew_id),
				    version = trips.version + 1
				WHERE trips.status = 'scheduled'
				   OR (trips.status = 'started' AND EXISTS (SELECT 1 FROM bus_units u WHERE u.id = trips.unit_id
				         AND u.hw_rev = $7 AND u.status = 'retired')) -- an earlier attach run that failed midway
			RETURNING id`, s.TenantID, s.Route, runStart.Add(-time.Minute), s.Vehicle, s.Unit.ID, serviceDate, HWRev).Scan(&s.Trip)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("today's trip of this route already started or ran: pick another --route")
		}
		if err != nil {
			return fmt.Errorf("trip: %w", err)
		}
		// A retake: what the failed run's (retired) units stored on the trip no longer counts, so the server decides
		// board/alight afresh and the check sees only this run.
		if _, err := tx.Exec(ctx, `UPDATE boardings b SET voided_at = now(),
				void_reason = 'simulator retake: an earlier attach run failed'
			FROM bus_units u
			WHERE b.tenant_id = $1 AND b.trip_id = $2 AND b.voided_at IS NULL AND u.id = b.unit_id AND u.hw_rev = $3
			  AND u.status = 'retired'`, s.TenantID, s.Trip, HWRev); err != nil {
			return fmt.Errorf("void boardings of a failed run: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("attach %s: %w", s.Code, err)
	}
	return nil
}
