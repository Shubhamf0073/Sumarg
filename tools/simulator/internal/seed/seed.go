// Package seed creates what a scenario needs, as Previa staff and the school portal would: a demo school (is_demo, so
// the worker never pushes or texts real numbers) with its settings, campus, bus, route + stops + polyline, riders with
// cards and guardians, an installed unit with a fresh secret, and the route's trip started just before the run (or
// scheduled, when the scenario's unit starts it).
// Each run makes new schools (codes "sim-<scenario>-<a|b>-<hex>") so the checks see only that run's rows. Units of
// earlier runs are retired first (never deleted), so ingest stops building their configs.
//
// It connects as sf_platform (BYPASSRLS) to a database on this machine only, and names the tenant in every
// statement it makes for a school.
package seed

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/devicesecret"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/motion"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/scenario"
)

// HWRev marks simulator units in bus_units.
const HWRev = "sim"

// School is one seeded school and the ids the run and the checks need.
type School struct {
	Label        string // "a" / "b"
	TenantID     int64
	Code         string
	Vehicle      int64
	Route        int64
	Trip         int64
	DriverCrewID int64
	Stops        map[string]int64 // stop name → id
	Students     map[string]int64 // student name → id
	// Guardians per student id (count of active links).
	Guardians map[int64]int
	Unit      Unit
}

// Unit is the seeded unit and its credentials (the secret lives only in memory for this run).
type Unit struct {
	ID     int64
	UID    string
	Secret string
}

// LocalOnly refuses a database URL that can reach a host other than this machine: the seed writes schools and units
// as sf_platform (BYPASSRLS). The URL is parsed as pgx parses it, so query parameters (host=, hostaddr=) and
// multi-host fallbacks are covered, not just the URL's authority. A unix socket path is local.
func LocalOnly(dbURL string) error {
	cfg, err := pgconn.ParseConfig(dbURL)
	if err != nil {
		return errors.New("seed: invalid database URL (value not shown)")
	}
	if _, ok := cfg.RuntimeParams["hostaddr"]; ok { // libpq would dial it; pgx doesn't: refuse rather than guess
		return errors.New("seed: refusing a database URL with hostaddr")
	}
	hosts := []string{cfg.Host}
	for _, f := range cfg.Fallbacks {
		hosts = append(hosts, f.Host)
	}
	for _, h := range hosts {
		if !localHost(h) {
			return fmt.Errorf("seed: refusing database host %q: the simulator seeds local databases only", h)
		}
	}
	return nil
}

func localHost(h string) bool {
	if strings.HasPrefix(h, "/") || h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// NoLiveSchools is the second guard (a tunnel to another server also looks local): it refuses a database holding a
// real (not demo) school that isn't cancelled — production has those, a dev database does not.
func NoLiveSchools(ctx context.Context, pool *pgxpool.Pool) error {
	var n int
	err := platformdb.InPlatformReadOnly(ctx, pool, func(tx pgx.Tx) error {
		// Any real school that isn't cancelled: onboarding schools are 'trial', late payers 'past_due'.
		return tx.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE NOT is_demo AND status <> 'cancelled'`).Scan(&n)
	})
	if err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	if n > 0 {
		return fmt.Errorf("seed: refusing a database with %d live school(s): the simulator is for dev databases", n)
	}
	return nil
}

// RetireOld retires simulator units (status 'retired'; rows are kept) that are still allocated: of earlier runs that
// crashed, or with only, the units of this run once it ends. Deliberately across schools, but only units with
// hw_rev 'sim' in demo schools the simulator created (code "sim-…"). only = nil: all of them.
func RetireOld(ctx context.Context, pool *pgxpool.Pool, only []int64) (int64, error) {
	var n int64
	err := platformdb.InPlatform(ctx, pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE bus_units u SET status = 'retired'
			FROM tenants t
			WHERE t.id = u.tenant_id AND t.is_demo AND t.code LIKE 'sim-%'
			  AND u.hw_rev = $1 AND u.status <> 'retired' AND ($2::bigint[] IS NULL OR u.id = ANY($2))`, HWRev, only)
		n = tag.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("seed: retire units: %w", err)
	}
	return n, nil
}

// Seed creates one school for sc. runStart is when the run's timeline begins: the unit is allocated and installed
// before it and the trip starts a minute before it.
func Seed(ctx context.Context, pool *pgxpool.Pool, sc *scenario.Scenario, plan *motion.Plan, label string,
	runStart time.Time,
) (School, error) {
	s := School{Label: label, Stops: map[string]int64{}, Students: map[string]int64{}, Guardians: map[int64]int{}}
	suffix, err := randHex(3)
	if err != nil {
		return s, err
	}
	s.Code = fmt.Sprintf("sim-%s-%s-%s", sc.Name, label, suffix)
	secret, err := devicesecret.Generate()
	if err != nil {
		return s, fmt.Errorf("seed: %w", err)
	}
	hash, err := devicesecret.Hash(secret)
	if err != nil {
		return s, fmt.Errorf("seed: %w", err)
	}
	s.Unit.Secret = secret

	err = platformdb.InPlatform(ctx, pool, func(tx pgx.Tx) error {
		q := func(what, sql string, dst any, args ...any) error {
			if err := tx.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
				return fmt.Errorf("%s: %w", what, err)
			}
			return nil
		}
		ex := func(what, sql string, args ...any) error {
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				return fmt.Errorf("%s: %w", what, err)
			}
			return nil
		}
		name := fmt.Sprintf("Sim %s %s", sc.Name, strings.ToUpper(label))
		if err := q("school", `INSERT INTO tenants (code, legal_name, display_name, short_name, state_code,
			contact_name, contact_mobile, is_demo, notes) VALUES ($1, $2, $2, $3, '24', 'Simulator', '9000000000', true,
			'device simulator (tools/simulator)') RETURNING id`, &s.TenantID, s.Code, name, "Sim "+strings.ToUpper(label)); err != nil {
			return err
		}
		if err := ex("settings", `INSERT INTO tenant_settings (tenant_id) VALUES ($1)`, s.TenantID); err != nil {
			return err
		}
		first := sc.Route.Path[0].At
		last := sc.Route.Path[len(sc.Route.Path)-1].At
		school := last
		if sc.Route.Direction == "from_school" {
			school = first
		}
		var campus int64
		if err := q("campus", `INSERT INTO campuses (tenant_id, code, name, lat, lon) VALUES ($1, 'MAIN', 'Main', $2, $3)
			RETURNING id`, &campus, s.TenantID, school[0], school[1]); err != nil {
			return err
		}
		// The school's owner receives the staff pushes an SOS queues (M4.5). Password hash "x" is no Argon2 hash:
		// the account can never sign in.
		if err := ex("owner", `INSERT INTO users (tenant_id, name, mobile, role, password_hash)
			VALUES ($1, 'Sim owner', '9000000000', 'owner', 'x')`, s.TenantID); err != nil {
			return err
		}
		var driverCrew *int64
		if sc.HasCrewPos() {
			var driverUser int64
			if err := q("driver user", `INSERT INTO users (tenant_id, name, mobile, role, pin_hash)
				VALUES ($1, 'Sim driver', '9000000001', 'driver', 'x') RETURNING id`,
				&driverUser, s.TenantID); err != nil {
				return err
			}
			if err := q("driver crew", `INSERT INTO crew (tenant_id, user_id, kind, licence_no, licence_expiry)
				VALUES ($1, $2, 'driver', 'GJ0120200000001', '2030-12-31') RETURNING id`,
				&s.DriverCrewID, s.TenantID, driverUser); err != nil {
				return err
			}
			driverCrew = &s.DriverCrewID
		}
		reg := fmt.Sprintf("GJ01SM%04d", s.TenantID%10000)
		if err := q("bus", `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats) VALUES ($1, $2, $3, 'Sim Bus', 40)
			RETURNING id`, &s.Vehicle, s.TenantID, campus, reg); err != nil {
			return err
		}
		pts := make([][2]float64, 0, len(sc.Route.Path))
		for _, w := range sc.Route.Path {
			if !w.Detour { // driven, but not the route's path (deviation)
				pts = append(pts, w.At)
			}
		}
		if err := q("route", `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, driver_crew_id,
			planned_start, polyline, distance_m) VALUES ($1, $2, $3, $4, $5, $6, $7,
			($10::timestamptz AT TIME ZONE 'Asia/Kolkata')::time, $8, $9) RETURNING id`, &s.Route, s.TenantID,
			campus, sc.Route.Code, "Sim "+sc.Route.Code, sc.Route.Direction, s.Vehicle, driverCrew,
			motion.EncodePolyline(pts), int32(plan.DistanceM), runStart); err != nil { // planned at the run's start: the no_trip re-check window
			return err
		}
		seq := 0
		for _, w := range sc.Route.Path {
			if w.Stop == "" {
				continue
			}
			seq++
			win, _ := plan.Stop(w.Stop)
			var id int64
			if err := q("stop", `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, radius_m, planned_offset_s)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, &id, s.TenantID, s.Route, seq, w.Stop,
				w.At[0], w.At[1], w.RadiusM, int32(win.ArriveS)); err != nil {
				return err
			}
			s.Stops[w.Stop] = id
		}
		routeCol, stopCol := "to_route_id", "to_stop_id"
		if sc.Route.Direction == "from_school" {
			routeCol, stopCol = "from_route_id", "from_stop_id"
		}
		mobile := 9000000001
		for i, st := range sc.Students {
			var id int64
			if err := q("student", `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, `+
				routeCol+`, `+stopCol+`) VALUES ($1, $2, $3, $4, 'Grade 5', $5, $6) RETURNING id`, &id, s.TenantID,
				campus, fmt.Sprintf("SIM-%03d", i+1), st.Name, s.Route, s.Stops[st.Stop]); err != nil {
				return err
			}
			s.Students[st.Name] = id
			if err := ex("card", `INSERT INTO rfid_cards (tenant_id, student_id, uid, issued_at)
				VALUES ($1, $2, $3, now() - interval '1 day')`, s.TenantID, id, st.Card); err != nil {
				return err
			}
			for g := range st.Guardians {
				var gid int64
				if err := q("guardian", `INSERT INTO guardians (tenant_id, name, mobile) VALUES ($1, $2, $3) RETURNING id`,
					&gid, s.TenantID, fmt.Sprintf("Parent %d of %s", g+1, st.Name), fmt.Sprint(mobile)); err != nil {
					return err
				}
				mobile++
				if err := ex("link", `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
					VALUES ($1, $2, $3, $4, $5)`, s.TenantID, id, gid, []string{"mother", "father", "guardian", "other"}[g],
					g == 0); err != nil {
					return err
				}
			}
			s.Guardians[id] = st.Guardians
		}
		if err := ex("roster", `INSERT INTO vehicle_rosters (tenant_id, vehicle_id, ver) VALUES ($1, $2, 1)`,
			s.TenantID, s.Vehicle); err != nil {
			return err
		}
		allocated := runStart.Add(-30 * time.Minute)
		for range 5 { // a random uid may already exist
			uidHex, err := randHex(3)
			if err != nil {
				return err
			}
			s.Unit.UID = "SB-" + strings.ToUpper(uidHex)
			var exists bool
			if err := q("uid", `SELECT EXISTS (SELECT 1 FROM bus_units WHERE uid = $1)`, &exists, s.Unit.UID); err != nil {
				return err
			}
			if !exists {
				break
			}
		}
		// last_seen_at = now: the worker counts a unit's silence from the trip window's start (M4.3b unit_offline),
		// and the run's timeline lies in the past — a unit that hasn't connected yet mustn't look 10 min silent.
		if err := q("unit", `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at,
			installed_at, last_seen_at) VALUES ($1, $2, $3, $4, $5, 'installed', $6, $6, now()) RETURNING id`, &s.Unit.ID,
			s.Unit.UID, HWRev, hash, s.TenantID, s.Vehicle, allocated); err != nil {
			return err
		}
		if sc.UnitStart != nil || sc.AutoStart { // scheduled: the unit starts it (TRIP_START) or M8R.26 auto-starts it
			return q("trip", `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id, driver_crew_id)
				VALUES ($1, $2, ($3::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $4, $5, $6) RETURNING id`,
				&s.Trip, s.TenantID, s.Route, runStart, s.Vehicle, s.Unit.ID, driverCrew)
		}
		return q("trip", `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id, driver_crew_id, status,
			started_at, started_by) VALUES ($1, $2, ($3::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $4, $5, $6,
			'started', $3, 'unit') RETURNING id`, &s.Trip, s.TenantID, s.Route, runStart.Add(-time.Minute), s.Vehicle,
			s.Unit.ID, driverCrew)
	})
	if err != nil {
		return s, fmt.Errorf("seed %s: %w", s.Code, err)
	}
	return s, nil
}

// RecordCrewPosition inserts a simulated crew phone GPS fix into trip_crew_positions and wakes sf_trips (M8R.30/M8R.29).
func RecordCrewPosition(ctx context.Context, pool *pgxpool.Pool, s School, at time.Time, lat, lon float64, accuracyM float32) error {
	if s.DriverCrewID == 0 {
		return fmt.Errorf("crew position %s: no driver_crew_id seeded", s.Code)
	}
	return platformdb.InPlatform(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO trip_crew_positions (tenant_id, trip_id, crew_id, at, lat, lon, accuracy_m)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (tenant_id, trip_id, crew_id, at) DO NOTHING`,
			s.TenantID, s.Trip, s.DriverCrewID, at, lat, lon, accuracyM); err != nil {
			return fmt.Errorf("crew position %s: %w", s.Code, err)
		}
		if _, err := tx.Exec(ctx, `SELECT pg_notify('sf_trips', '')`); err != nil {
			return fmt.Errorf("crew position notify %s: %w", s.Code, err)
		}
		return nil
	})
}

func randHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("seed: %w", err)
	}
	return hex.EncodeToString(b), nil
}
