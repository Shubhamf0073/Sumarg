//go:build integration

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	baseconfig "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
)

// M8R.4 on the real database, two schools issuing the same UHF EPCs: the docs/05 §3 Rev R table, rows 1–6 —
// door + found → boarded (parent told at once); found by scan → boarded at the stop; got off + absent → got off at
// the door's time; absent once → nothing; absent twice → got off at the stop after the last sighting, flagged; got
// off but still found → withdrawn — with parent notices in the same transaction, a resend changing nothing, an
// empty-bus scan settling a campus drop (human decision 2026-12-22), and each school's cards deciding only its own
// trip.
func TestRevRReconcileTwoSchools(t *testing.T) {
	platURL := os.Getenv("TEST_PLATFORM_URL")
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	cards := []string{"E2801160600002084A1B2C01", "E2801160600002084A1B2C02", "E2801160600002084A1B2C03"}

	type side struct {
		s        school
		bus      int64
		trip     int64
		students []int64 // Student-1..3, cards[i]
		unit     ingest.Unit
	}
	setup := func(s school, reg string) side {
		t.Helper()
		o := e.owner(t, s)
		campus := e.campusOf(t, s)
		x := side{s: s}
		x.bus = e.vehicle(t, o, campus, reg)
		route, _ := e.routeOnBus(t, o, campus, x.bus, "R-01", "to_school")
		e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
			VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now() - interval '30 minutes',
			'admin') RETURNING id`, &x.trip, s.id, route, x.bus)
		for i, c := range cards {
			var id int64
			e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
				VALUES ($1, $2, $3, $4, 'Grade 5', $5) RETURNING id`, &id, s.id, campus, fmt.Sprintf("R-%d", i+1),
				fmt.Sprintf("Student-%d", i+1), route)
			e.exec(t, `INSERT INTO rfid_cards (tenant_id, student_id, uid, issued_at)
				VALUES ($1, $2, $3, now() - interval '1 day')`, s.id, id, c)
			g := e.guardian(t, s, fmt.Sprintf("9%09d", s.id*10+int64(i)), true)
			e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
				VALUES ($1, $2, $3, 'mother', true)`, s.id, id, g)
			x.students = append(x.students, id)
		}
		x.unit = ingest.Unit{UID: randomUID(t), TenantID: s.id, VehicleID: &x.bus, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'R', 'x', $2, $3, 'installed', now() - interval '1 hour', now() - interval '1 hour')
			RETURNING id`, &x.unit.ID, x.unit.UID, s.id, x.bus)
		return x
	}
	A, B := setup(a, "GJ01RC0012"), setup(b, "GJ01RC0034")

	plat, err := platformdb.Open(ctx, baseconfig.Secret(platURL), db.Options{Name: "test-revr-rec", MaxConns: 3})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	store := ingest.DBPipeline{DB: func(ctx2 context.Context, fn func(pgx.Tx) error) error {
		return platformdb.InPlatform(ctx2, plat, fn)
	}, FilesDir: t.TempDir()}
	p := ingest.NewPipeline(store, clock.System{}, slog.New(slog.DiscardHandler))
	handle := func(u ingest.Unit, evs ...string) {
		t.Helper()
		body := fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.2.0","recs":[],"evs":[%s]}`, u.UID, strings.Join(evs, ","))
		if err := p.Handle(ctx, ingest.Message{Unit: u, Channel: ingest.ChanTelemetry, Payload: []byte(body),
			Received: now}); err != nil {
			t.Fatalf("%s: %v", u.UID, err)
		}
	}
	t0 := now.Add(-20 * time.Minute)
	ev := func(seq int64, dt int, k, d string) string {
		return fmt.Sprintf(`{"s":%d,"t":%d,"k":%q,"d":%s}`, seq, t0.Add(time.Duration(dt)*time.Second).Unix(), k, d)
	}
	doorEv := func(seq int64, dt, card int, r string) string {
		return ev(seq, dt, "DOOR", fmt.Sprintf(`{"uid":%q,"r":%q}`, cards[card], r))
	}
	list := func(idx ...int) string {
		q := make([]string, len(idx))
		for i, c := range idx {
			q[i] = fmt.Sprintf("%q", cards[c])
		}
		return "[" + strings.Join(q, ",") + "]"
	}
	stop1 := []string{
		ev(1, 0, "STOPPED", `{}`),
		doorEv(2, 5, 0, "I"), // row 1: Student-1 boards at once
		ev(3, 30, "MOVING", `{}`),
		// Student-1 found; Student-2 found with no door read → row 2, boarded at the stop (t0)
		ev(4, 60, "SCAN", fmt.Sprintf(`{"id":1,"why":"stop","in":%s,"n":2}`, list(0, 1))),
	}
	rest := []string{
		ev(5, 120, "STOPPED", `{}`),
		doorEv(6, 125, 0, "O"), // Student-1 gets off …
		doorEv(7, 126, 1, "O"), // Student-2's card read at the door …
		doorEv(8, 127, 2, "I"), // row 1: Student-3 boards
		ev(9, 150, "MOVING", `{}`),
		// … Student-1 absent → row 3 (got off at 125 s); Student-2 still found → row 6 (withdrawn)
		ev(10, 180, "SCAN", fmt.Sprintf(`{"id":2,"why":"stop","pv":1,"in":%s,"out":%s,"n":2}`, list(2), list(0))),
		ev(11, 240, "STOPPED", `{}`),
		ev(12, 270, "MOVING", `{}`),
		ev(13, 300, "SCAN", fmt.Sprintf(`{"id":3,"why":"stop","pv":2,"out":%s,"n":1}`, list(2))), // row 4: wait
		ev(14, 360, "STOPPED", `{}`),
		ev(15, 390, "MOVING", `{}`),
		ev(16, 420, "SCAN", `{"id":4,"why":"stop","pv":3,"n":1}`), // row 5: absent twice → off at the 240 s stop
		// pv 99 isn't on record (set unknown): Student-1's and Student-3's cards flicker back into "in" after they
		// got off — no one boards again until a known scan (M8R.4a)
		ev(17, 480, "SCAN", fmt.Sprintf(`{"id":5,"why":"stop","pv":99,"in":%s,"n":3}`, list(0, 2))),
	}
	handle(A.unit, stop1...)
	handle(A.unit, rest...)
	handle(A.unit, append(stop1, rest...)...) // resend: nothing new

	// School B: same EPCs, its own trip — stop 1 as in A, then a campus drop settled by the empty-bus scan.
	handle(B.unit, stop1...)
	handle(B.unit,
		ev(5, 600, "STOPPED", `{}`),
		doorEv(6, 605, 0, "O"), // Student-1: pending
		doorEv(7, 606, 1, "O"), // Student-2: pending, then marked off in the crew app before any scan
		ev(8, 610, "IGN_OFF", `{}`),
	)
	var crew int64
	e.q(t, `SELECT id FROM users WHERE tenant_id = $1 ORDER BY id LIMIT 1`, &crew, b.id)
	e.exec(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key, by_user_id)
		VALUES ($1, $2, $3, 'alight', 'manual', $4, 'app:test:m8r4', $5)`, b.id, B.trip, B.students[1],
		t0.Add(620*time.Second), crew)
	// The empty-bus scan finds neither card: Student-1's door read → got off; Student-2 is off already → duplicate.
	handle(B.unit, ev(9, 730, "SCAN", `{"id":2,"why":"empty","n":0,"emp":1}`))

	boardings := func(x side) string {
		t.Helper()
		var out string
		e.q(t, `SELECT coalesce(string_agg(s.name || ' ' || b.kind || ' ' || b.method || ' +'
				|| extract(epoch FROM b.at - $3::timestamptz)::int || CASE WHEN b.flagged THEN ' flagged' ELSE '' END,
				'; ' ORDER BY s.name, b.at), '')
			FROM boardings b JOIN students s ON s.tenant_id = b.tenant_id AND s.id = b.student_id
			WHERE b.tenant_id = $1 AND b.trip_id = $2`, &out, x.s.id, x.trip, t0)
		return out
	}
	results := func(x side) string {
		t.Helper()
		var out string
		e.q(t, `SELECT coalesce(string_agg(seq || '=' || coalesce(result, '-'), ' ' ORDER BY seq), '')
			FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND kind IN ('DOOR', 'SCAN')`, &out, x.s.id, x.unit.ID)
		return out
	}
	if got, want := boardings(A), "Student-1 board door +5; Student-1 alight door +125; "+
		"Student-2 board scan +0; Student-3 board door +127; Student-3 alight scan +240 flagged"; got != want {
		t.Fatalf("school A boardings:\n got %s\nwant %s", got, want)
	}
	if got, want := results(A), "2=board 4=scan 6=alight 7=withdrawn 8=board 10=scan 13=scan 16=scan 17=scan"; got != want {
		t.Fatalf("school A results: %s, want %s", got, want)
	}
	if got, want := boardings(B), "Student-1 board door +5; Student-1 alight door +605; "+
		"Student-2 board scan +0; Student-2 alight manual +620"; got != want {
		t.Fatalf("school B boardings:\n got %s\nwant %s", got, want)
	}
	if got, want := results(B), "2=board 4=scan 6=alight 7=duplicate 9=scan"; got != want {
		t.Fatalf("school B results: %s, want %s", got, want)
	}
	var cardsOf string
	e.q(t, `SELECT array_to_string(scan_cards, ',') FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND seq = 10`,
		&cardsOf, a.id, A.unit.ID)
	if cardsOf != cards[1]+","+cards[2] {
		t.Fatalf("scan 2's rebuilt set: %s", cardsOf)
	}

	// One push per boarding to the child's guardian, in the boarding's transaction; the withdrawn read and the
	// "absent once" scan tell no one.
	notices := func(x side, student int64) string {
		t.Helper()
		var out string
		e.q(t, `SELECT coalesce(string_agg(n.event, ',' ORDER BY b.at), '') FROM notifications n
			JOIN boardings b ON b.tenant_id = n.tenant_id AND b.id = (n.data->>'boarding_id')::bigint
			WHERE n.tenant_id = $1 AND b.student_id = $2`, &out, x.s.id, student)
		return out
	}
	for _, c := range []struct {
		x    side
		i    int
		want string
	}{
		{A, 0, "boarded,alighted"}, {A, 1, "boarded"}, {A, 2, "boarded,alighted"},
		{B, 0, "boarded,alighted"}, {B, 1, "boarded"}, {B, 2, ""},
	} {
		if got := notices(c.x, c.x.students[c.i]); got != c.want {
			t.Fatalf("school %d Student-%d notices: %q, want %q", c.x.s.id, c.i+1, got, c.want)
		}
	}
	for _, x := range []side{A, B} {
		if n := e.count(t, `SELECT count(*) FROM boardings b JOIN trips tr ON tr.tenant_id = b.tenant_id
			AND tr.id = b.trip_id WHERE b.tenant_id = $1 AND tr.vehicle_id <> $2`, x.s.id, x.bus); n != 0 {
			t.Fatalf("school %d: %d boardings on another bus", x.s.id, n)
		}
	}
}
