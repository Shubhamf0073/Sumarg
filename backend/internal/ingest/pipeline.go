package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/live"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/ratelimit"
)

const (
	flushEvery     = 30 * time.Second // vehicle_live and bus_units.last_seen_at (docs/03: at most every 30 s)
	flushOnStop    = 5 * time.Second
	ensureEvery    = time.Hour        // ensure_position_partitions(7): today … +7 days always exist
	ensureRetry    = time.Minute      // after a failed ensure, or a recent fix that found no partition
	mustStoreFor   = 48 * time.Hour   // a fix this recent with no partition is our fault: no PUBACK, the unit resends
	tripCacheFor   = 30 * time.Second // a trip started in the app shows on positions within this
	maxFutureSkew  = 5 * time.Minute  // a fix this far ahead of the server is a clock fault, not a position
	maxStatusBytes = 8 << 10          // status is ~400 bytes; bus_units.last_status is not a dumping ground
	rejectsPerHour = 60               // per unit; beyond it the PUBACK is withheld, so the unit's journal keeps them
	maxPhotoBytes  = 60 << 10         // docs/13 §2: a tap photo is a JPEG of at most 60 KB
	replayBatch    = 100              // unit_rejects rows per replay round
	photosPerHour  = 240              // per unit: one per tap (~120 a day per bus, ≤ ~60 in the busiest hour)
)

// Reject reasons (unit_rejects.reason).
const (
	rejectInvalid     = "invalid"
	rejectDIDMismatch = "did_mismatch"
	rejectTooBig      = "too_big"
	// A batch with a TAP/SOS/DOOR/SCAN (protocol.BoardingKinds) recorded before the unit joined its current school (StoreEvents: KeepRaw).
	rejectBeforeAllocation = "before_allocation"
	// 'pending_events' (M3.3): a valid batch holding a school event, parked whole before ingest stored events. No
	// longer written; Replay stores those rows (and 'invalid' telemetry a fixed parser now accepts).
)

// errStillInvalid: a replayed unit_rejects row is still refused; it stays as it is.
var errStillInvalid = errors.New("ingest: replayed message still refused")

// errRejectCapped withholds the PUBACK for a unit that is sending refused messages faster than rejectsPerHour: they
// stay in its journal instead of filling unit_rejects.
var errRejectCapped = errors.New("ingest: refused messages over the per-unit cap")

// Reject is a unit message the pipeline refused, kept raw in unit_rejects.
type Reject struct {
	Unit     Unit
	Channel  string
	Reason   string
	Location string // JSON pointer; "" = none
	Payload  []byte
	Received time.Time
}

// Fix is one position record with a location, as stored in positions.
type Fix struct {
	Seq     int64     `json:"s"`
	At      time.Time `json:"at"`
	Lat     float64   `json:"la"`
	Lon     float64   `json:"lo"`
	Speed   *float64  `json:"sp,omitempty"`
	Heading *int      `json:"hd,omitempty"`
	Sats    *int      `json:"sa,omitempty"`
	HDOP    *float64  `json:"hp,omitempty"`
	Ign     *bool     `json:"ig,omitempty"`
}

// ErrNoPartition: a recent fix has no positions partition for its day. The server is behind (partitions not
// ensured), not the unit, so the batch is not acknowledged and stays in the unit's journal until they exist.
var ErrNoPartition = errors.New("ingest: no positions partition for a recent fix")

// FixResult is what StoreFixes did. Moved = the unit left u's school or bus since it connected: its fixes went to
// its current bus (or nowhere, if it left the school) and no notice was sent.
// BeforeAllocation = fixes recorded before the unit joined its current school (a replayed journal), refused.
type FixResult struct {
	NoPartition      int
	BeforeAllocation int
	Moved            bool
	Notified         bool // the notice was sent (so the live map takes it)
}

// UnitSeen is when ingest last heard from a unit (bus_units.last_seen_at).
type UnitSeen struct {
	TenantID int64     `json:"tenant_id"`
	UnitID   int64     `json:"unit_id"`
	At       time.Time `json:"at"`
}

// PipelineStore is the pipeline's database: DBPipeline on the platform pool, fakes in tests. Every method takes the
// tenant from u / the rows (bus_units at CONNECT), never from a topic. A non-nil notice is sent as NOTIFY sf_live in
// the same transaction as the write.
type PipelineStore interface {
	// StoreFixes inserts the fixes (a resent one is a no-op) under the unit's school and bus as bus_units has them
	// now. The notice is sent only if the unit is still in u's school on u's bus. A fix with no partition is skipped
	// if it is older than mustStoreAfter; a newer one fails the whole call with ErrNoPartition (nothing stored).
	// visits (stop arrivals/departures of tripID, M4.2b) and alerts (overspeed/deviation episodes, M4.3a) are written
	// in the same transaction, only if the unit is still on u's bus (alerts: raised only from its install on).
	StoreFixes(ctx context.Context, u Unit, tripID *int64, fixes []Fix, mustStoreAfter time.Time,
		notice *live.Notice, visits []StopVisit, alerts []AlertOp) (FixResult, error)
	StartedTrip(ctx context.Context, tenantID, vehicleID int64, since time.Time) (*int64, error)
	// TripStops is the started trip's start and its route's active stops with what is recorded (stop detection).
	TripStops(ctx context.Context, tenantID, vehicleID, tripID int64) (TripStopsState, error)
	// SpeedLimit is the school's speed limit in km/h (overspeed, M4.3a).
	SpeedLimit(ctx context.Context, tenantID int64) (int, error)
	// TripShape is the started trip's route path (deviation, M4.3a); Found false = not the bus's started trip.
	TripShape(ctx context.Context, tenantID, vehicleID, tripID int64) (TripShape, error)
	// OpenEpisode is the bus's latest unended episode alert of kind raised since `since` (on trip, if given): after a
	// restart the episode goes on instead of raising a second alert.
	OpenEpisode(ctx context.Context, tenantID, vehicleID int64, kind string, trip *int64,
		since time.Time) (OpenEpisode, error)
	// SaveStatus stores the unit's status document; false = the unit is no longer allocated/installed there.
	SaveStatus(ctx context.Context, u Unit, at time.Time, status []byte, fw *string, notice *live.Notice) (bool, error)
	MarkOffline(ctx context.Context, u Unit, notice *live.Notice) (bool, error)
	// MarkOnline flips the unit's last_status online (any message counts, M8R.12) and moves last_seen_at to at.
	MarkOnline(ctx context.Context, u Unit, at time.Time, notice *live.Notice) (bool, error)
	// SaveReject keeps a refused message raw: it may hold TAP or SOS events (invariant 5).
	SaveReject(ctx context.Context, r Reject) error
	// StoreEvents stores the batch's events once each (a resent one is a no-op) under the unit's school and bus as
	// bus_units has them now, and in the same transaction turns new taps into boardings + parent notices or
	// unknown_card alerts, and SOS into alerts (invariant 5).
	StoreEvents(ctx context.Context, u Unit, evs []Event, received time.Time) (EventResult, error)
	// StorePhoto stores a tap's JPEG (file, then its files row) and attaches it to the tap's boarding or alert.
	StorePhoto(ctx context.Context, u Unit, seq uint64, jpeg []byte, received time.Time) (PhotoResult, error)
	// ReplayRejects lists unit_rejects telemetry rows to replay after id `after`; MarkReplayed sets replayed_at.
	ReplayRejects(ctx context.Context, after int64, limit int) ([]ReplayRow, error)
	MarkReplayed(ctx context.Context, id int64, at time.Time) error
	// AckCommand records the unit's ack of its own unit_commands row; false = no open command of this unit has id.
	AckCommand(ctx context.Context, u Unit, id int64, ok bool, result []byte, at time.Time) (bool, error)
	Flush(ctx context.Context, rows []live.Notice, seen []UnitSeen) error
	EnsurePartitions(ctx context.Context) error
	// SweepOffline marks offline every allocated/installed unit shown online that is not in connected (returned as
	// units), sets vehicle_live.online false for every bus shown online whose installed unit is not in connected,
	// sends NOTIFY sf_live for each bus, and returns them.
	SweepOffline(ctx context.Context, connected []int64) (buses []live.Notice, units []int64, err error)
}

// Pipeline is the broker's Sink (M3.2): it validates what units publish against protocol v1, stores positions in
// their daily partitions, keeps the live map (one entry per bus) and tells the api about it with NOTIFY sf_live, and
// records status and presence in bus_units. vehicle_live is written from the map every 30 s by Run.
//
// A message that will never be valid (schema, wrong did, too big) is kept raw in unit_rejects and acknowledged, so
// it can't block the unit's journal and a tap or SOS in it is not lost (invariant 5); a fixed parser replays it. A
// database error, or more than rejectsPerHour refused messages from one unit, withholds the PUBACK and the unit sends
// it again.
type Pipeline struct {
	store   PipelineStore
	clock   clock.Clock
	log     *slog.Logger
	stats   pipeStats
	live    liveMap
	rejects *ratelimit.Limiter // per unit uid
	photos  *ratelimit.Limiter // per unit uid

	mu         sync.Mutex
	nextEnsure time.Time            // when tick next runs ensure_position_partitions; zero = now
	units      map[int64]*unitState // by bus_units.id
	trips      map[vehicleKey]cachedTrip
	stops      map[vehicleKey]*stopTracker // the running trip's stop detection, per bus (M4.2b)
	watches    map[vehicleKey]*busWatch    // overspeed/deviation episodes, per bus (M4.3a)
	seen       map[int64]UnitSeen          // heard since the last flush
	replayed   bool                        // unit_rejects replayed since start (retried each tick until it is)
}

// unitState serialises one unit's messages and its disconnect, so a late offline can't overwrite a newer connection's
// status: Offline is skipped when anything was heard after the disconnect.
type unitState struct {
	mu    sync.Mutex
	heard time.Time
	// online: what bus_units.last_status says as far as this process knows (unknown after a start). A message
	// received after offAt from a unit not known online marks it online (M8R.12).
	online presence
	offAt  time.Time
}

type presence int8

const (
	presenceUnknown presence = iota
	presenceOnline
	presenceOffline
)

type vehicleKey struct{ tenant, vehicle int64 }

type cachedTrip struct {
	id    *int64
	until time.Time
}

// pipeStats counts dropped data; Run logs one summary per flush.
type pipeStats struct {
	invalid     atomic.Int64 // schema refused or undecodable (kept in unit_rejects)
	didMismatch atomic.Int64 // payload names another unit (kept in unit_rejects)
	noFix       atomic.Int64 // records without a location (no GNSS fix) — normal, not logged
	future      atomic.Int64 // fixes more than maxFutureSkew ahead
	noPartition atomic.Int64 // old fixes with no positions partition for their day (skipped)
	// batches held back (no PUBACK) because a recent fix had no partition
	noPartitionHeld atomic.Int64
	unitMoved       atomic.Int64 // a message from a unit reallocated (or retired) since it connected
	beforeAlloc     atomic.Int64 // fixes from before the unit's current allocation (a previous school's journal)
	tooBig          atomic.Int64 // status over maxStatusBytes (kept in unit_rejects)
	capped          atomic.Int64 // refused messages over rejectsPerHour (no PUBACK)
	eventsBefore    atomic.Int64 // events from before the unit's current allocation (refused)
	eventsMoved     atomic.Int64 // events of a unit that left its school since it connected (not stored)
	tapsNoTrip      atomic.Int64 // taps with no trip on the bus at their time (stored as events only)
	tripIgnored     atomic.Int64 // unit TRIP_START/TRIP_END the server didn't act on (stored as events only)
	badPhoto        atomic.Int64 // photo messages that are not a JPEG ≤ 60 KB (dropped)
	photosCapped    atomic.Int64 // photos over photosPerHour (no PUBACK)
	keptBefore      atomic.Int64 // batches kept raw for a TAP/SOS from before the unit's allocation
	replayed        atomic.Int64 // unit_rejects rows replayed
	ackUnknown      atomic.Int64 // acks for no open command of the unit (ignored)

	mu        sync.Mutex
	lastWhere string // the last refused message: uid, channel, JSON pointer (never values)
}

// NewPipeline builds the pipeline; call Run in the ingest loop.
func NewPipeline(store PipelineStore, clk clock.Clock, log *slog.Logger) *Pipeline {
	if log == nil {
		log = slog.Default()
	}
	return &Pipeline{store: store, clock: clk, log: log, rejects: ratelimit.New(clk, rejectsPerHour, time.Hour),
		photos: ratelimit.New(clk, photosPerHour, time.Hour),
		live:   liveMap{m: map[vehicleKey]live.Notice{}, dirty: map[vehicleKey]struct{}{}},
		units:  map[int64]*unitState{}, trips: map[vehicleKey]cachedTrip{}, stops: map[vehicleKey]*stopTracker{},
		watches: map[vehicleKey]*busWatch{}, seen: map[int64]UnitSeen{}}
}

// Handle is ingest.Sink.
func (p *Pipeline) Handle(ctx context.Context, m Message) error {
	switch m.Channel {
	case ChanTelemetry:
		return p.telemetry(ctx, m)
	case ChanStatus:
		return p.status(ctx, m)
	case ChanPhoto:
		return p.photo(ctx, m)
	case ChanAck:
		return p.ack(ctx, m)
	default:
		p.heard(ctx, m.Unit, m.Received)
		return nil
	}
}

// maxAckResult: an ack longer than this is stored without its err/r (unit_commands.result is not a dumping ground).
const maxAckResult = 2 << 10

type ackIn struct {
	ID string `json:"id"`
	OK bool   `json:"ok"`
	T  int64  `json:"t"`
}

// ack records a unit's answer to one of its commands (docs/13 §5). An ack for an id that is not one of this unit's
// open commands (another unit's, a resend, a command it made up) changes nothing and is acknowledged.
func (p *Pipeline) ack(ctx context.Context, m Message) error {
	if err := protocol.Validate("ack", m.Payload); err != nil {
		return p.refuse(ctx, m, rejectInvalid, &p.stats.invalid, protocol.Where(err))
	}
	var a ackIn
	if err := json.Unmarshal(m.Payload, &a); err != nil {
		return p.refuse(ctx, m, rejectInvalid, &p.stats.invalid, "")
	}
	p.heard(ctx, m.Unit, m.Received)
	id, err := commandID(a.ID)
	if err != nil {
		p.stats.ackUnknown.Add(1)
		return nil
	}
	result := m.Payload
	if len(result) > maxAckResult {
		if result, err = json.Marshal(a); err != nil {
			return fmt.Errorf("ack: %w", err)
		}
	}
	found, err := p.store.AckCommand(ctx, m.Unit, id, a.OK, result, m.Received)
	if err != nil {
		return err
	}
	if !found {
		p.stats.ackUnknown.Add(1)
	}
	return nil
}

// recordIn is a telemetry record as decoded here: numbers as float64, because the schema's integers may arrive as
// 41.0, which encoding/json refuses for int.
type recordIn struct {
	S  int64    `json:"s"`
	T  int64    `json:"t"`
	La *float64 `json:"la"`
	Lo *float64 `json:"lo"`
	Sp *float64 `json:"sp"`
	Hd *float64 `json:"hd"`
	Sa *float64 `json:"sa"`
	Hp *float64 `json:"hp"`
	Ig *float64 `json:"ig"`
}

// eventIn is a telemetry event as decoded here: numbers as float64 (like recordIn), d kept raw.
type eventIn struct {
	S  float64         `json:"s"`
	T  float64         `json:"t"`
	K  string          `json:"k"`
	La *float64        `json:"la"`
	Lo *float64        `json:"lo"`
	D  json.RawMessage `json:"d"`
}

type telemetryIn struct {
	DID  string     `json:"did"`
	Recs []recordIn `json:"recs"`
	Evs  []eventIn  `json:"evs"`
}

func (p *Pipeline) telemetry(ctx context.Context, m Message) error { return p.batch(ctx, m, false) }

// batch stores a telemetry batch: its fixes, then its events (taps, SOS…) in their own transaction; a resend is a
// no-op for both. A replay (a unit_rejects row, received long ago) stamps no trip on its fixes, sends no live notice,
// and leaves a row that is still refused alone (errStillInvalid) instead of keeping it again.
func (p *Pipeline) batch(ctx context.Context, m Message, replay bool) error {
	if err := protocol.Validate("telemetry", m.Payload); err != nil {
		if replay {
			return errStillInvalid
		}
		return p.refuse(ctx, m, rejectInvalid, &p.stats.invalid, protocol.Where(err))
	}
	var b telemetryIn
	if err := json.Unmarshal(m.Payload, &b); err != nil {
		if replay {
			return errStillInvalid
		}
		return p.refuse(ctx, m, rejectInvalid, &p.stats.invalid, "")
	}
	if b.DID != m.Unit.UID {
		if replay {
			return errStillInvalid
		}
		return p.refuse(ctx, m, rejectDIDMismatch, &p.stats.didMismatch, "/did")
	}
	fixes := p.fixes(b.Recs, m.Received)
	evs := p.events(b.Evs, m.Received)
	keepRaw, err := p.storeBatch(ctx, m, fixes, evs, replay)
	if err != nil {
		return err
	}
	if keepRaw && !replay { // a replayed row is already kept
		return p.refuse(ctx, m, rejectBeforeAllocation, &p.stats.keptBefore, "")
	}
	return nil
}

// storeBatch stores one batch's fixes and events under the unit's lock; keepRaw = it holds a TAP/SOS/DOOR/SCAN from
// before the unit's allocation (EventResult.KeepRaw).
func (p *Pipeline) storeBatch(ctx context.Context, m Message, fixes []Fix, evs []Event, replay bool) (bool, error) {
	st := p.unit(m.Unit.ID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(fixes) > 0 {
		if err := p.storeFixes(ctx, m, fixes, replay); err != nil {
			return false, err
		}
	}
	var keepRaw bool
	if len(evs) > 0 {
		res, err := p.store.StoreEvents(ctx, m.Unit, evs, m.Received)
		if err != nil {
			return false, err
		}
		p.stats.eventsBefore.Add(int64(res.BeforeAllocation))
		p.stats.tapsNoTrip.Add(int64(res.NoTrip))
		p.stats.tripIgnored.Add(int64(res.TripsIgnored))
		if res.Moved {
			p.stats.eventsMoved.Add(int64(len(evs)))
		}
		if (res.TripsStarted > 0 || res.TripsEnded > 0) && m.Unit.VehicleID != nil {
			// The unit started/ended its bus's trip: the next batch looks the trip up again, so its fixes (and
			// stop arrivals, M4.2b) take the new trip at once rather than after tripCacheFor.
			p.mu.Lock()
			delete(p.trips, vehicleKey{m.Unit.TenantID, *m.Unit.VehicleID})
			p.mu.Unlock()
		}
		keepRaw = res.KeepRaw
	}
	if replay { // received long ago: says nothing about the unit now
		p.noteHeardLocked(st, m.Unit, m.Received)
	} else {
		p.heardLocked(ctx, st, m.Unit, m.Received)
	}
	return keepRaw, nil
}

// storeFixes stores a batch's fixes (st.mu held).
func (p *Pipeline) storeFixes(ctx context.Context, m Message, fixes []Fix, replay bool) error {
	mustStoreAfter := m.Received.Add(-mustStoreFor)
	if replay {
		mustStoreAfter = p.clock.Now().Add(-mustStoreFor)
	}
	var trip *int64
	var notice *live.Notice
	var tracker *stopTracker // the bus's stop detection after this batch, kept once it is stored
	var visits []StopVisit
	var watch *busWatch // the bus's alert episodes after this batch, kept once it is stored
	var alerts []AlertOp
	var k vehicleKey
	if m.Unit.VehicleID != nil && !replay {
		k = vehicleKey{m.Unit.TenantID, *m.Unit.VehicleID}
		var err error
		if trip, err = p.trip(ctx, k, m.Received); err != nil {
			return err
		}
		notice = p.live.next(k, m.Unit.ID, trip, newest(fixes))
		if trip != nil {
			t, err := p.stopTracker(ctx, k, *trip)
			if err != nil {
				return err
			}
			tracker = t.clone()
			visits = tracker.observe(fixes)
		}
		var ended []AlertOp
		if watch, ended, err = p.busWatch(ctx, k, trip, m.Received); err != nil {
			return err
		}
		alerts = append(ended, watch.observe(fixes)...)
	}
	res, err := p.store.StoreFixes(ctx, m.Unit, trip, fixes, mustStoreAfter, notice, visits, alerts)
	if errors.Is(err, ErrNoPartition) {
		p.stats.noPartitionHeld.Add(1)
		p.ensureSoon()
	}
	if err != nil {
		return err
	}
	p.stats.noPartition.Add(int64(res.NoPartition))
	p.stats.beforeAlloc.Add(int64(res.BeforeAllocation))
	if res.Moved {
		// The session predates a reallocation; the unit's next CONNECT picks up its new bus (docs/08 M3.5).
		p.stats.unitMoved.Add(1)
		return nil
	}
	if res.Notified {
		p.live.set(*notice)
	}
	if tracker != nil && tracker.found {
		p.mu.Lock()
		p.stops[k] = tracker
		p.mu.Unlock()
	}
	if watch != nil {
		p.mu.Lock()
		p.watches[k] = watch
		p.mu.Unlock()
	}
	return nil
}

// busWatch is a copy of the bus's alert episodes (M4.3a), ready for this batch: built on first sight (an unended
// overspeed episode resumed after a restart), the school's speed limit refreshed every speedLimitFor, and the trip's
// route loaded when the bus's trip changes — a deviation episode of the trip left behind ends (the ops returned).
func (p *Pipeline) busWatch(ctx context.Context, k vehicleKey, trip *int64, now time.Time) (*busWatch, []AlertOp,
	error) {
	p.mu.Lock()
	w := p.watches[k]
	p.mu.Unlock()
	if w == nil {
		open, err := p.store.OpenEpisode(ctx, k.tenant, k.vehicle, alertOverspeed, nil, now.Add(-episodeResumeFor))
		if err != nil {
			return nil, nil, err
		}
		w = newBusWatch(k.vehicle, open)
	} else {
		w = w.clone()
	}
	if !now.Before(w.limitUntil) {
		lim, err := p.store.SpeedLimit(ctx, k.tenant)
		if err != nil {
			return nil, nil, err
		}
		w.limit, w.limitUntil = float64(lim), now.Add(speedLimitFor)
	}
	var want int64
	if trip != nil {
		want = *trip
	}
	if w.trip == want && (want == 0 || w.shape.Found) {
		return w, nil, nil
	}
	var ended []AlertOp
	if w.trip != want && w.dev.alertKey != "" {
		ended = append(ended, w.dev.end())
	}
	var shape TripShape
	var open OpenEpisode
	if want != 0 {
		var err error
		if shape, err = p.store.TripShape(ctx, k.tenant, k.vehicle, want); err != nil {
			return nil, nil, err
		}
		if shape.Found {
			if open, err = p.store.OpenEpisode(ctx, k.tenant, k.vehicle, alertDeviation, trip,
				now.Add(-episodeResumeFor)); err != nil {
				return nil, nil, err
			}
		}
	}
	if w.trip == want { // same trip, its route not found before: keep its episode
		w.shape = shape
		return w, ended, nil
	}
	w.setTrip(want, shape, open)
	return w, ended, nil
}

// stopTracker is the bus's stop detection for trip, loaded from the database when the bus's trip changes (or after
// a restart). Stops edited during a trip are taken by its next trip.
func (p *Pipeline) stopTracker(ctx context.Context, k vehicleKey, trip int64) (*stopTracker, error) {
	p.mu.Lock()
	t, ok := p.stops[k]
	p.mu.Unlock()
	if ok && t.trip == trip {
		return t, nil
	}
	s, err := p.store.TripStops(ctx, k.tenant, k.vehicle, trip)
	if err != nil {
		return nil, err
	}
	if !s.Found { // ended (or not visible yet) since the trip cache looked: nothing now, look again next batch
		return newStopTracker(trip, TripStopsState{}), nil
	}
	t = newStopTracker(trip, s)
	p.mu.Lock()
	p.stops[k] = t // as recorded; storeFixes replaces it with the advanced copy once a batch is stored
	p.mu.Unlock()
	return t, nil
}

// events turns the batch's events into Events. A time more than maxFutureSkew ahead is a clock fault: the event
// (a tap is never dropped) takes the time it was received instead.
func (p *Pipeline) events(evs []eventIn, received time.Time) []Event {
	out := make([]Event, 0, len(evs))
	for _, e := range evs {
		at := time.Unix(int64(e.T), 0).UTC()
		if at.After(received.Add(maxFutureSkew)) {
			p.stats.future.Add(1)
			at = received
		}
		d := e.D
		if len(d) == 0 || string(d) == "null" {
			d = json.RawMessage(`{}`)
		}
		ev := Event{Seq: int64(e.S), At: at, Kind: e.K, D: d}
		if e.La != nil && e.Lo != nil && (*e.La != 0 || *e.Lo != 0) {
			ev.Lat, ev.Lon = e.La, e.Lo
		}
		out = append(out, ev)
	}
	return out
}

// fixes keeps the records with a location and a believable time.
func (p *Pipeline) fixes(recs []recordIn, received time.Time) []Fix {
	out := make([]Fix, 0, len(recs))
	for _, r := range recs {
		if r.La == nil || r.Lo == nil || (*r.La == 0 && *r.Lo == 0) {
			p.stats.noFix.Add(1)
			continue
		}
		at := time.Unix(r.T, 0).UTC()
		if at.After(received.Add(maxFutureSkew)) {
			p.stats.future.Add(1)
			continue
		}
		f := Fix{Seq: r.S, At: at, Lat: *r.La, Lon: *r.Lo, Speed: r.Sp, HDOP: r.Hp,
			Heading: intOf(r.Hd), Sats: intOf(r.Sa)}
		if r.Ig != nil {
			on := *r.Ig != 0
			f.Ign = &on
		}
		out = append(out, f)
	}
	return out
}

func intOf(f *float64) *int {
	if f == nil {
		return nil
	}
	n := int(*f)
	return &n
}

// newest is the fix with the latest time (the highest seq among equals).
func newest(fixes []Fix) Fix {
	n := fixes[0]
	for _, f := range fixes[1:] {
		if f.At.After(n.At) || (f.At.Equal(n.At) && f.Seq > n.Seq) {
			n = f
		}
	}
	return n
}

// trip is the bus's started trip, cached for tripCacheFor.
func (p *Pipeline) trip(ctx context.Context, k vehicleKey, now time.Time) (*int64, error) {
	p.mu.Lock()
	c, ok := p.trips[k]
	p.mu.Unlock()
	if ok && now.Before(c.until) {
		return c.id, nil
	}
	since := serviceDate(now).AddDate(0, 0, -1)
	id, err := p.store.StartedTrip(ctx, k.tenant, k.vehicle, since)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.trips[k] = cachedTrip{id: id, until: now.Add(tripCacheFor)}
	p.mu.Unlock()
	return id, nil
}

// serviceDate is the IST calendar day of t at UTC midnight (pgtype.Date).
func serviceDate(t time.Time) time.Time {
	y, mo, d := t.In(clock.IST).Date()
	return time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
}

type statusIn struct {
	Online bool   `json:"online"`
	DID    string `json:"did"`
	FW     string `json:"fw"`
}

func (p *Pipeline) status(ctx context.Context, m Message) error {
	if len(m.Payload) > maxStatusBytes {
		return p.refuse(ctx, m, rejectTooBig, &p.stats.tooBig, "")
	}
	if err := protocol.Validate("status", m.Payload); err != nil {
		return p.refuse(ctx, m, rejectInvalid, &p.stats.invalid, protocol.Where(err))
	}
	var s statusIn
	if err := json.Unmarshal(m.Payload, &s); err != nil {
		return p.refuse(ctx, m, rejectInvalid, &p.stats.invalid, "")
	}
	if s.DID != "" && s.DID != m.Unit.UID {
		return p.refuse(ctx, m, rejectDIDMismatch, &p.stats.didMismatch, "/did")
	}
	if !s.Online { // the unit says it is going offline (same document as its Last Will)
		return p.Offline(ctx, m.Unit, m.Received)
	}

	st := p.unit(m.Unit.ID)
	st.mu.Lock()
	defer st.mu.Unlock()
	var notice *live.Notice
	if m.Unit.VehicleID != nil {
		notice = p.live.online(vehicleKey{m.Unit.TenantID, *m.Unit.VehicleID}, m.Unit.ID, true)
	}
	var fw *string
	if s.FW != "" {
		fw = &s.FW
	}
	ok, err := p.store.SaveStatus(ctx, m.Unit, m.Received, m.Payload, fw, notice)
	if err != nil {
		return err
	}
	if !ok {
		p.stats.unitMoved.Add(1)
		return nil
	}
	if notice != nil {
		p.live.set(*notice)
	}
	if m.Received.After(st.offAt) { // a status from before the disconnect, handled late: the next message decides
		st.online = presenceOnline // the document says online:true
	}
	p.noteHeardLocked(st, m.Unit, m.Received)
	return nil
}

// Offline records that the unit's connection ended at `at` (ingest.Presence; the broker calls it from OnDisconnect
// when no newer connection of the unit is open). Skipped when the unit was heard after `at`: a reconnect won.
func (p *Pipeline) Offline(ctx context.Context, u Unit, at time.Time) error {
	st := p.unit(u.ID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.heard.After(at) {
		return nil
	}
	var notice *live.Notice
	if u.VehicleID != nil {
		notice = p.live.online(vehicleKey{u.TenantID, *u.VehicleID}, u.ID, false)
	}
	ok, err := p.store.MarkOffline(ctx, u, notice)
	if err != nil {
		return err
	}
	st.online, st.offAt = presenceOffline, at
	if !ok {
		p.stats.unitMoved.Add(1)
		return nil
	}
	if notice != nil {
		p.live.set(*notice)
	}
	return nil
}

// SweepOffline (ingest.OfflineSweeper; the broker calls it every minute with the units connected now) turns off
// the buses still shown online whose unit is not connected: after a restart the live map is empty, so a unit that
// went away before its first fix here was never marked offline, and a connection mochi closes without
// OnDisconnect is never reported. A unit that connects during the sweep may be turned off too; its next fix or
// status turns it back on.
func (p *Pipeline) SweepOffline(ctx context.Context, connected []int64) error {
	off, units, err := p.store.SweepOffline(ctx, connected)
	if err != nil {
		return err
	}
	now := p.clock.Now()
	for _, id := range units { // the next message received from now on turns the unit back on
		st := p.unit(id)
		st.mu.Lock()
		if !st.heard.After(now) {
			st.online, st.offAt = presenceOffline, now
		}
		st.mu.Unlock()
	}
	if len(units) > 0 {
		p.log.Info("ingest: units marked offline (not connected)", slog.Int("units", len(units)))
	}
	for _, n := range off {
		p.live.wentOffline(n)
	}
	if len(off) > 0 {
		p.log.Info("ingest: buses marked offline (unit not connected)", slog.Int("buses", len(off)))
	}
	return nil
}

func (p *Pipeline) unit(id int64) *unitState {
	p.mu.Lock()
	defer p.mu.Unlock()
	st, ok := p.units[id]
	if !ok {
		st = &unitState{}
		p.units[id] = st
	}
	return st
}

func (p *Pipeline) heard(ctx context.Context, u Unit, at time.Time) {
	st := p.unit(u.ID)
	st.mu.Lock()
	p.heardLocked(ctx, st, u, at)
	st.mu.Unlock()
}

// heardLocked notes a live message from u received at `at` (st.mu held): presence, the next last_seen_at flush, and
// online at once if the unit isn't known to be (any message counts, M8R.12).
func (p *Pipeline) heardLocked(ctx context.Context, st *unitState, u Unit, at time.Time) {
	p.noteHeardLocked(st, u, at)
	if st.online == presenceOnline || !at.After(st.offAt) { // a message from before the disconnect doesn't count
		return
	}
	var notice *live.Notice
	if u.VehicleID != nil {
		notice = p.live.online(vehicleKey{u.TenantID, *u.VehicleID}, u.ID, true)
	}
	ok, err := p.store.MarkOnline(ctx, u, at, notice)
	if err != nil { // not fatal for the message: the next one tries again
		p.log.WarnContext(ctx, "ingest: mark unit online", slog.String("unit", u.UID), slog.Any("error", err))
		return
	}
	if ok && notice != nil { // !ok: moved since it connected (the message's own path counts it)
		p.live.set(*notice)
	}
	st.online = presenceOnline
}

// noteHeardLocked notes a message from u (st.mu held) for presence and the next last_seen_at flush.
func (p *Pipeline) noteHeardLocked(st *unitState, u Unit, at time.Time) {
	if at.After(st.heard) {
		st.heard = at
	}
	p.mu.Lock()
	if s, ok := p.seen[u.ID]; !ok || at.After(s.At) {
		p.seen[u.ID] = UnitSeen{TenantID: u.TenantID, UnitID: u.ID, At: at}
	}
	p.mu.Unlock()
}

// refuse keeps m in unit_rejects and acknowledges it; over the per-unit cap or on a database error it is not
// acknowledged, so it stays in the unit's journal.
func (p *Pipeline) refuse(ctx context.Context, m Message, reason string, c *atomic.Int64, where string) error {
	p.heard(ctx, m.Unit, m.Received) // the unit is talking, even if it talks nonsense
	if !p.rejects.Allow(m.Unit.UID) {
		p.stats.capped.Add(1)
		return errRejectCapped
	}
	if err := p.store.SaveReject(ctx, Reject{Unit: m.Unit, Channel: m.Channel, Reason: reason, Location: where,
		Payload: m.Payload, Received: m.Received}); err != nil {
		return err
	}
	c.Add(1)
	p.stats.mu.Lock()
	p.stats.lastWhere = m.Unit.UID + " " + m.Channel + " " + reason + " " + where
	p.stats.mu.Unlock()
	return nil
}

// Run ensures the position partitions at once and then every hour (sooner after a failure or a held batch), and
// writes the live map's changed buses to vehicle_live and the units heard to bus_units.last_seen_at every 30 s, and
// once more on shutdown.
func (p *Pipeline) Run(ctx context.Context) error {
	p.ensureIfDue(ctx)
	p.replayIfDue(ctx)
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushOnStop)
			defer cancel()
			if err := p.flush(fctx); err != nil {
				p.log.Error("ingest: final live flush", slog.Any("error", err))
			}
			return nil
		case <-t.C:
			p.tick(ctx)
		}
	}
}

// tick is one 30 s round of Run (tests call it directly).
func (p *Pipeline) tick(ctx context.Context) {
	p.ensureIfDue(ctx)
	p.replayIfDue(ctx)
	if err := p.flush(ctx); err != nil {
		p.log.Error("ingest: live flush", slog.Any("error", err))
	}
	p.logStats()
}

// ensureIfDue runs ensure_position_partitions when it is due: hourly, or a minute after a failure.
func (p *Pipeline) ensureIfDue(ctx context.Context) {
	now := p.clock.Now()
	p.mu.Lock()
	due := !now.Before(p.nextEnsure)
	p.mu.Unlock()
	if !due {
		return
	}
	next := now.Add(ensureEvery)
	if err := p.store.EnsurePartitions(ctx); err != nil {
		p.log.Error("ingest: ensure position partitions", slog.Any("error", err))
		next = now.Add(ensureRetry)
	}
	p.mu.Lock()
	p.nextEnsure = next
	p.mu.Unlock()
}

// ensureSoon brings the next ensure forward to within ensureRetry (a recent fix found no partition).
func (p *Pipeline) ensureSoon() {
	soon := p.clock.Now().Add(ensureRetry)
	p.mu.Lock()
	if p.nextEnsure.After(soon) {
		p.nextEnsure = soon
	}
	p.mu.Unlock()
}

// flush writes what changed since the last round; on failure the same rows are tried again next round.
func (p *Pipeline) flush(ctx context.Context) error {
	rows := p.live.takeDirty()
	p.mu.Lock()
	seen := make([]UnitSeen, 0, len(p.seen))
	for _, s := range p.seen {
		seen = append(seen, s)
	}
	clear(p.seen)
	p.mu.Unlock()
	if len(rows) == 0 && len(seen) == 0 {
		return nil
	}
	if err := p.store.Flush(ctx, rows, seen); err != nil {
		p.live.redirty(rows)
		p.mu.Lock()
		for _, s := range seen {
			if cur, ok := p.seen[s.UnitID]; !ok || s.At.After(cur.At) {
				p.seen[s.UnitID] = s
			}
		}
		p.mu.Unlock()
		return err
	}
	return nil
}

func (p *Pipeline) logStats() {
	var attrs []any
	for _, c := range []struct {
		name string
		v    *atomic.Int64
	}{
		{"invalid", &p.stats.invalid}, {"did_mismatch", &p.stats.didMismatch}, {"future_fix", &p.stats.future},
		{"no_partition_old", &p.stats.noPartition}, {"no_partition_held", &p.stats.noPartitionHeld}, {"unit_moved", &p.stats.unitMoved}, {"status_too_big", &p.stats.tooBig},
		{"rejects_capped", &p.stats.capped}, {"before_allocation", &p.stats.beforeAlloc},
		{"events_before_allocation", &p.stats.eventsBefore}, {"events_unit_moved", &p.stats.eventsMoved},
		{"taps_no_trip", &p.stats.tapsNoTrip}, {"trip_events_ignored", &p.stats.tripIgnored},
		{"bad_photo", &p.stats.badPhoto},
		{"photos_capped", &p.stats.photosCapped}, {"kept_before_allocation", &p.stats.keptBefore}, {"replayed", &p.stats.replayed},
		{"acks_unknown", &p.stats.ackUnknown},
	} {
		if n := c.v.Swap(0); n != 0 {
			attrs = append(attrs, slog.Int64(c.name, n))
		}
	}
	p.stats.noFix.Store(0)
	if len(attrs) == 0 {
		return
	}
	p.stats.mu.Lock()
	attrs = append(attrs, slog.String("last", p.stats.lastWhere))
	p.stats.mu.Unlock()
	p.log.Warn("ingest refused or skipped unit data (refused messages are in unit_rejects)", attrs...)
}

// liveMap is the latest state per bus. Entries only move forward in time; an online flip keeps the position.
type liveMap struct {
	mu    sync.Mutex
	m     map[vehicleKey]live.Notice
	dirty map[vehicleKey]struct{}
}

// next is the notice for a stored batch whose newest fix is f, or nil if the map already has a newer state and the
// bus is online.
func (l *liveMap) next(k vehicleKey, unit int64, trip *int64, f Fix) *live.Notice {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, ok := l.m[k]
	if ok && cur.At >= f.At.Unix() {
		if cur.Online && cur.UnitID == unit && sameTrip(cur.TripID, trip) {
			return nil
		}
		cur.Online, cur.UnitID, cur.TripID = true, unit, trip
		return &cur
	}
	n := live.Notice{TenantID: k.tenant, VehicleID: k.vehicle, UnitID: unit, TripID: trip, At: f.At.Unix(),
		Lat: f.Lat, Lon: f.Lon, SpeedKmh: f.Speed, Heading: f.Heading, Online: true}
	return &n
}

// online is the notice for the bus's unit going on/offline, or nil if there is no position yet (vehicle_live needs
// one) or nothing changes.
func (l *liveMap) online(k vehicleKey, unit int64, on bool) *live.Notice {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, ok := l.m[k]
	if !ok || cur.Online == on || (!on && cur.UnitID != unit) {
		return nil
	}
	cur.Online, cur.UnitID = on, unit
	return &cur
}

// wentOffline records that the database turned n's bus offline: the map's entry follows if it is the same unit and
// fix (a newer fix not flushed yet wins, and is written online by the next flush). Not marked dirty: the row is
// already written.
func (l *liveMap) wentOffline(n live.Notice) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := vehicleKey{n.TenantID, n.VehicleID}
	if cur, ok := l.m[k]; ok && cur.UnitID == n.UnitID && cur.At <= n.At {
		cur.Online = false
		l.m[k] = cur
	}
}

// set stores n unless the map already holds a newer fix (a concurrent batch of another unit on the same bus).
func (l *liveMap) set(n live.Notice) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := vehicleKey{n.TenantID, n.VehicleID}
	if cur, ok := l.m[k]; ok && cur.At > n.At {
		return
	}
	l.m[k] = n
	l.dirty[k] = struct{}{}
}

func (l *liveMap) get(k vehicleKey) (live.Notice, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, ok := l.m[k]
	return n, ok
}

func (l *liveMap) takeDirty() []live.Notice {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]live.Notice, 0, len(l.dirty))
	for k := range l.dirty {
		out = append(out, l.m[k])
	}
	clear(l.dirty)
	return out
}

func (l *liveMap) redirty(rows []live.Notice) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, n := range rows {
		l.dirty[vehicleKey{n.TenantID, n.VehicleID}] = struct{}{}
	}
}

func sameTrip(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
