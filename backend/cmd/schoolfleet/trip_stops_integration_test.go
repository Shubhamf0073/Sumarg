//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/worker"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// TestTripStopsAndETA (M4.2b, docs/05 §5): a running trip's fixes record arrivals and departures at its route's stops
// (in the positions' transaction, only for the unit's own school and trip), the parent and crew live views show the
// next stop and the ETA at the child's stop, a completed trip's unreached stops become skipped, and the worker learns
// each stop's offset from the last trips — every school on its own data.
func TestTripStopsAndETA(t *testing.T) {
	e, a, b := newAuthEnv(t)
	e.schoolFeaturesOn(t, a, b)
	ctx := t.Context()
	la, lb := e.liveSchool(t, a), e.liveSchool(t, b)

	// Three stops 1.1 km apart going north (planned 0 / 5 / 10 min); the child gets on at the third.
	stops := func(ls liveSchool) [3]int64 {
		var ids [3]int64
		for i := range ids {
			e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, radius_m, planned_offset_s)
				VALUES ($1, $2, $3, $4, $5, 72.5, 60, $6) RETURNING id`, &ids[i], ls.id, ls.route, i+1,
				fmt.Sprintf("Stop %d", i+1), 23.0+0.01*float64(i), 300*i)
		}
		e.exec(t, `UPDATE students SET to_stop_id = $1 WHERE tenant_id = $2 AND to_route_id = $3`, ids[2], ls.id, ls.route)
		return ids
	}
	sa, sb := stops(la), stops(lb)
	unit := func(ls liveSchool) ingest.Unit {
		u := ingest.Unit{UID: randomUID(t), TenantID: ls.id, VehicleID: &ls.bus1, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'C1', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day') RETURNING id`,
			&u.ID, u.UID, ls.id, ls.bus1)
		return u
	}
	ua, ub := unit(la), unit(lb)

	store := ingest.DBPipeline{DB: ingest.InPlatform(e.plat), FilesDir: t.TempDir()}
	if err := store.EnsurePartitions(ctx); err != nil {
		t.Fatal(err)
	}
	p := ingest.NewPipeline(store, clock.System{}, slog.New(slog.DiscardHandler))
	now := time.Now().UTC().Truncate(time.Second)
	seq := int64(0)
	send := func(u ingest.Unit, ago time.Duration, lat float64) {
		t.Helper()
		seq++
		m := ingest.Message{Unit: u, Channel: ingest.ChanTelemetry, Received: now, Payload: []byte(fmt.Sprintf(
			`{"v":1,"did":%q,"fw":"0.1.0","recs":[{"s":%d,"t":%d,"la":%v,"lo":72.5,"sp":20.0}]}`, u.UID, seq,
			now.Add(-ago).Unix(), lat))}
		if err := p.Handle(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	type visit struct {
		arrived, departed *time.Time
		skipped           bool
	}
	visits := func(tenant, trip int64) map[int64]visit {
		t.Helper()
		out := map[int64]visit{}
		if err := e.plat(ctx, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT stop_id, arrived_at, departed_at, skipped FROM trip_stops
				WHERE tenant_id = $1 AND trip_id = $2`, tenant, trip)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id int64
				var v visit
				if err := rows.Scan(&id, &v.arrived, &v.departed, &v.skipped); err != nil {
					return err
				}
				out[id] = v
			}
			return rows.Err()
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// A's trip started 10 min ago. Its bus waits at stop 1 (300 s ago), leaves (550 m north, 290 s ago) and is at
	// stop 2 since 200 s ago (55 m short of it): 400 s into a stop planned at 300 s, a third late.
	send(ua, 300*time.Second, 23.0)
	send(ua, 290*time.Second, 23.005)
	send(ua, 200*time.Second, 23.0095)
	va := visits(a.id, la.trip)
	if len(va) != 2 || va[sa[0]].arrived == nil || va[sa[0]].departed == nil || va[sa[1]].arrived == nil ||
		va[sa[1]].departed != nil {
		t.Fatalf("A trip_stops: %+v", va)
	}
	if !va[sa[0]].arrived.Equal(now.Add(-300*time.Second)) || va[sa[1]].arrived.After(now.Add(-200*time.Second)) ||
		va[sa[1]].arrived.Before(now.Add(-290*time.Second)) {
		t.Fatalf("A times: stop 1 %v, stop 2 %v", va[sa[0]].arrived, va[sa[1]].arrived)
	}
	if vb := visits(b.id, lb.trip); len(vb) != 0 {
		t.Fatalf("B got trip_stops from A's bus: %+v", vb)
	}

	// The store never writes another school's trip, nor a visit outside the trip's own time.
	arr := now.Add(-time.Minute)
	if _, err := store.StoreFixes(ctx, ub, &la.trip, []ingest.Fix{{Seq: 900, At: now, Lat: 21.0, Lon: 72.8}},
		now.Add(-time.Hour), nil, []ingest.StopVisit{{StopID: sa[2], ArrivedAt: &arr}}, nil); err != nil {
		t.Fatal(err)
	}
	early := now.Add(-time.Hour)
	if _, err := store.StoreFixes(ctx, ua, &la.trip, []ingest.Fix{{Seq: 901, At: now, Lat: 23.0095, Lon: 72.5}},
		now.Add(-time.Hour), nil, []ingest.StopVisit{{StopID: sa[2], ArrivedAt: &early}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := visits(a.id, la.trip)[sa[2]]; ok {
		t.Fatal("stop 3 written by another school's unit or before the trip started")
	}

	// ── Live views: A's bus is at stop 2; the child's stop 3 is 300 s on, ×4/3 → ~200 s from now. ──
	pinstall := "install-eta-" + strings.ToLower(randomMobile(t))
	ptok, err := otpSignIn(ctx, e.h, e.keys, e.plat, a.id, la.guardian, pinstall)
	if err != nil {
		t.Fatal(err)
	}
	r := e.do(t, bearer(ptok, pinstall, parentLivePath(la.route)))
	wantCode(t, "parent live", r, 200, "")
	next, _ := r.body["next_stop"].(map[string]any)
	if next == nil || next["id"] != float64(sa[1]) || next["name"] != "Stop 2" {
		t.Fatalf("parent next_stop: %s", r.raw)
	}
	etaAt, err := time.Parse(time.RFC3339, fmt.Sprint(r.body["eta_my_stop"]))
	if err != nil || etaAt.Before(now.Add(150*time.Second)) || etaAt.After(now.Add(260*time.Second)) {
		t.Fatalf("eta_my_stop %v (now %v): %s", r.body["eta_my_stop"], now, r.raw)
	}
	install := "install-eta-crew-" + strings.ToLower(randomMobile(t))
	tok := e.pinSession(t, a, install)
	r = e.do(t, bearer(tok, install, crewLivePath(la.trip)))
	wantCode(t, "crew live", r, 200, "")
	if next, _ := r.body["next_stop"].(map[string]any); next == nil || next["id"] != float64(sa[1]) {
		t.Fatalf("crew next_stop: %s", r.raw)
	}
	// B's bus reached nothing yet: heading to its own stop 1.
	bpinstall := "install-eta-b-" + strings.ToLower(randomMobile(t))
	bptok, err := otpSignIn(ctx, e.h, e.keys, e.plat, b.id, lb.guardian, bpinstall)
	if err != nil {
		t.Fatal(err)
	}
	r = e.do(t, bearer(bptok, bpinstall, parentLivePath(lb.route)))
	if next, _ := r.body["next_stop"].(map[string]any); next == nil || next["id"] != float64(sb[0]) ||
		r.body["eta_my_stop"] == nil {
		t.Fatalf("B parent: %s", r.raw)
	}
	// The child's stop behind the bus: no ETA.
	e.exec(t, `UPDATE students SET to_stop_id = $1 WHERE tenant_id = $2 AND to_route_id = $3`, sa[0], a.id, la.route)
	r = e.do(t, bearer(ptok, pinstall, parentLivePath(la.route)))
	if r.body["eta_my_stop"] != nil {
		t.Fatalf("eta for a stop behind the bus: %s", r.raw)
	}

	// ── A's trip ends: stop 3 was never reached → skipped (once); B's running trip is untouched. ──
	e.exec(t, `UPDATE trips SET status = 'completed', ended_at = now(), ended_by = 'driver_app' WHERE id = $1`, la.trip)
	f := ingest.NewTripFollowUp(ingest.InPlatform(e.plat), clock.System{}, slog.New(slog.DiscardHandler), nil)
	res, err := f.Round(ctx)
	if err != nil {
		t.Fatal(err)
	}
	va = visits(a.id, la.trip)
	if res.Skipped < 1 || !va[sa[2]].skipped || va[sa[0]].skipped || va[sa[1]].skipped {
		t.Fatalf("skipped (%d): %+v", res.Skipped, va)
	}
	if res, err = f.Round(ctx); err != nil || e.count(t, `SELECT count(*) FROM trip_stops WHERE tenant_id = $1 AND trip_id = $2
		AND skipped`, a.id, la.trip) != 1 {
		t.Fatalf("second round: %+v %v", res, err)
	}
	if vb := visits(b.id, lb.trip); len(vb) != 0 {
		t.Fatalf("B's running trip got skipped stops: %+v", vb)
	}

	// ── Learned offsets: stop 2 of A has arrivals at ~400 s (above, interpolated) and 200, 260, 300, 1000 s on four
	// earlier trips → median 300; stop 1 has one arrival → planned. B has two trips at stop 2 → planned. ──
	past := func(ls liveSchool, days int, stop int64, off int) {
		var trip int64
		e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by,
				ended_at, ended_by)
			VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date - $3::int, $4, 'completed',
				now() - make_interval(days => $3::int), 'unit', now() - make_interval(days => $3::int) + interval '1 hour',
				'unit') RETURNING id`, &trip, ls.id, ls.route, days, ls.bus1)
		e.exec(t, `INSERT INTO trip_stops (tenant_id, trip_id, stop_id, arrived_at)
			SELECT $1, $2, $3, started_at + make_interval(secs => $4::int) FROM trips WHERE id = $2`, ls.id, trip, stop, off)
	}
	past(la, 1, sa[1], 200)
	past(la, 2, sa[1], 260)
	past(la, 3, sa[1], 1000)
	past(la, 4, sa[1], 300)
	past(lb, 1, sb[1], 100)
	past(lb, 2, sb[1], 120)
	w := worker.TripPlanner{DB: e.plat, Log: slog.New(slog.DiscardHandler), Clock: clock.System{}}
	if _, err := w.LearnOffsets(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	learned := func(stop int64) *int32 {
		var v *int32
		e.q(t, `SELECT learned_offset_s FROM stops WHERE id = $1`, &v, stop)
		return v
	}
	if v := learned(sa[1]); v == nil || *v != 300 {
		got := "NULL"
		if v != nil {
			got = fmt.Sprint(*v)
		}
		t.Fatalf("A stop 2 learned %s, want 300", got)
	}
	if learned(sa[0]) != nil || learned(sb[1]) != nil || learned(sb[0]) != nil {
		t.Fatal("learned offset with fewer than 3 arrivals")
	}
	if n, err := w.LearnOffsets(ctx, time.Now()); err != nil || n != 0 {
		t.Fatalf("second run changed %d stops (%v)", n, err)
	}
}
