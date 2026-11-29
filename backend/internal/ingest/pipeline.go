package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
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
	// per unit: batches parked for their school events (each tap is sent at once, in bursts at a stop; ~120 taps a
	// day per bus, ≤ ~60 in a trip's busiest hour)
	parkedPerHour = 200
)

// Reject reasons (unit_rejects.reason).
const (
	rejectInvalid     = "invalid"
	rejectDIDMismatch = "did_mismatch"
	rejectTooBig      = "too_big"
	// A valid batch holding a school event (protocol.SchoolKinds): ingest stores events only from M3.4, which replays
	// these rows. Parked whole, positions too, so the replay sees the batch as the unit sent it.
	rejectPendingEvents = "pending_events"
)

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
	StoreFixes(ctx context.Context, u Unit, tripID *int64, fixes []Fix, mustStoreAfter time.Time,
		notice *live.Notice) (FixResult, error)
	StartedTrip(ctx context.Context, tenantID, vehicleID int64, since time.Time) (*int64, error)
	// SaveStatus stores the unit's status document; false = the unit is no longer allocated/installed there.
	SaveStatus(ctx context.Context, u Unit, at time.Time, status []byte, fw *string, notice *live.Notice) (bool, error)
	MarkOffline(ctx context.Context, u Unit, notice *live.Notice) (bool, error)
	// SaveReject keeps a refused message raw: it may hold TAP or SOS events (invariant 5).
	SaveReject(ctx context.Context, r Reject) error
	Flush(ctx context.Context, rows []live.Notice, seen []UnitSeen) error
	EnsurePartitions(ctx context.Context) error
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
	parked  *ratelimit.Limiter // per unit uid, for rejectPendingEvents

	mu         sync.Mutex
	nextEnsure time.Time            // when tick next runs ensure_position_partitions; zero = now
	units      map[int64]*unitState // by bus_units.id
	trips      map[vehicleKey]cachedTrip
	seen       map[int64]UnitSeen // heard since the last flush
}

// unitState serialises one unit's messages and its disconnect, so a late offline can't overwrite a newer connection's
// status: Offline is skipped when anything was heard after the disconnect.
type unitState struct {
	mu    sync.Mutex
	heard time.Time
}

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
	parked          atomic.Int64 // valid batches with school events, kept in unit_rejects until M3.4
	parkedCapped    atomic.Int64 // such batches over parkedPerHour (no PUBACK)

	mu        sync.Mutex
	lastWhere string // the last refused message: uid, channel, JSON pointer (never values)
}

// NewPipeline builds the pipeline; call Run in the ingest loop.
func NewPipeline(store PipelineStore, clk clock.Clock, log *slog.Logger) *Pipeline {
	if log == nil {
		log = slog.Default()
	}
	return &Pipeline{store: store, clock: clk, log: log, rejects: ratelimit.New(clk, rejectsPerHour, time.Hour),
		parked: ratelimit.New(clk, parkedPerHour, time.Hour),
		live:   liveMap{m: map[vehicleKey]live.Notice{}, dirty: map[vehicleKey]struct{}{}},
		units:  map[int64]*unitState{}, trips: map[vehicleKey]cachedTrip{}, seen: map[int64]UnitSeen{}}
}

// Handle is ingest.Sink.
func (p *Pipeline) Handle(ctx context.Context, m Message) error {
	switch m.Channel {
	case ChanTelemetry:
		return p.telemetry(ctx, m)
	case ChanStatus:
		return p.status(ctx, m)
	default: // ack (M3.5) and photo (M3.4) arrive with their tasks; no unit sends them before those ship
		p.heard(m.Unit, m.Received)
		return nil
	}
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

type telemetryIn struct {
	DID  string     `json:"did"`
	Recs []recordIn `json:"recs"`
	Evs  []struct {
		K string `json:"k"`
	} `json:"evs"`
}

// schoolEvents reports whether the batch holds an event ingest can't store yet (M3.4).
func (b telemetryIn) schoolEvents() bool {
	for _, e := range b.Evs {
		if slices.Contains(protocol.SchoolKinds, e.K) {
			return true
		}
	}
	return false
}

func (p *Pipeline) telemetry(ctx context.Context, m Message) error {
	if err := protocol.Validate("telemetry", m.Payload); err != nil {
		return p.refuse(ctx, m, rejectInvalid, &p.stats.invalid, protocol.Where(err))
	}
	var b telemetryIn
	if err := json.Unmarshal(m.Payload, &b); err != nil {
		return p.refuse(ctx, m, rejectInvalid, &p.stats.invalid, "")
	}
	if b.DID != m.Unit.UID {
		return p.refuse(ctx, m, rejectDIDMismatch, &p.stats.didMismatch, "/did")
	}
	if b.schoolEvents() {
		return p.park(ctx, m)
	}
	fixes := p.fixes(b.Recs, m.Received)

	st := p.unit(m.Unit.ID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(fixes) == 0 {
		p.heardLocked(st, m.Unit, m.Received)
		return nil
	}

	var trip *int64
	var notice *live.Notice
	if m.Unit.VehicleID != nil {
		k := vehicleKey{m.Unit.TenantID, *m.Unit.VehicleID}
		var err error
		if trip, err = p.trip(ctx, k, m.Received); err != nil {
			return err
		}
		notice = p.live.next(k, m.Unit.ID, trip, newest(fixes))
	}
	res, err := p.store.StoreFixes(ctx, m.Unit, trip, fixes, m.Received.Add(-mustStoreFor), notice)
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
	} else if res.Notified {
		p.live.set(*notice)
	}
	p.heardLocked(st, m.Unit, m.Received)
	return nil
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
	p.heardLocked(st, m.Unit, m.Received)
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
	if !ok {
		p.stats.unitMoved.Add(1)
		return nil
	}
	if notice != nil {
		p.live.set(*notice)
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

func (p *Pipeline) heard(u Unit, at time.Time) {
	st := p.unit(u.ID)
	st.mu.Lock()
	p.heardLocked(st, u, at)
	st.mu.Unlock()
}

// heardLocked notes a message from u (st.mu held) for presence and the next last_seen_at flush.
func (p *Pipeline) heardLocked(st *unitState, u Unit, at time.Time) {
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
	p.heard(m.Unit, m.Received) // the unit is talking, even if it talks nonsense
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

// park keeps a valid batch holding school events in unit_rejects and acknowledges it (M3.4 replays it); over
// parkedPerHour or on a database error it is not acknowledged and stays in the unit's journal. Not counted against
// rejectsPerHour: these are good messages.
func (p *Pipeline) park(ctx context.Context, m Message) error {
	p.heard(m.Unit, m.Received)
	// The token is spent before the write (ratelimit has no refund): during a database outage resends use up the
	// hour's tokens and parking resumes when they refill — delayed, not lost (no PUBACK, the journal keeps them).
	if !p.parked.Allow(m.Unit.UID) {
		p.stats.parkedCapped.Add(1)
		return errRejectCapped
	}
	if err := p.store.SaveReject(ctx, Reject{Unit: m.Unit, Channel: m.Channel, Reason: rejectPendingEvents,
		Payload: m.Payload, Received: m.Received}); err != nil {
		return err
	}
	p.stats.parked.Add(1)
	return nil
}

// Run ensures the position partitions at once and then every hour (sooner after a failure or a held batch), and
// writes the live map's changed buses to vehicle_live and the units heard to bus_units.last_seen_at every 30 s, and
// once more on shutdown.
func (p *Pipeline) Run(ctx context.Context) error {
	p.ensureIfDue(ctx)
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
		{"parked_events", &p.stats.parked}, {"parked_capped", &p.stats.parkedCapped},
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
