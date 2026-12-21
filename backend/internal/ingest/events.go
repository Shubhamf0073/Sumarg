package ingest

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
)

// MinRideS is the shortest ride the server accepts (docs/05 §3): a tap within this of the student's last boarding
// on the trip is a duplicate, not a change of direction. The config builder (M3.5) publishes the same value as
// config.tap.minRideS.
const MinRideS = locks.MinRideS

// Event is one telemetry event as StoreEvents takes it. Lat/Lon are nil when the unit had no fix.
type Event struct {
	Seq      int64
	At       time.Time
	Kind     string
	Lat, Lon *float64
	D        []byte // the event's d, raw JSON ("{}" when absent)
}

// EventResult is what StoreEvents did. Moved = the unit is no longer in u's school: nothing was stored (like its
// positions). BeforeAllocation = events recorded before the unit joined its current school (refused).
type EventResult struct {
	Stored, Resent   int
	BeforeAllocation int
	Boarded, Alight  int
	Duplicates       int
	UnknownCards     int
	NoTrip           int // taps with no trip on the bus at their time (stored as events only; docs/08 M4.2)
	// Rev R (M8R.4): door "got off" reads waiting for a scan, ones a scan withdrew, on-board children absent from
	// one scan (waiting for the next).
	Pending, Withdrawn, Waiting int
	Alerts                      int // SOS and unknown-card alerts raised
	// Trip boundaries from the unit (M4.2): trips it started or ended (incl. one ended by a new start), and
	// TRIP_START/TRIP_END the server didn't act on.
	TripsStarted, TripsEnded, TripsIgnored int
	Moved                                  bool
	// KeepRaw: a TAP, SOS, DOOR or SCAN (protocol.BoardingKinds) was recorded before the unit's allocation. It is
	// not this school's, but it is never lost (invariant 5): the pipeline keeps the batch raw in unit_rejects
	// (before_allocation) for Previa staff.
	KeepRaw bool
}

// PhotoResult is what StorePhoto did: Stored = a new file; Attached = boardings/alerts it was attached to.
type PhotoResult struct {
	Stored   bool
	Attached int
	Moved    bool // the unit is no longer in u's school: nothing stored
	Held     bool // its TAP isn't the school's yet: held platform-side until it is (never in a school's files)
}

// ReplayRow is a unit_rejects telemetry row to replay, with its unit as bus_units has it now.
type ReplayRow struct {
	ID       int64
	Unit     Unit
	Payload  []byte
	Received time.Time
}

// tapLockKey is LockStudentTaps' key for a student (int4 space; collisions only serialise two students' taps).
func tapLockKey(studentID int64) int32 { return locks.StudentBoardings(studentID) }

// photo stores a tap's JPEG before the PUBACK, so it is not lost once the unit deletes it. Anything that is not a
// JPEG of at most 60 KB is dropped (acknowledged: it can never become valid, and it is not a tap).
func (p *Pipeline) photo(ctx context.Context, m Message) error {
	if !p.photos.Allow(m.Unit.UID) { // a runaway unit must not fill the disk: no PUBACK, the journal keeps them
		p.stats.photosCapped.Add(1)
		p.heard(ctx, m.Unit, m.Received)
		return errRejectCapped
	}
	if len(m.Payload) == 0 || len(m.Payload) > maxPhotoBytes || !bytes.HasPrefix(m.Payload, []byte{0xFF, 0xD8, 0xFF}) {
		p.stats.badPhoto.Add(1)
		p.heard(ctx, m.Unit, m.Received)
		return nil
	}
	st := p.unit(m.Unit.ID)
	st.mu.Lock()
	defer st.mu.Unlock()
	res, err := p.store.StorePhoto(ctx, m.Unit, m.PhotoSeq, m.Payload, m.Received)
	if err != nil {
		return err
	}
	if res.Moved {
		p.stats.unitMoved.Add(1)
	}
	p.heardLocked(ctx, st, m.Unit, m.Received)
	return nil
}

// replayIfDue replays unit_rejects until one full pass succeeds (at start, then each tick after a failure).
func (p *Pipeline) replayIfDue(ctx context.Context) {
	p.mu.Lock()
	done := p.replayed
	p.mu.Unlock()
	if done {
		return
	}
	if err := p.Replay(ctx); err != nil {
		p.log.Error("ingest: replay unit_rejects", slog.Any("error", err))
		return
	}
	p.mu.Lock()
	p.replayed = true
	p.mu.Unlock()
}

// Replay stores the telemetry batches parked in unit_rejects before M3.4 (and 'invalid' ones the current parser
// accepts) through the live path, with the same allocation/install bounds; storage is idempotent, so a batch parked
// twice (a lost PUBACK) or replayed twice stores once. A row still refused stays as it is.
func (p *Pipeline) Replay(ctx context.Context) error {
	var after int64
	for {
		rows, err := p.store.ReplayRejects(ctx, after, replayBatch)
		if err != nil {
			return err
		}
		for _, r := range rows {
			after = r.ID
			err := p.batch(ctx, Message{Unit: r.Unit, Channel: ChanTelemetry, Payload: r.Payload,
				Received: r.Received}, true)
			if errors.Is(err, errStillInvalid) {
				continue
			}
			if err != nil {
				return err
			}
			if err := p.store.MarkReplayed(ctx, r.ID, p.clock.Now()); err != nil {
				return err
			}
			p.stats.replayed.Add(1)
		}
		if len(rows) < replayBatch {
			return nil
		}
	}
}
