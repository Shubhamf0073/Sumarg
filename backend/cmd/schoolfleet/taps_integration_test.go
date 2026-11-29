//go:build integration

package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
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

// M3.4 on the real database, two schools sharing a card uid: the server decides board / alight / duplicate (the
// unit's r and a trip id of the other school are ignored), the boarding stores the stop within its radius (else
// off-stop), parents get one notice per guardian, an unknown card raises an alert with its photo, an SOS a critical
// alert; a photo that comes before or after its tap ends up on it; a resend changes nothing; events from before the
// unit's allocation are refused; parked rows replay once; and each school sees only its own events under RLS.
func TestTapsTwoSchools(t *testing.T) {
	appURL, platURL := os.Getenv("TEST_APP_URL"), os.Getenv("TEST_PLATFORM_URL")
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	card := "04A1B2C3D4E5F6" // issued in both schools

	type side struct {
		s                    school
		bus, route, stop     int64
		trip                 int64
		student, mismatch    int64
		guardianA, guardianB int64
		unit                 ingest.Unit
	}
	setup := func(s school, reg string, withTrip bool) side {
		t.Helper()
		o := e.owner(t, s)
		campus := e.campusOf(t, s)
		x := side{s: s}
		x.bus = e.vehicle(t, o, campus, reg)
		x.route, x.stop = e.routeOnBus(t, o, campus, x.bus, "R-01", "to_school") // stop at 23.01, 72.5, 60 m
		other, _ := e.routeWithStops(t, o, campus, "R-02", "to_school", 1)
		if withTrip {
			e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
				VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now() - interval '30 minutes',
				'admin') RETURNING id`, &x.trip, s.id, x.route, x.bus)
		}
		student := func(adm, name string, route int64) int64 {
			var id int64
			e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
				VALUES ($1, $2, $3, $4, 'Grade 5', $5) RETURNING id`, &id, s.id, campus, adm, name, route)
			return id
		}
		x.student = student("A-1", "Aarav Shah", x.route)
		x.mismatch = student("A-2", "Diya Patel", other) // rides R-02, taps on R-01's bus
		e.exec(t, `INSERT INTO rfid_cards (tenant_id, student_id, uid, issued_at) VALUES ($1, $2, $3, now() - interval '1 day')`,
			s.id, x.student, card)
		e.exec(t, `INSERT INTO rfid_cards (tenant_id, student_id, uid, issued_at) VALUES ($1, $2, '0A1B2C3D', now() - interval '1 day')`,
			s.id, x.mismatch)
		x.guardianA = e.guardian(t, s, fmt.Sprintf("9%09d", s.id*10+1), true)
		x.guardianB = e.guardian(t, s, fmt.Sprintf("9%09d", s.id*10+2), true)
		for i, g := range []int64{x.guardianA, x.guardianB} {
			e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
				VALUES ($1, $2, $3, 'mother', $4)`, s.id, x.student, g, i == 0)
		}
		x.unit = ingest.Unit{UID: randomUID(t), TenantID: s.id, VehicleID: &x.bus, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'C1', 'x', $2, $3, 'installed', now() - interval '1 hour', now() - interval '1 hour')
			RETURNING id`, &x.unit.ID, x.unit.UID, s.id, x.bus)
		return x
	}
	A, B := setup(a, "GJ01TP0012", true), setup(b, "GJ01TP0034", false)

	plat, err := platformdb.Open(ctx, baseconfig.Secret(platURL), db.Options{Name: "test-taps", MaxConns: 3})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	files := t.TempDir()
	store := ingest.DBPipeline{DB: func(ctx2 context.Context, fn func(pgx.Tx) error) error { return platformdb.InPlatform(ctx2, plat, fn) },
		FilesDir: files}
	p := ingest.NewPipeline(store, clock.System{}, slog.New(slog.DiscardHandler))
	handle := func(m ingest.Message) {
		t.Helper()
		if m.Received.IsZero() {
			m.Received = now
		}
		if err := p.Handle(ctx, m); err != nil {
			t.Fatalf("%s %s: %v", m.Unit.UID, m.Channel, err)
		}
	}
	tap := func(seq int64, at time.Time, uid, r string, trip int64, la float64) string {
		return fmt.Sprintf(`{"s":%d,"t":%d,"k":"TAP","la":%v,"lo":72.5,"d":{"uid":%q,"r":%q,"trip":%d,"ph":1}}`,
			seq, at.Unix(), la, uid, r, trip)
	}
	telemetry := func(u ingest.Unit, evs ...string) []byte {
		return []byte(fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.1.0","recs":[],"evs":[%s]}`, u.UID, strings.Join(evs, ",")))
	}
	jpeg := func(n byte) []byte { return append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{n}, 200)...) }

	t1 := now.Add(-10 * time.Minute)
	// A scheduled trip on A's bus (route R-02): a unit naming it gets the trip actually running instead.
	var stale int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status)
		SELECT $1, id, (now() AT TIME ZONE 'Asia/Kolkata')::date, $2, 'scheduled' FROM routes
		WHERE tenant_id = $1 AND code = 'R-02' RETURNING id`, &stale, a.id, A.bus)
	// The photo of tap 10 comes first (journal order can differ after a reconnect).
	handle(ingest.Message{Unit: A.unit, Channel: ingest.ChanPhoto, PhotoSeq: 10, Payload: jpeg(1)})
	batchA := telemetry(A.unit,
		tap(10, t1, card, "U", B.trip+999999, 23.01),             // at the stop; r and a foreign trip id ignored
		tap(11, t1.Add(5*time.Second), card, "B", A.trip, 23.01), // second tap: duplicate
		tap(12, t1.Add(10*time.Second), "0BADCAFE", "U", A.trip, 23.01),
		tap(13, t1.Add(15*time.Second), "0A1B2C3D", "B", A.trip, 23.01), // other route: still boards
		fmt.Sprintf(`{"s":14,"t":%d,"k":"SOS","la":23.01,"lo":72.5,"d":{"src":"btn1"}}`, t1.Add(20*time.Second).Unix()),
		fmt.Sprintf(`{"s":15,"t":%d,"k":"GPS_LOST"}`, t1.Add(25*time.Second).Unix()),
		tap(16, t1.Add(89*time.Second), card, "A", A.trip, 23.2),  // 89 s after the board: duplicate
		tap(18, t1.Add(90*time.Second), card, "A", stale, 23.2),   // 90 s: off-stop alight; scheduled trip id ignored
		tap(19, t1.Add(120*time.Second), card, "B", A.trip, 23.2), // 30 s after the alight: duplicate, not a board
		// from before the unit joined school A: refused
		tap(17, now.Add(-2*time.Hour), card, "B", A.trip, 23.01),
	)
	handle(ingest.Message{Unit: A.unit, Channel: ingest.ChanTelemetry, Payload: batchA})
	handle(ingest.Message{Unit: A.unit, Channel: ingest.ChanTelemetry, Payload: batchA}) // resend
	handle(ingest.Message{Unit: A.unit, Channel: ingest.ChanPhoto, PhotoSeq: 12, Payload: jpeg(2)})
	handle(ingest.Message{Unit: A.unit, Channel: ingest.ChanPhoto, PhotoSeq: 12, Payload: jpeg(2)}) // resend

	// School B: same card, no trip on the bus → event only; SOS → B's alert.
	handle(ingest.Message{Unit: B.unit, Channel: ingest.ChanTelemetry, Payload: telemetry(B.unit,
		tap(10, t1, card, "B", A.trip, 23.01),
		fmt.Sprintf(`{"s":11,"t":%d,"k":"SOS"}`, t1.Unix()))})

	type boarding struct {
		student int64
		kind    string
		stop    *int64
		photo   *int64
		trip    int64
	}
	boardings := func(x side) []boarding {
		t.Helper()
		var out []boarding
		rows, err := plat.Query(ctx, `SELECT student_id, kind, stop_id, photo_file_id, trip_id FROM boardings
			WHERE tenant_id = $1 AND unit_id = $2 ORDER BY at`, x.s.id, x.unit.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var r boarding
			if err := rows.Scan(&r.student, &r.kind, &r.stop, &r.photo, &r.trip); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		return out
	}
	ba := boardings(A)
	if len(ba) != 3 {
		t.Fatalf("school A boardings = %+v", ba)
	}
	if r := ba[0]; r.student != A.student || r.kind != "board" || r.stop == nil || *r.stop != A.stop || r.photo == nil ||
		r.trip != A.trip {
		t.Fatalf("board = %+v", r)
	}
	if r := ba[1]; r.student != A.mismatch || r.kind != "board" || r.photo != nil {
		t.Fatalf("other route's child = %+v", r)
	}
	if r := ba[2]; r.student != A.student || r.kind != "alight" || r.stop != nil {
		t.Fatalf("off-stop alight = %+v", r)
	}
	if r := ba[2]; r.trip != A.trip {
		t.Fatalf("alight on trip %d, want the running trip %d", r.trip, A.trip)
	}
	// Tap 17 (before the unit joined school A) is not A's, but the batch is kept raw for Previa staff.
	if n := e.count(t, `SELECT count(*) FROM unit_rejects WHERE unit_id = $1 AND reason = 'before_allocation'`,
		A.unit.ID); n == 0 {
		t.Fatal("a tap from before the allocation was dropped")
	}
	if n := len(boardings(B)); n != 0 {
		t.Fatalf("school B: %d boardings without a trip", n)
	}

	results := func(x side) string {
		t.Helper()
		var s string
		e.q(t, `SELECT string_agg(seq || '=' || coalesce(result, '-'), ' ' ORDER BY seq) FROM unit_events
			WHERE tenant_id = $1 AND unit_id = $2`, &s, x.s.id, x.unit.ID)
		return s
	}
	if got := results(A); got != "10=board 11=duplicate 12=unknown_card 13=board 14=alert 15=- 16=duplicate 18=alight 19=duplicate" {
		t.Fatalf("school A events: %s", got)
	}
	if got := results(B); got != "10=no_trip 11=alert" {
		t.Fatalf("school B events: %s", got)
	}

	// Notices: Aarav's two guardians, once per boarding (the resend added none); none for Diya (no guardian).
	var notices int
	e.q(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event IN ('boarded','alighted')
		AND guardian_id IN ($2, $3)`, &notices, a.id, A.guardianA, A.guardianB)
	if notices != 4 {
		t.Fatalf("school A notices = %d", notices)
	}
	var body string
	e.q(t, `SELECT body FROM notifications WHERE tenant_id = $1 AND event = 'boarded' AND guardian_id = $2`, &body,
		a.id, A.guardianA)
	if !strings.HasPrefix(body, "Aarav boarded Bus 12 at ") || strings.Contains(body, "Shah") {
		t.Fatalf("boarded body = %q", body)
	}
	e.q(t, `SELECT body FROM notifications WHERE tenant_id = $1 AND event = 'alighted' AND guardian_id = $2`, &body,
		a.id, A.guardianA)
	if !strings.HasPrefix(body, "Aarav got off Bus 12 at ") {
		t.Fatalf("alighted body = %q", body)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event IN ('boarded','alighted')`,
		b.id); n != 0 {
		t.Fatalf("school B notices = %d", n)
	}

	// Alerts: A's unknown card (photo attached after it came) and SOS; B's SOS on B's bus without a trip.
	alerts := func(x side) string {
		t.Helper()
		var s string
		e.q(t, `SELECT string_agg(kind || '/' || severity || '/' || (photo_file_id IS NOT NULL) || '/' ||
				coalesce(trip_id::text, '-') || '/' || (vehicle_id = $3), ' ' ORDER BY kind)
			FROM alerts WHERE tenant_id = $1 AND source = 'unit' AND source_key LIKE $2 || ':%'`, &s, x.s.id, x.unit.UID, x.bus)
		return s
	}
	if got := alerts(A); got != fmt.Sprintf("sos/critical/false/%d/true unknown_card/normal/true/%d/true", A.trip, A.trip) {
		t.Fatalf("school A alerts: %s", got)
	}
	if got := alerts(B); got != "sos/critical/false/-/true" {
		t.Fatalf("school B alerts: %s", got)
	}

	// Photos: one files row per tap (resends add none), expiring with the school's retention, on disk as sent.
	var key string
	var expires time.Time
	e.q(t, `SELECT storage_key FROM files WHERE tenant_id = $1 AND source_key = $2`, &key, a.id, A.unit.UID+":12")
	e.q(t, `SELECT expires_at FROM files WHERE tenant_id = $1 AND source_key = $2`, &expires, a.id, A.unit.UID+":12")
	if !strings.HasPrefix(key, fmt.Sprintf("%d/boarding_photo/", a.id)) || expires.Sub(now) < 29*24*time.Hour {
		t.Fatalf("photo row: %s expires %v", key, expires)
	}
	if got, err := os.ReadFile(filepath.Join(files, filepath.FromSlash(key))); err != nil || !bytes.Equal(got, jpeg(2)) {
		t.Fatalf("photo file: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM files WHERE tenant_id = $1 AND source_key LIKE $2 || ':%'`, a.id,
		A.unit.UID); n != 2 {
		t.Fatalf("school A photo rows = %d", n)
	}

	// A photo of a tap from before the unit joined its school (a previous school's journal) never reaches the new
	// school's files: B's unit replays tap 77 from two hours ago, then its photo. Held platform-side instead.
	handle(ingest.Message{Unit: B.unit, Channel: ingest.ChanTelemetry, Payload: telemetry(B.unit,
		tap(77, now.Add(-2*time.Hour), card, "B", 0, 23.01))})
	handle(ingest.Message{Unit: B.unit, Channel: ingest.ChanPhoto, PhotoSeq: 77, Payload: jpeg(7)})
	handle(ingest.Message{Unit: B.unit, Channel: ingest.ChanPhoto, PhotoSeq: 77, Payload: jpeg(7)}) // resend
	if n := e.count(t, `SELECT count(*) FROM files WHERE source_key = $1`, B.unit.UID+":77"); n != 0 {
		t.Fatalf("a previous school's photo reached a school's files (%d rows)", n)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_rejects WHERE unit_id = $1 AND reason = 'pending_tap'
		AND photo_seq = 77 AND replayed_at IS NULL`, B.unit.ID); n != 1 {
		t.Fatalf("held photos = %d", n)
	}
	// The photo of tap 10 came before its TAP: held, then moved into A's files with the TAP (checked above).
	if n := e.count(t, `SELECT count(*) FROM unit_rejects WHERE unit_id = $1 AND photo_seq = 10
		AND replayed_at IS NOT NULL`, A.unit.ID); n != 1 {
		t.Fatalf("tap 10's held photo promoted %d times", n)
	}

	// A photo held before the unit's current allocation (under a previous school) is never released to this school,
	// even if a later TAP reuses its seq (a reset unit): A's unit gets a current TAP 30 for a photo held 2 h ago.
	e.exec(t, `INSERT INTO unit_rejects (unit_id, channel, reason, payload, received_at, photo_seq)
		VALUES ($1, 'photo', 'pending_tap', $2, now() - interval '2 hours', 30)`, A.unit.ID, jpeg(3))
	handle(ingest.Message{Unit: A.unit, Channel: ingest.ChanTelemetry, Payload: telemetry(A.unit,
		tap(30, t1.Add(7*time.Minute), "0BADCAFE", "U", A.trip, 23.01))})
	if n := e.count(t, `SELECT count(*) FROM files WHERE source_key = $1`, A.unit.UID+":30"); n != 0 {
		t.Fatal("a photo held before the allocation reached the school's files")
	}
	if n := e.count(t, `SELECT count(*) FROM unit_rejects WHERE unit_id = $1 AND photo_seq = 30 AND replayed_at IS NULL`,
		A.unit.ID); n != 1 {
		t.Fatal("the old held photo stays held")
	}

	// Replay: a batch parked by M3.3 (a later tap: Aarav boards again) and a row still invalid.
	parked := telemetry(A.unit, tap(20, t1.Add(6*time.Minute), card, "B", A.trip, 23.01))
	var parkedID, invalidID int64
	e.q(t, `INSERT INTO unit_rejects (unit_id, channel, reason, payload, received_at)
		VALUES ($1, 'telemetry', 'pending_events', $2, now() - interval '5 minutes') RETURNING id`, &parkedID, A.unit.ID, parked)
	e.q(t, `INSERT INTO unit_rejects (unit_id, channel, reason, payload, received_at)
		VALUES ($1, 'telemetry', 'invalid', '{"v":1}', now() - interval '5 minutes') RETURNING id`, &invalidID, B.unit.ID)
	if err := p.Replay(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.Replay(ctx); err != nil { // twice: still one boarding
		t.Fatal(err)
	}
	if ba = boardings(A); len(ba) != 4 || ba[3].kind != "board" || ba[3].student != A.student {
		t.Fatalf("after replay: %+v", ba)
	}
	var replayed *time.Time
	e.q(t, `SELECT replayed_at FROM unit_rejects WHERE id = $1`, &replayed, parkedID)
	if replayed == nil {
		t.Fatal("parked row not marked replayed")
	}
	e.q(t, `SELECT replayed_at FROM unit_rejects WHERE id = $1`, &replayed, invalidID)
	if replayed != nil {
		t.Fatal("an invalid row stays unreplayed")
	}

	// Under RLS each school sees only its own events, alerts and boardings.
	app, err := db.OpenApp(ctx, baseconfig.Secret(appURL), db.Options{Name: "test-taps-app", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	for _, c := range []struct{ mine, theirs side }{{A, B}, {B, A}} {
		var own, other int
		if err := db.InTenantReadOnly(ctx, app, c.mine.s.id, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM unit_events WHERE unit_id = $1`, c.mine.unit.ID).
				Scan(&own); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM unit_events WHERE unit_id = $1)
				+ (SELECT count(*) FROM alerts WHERE source_key LIKE $2 || ':%')
				+ (SELECT count(*) FROM boardings WHERE unit_id = $1)`, c.theirs.unit.ID, c.theirs.unit.UID).Scan(&other)
		}); err != nil {
			t.Fatal(err)
		}
		if own == 0 || other != 0 {
			t.Fatalf("school %s under RLS: own events %d, other school's rows %d", c.mine.s.code, own, other)
		}
	}
}
