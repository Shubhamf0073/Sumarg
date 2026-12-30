// Command schoolfleet is Sumarg's API, background worker and device ingest in one binary
// (docs/02 A4).
//
//	schoolfleet serve [--mode=api|worker|ingest|all]   production: three containers; local dev: all
//	schoolfleet openapi                                print the OpenAPI 3.1 document (make gen-api)
//	schoolfleet healthcheck                            Docker's healthcheck (distroless: no shell, no curl)
//
// HTTP routes: /api (school portal + mobile apps), /api/admin (Previa superadmin). The ingest mode listens for
// bus units on MQTT/TLS :8883 (docs/13); it has no public HTTP routes.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/adminauth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/live"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/otp"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/worker"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/app"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	base "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/devicesecret"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/maps"
)

func main() {
	app.Main(app.Service[config.Config]{
		Name:         "schoolfleet",
		PublicAddr:   ":8000",
		InternalAddr: ":8090",
		Modes:        []string{app.ModeAPI, app.ModeWorker, app.ModeIngest, app.ModeAll},
		Setup:        setup,
		OpenAPI:      openapi,
		Public: func(r chi.Router) {
			r.Get("/api/healthz", httpx.Healthz) // deploy smoke test and uptime monitor call this through Nginx
			// The huma operations are mounted by setup (Runtime.Routes): they need the database pools.
		},
	})
}

const (
	apiTitle   = "Sumarg API"
	apiVersion = "1.0.0"
)

// openapi renders the document `make gen-api` turns into TypeScript types for the portal and the app.
func openapi() ([]byte, error) {
	api := httpx.NewSpecAPI(apiTitle, apiVersion)
	registerAPI(api)
	doc, err := json.MarshalIndent(api.OpenAPI(), "", "  ")
	if err != nil {
		return nil, fmt.Errorf("render openapi: %w", err)
	}
	return doc, nil
}

// setup runs once at start-up, before any listener. It opens the two database pools (sf_app under RLS, sf_platform
// bypassing it), each checked against its expected role, and returns their readiness checks and Close. It also
// records which integrations this process runs with, so a misconfigured server is obvious from its first log lines.
// Nothing secret is logged: only on/off and names.
func setup(ctx context.Context, cfg config.Config, log *slog.Logger) (*app.Runtime, error) {
	// Defense-in-depth production fence (docs/02 A46, M12.0).
	if cfg.StagingDisable2FA && cfg.AppEnv != base.EnvStaging {
		return nil, fmt.Errorf("STAGING_DISABLE_2FA=true refused outside APP_ENV=staging (got %s)", cfg.AppEnv)
	}
	log.Info("configuration loaded",
		slog.String("app_env", string(cfg.AppEnv)),
		slog.Bool("staging_disable_2fa", cfg.StagingZero2FA()),
		slog.String("sms_provider", cfg.SMSProvider),
		slog.Bool("push_enabled", cfg.FCMProjectID != ""),
		slog.Bool("maps_enabled", cfg.MapsServerKey != ""),
		slog.Bool("mqtt_tls", cfg.MQTTCert != ""),
		slog.Bool("mqtt_plain_dev_port", cfg.MQTTPlainPort != 0))

	appPool, err := db.OpenApp(ctx, cfg.DatabaseURL, db.Options{Name: "schoolfleet-app", MaxConns: cfg.DBMaxConns})
	if err != nil {
		return nil, fmt.Errorf("open app pool: %w", err)
	}
	platPool, err := platformdb.Open(ctx, cfg.PlatformDatabaseURL,
		db.Options{Name: "schoolfleet-platform", MaxConns: cfg.PlatformDBMaxConns})
	if err != nil {
		appPool.Close() // Close is not called when Setup fails
		return nil, fmt.Errorf("open platform pool: %w", err)
	}
	fail := func(err error) (*app.Runtime, error) { appPool.Close(); platPool.Close(); return nil, err }
	keys, err := otp.NewKeys(cfg.SecretsKey.Reveal())
	if err != nil {
		return fail(err)
	}
	sms, err := worker.NewSMSSender(cfg, log)
	if err != nil {
		return fail(err)
	}
	// platPool is also handed to /api/admin and ingest (M3).
	inPlatform := func(ctx context.Context, fn func(pgx.Tx) error) error {
		return platformdb.InPlatform(ctx, platPool, fn)
	}
	inPlatformRead := func(ctx context.Context, fn func(pgx.Tx) error) error {
		return platformdb.InPlatformReadOnly(ctx, platPool, fn)
	}
	device, err := auth.NewDeviceKeys(cfg.SecretsKey.Reveal(), clock.System{})
	if err != nil {
		return fail(err)
	}
	hasNonDemo := func(ctx context.Context) (bool, error) {
		var exists bool
		err := inPlatformRead(ctx, func(tx pgx.Tx) error {
			var err error
			exists, err = platformq.New(tx).HasNonDemoTenant(ctx)
			return err
		})
		if err != nil {
			return true, fmt.Errorf("check non-demo tenant: %w", err)
		}
		return exists, nil
	}
	if cfg.StagingDisable2FA {
		nonDemo, err := hasNonDemo(ctx)
		if err != nil {
			return fail(fmt.Errorf("staging zero-2FA startup check: %w", err))
		}
		if nonDemo {
			return fail(fmt.Errorf("STAGING_DISABLE_2FA=true refused: database contains a non-demo tenant"))
		}
	}
	deps := auth.Deps{DB: db.Bind(appPool), Origins: cfg.PortalOrigins(), OTP: keys, Device: device,
		Limits:         auth.NewLimits(clock.System{}),
		TrustedProxies: cfg.TrustedProxyPrefixes()}
	if err := auth.ConfigureStagingZero2FA(ctx, &deps, auth.StagingConfig{
		AppEnv: string(cfg.AppEnv), Enabled: cfg.StagingDisable2FA, HasNonDemoTenant: hasNonDemo,
	}); err != nil {
		return fail(err)
	}
	// Passkeys are bound to the bare portal host (RP ID): /admin is served there today, and a later admin.<host>
	// may use its parent as RP ID, so a move would not need every admin to enrol again.
	rpID := cfg.AppDomain
	if rpID == "" {
		rpID = "localhost" // APP_ENV=local (validated): the Vite dev origin
	}
	admin, err := adminauth.NewDeps(inPlatform, inPlatformRead, rpID, cfg.PortalOrigins(), cfg.AdminSessionHours,
		cfg.TrustedProxyPrefixes(), clock.System{}, adminauth.StagingConfig{
			AppEnv: string(cfg.AppEnv), Enabled: cfg.StagingDisable2FA, DemoPassword: cfg.DemoPassword,
			HasNonDemoTenant: hasNonDemo, Clock: clock.System{},
		})
	if err != nil {
		return fail(err)
	}
	// The Routes API is called only on a stops save (invariant 9); no server key (local) = routes save without a path.
	rt := routes.Deps{BrowserKey: cfg.MapsBrowserKey}
	if c := maps.NewClient(cfg.MapsServerKey); c != nil {
		rt.Router = c // never a typed nil in the interface
	}
	// The ingest pipeline (M3.2): built here, used only in ingest/all mode (api and worker never call it).
	// The api's live map (M4.1): fed by NOTIFY sf_live on one sf_app connection (LISTEN reads no table), each school
	// warmed from vehicle_live by its first live request under RLS (internal/shared/live).
	liveMap := live.NewMap()
	pipeline := ingest.NewPipeline(ingest.DBPipeline{DB: inPlatform, FilesDir: cfg.FilesDir, NoSOS: !cfg.SOSEnabled}, clock.System{}, log)
	// Trip follow-up (M4.2): a trip started/ended in the app or by the unit (NOTIFY sf_trips) queues the unit's
	// TRIP_START/TRIP_END and re-checks the bus's no_trip taps; queued commands wake the broker's downlink.
	wake := make(chan struct{}, 1)
	follow := ingest.NewTripFollowUp(inPlatform, clock.System{}, log, func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	return &app.Runtime{
		Routes: func(r chi.Router) { mountAPI(r, deps, admin, rt, liveMap, cfg.FilesDir, cfg.Features()) },
		API: []func(context.Context) error{
			func(ctx context.Context) error { return listenLive(ctx, deps.DB, liveMap, log) },
		},
		Workers: []func(context.Context) error{
			worker.OTPSender{DB: inPlatform, Keys: keys, SMS: sms, Log: log}.Run,
			worker.TripPlanner{DB: inPlatform, Log: log, Clock: clock.System{}}.Run,
			worker.Retention{DB: inPlatform, FilesDir: cfg.FilesDir, Log: log, Clock: clock.System{}}.Run,
			worker.AlertClock{DB: inPlatform, Log: log, Clock: clock.System{}}.Run, // late start, unit offline, delay, approaching
			func(ctx context.Context) error {
				// The service-account key is read here, so only the worker needs the file mounted.
				push, err := worker.NewPushSender(cfg, log, clock.System{})
				if err != nil {
					return err
				}
				return worker.PushWorker{DB: inPlatform, Push: push, Log: log, Clock: clock.System{}}.Run(ctx)
			},
		},
		Ingest: []func(context.Context) error{
			func(ctx context.Context) error {
				return runBroker(ctx, cfg, ingest.DBUnits{DB: inPlatformRead}, pipeline,
					ingest.DBDownlink{DB: inPlatform}, wake, log)
			},
			follow.Run,
			func(ctx context.Context) error {
				return platformdb.Listen(ctx, platPool, db.Listener{Channel: ingest.TripsChannel,
					OnListen: follow.Poke, OnNotify: func(string) { follow.Poke() }, Log: log})
			},
			pipeline.Run, // vehicle_live + last_seen_at every 30 s
		},
		Ready: []httpx.Check{
			{Name: "db-app", Fn: db.Ping(appPool)},
			{Name: "db-platform", Fn: db.Ping(platPool)},
		},
		// pool.Close waits for every connection to be released; don't let a stuck one outlast CloseGrace.
		Close: func(ctx context.Context) error {
			done := make(chan struct{})
			go func() {
				appPool.Close()
				platPool.Close()
				close(done)
			}()
			select {
			case <-done:
				return nil
			case <-ctx.Done():
				return fmt.Errorf("close database pools: %w", ctx.Err())
			}
		},
	}, nil
}

// brokerConfig maps the MQTT settings (validated by internal/config) to the broker's listeners: TLS on MQTT_PORT when
// a certificate is configured (always outside local), plain on MQTT_PLAIN_PORT for the local simulator.
func brokerConfig(cfg config.Config) ingest.Config {
	b := ingest.Config{CertFile: cfg.MQTTCert, KeyFile: cfg.MQTTKey, MaxUnits: cfg.MQTTMaxUnits}
	if cfg.MQTTCert != "" {
		b.TLSAddr = fmt.Sprintf(":%d", cfg.MQTTPort)
	}
	if cfg.MQTTPlainPort != 0 {
		b.PlainAddr = fmt.Sprintf(":%d", cfg.MQTTPlainPort)
	}
	return b
}

// runBroker is the ingest loop. It builds the broker here, not in setup, so api and worker containers (which don't
// mount /certs) never load the certificate.
func runBroker(ctx context.Context, cfg config.Config, units ingest.UnitStore, sink ingest.Sink,
	down ingest.DownlinkStore, wake <-chan struct{}, log *slog.Logger) error {
	bc := brokerConfig(cfg)
	if bc.TLSAddr == "" && bc.PlainAddr == "" {
		log.Warn("ingest: no MQTT listener (local without MQTT_CERT or MQTT_PLAIN_PORT)")
		<-ctx.Done()
		return nil
	}
	b, err := ingest.New(bc, ingest.Deps{Units: units, Verify: devicesecret.Verify, Sink: sink, Downlink: down,
		Wake: wake, Clock: clock.System{}, Log: log})
	if err != nil {
		return err
	}
	return b.Run(ctx)
}

// listenLive keeps the api's live map from NOTIFY sf_live until ctx ends. A (re)established LISTEN makes every
// school warm itself again (notices may have been missed); an unreadable payload is logged and skipped.
func listenLive(ctx context.Context, tenants db.Tenants, m *live.Map, log *slog.Logger) error {
	return tenants.Listen(ctx, db.Listener{
		Channel:  live.Channel,
		OnListen: m.Reset,
		OnNotify: func(payload string) {
			n, err := live.Decode(payload)
			if err != nil {
				log.WarnContext(ctx, "live: bad notice skipped", slog.Any("error", err))
				return
			}
			m.Apply(n)
		},
		Log: log,
	})
}
