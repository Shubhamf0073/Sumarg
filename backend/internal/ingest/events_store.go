package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/filestore"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

// Event results (unit_events.result).
const (
	resultBoard     = "board"
	resultAlight    = "alight"
	resultDuplicate = "duplicate"
	resultUnknown   = "unknown_card"
	resultNoTrip    = "no_trip"
	resultAlert     = "alert"
)

func sourceKey(uid string, seq int64) string { return uid + ":" + strconv.FormatInt(seq, 10) }

// StoreEvents is PipelineStore.StoreEvents: one transaction for the batch's events and everything they cause.
func (s DBPipeline) StoreEvents(ctx context.Context, u Unit, evs []Event, received time.Time) (EventResult, error) {
	var res EventResult
	var checkAutoEnd bool
	var autoEndBus int64
	err := s.DB(ctx, func(tx pgx.Tx) error {
		res = EventResult{}
		checkAutoEnd = false
		autoEndBus = 0
		q := platformq.New(tx)
		pl, err := q.UnitPlacement(ctx, u.ID, u.TenantID)
		if errors.Is(err, pgx.ErrNoRows) {
			res.Moved = true
			return nil
		}
		if err != nil {
			return err
		}
		if err := prepareAutoStartsForBatch(ctx, q, u, pl, evs, &res); err != nil {
			return err
		}
		var nb notOnBusBatch
		for _, e := range evs {
			if pl.AllocatedAt == nil || e.At.Before(*pl.AllocatedAt) {
				res.BeforeAllocation++ // a previous school's journal, or a clock fault (docs/05 §13)
				if slices.Contains(protocol.BoardingKinds, e.Kind) {
					res.KeepRaw = true // never this school's, never lost: the pipeline keeps the batch raw
				}
				continue
			}
			var bus *int64
			if pl.VehicleID != nil && pl.InstalledAt != nil && !e.At.Before(*pl.InstalledAt) {
				bus = pl.VehicleID
			}
			key := sourceKey(u.UID, e.Seq)
			id, err := q.InsertUnitEvent(ctx, platformq.InsertUnitEventParams{TenantID: u.TenantID, UnitID: u.ID,
				VehicleID: bus, Seq: e.Seq, Kind: e.Kind, At: e.At, Lat: e.Lat, Lon: e.Lon, D: e.D,
				SourceKey: key, ReceivedAt: received})
			if errors.Is(err, pgx.ErrNoRows) {
				res.Resent++ // stored (and acted on) when it first came
				continue
			}
			if err != nil {
				return err
			}
			res.Stored++
			if bus != nil {
				ev := storedEvent{Event: e, id: id, key: key, tenant: u.TenantID, unit: u.ID, bus: *bus,
					received: received}
				switch e.Kind {
				case protocol.KindTap:
					err = tap(ctx, q, ev, &res, &nb)
				case protocol.KindDoor:
					err = door(ctx, q, ev, &res, &nb)
				case protocol.KindScan:
					var emptyKnown bool
					emptyKnown, err = scan(ctx, q, ev, &res, &nb)
					if emptyKnown {
						checkAutoEnd = true
						autoEndBus = *bus
					}
				case protocol.KindSOS:
					if s.NoSOS {
						err = q.SetEventOutcome(ctx, resultIgnored, nil, ev.tenant, ev.id)
					} else {
						err = sos(ctx, q, ev, &res)
					}
				case protocol.KindSOSClear:
					err = sosClear(ctx, q, ev)
				case protocol.KindTripStart, protocol.KindTripEnd:
					err = tripEvent(ctx, q, ev, &res)
				case protocol.KindTamper, protocol.KindPowerCut, protocol.KindPowerRestore:
					err = unitAlarm(ctx, q, ev, &res)
				}
				if err != nil {
					return err
				}
			} // else not on this bus yet: kept, but no boarding or alert
			if e.Kind == protocol.KindTap { // the TAP is now the school's: so is a photo that came before it
				if err := s.promoteHeldPhoto(ctx, q, u, e.Seq, received); err != nil {
					return err
				}
			}
		}
		if !nb.empty() {
			raised, err := nb.flush(ctx, q, u.TenantID)
			if err != nil {
				return err
			}
			res.Alerts += raised
		}
		return nil
	})
	if err != nil {
		return EventResult{}, fmt.Errorf("store events: %w", err)
	}
	if checkAutoEnd && autoEndBus != 0 {
		tryAutoEndBus(ctx, s.DB, u.TenantID, autoEndBus, received, &res)
	}
	return res, nil
}

type storedEvent struct {
	Event
	id, tenant, unit, bus int64
	key                   string
	received              time.Time
}

// promoteHeldPhoto moves the tap's held photo (unit_rejects, pending_tap) into the school's files, if there is one.
func (s DBPipeline) promoteHeldPhoto(ctx context.Context, q *platformq.Queries, u Unit, seq int64,
	now time.Time) error {
	h, err := q.TakeHeldPhoto(ctx, now, u.ID, seq, u.TenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.FilesDir == "" {
		return errors.New("held photo: no files directory")
	}
	_, _, err = s.fileTapPhoto(ctx, q, u, seq, h.Payload, h.ReceivedAt)
	return err
}

// tapIn is TAP's d as decoded here (trip as float64, like every schema integer).
type tapIn struct {
	UID  string   `json:"uid"`
	Trip *float64 `json:"trip"`
}

// trip is the bus's trip for the event (hint = the unit's trip id), or nil.
func tripAt(ctx context.Context, q *platformq.Queries, ev storedEvent, hint *int64) (*platformq.TripAtTapRow,
	error) {
	day := serviceDate(ev.At)
	t, err := q.TripAtTap(ctx, platformq.TripAtTapParams{TenantID: ev.tenant, VehicleID: ev.bus,
		DayBefore: pgtype.Date{Time: day.AddDate(0, 0, -1), Valid: true}, Day: pgtype.Date{Time: day, Valid: true},
		Hint: hint, At: ev.At})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// tap decides what a new TAP is (docs/05 §3): the server, not the unit's r. Card of no student → unknown_card
// alert; no trip on the bus → event only; else board / alight / duplicate from the student's last boarding on the
// trip, MinRideS apart. A card of a student not on this route still boards (never block a child).
func tap(ctx context.Context, q *platformq.Queries, ev storedEvent, res *EventResult, nb *notOnBusBatch) error {
	var d tapIn
	if err := json.Unmarshal(ev.D, &d); err != nil {
		return fmt.Errorf("tap d: %w", err) // schema-validated; can't happen
	}
	var hint *int64
	if d.Trip != nil && *d.Trip >= 1 && *d.Trip <= 1<<31-1 {
		h := int64(*d.Trip)
		hint = &h
	}
	t, err := tripAt(ctx, q, ev, hint)
	if err != nil {
		return err
	}
	var trip *tapTrip
	if t != nil {
		trip = &tapTrip{ID: t.ID, RouteID: t.RouteID}
	}
	return tapOnTrip(ctx, q, ev, d.UID, trip, res, nb)
}

// tapTrip is the trip a tap is decided on.
type tapTrip struct{ ID, RouteID int64 }

// tapOnTrip decides a TAP on trip (nil = none at its time): the rest of tap, shared with the no_trip re-check,
// which passes the trip that took the tap since (M4.2).
func tapOnTrip(ctx context.Context, q *platformq.Queries, ev storedEvent, uid string, trip *tapTrip,
	res *EventResult, nb *notOnBusBatch) error {
	var tripID *int64
	if trip != nil {
		tripID = &trip.ID
	}
	student, err := q.CardAtTap(ctx, ev.tenant, uid, ev.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return unknownCard(ctx, q, ev, uid, tripID, res)
	}
	if err != nil {
		return err
	}
	nb.addClear(ev.bus, tripID, ev.At, student)
	if trip == nil {
		res.NoTrip++
		return q.SetEventOutcome(ctx, resultNoTrip, nil, ev.tenant, ev.id)
	}

	if err := q.LockStudentTaps(ctx, tapLockKey(student)); err != nil {
		return err
	}
	kind := resultBoard
	last, err := q.LastBoardingBefore(ctx, ev.tenant, trip.ID, student, ev.At)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	case ev.At.Sub(last.At) < MinRideS*time.Second:
		kind = resultDuplicate // a second tap right after a board or an alight
	case last.Kind == "board":
		kind = resultAlight
	}
	if kind == resultDuplicate {
		res.Duplicates++
		return q.SetEventOutcome(ctx, resultDuplicate, tripID, ev.tenant, ev.id)
	}

	var stop *int64
	if ev.Lat != nil && ev.Lon != nil {
		id, err := q.NearestStop(ctx, *ev.Lat, *ev.Lon, ev.tenant, trip.RouteID)
		switch {
		case errors.Is(err, pgx.ErrNoRows): // off-stop
		case err != nil:
			return err
		default:
			stop = &id
		}
	}
	bk := "board"
	if kind == resultAlight {
		bk = "alight"
	}
	bid, err := q.InsertTapBoarding(ctx, platformq.InsertTapBoardingParams{TenantID: ev.tenant, TripID: trip.ID,
		StudentID: student, Kind: bk, At: ev.At, StopID: stop, Lat: ev.Lat, Lon: ev.Lon, SourceKey: ev.key,
		UnitID: ev.unit})
	switch {
	case errors.Is(err, pgx.ErrNoRows): // already a boarding for this tap (can't happen: the event was new)
	case err != nil:
		return err
	default:
		if _, err := q.QueueBoardingNotices(ctx, ev.tenant, bid); err != nil {
			return err
		}
		if _, err := q.QueueFromSchoolStarted(ctx, ev.tenant, bid); err != nil {
			return err
		}
	}
	if kind == resultBoard {
		res.Boarded++
	} else {
		res.Alight++
	}
	return q.SetEventOutcome(ctx, kind, tripID, ev.tenant, ev.id)
}

// unknownCard raises the unknown_card alert (normal) for a TAP or DOOR card of no student (docs/05 §3).
func unknownCard(ctx context.Context, q *platformq.Queries, ev storedEvent, uid string, tripID *int64,
	res *EventResult) error {
	details, err := json.Marshal(map[string]string{"card_uid": uid})
	if err != nil {
		return err
	}
	if _, err := q.InsertUnitAlert(ctx, platformq.InsertUnitAlertParams{TenantID: ev.tenant,
		Kind: "unknown_card", Severity: "normal", VehicleID: ev.bus, TripID: tripID, At: ev.At, Lat: ev.Lat,
		Lon: ev.Lon, Details: details, SourceKey: ev.key}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	res.UnknownCards++
	res.Alerts++
	return q.SetEventOutcome(ctx, resultUnknown, tripID, ev.tenant, ev.id)
}

// sos raises the critical SOS alert (docs/05 §7) and, in the same transaction, its first round of urgent staff
// pushes; the worker repeats them every minute until a human acknowledges (M4.5). A resent SOS raises nothing new.
func sos(ctx context.Context, q *platformq.Queries, ev storedEvent, res *EventResult) error {
	trip, err := tripAt(ctx, q, ev, nil)
	if err != nil {
		return err
	}
	var tripID *int64
	if trip != nil {
		tripID = &trip.ID
	}
	var d protocol.SOSDetail
	_ = json.Unmarshal(ev.D, &d) // optional and free text: an SOS is never refused over it
	details, err := json.Marshal(map[string]string{"src": d.Src})
	if err != nil {
		return err
	}
	id, err := q.InsertUnitAlert(ctx, platformq.InsertUnitAlertParams{TenantID: ev.tenant, Kind: "sos",
		Severity: "critical", VehicleID: ev.bus, TripID: tripID, At: ev.At, Lat: ev.Lat, Lon: ev.Lon,
		Details: details, SourceKey: ev.key})
	switch {
	case errors.Is(err, pgx.ErrNoRows): // can't happen: the event was new
	case err != nil:
		return err
	default:
		if _, err := q.QueueSOSPush(ctx, ev.received, ev.tenant, id); err != nil {
			return err
		}
	}
	res.Alerts++
	return q.SetEventOutcome(ctx, resultAlert, tripID, ev.tenant, ev.id)
}

// sosClear records SOS_CLEAR (key switch, or the unit acting on the command) on the bus's unit SOS alerts of the last
// day: cleared_at/cleared_by in their details. They stay open and keep ringing until a human acknowledges (human
// decision 2026-12-16).
func sosClear(ctx context.Context, q *platformq.Queries, ev storedEvent) error {
	var d protocol.SOSClearDetail
	_ = json.Unmarshal(ev.D, &d) // optional
	by := d.By
	if by == "" {
		by = "unit"
	}
	patch, err := json.Marshal(map[string]any{"cleared_at": ev.At, "cleared_by": by})
	if err != nil {
		return err
	}
	_, err = q.SOSCleared(ctx, platformq.SOSClearedParams{Patch: patch, TenantID: ev.tenant, VehicleID: ev.bus,
		Since: ev.At.Add(-24 * time.Hour), ClearedAt: ev.At})
	return err
}

// photoKey is the photo's storage key: fixed per tap, so a resend rewrites the same file (no orphans).
func photoKey(tenant int64, uid string, seq uint64, received time.Time) string {
	return fmt.Sprintf("%d/boarding_photo/%s/%s-%d.jpg", tenant, serviceDate(received).Format(time.DateOnly), uid,
		seq)
}

// StorePhoto is PipelineStore.StorePhoto. A photo joins the school's files only once its TAP is stored for that
// school — so it was taken after the unit's allocation (docs/05 §13): a returned unit's journal must not put a previous
// school's child photo into the new school's files. A photo that comes before its TAP is held platform-side
// (unit_rejects, pending_tap) and moved over when the TAP is stored (StoreEvents).
func (s DBPipeline) StorePhoto(ctx context.Context, u Unit, seq uint64, jpeg []byte,
	received time.Time) (PhotoResult, error) {
	if s.FilesDir == "" {
		return PhotoResult{}, errors.New("store photo: no files directory")
	}
	if seq > 1<<62 {
		return PhotoResult{}, nil // no tap has such a seq (protocol ids fit int64); nothing to attach it to
	}
	key := sourceKey(u.UID, int64(seq))
	var res PhotoResult
	err := s.DB(ctx, func(tx pgx.Tx) error {
		res = PhotoResult{}
		q := platformq.New(tx)
		if _, err := q.UnitPlacement(ctx, u.ID, u.TenantID); errors.Is(err, pgx.ErrNoRows) {
			res.Moved = true // the unit left u's school: its photo is nobody's here
			return nil
		} else if err != nil {
			return err
		}
		ok, err := q.TapIsSchools(ctx, u.TenantID, key)
		if err != nil {
			return err
		}
		if !ok {
			res.Held = true
			return q.HoldPhoto(ctx, u.ID, jpeg, received, int64(seq))
		}
		res.Stored, res.Attached, err = s.fileTapPhoto(ctx, q, u, int64(seq), jpeg, received)
		return err
	})
	if err != nil {
		return PhotoResult{}, fmt.Errorf("store photo: %w", err)
	}
	return res, nil
}

// fileTapPhoto puts a tap's photo into the school's files (row first, file written before commit, so a failed write
// leaves no row) and attaches it to the tap's boarding or alert. Its TAP must be the school's (caller checks).
// Already stored (a resend) → nothing.
func (s DBPipeline) fileTapPhoto(ctx context.Context, q *platformq.Queries, u Unit, seq int64, jpeg []byte,
	received time.Time) (stored bool, attached int, err error) {
	key := sourceKey(u.UID, seq)
	if _, err := q.UnitPhotoKey(ctx, u.TenantID, key); err == nil {
		return false, 0, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return false, 0, err
	}
	sk := photoKey(u.TenantID, u.UID, uint64(seq), received)
	sum := sha256.Sum256(jpeg)
	id, err := q.InsertUnitPhoto(ctx, platformq.InsertUnitPhotoParams{StorageKey: sk, Bytes: int32(len(jpeg)),
		Sha256: sum[:], ReceivedAt: received, SourceKey: key, UnitID: u.ID, TenantID: u.TenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, 0, nil // the unit left the school since (UnitPlacement in the same tx says otherwise)
	}
	if err != nil {
		return false, 0, err
	}
	if err := filestore.WriteDurably(filepath.Join(s.FilesDir, filepath.FromSlash(sk)), jpeg); err != nil {
		return false, 0, err
	}
	n, err := q.AttachUnitPhoto(ctx, id, u.TenantID, key)
	if err != nil {
		return false, 0, err
	}
	return true, int(n), nil
}

func (s DBPipeline) ReplayRejects(ctx context.Context, after int64, limit int) ([]ReplayRow, error) {
	var out []ReplayRow
	err := s.DB(ctx, func(tx pgx.Tx) error {
		rows, err := platformq.New(tx).ListReplayRejects(ctx, after, int32(limit))
		if err != nil {
			return err
		}
		out = make([]ReplayRow, 0, len(rows))
		for _, r := range rows {
			if r.TenantID == nil {
				continue // the query only lists units in a school
			}
			out = append(out, ReplayRow{ID: r.ID, Payload: r.Payload, Received: r.ReceivedAt,
				Unit: Unit{ID: r.UnitID, UID: r.Uid, TenantID: *r.TenantID, VehicleID: r.VehicleID, Status: r.Status}})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list unit rejects to replay: %w", err)
	}
	return out, nil
}

func (s DBPipeline) MarkReplayed(ctx context.Context, id int64, at time.Time) error {
	if err := s.DB(ctx, func(tx pgx.Tx) error { return platformq.New(tx).MarkRejectReplayed(ctx, at, id) }); err != nil {
		return fmt.Errorf("mark unit reject replayed: %w", err)
	}
	return nil
}
