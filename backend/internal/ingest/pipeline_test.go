package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/live"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/maps"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

type fixCall struct {
	unit   Unit
	trip   *int64
	fixes  []Fix
	notice *live.Notice
}

type fakePipeStore struct {
	mu          sync.Mutex
	fixes       []fixCall
	statuses    []string
	offline     []Unit
	notices     []live.Notice
	rejects     []Reject
	flushes     [][]live.Notice
	seen        [][]UnitSeen
	tripLookups int
	trip        *int64
	tripStops   *TripStopsState // TripStops answer (nil = no trip found)
	stopLoads   int
	visits      []StopVisit // StoreFixes visits, every call
	alerts      []AlertOp   // StoreFixes alert ops, every call
	speedLimit  int         // SpeedLimit answer (0 = 40)
	shape       *TripShape  // TripShape answer (nil = not found)
	openOver    OpenEpisode // OpenEpisode answers
	openDev     OpenEpisode
	watchLoads  int // SpeedLimit + TripShape + OpenEpisode calls
	noPartition int
	failStore   bool
	failFlush   bool
	failReject  bool
	failEvents  bool
	failPhoto   bool
	failMark    bool
	keepRaw     bool // StoreEvents: a TAP/SOS from before the allocation
	tripsBy     int  // StoreEvents: trips the unit started (TripsStarted)
	events      []eventCall
	photos      []photoCall
	replay      []ReplayRow
	replayCalls int
	marked      []int64
	acks        []ackCall
	moved       bool // SaveStatus / MarkOffline find no allocated/installed row

	mustStoreAfter   time.Time
	missingPartition bool // StoreFixes: a recent fix has no partition
	ensures          int
	failEnsure       bool
	swept            [][]int64     // SweepOffline calls (connected units)
	sweepOff         []live.Notice // what SweepOffline turns off
	sweepUnits       []int64       // the units SweepOffline marks offline
	onlines          []onlineCall  // MarkOnline calls
	failOnline       bool
}

type onlineCall struct {
	unit int64
	at   time.Time
}

func (f *fakePipeStore) note(n *live.Notice) {
	if n != nil {
		f.notices = append(f.notices, *n)
	}
}

func (f *fakePipeStore) StoreFixes(_ context.Context, u Unit, trip *int64, fixes []Fix, mustStoreAfter time.Time,
	n *live.Notice, visits []StopVisit, alerts []AlertOp) (FixResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mustStoreAfter = mustStoreAfter
	if f.failStore {
		return FixResult{}, errors.New("db down")
	}
	if f.missingPartition {
		return FixResult{}, ErrNoPartition
	}
	f.fixes = append(f.fixes, fixCall{u, trip, fixes, n})
	f.visits = append(f.visits, visits...)
	f.alerts = append(f.alerts, alerts...)
	if f.moved {
		return FixResult{NoPartition: f.noPartition, Moved: true}, nil
	}
	f.note(n)
	return FixResult{NoPartition: f.noPartition, Notified: n != nil}, nil
}

func (f *fakePipeStore) TripStops(_ context.Context, _, _, trip int64) (TripStopsState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopLoads++
	if f.tripStops == nil {
		return TripStopsState{}, nil
	}
	return *f.tripStops, nil
}

func (f *fakePipeStore) SpeedLimit(context.Context, int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.watchLoads++
	if f.speedLimit == 0 {
		return 40, nil
	}
	return f.speedLimit, nil
}

func (f *fakePipeStore) TripShape(context.Context, int64, int64, int64) (TripShape, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.watchLoads++
	if f.shape == nil {
		return TripShape{}, nil
	}
	return *f.shape, nil
}

func (f *fakePipeStore) OpenEpisode(_ context.Context, _, _ int64, kind string, _ *int64,
	_ time.Time) (OpenEpisode, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.watchLoads++
	if kind == alertDeviation {
		return f.openDev, nil
	}
	return f.openOver, nil
}

func (f *fakePipeStore) StartedTrip(context.Context, int64, int64, time.Time) (*int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tripLookups++
	return f.trip, nil
}

func (f *fakePipeStore) SaveStatus(_ context.Context, _ Unit, _ time.Time, st []byte, fw *string,
	n *live.Notice) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.moved {
		return false, nil
	}
	f.statuses = append(f.statuses, fmt.Sprintf("%s fw=%v", st, deref(fw)))
	f.note(n)
	return true, nil
}

func (f *fakePipeStore) MarkOffline(_ context.Context, u Unit, n *live.Notice) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.moved {
		return false, nil
	}
	f.offline = append(f.offline, u)
	f.note(n)
	return true, nil
}

func (f *fakePipeStore) SaveReject(_ context.Context, r Reject) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failReject {
		return errors.New("db down")
	}
	f.rejects = append(f.rejects, r)
	return nil
}

type eventCall struct {
	unit     Unit
	evs      []Event
	received time.Time
}

type photoCall struct {
	unit     Unit
	seq      uint64
	received time.Time
}

func (f *fakePipeStore) StoreEvents(_ context.Context, u Unit, evs []Event, received time.Time) (EventResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failEvents {
		return EventResult{}, errors.New("db down")
	}
	f.events = append(f.events, eventCall{u, evs, received})
	return EventResult{Stored: len(evs), KeepRaw: f.keepRaw, TripsStarted: f.tripsBy}, nil
}

func (f *fakePipeStore) StorePhoto(_ context.Context, u Unit, seq uint64, _ []byte, received time.Time) (PhotoResult,
	error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failPhoto {
		return PhotoResult{}, errors.New("disk full")
	}
	f.photos = append(f.photos, photoCall{u, seq, received})
	return PhotoResult{Stored: true}, nil
}

func (f *fakePipeStore) ReplayRejects(_ context.Context, after int64, limit int) ([]ReplayRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replayCalls++
	var out []ReplayRow
	for _, r := range f.replay {
		if r.ID > after && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakePipeStore) MarkReplayed(_ context.Context, id int64, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failMark {
		return errors.New("db down")
	}
	f.marked = append(f.marked, id)
	return nil
}

func (f *fakePipeStore) Flush(_ context.Context, rows []live.Notice, seen []UnitSeen) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failFlush {
		return errors.New("db down")
	}
	f.flushes = append(f.flushes, rows)
	f.seen = append(f.seen, seen)
	return nil
}

func (f *fakePipeStore) EnsurePartitions(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensures++
	if f.failEnsure {
		return errors.New("db down")
	}
	return nil
}

func (f *fakePipeStore) SweepOffline(_ context.Context, connected []int64) ([]live.Notice, []int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failFlush {
		return nil, nil, errors.New("db down")
	}
	f.swept = append(f.swept, connected)
	return f.sweepOff, f.sweepUnits, nil
}

func (f *fakePipeStore) MarkOnline(_ context.Context, u Unit, at time.Time, n *live.Notice) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failOnline {
		return false, errors.New("db down")
	}
	if f.moved {
		return false, nil
	}
	f.onlines = append(f.onlines, onlineCall{u.ID, at})
	f.note(n)
	return true, nil
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

var (
	t0        = time.Date(2026, 11, 29, 2, 0, 0, 0, time.UTC) // 07:30 IST
	busUnit   = Unit{ID: 1, UID: "SB-0A0A0A", TenantID: 101, VehicleID: ptr(7), Status: "installed"}
	otherUnit = Unit{ID: 2, UID: "SB-0B0B0B", TenantID: 202, VehicleID: ptr(9), Status: "installed"}
	spareUnit = Unit{ID: 3, UID: "SB-0C0C0C", TenantID: 101, Status: "allocated"} // not on a bus yet
)

func newPipe(t *testing.T) (*Pipeline, *fakePipeStore, *clock.Fake) {
	t.Helper()
	st := &fakePipeStore{}
	clk := clock.NewFake(t0)
	return NewPipeline(st, clk, slog.New(slog.DiscardHandler)), st, clk
}

type rec struct {
	s     int64
	at    time.Time
	la    float64
	noFix bool
	sp    float64 // km/h; 0 = 30.5
}

// telemetryJSON builds a batch for uid; extra is spliced in as more top-level members (e.g. evs).
func telemetryJSON(uid string, recs []rec, extra string) []byte {
	parts := make([]string, len(recs))
	for i, r := range recs {
		if r.noFix {
			parts[i] = fmt.Sprintf(`{"s":%d,"t":%d,"tq":1,"ig":1}`, r.s, r.at.Unix())
			continue
		}
		sp := r.sp
		if sp == 0 {
			sp = 30.5
		}
		parts[i] = fmt.Sprintf(`{"s":%d,"t":%d,"la":%v,"lo":72.51,"sp":%v,"hd":90.0,"sa":11,"hp":0.8,"ig":1}`,
			r.s, r.at.Unix(), r.la, sp)
	}
	return []byte(fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.1.0","recs":[%s]%s}`, uid, strings.Join(parts, ","), extra))
}

func tele(u Unit, payload []byte, received time.Time) Message {
	return Message{Unit: u, Channel: ChanTelemetry, Payload: payload, Received: received}
}

func TestTelemetryStoresFixesAndNotifies(t *testing.T) {
	p, st, _ := newPipe(t)
	st.trip = ptr(55)
	batch := telemetryJSON(busUnit.UID, []rec{
		{s: 10, at: t0.Add(-20 * time.Second), la: 23.04},
		{s: 11, at: t0.Add(-10 * time.Second), la: 23.05},
		{s: 12, at: t0.Add(-5 * time.Second), noFix: true},
		{s: 13, at: t0.Add(time.Hour), la: 23.06}, // clock fault: skipped
	}, "")
	if err := p.Handle(context.Background(), tele(busUnit, batch, t0)); err != nil {
		t.Fatal(err)
	}
	if len(st.fixes) != 1 {
		t.Fatalf("StoreFixes calls = %d", len(st.fixes))
	}
	c := st.fixes[0]
	if c.unit != busUnit || c.trip == nil || *c.trip != 55 || len(c.fixes) != 2 {
		t.Fatalf("call = %+v", c)
	}
	if f := c.fixes[1]; f.Seq != 11 || f.Lat != 23.05 || *f.Heading != 90 || *f.Sats != 11 || !*f.Ign {
		t.Fatalf("fix = %+v", f)
	}
	n := c.notice
	if n == nil || n.TenantID != 101 || n.VehicleID != 7 || n.UnitID != 1 || n.At != t0.Add(-10*time.Second).Unix() ||
		n.Lat != 23.05 || !n.Online || *n.TripID != 55 {
		t.Fatalf("notice = %+v", n)
	}
	if got, _ := p.live.get(vehicleKey{101, 7}); got.Lat != 23.05 {
		t.Fatalf("live map = %+v", got)
	}
	if p.stats.future.Load() != 1 || p.stats.noFix.Load() != 1 {
		t.Fatalf("future %d, noFix %d", p.stats.future.Load(), p.stats.noFix.Load())
	}
}

// A resent or late batch is stored (the insert is idempotent) but never moves the bus back on the map.
func TestOlderBatchDoesNotMoveTheBus(t *testing.T) {
	p, st, _ := newPipe(t)
	ctx := context.Background()
	newer := telemetryJSON(busUnit.UID, []rec{{s: 20, at: t0.Add(-5 * time.Second), la: 23.10}}, "")
	older := telemetryJSON(busUnit.UID, []rec{{s: 19, at: t0.Add(-15 * time.Second), la: 23.09}}, "")
	for _, b := range [][]byte{newer, older, newer} {
		if err := p.Handle(ctx, tele(busUnit, b, t0)); err != nil {
			t.Fatal(err)
		}
	}
	if len(st.fixes) != 3 || st.fixes[1].notice != nil || st.fixes[2].notice != nil {
		t.Fatalf("only the first batch notifies: %+v", st.fixes)
	}
	if got, _ := p.live.get(vehicleKey{101, 7}); got.Lat != 23.10 {
		t.Fatalf("live = %+v", got)
	}
}

// Schools are kept apart by the unit's tenant (from bus_units), whatever {tk} the topic used.
func TestTwoSchoolsKeepTheirOwnBuses(t *testing.T) {
	p, st, _ := newPipe(t)
	ctx := context.Background()
	if err := p.Handle(ctx, tele(busUnit, telemetryJSON(busUnit.UID, []rec{{s: 1, at: t0, la: 23.1}}, ""), t0)); err != nil {
		t.Fatal(err)
	}
	if err := p.Handle(ctx, tele(otherUnit, telemetryJSON(otherUnit.UID, []rec{{s: 1, at: t0, la: 21.2}}, ""), t0)); err != nil {
		t.Fatal(err)
	}
	a, _ := p.live.get(vehicleKey{101, 7})
	b, _ := p.live.get(vehicleKey{202, 9})
	if a.Lat != 23.1 || b.Lat != 21.2 || a.TenantID != 101 || b.TenantID != 202 {
		t.Fatalf("a %+v, b %+v", a, b)
	}
	if _, ok := p.live.get(vehicleKey{101, 9}); ok {
		t.Fatal("school A has school B's bus")
	}
	if st.fixes[1].unit.TenantID != 202 {
		t.Fatal("school B's fixes stored under another tenant")
	}
}

func TestUnitWithoutBusStoresPositionsOnly(t *testing.T) {
	p, st, _ := newPipe(t)
	b := telemetryJSON(spareUnit.UID, []rec{{s: 1, at: t0, la: 23.1}}, "")
	if err := p.Handle(context.Background(), tele(spareUnit, b, t0)); err != nil {
		t.Fatal(err)
	}
	if len(st.fixes) != 1 || st.fixes[0].notice != nil || st.fixes[0].trip != nil || st.tripLookups != 0 {
		t.Fatalf("call = %+v, trip lookups %d", st.fixes, st.tripLookups)
	}
}

func TestStoreFailureWithholdsAck(t *testing.T) {
	p, st, _ := newPipe(t)
	st.failStore = true
	b := telemetryJSON(busUnit.UID, []rec{{s: 1, at: t0, la: 23.1}}, "")
	if err := p.Handle(context.Background(), tele(busUnit, b, t0)); err == nil {
		t.Fatal("a database error must withhold the PUBACK")
	}
	if _, ok := p.live.get(vehicleKey{101, 7}); ok {
		t.Fatal("live map updated for an unstored batch")
	}
}

// Refused messages are kept raw (they may carry taps or SOS) and acknowledged; logs get a location, never values.
func TestRefusedMessagesAreKept(t *testing.T) {
	cases := []struct {
		name, channel, reason, where string
		payload                      []byte
	}{
		{"schema", ChanTelemetry, rejectInvalid, "/recs/0/la",
			telemetryJSON(busUnit.UID, []rec{{s: 1, at: t0, la: 123.4}}, "")},
		{"not JSON", ChanTelemetry, rejectInvalid, "", []byte(`{"v":1,`)},
		{"tap with a lowercase uid", ChanTelemetry, rejectInvalid, "/evs/0/d/uid",
			telemetryJSON(busUnit.UID, []rec{{s: 1, at: t0, la: 23.1}},
				`,"evs":[{"s":2,"t":1795917600,"k":"TAP","d":{"uid":"04a1b2c3d4e5f6","r":"B"}}]`)},
		{"another unit's did", ChanTelemetry, rejectDIDMismatch, "/did", telemetryJSON("SB-0B0B0B", nil, "")},
		{"status schema", ChanStatus, rejectInvalid, "/online", []byte(`{"v":1,"online":"yes"}`)},
		{"status did", ChanStatus, rejectDIDMismatch, "/did", []byte(`{"v":1,"online":true,"did":"SB-0B0B0B","fw":"0.1.0","hw":"sb-r1","cfgVer":1}`)},
		{"status too big", ChanStatus, rejectTooBig, "",
			[]byte(`{"v":1,"online":true,"did":"SB-0A0A0A","fw":"0.1.0","hw":"sb-r1","cfgVer":1,"op":"` +
				strings.Repeat("x", maxStatusBytes) + `"}`)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, st, _ := newPipe(t)
			m := Message{Unit: busUnit, Channel: c.channel, Payload: c.payload, Received: t0}
			if err := p.Handle(context.Background(), m); err != nil {
				t.Fatalf("refused message must be acknowledged once kept: %v", err)
			}
			if len(st.rejects) != 1 || len(st.fixes) != 0 || len(st.statuses) != 0 {
				t.Fatalf("rejects %d, fixes %d, statuses %d", len(st.rejects), len(st.fixes), len(st.statuses))
			}
			r := st.rejects[0]
			if r.Unit != busUnit || r.Channel != c.channel || r.Reason != c.reason || r.Location != c.where ||
				string(r.Payload) != string(c.payload) || !r.Received.Equal(t0) {
				t.Fatalf("reject = %+v", r)
			}
		})
	}
}

func TestRejectStoreFailureWithholdsAck(t *testing.T) {
	p, st, _ := newPipe(t)
	st.failReject = true
	if err := p.Handle(context.Background(), tele(busUnit, []byte(`nope`), t0)); err == nil {
		t.Fatal("a refused message that wasn't kept must not be acknowledged")
	}
}

// A unit sending nonsense fills its own journal, not unit_rejects.
func TestRejectsAreCappedPerUnit(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	for i := 0; i < rejectsPerHour; i++ {
		if err := p.Handle(ctx, tele(busUnit, []byte(`nope`), t0)); err != nil {
			t.Fatalf("reject %d: %v", i, err)
		}
	}
	if err := p.Handle(ctx, tele(busUnit, []byte(`nope`), t0)); !errors.Is(err, errRejectCapped) {
		t.Fatalf("over the cap: %v", err)
	}
	if err := p.Handle(ctx, tele(otherUnit, []byte(`nope`), t0)); err != nil {
		t.Fatalf("another unit is not capped: %v", err)
	}
	clk.Advance(time.Hour + time.Second)
	if err := p.Handle(ctx, tele(busUnit, []byte(`nope`), clk.Now())); err != nil {
		t.Fatalf("after an hour: %v", err)
	}
	if len(st.rejects) != rejectsPerHour+2 {
		t.Fatalf("kept %d", len(st.rejects))
	}
}

func TestStartedTripIsCached(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		b := telemetryJSON(busUnit.UID, []rec{{s: int64(i), at: clk.Now(), la: 23.1}}, "")
		if err := p.Handle(ctx, tele(busUnit, b, clk.Now())); err != nil {
			t.Fatal(err)
		}
		clk.Advance(10 * time.Second)
	}
	if st.tripLookups != 1 {
		t.Fatalf("lookups in 30 s = %d", st.tripLookups)
	}
	st.trip = ptr(77) // the driver started the trip
	clk.Advance(tripCacheFor)
	b := telemetryJSON(busUnit.UID, []rec{{s: 9, at: clk.Now(), la: 23.2}}, "")
	if err := p.Handle(ctx, tele(busUnit, b, clk.Now())); err != nil {
		t.Fatal(err)
	}
	if st.tripLookups != 2 || *st.fixes[3].trip != 77 || *st.fixes[3].notice.TripID != 77 {
		t.Fatalf("lookups %d, call %+v", st.tripLookups, st.fixes[3])
	}
}

// A recent fix with no partition means the server is behind: the batch is not acknowledged (it stays in the unit's
// journal) and the partitions are ensured again within a minute.
func TestRecentFixWithoutPartitionWithholdsAck(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	p.ensureIfDue(ctx) // as Run does at start
	st.missingPartition = true
	b := telemetryJSON(busUnit.UID, []rec{{s: 1, at: t0, la: 23.1}}, "")
	if err := p.Handle(ctx, tele(busUnit, b, t0)); !errors.Is(err, ErrNoPartition) {
		t.Fatalf("err = %v, want ErrNoPartition", err)
	}
	if !st.mustStoreAfter.Equal(t0.Add(-mustStoreFor)) {
		t.Fatalf("mustStoreAfter = %v", st.mustStoreAfter)
	}
	if _, ok := p.live.get(vehicleKey{101, 7}); ok {
		t.Fatal("live map updated for an unstored batch")
	}
	clk.Advance(ensureRetry)
	p.tick(ctx)
	if st.ensures != 2 {
		t.Fatalf("ensures = %d, want a retry within a minute", st.ensures)
	}
}

func TestPartitionsEnsuredHourly(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	p.ensureIfDue(ctx)
	for i := 0; i < 119; i++ { // 30 s ticks up to 59.5 min
		clk.Advance(flushEvery)
		p.tick(ctx)
	}
	if st.ensures != 1 {
		t.Fatalf("ensures within the hour = %d", st.ensures)
	}
	clk.Advance(flushEvery)
	p.tick(ctx)
	if st.ensures != 2 {
		t.Fatalf("ensures after an hour = %d", st.ensures)
	}
	st.failEnsure = true
	clk.Advance(ensureEvery)
	p.tick(ctx) // fails
	clk.Advance(ensureRetry)
	p.tick(ctx) // retried a minute later
	if st.ensures != 4 {
		t.Fatalf("ensures with a failure = %d", st.ensures)
	}
}

func TestServiceDateIsIST(t *testing.T) {
	// 20:00 UTC on 28 Nov is 01:30 IST on 29 Nov.
	if got := serviceDate(time.Date(2026, 11, 28, 20, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("serviceDate = %v", got)
	}
}

func TestStatusAndPresence(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	birth := []byte(`{"v":1,"online":true,"did":"SB-0A0A0A","fw":"0.1.0","hw":"sb-r1","cfgVer":18,"csq":20}`)
	if err := p.Handle(ctx, Message{Unit: busUnit, Channel: ChanStatus, Payload: birth, Received: t0}); err != nil {
		t.Fatal(err)
	}
	if len(st.statuses) != 1 || !strings.HasSuffix(st.statuses[0], "fw=0.1.0") || len(st.notices) != 0 {
		t.Fatalf("statuses %v, notices %v (no position yet → no live notice)", st.statuses, st.notices)
	}
	b := telemetryJSON(busUnit.UID, []rec{{s: 1, at: t0, la: 23.1}}, "")
	if err := p.Handle(ctx, tele(busUnit, b, t0)); err != nil {
		t.Fatal(err)
	}

	// Disconnect: offline, with the bus's last position.
	clk.Advance(time.Minute)
	if err := p.Offline(ctx, busUnit, clk.Now()); err != nil {
		t.Fatal(err)
	}
	if len(st.offline) != 1 {
		t.Fatalf("offline = %v", st.offline)
	}
	if n := st.notices[len(st.notices)-1]; n.Online || n.Lat != 23.1 {
		t.Fatalf("offline notice = %+v", n)
	}
	if got, _ := p.live.get(vehicleKey{101, 7}); got.Online {
		t.Fatal("live map still online")
	}

	// Reconnect: the birth flips it back online.
	clk.Advance(time.Minute)
	if err := p.Handle(ctx, Message{Unit: busUnit, Channel: ChanStatus, Payload: birth, Received: clk.Now()}); err != nil {
		t.Fatal(err)
	}
	if n := st.notices[len(st.notices)-1]; !n.Online {
		t.Fatalf("online notice = %+v", n)
	}

	// A disconnect seen late (the unit was heard after it) changes nothing.
	if err := p.Offline(ctx, busUnit, clk.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(st.offline) != 1 {
		t.Fatal("a stale disconnect marked the reconnected unit offline")
	}

	// The unit saying online:false itself is the same as a disconnect.
	clk.Advance(time.Minute)
	if err := p.Handle(ctx, Message{Unit: busUnit, Channel: ChanStatus, Payload: []byte(`{"v":1,"online":false}`),
		Received: clk.Now()}); err != nil {
		t.Fatal(err)
	}
	if len(st.offline) != 2 {
		t.Fatalf("offline = %d", len(st.offline))
	}
}

// The offline sweep turns off what the database turned off: the live map follows for the same unit and fix (so the
// unit's next fix or status turns the bus on again), never for a newer fix not flushed yet.
func TestSweepOfflineFollowsTheDatabase(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	for _, u := range []Unit{busUnit, otherUnit} {
		if err := p.Handle(ctx, tele(u, telemetryJSON(u.UID, []rec{{s: 1, at: t0, la: 23.1}}, ""), t0)); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.flush(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ := p.live.get(vehicleKey{101, 7})
	b, _ := p.live.get(vehicleKey{202, 9})
	a.Online, b.Online = false, false
	b.At-- // the database's row for B's bus is older than the map's
	st.sweepOff = []live.Notice{a, b}
	if err := p.SweepOffline(ctx, []int64{42}); err != nil {
		t.Fatal(err)
	}
	if len(st.swept) != 1 || len(st.swept[0]) != 1 || st.swept[0][0] != 42 {
		t.Fatalf("swept = %v", st.swept)
	}
	if got, _ := p.live.get(vehicleKey{101, 7}); got.Online {
		t.Fatal("live map still online after the sweep")
	}
	if got, _ := p.live.get(vehicleKey{202, 9}); !got.Online {
		t.Fatal("a newer fix in the map was turned off")
	}
	if rows := p.live.takeDirty(); len(rows) != 0 {
		t.Fatalf("swept rows marked dirty: %+v", rows) // already written by the sweep
	}
	// The unit's next fix turns its bus back on.
	clk.Advance(time.Minute)
	if err := p.Handle(ctx, tele(busUnit, telemetryJSON(busUnit.UID, []rec{{s: 2, at: clk.Now(), la: 23.2}}, ""),
		clk.Now())); err != nil {
		t.Fatal(err)
	}
	if n := st.notices[len(st.notices)-1]; !n.Online || n.VehicleID != 7 {
		t.Fatalf("notice after the next fix = %+v", n)
	}
	st.failFlush = true
	if err := p.SweepOffline(ctx, nil); err == nil {
		t.Fatal("store error not returned")
	}
}

// A unit reallocated since it connected: the store put its fixes where bus_units says now, and the live map of its
// old bus is not moved.
func TestTelemetryOfMovedUnitLeavesLiveMapAlone(t *testing.T) {
	p, st, _ := newPipe(t)
	st.moved = true
	b := telemetryJSON(busUnit.UID, []rec{{s: 1, at: t0, la: 23.1}}, "")
	if err := p.Handle(context.Background(), tele(busUnit, b, t0)); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.live.get(vehicleKey{101, 7}); ok || p.stats.unitMoved.Load() != 1 {
		t.Fatalf("live map updated for a moved unit (moved %d)", p.stats.unitMoved.Load())
	}
}

func TestStatusForMovedUnitIsDropped(t *testing.T) {
	p, st, _ := newPipe(t)
	st.moved = true
	m := Message{Unit: busUnit, Channel: ChanStatus, Payload: []byte(`{"v":1,"online":true,"did":"SB-0A0A0A","fw":"0.1.0","hw":"sb-r1","cfgVer":1}`),
		Received: t0}
	if err := p.Handle(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if p.stats.unitMoved.Load() != 1 {
		t.Fatal("not counted")
	}
}

func TestFlushWritesChangedBusesAndRetries(t *testing.T) {
	p, st, _ := newPipe(t)
	ctx := context.Background()
	for _, u := range []Unit{busUnit, otherUnit} {
		if err := p.Handle(ctx, tele(u, telemetryJSON(u.UID, []rec{{s: 1, at: t0, la: 23.1}}, ""), t0)); err != nil {
			t.Fatal(err)
		}
	}
	st.failFlush = true
	if err := p.flush(ctx); err == nil {
		t.Fatal("flush error not returned")
	}
	st.failFlush = false
	if err := p.flush(ctx); err != nil {
		t.Fatal(err)
	}
	if len(st.flushes) != 1 || len(st.flushes[0]) != 2 || len(st.seen[0]) != 2 {
		t.Fatalf("flushes %+v, seen %+v", st.flushes, st.seen)
	}
	// Nothing changed since: no write at all.
	if err := p.flush(ctx); err != nil || len(st.flushes) != 1 {
		t.Fatalf("idle flush wrote: %v %d", err, len(st.flushes))
	}
}

// The NOTIFY payload stays small and has the short keys M4.1 decodes.
func TestNoticeJSON(t *testing.T) {
	n := live.Notice{TenantID: 101, VehicleID: 7, UnitID: 1, TripID: ptr(55), At: t0.Unix(), Lat: 23.04021,
		Lon: 72.51033, SpeedKmh: new(28.5), Heading: new(91), Online: true}
	b, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"tn":101,"vh":7,"un":1,"tr":55,"at":1795917600,"la":23.04021,"lo":72.51033,"sp":28.5,"hd":91,"on":true}`
	if string(b) != want {
		t.Fatalf("got %s", b)
	}
}

func evsJSON(kinds ...string) string {
	d := map[string]string{
		"TAP":        `{"uid":"04A1B2C3D4E5F6","r":"B","trip":55,"ph":1}`,
		"SOS":        `{"src":"btn1"}`,
		"SOS_CLEAR":  `{"by":"key"}`,
		"TRIP_START": `{"trip":55,"by":"cmd"}`,
		"TRIP_END":   `{"trip":55,"by":"btn"}`,
		"GPS_LOST":   `{}`,
		"DOOR":       `{"uid":"E2801160600002084A1B2C3D","r":"I","trip":55}`,
		"SCAN":       `{"id":3,"why":"stop","pv":2,"in":["E2801160600002084A1B2C3D"],"out":[],"n":1}`,
		"STOPPED":    `{"trip":55}`,
		"MOVING":     `{}`,
	}
	parts := make([]string, len(kinds))
	for i, k := range kinds {
		parts[i] = fmt.Sprintf(`{"s":%d,"t":%d,"k":%q,"d":%s}`, 100+i, t0.Unix(), k, d[k])
	}
	return `,"evs":[` + strings.Join(parts, ",") + `]`
}

// Every event is handed to StoreEvents with the connection's unit (never the topic's school), after the batch's
// fixes; the store decides what each one is. Two schools.
func TestEventsAreStoredWithTheirBatch(t *testing.T) {
	for _, u := range []Unit{busUnit, otherUnit} {
		t.Run(u.UID, func(t *testing.T) {
			p, st, _ := newPipe(t)
			kinds := append(slices.Clone(protocol.SchoolKinds), "GPS_LOST")
			payload := telemetryJSON(u.UID, []rec{{s: 1, at: t0, la: 23.1}}, evsJSON(kinds...))
			if err := p.Handle(context.Background(), tele(u, payload, t0)); err != nil {
				t.Fatal(err)
			}
			if len(st.fixes) != 1 || len(st.events) != 1 || len(st.rejects) != 0 {
				t.Fatalf("fixes %d, event batches %d, rejects %d", len(st.fixes), len(st.events), len(st.rejects))
			}
			c := st.events[0]
			if c.unit != u || len(c.evs) != len(kinds) || !c.received.Equal(t0) {
				t.Fatalf("events call = %+v", c)
			}
			tap := c.evs[0]
			if tap.Kind != "TAP" || tap.Seq != 100 || !tap.At.Equal(t0) ||
				string(tap.D) != `{"uid":"04A1B2C3D4E5F6","r":"B","trip":55,"ph":1}` {
				t.Fatalf("tap = %+v", tap)
			}
			if c.evs[len(kinds)-1].Kind != "GPS_LOST" || string(c.evs[len(kinds)-1].D) != `{}` {
				t.Fatalf("other kinds are stored too: %+v", c.evs[len(kinds)-1])
			}
			if _, ok := p.seen[u.ID]; !ok {
				t.Fatal("heard")
			}
		})
	}
}

func TestEventDetails(t *testing.T) {
	p, st, _ := newPipe(t)
	// no d, no fix (0,0), a time well ahead of the server (clock fault: received time), numbers as 41.0
	evs := fmt.Sprintf(`,"evs":[{"s":7.0,"t":%d,"k":"SOS","la":0,"lo":0},{"s":8,"t":%d,"k":"TAP","la":23.5,"lo":72.5,`+
		`"d":{"uid":"0BADCAFE","r":"U"}}]`, t0.Add(time.Hour).Unix(), t0.Add(-time.Minute).Unix())
	if err := p.Handle(context.Background(), tele(busUnit, telemetryJSON(busUnit.UID, nil, evs), t0)); err != nil {
		t.Fatal(err)
	}
	got := st.events[0].evs
	if got[0].Seq != 7 || !got[0].At.Equal(t0) || got[0].Lat != nil || string(got[0].D) != `{}` {
		t.Fatalf("sos = %+v", got[0])
	}
	if got[1].Seq != 8 || !got[1].At.Equal(t0.Add(-time.Minute)) || *got[1].Lat != 23.5 || *got[1].Lon != 72.5 {
		t.Fatalf("tap = %+v", got[1])
	}
}

func TestEventStoreFailureWithholdsAck(t *testing.T) {
	p, st, _ := newPipe(t)
	st.failEvents = true
	payload := telemetryJSON(busUnit.UID, []rec{{s: 1, at: t0, la: 23.1}}, evsJSON("SOS"))
	if err := p.Handle(context.Background(), tele(busUnit, payload, t0)); err == nil {
		t.Fatal("an SOS that wasn't stored must not be acknowledged")
	}
}

func TestPhotos(t *testing.T) {
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 100)...)
	photo := func(u Unit, b []byte) Message {
		return Message{Unit: u, Channel: ChanPhoto, PhotoSeq: 502, Payload: b, Received: t0}
	}
	p, st, _ := newPipe(t)
	ctx := context.Background()
	for _, u := range []Unit{busUnit, otherUnit} {
		if err := p.Handle(ctx, photo(u, jpeg)); err != nil {
			t.Fatal(err)
		}
	}
	if len(st.photos) != 2 || st.photos[0].unit != busUnit || st.photos[1].unit != otherUnit ||
		st.photos[0].seq != 502 || !st.photos[0].received.Equal(t0) {
		t.Fatalf("photos = %+v", st.photos)
	}
	for name, b := range map[string][]byte{"empty": nil, "not a jpeg": []byte("GIF89a"),
		"too big": append([]byte{0xFF, 0xD8, 0xFF}, make([]byte, maxPhotoBytes)...)} {
		if err := p.Handle(ctx, photo(busUnit, b)); err != nil {
			t.Fatalf("%s: dropped, but acknowledged: %v", name, err)
		}
	}
	if len(st.photos) != 2 || p.stats.badPhoto.Load() != 3 {
		t.Fatalf("bad photos stored: %d, counted %d", len(st.photos), p.stats.badPhoto.Load())
	}
	st.failPhoto = true
	if err := p.Handle(ctx, photo(busUnit, jpeg)); err == nil {
		t.Fatal("a photo that wasn't stored must not be acknowledged")
	}
}

// Replay feeds parked/invalid rows through the live path as replays: no trip stamp or live notice (they are old),
// marked once stored; a row still refused is left alone (not kept a second time); a failure stops the pass and the
// next tick tries again; a finished pass doesn't run again.
func TestReplay(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	st.trip = ptr(55)
	old := t0.Add(-24 * time.Hour)
	st.replay = []ReplayRow{
		{ID: 1, Unit: busUnit, Received: old,
			Payload: telemetryJSON(busUnit.UID, []rec{{s: 1, at: old, la: 23.1}}, evsJSON("TAP"))},
		{ID: 2, Unit: otherUnit, Received: old, Payload: []byte(`{"v":1,"did":"SB-0B0B0B","recs":"nope"}`)},
		{ID: 3, Unit: otherUnit, Received: old,
			Payload: telemetryJSON(otherUnit.UID, nil, evsJSON("SOS"))},
	}
	st.failMark = true
	p.tick(ctx)
	if len(st.marked) != 0 || p.replayed {
		t.Fatal("a failed pass is not done")
	}
	st.failMark = false
	clk.Advance(flushEvery)
	p.tick(ctx)
	if !p.replayed || len(st.marked) != 2 || st.marked[0] != 1 || st.marked[1] != 3 {
		t.Fatalf("marked %v", st.marked)
	}
	if len(st.rejects) != 0 {
		t.Fatal("a row still refused is not kept again")
	}
	if st.tripLookups != 0 || len(st.notices) != 0 {
		t.Fatalf("replayed fixes: trip lookups %d, notices %d", st.tripLookups, len(st.notices))
	}
	last := st.fixes[len(st.fixes)-1]
	if last.trip != nil || last.unit != busUnit {
		t.Fatalf("replayed fixes = %+v", last)
	}
	if !st.mustStoreAfter.Equal(clk.Now().Add(-mustStoreFor)) {
		t.Fatal("replayed fixes: the 48 h window counts from now, not from when the row was parked")
	}
	if st.events[len(st.events)-1].unit != otherUnit {
		t.Fatal("events keep the row's unit")
	}
	n := st.replayCalls
	p.tick(ctx)
	if st.replayCalls != n {
		t.Fatal("replay runs once")
	}
}

func TestReplayPages(t *testing.T) {
	p, st, _ := newPipe(t)
	for i := range replayBatch + 5 {
		st.replay = append(st.replay, ReplayRow{ID: int64(i + 1), Unit: busUnit, Received: t0,
			Payload: telemetryJSON(busUnit.UID, nil, evsJSON("TAP"))})
	}
	if err := p.Replay(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(st.marked) != replayBatch+5 || st.replayCalls != 2 {
		t.Fatalf("marked %d in %d calls", len(st.marked), st.replayCalls)
	}
}

// A tap or SOS from before the unit's allocation (a previous school's journal, a clock fault) isn't this school's,
// but it is never lost: the batch is kept raw (before_allocation) and acknowledged. A replayed row isn't kept twice.
func TestTapBeforeAllocationIsKeptRaw(t *testing.T) {
	p, st, _ := newPipe(t)
	st.keepRaw = true
	payload := telemetryJSON(busUnit.UID, nil, evsJSON("TAP"))
	if err := p.Handle(context.Background(), tele(busUnit, payload, t0)); err != nil {
		t.Fatal(err)
	}
	if len(st.rejects) != 1 || st.rejects[0].Reason != rejectBeforeAllocation || string(st.rejects[0].Payload) != string(payload) {
		t.Fatalf("rejects = %+v", st.rejects)
	}
	st.replay = []ReplayRow{{ID: 1, Unit: busUnit, Received: t0, Payload: payload}}
	if err := p.Replay(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(st.rejects) != 1 {
		t.Fatal("replay kept the batch again")
	}
}

func TestPhotosAreCappedPerUnit(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 1}
	photo := func(u Unit, seq uint64) Message {
		return Message{Unit: u, Channel: ChanPhoto, PhotoSeq: seq, Payload: jpeg, Received: clk.Now()}
	}
	for i := range photosPerHour {
		if err := p.Handle(ctx, photo(busUnit, uint64(i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Handle(ctx, photo(busUnit, 9999)); !errors.Is(err, errRejectCapped) {
		t.Fatalf("over the cap: %v", err)
	}
	if err := p.Handle(ctx, photo(otherUnit, 1)); err != nil {
		t.Fatalf("another unit: %v", err)
	}
	clk.Advance(time.Hour + time.Second)
	if err := p.Handle(ctx, photo(busUnit, 9999)); err != nil {
		t.Fatalf("after an hour: %v", err)
	}
	if len(st.photos) != photosPerHour+2 {
		t.Fatalf("stored %d", len(st.photos))
	}
}

func (f *fakePipeStore) AckCommand(_ context.Context, u Unit, id int64, ok bool, result []byte, _ time.Time) (bool,
	error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acks = append(f.acks, ackCall{unit: u.ID, id: id, ok: ok, result: string(result)})
	return id != 404, nil
}

type ackCall struct {
	unit, id int64
	ok       bool
	result   string
}

func TestPipelineAck(t *testing.T) {
	ctx := context.Background()
	p, st, clk := newPipe(t)
	send := func(payload string) error {
		return p.Handle(ctx, Message{Unit: busUnit, Channel: ChanAck, Payload: []byte(payload), Received: clk.Now()})
	}
	for _, payload := range []string{
		`{"v":1,"id":"c7","ok":true,"t":1764900000}`,
		`{"v":1,"id":"c8","ok":false,"t":1764900000,"err":"no trip"}`,
		`{"v":1,"id":"c404","ok":true,"t":1764900000}`,     // not this unit's open command: ignored
		`{"v":1,"id":"PV-cmd-1","ok":true,"t":1764900000}`, // not ours at all: never reaches the store
	} {
		if err := send(payload); err != nil {
			t.Fatalf("%s: %v", payload, err)
		}
	}
	if len(st.acks) != 3 || st.acks[0].id != 7 || !st.acks[0].ok || st.acks[1].id != 8 || st.acks[1].ok ||
		st.acks[0].unit != busUnit.ID || !strings.Contains(st.acks[1].result, "no trip") {
		t.Fatalf("acks %+v", st.acks)
	}
	if p.stats.ackUnknown.Load() != 2 {
		t.Errorf("unknown acks %d", p.stats.ackUnknown.Load())
	}

	big := `{"v":1,"id":"c9","ok":false,"t":1,"err":"` + strings.Repeat("x", maxAckResult) + `"}`
	if err := send(big); err != nil {
		t.Fatal(err)
	}
	if r := st.acks[len(st.acks)-1].result; len(r) > 100 || strings.Contains(r, "xxx") {
		t.Errorf("oversized ack stored as %q", r)
	}

	if err := send(`{"v":1,"ok":true}`); err != nil { // invalid: kept raw, acknowledged
		t.Fatal(err)
	}
	if len(st.rejects) != 1 || st.rejects[0].Channel != ChanAck {
		t.Errorf("rejects %+v", st.rejects)
	}
}

// Stop detection (M4.2b): the running trip's stops are loaded once, a stop's arrival/departure go with the fixes in
// one StoreFixes call, and a batch that fails to store doesn't move the detector on (its resend finds the arrival
// again).
func TestStopVisitsGoWithTheFixes(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	st.trip = ptr(55)
	st.tripStops = &TripStopsState{Found: true, StartedAt: t0.Add(-time.Hour),
		Stops: []StopGeo{{ID: 70, Lat: 23.04, Lon: 72.51, RadiusM: 60}}}
	at := clk.Now()
	b := telemetryJSON(busUnit.UID, []rec{{s: 1, at: at, la: 23.04}}, "")
	st.failStore = true
	if err := p.Handle(ctx, tele(busUnit, b, at)); err == nil {
		t.Fatal("store failure acknowledged")
	}
	st.failStore = false
	if err := p.Handle(ctx, tele(busUnit, b, at)); err != nil {
		t.Fatal(err)
	}
	if len(st.visits) != 1 || st.visits[0].StopID != 70 || st.visits[0].ArrivedAt == nil ||
		!st.visits[0].ArrivedAt.Equal(at) || st.visits[0].DepartedAt != nil {
		t.Fatalf("visits after resend %+v", st.visits)
	}
	clk.Advance(10 * time.Second)
	b = telemetryJSON(busUnit.UID, []rec{{s: 2, at: clk.Now(), la: 23.042}}, "") // ~220 m north: gone
	if err := p.Handle(ctx, tele(busUnit, b, clk.Now())); err != nil {
		t.Fatal(err)
	}
	if len(st.visits) != 2 || st.visits[1].DepartedAt == nil || st.visits[1].ArrivedAt != nil {
		t.Fatalf("visits %+v", st.visits)
	}
	if st.stopLoads != 1 {
		t.Fatalf("stop loads %d", st.stopLoads)
	}
	// A unit with no running trip detects nothing.
	st.trip = nil
	clk.Advance(tripCacheFor)
	b = telemetryJSON(busUnit.UID, []rec{{s: 3, at: clk.Now(), la: 23.04}}, "")
	if err := p.Handle(ctx, tele(busUnit, b, clk.Now())); err != nil {
		t.Fatal(err)
	}
	if len(st.visits) != 2 || st.stopLoads != 1 {
		t.Fatalf("no trip: visits %+v loads %d", st.visits, st.stopLoads)
	}
}

// A batch whose TRIP_START the server took drops the bus's cached trip: the next batch's fixes take the trip at once.
func TestUnitTripStartRefreshesTheTrip(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	b := telemetryJSON(busUnit.UID, []rec{{s: 1, at: clk.Now(), la: 23.1}}, "")
	if err := p.Handle(ctx, tele(busUnit, b, clk.Now())); err != nil {
		t.Fatal(err)
	}
	st.trip, st.tripsBy = ptr(88), 1
	clk.Advance(time.Second)
	ev := fmt.Sprintf(`,"evs":[{"s":3,"t":%d,"k":"TRIP_START","d":{"trip":88,"by":"btn"}}]`, clk.Now().Unix())
	b = telemetryJSON(busUnit.UID, []rec{{s: 2, at: clk.Now(), la: 23.1}}, ev)
	if err := p.Handle(ctx, tele(busUnit, b, clk.Now())); err != nil {
		t.Fatal(err)
	}
	st.tripsBy = 0
	clk.Advance(time.Second) // well within tripCacheFor
	b = telemetryJSON(busUnit.UID, []rec{{s: 4, at: clk.Now(), la: 23.1}}, "")
	if err := p.Handle(ctx, tele(busUnit, b, clk.Now())); err != nil {
		t.Fatal(err)
	}
	if st.tripLookups != 2 || st.fixes[2].trip == nil || *st.fixes[2].trip != 88 {
		t.Fatalf("lookups %d, last call trip %v", st.tripLookups, st.fixes[2].trip)
	}
}

// A running trip whose stops aren't found (not visible yet, or ended) isn't cached as stop-less: the next batch looks
// again.
func TestStopsLookedUpAgainWhenMissing(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	st.trip = ptr(56)
	for i := 0; i < 2; i++ {
		b := telemetryJSON(busUnit.UID, []rec{{s: int64(i + 1), at: clk.Now(), la: 23.04}}, "")
		if err := p.Handle(ctx, tele(busUnit, b, clk.Now())); err != nil {
			t.Fatal(err)
		}
		clk.Advance(10 * time.Second)
	}
	if st.stopLoads != 2 || len(st.visits) != 0 {
		t.Fatalf("loads %d visits %+v", st.stopLoads, st.visits)
	}
	st.tripStops = &TripStopsState{Found: true, StartedAt: t0.Add(-time.Hour),
		Stops: []StopGeo{{ID: 70, Lat: 23.04, Lon: 72.51, RadiusM: 60}}}
	b := telemetryJSON(busUnit.UID, []rec{{s: 3, at: clk.Now(), la: 23.04}}, "")
	if err := p.Handle(ctx, tele(busUnit, b, clk.Now())); err != nil {
		t.Fatal(err)
	}
	if st.stopLoads != 3 || len(st.visits) != 1 || st.visits[0].StopID != 70 {
		t.Fatalf("loads %d visits %+v", st.stopLoads, st.visits)
	}
}

// Alerts from fixes (M4.3a): the bus's episodes advance only once a batch is stored, the speed limit is cached, and a
// deviation episode ends when the bus's trip changes.
func TestPipelineAlertEpisodes(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	st.trip = ptr(55)
	st.shape = &TripShape{Found: true, Started: clk.Now().Add(-time.Hour),
		Path: []maps.Point{{Lat: 23.1, Lon: 72.40}, {Lat: 23.1, Lon: 72.60}}}
	seq := int64(0)
	send := func(la, sp float64) error {
		seq++
		b := telemetryJSON(busUnit.UID, []rec{{s: seq, at: clk.Now(), la: la, sp: sp}}, "")
		err := p.Handle(ctx, tele(busUnit, b, clk.Now()))
		clk.Advance(30 * time.Second)
		return err
	}
	kinds := func() []string {
		var out []string
		for _, a := range st.alerts {
			k := a.Kind
			if a.Raise {
				k = "raise " + k
			} else if _, ok := a.Details["ended_at"]; ok {
				k = "end " + k
			}
			out = append(out, k)
		}
		return out
	}
	// Over the limit (40) and 1.1 km off the route: overspeed after 30 s, deviation after 2 min.
	for i := 0; i < 5; i++ {
		if err := send(23.11, 60); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"raise overspeed", "overspeed", "overspeed", "raise route_deviation", "overspeed"}
	if got := kinds(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ops %v, want %v", got, want)
	}
	loads := st.watchLoads // 1 open overspeed + 1 limit + 1 shape + 1 open deviation
	if loads != 4 {
		t.Fatalf("watch loads %d", loads)
	}
	// A failed store doesn't advance the episodes: the retry raises nothing twice, and nothing is lost.
	st.failStore = true
	if err := send(23.11, 60); err == nil {
		t.Fatal("no error")
	}
	st.failStore = false
	n := len(st.alerts)
	clk.Advance(-30 * time.Second)
	seq--
	if err := send(23.11, 60); err != nil {
		t.Fatal(err)
	}
	if got := kinds()[n:]; strings.Join(got, ",") != "overspeed,route_deviation" {
		t.Fatalf("after retry %v", got)
	}
	// The trip ends: the deviation episode ends with it; overspeed goes on.
	st.trip = nil
	clk.Advance(tripCacheFor)
	n = len(st.alerts)
	if err := send(23.11, 60); err != nil {
		t.Fatal(err)
	}
	if got := kinds()[n:]; strings.Join(got, ",") != "end route_deviation,overspeed" {
		t.Fatalf("trip ended %v", got)
	}
	if st.watchLoads != loads { // no trip: no route to load; the limit is cached for 5 min
		t.Fatalf("watch loads %d", st.watchLoads)
	}
	clk.Advance(speedLimitFor)
	if err := send(23.11, 60); err != nil {
		t.Fatal(err)
	}
	if st.watchLoads != loads+1 {
		t.Fatalf("limit not refreshed: watch loads %d", st.watchLoads)
	}
}

// M8R.12: a Rev R unit sends no fixes; any message (ack, telemetry with events only) turns it online — once, not on
// every message — after a start, a disconnect or a sweep. A message received before the disconnect, a replayed batch
// and a failed write don't; the next message retries the write.
func TestFixlessUnitPresence(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	ack := func() error {
		return p.Handle(ctx, Message{Unit: busUnit, Channel: ChanAck, Received: clk.Now(),
			Payload: []byte(`{"v":1,"id":"c404","ok":true,"t":1764900000}`)})
	}
	evs := func(s int, at time.Time) []byte {
		return []byte(fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.2.0","bt":%d,"recs":[],"evs":[{"s":%d,"t":%d,"k":"IGN_OFF"}]}`,
			busUnit.UID, at.Unix(), s, at.Unix()))
	}
	want := func(n int, why string) {
		t.Helper()
		if len(st.onlines) != n {
			t.Fatalf("%s: MarkOnline calls = %+v, want %d", why, st.onlines, n)
		}
	}

	// After a start nothing is known: the first message (an ack) marks it online, the next doesn't write again.
	if err := ack(); err != nil {
		t.Fatal(err)
	}
	want(1, "first message")
	if st.onlines[0].unit != busUnit.ID || !st.onlines[0].at.Equal(t0) {
		t.Fatalf("online call = %+v", st.onlines[0])
	}
	if err := p.Handle(ctx, tele(busUnit, evs(1, clk.Now()), clk.Now())); err != nil {
		t.Fatal(err)
	}
	want(1, "already online")
	if len(st.events) != 1 || len(st.rejects) != 0 {
		t.Fatalf("events %d, rejects %d: the event-only batch must be stored", len(st.events), len(st.rejects))
	}
	if len(st.notices) != 0 {
		t.Fatalf("notices %v: the bus has no position, nothing for the live map", st.notices)
	}

	// Disconnect; a batch received before it but handled after it doesn't turn it back on; one after it does.
	clk.Advance(time.Minute)
	off := clk.Now()
	if err := p.Offline(ctx, busUnit, off); err != nil {
		t.Fatal(err)
	}
	if err := p.Handle(ctx, tele(busUnit, evs(2, off), off.Add(-time.Second))); err != nil {
		t.Fatal(err)
	}
	want(1, "message from before the disconnect")
	clk.Advance(time.Minute)
	if err := p.Handle(ctx, tele(busUnit, evs(3, clk.Now()), clk.Now())); err != nil {
		t.Fatal(err)
	}
	want(2, "telemetry with events only after the disconnect")

	// The sweep found it not connected: a replayed batch says nothing; the next live message turns it on.
	st.sweepUnits = []int64{busUnit.ID}
	clk.Advance(time.Minute)
	if err := p.SweepOffline(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.batch(ctx, tele(busUnit, evs(4, clk.Now()), clk.Now().Add(time.Second)), true); err != nil {
		t.Fatal(err)
	}
	want(2, "replayed batch")
	clk.Advance(time.Minute)
	st.failOnline = true
	if err := ack(); err != nil {
		t.Fatalf("a failed online write failed the message: %v", err)
	}
	st.failOnline = false
	if err := ack(); err != nil {
		t.Fatal(err)
	}
	want(3, "after the sweep (the failed write retried)")
}

// A bus that has a position (Rev B, later the vendor feed) follows too: any message after a disconnect sends the
// online notice with the last position.
func TestAnyMessageTurnsTheBusBackOn(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	if err := p.Handle(ctx, tele(busUnit, telemetryJSON(busUnit.UID, []rec{{s: 1, at: t0, la: 23.1}}, ""), t0)); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Minute)
	if err := p.Offline(ctx, busUnit, clk.Now()); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Minute)
	if err := p.Handle(ctx, Message{Unit: busUnit, Channel: ChanAck, Received: clk.Now(),
		Payload: []byte(`{"v":1,"id":"c404","ok":true,"t":1764900000}`)}); err != nil {
		t.Fatal(err)
	}
	if n := st.notices[len(st.notices)-1]; !n.Online || n.Lat != 23.1 {
		t.Fatalf("notice after the ack = %+v", n)
	}
	if got, _ := p.live.get(vehicleKey{101, 7}); !got.Online {
		t.Fatal("live map still offline")
	}
}
