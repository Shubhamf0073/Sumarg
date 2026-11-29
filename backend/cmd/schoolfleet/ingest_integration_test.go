//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest/mqtttest"
	baseconfig "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/devicesecret"
)

type sinkLog struct {
	mu   sync.Mutex
	msgs []ingest.Message
}

func (s *sinkLog) Handle(_ context.Context, m ingest.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs = append(s.msgs, m)
	return nil
}

func randomUID(t *testing.T) string {
	t.Helper()
	n, err := rand.Int(rand.Reader, big.NewInt(1<<24))
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("SB-%06X", n.Int64())
}

// Units of two schools connect to the real broker on the platform pool: each is authenticated against its own
// bus_units row (argon2id), carries that row's tenant and bus whatever {tk} its topics name, and can reach only its
// own topics. Stock and retired units, and the other school's secret, are refused.
func TestIngestTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa := e.owner(t, a)
	busA := e.vehicle(t, oa, e.campusOf(t, a), "GJ01MQ0001")

	type unit struct{ uid, secret string }
	mk := func(tenant *int64, vehicle *int64, status string) unit {
		t.Helper()
		secret, err := devicesecret.Generate()
		if err != nil {
			t.Fatal(err)
		}
		hash, err := devicesecret.Hash(secret)
		if err != nil {
			t.Fatal(err)
		}
		u := unit{uid: randomUID(t), secret: secret}
		e.exec(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, installed_at,
				allocated_at)
			VALUES ($1, 'C1', $2, $3, $4, $5, CASE WHEN $5 = 'installed' THEN now() END,
				CASE WHEN $5 IN ('allocated', 'installed', 'repair') THEN now() END)`,
			u.uid, hash, tenant, vehicle, status)
		return u
	}
	unitA := mk(&a.id, &busA, "installed")
	unitB := mk(&b.id, nil, "allocated")
	stockUnit := mk(nil, nil, "stock")
	retiredUnit := mk(&a.id, nil, "retired")

	platURL := os.Getenv("TEST_PLATFORM_URL")
	plat, err := platformdb.Open(t.Context(), baseconfig.Secret(platURL), db.Options{Name: "test-ingest", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	read := func(ctx context.Context, fn func(pgx.Tx) error) error {
		return platformdb.InPlatformReadOnly(ctx, plat, fn)
	}

	sink := &sinkLog{}
	bc := brokerConfig(config.Config{MQTTPlainPort: 1, MQTTMaxUnits: 10})
	bc.PlainAddr = "127.0.0.1:0"
	br, err := ingest.New(bc, ingest.Deps{Units: ingest.DBUnits{DB: read}, Verify: devicesecret.Verify, Sink: sink,
		Clock: e.clock, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- br.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	connect := func(uid, secret string) (*mqtttest.Client, bool) {
		t.Helper()
		c, err := mqtttest.Dial(br.Addr("plain"), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		code, err := c.Connect(mqtttest.Connect{ClientID: uid, Username: uid, Password: secret})
		return c, err == nil && code == 0
	}
	for name, u := range map[string]unit{"stock": stockUnit, "retired": retiredUnit,
		"other school's secret": {unitA.uid, unitB.secret}, "unknown": {randomUID(t), unitA.secret}} {
		if _, ok := connect(u.uid, u.secret); ok {
			t.Errorf("%s unit connected", name)
		}
	}

	ca, ok := connect(unitA.uid, unitA.secret)
	if !ok {
		t.Fatal("school A's unit refused")
	}
	cb, ok := connect(unitB.uid, unitB.secret)
	if !ok {
		t.Fatal("school B's unit refused")
	}

	// A's unit names B's tenant key in its topic: the message still belongs to school A.
	pub := func(c *mqtttest.Client, id uint16, topic string) bool {
		t.Helper()
		if err := c.Publish(id, topic, []byte(`{"v":1}`), 1, false); err != nil {
			t.Fatal(err)
		}
		ok, _ := c.WaitPuback(id, 5*time.Second)
		return ok
	}
	if !pub(ca, 1, fmt.Sprintf("v1/t/%s/d/%s/telemetry", b.code, unitA.uid)) {
		t.Fatal("A's telemetry not acknowledged")
	}
	if !pub(cb, 1, fmt.Sprintf("v1/t/_pool/d/%s/status", unitB.uid)) {
		t.Fatal("B's status not acknowledged")
	}
	if code, err := cb.Subscribe(2, fmt.Sprintf("v1/t/_pool/d/%s/cmd", unitA.uid)); err != nil || code < 0x80 {
		t.Fatalf("B subscribed to A's commands: code %#x, err %v", code, err)
	}
	if pub(cb, 3, fmt.Sprintf("v1/t/_pool/d/%s/telemetry", unitA.uid)) {
		t.Fatal("B published on A's topic")
	}

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.msgs) != 2 {
		t.Fatalf("sink got %d messages, want 2", len(sink.msgs))
	}
	for _, m := range sink.msgs {
		switch m.Unit.UID {
		case unitA.uid:
			if m.Unit.TenantID != a.id || m.Unit.VehicleID == nil || *m.Unit.VehicleID != busA || m.Unit.Status != "installed" {
				t.Errorf("A's message: %+v", m.Unit)
			}
		case unitB.uid:
			if m.Unit.TenantID != b.id || m.Unit.VehicleID != nil || m.Unit.Status != "allocated" {
				t.Errorf("B's message: %+v", m.Unit)
			}
		default:
			t.Errorf("unexpected unit %s", m.Unit.UID)
		}
	}
}
