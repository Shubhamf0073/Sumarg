// Package check compares what the platform stored for a seeded school with the scenario's expectations: boardings
// (student, direction, stop), one push per linked guardian per boarding, TAP results, alerts, filed photos, every
// position and event the unit sent stored once with no seq gap (also after an offline replay), and the bus's live
// row. Every query names the school (sf_platform bypasses RLS), so a row that crossed schools fails the counts.
package check

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/device"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/scenario"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/seed"
)

// Run checks one school and returns its failures (empty = pass).
func Run(ctx context.Context, pool *pgxpool.Pool, sc *scenario.Scenario, s seed.School, res device.Result,
	from, to time.Time,
) ([]string, error) {
	var fails []string
	fail := func(format string, a ...any) { fails = append(fails, fmt.Sprintf(format, a...)) }
	err := platformdb.InPlatformReadOnly(ctx, pool, func(tx pgx.Tx) error {
		names := map[int64]string{}
		for n, id := range s.Students {
			names[id] = n
		}
		stops := map[int64]string{}
		for n, id := range s.Stops {
			stops[id] = n
		}

		// Boardings, in time order.
		rows, err := tx.Query(ctx, `SELECT id, student_id, kind, stop_id, method, flagged FROM boardings
			WHERE tenant_id = $1 AND voided_at IS NULL ORDER BY at, id`, s.TenantID)
		if err != nil {
			return fmt.Errorf("boardings: %w", err)
		}
		var got []scenario.Boarding
		wantNotices := map[string]int{}
		for rows.Next() {
			var id, student int64
			var kind, method string
			var stop *int64
			var flagged bool
			if err := rows.Scan(&id, &student, &kind, &stop, &method, &flagged); err != nil {
				return fmt.Errorf("boardings: %w", err)
			}
			b := scenario.Boarding{Student: names[student], Kind: kind}
			if sc.RevR { // door / scan, and the row-5 flag (M8R.4)
				b.Method, b.Flagged = method, flagged
			}
			if stop != nil {
				b.Stop = stops[*stop]
			}
			got = append(got, b)
			ev := "boarded"
			if kind == "alight" {
				ev = "alighted"
			}
			wantNotices[ev] += s.Guardians[student]
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("boardings: %w", err)
		}
		want := sc.Expect.Boardings
		if want == nil {
			want = []scenario.Boarding{}
		}
		if got == nil {
			got = []scenario.Boarding{}
		}
		if !slices.Equal(got, want) {
			fail("boardings: got %s, want %s", fmtBoardings(got), fmtBoardings(want))
		}

		// One push per linked guardian per boarding, and nothing else for these events.
		gotNotices := map[string]int{}
		var dupes int
		if err := tx.QueryRow(ctx, `SELECT count(*) - count(DISTINCT dedupe_key) FROM notifications
			WHERE tenant_id = $1 AND event IN ('boarded', 'alighted')`, s.TenantID).Scan(&dupes); err != nil {
			return fmt.Errorf("notifications: %w", err)
		}
		rows, err = tx.Query(ctx, `SELECT event, count(*) FROM notifications
			WHERE tenant_id = $1 AND event IN ('boarded', 'alighted') AND channel = 'push' GROUP BY event`, s.TenantID)
		if err != nil {
			return fmt.Errorf("notifications: %w", err)
		}
		for rows.Next() {
			var ev string
			var n int
			if err := rows.Scan(&ev, &n); err != nil {
				return fmt.Errorf("notifications: %w", err)
			}
			gotNotices[ev] = n
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("notifications: %w", err)
		}
		// …and to the right people: every (boarding, linked guardian) has its push, and no push is for another pair.
		var missing, stray int
		if err := tx.QueryRow(ctx, `
			WITH pairs AS (
				SELECT b.id AS boarding, sg.guardian_id AS guardian,
				       CASE b.kind WHEN 'board' THEN 'boarded' ELSE 'alighted' END AS event
				FROM boardings b
				JOIN student_guardians sg ON sg.tenant_id = b.tenant_id AND sg.student_id = b.student_id AND sg.is_active
				WHERE b.tenant_id = $1 AND b.voided_at IS NULL),
			sent AS (
				SELECT (data->>'boarding_id')::bigint AS boarding, guardian_id AS guardian, event FROM notifications
				WHERE tenant_id = $1 AND event IN ('boarded', 'alighted'))
			SELECT (SELECT count(*) FROM pairs p WHERE NOT EXISTS (SELECT 1 FROM sent s
			            WHERE s.boarding = p.boarding AND s.guardian = p.guardian AND s.event = p.event)),
			       (SELECT count(*) FROM sent s WHERE NOT EXISTS (SELECT 1 FROM pairs p
			            WHERE s.boarding = p.boarding AND s.guardian = p.guardian AND s.event = p.event))`,
			s.TenantID).Scan(&missing, &stray); err != nil {
			return fmt.Errorf("notification pairs: %w", err)
		}
		if missing != 0 || stray != 0 {
			fail("notifications: %d (boarding, guardian) pairs without their push, %d pushes for no such pair",
				missing, stray)
		}
		if !maps.Equal(gotNotices, wantNotices) || dupes != 0 {
			fail("notifications: got %v (%d duplicate keys), want %v (one per linked guardian per boarding)",
				gotNotices, dupes, wantNotices)
		}

		// Stop arrivals (trip_stops, M4.2b): every stop the bus reaches once the trip runs is arrived at, on this
		// school's trip only, in route order, departures after arrivals.
		if err := tripStops(ctx, tx, sc, s, fail); err != nil {
			return err
		}

		// TAP results.
		gotTaps, err := tapResults(ctx, tx, s)
		if err != nil {
			return err
		}
		if wantTaps := wantTapResults(sc); !maps.Equal(gotTaps, wantTaps) {
			fail("tap results: got %v, want %v", gotTaps, wantTaps)
		}

		// Results per kind (M8R.4: DOOR board/pending/alight/withdrawn/duplicate, SCAN scan), for the kinds named.
		for k, want := range sc.Expect.EventResults {
			got, err := eventResults(ctx, tx, s, k)
			if err != nil {
				return err
			}
			w := map[string]int{}
			for r, n := range want {
				if n != 0 {
					w[r] = n
				}
			}
			if !maps.Equal(got, w) {
				fail("%s results: got %v, want %v", k, got, w)
			}
		}

		// Events per kind, for the kinds the scenario names.
		for k, want := range sc.Expect.Events {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM unit_events WHERE tenant_id = $1 AND unit_id = $2
				AND kind = $3`, s.TenantID, s.Unit.ID, k).Scan(&n); err != nil {
				return fmt.Errorf("events %s: %w", k, err)
			}
			if n != want {
				fail("%s events: got %d, want %d", k, n, want)
			}
		}

		// The trip: started and ended as expected.
		if te := sc.Expect.Trip; te != nil {
			var status, startedBy, endedBy string
			if err := tx.QueryRow(ctx, `SELECT status, coalesce(started_by, ''), coalesce(ended_by, '') FROM trips
				WHERE tenant_id = $1 AND id = $2`, s.TenantID, s.Trip).Scan(&status, &startedBy, &endedBy); err != nil {
				return fmt.Errorf("trip: %w", err)
			}
			if status != "completed" || startedBy != te.StartedBy || endedBy != te.EndedBy {
				fail("trip: %s, started by %q, ended by %q; want completed, %q, %q", status, startedBy, endedBy,
					te.StartedBy, te.EndedBy)
			}
		}
		if sc.Expect.TripStartedBy != "" {
			var status, startedBy string
			if err := tx.QueryRow(ctx, `SELECT status, coalesce(started_by, '') FROM trips
				WHERE tenant_id = $1 AND id = $2`, s.TenantID, s.Trip).Scan(&status, &startedBy); err != nil {
				return fmt.Errorf("trip started_by: %w", err)
			}
			if status != "started" && status != "completed" {
				fail("trip status: %s, want started or completed", status)
			}
			if startedBy != sc.Expect.TripStartedBy {
				fail("trip started_by: %q, want %q", startedBy, sc.Expect.TripStartedBy)
			}
		}
		if sc.Expect.TripEndCommand {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM unit_commands
				WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_END' AND cmd->'p'->>'trip' = $2::bigint::text`,
				s.Unit.ID, s.Trip).Scan(&n); err != nil {
				return fmt.Errorf("trip_end_command: %w", err)
			}
			if n != 1 {
				fail("trip_end_command: got %d TRIP_END commands for trip %d, want 1", n, s.Trip)
			}
		}

		// Trip pushes (M4.4b): trip_started / arrived_school per guardian, once per trip.
		if want := sc.Expect.TripPushes; want != nil {
			got := map[string]int{}
			rows, err := tx.Query(ctx, `SELECT event, count(DISTINCT dedupe_key) FROM notifications
				WHERE tenant_id = $1 AND event IN ('trip_started', 'arrived_school') AND channel = 'push'
				  AND (data->>'trip_id')::bigint = $2 GROUP BY event`, s.TenantID, s.Trip)
			if err != nil {
				return fmt.Errorf("trip pushes: %w", err)
			}
			for rows.Next() {
				var ev string
				var n int
				if err := rows.Scan(&ev, &n); err != nil {
					return fmt.Errorf("trip pushes: %w", err)
				}
				got[ev] = n
			}
			if err := rows.Err(); err != nil {
				return fmt.Errorf("trip pushes: %w", err)
			}
			for k, n := range want {
				if n == 0 {
					delete(want, k)
				}
			}
			if !maps.Equal(got, want) {
				fail("trip pushes: got %v, want %v", got, want)
			}
		}

		// Alerts, in time order.
		rows, err = tx.Query(ctx, `SELECT kind, severity, photo_file_id IS NOT NULL FROM alerts
			WHERE tenant_id = $1 ORDER BY at, id`, s.TenantID)
		if err != nil {
			return fmt.Errorf("alerts: %w", err)
		}
		var gotAlerts []scenario.Alert
		for rows.Next() {
			var a scenario.Alert
			if err := rows.Scan(&a.Kind, &a.Severity, &a.Photo); err != nil {
				return fmt.Errorf("alerts: %w", err)
			}
			gotAlerts = append(gotAlerts, a)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("alerts: %w", err)
		}
		if !slices.Equal(gotAlerts, sc.Expect.Alerts) && (len(gotAlerts) != 0 || len(sc.Expect.Alerts) != 0) {
			fail("alerts: got %v, want %v", gotAlerts, sc.Expect.Alerts)
		}

		// SOS (M4.5): staff pushed at once (never parents), the unit's clear recorded, status as expected.
		if want := sc.Expect.SOS; want != nil {
			rows, err := tx.Query(ctx, `SELECT a.status, a.details ? 'cleared_at',
					(SELECT count(*) FROM notifications n WHERE n.tenant_id = a.tenant_id AND n.event = 'sos'
					   AND n.user_id IS NOT NULL AND (n.data->>'alert_id')::bigint = a.id),
					(SELECT count(*) FROM notifications n WHERE n.tenant_id = a.tenant_id AND n.event = 'sos'
					   AND n.guardian_id IS NOT NULL)
				FROM alerts a WHERE a.tenant_id = $1 AND a.kind = 'sos' ORDER BY a.at, a.id`, s.TenantID)
			if err != nil {
				return fmt.Errorf("sos: %w", err)
			}
			n := 0
			for rows.Next() {
				var status string
				var cleared bool
				var staff, parents int
				if err := rows.Scan(&status, &cleared, &staff, &parents); err != nil {
					rows.Close()
					return fmt.Errorf("sos: %w", err)
				}
				n++
				if status != want.Status || cleared != want.Cleared || (staff > 0) != want.StaffPushed || parents != 0 {
					fail("sos %d: status %s, cleared %v, staff pushes %d, parent pushes %d; want %+v", n, status,
						cleared, staff, parents, *want)
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return fmt.Errorf("sos: %w", err)
			}
			if n == 0 {
				fail("sos: no SOS alert")
			}
		}

		// Photos filed for the school.
		var photos int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM files WHERE tenant_id = $1 AND kind = 'boarding_photo'`,
			s.TenantID).Scan(&photos); err != nil {
			return fmt.Errorf("photos: %w", err)
		}
		if photos != sc.Expect.Photos {
			fail("photos: got %d filed, want %d", photos, sc.Expect.Photos)
		}

		// Every record and event the unit sent, stored once: their seqs cover first..last with no gap.
		var nPos, nEv int
		var minSeq, maxSeq *int64
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM positions
			WHERE tenant_id = $1 AND unit_id = $2 AND at BETWEEN $3 AND $4`, s.TenantID, s.Unit.ID, from, to).Scan(&nPos); err != nil {
			return fmt.Errorf("positions: %w", err)
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM unit_events WHERE tenant_id = $1 AND unit_id = $2`,
			s.TenantID, s.Unit.ID).Scan(&nEv); err != nil {
			return fmt.Errorf("events: %w", err)
		}
		if err := tx.QueryRow(ctx, `SELECT min(seq), max(seq) FROM (
				SELECT seq FROM positions WHERE tenant_id = $1 AND unit_id = $2 AND at BETWEEN $3 AND $4
				UNION ALL SELECT seq FROM unit_events WHERE tenant_id = $1 AND unit_id = $2) x`,
			s.TenantID, s.Unit.ID, from, to).Scan(&minSeq, &maxSeq); err != nil {
			return fmt.Errorf("seqs: %w", err)
		}
		// A Rev R unit's records carry no position (M8R.3): none is stored, so its seqs leave gaps; every event counts.
		wantPos := res.Records
		if sc.RevR {
			wantPos = 0
		}
		if nPos != wantPos || nEv != res.Events {
			fail("stored %d positions and %d events, the unit sent %d and %d", nPos, nEv, wantPos, res.Events)
		}
		if !sc.RevR && (minSeq == nil || *minSeq != res.FirstSeq || *maxSeq != res.LastSeq ||
			int64(nPos+nEv) != res.LastSeq-res.FirstSeq+1) {
			fail("seq gaps: stored seqs %v..%v (%d rows), the unit sent %d..%d", deref(minSeq), deref(maxSeq),
				nPos+nEv, res.FirstSeq, res.LastSeq)
		}

		// Nothing of this unit under another school.
		var foreign int
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM unit_events WHERE unit_id = $2 AND tenant_id <> $1)
			+ (SELECT count(*) FROM positions WHERE unit_id = $2 AND tenant_id <> $1 AND at BETWEEN $3 AND $4)
			+ (SELECT count(*) FROM boardings WHERE unit_id = $2 AND tenant_id <> $1)`,
			s.TenantID, s.Unit.ID, from, to).Scan(&foreign); err != nil {
			return fmt.Errorf("isolation: %w", err)
		}
		if foreign != 0 {
			fail("isolation: %d rows of this unit stored under another school", foreign)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("check %s: %w", s.Code, err)
	}
	return fails, nil
}

// Live waits until the bus's vehicle_live row holds the unit's last fix (ingest flushes it every 30 s).
func Live(ctx context.Context, pool *pgxpool.Pool, s seed.School, last time.Time) error {
	for {
		var at *time.Time
		err := platformdb.InPlatformReadOnly(ctx, pool, func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `SELECT at FROM vehicle_live WHERE tenant_id = $1 AND vehicle_id = $2`,
				s.TenantID, s.Vehicle).Scan(&at)
			if err == pgx.ErrNoRows {
				return nil
			}
			return err
		})
		if err != nil {
			return fmt.Errorf("live %s: %w", s.Code, err)
		}
		if at != nil && !at.Before(last) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("live %s: vehicle_live at %v, want the last fix %v: %w", s.Code, at, last, ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
}

// Presence waits until bus_units shows the school's unit online (or offline) as `want` (M8R.12): ingest writes it at
// once on a disconnect and on the first message after one, fixes or not.
func Presence(ctx context.Context, pool *pgxpool.Pool, s seed.School, want bool) error {
	for {
		var on *bool
		err := platformdb.InPlatformReadOnly(ctx, pool, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT (last_status->>'online')::boolean FROM bus_units
				WHERE id = $1 AND tenant_id = $2`, s.Unit.ID, s.TenantID).Scan(&on)
		})
		if err != nil {
			return fmt.Errorf("presence %s: %w", s.Code, err)
		}
		if on != nil && *on == want {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("presence %s: unit online %v, want %v: %w", s.Code, on != nil && *on, want, ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// tripStops checks the school's trip_stops against the route (see Run).
func tripStops(ctx context.Context, tx pgx.Tx, sc *scenario.Scenario, s seed.School, fail func(string, ...any)) error {
	var others int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM trip_stops WHERE tenant_id = $1 AND trip_id <> $2`,
		s.TenantID, s.Trip).Scan(&others); err != nil {
		return fmt.Errorf("trip_stops: %w", err)
	}
	if others != 0 {
		fail("trip_stops: %d rows on trips other than the run's", others)
	}
	type row struct {
		arrived, departed *time.Time
		skipped           bool
	}
	got := map[int64]row{}
	rows, err := tx.Query(ctx, `SELECT stop_id, arrived_at, departed_at, skipped FROM trip_stops
		WHERE tenant_id = $1 AND trip_id = $2`, s.TenantID, s.Trip)
	if err != nil {
		return fmt.Errorf("trip_stops: %w", err)
	}
	for rows.Next() {
		var id int64
		var r row
		if err := rows.Scan(&id, &r.arrived, &r.departed, &r.skipped); err != nil {
			return fmt.Errorf("trip_stops: %w", err)
		}
		got[id] = r
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("trip_stops: %w", err)
	}
	if sc.RevR { // no positions from a Rev R unit: stop arrivals come from the tracker (M8R.2), none until then
		// MarkSkippedStops may write skipped=true rows once a trip completes, never arrived/departed timestamps.
		for _, r := range got {
			if r.arrived != nil || r.departed != nil {
				fail("trip_stops: stop arrival/departure from a Rev R unit with no positions")
				break
			}
		}
		return nil
	}
	// The stops reached while the trip runs: all of them, or from the unit's own start stop on.
	running := sc.UnitStart == nil
	var last *time.Time
	for _, w := range sc.Route.Path {
		if w.Stop == "" {
			continue
		}
		if !running && w.Stop == sc.UnitStart.Stop {
			running = true
		}
		if !running {
			continue
		}
		r, ok := got[s.Stops[w.Stop]]
		switch {
		case !ok || r.arrived == nil:
			fail("trip_stops: no arrival at %s", w.Stop)
			continue
		case r.skipped:
			fail("trip_stops: %s arrived and skipped", w.Stop)
		case r.departed != nil && r.departed.Before(*r.arrived):
			fail("trip_stops: %s departed %v before it arrived %v", w.Stop, r.departed, r.arrived)
		case last != nil && r.arrived.Before(*last):
			fail("trip_stops: %s arrived %v before the stop before it (%v)", w.Stop, r.arrived, last)
		}
		last = r.arrived
	}
	return nil
}

func deref(p *int64) any {
	if p == nil {
		return "none"
	}
	return *p
}

func fmtBoardings(bs []scenario.Boarding) string {
	parts := make([]string, 0, len(bs))
	for _, b := range bs {
		stop := b.Stop
		if stop == "" {
			stop = "off-stop"
		}
		p := fmt.Sprintf("%s %s @%s", b.Student, b.Kind, stop)
		if b.Method != "" {
			p += " by " + b.Method
		}
		if b.Flagged {
			p += " (flagged)"
		}
		parts = append(parts, p)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// tapResults counts the unit's TAP events per result.
func tapResults(ctx context.Context, tx pgx.Tx, s seed.School) (map[string]int, error) {
	return eventResults(ctx, tx, s, "TAP")
}

// eventResults counts the unit's events of one kind per result ("" = none).
func eventResults(ctx context.Context, tx pgx.Tx, s seed.School, kind string) (map[string]int, error) {
	got := map[string]int{}
	rows, err := tx.Query(ctx, `SELECT coalesce(result, ''), count(*) FROM unit_events
		WHERE tenant_id = $1 AND unit_id = $2 AND kind = $3 GROUP BY 1`, s.TenantID, s.Unit.ID, kind)
	if err != nil {
		return nil, fmt.Errorf("%s results: %w", kind, err)
	}
	defer rows.Close()
	for rows.Next() {
		var r string
		var n int
		if err := rows.Scan(&r, &n); err != nil {
			return nil, fmt.Errorf("%s results: %w", kind, err)
		}
		got[r] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s results: %w", kind, err)
	}
	return got, nil
}

func wantTapResults(sc *scenario.Scenario) map[string]int {
	want := map[string]int{} // a 0 means the same as leaving the result out
	for k, n := range sc.Expect.TapResults {
		if n != 0 {
			want[k] = n
		}
	}
	return want
}

// WaitTapResults waits (until ctx ends) for the school's TAP results to match the scenario: work that ingest does
// after the PUBACK — the no_trip re-check after a TRIP_START — lands within a moment. Run reports any mismatch.
func WaitTapResults(ctx context.Context, pool *pgxpool.Pool, sc *scenario.Scenario, s seed.School) {
	want := wantTapResults(sc)
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		var got map[string]int
		err := platformdb.InPlatformReadOnly(ctx, pool, func(tx pgx.Tx) error {
			var err error
			got, err = tapResults(ctx, tx, s)
			return err
		})
		if err == nil && maps.Equal(got, want) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// WaitAlerts waits (until ctx ends) for the school to hold as many alerts as the scenario expects: ingest raises
// not_dropped in its trip follow-up after the trip's end (M4.3b) — within a minute, as the run's TRIP_END carries
// a time minutes back. Run reports any mismatch.
func WaitAlerts(ctx context.Context, pool *pgxpool.Pool, sc *scenario.Scenario, s seed.School) {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		var n int
		err := platformdb.InPlatformReadOnly(ctx, pool, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM alerts WHERE tenant_id = $1`, s.TenantID).Scan(&n)
		})
		if err == nil && n >= len(sc.Expect.Alerts) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// WaitTripEnd waits (until ctx ends) for the trip to be completed and, when Expect.TripEndCommand is set, for its
// TRIP_END command to be queued in unit_commands by ingest's TripFollowUp (M8R.29). Run reports any mismatch.
func WaitTripEnd(ctx context.Context, pool *pgxpool.Pool, sc *scenario.Scenario, s seed.School) {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		var done bool
		err := platformdb.InPlatformReadOnly(ctx, pool, func(tx pgx.Tx) error {
			var status string
			if err := tx.QueryRow(ctx, `SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`,
				s.TenantID, s.Trip).Scan(&status); err != nil {
				return err
			}
			if status != "completed" {
				return nil
			}
			if !sc.Expect.TripEndCommand {
				done = true
				return nil
			}
			var cmds int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM unit_commands
				WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_END' AND cmd->'p'->>'trip' = $2::bigint::text`,
				s.Unit.ID, s.Trip).Scan(&cmds); err != nil {
				return err
			}
			done = cmds >= 1
			return nil
		})
		if err == nil && done {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Trip checks an attach run (M11.2): the demo school already holds other trips, so only the run's trip is looked
// at. Its boardings from this run's unit, in time order, must be the scenario's, and the trip must be completed
// (the unit's TRIP_END).
// Ingest stores boardings as it reads the messages, so the check waits up to ctx's deadline for them.
func Trip(ctx context.Context, pool *pgxpool.Pool, sc *scenario.Scenario, s seed.School) []string {
	names := map[int64]string{}
	for n, id := range s.Students {
		names[id] = n
	}
	stops := map[int64]string{}
	for n, id := range s.Stops {
		stops[id] = n
	}
	var got []scenario.Boarding
	var status string
	for {
		got = got[:0]
		err := platformdb.InPlatformReadOnly(ctx, pool, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, `SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, s.TenantID,
				s.Trip).Scan(&status); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT student_id, kind, stop_id FROM boardings
				WHERE tenant_id = $1 AND trip_id = $2 AND unit_id = $3 AND voided_at IS NULL ORDER BY at, id`,
				s.TenantID, s.Trip, s.Unit.ID)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var student int64
				var stop *int64
				var b scenario.Boarding
				if err := rows.Scan(&student, &b.Kind, &stop); err != nil {
					return err
				}
				b.Student = names[student]
				if stop != nil {
					b.Stop = stops[*stop]
				}
				got = append(got, b)
			}
			return rows.Err()
		})
		if err != nil {
			return []string{fmt.Sprintf("trip %d: %v", s.Trip, err)}
		}
		if status == "completed" && slices.Equal(got, sc.Expect.Boardings) {
			return nil
		}
		select {
		case <-ctx.Done():
			var fails []string
			if status != "completed" {
				fails = append(fails, fmt.Sprintf("trip %d: status %s, want completed", s.Trip, status))
			}
			if !slices.Equal(got, sc.Expect.Boardings) {
				fails = append(fails, fmt.Sprintf("trip %d boardings: got %s, want %s", s.Trip, fmtBoardings(got),
					fmtBoardings(sc.Expect.Boardings)))
			}
			return fails
		case <-time.After(time.Second):
		}
	}
}
