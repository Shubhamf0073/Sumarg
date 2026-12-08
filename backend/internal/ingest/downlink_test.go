package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

type fakeDownStore struct {
	mu       sync.Mutex
	units    []UnitConfigInput
	vers     map[int64]int32
	hashes   map[int64][]byte
	queued   []QueuedCommand
	sent     []int64
	asked    [][]int64
	expired  int
	failLoad bool
}

func (f *fakeDownStore) LoadConfigs(context.Context, time.Time) ([]UnitConfigInput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failLoad {
		return nil, errors.New("db down")
	}
	out := slices.Clone(f.units)
	for i := range out {
		out[i].CfgVer, out[i].CfgHash = f.vers[out[i].UnitID], f.hashes[out[i].UnitID]
	}
	return out, nil
}

func (f *fakeDownStore) SetConfigVersion(_ context.Context, in UnitConfigInput, hash []byte) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !bytes.Equal(f.hashes[in.UnitID], hash) {
		f.vers[in.UnitID]++
		f.hashes[in.UnitID] = hash
	}
	return f.vers[in.UnitID], nil
}

func (f *fakeDownStore) ExpireCommands(context.Context, time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expired++
	return 0, nil
}

func (f *fakeDownStore) QueuedCommands(_ context.Context, ids []int64) ([]QueuedCommand, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, slices.Sorted(slices.Values(ids)))
	var out []QueuedCommand
	for _, c := range f.queued {
		if slices.Contains(ids, c.UnitID) && !slices.Contains(f.sent, c.ID) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeDownStore) MarkCommandSent(_ context.Context, id int64, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, id)
	return nil
}

type pub struct {
	topic   string
	payload string
	retain  bool
}

type fakeNet struct {
	open     []downConn
	pubs     []pub
	retained map[string]string // the broker's retained store
	dropped  []int64
}

func (n *fakeNet) conns() []downConn { return slices.Clone(n.open) }

func (n *fakeNet) publish(topic string, payload []byte, retain bool) error {
	n.pubs = append(n.pubs, pub{topic, string(payload), retain})
	if retain {
		if len(payload) == 0 {
			delete(n.retained, topic)
		} else {
			n.retained[topic] = string(payload)
		}
	}
	return nil
}

func (n *fakeNet) retain(topic string, payload []byte) {
	if len(payload) == 0 {
		delete(n.retained, topic)
		return
	}
	n.retained[topic] = string(payload)
}

func (n *fakeNet) drop(ref any) {
	n.dropped = append(n.dropped, ref.(int64))
	n.open = slices.DeleteFunc(n.open, func(c downConn) bool { return c.ref == ref })
}

func (n *fakeNet) take() []pub {
	p := n.pubs
	n.pubs = nil
	return p
}

func unitOf(in UnitConfigInput) Unit {
	return Unit{ID: in.UnitID, UID: in.UID, TenantID: in.TenantID, VehicleID: in.VehicleID, Status: in.Status}
}

func cfgVerOf(t *testing.T, payload string) int {
	t.Helper()
	var c protocol.Config
	if err := json.Unmarshal([]byte(payload), &c); err != nil {
		t.Fatal(err)
	}
	return c.CfgVer
}

const (
	poolTopic = "v1/t/_pool/d/SB-1A2B3C/config"
	acmeTopic = "v1/t/acme/d/SB-1A2B3C/config"
	cmdTopic  = "v1/t/acme/d/SB-1A2B3C/cmd"
)

func newTestDownlink() (*downlink, *fakeDownStore, *fakeNet, UnitConfigInput) {
	in := busInput()
	st := &fakeDownStore{units: []UnitConfigInput{in}, vers: map[int64]int32{}, hashes: map[int64][]byte{}}
	n := &fakeNet{retained: map[string]string{}}
	d := newDownlink(st, n, clock.NewFake(time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)), slog.Default())
	return d, st, n, in
}

func TestDownlinkConfig(t *testing.T) {
	ctx := context.Background()
	d, st, n, in := newTestDownlink()
	n.open = []downConn{{ref: int64(1), unit: unitOf(in), config: []string{poolTopic}}}

	d.tick(ctx)
	p := n.take()
	if len(p) != 1 || p[0].topic != poolTopic || !p[0].retain || cfgVerOf(t, p[0].payload) != 1 {
		t.Fatalf("first tick: %+v", p)
	}
	if !strings.Contains(p[0].payload, `"tk":"acme"`) || !strings.Contains(p[0].payload, `["0A1B2C3D","Diya"]`) {
		t.Errorf("payload %s", p[0].payload)
	}

	d.tick(ctx)
	if p := n.take(); len(p) != 0 {
		t.Errorf("unchanged config published again: %+v", p)
	}

	// A card issued in the portal: next cfgVer, same topic.
	st.units[0].Cards = append(st.units[0].Cards, RosterCard{UID: "0B1C2D3E", Name: "Kabir Mehta"})
	d.tick(ctx)
	p = n.take()
	if len(p) != 1 || cfgVerOf(t, p[0].payload) != 2 || !strings.Contains(p[0].payload, `"Kabir"`) {
		t.Fatalf("after a card: %+v", p)
	}

	// The unit learnt its tk and resubscribed: the _pool topic's retained config is cleared.
	n.open[0].config = []string{acmeTopic}
	d.tick(ctx)
	p = n.take()
	if len(p) != 2 || n.retained[poolTopic] != "" || cfgVerOf(t, n.retained[acmeTopic]) != 2 {
		t.Fatalf("topic change: %+v, retained %v", p, n.retained)
	}

	// Disconnected: the retained topic is kept and updated.
	n.open = nil
	st.units[0].Trip = nil
	d.tick(ctx)
	if p := n.take(); len(p) != 1 || p[0].topic != acmeTopic || cfgVerOf(t, p[0].payload) != 3 {
		t.Fatalf("offline update: %+v", p)
	}

	// Restart: memory empty, same data → same cfgVer, published again on subscribe.
	d2 := newDownlink(st, n, clock.NewFake(time.Time{}), slog.Default())
	n.retained = map[string]string{}
	d2.tick(ctx)
	d2.subscribed(in.UnitID, acmeTopic, []string{acmeTopic})
	if cfgVerOf(t, n.retained[acmeTopic]) != 3 {
		t.Errorf("after restart: %v", n.retained)
	}
}

func TestDownlinkSubscribeBeforeFirstTick(t *testing.T) {
	ctx := context.Background()
	d, _, n, in := newTestDownlink()
	d.subscribed(in.UnitID, acmeTopic, []string{acmeTopic}) // nothing built yet
	if len(n.retained) != 0 {
		t.Fatal("retained before any config was built")
	}
	n.open = []downConn{{ref: int64(1), unit: unitOf(in), config: []string{acmeTopic}}}
	d.tick(ctx)
	if p := n.take(); len(p) != 1 || p[0].topic != acmeTopic {
		t.Fatalf("tick after subscribe: %+v", p)
	}
	d.subscribed(in.UnitID, acmeTopic, []string{acmeTopic}) // resubscribe: already retained, nothing to do
	if p := n.take(); len(p) != 0 {
		t.Errorf("published on resubscribe: %+v", p)
	}
}

// Reconnecting with a new {tk} each time between two ticks must not pile up retained copies: a subscribe keeps only
// the topics its session holds.
func TestDownlinkSubscribeKeepsOnlySessionTopics(t *testing.T) {
	ctx := context.Background()
	d, _, n, in := newTestDownlink()
	d.tick(ctx) // config built; not connected
	for i := range 50 {
		topic := fmt.Sprintf("v1/t/tk%d/d/%s/config", i, in.UID)
		d.subscribed(in.UnitID, topic, []string{topic})
	}
	last := fmt.Sprintf("v1/t/tk49/d/%s/config", in.UID)
	if len(n.retained) != 1 || n.retained[last] == "" {
		t.Fatalf("retained after 50 reconnects: %d topics", len(n.retained))
	}
	// Two topics in one session (the _pool one and the school's) are both kept.
	d.subscribed(in.UnitID, acmeTopic, []string{last, acmeTopic})
	if len(n.retained) != 2 || n.retained[last] == "" || n.retained[acmeTopic] == "" {
		t.Fatalf("session topics: %v", slices.Collect(maps.Keys(n.retained)))
	}
	// Offline: the next tick keeps (and updates) only those.
	d.tick(ctx)
	if len(n.retained) != 2 {
		t.Errorf("after tick: %d topics", len(n.retained))
	}
}

func TestDownlinkReallocation(t *testing.T) {
	ctx := context.Background()
	d, st, n, in := newTestDownlink()
	n.open = []downConn{{ref: int64(1), unit: unitOf(in), config: []string{acmeTopic}}}
	d.tick(ctx)
	n.take()

	// Moved to another bus while connected: dropped (it reconnects with the new placement).
	other := int64(5)
	st.units[0].VehicleID = &other
	d.tick(ctx)
	if !slices.Equal(n.dropped, []int64{1}) {
		t.Fatalf("dropped %v", n.dropped)
	}
	n.take()

	// Taken back to stock: its retained config (children's names) is cleared.
	n.open = []downConn{{ref: int64(2), unit: unitOf(st.units[0]), config: []string{acmeTopic}}}
	st.units = nil
	d.tick(ctx)
	if !slices.Equal(n.dropped, []int64{1, 2}) || len(n.retained) != 0 {
		t.Fatalf("dropped %v retained %v", n.dropped, n.retained)
	}
}

func TestDownlinkTwoSchools(t *testing.T) {
	ctx := context.Background()
	d, st, n, a := newTestDownlink()
	vb := int64(4) // same vehicle id number in another school
	b := UnitConfigInput{UnitID: 2, UID: "SB-0000B2", TenantID: 8, TenantCode: "beta", VehicleID: &vb,
		Status: "installed", SpeedKmh: 30, RosterVer: 3, Cards: []RosterCard{{UID: "0F0F0F0F", Name: "Meera"}}}
	st.units = append(st.units, b)
	bTopic := "v1/t/beta/d/SB-0000B2/config"
	n.open = []downConn{{ref: int64(1), unit: unitOf(a), config: []string{acmeTopic}},
		{ref: int64(2), unit: unitOf(b), config: []string{bTopic}}}
	d.tick(ctx)
	if strings.Contains(n.retained[acmeTopic], "Meera") || strings.Contains(n.retained[bTopic], "Diya") ||
		!strings.Contains(n.retained[bTopic], `"tk":"beta"`) {
		t.Errorf("configs crossed schools: %v", n.retained)
	}
}

func TestDownlinkKeepsPreviousOnError(t *testing.T) {
	ctx := context.Background()
	d, st, n, in := newTestDownlink()
	n.open = []downConn{{ref: int64(1), unit: unitOf(in), config: []string{acmeTopic}}}
	d.tick(ctx)
	before := n.retained[acmeTopic]
	n.take()
	for i := range protocol.MaxRosterCards + 1 {
		st.units[0].Cards = append(st.units[0].Cards, RosterCard{UID: fmt.Sprintf("%08X", i+100), Name: "Kid"})
	}
	d.tick(ctx)
	if p := n.take(); len(p) != 0 || n.retained[acmeTopic] != before {
		t.Errorf("published a roster over the limit: %+v", p)
	}
	st.failLoad = true
	d.tick(ctx) // logged, nothing dropped or cleared
	if n.retained[acmeTopic] != before || len(n.dropped) != 0 {
		t.Error("a load failure changed what units have")
	}
}

func TestDownlinkCommands(t *testing.T) {
	ctx := context.Background()
	d, st, n, in := newTestDownlink()
	st.queued = []QueuedCommand{{ID: 7, UnitID: in.UnitID, Cmd: []byte(`{"v":1,"type":"SOS_CLEAR","exp":1}`)},
		{ID: 8, UnitID: 99, Cmd: []byte(`{"v":1,"type":"PING","exp":1}`)}}

	// Connected without a cmd subscription: nothing asked or sent.
	n.open = []downConn{{ref: int64(1), unit: unitOf(in), config: []string{acmeTopic}}}
	d.tick(ctx)
	if len(st.asked) != 0 || st.expired != 1 {
		t.Fatalf("asked %v expired %d", st.asked, st.expired)
	}
	n.take()

	n.open[0].cmd = []string{cmdTopic}
	d.tick(ctx)
	p := n.take()
	if len(p) != 1 || p[0].topic != cmdTopic || p[0].retain {
		t.Fatalf("commands: %+v", p)
	}
	if err := protocol.Validate("command", []byte(p[0].payload)); err != nil || !strings.Contains(p[0].payload,
		`"id":"c7"`) {
		t.Errorf("sent %s: %v", p[0].payload, err)
	}
	if !slices.Equal(st.sent, []int64{7}) || !slices.Equal(st.asked[0], []int64{in.UnitID}) {
		t.Errorf("sent %v asked %v", st.sent, st.asked)
	}
	d.tick(ctx)
	if p := n.take(); len(p) != 0 {
		t.Errorf("sent twice: %+v", p)
	}
}

func TestCommandIDs(t *testing.T) {
	body, err := withCommandID([]byte(`{"v":1,"type":"PING","exp":5}`), 42)
	if err != nil || !strings.Contains(string(body), `"id":"c42"`) {
		t.Fatalf("%s %v", body, err)
	}
	for s, want := range map[string]int64{"c42": 42, "c1": 1, "c0": 0, "c042": 0, "42": 0, "c": 0, "c-1": 0,
		"x42": 0, "c99999999999999999999": 0} {
		got, err := commandID(s)
		if got != want || (want == 0) != (err != nil) {
			t.Errorf("commandID(%q) = %d, %v", s, got, err)
		}
	}
}

// With the real broker: a unit subscribing gets its retained config, then its queued commands; a reallocation drops it.
func TestBrokerDownlink(t *testing.T) {
	in := busInput()
	in.UnitID, in.UID, in.TenantID, in.VehicleID = 1, uidA, 101, ptr(7) // fakeUnits' school A unit
	st := &fakeDownStore{units: []UnitConfigInput{in}, vers: map[int64]int32{}, hashes: map[int64][]byte{},
		queued: []QueuedCommand{{ID: 7, UnitID: 1, Cmd: []byte(`{"v":1,"type":"SOS_CLEAR","exp":1}`)}}}
	e := newEnvDown(t, nil, st)
	ctx := context.Background()
	e.b.down.tick(ctx) // what Run does at start (it may already have: the tick is idempotent)

	a := e.connect(t, uidA, secretA)
	cfgTopic := "v1/t/_pool/d/" + uidA + "/config"
	if code, err := a.Subscribe(1, cfgTopic); err != nil || code >= 0x80 {
		t.Fatalf("subscribe: %#x %v", code, err)
	}
	pk, err := a.Read(5 * time.Second)
	if err != nil || pk.TopicName != cfgTopic || !pk.FixedHeader.Retain || cfgVerOf(t, string(pk.Payload)) != 1 {
		t.Fatalf("config: %+v %v", pk, err)
	}

	cmdTopic := "v1/t/acme/d/" + uidA + "/cmd"
	if code, err := a.Subscribe(2, cmdTopic); err != nil || code >= 0x80 {
		t.Fatalf("subscribe cmd: %#x %v", code, err)
	}
	e.b.down.tick(ctx)
	pk, err = a.Read(5 * time.Second)
	if err != nil || pk.TopicName != cmdTopic || !strings.Contains(string(pk.Payload), `"id":"c7"`) {
		t.Fatalf("command: %+v %v", pk, err)
	}

	st.mu.Lock()
	st.units[0].VehicleID = ptr(8) // moved to another bus
	st.mu.Unlock()
	e.b.down.tick(ctx)
	for {
		if _, err := a.Read(5 * time.Second); err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				t.Fatal("reallocated unit still connected")
			}
			break // closed by the server
		}
	}
}
