// Command sim drives virtual SB units against a running Sumarg (make run) over MQTT and checks what the platform
// stored (docs/02 A18, skill /simulate).
//
//	sim --scenario morning-route                      seed two demo schools, run both buses, check, exit 1 on a failure
//	sim --scenario morning-route --dry-run            print the unit's messages (no database, no broker)
//	sim --attach demo [--route R-01]                  M11.2: drive one route of an existing demo school (staging)
//	                                                  for a fresh trip today, built from its own stops and riders
//
// The database URL (sf_platform, local only) comes from SIM_DATABASE_URL; the broker is the dev plain listener on
// localhost:1883 unless --broker / --tls-ca say otherwise.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/check"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/device"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/motion"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/mqttc"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/scenario"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/seed"
)

// say writes a line of the operator's console output (a failed write has nowhere better to go).
func say(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }

func main() { os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr)) }

type opts struct {
	scenario, dir, broker, tlsCA, tlsName string
	attach, route                         string
	dryRun                                bool
	configWait                            time.Duration
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var o opts
	fs := flag.NewFlagSet("sim", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.scenario, "scenario", "morning-route", "scenario name (scenarios/<name>.json) or a .json path")
	fs.StringVar(&o.dir, "dir", "scenarios", "scenario folder")
	fs.StringVar(&o.broker, "broker", "localhost:1883", "MQTT broker host:port")
	fs.StringVar(&o.tlsCA, "tls-ca", "", "CA certificate (PEM) to connect over TLS; empty = plain (dev listener)")
	fs.StringVar(&o.tlsName, "tls-name", "", "TLS server name (default: the broker host)")
	fs.BoolVar(&o.dryRun, "dry-run", false, "print the unit's messages and exit (no database or broker)")
	fs.DurationVar(&o.configWait, "config-wait", 45*time.Second, "how long to wait for the retained config")
	fs.StringVar(&o.attach, "attach", "", "drive a route of this existing demo school instead of a scenario file")
	fs.StringVar(&o.route, "route", "R-01", "with --attach: the route code to drive")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if o.attach != "" {
		if o.dryRun {
			say(stderr, "--attach needs the database: no --dry-run\n")
			return 2
		}
		if err := attach(ctx, o, stdout); err != nil {
			say(stderr, "sim: %v\n", err)
			return 1
		}
		return 0
	}
	path := o.scenario
	if !strings.HasSuffix(path, ".json") {
		path = filepath.Join(o.dir, o.scenario+".json")
	}
	sc, err := scenario.Load(path)
	if err != nil {
		say(stderr, "%v\n", err)
		return 1
	}
	plan := motion.New(sc)
	if plan.DurationS() > scenario.MaxDuration {
		say(stderr, "scenario %s: the run lasts %.0f s, over %d s\n", sc.Name, plan.DurationS(), scenario.MaxDuration)
		return 1
	}
	if o.dryRun {
		return dryRun(sc, plan, stdout, stderr)
	}
	if err := live(ctx, o, sc, plan, stdout); err != nil {
		say(stderr, "sim: %v\n", err)
		return 1
	}
	return 0
}

// dryRun plays the scenario against a config made from the scenario itself and prints every operation.
func dryRun(sc *scenario.Scenario, plan *motion.Plan, stdout, stderr io.Writer) int {
	cfg := device.Config{TK: "_pool", CfgVer: 1, Trip: 1, Route: 1, Roster: map[string]string{}, RosterVer: 1,
		DedupeS: 5, MinRideS: 90, Photo: true}
	if sc.UnitStart != nil {
		cfg.Trip, cfg.StartTrip = 0, 1
	}
	for _, s := range sc.Students {
		cfg.Roster[s.Card] = strings.Fields(s.Name)[0]
	}
	res, err := device.Run(sc, plan, "SB-000000", cfg, time.Unix(1764390000, 0), 1)
	if err != nil {
		say(stderr, "%v\n", err)
		return 1
	}
	for _, op := range res.Ops {
		kind := map[device.OpKind]string{device.OpPublish: "publish", device.OpDrop: "drop",
			device.OpReconnect: "reconnect", device.OpCrewPos: "crew_pos"}[op.Kind]
		payload := string(op.Payload)
		if strings.HasPrefix(op.Channel, "photo/") {
			payload = fmt.Sprintf("<jpeg %d bytes>", len(op.Payload))
		}
		say(stdout, "%6.0fs %-9s %-10s %s\n", op.AtS, kind, op.Channel, payload)
	}
	say(stdout, "%d records, %d events (%d taps, %d photos), seq %d..%d, %.0f s, %.0f m\n", res.Records,
		res.Events, res.Taps, res.Photos, res.FirstSeq, res.LastSeq, plan.DurationS(), plan.DistanceM)
	return 0
}

func live(ctx context.Context, o opts, sc *scenario.Scenario, plan *motion.Plan, stdout io.Writer) error {
	tlsCfg, err := tlsConfig(o)
	if err != nil {
		return err
	}
	pool, err := openLocal(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()

	if n, err := seed.RetireOld(ctx, pool, nil); err != nil {
		return err
	} else if n > 0 {
		say(stdout, "retired %d unit(s) of earlier runs\n", n)
	}
	// The timeline ends about now: inside the unit's allocation, today's partition, and ≤ 5 min ahead.
	now := time.Now().UTC().Truncate(time.Second)
	runStart := now.Add(-motion.Seconds(plan.DurationS()) - 2*time.Minute)
	if sc.RevR { // its empty-bus scans come up to 10 min after the route
		runStart = runStart.Add(-motion.Seconds(device.EmptyScansS))
	}
	runEnd := runStart.Add(motion.Seconds(plan.DurationS()))

	schools := make([]seed.School, 2)
	for i, label := range []string{"a", "b"} {
		s, err := seed.Seed(ctx, pool, sc, plan, label, runStart)
		if err != nil {
			return err
		}
		schools[i] = s
		// When the run ends (pass or fail) its units are retired, so ingest stops building their configs.
		defer func() {
			if _, err := seed.RetireOld(context.WithoutCancel(ctx), pool, []int64{s.Unit.ID}); err != nil {
				say(stdout, "%v\n", err)
			}
		}()
		say(stdout, "school %s (id %d): unit %s, bus %d, trip %d\n", s.Code, s.TenantID, s.Unit.UID,
			s.Vehicle, s.Trip)
	}

	results := make([]device.Result, len(schools))
	errs := make([]error, len(schools))
	var wg sync.WaitGroup
	for i := range schools {
		wg.Go(func() {
			var watch presenceWatch
			if sc.Expect.Presence {
				watch = func(ctx context.Context, online bool) error {
					wctx, cancel := context.WithTimeout(ctx, 20*time.Second)
					defer cancel()
					return check.Presence(wctx, pool, schools[i], online)
				}
			}
			results[i], errs[i] = drive(ctx, o, tlsCfg, sc, plan, schools[i], runStart, watch, pool, stdout)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}

	failed := false
	for i, s := range schools {
		if sc.UnitStart != nil { // the no_trip re-check runs in ingest after the unit's TRIP_START (NOTIFY sf_trips)
			wctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			check.WaitTapResults(wctx, pool, sc, s)
			cancel()
		}
		if sc.Expect.Trip != nil || sc.Expect.TripEndCommand {
			wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			check.WaitTripEnd(wctx, pool, sc, s)
			cancel()
		}
		if len(sc.Expect.Alerts) > 0 { // not_dropped comes from ingest's trip follow-up after the TRIP_END: the
			// run's TRIP_END is minutes old, so its once-a-minute full rescan finds it
			wctx, cancel := context.WithTimeout(ctx, 90*time.Second)
			check.WaitAlerts(wctx, pool, sc, s)
			cancel()
		}
		fails, err := check.Run(ctx, pool, sc, s, results[i], runStart.Add(-time.Minute), runEnd.Add(time.Minute))
		if err != nil {
			return err
		}
		if sc.Expect.Live {
			lctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			if err := check.Live(lctx, pool, s, time.Unix(results[i].LastFix.T, 0)); err != nil {
				fails = append(fails, err.Error())
			}
			cancel()
		}
		r := results[i]
		say(stdout, "school %s: %d records, %d events (%d taps, %d photos), seq %d..%d\n", s.Label, r.Records,
			r.Events, r.Taps, r.Photos, r.FirstSeq, r.LastSeq)
		for _, f := range fails {
			say(stdout, "  FAIL %s\n", f)
		}
		failed = failed || len(fails) > 0
	}
	if failed {
		return fmt.Errorf("scenario %s failed", sc.Name)
	}
	say(stdout, "scenario %s: PASS (two schools)\n", sc.Name)
	return nil
}

func tlsConfig(o opts) (*tls.Config, error) {
	if o.tlsCA == "" {
		host := strings.Split(o.broker, ":")[0]
		if host != "localhost" && host != "127.0.0.1" {
			return nil, errors.New("plain MQTT only to localhost: give --tls-ca for another broker")
		}
		return nil, nil
	}
	pem, err := os.ReadFile(o.tlsCA)
	if err != nil {
		return nil, fmt.Errorf("tls: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("tls: no certificate in --tls-ca")
	}
	name := o.tlsName
	if name == "" {
		name = strings.Split(o.broker, ":")[0]
	}
	return &tls.Config{RootCAs: pool, ServerName: name, MinVersion: tls.VersionTLS12}, nil
}

// unitConn is the unit's connection and the {tk} it holds.
type unitConn struct {
	o      opts
	tlsCfg *tls.Config
	s      seed.School
	tk     string
	c      *mqttc.Client
}

func (u *unitConn) topic(ch string) string {
	return fmt.Sprintf("v1/t/%s/d/%s/%s", u.tk, u.s.Unit.UID, ch)
}

// connect connects and subscribes to config and cmd with the held {tk}, as the firmware does on every connect.
func (u *unitConn) connect(ctx context.Context) error {
	c, err := mqttc.Dial(ctx, mqttc.Options{Addr: u.o.broker, TLS: u.tlsCfg, ClientID: u.s.Unit.UID,
		Username: u.s.Unit.UID, Password: u.s.Unit.Secret, WillTopic: u.topic("status"),
		WillPayload: []byte(`{"v":1,"online":false}`)})
	if err != nil {
		return fmt.Errorf("%s: connect: %w", u.s.Unit.UID, err)
	}
	u.c = c
	codes, err := c.Subscribe(ctx, u.topic("config"), u.topic("cmd"))
	if err != nil {
		return fmt.Errorf("%s: subscribe: %w", u.s.Unit.UID, err)
	}
	for _, code := range codes {
		if code >= 0x80 {
			return fmt.Errorf("%s: subscribe refused (%#x)", u.s.Unit.UID, code)
		}
	}
	return nil
}

// waitConfig waits for a retained config that carries the roster and trip (0 = none running), and, when routeTrip is
// set, routes[].trip = routeTrip on route (the scheduled trip the unit starts itself, M4.2b).
func (u *unitConn) waitConfig(ctx context.Context, wait time.Duration, cards int, trip, route, routeTrip int64,
) (protocol.Config, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		select {
		case m, ok := <-u.c.Inbox():
			if !ok {
				return protocol.Config{}, fmt.Errorf("%s: connection closed while waiting for config", u.s.Unit.UID)
			}
			if !strings.HasSuffix(m.Topic, "/config") || len(m.Payload) == 0 {
				continue
			}
			if err := protocol.Validate("config", m.Payload); err != nil {
				return protocol.Config{}, fmt.Errorf("%s: config: %w", u.s.Unit.UID, err)
			}
			var cfg protocol.Config
			if err := json.Unmarshal(m.Payload, &cfg); err != nil {
				return protocol.Config{}, fmt.Errorf("%s: config: %w", u.s.Unit.UID, err)
			}
			gotTrip := int64(0)
			if cfg.Trip != nil {
				gotTrip = cfg.Trip.ID
			}
			if gotTrip == trip && cfg.Roster != nil && len(cfg.Roster.Cards) == cards &&
				(routeTrip == 0 || device.ConfigFrom(cfg).RouteTrips[route] == routeTrip) {
				return cfg, nil
			}
		case <-ctx.Done():
			return protocol.Config{}, fmt.Errorf("%s: no config with trip %d, route trip %d and %d cards within %v "+
				"(is make run up?)", u.s.Unit.UID, trip, routeTrip, cards, wait)
		}
	}
}

// presenceWatch waits until the platform shows the unit online (or offline); nil = not checked (expect.presence).
type presenceWatch func(ctx context.Context, online bool) error

func drive(ctx context.Context, o opts, tlsCfg *tls.Config, sc *scenario.Scenario, plan *motion.Plan, s seed.School,
	runStart time.Time, watch presenceWatch, pool *pgxpool.Pool, stdout io.Writer,
) (device.Result, error) {
	u := &unitConn{o: o, tlsCfg: tlsCfg, s: s, tk: "_pool"}
	if err := u.connect(ctx); err != nil {
		return device.Result{}, err
	}
	defer func() { u.c.Disconnect() }() // the connection open at the end (after reconnects too)
	wantTrip, routeTrip := s.Trip, int64(0)
	if sc.UnitStart != nil {
		// Scheduled: the unit starts it during the run, with the id the config gives the route (routes[].trip).
		wantTrip, routeTrip = 0, s.Trip
	} else if sc.AutoStart {
		// Scheduled (M8R.26): no trip running yet; the server starts it automatically on the first card read.
		wantTrip, routeTrip = 0, 0
	}
	pc, err := u.waitConfig(ctx, o.configWait, len(sc.Students), wantTrip, s.Route, routeTrip)
	if err != nil {
		return device.Result{}, err
	}
	cfg := device.ConfigFrom(pc)
	if sc.UnitStart != nil {
		cfg.StartTrip, cfg.Route = cfg.RouteTrips[s.Route], s.Route
	}
	// The unit takes config.tk for its next connections (docs/13 §2) and subscribes under it now.
	if cfg.TK != "" && cfg.TK != u.tk {
		u.tk = cfg.TK
		if _, err := u.c.Subscribe(ctx, u.topic("config"), u.topic("cmd")); err != nil {
			return device.Result{}, fmt.Errorf("%s: subscribe: %w", s.Unit.UID, err)
		}
	}
	res, err := device.Run(sc, plan, s.Unit.UID, cfg, runStart, 1)
	if err != nil {
		return device.Result{}, err
	}
	birth, err := device.Birth(s.Unit.UID, cfg, runStart.Unix(), 0)
	if err != nil {
		return device.Result{}, err
	}
	publish := func(ch string, payload []byte, retain bool) error {
		pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := u.c.Publish(pctx, u.topic(ch), payload, retain); err != nil {
			return fmt.Errorf("%s: publish %s: %w", s.Unit.UID, ch, err)
		}
		return nil
	}
	if err := publish("status", birth, true); err != nil {
		return device.Result{}, err
	}
	for _, op := range res.Ops {
		switch op.Kind {
		case device.OpPublish:
			err = publish(op.Channel, op.Payload, op.Retain)
		case device.OpDrop:
			say(stdout, "school %s: signal lost at %.0f s\n", s.Label, op.AtS)
			u.c.Drop()
			if watch != nil { // the Last Will reaches ingest: the bus shows offline with no fix ever sent
				if err = watch(ctx, false); err == nil {
					say(stdout, "school %s: unit shown offline\n", s.Label)
				}
			}
		case device.OpReconnect:
			if err = u.connect(ctx); err == nil {
				say(stdout, "school %s: reconnected at %.0f s, replaying the journal\n", s.Label, op.AtS)
				err = publish(op.Channel, op.Payload, op.Retain)
			}
			if err == nil && watch != nil {
				if err = watch(ctx, true); err == nil {
					say(stdout, "school %s: unit shown online again\n", s.Label)
				}
			}
		case device.OpCrewPos:
			var fix device.CrewFix
			if err = json.Unmarshal(op.Payload, &fix); err == nil {
				err = seed.RecordCrewPosition(ctx, pool, s, fix.At, fix.Lat, fix.Lon, fix.AccuracyM)
			}
		}
		if err != nil {
			return device.Result{}, err
		}
	}
	return res, nil
}

// openLocal opens the sf_platform pool on this machine's database, refusing one that holds a live school.
func openLocal(ctx context.Context) (*pgxpool.Pool, error) {
	dbURL := os.Getenv("SIM_DATABASE_URL") //nolint:forbidigo // a dev tool, not a service
	if dbURL == "" {
		return nil, errors.New("SIM_DATABASE_URL is not set (make sim / staging.sh sim set it)")
	}
	if err := seed.LocalOnly(dbURL); err != nil {
		return nil, err
	}
	pool, err := platformdb.Open(ctx, config.Secret(dbURL), db.Options{Name: "simulator", MaxConns: 4})
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	if err := seed.NoLiveSchools(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// attach drives one route of an existing demo school (M11.2): a fresh trip today whose timeline ends about now.
func attach(ctx context.Context, o opts, stdout io.Writer) error {
	tlsCfg, err := tlsConfig(o)
	if err != nil {
		return err
	}
	pool, err := openLocal(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	sc, s, err := seed.LoadAttach(ctx, pool, o.attach, o.route)
	if err != nil {
		return err
	}
	plan := motion.New(sc)
	if plan.DurationS() > scenario.MaxDuration {
		return fmt.Errorf("route %s: the run lasts %.0f s, over %d s", o.route, plan.DurationS(), scenario.MaxDuration)
	}
	if n, err := seed.RetireAttached(ctx, pool, s.TenantID, nil); err != nil {
		return err
	} else if n > 0 {
		say(stdout, "retired %d simulator unit(s) of earlier runs\n", n)
	}
	now := time.Now().UTC().Truncate(time.Second)
	runStart := now.Add(-motion.Seconds(plan.DurationS()) - 2*time.Minute)
	// The run's trip belongs to one IST day: taps before midnight would find no trip (ingest answers no_trip).
	ist := time.FixedZone("IST", 5*3600+1800)
	day := now.In(ist).Format(time.DateOnly)
	if runStart.In(ist).Format(time.DateOnly) != day {
		return fmt.Errorf("the run's timeline (%.0f min, ending now) crosses midnight IST: try again in %.0f min",
			plan.DurationS()/60, plan.DurationS()/60+2)
	}
	if err := seed.AttachUnit(ctx, pool, &s, runStart, day); err != nil {
		return err
	}
	defer func() {
		if _, err := seed.RetireAttached(context.WithoutCancel(ctx), pool, s.TenantID, []int64{s.Unit.ID}); err != nil {
			say(stdout, "%v\n", err)
		}
	}()
	say(stdout, "school %s (id %d): route %s, %d riders, unit %s, bus %d, trip %d\n", s.Code, s.TenantID, o.route,
		len(sc.Students), s.Unit.UID, s.Vehicle, s.Trip)
	res, err := drive(ctx, o, tlsCfg, sc, plan, s, runStart, nil, pool, stdout)
	if err != nil {
		return err
	}
	say(stdout, "%d records, %d events (%d taps), seq %d..%d\n", res.Records, res.Events, res.Taps, res.FirstSeq,
		res.LastSeq)
	tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	fails := check.Trip(tctx, pool, sc, s)
	cancel()
	lctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	if err := check.Live(lctx, pool, s, time.Unix(res.LastFix.T, 0)); err != nil {
		fails = append(fails, err.Error())
	}
	cancel()
	for _, f := range fails {
		say(stdout, "  FAIL %s\n", f)
	}
	if len(fails) > 0 {
		return fmt.Errorf("attach run on %s %s failed", s.Code, o.route)
	}
	say(stdout, "attach %s %s: PASS (trip %d completed, %d boardings)\n", s.Code, o.route, s.Trip,
		len(sc.Expect.Boardings))
	return nil
}
