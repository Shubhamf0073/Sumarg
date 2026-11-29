package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/live"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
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
	noPartition int
	failStore   bool
	failFlush   bool
	failReject  bool
	moved       bool // SaveStatus / MarkOffline find no allocated/installed row

	mustStoreAfter   time.Time
	missingPartition bool // StoreFixes: a recent fix has no partition
	ensures          int
	failEnsure       bool
}

func (f *fakePipeStore) note(n *live.Notice) {
	if n != nil {
		f.notices = append(f.notices, *n)
	}
}

func (f *fakePipeStore) StoreFixes(_ context.Context, u Unit, trip *int64, fixes []Fix, mustStoreAfter time.Time,
	n *live.Notice) (FixResult, error) {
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
	if f.moved {
		return FixResult{NoPartition: f.noPartition, Moved: true}, nil
	}
	f.note(n)
	return FixResult{NoPartition: f.noPartition, Notified: n != nil}, nil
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
}

// telemetryJSON builds a batch for uid; extra is spliced in as more top-level members (e.g. evs).
func telemetryJSON(uid string, recs []rec, extra string) []byte {
	parts := make([]string, len(recs))
	for i, r := range recs {
		if r.noFix {
			parts[i] = fmt.Sprintf(`{"s":%d,"t":%d,"tq":1,"ig":1}`, r.s, r.at.Unix())
			continue
		}
		parts[i] = fmt.Sprintf(`{"s":%d,"t":%d,"la":%v,"lo":72.51,"sp":30.5,"hd":90.0,"sa":11,"hp":0.8,"ig":1}`,
			r.s, r.at.Unix(), r.la)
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
	}
	parts := make([]string, len(kinds))
	for i, k := range kinds {
		parts[i] = fmt.Sprintf(`{"s":%d,"t":%d,"k":%q,"d":%s}`, 100+i, t0.Unix(), k, d[k])
	}
	return `,"evs":[` + strings.Join(parts, ",") + `]`
}

// Until M3.4 stores events, a valid batch holding a tap, SOS or trip boundary is kept whole in unit_rejects and
// acknowledged: never acknowledged and dropped (invariant 5). Its positions wait with it.
func TestSchoolEventsAreParkedWhole(t *testing.T) {
	for _, k := range protocol.SchoolKinds {
		for _, u := range []Unit{busUnit, otherUnit} { // two schools
			t.Run(k+"/"+u.UID, func(t *testing.T) {
				p, st, _ := newPipe(t)
				payload := telemetryJSON(u.UID, []rec{{s: 1, at: t0, la: 23.1}}, evsJSON("GPS_LOST", k))
				if err := p.Handle(context.Background(), tele(u, payload, t0)); err != nil {
					t.Fatalf("parked batch must be acknowledged: %v", err)
				}
				if len(st.fixes) != 0 || len(st.rejects) != 1 {
					t.Fatalf("fixes %d, rejects %d", len(st.fixes), len(st.rejects))
				}
				r := st.rejects[0]
				if r.Unit != u || r.Reason != rejectPendingEvents || r.Channel != ChanTelemetry || r.Location != "" ||
					string(r.Payload) != string(payload) {
					t.Fatalf("reject = %+v", r)
				}
				if _, ok := p.seen[u.ID]; !ok {
					t.Fatal("a parked batch still means the unit was heard")
				}
			})
		}
	}
}

func TestOtherEventsStillStoreFixes(t *testing.T) {
	p, st, _ := newPipe(t)
	payload := telemetryJSON(busUnit.UID, []rec{{s: 1, at: t0, la: 23.1}}, evsJSON("GPS_LOST"))
	if err := p.Handle(context.Background(), tele(busUnit, payload, t0)); err != nil {
		t.Fatal(err)
	}
	if len(st.fixes) != 1 || len(st.rejects) != 0 {
		t.Fatalf("fixes %d, rejects %d", len(st.fixes), len(st.rejects))
	}
}

func TestParkStoreFailureWithholdsAck(t *testing.T) {
	p, st, _ := newPipe(t)
	st.failReject = true
	payload := telemetryJSON(busUnit.UID, nil, evsJSON("SOS"))
	if err := p.Handle(context.Background(), tele(busUnit, payload, t0)); err == nil {
		t.Fatal("an SOS that wasn't kept must not be acknowledged")
	}
}

// Parked batches are good messages: they don't use up the refused-message cap, and have a larger one of their own.
func TestParkedBatchesHaveTheirOwnCap(t *testing.T) {
	p, st, clk := newPipe(t)
	ctx := context.Background()
	tap := telemetryJSON(busUnit.UID, nil, evsJSON("TAP"))
	for i := 0; i < parkedPerHour; i++ {
		if err := p.Handle(ctx, tele(busUnit, tap, t0)); err != nil {
			t.Fatalf("parked %d: %v", i, err)
		}
	}
	if err := p.Handle(ctx, tele(busUnit, tap, t0)); !errors.Is(err, errRejectCapped) {
		t.Fatalf("over the cap: %v", err)
	}
	if err := p.Handle(ctx, tele(busUnit, []byte(`nope`), t0)); err != nil {
		t.Fatalf("refused-message cap untouched by parking: %v", err)
	}
	if err := p.Handle(ctx, tele(otherUnit, tap, t0)); err != nil {
		t.Fatalf("another unit is not capped: %v", err)
	}
	clk.Advance(time.Hour + time.Second)
	if err := p.Handle(ctx, tele(busUnit, tap, clk.Now())); err != nil {
		t.Fatalf("after an hour: %v", err)
	}
	if len(st.rejects) != parkedPerHour+3 {
		t.Fatalf("kept %d", len(st.rejects))
	}
}
