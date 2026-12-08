package ingest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochi-mqtt/server/v2/packets"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest/mqtttest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/ratelimit"
)

const (
	uidA    = "SB-0A0A0A"
	uidB    = "SB-0B0B0B"
	retired = "SB-0C0C0C"
	stock   = "SB-0D0D0D"
	secretA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // 32 characters, like devicesecret.Generate
	secretB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func ptr(v int64) *int64 { return &v }

// fakeUnits is bus_units for two schools: A's unit is installed on bus 7, B's is allocated. The "hash" is the
// plain secret; fakeVerify compares them and counts calls.
type fakeUnits struct {
	lookups atomic.Int64
	fail    atomic.Bool
}

func (f *fakeUnits) UnitForAuth(_ context.Context, uid string) (UnitRecord, error) {
	f.lookups.Add(1)
	if f.fail.Load() {
		return UnitRecord{}, errors.New("db down")
	}
	switch uid {
	case uidA:
		return UnitRecord{ID: 1, UID: uidA, SecretHash: secretA, TenantID: ptr(101), VehicleID: ptr(7), Status: "installed"}, nil
	case uidB:
		return UnitRecord{ID: 2, UID: uidB, SecretHash: secretB, TenantID: ptr(202), Status: "allocated"}, nil
	case retired:
		return UnitRecord{ID: 3, UID: retired, SecretHash: secretA, TenantID: ptr(101), Status: "retired"}, nil
	case stock:
		return UnitRecord{ID: 4, UID: stock, SecretHash: secretA, Status: "stock"}, nil
	}
	if strings.HasPrefix(uid, "SB-10000") { // a fleet of school A's buses, for concurrency tests
		return UnitRecord{ID: 10, UID: uid, SecretHash: secretA, TenantID: ptr(101), Status: "installed"}, nil
	}
	return UnitRecord{}, ErrUnknownUnit
}

type recordSink struct {
	mu      sync.Mutex
	msgs    []Message
	offline []Unit
	sweeps  [][]int64 // connected units of each SweepOffline call
	fail    atomic.Bool
}

func (s *recordSink) SweepOffline(_ context.Context, connected []int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweeps = append(s.sweeps, slices.Sorted(slices.Values(connected)))
	return nil
}

func (s *recordSink) sweepCalls() [][]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]int64(nil), s.sweeps...)
}

func (s *recordSink) Offline(_ context.Context, u Unit, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offline = append(s.offline, u)
	return nil
}

func (s *recordSink) offlines() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.offline)
}

func (s *recordSink) Handle(_ context.Context, m Message) error {
	if s.fail.Load() {
		return errors.New("pipeline down")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs = append(s.msgs, m)
	return nil
}

func (s *recordSink) all() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.msgs...)
}

type env struct {
	b        *Broker
	units    *fakeUnits
	sink     *recordSink
	verifies atomic.Int64
	pool     *x509.CertPool
	certDir  string
	clock    *clock.Fake
	stop     func() // stops the broker (idempotent); cleanup calls it too
}

// newEnv starts a broker with a TLS and a plain listener on 127.0.0.1:0. verify, if set, replaces the comparison.
func newEnv(t *testing.T, verify func(plain, encoded string) (bool, error)) *env {
	t.Helper()
	return newEnvDown(t, verify, nil)
}

// newEnvDown is newEnv with a config publisher reading down.
func newEnvDown(t *testing.T, verify func(plain, encoded string) (bool, error), down DownlinkStore) *env {
	t.Helper()
	e := &env{units: &fakeUnits{}, sink: &recordSink{}, certDir: t.TempDir(),
		clock: clock.NewFake(time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC))}
	certFile, keyFile, pool, err := mqtttest.WriteCert(e.certDir, "first")
	if err != nil {
		t.Fatal(err)
	}
	e.pool = pool
	if verify == nil {
		verify = func(plain, encoded string) (bool, error) { return plain == encoded, nil }
	}
	counted := func(plain, encoded string) (bool, error) { e.verifies.Add(1); return verify(plain, encoded) }
	b, err := New(Config{TLSAddr: "127.0.0.1:0", CertFile: certFile, KeyFile: keyFile, PlainAddr: "127.0.0.1:0",
		MaxUnits: 10}, Deps{Units: e.units, Verify: counted, Sink: e.sink, Clock: e.clock,
		Log: slog.New(slog.DiscardHandler), Downlink: down})
	if err != nil {
		t.Fatal(err)
	}
	e.b = b
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	var once sync.Once
	e.stop = func() {
		once.Do(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Run: %v", err)
			}
		})
	}
	t.Cleanup(e.stop)
	return e
}

func (e *env) dial(t *testing.T) *mqtttest.Client {
	t.Helper()
	c, err := mqtttest.Dial(e.b.Addr("tls"), &tls.Config{RootCAs: e.pool, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// connect dials over TLS and sends CONNECT; it returns the client when accepted and fails the test otherwise.
func (e *env) connect(t *testing.T, uid, secret string) *mqtttest.Client {
	t.Helper()
	c := e.dial(t)
	code, err := c.Connect(mqtttest.Connect{ClientID: uid, Username: uid, Password: secret,
		WillTopic: "v1/t/_pool/d/" + uid + "/status", WillPayload: []byte(`{"v":1,"online":false}`), WillRetain: true})
	if err != nil || code != 0 {
		t.Fatalf("connect %s: code %d, err %v", uid, code, err)
	}
	return c
}

// refused reports whether CONNECT p was turned down (a non-zero CONNACK or a closed connection).
func (e *env) refused(t *testing.T, p mqtttest.Connect) bool {
	t.Helper()
	c := e.dial(t)
	code, err := c.Connect(p)
	return err != nil || code != 0
}

func TestConnectAuthentication(t *testing.T) {
	e := newEnv(t, nil)
	cases := []struct {
		name       string
		p          mqtttest.Connect
		wantLookup bool // reached bus_units
		wantArgon2 bool // reached the secret check
	}{
		{"client id differs from username", mqtttest.Connect{ClientID: uidB, Username: uidA, Password: secretA}, false, false},
		{"no client id", mqtttest.Connect{Username: uidA, Password: secretA}, false, false},
		{"not a unit uid", mqtttest.Connect{ClientID: "PV-0A0A0A", Username: "PV-0A0A0A", Password: secretA}, false, false},
		{"lower-case uid", mqtttest.Connect{ClientID: "SB-0a0a0a", Username: "SB-0a0a0a", Password: secretA}, false, false},
		{"short secret", mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretA[:31]}, false, false},
		{"no password", mqtttest.Connect{ClientID: uidA, Username: uidA}, false, false},
		{"mqtt 5", mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretA, Version: 5}, false, false},
		{"keep-alive off", mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretA, NoKeepaliveDefault: true}, false, false},
		{"will on another unit's status", mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretA,
			WillTopic: "v1/t/_pool/d/" + uidB + "/status"}, false, false},
		{"will on own telemetry", mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretA,
			WillTopic: "v1/t/_pool/d/" + uidA + "/telemetry"}, false, false},
		{"unknown unit", mqtttest.Connect{ClientID: "SB-FFFFFF", Username: "SB-FFFFFF", Password: secretA}, true, false},
		{"retired unit", mqtttest.Connect{ClientID: retired, Username: retired, Password: secretA}, true, false},
		{"stock unit", mqtttest.Connect{ClientID: stock, Username: stock, Password: secretA}, true, false},
		{"wrong secret", mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretB}, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lookups, verifies := e.units.lookups.Load(), e.verifies.Load()
			if !e.refused(t, c.p) {
				t.Fatal("connect was accepted")
			}
			if got := e.units.lookups.Load() > lookups; got != c.wantLookup {
				t.Errorf("looked up bus_units: %v, want %v", got, c.wantLookup)
			}
			if got := e.verifies.Load() > verifies; got != c.wantArgon2 {
				t.Errorf("checked the secret: %v, want %v", got, c.wantArgon2)
			}
		})
	}
	if e.b.Connected() != 0 {
		t.Fatalf("%d refused connections counted as connected", e.b.Connected())
	}
	e.connect(t, uidA, secretA)
	e.connect(t, uidB, secretB)
	if e.b.Connected() != 2 {
		t.Fatalf("connected = %d, want 2", e.b.Connected())
	}
}

func TestDatabaseErrorRefuses(t *testing.T) {
	e := newEnv(t, nil)
	e.units.fail.Store(true)
	if !e.refused(t, mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretA}) {
		t.Fatal("connect accepted while bus_units could not be read")
	}
	if e.verifies.Load() != 0 {
		t.Fatal("secret checked without a unit row")
	}
}

// After 5 wrong secrets from one address, that uid is throttled there before argon2, even with the right secret.
func TestFailedConnectsBackOff(t *testing.T) {
	e := newEnv(t, nil)
	for i := range 5 {
		if !e.refused(t, mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretB}) {
			t.Fatalf("wrong secret %d accepted", i)
		}
	}
	verifies := e.verifies.Load()
	if !e.refused(t, mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretA}) {
		t.Fatal("right secret accepted during backoff")
	}
	if e.verifies.Load() != verifies {
		t.Fatal("argon2 ran during backoff")
	}
	e.connect(t, uidB, secretB) // another unit from the same address is not affected
	e.clock.Advance(time.Minute)
	e.connect(t, uidA, secretA)
}

// At most two secret checks run at once, however many units connect together.
func TestArgon2RunsTwoAtATime(t *testing.T) {
	entered, release := make(chan struct{}, 10), make(chan struct{})
	var active, peak atomic.Int64
	e := newEnv(t, func(plain, encoded string) (bool, error) {
		n := active.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		active.Add(-1)
		return plain == encoded, nil
	})
	const n = 5
	var wg sync.WaitGroup
	codes := make(chan error, n)
	for i := range n {
		c := e.dial(t)
		uid := fmt.Sprintf("SB-10000%d", i) // distinct units: one uid would take over its own sessions
		wg.Go(func() {
			code, err := c.Connect(mqtttest.Connect{ClientID: uid, Username: uid, Password: secretA})
			if err == nil && code != 0 {
				err = errors.New("refused")
			}
			codes <- err
		})
	}
	for range 2 {
		<-entered
	}
	select {
	case <-entered:
		t.Fatal("a third secret check started while two were running")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	close(codes)
	for err := range codes {
		if err != nil {
			t.Errorf("connect: %v", err) // waited for a slot, then succeeded
		}
	}
	if peak.Load() != 2 {
		t.Fatalf("peak concurrent checks = %d, want 2", peak.Load())
	}
}

func TestACL(t *testing.T) {
	e := newEnv(t, nil)
	a := e.connect(t, uidA, secretA)
	own := "v1/t/_pool/d/" + uidA + "/"
	for _, c := range []struct {
		filter string
		ok     bool
	}{
		{own + "config", true},
		{own + "cmd", true},
		{"v1/t/gj-school/d/" + uidA + "/cmd", true}, // {tk} is not trusted, so any well-formed key is the unit's own
		{own + "telemetry", false},                  // up-only channel
		{own + "status", false},
		{"v1/t/_pool/d/" + uidB + "/cmd", false},
		{"v1/t/+/d/" + uidA + "/cmd", false},
		{"v1/t/_pool/d/+/cmd", false},
		{own + "#", false},
		{"#", false},
		{"$SYS/#", false},
	} {
		code, err := a.Subscribe(1, c.filter)
		if err != nil {
			t.Fatalf("subscribe %s: %v", c.filter, err)
		}
		if got := code < 0x80; got != c.ok {
			t.Errorf("subscribe %s: granted %v (code %#x), want %v", c.filter, got, code, c.ok)
		}
	}

	// Own up topics are accepted and handed to the sink with the tenant from bus_units, not from {tk}.
	for i, topic := range []string{"v1/t/someone-else/d/" + uidA + "/telemetry", own + "status", own + "ack",
		own + "photo/42"} {
		id := uint16(i + 1)
		if err := a.Publish(id, topic, []byte(`{"v":1}`), 1, true); err != nil {
			t.Fatal(err)
		}
		if ok, err := a.WaitPuback(id, 5*time.Second); err != nil || !ok {
			t.Fatalf("publish %s: puback %v, err %v", topic, ok, err)
		}
	}
	msgs := e.sink.all()
	if len(msgs) != 4 {
		t.Fatalf("sink got %d messages, want 4", len(msgs))
	}
	for _, m := range msgs {
		if m.Unit.TenantID != 101 || m.Unit.ID != 1 || m.Unit.VehicleID == nil || *m.Unit.VehicleID != 7 {
			t.Errorf("%s: unit %+v, want bus_units' row", m.Channel, m.Unit)
		}
		if !m.Retain {
			t.Errorf("%s: the sink should see the unit's retain flag", m.Channel)
		}
	}
	if msgs[3].Channel != ChanPhoto || msgs[3].PhotoSeq != 42 {
		t.Errorf("photo: %+v", msgs[3])
	}
	if n := retainedUnitTopics(e); n != 0 {
		t.Errorf("broker retained %d unit messages", n)
	}

	// Another unit's topic, or a down channel: a 3.1.1 QoS 1 publish the ACL refuses ends the connection.
	for _, topic := range []string{"v1/t/_pool/d/" + uidB + "/telemetry", own + "config", own + "photo/x"} {
		c := e.connect(t, uidA, secretA)
		if err := c.Publish(9, topic, []byte(`{}`), 1, false); err != nil {
			t.Fatal(err)
		}
		if ok, err := c.WaitPuback(9, 5*time.Second); ok || err == nil {
			t.Errorf("publish %s: puback %v, err %v; want the connection closed", topic, ok, err)
		}
	}
	if n := len(e.sink.all()); n != 4 {
		t.Fatalf("refused publishes reached the sink (%d messages)", n)
	}
}

// A session holds "_pool" and one school {tk} per channel: a new school {tk} replaces the previous one (a
// reallocated unit with a persistent session), and one SUBSCRIBE can't add more than two. {tk} is free-form and every
// config topic gets a retained copy, so more would let a unit grow the broker's retained store.
func TestSubscribeCap(t *testing.T) {
	e := newEnv(t, nil)
	a := e.connect(t, uidA, secretA)
	topic := func(tk, ch string) string { return "v1/t/" + tk + "/d/" + uidA + "/" + ch }
	held := func(ch string) []string {
		t.Helper()
		cl, ok := e.b.srv.Clients.Get(uidA)
		if !ok {
			t.Fatal("client not found")
		}
		var out []string
		for f := range cl.State.Subscriptions.GetAll() {
			if strings.HasSuffix(f, "/"+ch) {
				out = append(out, f)
			}
		}
		slices.Sort(out)
		return out
	}
	sub := func(id uint16, filter string) byte {
		t.Helper()
		code, err := a.Subscribe(id, filter)
		if err != nil {
			t.Fatalf("subscribe %s: %v", filter, err)
		}
		return code
	}
	for i, tk := range []string{"_pool", "school-a", "school-b", "x1", "x2", "x3"} {
		for j, ch := range []string{"config", "cmd"} {
			if code := sub(uint16(i*2+j+1), topic(tk, ch)); code >= 0x80 { //nolint:gosec // small test index
				t.Fatalf("subscribe %s %s refused (%#x)", tk, ch, code)
			}
		}
	}
	for _, ch := range []string{"config", "cmd"} {
		if got, want := held(ch), []string{topic("_pool", ch), topic("x3", ch)}; !slices.Equal(got, want) {
			t.Errorf("%s: session holds %v, want %v", ch, got, want)
		}
	}
	if code := sub(20, topic("_pool", "config")); code >= 0x80 {
		t.Errorf("resubscribe refused (%#x)", code)
	}

	// One SUBSCRIBE naming three school codes: the hard cap refuses what doesn't fit.
	b := e.connect(t, uidB, secretB)
	codes, err := b.SubscribeMany(1, topic2(uidB, "s1"), topic2(uidB, "s2"), topic2(uidB, "s3"))
	if err != nil {
		t.Fatal(err)
	}
	granted := 0
	for _, c := range codes {
		if c < 0x80 {
			granted++
		}
	}
	if granted > 2 {
		t.Errorf("one SUBSCRIBE got %d config topics (codes %v)", granted, codes)
	}
}

func topic2(uid, tk string) string { return "v1/t/" + tk + "/d/" + uid + "/config" }

// A message the sink can't store is not acknowledged, so the unit keeps it in its journal and sends it again.
func TestSinkFailureWithholdsPuback(t *testing.T) {
	e := newEnv(t, nil)
	c := e.connect(t, uidB, secretB)
	topic := "v1/t/_pool/d/" + uidB + "/telemetry"
	e.sink.fail.Store(true)
	if err := c.Publish(1, topic, []byte(`{"v":1}`), 1, false); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.WaitPuback(1, 500*time.Millisecond); ok || err != nil {
		t.Fatalf("puback %v, err %v; want no puback and the connection open", ok, err)
	}
	e.sink.fail.Store(false)
	if err := c.Publish(1, topic, []byte(`{"v":1}`), 1, false); err != nil { // the unit's resend
		t.Fatal(err)
	}
	if ok, err := c.WaitPuback(1, 5*time.Second); !ok || err != nil {
		t.Fatalf("resend: puback %v, err %v", ok, err)
	}
	if m := e.sink.all(); len(m) != 1 || m[0].Unit.TenantID != 202 {
		t.Fatalf("sink: %+v", m)
	}
}

func TestPerUnitPublishLimit(t *testing.T) {
	e := newEnv(t, nil)
	c := e.connect(t, uidA, secretA)
	topic := "v1/t/_pool/d/" + uidA + "/telemetry"
	for i := range publishesPerMin {
		if err := c.Publish(0, topic, []byte(`{}`), 0, false); err != nil {
			t.Fatalf("publish %d: %v", i, err)
		}
	}
	if err := c.Publish(7, topic, []byte(`{}`), 1, false); err != nil {
		t.Fatal(err)
	}
	if ok, _ := c.WaitPuback(7, 500*time.Millisecond); ok {
		t.Fatal("publish over the per-unit limit was acknowledged")
	}
	e.clock.Advance(time.Minute)
	if err := c.Publish(8, topic, []byte(`{}`), 1, false); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.WaitPuback(8, 5*time.Second); !ok || err != nil {
		t.Fatalf("next minute: puback %v, err %v", ok, err)
	}
}

func TestPacketSizeLimit(t *testing.T) {
	e := newEnv(t, nil)
	c := e.connect(t, uidA, secretA)
	topic := "v1/t/_pool/d/" + uidA + "/photo/1"
	if err := c.Publish(1, topic, make([]byte, 60<<10), 1, false); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.WaitPuback(1, 5*time.Second); !ok || err != nil {
		t.Fatalf("60 KB photo: puback %v, err %v", ok, err)
	}
	_ = c.Publish(2, topic, make([]byte, MaxPacketBytes), 1, false)
	if ok, err := c.WaitPuback(2, 5*time.Second); ok || err == nil {
		t.Fatalf("oversized packet: puback %v, err %v; want the connection closed", ok, err)
	}
}

// The plain listener (local simulator) authenticates the same way.
func TestPlainListener(t *testing.T) {
	e := newEnv(t, nil)
	c, err := mqtttest.Dial(e.b.Addr("plain"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if code, err := c.Connect(mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretB}); err == nil && code == 0 {
		t.Fatal("wrong secret accepted on the plain port")
	}
	c2, err := mqtttest.Dial(e.b.Addr("plain"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if code, err := c2.Connect(mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretA}); err != nil || code != 0 {
		t.Fatalf("plain connect: %d %v", code, err)
	}
}

func TestCertificateReload(t *testing.T) {
	e := newEnv(t, nil)
	serial := func() string {
		c := e.dial(t)
		return c.Conn().(*tls.Conn).ConnectionState().PeerCertificates[0].Subject.CommonName
	}
	if got := serial(); got != "first" {
		t.Fatalf("serving %q", got)
	}
	e.b.tick()
	if got := serial(); got != "first" {
		t.Fatalf("unchanged files: serving %q", got)
	}

	// Renewal half-written (a certificate with the old key): keep serving the old pair.
	if err := writeFile(e.certDir+"/key.pem", "not a key"); err != nil {
		t.Fatal(err)
	}
	e.b.tick()
	if got := serial(); got != "first" {
		t.Fatalf("broken renewal: serving %q", got)
	}

	_, _, pool, err := mqtttest.WriteCert(e.certDir, "second")
	if err != nil {
		t.Fatal(err)
	}
	e.pool = pool // units pin the root; here the test trusts the new self-signed leaf
	e.b.tick()
	if got := serial(); got != "second" {
		t.Fatalf("after renewal: serving %q", got)
	}
	e.connect(t, uidA, secretA) // connections keep working on the new certificate
}

func TestNewRefusesBadSetups(t *testing.T) {
	deps := Deps{Units: &fakeUnits{}, Verify: func(string, string) (bool, error) { return false, nil },
		Clock: clock.System{}, Log: slog.New(slog.DiscardHandler)}
	dir := t.TempDir()
	if _, err := New(Config{MaxUnits: 1}, deps); err == nil {
		t.Error("no listener accepted")
	}
	if _, err := New(Config{TLSAddr: "127.0.0.1:0", CertFile: dir + "/missing.pem", KeyFile: dir + "/k.pem", MaxUnits: 1}, deps); err == nil {
		t.Error("missing certificate accepted")
	}
	if _, err := New(Config{PlainAddr: "127.0.0.1:0", MaxUnits: 1}, Deps{}); err == nil {
		t.Error("missing deps accepted")
	}
}

// ── listener limits, without a broker ──

func newTestListener(t *testing.T, perIP, maxOpen int, handshake time.Duration) (*listener, chan net.Conn) {
	t.Helper()
	l := &listener{id: "t", addr: "127.0.0.1:0", perIP: newLimiter(perIP), maxOpen: int64(maxOpen),
		handshake: handshake, stats: &stats{}, clock: clock.System{}, log: slog.New(slog.DiscardHandler)}
	if err := l.Init(nil); err != nil {
		t.Fatal(err)
	}
	conns := make(chan net.Conn, 10)
	go l.Serve(func(_ string, c net.Conn) error { conns <- c; return nil })
	t.Cleanup(func() { l.Close(func(string) {}) })
	return l, conns
}

func dialRaw(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// closedByServer reports whether the server closed c (EOF) rather than leaving it open.
func closedByServer(c net.Conn) bool {
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err := c.Read(make([]byte, 1))
	return errors.Is(err, io.EOF)
}

func TestListenerLimits(t *testing.T) {
	t.Run("connects per address", func(t *testing.T) {
		l, conns := newTestListener(t, 2, 10, time.Minute)
		dialRaw(t, l.Address())
		dialRaw(t, l.Address())
		<-conns
		<-conns
		if !closedByServer(dialRaw(t, l.Address())) {
			t.Fatal("third connect within the minute was not closed")
		}
		if l.stats.ipLimited.Load() != 1 {
			t.Fatalf("ip_limited = %d", l.stats.ipLimited.Load())
		}
	})
	t.Run("open connections", func(t *testing.T) {
		l, conns := newTestListener(t, 100, 2, time.Minute)
		dialRaw(t, l.Address())
		dialRaw(t, l.Address())
		first := <-conns
		<-conns
		if !closedByServer(dialRaw(t, l.Address())) {
			t.Fatal("connection over the cap was not closed")
		}
		_ = first.Close() // a slot comes back exactly once, even if closed twice
		_ = first.Close()
		dialRaw(t, l.Address())
		<-conns
		if l.open.Load() != 2 {
			t.Fatalf("open = %d, want 2", l.open.Load())
		}
	})
	t.Run("handshake deadline", func(t *testing.T) {
		l, conns := newTestListener(t, 100, 10, 200*time.Millisecond)
		dialRaw(t, l.Address()) // never sends CONNECT
		c := <-conns
		_, err := c.Read(make([]byte, 1))
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Fatalf("read without CONNECT: %v, want a timeout", err)
		}
	})
}

func newLimiter(n int) *ratelimit.Limiter { return ratelimit.New(clock.System{}, n, time.Minute) }

func writeFile(path, s string) error { return os.WriteFile(path, []byte(s), 0o600) }

// A unit reconnecting while its old connection is still open takes the session over. The old connection's
// disconnect must not forget the new one.
func TestSessionTakeOverKeepsNewConnection(t *testing.T) {
	e := newEnv(t, nil)
	old := e.connect(t, uidA, secretA)
	c := e.connect(t, uidA, secretA)
	if _, err := old.Read(5 * time.Second); err == nil { // DISCONNECT, then EOF
		_, err = old.Read(5 * time.Second)
		if err == nil {
			t.Fatal("old connection still open after take-over")
		}
	}
	if err := c.Publish(1, "v1/t/_pool/d/"+uidA+"/telemetry", []byte(`{}`), 1, false); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.WaitPuback(1, 5*time.Second); !ok || err != nil {
		t.Fatalf("new connection after take-over: puback %v, err %v", ok, err)
	}
	// The old connection's OnDisconnect runs after its socket closes; wait for it.
	for deadline := time.Now().Add(5 * time.Second); e.b.Connected() != 1; {
		if time.Now().After(deadline) {
			t.Fatalf("connected = %d, want 1", e.b.Connected())
		}
		runtime.Gosched()
	}
	if n := e.sink.offlines(); n != 0 {
		t.Fatalf("take-over recorded the unit offline %d times; its new connection is open", n)
	}
}

// The unit's last connection ending (here without DISCONNECT, so the broker sends the Will) records it offline once.
func TestDisconnectRecordsOffline(t *testing.T) {
	e := newEnv(t, nil)
	c := e.connect(t, uidA, secretA)
	_ = c.Close()
	for deadline := time.Now().Add(5 * time.Second); e.sink.offlines() != 1; {
		if time.Now().After(deadline) {
			t.Fatalf("offline recorded %d times, want 1", e.sink.offlines())
		}
		runtime.Gosched()
	}
	if u := e.sink.offline[0]; u.UID != uidA || u.TenantID != 101 {
		t.Fatalf("offline unit = %+v", u)
	}
}

// Shutting the broker down disconnects every unit, but they are not offline: they reconnect to the next ingest.
func TestShutdownDoesNotRecordOffline(t *testing.T) {
	e := newEnv(t, nil)
	e.connect(t, uidA, secretA)
	e.stop()
	if n := e.sink.offlines(); n != 0 {
		t.Fatalf("shutdown recorded %d units offline", n)
	}
}

// The Last Will reaches subscribers but is not stored, like every unit publish.
func TestWillIsNotRetained(t *testing.T) {
	e := newEnv(t, nil)
	c := e.connect(t, uidA, secretA) // with a retained Will on its own status
	_ = c.Close()                    // no DISCONNECT: the broker sends the Will
	for deadline := time.Now().Add(5 * time.Second); e.b.Connected() != 0; {
		if time.Now().After(deadline) {
			t.Fatal("connection not dropped")
		}
		runtime.Gosched()
	}
	if n := retainedUnitTopics(e); n != 0 {
		t.Fatalf("broker retained the Will (%d retained)", n)
	}
}

// retainedUnitTopics counts retained messages on v1/ topics (mochi retains its own $SYS statistics).
func retainedUnitTopics(e *env) int {
	n := 0
	for topic := range e.b.srv.Topics.Retained.GetAll() {
		if strings.HasPrefix(topic, "v1/") {
			n++
		}
	}
	return n
}

// After a restart every unit reconnects at once and many wait past the auth timeout for an argon2 slot. Those
// refusals are the server's fault: a unit refused "busy" on every retry must not end up backed off.
func TestReconnectStormDoesNotBackOff(t *testing.T) {
	release, holding := make(chan struct{}), make(chan struct{}, argon2Concurrency)
	e := newEnv(t, func(plain, encoded string) (bool, error) {
		if plain == secretB { // the two units of the storm that got the slots
			holding <- struct{}{}
			<-release
		}
		return plain == encoded, nil
	})
	e.b.hook.authTimeout = 100 * time.Millisecond
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free) // a failing test must not leave the broker's shutdown waiting on the held slots
	var wg sync.WaitGroup
	for i := range argon2Concurrency {
		c := e.dial(t)
		uid := fmt.Sprintf("SB-10000%d", i)
		wg.Go(func() { _, _ = c.Connect(mqtttest.Connect{ClientID: uid, Username: uid, Password: secretB}) })
		<-holding
	}
	for i := range 8 { // unit A retries while both slots are taken: more than the 5 free failures
		if !e.refused(t, mqtttest.Connect{ClientID: uidA, Username: uidA, Password: secretA}) {
			t.Fatalf("retry %d connected without an argon2 slot", i)
		}
	}
	if got := e.b.hook.stats.busy.Load(); got != 8 {
		t.Fatalf("busy = %d, want 8 (throttled = %d)", got, e.b.hook.stats.throttled.Load())
	}
	free()
	wg.Wait()
	e.connect(t, uidA, secretA) // the slots are free again and A is not backed off
}

// A connection that authenticated but closed before OnDisconnect (mochi skips it when the CONNACK write fails) is
// forgotten by the next tick.
func TestClosedConnectionIsSwept(t *testing.T) {
	e := newEnv(t, nil)
	e.connect(t, uidB, secretB) // Run has started (it sets the hook's context) before the hook is called directly
	server, client := net.Pipe()
	defer client.Close()
	cl := e.b.srv.NewClient(server, "t", uidA, false)
	pk := packets.Packet{ProtocolVersion: 4, Connect: packets.ConnectParams{ClientIdentifier: uidA,
		UsernameFlag: true, Username: []byte(uidA), PasswordFlag: true, Password: []byte(secretA), Keepalive: 120}}
	if !e.b.hook.OnConnectAuthenticate(cl, pk) {
		t.Fatal("refused")
	}
	if e.b.Connected() != 2 {
		t.Fatalf("connected = %d, want 2", e.b.Connected())
	}
	cl.Stop(errors.New("connack write failed"))
	if e.b.Connected() != 1 {
		t.Fatalf("closed connection counted: %d", e.b.Connected())
	}
	e.b.tick()
	if n := len(e.b.hook.conns); n != 1 {
		t.Fatalf("%d connections kept after a tick, want only the open one", n)
	}
}

// The offline sweep waits offlineGrace after start (units reconnect after a restart), then passes the units with an
// open connection, never one closed without OnDisconnect.
func TestOfflineSweepPassesConnectedUnits(t *testing.T) {
	e := newEnv(t, nil)
	started := e.clock.Now()
	e.connect(t, uidA, secretA)
	server, client := net.Pipe()
	defer client.Close()
	cl := e.b.srv.NewClient(server, "t", uidB, false) // authenticated, then closed without OnDisconnect
	pk := packets.Packet{ProtocolVersion: 4, Connect: packets.ConnectParams{ClientIdentifier: uidB,
		UsernameFlag: true, Username: []byte(uidB), PasswordFlag: true, Password: []byte(secretB), Keepalive: 120}}
	if !e.b.hook.OnConnectAuthenticate(cl, pk) {
		t.Fatal("refused")
	}
	cl.Stop(errors.New("connack write failed"))

	e.clock.Advance(offlineGrace - time.Second)
	e.b.sweepOffline(t.Context(), started)
	if n := len(e.sink.sweepCalls()); n != 0 {
		t.Fatalf("swept %d times within the grace after start", n)
	}
	e.clock.Advance(time.Second)
	e.b.sweepOffline(t.Context(), started)
	got := e.sink.sweepCalls()
	if len(got) != 1 || !slices.Equal(got[0], []int64{1}) {
		t.Fatalf("sweeps = %v, want one with unit [1]", got)
	}
}
