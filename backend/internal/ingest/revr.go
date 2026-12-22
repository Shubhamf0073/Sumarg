package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

// Rev R results (unit_events.result, M8R.4).
const (
	resultPending   = "pending"   // DOOR on a child on the bus: "got off" waits for the next cabin scan
	resultWithdrawn = "withdrawn" // that scan still found the card (docs/05 §3 row 6)
	resultScan      = "scan"      // SCAN processed
)

// Boarding methods of Rev R boardings.
const (
	methodDoor = "door"
	methodScan = "scan"
)

// lookback bounds the Rev R lookups (an earlier scan, pending door events): a unit's day.
const lookback = 24 * time.Hour

// verdict is what one cabin scan makes of one student on the trip (docs/05 §3, Rev R table).
type verdict int

const (
	vNone      verdict = iota
	vBoardScan         // row 2: found, not on the bus → boarded at this stop, found by scan
	vDropDoor          // row 3: door "got off" and card absent → got off at the door's time
	vWithdraw          // row 6: door "got off" but card still found → still on board, door event withdrawn
	vWait              // row 4: absent once → nothing yet
	vDropScan          // row 5: absent twice in a row → got off at the stop after the last sighting, flagged
)

// rider is one student's state at a scan.
type rider struct {
	OnBoard  bool // latest boarding on the trip (not voided) is a board
	GotOff   bool // latest boarding on the trip (not voided) is an alight
	Pending  bool // a door "got off" waits for this scan
	Found    bool // one of the student's cards is on this scan
	Known    bool // the scan's full card set is known (else only Found counts: an absence can't be told)
	Empty    bool // an empty-bus scan (ignition off): settles door events only (human decision 2026-12-22)
	OnPrev   bool // a card of the student was on the trip's previous scan (whose set is known)
	SeenLast bool // on the trip's previous scan, or boarded since it, or there is no previous scan
}

// decide is the docs/05 §3 Rev R table (rows 1–6; row 1 happens at the door event). Pure: host-tested.
func decide(r rider) verdict {
	switch {
	case r.Pending && r.Found:
		return vWithdraw
	case r.Pending && r.Known:
		return vDropDoor
	case r.Pending:
		return vNone // the absence can't be told: wait for a scan whose set is known
	case r.Empty:
		return vNone // empty-bus finds are M8R.13's left-on-bus alert
	case r.Found && !r.OnBoard && !r.OnPrev && (r.Known || !r.GotOff):
		// set not known: a card left on the bus after a got-off may flicker back into "in"; wait for a known scan
		// (human decision 2026-12-22, M8R.4a)
		return vBoardScan // "not on the last scan": a card left on the bus after a got-off boards no one again
	case r.Found || !r.OnBoard || !r.Known:
		return vNone
	case r.SeenLast:
		return vWait
	default:
		return vDropScan
	}
}

// doorIn is DOOR's d as decoded here.
type doorIn struct {
	UID  string   `json:"uid"`
	Trip *float64 `json:"trip"`
}

// door decides a DOOR (docs/05 §3): the server, not the unit's r. A child not on the bus boards at once (row 1,
// parent told now); a child on the bus waits as 'pending' for the next cabin scan (rows 3 and 6). Unknown card and
// no trip as a TAP.
func door(ctx context.Context, q *platformq.Queries, ev storedEvent, res *EventResult) error {
	var d doorIn
	if err := json.Unmarshal(ev.D, &d); err != nil {
		return fmt.Errorf("door d: %w", err) // schema-validated; can't happen
	}
	t, err := tripAt(ctx, q, ev, tripHint(d.Trip))
	if err != nil {
		return err
	}
	var tripID *int64
	if t != nil {
		tripID = &t.ID
	}
	student, err := q.CardAtTap(ctx, ev.tenant, d.UID, ev.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return unknownCard(ctx, q, ev, d.UID, tripID, res)
	}
	if err != nil {
		return err
	}
	if t == nil {
		res.NoTrip++
		return q.SetEventOutcome(ctx, resultNoTrip, nil, ev.tenant, ev.id)
	}
	if err := q.LockStudentTaps(ctx, tapLockKey(student)); err != nil {
		return err
	}
	last, err := q.LastBoardingBefore(ctx, ev.tenant, t.ID, student, ev.At)
	onBoard := false
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	case ev.At.Sub(last.At) < MinRideS*time.Second:
		res.Duplicates++ // a second door read right after a board or a got-off
		return q.SetEventOutcome(ctx, resultDuplicate, tripID, ev.tenant, ev.id)
	default:
		onBoard = last.Kind == "board"
	}
	if onBoard {
		res.Pending++
		return q.SetEventOutcome(ctx, resultPending, tripID, ev.tenant, ev.id)
	}
	made, err := unitBoarding(ctx, q, ev.tenant, t.ID, student, "board", methodDoor, ev.At, ev.unit, ev.key, false)
	if err != nil {
		return err
	}
	res.Boarded += made
	return q.SetEventOutcome(ctx, resultBoard, tripID, ev.tenant, ev.id)
}

// tripHint is the unit's trip id when it is a valid one.
func tripHint(f *float64) *int64 {
	if f == nil || *f < 1 || *f > 1<<31-1 {
		return nil
	}
	h := int64(*f)
	return &h
}

// unitBoarding records a Rev R boarding and, in the same transaction, its parent notices (invariant 5). It returns
// 1 when it made the boarding, 0 when the source_key already had one (can't happen: the event was new).
func unitBoarding(ctx context.Context, q *platformq.Queries, tenant, trip, student int64, kind, method string,
	at time.Time, unit int64, key string, flagged bool) (int, error) {
	bid, err := q.InsertUnitBoarding(ctx, platformq.InsertUnitBoardingParams{TenantID: tenant, TripID: trip,
		StudentID: student, Kind: kind, Method: method, At: at, UnitID: unit, SourceKey: key, Flagged: flagged})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if _, err := q.QueueBoardingNotices(ctx, tenant, bid); err != nil {
		return 0, err
	}
	if _, err = q.QueueFromSchoolStarted(ctx, tenant, bid); err != nil {
		return 0, err
	}
	return 1, nil
}

// scanIn is SCAN's d as decoded here.
type scanIn struct {
	ID   float64  `json:"id"`
	Why  string   `json:"why"`
	Pv   *float64 `json:"pv"`
	In   []string `json:"in"`
	Out  []string `json:"out"`
	Trip *float64 `json:"trip"`
}

// scanCards rebuilds the scan's full card set: in (pv absent), or pv's set − out + in. known = false when pv's set
// isn't on record (then cards = in, the cards surely found).
func scanCards(d scanIn, prev []string, prevKnown bool) (cards []string, known bool) {
	if d.Pv == nil {
		return uniq(d.In), true
	}
	if !prevKnown {
		return uniq(d.In), false
	}
	cards = make([]string, 0, len(prev)+len(d.In))
	for _, c := range prev {
		if !slices.Contains(d.Out, c) {
			cards = append(cards, c)
		}
	}
	return uniq(append(cards, d.In...)), true
}

func uniq(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	out = slices.Compact(out)
	if out == nil {
		out = []string{} // known and empty ≠ not known (null)
	}
	return out
}

// scan settles a cabin scan (docs/05 §3): every pending door "got off" of the bus first (rows 3, 6; an empty-bus
// scan too), then, on the trip running at the scan (empty-bus scans aside), the found and the on-board (rows 2,
// 4, 5). Students are locked in key order (the manual-mark lock) before their boardings are read.
func scan(ctx context.Context, q *platformq.Queries, ev storedEvent, res *EventResult) error {
	var d scanIn
	if err := json.Unmarshal(ev.D, &d); err != nil {
		return fmt.Errorf("scan d: %w", err) // schema-validated; can't happen
	}
	since := ev.At.Add(-lookback)
	var prevCards []string
	prevKnown := false
	if d.Pv != nil {
		r, err := q.ScanCardsOf(ctx, platformq.ScanCardsOfParams{TenantID: ev.tenant, VehicleID: ev.bus,
			UnitID: ev.unit, ScanID: strconv.FormatInt(int64(*d.Pv), 10), At: ev.At, Since: since})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return err
		default:
			prevCards, prevKnown = r.ScanCards, r.Known
		}
	}
	cards, known := scanCards(d, prevCards, prevKnown)
	empty := d.Why == protocol.ScanEmpty

	var trip *platformq.TripAtTapRow
	if !empty {
		t, err := tripAt(ctx, q, ev, tripHint(d.Trip))
		if err != nil {
			return err
		}
		trip = t
	}
	var tripID *int64
	if trip != nil {
		tripID = &trip.ID
	}
	var stored []string
	if known {
		stored = cards
	}
	if err := q.SetScanResult(ctx, tripID, stored, ev.tenant, ev.id); err != nil {
		return err
	}

	// Who is on this scan, and what the trip's previous scan held (same card → student mapping, at this scan).
	var prev *platformq.PrevTripScanRow
	if trip != nil {
		p, err := q.PrevTripScan(ctx, ev.tenant, trip.ID, ev.At, ev.id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return err
		default:
			prev = &p
		}
	}
	lookup := slices.Clone(cards)
	if prev != nil {
		lookup = append(lookup, prev.ScanCards...)
	}
	owners, err := q.CardsStudentsAt(ctx, ev.tenant, uniq(lookup), ev.At)
	if err != nil {
		return err
	}
	found, onPrev := map[int64]bool{}, map[int64]bool{}
	for _, o := range owners {
		if slices.Contains(cards, o.Uid) {
			found[o.StudentID] = true
		}
		if prev != nil && slices.Contains(prev.ScanCards, o.Uid) {
			onPrev[o.StudentID] = true
		}
	}

	pending, err := q.PendingDoors(ctx, ev.tenant, ev.bus, ev.At, since)
	if err != nil {
		return err
	}
	var riders []platformq.TripRidersRow
	if trip != nil {
		if riders, err = q.TripRiders(ctx, ev.tenant, trip.ID, ev.At); err != nil {
			return err
		}
	}
	students := make([]int64, 0, len(found)+len(pending)+len(riders))
	for s := range found {
		students = append(students, s)
	}
	for _, p := range pending {
		students = append(students, p.StudentID)
	}
	for _, r := range riders {
		students = append(students, r.StudentID)
	}
	keys := make([]int32, 0, len(students))
	for _, s := range students {
		keys = append(keys, tapLockKey(s))
	}
	slices.Sort(keys)
	for _, k := range slices.Compact(keys) {
		if err := q.LockStudentTaps(ctx, k); err != nil {
			return err
		}
	}

	// Rows 3 and 6: each pending door "got off", on its own trip. Of one child's reads, the last one counts.
	settled := map[int64]bool{}
	for i, p := range pending {
		last := true
		for _, later := range pending[i+1:] {
			if later.StudentID == p.StudentID && *later.TripID == *p.TripID {
				last = false
			}
		}
		if !last {
			if _, err := q.SettleDoor(ctx, resultDuplicate, ev.tenant, p.ID); err != nil {
				return err
			}
			continue
		}
		settled[p.StudentID] = true
		if err := settleDoor(ctx, q, ev, p, rider{Pending: true, Found: found[p.StudentID], Known: known},
			res); err != nil {
			return err
		}
	}
	if trip == nil {
		return nil
	}

	// Rows 2, 4, 5 on the scan's trip, read again now that the students are locked.
	if riders, err = q.TripRiders(ctx, ev.tenant, trip.ID, ev.At); err != nil {
		return err
	}
	state := map[int64]platformq.TripRidersRow{}
	for _, r := range riders {
		state[r.StudentID] = r
	}
	todo := slices.Clone(students)
	slices.Sort(todo)
	todo = slices.Compact(todo)
	stopAt := ev.At // the stop this scan follows: the bus's last stop since the previous scan / the trip's start
	after := since
	if prev != nil {
		after = prev.At
	} else if trip.StartedAt != nil {
		after = *trip.StartedAt
	}
	switch t, err := q.LastStopBefore(ctx, ev.tenant, ev.bus, after, ev.At); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	default:
		stopAt = t
	}
	for _, s := range todo {
		if settled[s] {
			continue
		}
		st, has := state[s]
		r := rider{OnBoard: has && st.Kind == "board", GotOff: has && st.Kind == "alight", Found: found[s], Known: known, OnPrev: onPrev[s],
			SeenLast: prev == nil || onPrev[s] || (has && st.Kind == "board" && st.At.After(prev.At))}
		if !prevKnownFor(prev) {
			r.SeenLast = true // the previous scan's set isn't known: this absence counts as the first
		}
		key := ev.key + ":" + strconv.FormatInt(s, 10)
		switch decide(r) {
		case vBoardScan:
			made, err := unitBoarding(ctx, q, ev.tenant, trip.ID, s, "board", methodScan, stopAt, ev.unit, key, false)
			if err != nil {
				return err
			}
			res.Boarded += made
		case vDropScan:
			at, err := stopAfterSighting(ctx, q, ev, trip.ID, s, st.At)
			if err != nil {
				return err
			}
			made, err := unitBoarding(ctx, q, ev.tenant, trip.ID, s, "alight", methodScan, at, ev.unit, key, true)
			if err != nil {
				return err
			}
			res.Alight += made
		case vWait:
			res.Waiting++
		}
	}
	return nil
}

func prevKnownFor(p *platformq.PrevTripScanRow) bool { return p == nil || p.Known }

// settleDoor decides one pending door "got off" (rows 3 and 6). Gone → got off at the door's time on the door's
// trip (if the child is still on that trip's bus); still found → withdrawn; set not known → still pending.
func settleDoor(ctx context.Context, q *platformq.Queries, ev storedEvent, p platformq.PendingDoorsRow, r rider,
	res *EventResult) error {
	switch decide(r) {
	case vWithdraw:
		res.Withdrawn++
		_, err := q.SettleDoor(ctx, resultWithdrawn, ev.tenant, p.ID)
		return err
	case vDropDoor:
		last, err := q.LastBoardingBefore(ctx, ev.tenant, *p.TripID, p.StudentID, ev.At)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && last.Kind != "board") {
			_, err = q.SettleDoor(ctx, resultDuplicate, ev.tenant, p.ID) // off already (a manual mark)
			return err
		}
		if err != nil {
			return err
		}
		made, err := unitBoarding(ctx, q, ev.tenant, *p.TripID, p.StudentID, "alight", methodDoor, p.At, p.UnitID,
			p.SourceKey, false)
		if err != nil {
			return err
		}
		res.Alight += made
		_, err = q.SettleDoor(ctx, resultAlight, ev.tenant, p.ID)
		return err
	}
	return nil
}

// stopAfterSighting is when the child got off by row 5: the bus's first stop after the child was last seen (the
// latest scan that found them, or their board), else the scan's time.
func stopAfterSighting(ctx context.Context, q *platformq.Queries, ev storedEvent, trip, student int64,
	boardAt time.Time) (time.Time, error) {
	seen, err := q.LastSeenOnTrip(ctx, ev.tenant, trip, student)
	if err != nil {
		return time.Time{}, err
	}
	if boardAt.After(seen) {
		seen = boardAt
	}
	at, err := q.FirstStopAfter(ctx, ev.tenant, ev.bus, seen, ev.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return ev.At, nil
	}
	return at, err
}
