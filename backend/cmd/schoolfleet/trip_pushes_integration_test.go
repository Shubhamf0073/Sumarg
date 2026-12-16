//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// TestTripPushesFromUnit (M4.4b, docs/05 §6): a unit's TRIP_START on a to-school trip queues trip_started for the
// riders' guardians (not absent ones); a from-school trip's goes out when the child boards, once per trip; TRIP_END
// inside the campus geofence queues arrived_school for the boarded children's guardians, outside it nothing.
func TestTripPushesFromUnit(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	ist := now.In(clock.IST)
	if ist.Hour() == 0 && ist.Minute() < 45 {
		t.Skip("too close to IST midnight for a same-day trip")
	}
	planned := ist.Add(-10 * time.Minute).Format("15:04")

	type side struct {
		s                      school
		bus, toTrip, fromTrip  int64
		rider, absent, fromKid int64
		gRider, gAbsent, gFrom int64
		riderCard, fromKidCard string
		campusLat, campusLon   float64
		unit                   ingest.Unit
	}
	setup := func(s school, prefix string) side {
		t.Helper()
		x := side{s: s, riderCard: prefix + "0000000001", fromKidCard: prefix + "0000000002"}
		campus := e.campusOf(t, s)
		e.q(t, `SELECT lat FROM campuses WHERE id = $1`, &x.campusLat, campus)
		e.q(t, `SELECT lon FROM campuses WHERE id = $1`, &x.campusLon, campus)
		e.q(t, `SELECT id FROM vehicles WHERE tenant_id = $1`, &x.bus, s.id)
		route := func(code, dir string) int64 {
			var id int64
			e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
				VALUES ($1, $2, $3, $3, $4, $5, $6::time) RETURNING id`, &id, s.id, campus, code, dir, x.bus, planned)
			return id
		}
		toRoute, fromRoute := route("R-TO", "to_school"), route("R-FROM", "from_school")
		trip := func(r int64) int64 {
			var id int64
			e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id)
				VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3) RETURNING id`, &id, s.id, r, x.bus)
			return id
		}
		x.toTrip, x.fromTrip = trip(toRoute), trip(fromRoute)
		student := func(adm, name, col string, r int64, card string) (int64, int64) {
			var id int64
			e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, `+col+`)
				VALUES ($1, $2, $3, $4, 'Grade 4', $5) RETURNING id`, &id, s.id, campus, adm, name, r)
			if card != "" {
				e.exec(t, `INSERT INTO rfid_cards (tenant_id, student_id, uid, issued_at)
					VALUES ($1, $2, $3, now() - interval '1 day')`, s.id, id, card)
			}
			g := e.guardian(t, s, randomMobile(t), true)
			e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
				VALUES ($1, $2, $3, 'mother', true)`, s.id, id, g)
			return id, g
		}
		x.rider, x.gRider = student("P-1", "Kabir Rao", "to_route_id", toRoute, x.riderCard)
		x.absent, x.gAbsent = student("P-2", "Isha Rao", "to_route_id", toRoute, "")
		x.fromKid, x.gFrom = student("P-3", "Vir Rao", "from_route_id", fromRoute, x.fromKidCard)
		e.exec(t, `INSERT INTO absences (tenant_id, student_id, on_date, direction)
			VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, 'both')`, s.id, x.absent)
		x.unit = ingest.Unit{UID: randomUID(t), TenantID: s.id, VehicleID: &x.bus, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'C1', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day') RETURNING id`,
			&x.unit.ID, x.unit.UID, s.id, x.bus)
		return x
	}
	A, B := setup(a, "04AC"), setup(b, "04BC")

	p := ingest.NewPipeline(ingest.DBPipeline{DB: ingest.InPlatform(e.plat), FilesDir: t.TempDir()}, clock.System{},
		slog.New(slog.DiscardHandler))
	send := func(u ingest.Unit, evs ...string) {
		t.Helper()
		m := ingest.Message{Unit: u, Channel: ingest.ChanTelemetry, Received: now, Payload: []byte(fmt.Sprintf(
			`{"v":1,"did":%q,"fw":"0.1.0","recs":[],"evs":[%s]}`, u.UID, strings.Join(evs, ",")))}
		if err := p.Handle(ctx, m); err != nil {
			t.Fatalf("%s: %v", u.UID, err)
		}
	}
	tap := func(seq int64, at time.Time, uid string) string {
		return fmt.Sprintf(`{"s":%d,"t":%d,"k":"TAP","la":23.01,"lo":72.5,"d":{"uid":%q,"r":"N"}}`, seq, at.Unix(), uid)
	}
	tripEv := func(seq int64, kind string, at time.Time, trip int64, lat, lon float64) string {
		return fmt.Sprintf(`{"s":%d,"t":%d,"k":%q,"la":%f,"lo":%f,"d":{"trip":%d,"by":"btn"}}`, seq, at.Unix(), kind,
			lat, lon, trip)
	}
	pushes := func(x side, event string, trip, guardian int64) int {
		t.Helper()
		return e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = $2
			AND (data->>'trip_id')::bigint = $3 AND guardian_id = $4`, x.s.id, event, trip, guardian)
	}

	// To-school start: the rider's guardian, not the absent child's; the other school gets nothing.
	send(A.unit, tripEv(1, "TRIP_START", now.Add(-30*time.Minute), A.toTrip, 23.0, 72.5))
	if pushes(A, "trip_started", A.toTrip, A.gRider) != 1 || pushes(A, "trip_started", A.toTrip, A.gAbsent) != 0 {
		t.Fatalf("to-school trip_started: rider %d, absent %d", pushes(A, "trip_started", A.toTrip, A.gRider),
			pushes(A, "trip_started", A.toTrip, A.gAbsent))
	}
	var body string
	e.q(t, `SELECT body FROM notifications WHERE tenant_id = $1 AND event = 'trip_started' AND guardian_id = $2`,
		&body, a.id, A.gRider)
	if !strings.HasSuffix(body, "(R-TO) has started") || strings.Contains(body, "Kabir") {
		t.Fatalf("trip_started body = %q", body)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'trip_started'`, b.id); n != 0 {
		t.Fatalf("B got %d trip_started from A's unit", n)
	}

	// The rider boards (no second trip_started on a to-school trip); the trip ends at the campus → arrived_school
	// for the boarded child's guardian only. B's trip ends 5 km away → none.
	for _, x := range []side{A, B} {
		if x.s.id == b.id {
			send(x.unit, tripEv(1, "TRIP_START", now.Add(-30*time.Minute), x.toTrip, 23.0, 72.5))
		}
		send(x.unit, tap(2, now.Add(-25*time.Minute), x.riderCard))
		lat := x.campusLat
		if x.s.id == b.id {
			lat += 0.045 // ~5 km north
		}
		send(x.unit, tripEv(3, "TRIP_END", now.Add(-20*time.Minute), x.toTrip, lat, x.campusLon))
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'trip_started'
		AND (data->>'trip_id')::bigint = $2`, a.id, A.toTrip); n != 1 {
		t.Fatalf("to-school trip_started after a board = %d, want 1", n)
	}
	if pushes(A, "arrived_school", A.toTrip, A.gRider) != 1 || pushes(A, "arrived_school", A.toTrip, A.gAbsent) != 0 {
		t.Fatal("arrived_school: want the boarded child's guardian only")
	}
	e.q(t, `SELECT body FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'`, &body, a.id)
	if !strings.Contains(body, " reached school at ") {
		t.Fatalf("arrived_school body = %q", body)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'`, b.id); n != 0 {
		t.Fatalf("B's trip ended outside the geofence: %d arrived_school", n)
	}
	if pushes(B, "trip_started", B.toTrip, B.gRider) != 1 {
		t.Fatal("B's own to-school start queued no trip_started")
	}

	// From-school: the start queues nothing; the child's board does, once (the alight after it adds nothing).
	send(A.unit, tripEv(4, "TRIP_START", now.Add(-10*time.Minute), A.fromTrip, A.campusLat, A.campusLon))
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'trip_started'
		AND (data->>'trip_id')::bigint = $2`, a.id, A.fromTrip); n != 0 {
		t.Fatalf("from-school start queued %d trip_started", n)
	}
	send(A.unit, tap(5, now.Add(-9*time.Minute), A.fromKidCard), tap(6, now.Add(-2*time.Minute), A.fromKidCard))
	if pushes(A, "trip_started", A.fromTrip, A.gFrom) != 1 {
		t.Fatalf("from-school trip_started on board = %d, want 1", pushes(A, "trip_started", A.fromTrip, A.gFrom))
	}
	// A from-school trip ending at the campus is no arrival.
	send(A.unit, tripEv(7, "TRIP_END", now.Add(-time.Minute), A.fromTrip, A.campusLat, A.campusLon))
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'
		AND (data->>'trip_id')::bigint = $2`, a.id, A.fromTrip); n != 0 {
		t.Fatalf("from-school end queued %d arrived_school", n)
	}
}

// TestTripPushesFromDriverApp (M4.4b): the app's start queues trip_started; the app's end queues arrived_school when
// the bus's last fix in the 10 min before the end is inside the campus geofence (A), not when it is outside (B).
func TestTripPushesFromDriverApp(t *testing.T) {
	e, a, b := newAuthEnv(t)
	e.exec(t, `SELECT ensure_position_partitions(1)`)
	for i, s := range []school{a, b} {
		cs := e.crewSchool(t, s)
		install := fmt.Sprintf("install-tp-%d-%s", i, strings.ToLower(randomMobile(t)))
		tok := e.pinSession(t, s, install)
		var stu, g int64
		e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
			VALUES ($1, $2, 'D-1', 'Anya Shah', 'Grade 2', $3) RETURNING id`, &stu, s.id, e.campusOf(t, s), cs.r1)
		g = e.guardian(t, s, randomMobile(t), true)
		e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
			VALUES ($1, $2, $3, 'father', true)`, s.id, stu, g)

		wantCode(t, "inspection", e.do(t, crewPost(tok, install, crewTripPath(cs.t1, "inspection"), inspectionBody())),
			http.StatusOK, "")
		wantCode(t, "start", e.do(t, crewPost(tok, install, crewTripPath(cs.t1, "start"), nil)), http.StatusOK, "")
		if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND guardian_id = $2
			AND event = 'trip_started'`, s.id, g); n != 1 {
			t.Fatalf("school %d: app start queued %d trip_started", i, n)
		}
		e.exec(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key, by_user_id)
			VALUES ($1, $2, $3, 'board', 'manual', now() - interval '20 minutes', 'app:test:1', $4)`,
			s.id, cs.t1, stu, s.driverID)
		var lat, lon float64
		e.q(t, `SELECT lat FROM campuses WHERE tenant_id = $1 AND code = 'MAIN'`, &lat, s.id)
		e.q(t, `SELECT lon FROM campuses WHERE tenant_id = $1 AND code = 'MAIN'`, &lon, s.id)
		older, last := lat+0.045, lat // A: away 30 min ago, at the campus now
		if s.id == b.id {
			older, last = lat, lat+0.045 // B: at the campus 30 min ago, ~5 km away at the end
		}
		e.exec(t, `INSERT INTO positions (tenant_id, unit_id, vehicle_id, trip_id, seq, at, lat, lon, speed_kmh) VALUES
			($1, $2, $3, $4, 1, now() - interval '30 minutes', $5, $7, 0),
			($1, $2, $3, $4, 2, now() - interval '1 minute', $6, $7, 0)`,
			s.id, cs.unit, cs.bus, cs.t1, older, last, lon)
		wantCode(t, "end", e.do(t, crewPost(tok, install, crewTripPath(cs.t1, "end"), nil)), http.StatusOK, "")
		want := 1
		if s.id == b.id {
			want = 0
		}
		if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND guardian_id = $2
			AND event = 'arrived_school'`, s.id, g); n != want {
			t.Fatalf("school %d: app end queued %d arrived_school, want %d", i, n, want)
		}
	}
}
