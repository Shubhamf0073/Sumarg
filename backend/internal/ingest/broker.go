// Package ingest is the device side of Sumarg: an embedded MQTT broker (mochi, docs/02 A8) that the bus units connect
// to over TLS (docs/13 §1), and, from M3.2, the pipeline that stores what they publish.
//
// It runs as sf_platform (BYPASSRLS): the tenant of every message is the one bus_units names for the authenticated
// unit, never the {tk} in the topic (invariant 1).
package ingest

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"time"

	mqtt "github.com/mochi-mqtt/server/v2"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/ratelimit"
)

// Limits (docs/07 S7, §4). A unit sends a telemetry batch about every 10 s plus a photo per tap, so per-unit numbers
// are a few times a full boarding rush; per-address numbers allow many buses behind one carrier NAT.
const (
	MaxPacketBytes     = 64 << 10 // a ≤ 60 KB photo plus topic and headers
	connectsPerIPMin   = 60
	handshakeAllowance = 256 // open TCP connections allowed beyond MaxUnits, for handshakes in progress
	handshakeTimeout   = 10 * time.Second
	publishesPerMin    = 300
	sessionExpiry      = 7 * 24 * 60 * 60 // seconds a disconnected unit's session (subscriptions, queue) is kept
	tickEvery          = time.Minute      // certificate check, refusal summary, offline sweep
	// offlineGrace: no offline sweep this soon after start, while units reconnect (keep-alive 120 s, docs/13 §1).
	offlineGrace   = 3 * time.Minute
	certWarnBefore = 14 * 24 * time.Hour
)

// Config is the broker's part of internal/config.
type Config struct {
	TLSAddr   string // ":8883"; "" = no TLS listener (local without a dev certificate)
	CertFile  string
	KeyFile   string
	PlainAddr string // ":1883" for the local simulator; "" = off (config refuses it outside APP_ENV=local)
	MaxUnits  int
}

// Deps are the broker's collaborators. Verify is devicesecret.Verify in production.
type Deps struct {
	Units  UnitStore
	Verify func(plain, encoded string) (bool, error)
	Sink   Sink // nil = accept everything
	// Downlink is where unit configs and commands come from (M3.5); nil = none published (tests, local without a DB).
	Downlink DownlinkStore
	// Wake runs the downlink at once (commands just queued, e.g. a trip's TRIP_START); nil = its ticks only.
	Wake  <-chan struct{}
	Clock clock.Clock
	Log   *slog.Logger
}

// Broker is the embedded MQTT broker. New binds the listeners; Run serves until its context ends.
type Broker struct {
	srv       *mqtt.Server
	hook      *hook
	certs     *certReloader // nil without a TLS listener
	listeners []*listener
	down      *downlink // nil without Deps.Downlink
	wake      <-chan struct{}
	clock     clock.Clock
	log       *slog.Logger
	warned    time.Time // last certificate-expiry warning
}

// New builds the broker and binds its listeners. It fails if the certificate does not load or a port is taken.
func New(cfg Config, d Deps) (*Broker, error) {
	if cfg.TLSAddr == "" && cfg.PlainAddr == "" {
		return nil, errors.New("ingest: no MQTT listener configured")
	}
	if d.Units == nil || d.Verify == nil || d.Clock == nil || d.Log == nil {
		return nil, errors.New("ingest: Units, Verify, Clock and Log are required")
	}
	log := d.Log.With(slog.String("component", "mqtt"))
	b := &Broker{clock: d.Clock, log: log, wake: d.Wake}
	st := &stats{}
	b.hook = &hook{
		units: d.Units, verify: d.Verify, sink: d.Sink, clock: d.Clock, log: log, stats: st,
		argon2: make(chan struct{}, argon2Concurrency),
		backoff: ratelimit.NewBackoff(d.Clock, ratelimit.BackoffPolicy{
			Free: 5, Base: 30 * time.Second, Max: 15 * time.Minute, PerDay: 500, Day: 24 * time.Hour}),
		perUnit:     ratelimit.New(d.Clock, publishesPerMin, time.Minute),
		base:        context.Background(),
		authTimeout: defaultAuthTimeout,
		conns:       map[*mqtt.Client]Unit{},
	}

	caps := mqtt.NewDefaultServerCapabilities()
	caps.MaximumClients = int64(cfg.MaxUnits)
	caps.MaximumPacketSize = MaxPacketBytes
	caps.MinimumProtocolVersion = 4 // 3.1.1 (docs/13 §1); the hook refuses 5 as well
	caps.MaximumQos = 1
	caps.ReceiveMaximum = 32             // QoS 1 publishes from one unit not yet acknowledged
	caps.MaximumInflight = 64            // QoS 1 messages queued for one unit (config, cmd)
	caps.MaximumClientWritesPending = 64 // a slow unit can't make the broker buffer without bound
	caps.MaximumSessionExpiryInterval = sessionExpiry
	// 0 = retained messages and queued QoS 1 messages never expire on a timer: the retained config (M3.5) must stay
	// until it is replaced. Both are bounded: one retained message per topic, MaximumInflight per unit.
	caps.MaximumMessageExpiryInterval = 0
	caps.TopicAliasMaximum = 0
	caps.SharedSubAvailable = 0
	caps.WildcardSubAvailable = 0
	caps.SubIDAvailable = 0
	b.srv = mqtt.New(&mqtt.Options{
		Capabilities: caps,
		// mochi logs packets (payloads: first names, card UIDs) on warnings; keep only its errors.
		Logger:       slog.New(minLevel{Handler: log.Handler(), min: slog.LevelError}),
		InlineClient: true, // the server publishes config and commands (M3.5)
	})
	b.hook.topics = b.srv.Topics
	if d.Downlink != nil {
		b.down = newDownlink(d.Downlink, mochiNet{srv: b.srv, hook: b.hook}, d.Clock, log)
		b.hook.down = b.down
	}
	if err := b.srv.AddHook(b.hook, nil); err != nil {
		return nil, fmt.Errorf("ingest: %w", err)
	}

	perIP := ratelimit.New(d.Clock, connectsPerIPMin, time.Minute)
	add := func(id, addr string, tc *tls.Config) error {
		l := &listener{id: id, addr: addr, tlsConfig: tc, perIP: perIP,
			maxOpen: int64(cfg.MaxUnits) + handshakeAllowance, handshake: handshakeTimeout, stats: st,
			clock: clock.System{}, // socket deadlines are wall-clock time, whatever clock the limits use
			log:   log}
		if err := b.srv.AddListener(l); err != nil {
			return fmt.Errorf("ingest: listen %s on %s: %w", id, addr, err)
		}
		b.listeners = append(b.listeners, l)
		return nil
	}
	if cfg.TLSAddr != "" {
		certs, err := newCertReloader(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			return nil, err
		}
		b.certs = certs
		if err := add("tls", cfg.TLSAddr, &tls.Config{MinVersion: tls.VersionTLS12,
			GetCertificate: certs.getCertificate}); err != nil {
			return nil, err
		}
	}
	if cfg.PlainAddr != "" {
		if err := add("plain", cfg.PlainAddr, nil); err != nil {
			b.close()
			return nil, err
		}
	}
	return b, nil
}

// Addr is the bound address of the "tls" or "plain" listener ("" if it is off).
func (b *Broker) Addr(id string) string {
	for _, l := range b.listeners {
		if l.id == id {
			return l.Address()
		}
	}
	return ""
}

// Connected is the number of authenticated unit connections.
func (b *Broker) Connected() int { return b.hook.connected() }

// Run serves until ctx ends, then disconnects every unit. Each minute it reloads a renewed certificate and logs a
// summary of refused traffic; every downlinkEvery (and once at start) it publishes changed unit configs and sends
// queued commands.
func (b *Broker) Run(ctx context.Context) error {
	b.hook.base = ctx // before Serve starts the listeners, so every hook call sees it
	if err := b.srv.Serve(); err != nil {
		b.close()
		return fmt.Errorf("ingest: %w", err)
	}
	for _, l := range b.listeners {
		b.log.Info("mqtt listening", slog.String("listener", l.id), slog.String("addr", l.Address()))
	}
	if b.certs != nil {
		b.log.Info("mqtt certificate loaded", slog.Time("not_after", b.certs.notAfter()))
	}
	started := b.clock.Now()
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	var downC <-chan time.Time
	var wake <-chan struct{}
	if b.down != nil {
		wake = b.wake
		b.down.tick(ctx)
		dt := time.NewTicker(downlinkEvery)
		defer dt.Stop()
		downC = dt.C
	}
	for {
		select {
		case <-ctx.Done():
			b.close()
			return nil
		case <-t.C:
			b.tick()
			b.sweepOffline(ctx, started)
		case <-downC:
			b.down.tick(ctx)
		case <-wake:
			b.down.tick(ctx)
		}
	}
}

func (b *Broker) close() {
	if err := b.srv.Close(); err != nil {
		b.log.Error("mqtt close", slog.Any("error", err))
	}
}

// tick is one housekeeping round (Run calls it every minute; tests call it directly).
func (b *Broker) tick() {
	if b.certs != nil {
		changed, err := b.certs.reload()
		switch {
		case err != nil:
			b.log.Error("mqtt certificate reload failed; still serving the previous one", slog.Any("error", err))
		case changed:
			b.log.Info("mqtt certificate reloaded", slog.Time("not_after", b.certs.notAfter()))
		}
		now := b.clock.Now()
		if left := b.certs.notAfter().Sub(now); left < certWarnBefore && now.Sub(b.warned) >= 24*time.Hour {
			b.warned = now
			b.log.Warn("mqtt certificate expires soon: check certbot renewal (docs/06 §2)",
				slog.Time("not_after", b.certs.notAfter()))
		}
	}
	b.hook.sweep()
	if attrs := b.hook.stats.drain(); len(attrs) > 0 {
		b.log.Warn("mqtt refused or dropped traffic in the last minute",
			append(attrs, slog.Int("units_connected", b.hook.connected()))...)
	}
}

// sweepOffline asks the Sink to turn off the buses whose unit is not connected, once offlineGrace has passed since
// started (tests call it directly).
func (b *Broker) sweepOffline(ctx context.Context, started time.Time) {
	sw, ok := b.hook.sink.(OfflineSweeper)
	if !ok || b.clock.Now().Sub(started) < offlineGrace {
		return
	}
	b.hook.sweep() // closed connections must not count as connected
	sctx, cancel := context.WithTimeout(ctx, sinkTimeout)
	defer cancel()
	if err := sw.SweepOffline(sctx, b.hook.connectedUnits()); err != nil && ctx.Err() == nil {
		b.log.Error("ingest: offline sweep", slog.Any("error", err))
	}
}

// minLevel drops records below min.
type minLevel struct {
	slog.Handler
	min slog.Level
}

func (h minLevel) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= h.min && h.Handler.Enabled(ctx, l)
}

func (h minLevel) WithAttrs(a []slog.Attr) slog.Handler {
	return minLevel{Handler: h.Handler.WithAttrs(a), min: h.min}
}

func (h minLevel) WithGroup(n string) slog.Handler {
	return minLevel{Handler: h.Handler.WithGroup(n), min: h.min}
}
