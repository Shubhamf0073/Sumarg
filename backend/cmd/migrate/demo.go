package main

// M11.2 staging demo data: `migrate mark-staging` and `migrate seed --staging-demo`.
//
// The seed writes a whole demo school (is_demo, so the worker never texts or pushes real numbers) and a week of its
// history straight into the tables, as sf_owner. It runs only where every guard holds: APP_ENV=staging, the
// database carries the staging marker (system_state 'environment' = "staging", written by mark-staging, which
// itself runs only with APP_ENV=staging), and no live school that is not a demo exists. Production has live schools
// and never runs mark-staging. The data is deterministic (no randomness): the same date gives the same rows.
//
// Rev R (docs/12 §0): no boarding photos, no card-tap alerts (unknown_card) and no SOS. Boardings use method
// 'rfid' until M8R adds the tapless kinds to the schema.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/adminauth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/argon2id"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
)

// DemoCode is the K-12 demo school's login code on staging; DemoUniversityCode is the higher-education
// demo university's login code with 4th-role student OTP & self-absence enabled (M8R.37; M9.3's importer-based
// demo replaces both later).
const (
	DemoCode           = "demo"
	DemoUniversityCode = "demo-uni"
	StagingAdminEmail  = "admin@staging.sumarg.previasoftwares.com"
)

// stagingMarkerKey is the system_state row that marks a database as staging.
const stagingMarkerKey = "environment"

// demoConfig is what seed --staging-demo reads: the shared demo password and crew PIN (git-ignored
// infra/staging/.env, written by staging.sh init; never printed).
type demoConfig struct {
	config.Base
	DemoPassword config.Secret `env:"DEMO_PASSWORD"`
	DemoPIN      config.Secret `env:"DEMO_PIN"`
}

func (c demoConfig) Validate() error {
	if err := c.Base.Validate(); err != nil {
		return err
	}
	return checkDemoSecrets(c.DemoPassword.Reveal(), c.DemoPIN.Reveal())
}

func checkDemoSecrets(pw, pin string) error {
	var errs []error
	if strings.HasPrefix(pw, "__") || strings.HasPrefix(pin, "__") {
		errs = append(errs, errors.New("DEMO_PASSWORD / DEMO_PIN still hold the example's placeholder (run staging.sh seed)"))
	} else if len(pw) < 12 {
		errs = append(errs, errors.New("DEMO_PASSWORD must be at least 12 characters (staging.sh init writes one)"))
	}
	if len(pin) != 6 || strings.Trim(pin, "0123456789") != "" {
		errs = append(errs, errors.New("DEMO_PIN must be 6 digits (staging.sh init writes one)"))
	}
	return errors.Join(errs...)
}

// ownerConn connects with the config's URL and insists on the schema owner.
func ownerConn(ctx context.Context, cfg config.Base, stderr io.Writer, cmd string) (*pgx.Conn, bool) {
	if cfg.ServiceName != "migrate" {
		fmt.Fprintf(stderr, "migrate: SVC_NAME is %q, want \"migrate\" (wrong env?)\n", cfg.ServiceName)
		return nil, false
	}
	if cfg.AppEnv != config.EnvStaging {
		fmt.Fprintf(stderr, "migrate %s: refused: APP_ENV is %q, not staging\n", cmd, cfg.AppEnv)
		return nil, false
	}
	conn, err := pgx.Connect(ctx, cfg.DatabaseURL.Reveal())
	if err != nil {
		fmt.Fprintf(stderr, "migrate %s: connect to the database (URL not shown)\n", cmd)
		return nil, false
	}
	var role string
	if err := conn.QueryRow(ctx, "SELECT current_user").Scan(&role); err != nil || role != "sf_owner" {
		fmt.Fprintf(stderr, "migrate %s: connected as %q; run it as sf_owner\n", cmd, role)
		_ = conn.Close(ctx)
		return nil, false
	}
	return conn, true
}

func runMarkStaging(ctx context.Context, stdout, stderr io.Writer) int {
	cfg, err := config.Load[config.Base]()
	if err != nil {
		fmt.Fprintf(stderr, "migrate: %v\n", err)
		return 1
	}
	conn, ok := ownerConn(ctx, cfg, stderr, "mark-staging")
	if !ok {
		return 1
	}
	defer func() { _ = conn.Close(ctx) }()
	if err := markStaging(ctx, conn); err != nil {
		fmt.Fprintf(stderr, "migrate mark-staging: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "database marked as staging")
	return 0
}

// markStaging writes the staging marker. It refuses a database with a live school (production has them).
func markStaging(ctx context.Context, conn *pgx.Conn) error {
	if err := noLiveSchools(ctx, conn); err != nil {
		return err
	}
	_, err := conn.Exec(ctx, `INSERT INTO system_state (key, value) VALUES ($1, '"staging"')
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, stagingMarkerKey)
	return err
}

func noLiveSchools(ctx context.Context, conn *pgx.Conn) error {
	var n int
	// Any real school that isn't cancelled counts: a school being onboarded is 'trial', a late payer 'past_due'.
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE NOT is_demo AND status <> 'cancelled'`).
		Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("refused: the database holds %d live (real, not cancelled) school(s); demo data is for staging only", n)
	}
	return nil
}

// stagingGuard is the seed's database check: the marker is there and no live school exists.
func stagingGuard(ctx context.Context, conn *pgx.Conn) error {
	var v string
	err := conn.QueryRow(ctx, `SELECT value #>> '{}' FROM system_state WHERE key = $1`, stagingMarkerKey).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && v != "staging") {
		return errors.New("refused: the database is not marked staging (staging.sh up runs migrate mark-staging)")
	}
	if err != nil {
		return err
	}
	return noLiveSchools(ctx, conn)
}

func runSeed(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "--staging-demo" {
		fmt.Fprintln(stderr, "usage: migrate seed --staging-demo   (--sample dev data is not built)")
		return 2
	}
	cfg, err := config.Load[demoConfig]()
	if err != nil {
		fmt.Fprintf(stderr, "migrate: %v\n", err)
		return 1
	}
	conn, ok := ownerConn(ctx, cfg.Base, stderr, "seed")
	if !ok {
		return 1
	}
	defer func() { _ = conn.Close(ctx) }()
	if err := stagingGuard(ctx, conn); err != nil {
		fmt.Fprintf(stderr, "migrate seed: %v\n", err)
		return 1
	}
	adminUser, err := seedStagingAdmin(ctx, conn)
	if err != nil {
		fmt.Fprintf(stderr, "migrate seed (admin): %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "staging admin %s (%s) ready for direct login (DEMO_PASSWORD)\n", adminUser.Email, adminUser.Role)
	pwHash, err := argon2id.Hash(cfg.DemoPassword.Reveal())
	if err != nil {
		fmt.Fprintf(stderr, "migrate seed: %v\n", err)
		return 1
	}
	pinHash, err := argon2id.Hash(cfg.DemoPIN.Reveal())
	if err != nil {
		fmt.Fprintf(stderr, "migrate seed: %v\n", err)
		return 1
	}
	now := clock.System{}.Now()
	for _, target := range []struct {
		kind, code string
		fn         func(context.Context, *pgx.Conn, string, time.Time, string, string) (DemoSummary, error)
	}{
		{"school", DemoCode, seedDemo},
		{"university", DemoUniversityCode, seedUniversityDemo},
	} {
		sum, err := target.fn(ctx, conn, target.code, now, pwHash, pinHash)
		if err != nil {
			fmt.Fprintf(stderr, "migrate seed (%s): %v\n", target.code, err)
			return 1
		}
		if !sum.Created {
			if err := refreshDemoLive(ctx, conn, sum.TenantID, now, pwHash); err != nil {
				fmt.Fprintf(stderr, "migrate seed (%s live refresh): %v\n", target.code, err)
				return 1
			}
			fmt.Fprintf(stdout, "demo %s %q already exists (id %d); refreshed today's live buses & positions\n",
				target.kind, target.code, sum.TenantID)
			continue
		}
		if err := refreshDemoLive(ctx, conn, sum.TenantID, now, pwHash); err != nil {
			fmt.Fprintf(stderr, "migrate seed (%s live refresh): %v\n", target.code, err)
			return 1
		}
		fmt.Fprintf(stdout, "demo %s %q (id %d): %d students, %d guardians, %d trips, %d boardings over %d school days (+ live buses)\n",
			target.kind, target.code, sum.TenantID, sum.Students, sum.Guardians, sum.Trips, sum.Boardings, sum.Days)
	}
	fmt.Fprintln(stdout, "logins: docs/06 §10 & infra/staging/demo-note.md (password DEMO_PASSWORD, crew PIN DEMO_PIN in infra/staging/.env)")
	return 0
}

// seedStagingAdmin idempotently ensures an active superadmin row exists for staging direct /admin login (A46).
func seedStagingAdmin(ctx context.Context, conn *pgx.Conn) (platformq.UpsertPlatformUserRow, error) {
	var u platformq.UpsertPlatformUserRow
	err := pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var err error
		u, err = platformq.New(tx).UpsertPlatformUser(ctx, "Staging Admin", StagingAdminEmail, adminauth.RoleSuperadmin)
		return err
	})
	return u, err
}

// ── the demo school ──

// DemoSummary is what seedDemo made.
type DemoSummary struct {
	Created                                     bool
	TenantID                                    int64
	Students, Guardians, Trips, Boardings, Days int
}

type demoStop struct {
	name     string
	lat, lon float64
}

type demoBus struct {
	campus     int // index into demoCampuses
	reg, label string
	stops      []string   // pickup stops, farthest first (the school gate is added after them)
	dir        [2]float64 // unit vector (lat, lon) from the campus towards the first stop
}

type demoCampusDef struct {
	code, name, address string
	lat, lon            float64
}

var demoCampuses = []demoCampusDef{
	{"MAIN", "Bopal Campus", "Bopal-Ghuma Road, Ahmedabad", 23.03310, 72.46420},
	{"JR", "Satellite Junior Campus", "Jodhpur Cross Road, Satellite, Ahmedabad", 23.02720, 72.52560},
}

var demoBuses = []demoBus{
	{0, "GJ01AB1101", "Bus 1", []string{"Shela", "South Bopal", "Ambli Road", "Iscon Cross Road"}, [2]float64{-0.6, 0.8}},
	{0, "GJ01AB1102", "Bus 2", []string{"Thaltej", "Gurukul", "Drive-In", "Bodakdev"}, [2]float64{0.6, 0.8}},
	{1, "GJ01AB1103", "Bus 3", []string{"Vastrapur", "Prahlad Nagar", "Anandnagar", "Shyamal"}, [2]float64{0.8, -0.6}},
	{1, "GJ01AB1104", "Bus 4", []string{"Paldi", "Vasna", "Ambawadi", "Jivraj Park"}, [2]float64{-0.6, 0.8}},
}

var demoUniCampuses = []demoCampusDef{
	{"ENG", "Engineering Campus", "Knowledge Corridor, Raisan, Gandhinagar", 23.15540, 72.66410},
	{"LAW", "Law & Management Campus", "Sargasan Cross Road, Gandhinagar", 23.19120, 72.61680},
}

var demoUniBuses = []demoBus{
	{0, "GJ01UN2101", "Shuttle 1", []string{"Gift City Metro", "PDPU Cross Road", "Kudasan", "Infocity Gate"}, [2]float64{-0.6, 0.8}},
	{1, "GJ01UN2102", "Shuttle 2", []string{"Chandkheda", "Adalaj Circle", "Vaishnodevi", "Khoraj"}, [2]float64{-0.8, -0.6}},
}

type demoProfile struct {
	isUni       bool
	legalName   string
	displayName string
	shortName   string
	kind        string
	board       string
	address     string
	city        string
	routePrefix string
	vehicleMake string
	campuses    []demoCampusDef
	buses       []demoBus
}

var k12DemoProfile = demoProfile{
	isUni:       false,
	legalName:   "Demo School Trust",
	displayName: "Demo School",
	shortName:   "Demo School",
	kind:        "school",
	board:       "CBSE",
	address:     "Bopal, Ahmedabad",
	city:        "Ahmedabad",
	routePrefix: "R",
	vehicleMake: "Tata Starbus 40",
	campuses:    demoCampuses,
	buses:       demoBuses,
}

var uniDemoProfile = demoProfile{
	isUni:       true,
	legalName:   "Demo University Trust",
	displayName: "Demo University",
	shortName:   "Demo Uni",
	kind:        "university",
	board:       "UGC",
	address:     "Knowledge Corridor, Gandhinagar",
	city:        "Gandhinagar",
	routePrefix: "U",
	vehicleMake: "Ashok Leyland Sunshine 40",
	campuses:    demoUniCampuses,
	buses:       demoUniBuses,
}

// Every person is a role label, never a realistic name (human decision 2026-12-19): "Student-7", "Parent A of
// Student-7", "Driver 2". A student's label is one word because units and the crew app show only the first word.
func studentLabel(n int) string { return fmt.Sprintf("Student-%d", n+1) }

// Per-bus counts: 4 stops × 4 riders = 16 students per bus, 64 in all.
const (
	demoRidersPerStop = 4
	demoDays          = 5
	stopSpacingDeg    = 0.011 // ≈ 1.2 km between stops
	stopLegS          = 360   // planned seconds between stops
)

// seedDemo creates the K-12 demo school with code `code` and its last demoDays school days, unless a school with that
// code exists (then nothing changes). now fixes "today" (IST); the history ends yesterday. One transaction.
func seedDemo(ctx context.Context, conn *pgx.Conn, code string, now time.Time, pwHash, pinHash string,
) (DemoSummary, error) {
	return seedDemoWithProfile(ctx, conn, code, now, pwHash, pinHash, k12DemoProfile)
}

// seedUniversityDemo creates the UGC university demo tenant (`institution_kind = 'university'`, student OTP &
// self-absence enabled, 32 role-labelled students with 10-digit mobiles and 24-hex UHF EPC cards, M8R.37).
func seedUniversityDemo(ctx context.Context, conn *pgx.Conn, code string, now time.Time, pwHash, pinHash string,
) (DemoSummary, error) {
	return seedDemoWithProfile(ctx, conn, code, now, pwHash, pinHash, uniDemoProfile)
}

func seedDemoWithProfile(ctx context.Context, conn *pgx.Conn, code string, now time.Time, pwHash, pinHash string,
	prof demoProfile,
) (DemoSummary, error) {
	var sum DemoSummary
	err := pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var demo bool
		err := tx.QueryRow(ctx, `SELECT id, is_demo FROM tenants WHERE code = $1`, code).Scan(&sum.TenantID, &demo)
		if err == nil && !demo {
			return fmt.Errorf("refused: school %q exists and is not a demo school", code)
		}
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		sum.Created = true
		d := &demoTx{ctx: ctx, tx: tx, now: now, pwHash: pwHash, pinHash: pinHash, sum: &sum, prof: prof}
		return d.run(code)
	})
	return sum, err
}

type demoTx struct {
	ctx             context.Context
	tx              pgx.Tx
	now             time.Time
	pwHash, pinHash string
	sum             *DemoSummary
	prof            demoProfile
	lastDay         int // index of yesterday's school day
	err             error

	tenant    int64
	campuses  []int64
	owner     int64
	managers  []int64 // per campus
	drivers   []crewRef
	attendant []crewRef
	vehicles  []int64
	routes    []demoRoute
	students  []demoStudent
}

type crewRef struct{ user, crew int64 }

type demoRoute struct {
	id, vehicle int64
	bus         int
	code        string
	toSchool    bool
	start       time.Duration // planned start after IST midnight
	stops       []demoStopRow // in driving order
	polyline    string
	distanceM   int
}

type demoStopRow struct {
	id       int64
	name     string
	lat, lon float64
	offsetS  int
}

type demoStudent struct {
	id, guardian int64
	name         string
	bus, stop    int // stop index into the bus's pickup stops
}

// q runs a statement returning one id; the first error sticks and later calls do nothing.
func (d *demoTx) q(what, sql string, args ...any) int64 {
	if d.err != nil {
		return 0
	}
	var id int64
	if err := d.tx.QueryRow(d.ctx, sql, args...).Scan(&id); err != nil {
		d.err = fmt.Errorf("%s: %w", what, err)
	}
	return id
}

func (d *demoTx) ex(what, sql string, args ...any) {
	if d.err != nil {
		return
	}
	if _, err := d.tx.Exec(d.ctx, sql, args...); err != nil {
		d.err = fmt.Errorf("%s: %w", what, err)
	}
}

func (d *demoTx) run(code string) error {
	d.school(code)
	d.staff()
	d.fleet()
	d.riders()
	days := pastSchoolDays(d.now, demoDays)
	d.lastDay = len(days) - 1
	for di, day := range days {
		d.day(di, day)
	}
	d.extras(days)
	d.sum.TenantID, d.sum.Days = d.tenant, len(days)
	return d.err
}

func (d *demoTx) school(code string) {
	d.tenant = d.q("school", `INSERT INTO tenants (code, legal_name, display_name, short_name, institution_kind, board,
		address, city, state_code, contact_name, contact_mobile, status, onboarding_stage, is_demo, notes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, '24', 'Owner', '9800000001', 'active', 'live', true,
		'staging demo data (migrate seed --staging-demo, M11.2/M8R.37); role labels, no real people')
		RETURNING id`, code, d.prof.legalName, d.prof.displayName, d.prof.shortName, d.prof.kind, d.prof.board,
		d.prof.address, d.prof.city)
	d.ex("settings", `INSERT INTO tenant_settings (tenant_id, photo_on_tap, student_login_enabled, student_self_absence)
		VALUES ($1, false, $2, $2)`, d.tenant, d.prof.isUni)
	today := d.now.In(clock.IST)
	start := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -2, 0)
	committed := len(d.prof.buses) * 4 * demoRidersPerStop
	d.ex("package", `INSERT INTO subscriptions (tenant_id, period_start, period_end, students_committed,
		price_per_student_paise) VALUES ($1, $2::date, ($2::date + interval '12 months' - interval '1 day')::date, $3,
		100000)`, d.tenant, ymd(start), committed)
	for _, c := range d.prof.campuses {
		d.campuses = append(d.campuses, d.q("campus", `INSERT INTO campuses (tenant_id, code, name, address, lat, lon)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, d.tenant, c.code, c.name, c.address, c.lat, c.lon))
	}
}

func (d *demoTx) staff() {
	user := func(campus *int64, name, mobile, role, email string) int64 {
		pw, pin := &d.pwHash, (*string)(nil)
		if role == "driver" || role == "attendant" {
			pw, pin = nil, &d.pinHash
		}
		var mail *string
		if email != "" {
			mail = &email
		}
		return d.q("user", `INSERT INTO users (tenant_id, campus_id, name, mobile, email, role, password_hash, pin_hash,
			must_change_secret) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, false) RETURNING id`,
			d.tenant, campus, name, mobile, mail, role, pw, pin)
	}
	d.owner = user(nil, "Owner", "9800000001", "owner", "owner@demo.invalid")
	user(nil, "Admin", "9800000002", "admin", "admin@demo.invalid")
	for i, n := range []string{"Transport Manager 1", "Transport Manager 2"} {
		c := d.campuses[i]
		d.managers = append(d.managers, user(&c, n, fmt.Sprintf("980000000%d", 3+i), "transport_manager", ""))
	}
	for i := range d.prof.buses {
		c := d.campuses[d.prof.buses[i].campus]
		u := user(&c, fmt.Sprintf("Driver %d", i+1), fmt.Sprintf("98000001%02d", i+1), "driver", "")
		expiry := d.now.AddDate(2, i, 0)
		if i == len(d.prof.buses)-1 {
			expiry = d.now.AddDate(0, 0, 20) // one licence renewal due soon, for the compliance view
		}
		cr := d.q("crew", `INSERT INTO crew (tenant_id, user_id, kind, licence_no, licence_expiry, badge_no,
			police_verified_on, medical_checked_on) VALUES ($1, $2, 'driver', $3, $4::date, $5,
			($6::date - interval '200 days')::date, ($6::date - interval '90 days')::date) RETURNING id`, d.tenant, u,
			fmt.Sprintf("GJ01 2015%07d", 41020+i), ymd(expiry), fmt.Sprintf("BDG-%03d", 11+i), ymd(d.now))
		d.drivers = append(d.drivers, crewRef{u, cr})
		u = user(&c, fmt.Sprintf("Attendant %d", i+1), fmt.Sprintf("98000002%02d", i+1), "attendant", "")
		cr = d.q("crew", `INSERT INTO crew (tenant_id, user_id, kind, police_verified_on) VALUES ($1, $2, 'attendant',
			($3::date - interval '150 days')::date) RETURNING id`, d.tenant, u, ymd(d.now))
		d.attendant = append(d.attendant, crewRef{u, cr})
	}
}

func (d *demoTx) fleet() {
	for i, b := range d.prof.buses {
		c := d.prof.campuses[b.campus]
		fitness := d.now.AddDate(0, 8+i, 0)
		if i == 1 {
			fitness = d.now.AddDate(0, 0, 12) // due soon
		}
		v := d.q("bus", `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, make_model, seats, fitness_expiry,
			insurance_expiry, permit_expiry, puc_expiry) VALUES ($1, $2, $3, $4, $5, 40, $6::date,
			($7::date + interval '7 months')::date, ($7::date + interval '11 months')::date,
			($7::date + interval '3 months')::date) RETURNING id`, d.tenant, d.campuses[b.campus], b.reg, b.label,
			d.prof.vehicleMake, ymd(fitness), ymd(d.now))
		d.vehicles = append(d.vehicles, v)
		d.ex("roster", `INSERT INTO vehicle_rosters (tenant_id, vehicle_id, ver) VALUES ($1, $2, 1)`, d.tenant, v)

		// Pickup stops, farthest first, on a line from the campus; then the gate.
		var pickups []demoStop
		n := len(b.stops)
		for k, name := range b.stops {
			f := float64(n-k) * stopSpacingDeg
			pickups = append(pickups, demoStop{name, round5(c.lat + b.dir[0]*f), round5(c.lon + b.dir[1]*f)})
		}
		gate := demoStop{c.name + " gate", c.lat, c.lon}
		for _, toSchool := range []bool{true, false} {
			path := append(append([]demoStop{}, pickups...), gate)
			rc, name, start := fmt.Sprintf("%s-%02d", d.prof.routePrefix, i+1), b.label+" morning", 7*time.Hour+time.Duration(i)*5*time.Minute
			if !toSchool {
				path = append([]demoStop{gate}, reverse(pickups)...)
				pmBase := 13*time.Hour + 30*time.Minute
				if d.prof.isUni {
					pmBase = 17 * time.Hour
				}
				rc, name, start = fmt.Sprintf("%s-%02dP", d.prof.routePrefix, i+1), b.label+" afternoon", pmBase+
					time.Duration(i)*5*time.Minute
			}
			dir := "from_school"
			if toSchool {
				dir = "to_school"
			}
			r := demoRoute{bus: i, code: rc, toSchool: toSchool, start: start, vehicle: v}
			pts := make([][2]float64, len(path))
			for k, s := range path {
				pts[k] = [2]float64{s.lat, s.lon}
			}
			r.polyline, r.distanceM = encodePolyline(pts), int(pathMetres(pts))
			r.id = d.q("route", `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id,
				driver_crew_id, attendant_crew_id, planned_start, polyline, distance_m)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::time, $10, $11) RETURNING id`, d.tenant, d.campuses[b.campus],
				rc, name, dir, v, d.drivers[i].crew, d.attendant[i].crew, fmtClock(start), r.polyline, r.distanceM)
			for k, s := range path {
				radius := 60
				if s == gate {
					radius = 120
				}
				id := d.q("stop", `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, radius_m, planned_offset_s)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, d.tenant, r.id, k+1, s.name, s.lat, s.lon,
					radius, k*stopLegS)
				r.stops = append(r.stops, demoStopRow{id, s.name, s.lat, s.lon, k * stopLegS})
			}
			d.routes = append(d.routes, r)
		}
	}
}

// routeOf returns the bus's morning or afternoon route.
func (d *demoTx) routeOf(bus int, toSchool bool) *demoRoute {
	for i := range d.routes {
		if d.routes[i].bus == bus && d.routes[i].toSchool == toSchool {
			return &d.routes[i]
		}
	}
	panic("demo: no route") // unreachable: fleet makes both for every bus
}

// stopID is the id of a pickup stop (index into the bus's pickups) on one of its routes.
func (r *demoRoute) stopID(pickup int) int64 {
	if r.toSchool {
		return r.stops[pickup].id
	}
	return r.stops[len(r.stops)-1-pickup].id
}

func (d *demoTx) riders() {
	n := 0
	langs := []string{"en", "gu", "hi"}
	for bi, b := range d.prof.buses {
		am, pm := d.routeOf(bi, true), d.routeOf(bi, false)
		for si := range b.stops {
			var sibling, siblingG2 int64 // the first two riders of every second stop are siblings: one family
			for k := range demoRidersPerStop {
				name := studentLabel(n)
				admNo := fmt.Sprintf("DS-%04d", 1001+n)
				className := fmt.Sprintf("Grade %d", 1+n%10)
				section := string(rune('A' + n%3))
				cardUID := fmt.Sprintf("DE%06X", 0x100+n)
				var stuMobile *string
				appAccess := false
				lang := langs[n%3]
				if d.prof.isUni {
					admNo = fmt.Sprintf("DU-%04d", 2001+n)
					className = fmt.Sprintf("B.Tech Y%d", 1+n%4)
					section = fmt.Sprintf("Sem %d", 1+n%8)
					cardUID = fmt.Sprintf("E2801170200000000000%04X", 0x2001+n)
					m := fmt.Sprintf("92000%05d", n+1)
					stuMobile = &m
					appAccess = true
				}
				st := d.q("student", `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, section,
					to_route_id, to_stop_id, from_route_id, from_stop_id, mobile, app_access, language)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
					RETURNING id`, d.tenant, d.campuses[b.campus], admNo, name, className, section,
					am.id, am.stopID(si), pm.id, pm.stopID(si), stuMobile, appAccess, lang)
				d.ex("card", `INSERT INTO rfid_cards (tenant_id, student_id, uid, issued_at)
					VALUES ($1, $2, $3, $4::timestamptz - interval '60 days')`, d.tenant, st, cardUID, d.now)
				var primary int64
				if k == 1 && si%2 == 0 {
					primary = sibling
					d.ex("link", `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
						VALUES ($1, $2, $3, 'mother', true)`, d.tenant, st, primary)
					if siblingG2 != 0 { // both parents see both children
						d.ex("link", `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
							VALUES ($1, $2, $3, 'father', false)`, d.tenant, st, siblingG2)
					}
				} else {
					primary = d.q("guardian", `INSERT INTO guardians (tenant_id, name, mobile, language)
						VALUES ($1, $2, $3, $4) RETURNING id`, d.tenant, "Parent A of "+name,
						fmt.Sprintf("91000%05d", 2*n+1), langs[n%3])
					d.ex("link", `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
						VALUES ($1, $2, $3, 'mother', true)`, d.tenant, st, primary)
					d.sum.Guardians++
					if n%2 == 0 { // a second guardian for every other family
						g2 := d.q("guardian", `INSERT INTO guardians (tenant_id, name, mobile, language)
							VALUES ($1, $2, $3, $4) RETURNING id`, d.tenant,
							"Parent B of "+name, fmt.Sprintf("91000%05d", 2*n+2), langs[n%3])
						d.ex("link", `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
							VALUES ($1, $2, $3, 'father', false)`, d.tenant, st, g2)
						d.sum.Guardians++
						if k == 0 {
							siblingG2 = g2
						}
					}
				}
				switch k {
				case 0:
					sibling = primary
				case 1:
					siblingG2 = 0
				}
				d.students = append(d.students, demoStudent{id: st, guardian: primary, name: name, bus: bi, stop: si})
				n++
			}
		}
	}
	d.sum.Students = n
}

// absent reports whether student s is absent on day index di (two absences a day, none on the same bus twice).
func absent(di, s, total int) bool {
	return s == (di*7+3)%total || s == (di*11+21)%total
}

func (d *demoTx) day(di int, day time.Time) {
	total := len(d.students)
	for s := range d.students {
		if absent(di, s, total) {
			reasons := []string{"Unwell", "Family function", "Doctor's appointment"}
			st := d.students[s]
			d.ex("absence", `INSERT INTO absences (tenant_id, student_id, on_date, direction, guardian_id, reason, created_at)
				VALUES ($1, $2, $3::date, 'both', $4, $5, $6)`, d.tenant, st.id, ymd(day), st.guardian,
				reasons[(di+s)%len(reasons)], day.Add(-4*time.Hour))
		}
	}
	for ri := range d.routes {
		r := &d.routes[ri]
		lateMin := (di*3 + r.bus*2) % 6
		if di == 1 && ri == 2 { // one late start, raised by the worker in real life
			lateMin = 14
		}
		start := day.Add(r.start + time.Duration(lateMin)*time.Minute)
		last := r.stops[len(r.stops)-1].offsetS
		end := start.Add(time.Duration(last+90) * time.Second)
		trip := d.q("trip", `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, driver_crew_id,
			attendant_crew_id, status, started_at, started_by, ended_at, ended_by, inspection_ok, distance_m, path)
			VALUES ($1, $2, $3::date, $4, $5, $6, 'completed', $7, 'driver_app', $8, 'driver_app', true, $9, $10)
			RETURNING id`, d.tenant, r.id, ymd(day), r.vehicle, d.drivers[r.bus].crew, d.attendant[r.bus].crew, start, end,
			r.distanceM, r.polyline)
		d.sum.Trips++
		arrive := make([]time.Time, len(r.stops))
		for k, st := range r.stops {
			arrive[k] = start.Add(time.Duration(st.offsetS+(k*di)%40) * time.Second)
			d.ex("trip stop", `INSERT INTO trip_stops (tenant_id, trip_id, stop_id, arrived_at, departed_at)
				VALUES ($1, $2, $3, $4, $5)`, d.tenant, trip, st.id, arrive[k], arrive[k].Add(70*time.Second))
		}
		// One afternoon the unit missed a rider's alight: no alight boarding, and a not_dropped alert (alertsFor).
		var missed int64
		if di == 0 && ri == 3 {
			for s, st := range d.students {
				if st.bus == r.bus && !absent(di, s, total) {
					missed = st.id
					break
				}
			}
		}
		for s, st := range d.students {
			if st.bus != r.bus || absent(di, s, total) {
				continue
			}
			pick := st.stop
			gate := len(r.stops) - 1
			if !r.toSchool {
				pick, gate = len(r.stops)-1-st.stop, 0
			}
			board, alight := pick, gate
			if !r.toSchool {
				board, alight = gate, pick
			}
			for _, ev := range []struct {
				kind string
				at   int
			}{{"board", board}, {"alight", alight}} {
				if ev.kind == "alight" && st.id == missed {
					continue
				}
				stop := r.stops[ev.at]
				at := arrive[ev.at].Add(time.Duration(15+3*(s%5)) * time.Second)
				method, by := "rfid", (*int64)(nil)
				if ev.kind == "board" && s == (di*5+1)%total { // the attendant marked one rider by hand
					method, by = "manual", &d.attendant[r.bus].user
				}
				d.ex("boarding", `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, stop_id, lat, lon,
					source_key, by_user_id) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, d.tenant, trip, st.id,
					ev.kind, method, at, stop.id, stop.lat, stop.lon, fmt.Sprintf("demo:%d:%d:%s", trip, st.id, ev.kind), by)
				d.sum.Boardings++
			}
		}
		d.alertsFor(di, ri, trip, start, r, missed)
	}
}

// alertsFor adds the week's alerts: older ones resolved, yesterday's still open.
func (d *demoTx) alertsFor(di, ri int, trip int64, start time.Time, r *demoRoute, missed int64) {
	type alert struct {
		kind, severity string
		at             time.Time
		lat, lon       float64
		student        *int64
		details        map[string]any
	}
	var list []alert
	mid := r.stops[len(r.stops)/2]
	openOverspeedRoute := 4
	devRoute := 6
	if d.prof.isUni {
		openOverspeedRoute = 3
		devRoute = 1
	}
	switch {
	case di == 1 && ri == 2:
		planned := start.Add(-14 * time.Minute)
		list = append(list, alert{"late_start", "high", planned.Add(10 * time.Minute), 0, 0, nil,
			map[string]any{"planned_start": planned, "started_at": start}})
	case di == 2 && ri == 0, di == d.lastDay && ri == openOverspeedRoute:
		at := start.Add(9 * time.Minute)
		list = append(list, alert{"overspeed", "normal", at, mid.lat, mid.lon, nil,
			map[string]any{"limit_kmph": 40, "max": 52.5, "started_at": at, "last_at": at.Add(40 * time.Second),
				"ended_at": at.Add(40 * time.Second)}})
	case di == 3 && ri == devRoute:
		at := start.Add(12 * time.Minute)
		list = append(list, alert{"route_deviation", "high", at, mid.lat + 0.004, mid.lon, nil,
			map[string]any{"threshold_m": 300, "max": 620.0, "started_at": at, "last_at": at.Add(3 * time.Minute),
				"ended_at": at.Add(3 * time.Minute)}})
	case missed != 0:
		list = append(list, alert{"not_dropped", "high", start.Add(30 * time.Minute), 0, 0, &missed,
			map[string]any{"note": "the attendant confirmed the drop by phone"}})
	}
	yesterday := di == d.lastDay
	for i, a := range list {
		status, by, at := "resolved", &d.managers[d.prof.buses[r.bus].campus], a.at.Add(20*time.Minute)
		resolution := "Spoke to the driver; noted."
		if yesterday {
			status, by, resolution = "open", nil, ""
		}
		var lat, lon *float64
		if a.lat != 0 {
			lat, lon = &a.lat, &a.lon
		}
		det, err := json.Marshal(a.details)
		if err != nil {
			d.err = err
			return
		}
		var res *string
		var resAt *time.Time
		if by != nil {
			res, resAt = &resolution, &at
		}
		d.ex("alert", `INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, student_id, at, lat, lon,
			details, source, source_key, status, acknowledged_by, acknowledged_at, resolved_by, resolved_at, resolution)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'system', $11, $12, $13, $14, $13, $14, $15)`, d.tenant,
			a.kind, a.severity, r.vehicle, trip, a.student, a.at, lat, lon, det,
			fmt.Sprintf("demo:%s:%d:%d", a.kind, trip, i), status, by, resAt, res)
	}
}

// extras: incidents, requests, announcements and an absence for tomorrow.
func (d *demoTx) extras(days []time.Time) {
	if len(days) == 0 {
		return
	}
	at := func(di int, h time.Duration) time.Time { return days[di].Add(h) }
	trip := func(di int, route string) *int64 {
		var id int64
		for _, r := range d.routes {
			if r.code == route {
				id = d.q("incident trip", `SELECT id FROM trips WHERE tenant_id = $1 AND route_id = $2 AND service_date = $3::date`,
					d.tenant, r.id, ymd(days[di]))
			}
		}
		return &id
	}
	last := len(days) - 1
	type incident struct {
		di                 int
		route              string
		bus                int
		kind, desc, status string
		resolution         *string
	}
	done1, done2 := "Replacement tyre fitted; trip resumed after 25 minutes.", "Traffic police diverted the bus."
	incList := []incident{
		{0, "R-02", 1, "breakdown", "Rear tyre puncture near Drive-In; children kept inside the bus.", "resolved", &done1},
		{2, "R-03P", 2, "traffic", "Road closed for a procession at Anandnagar; took the service road.", "resolved", &done2},
		{last, "R-04", 3, "student_issue", "Two children argued over seats; separated by the attendant.", "open", nil},
	}
	if d.prof.isUni {
		incList = []incident{
			{0, "U-01", 0, "breakdown", "Coolant hose clamp replaced at Kudasan; shuttle resumed.", "resolved", &done1},
			{2, "U-02P", 1, "traffic", "Convocation traffic near Sargasan Cross Road; took service lane.", "resolved", &done2},
			{last, "U-02", 1, "other", "Front pass reader bracket tightened at campus gate.", "open", nil},
		}
	}
	for _, in := range incList {
		d.ex("incident", `INSERT INTO incidents (tenant_id, trip_id, vehicle_id, kind, description, status, reported_by,
			at, resolution) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, d.tenant, trip(in.di, in.route),
			d.vehicles[in.bus], in.kind, in.desc, in.status, d.drivers[in.bus].user, at(in.di, 8*time.Hour), in.resolution)
	}

	st := func(i int) demoStudent { return d.students[i%len(d.students)] }
	type request struct {
		s            int
		kind, status string
		details      map[string]any
		response     string
		di           int
	}
	other := d.routeOf(st(9).bus, true)
	for _, rq := range []request{
		{9, "stop_change", "open", map[string]any{"direction": "to_school", "stop_id": other.stops[0].id,
			"stop_name": other.stops[0].name, "note": "We are moving house next week."}, "", last},
		{14, "pickup_person", "approved", map[string]any{"name": "Pickup Person", "mobile": "9100099001",
			"relation": "grandparent", "note": "Grandfather picks up on Fridays."}, "Approved. Please carry an ID.", 1},
		{27, "contact", "closed", map[string]any{"note": "Please update my office number.", "mobile": "9100099002"},
			"Updated.", 2},
		{40, "other", "rejected", map[string]any{"note": "Can the bus wait 5 more minutes at our stop?"},
			"Sorry, the bus can't wait longer: it would make other children late.", 3},
	} {
		s := st(rq.s)
		det, err := json.Marshal(rq.details)
		if err != nil {
			d.err = err
			return
		}
		var by *int64
		var resp *string
		var handled *time.Time
		if rq.status != "open" {
			h := at(rq.di, 11*time.Hour)
			by, resp, handled = &d.managers[d.prof.buses[s.bus].campus], &rq.response, &h
		}
		d.ex("request", `INSERT INTO requests (tenant_id, student_id, guardian_id, kind, details, status, handled_by,
			handled_at, response, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, d.tenant, s.id,
			s.guardian, rq.kind, det, rq.status, by, handled, resp, at(rq.di, 9*time.Hour))
	}

	annBusIdx := 2
	if d.prof.isUni {
		annBusIdx = 1
	}
	rTarget := d.routeOf(annBusIdx, true).id
	annList := []struct {
		campus, route *int64
		title, body   string
		di            int
	}{
		{nil, nil, "Annual day: buses leave at 4 pm", "On the annual day, afternoon buses leave at 4 pm instead of 1:30 pm.", 0},
		{&d.campuses[0], nil, "New stop at Iscon Cross Road", "Bus 1 now also stops at Iscon Cross Road from Monday.", 2},
		{nil, &rTarget, "Bus 3: road work at Anandnagar", "Bus 3 may run 10 minutes late this week because of road work.", last},
	}
	if d.prof.isUni {
		annList = []struct {
			campus, route *int64
			title, body   string
			di            int
		}{
			{nil, nil, "Convocation day: evening shuttles depart at 5:30 pm", "Evening campus shuttles depart 30 minutes after convocation ends.", 0},
			{&d.campuses[0], nil, "Shuttle 1: Gift City Metro pickup bay", "Shuttle 1 boards outside Exit B at Gift City Metro from Monday.", 2},
			{nil, &rTarget, "Shuttle 2: road work near Sargasan", "Shuttle 2 may run 10 minutes late this week due to flyover work.", last},
		}
	}
	for _, a := range annList {
		d.ex("announcement", `INSERT INTO announcements (tenant_id, campus_id, route_id, title, body, created_by, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, d.tenant, a.campus, a.route, a.title, a.body, d.owner, at(a.di, 10*time.Hour))
	}

	tomorrow := istMidnight(d.now).AddDate(0, 0, 1)
	s := st(33)
	d.ex("absence", `INSERT INTO absences (tenant_id, student_id, on_date, direction, guardian_id, reason)
		VALUES ($1, $2, $3::date, 'to_school', $4, 'Dentist in the morning; school by car')`, d.tenant, s.id, ymd(tomorrow),
		s.guardian)
	if d.prof.isUni {
		sSelf := st(0) // Student-1 (9200000001): standing student-marked self-absence for tomorrow
		d.ex("student self-absence", `INSERT INTO absences (tenant_id, student_id, on_date, direction, by_student, reason)
			VALUES ($1, $2, $3::date, 'from_school', true, 'Evening project lab; returning separately')`,
			d.tenant, sSelf.id, ymd(tomorrow))
	}
}

// ── helpers ──

// istMidnight is the start of now's IST day.
func istMidnight(now time.Time) time.Time {
	t := now.In(clock.IST)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, clock.IST)
}

// pastSchoolDays are the n Monday–Friday dates before now's IST day, oldest first (IST midnights).
func pastSchoolDays(now time.Time, n int) []time.Time {
	var out []time.Time
	for t := istMidnight(now).AddDate(0, 0, -1); len(out) < n; t = t.AddDate(0, 0, -1) {
		if wd := t.Weekday(); wd != time.Saturday && wd != time.Sunday {
			out = append([]time.Time{t}, out...)
		}
	}
	return out
}

// ymd is a date parameter as text, so the IST day is what Postgres stores whatever the session time zone.
func ymd(t time.Time) string { return t.In(clock.IST).Format(time.DateOnly) }

func fmtClock(d time.Duration) string {
	return fmt.Sprintf("%02d:%02d", int(d.Hours()), int(d.Minutes())%60)
}

func reverse(s []demoStop) []demoStop {
	out := make([]demoStop, len(s))
	for i, v := range s {
		out[len(s)-1-i] = v
	}
	return out
}

func round5(f float64) float64 { return math.Round(f*1e5) / 1e5 }

// encodePolyline is Google's encoded polyline (precision 5), what routes.polyline holds.
func encodePolyline(pts [][2]float64) string {
	var b strings.Builder
	var pLat, pLon int64
	enc := func(v int64) {
		u := v << 1
		if v < 0 {
			u = ^u
		}
		for u >= 0x20 {
			b.WriteByte(byte((0x20 | (u & 0x1f)) + 63))
			u >>= 5
		}
		b.WriteByte(byte(u + 63))
	}
	for _, p := range pts {
		lat, lon := int64(math.Round(p[0]*1e5)), int64(math.Round(p[1]*1e5))
		enc(lat - pLat)
		enc(lon - pLon)
		pLat, pLon = lat, lon
	}
	return b.String()
}

// pathMetres is the great-circle length of the path.
func pathMetres(pts [][2]float64) float64 {
	const r = 6371000.0
	var m float64
	for i := 1; i < len(pts); i++ {
		la1, la2 := pts[i-1][0]*math.Pi/180, pts[i][0]*math.Pi/180
		dla, dlo := la2-la1, (pts[i][1]-pts[i-1][1])*math.Pi/180
		h := math.Sin(dla/2)*math.Sin(dla/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dlo/2)*math.Sin(dlo/2)
		m += 2 * r * math.Asin(math.Sqrt(h))
	}
	return m
}

type liveStopRow struct {
	id       int64
	lat, lon float64
	offsetS  int
}

type liveNoticePayload struct {
	TenantID  int64    `json:"tn"`
	VehicleID int64    `json:"vh"`
	UnitID    int64    `json:"un"`
	TripID    *int64   `json:"tr,omitempty"`
	At        int64    `json:"at"`
	Lat       float64  `json:"la"`
	Lon       float64  `json:"lo"`
	SpeedKmh  *float64 `json:"sp,omitempty"`
	Heading   *int     `json:"hd,omitempty"`
	Online    bool     `json:"on"`
}

// refreshDemoLive idempotently switches tenant_settings.live_location on for a demo tenant, ensures every active
// demo bus has an installed simulator-compatible unit (hw_rev = 'sim', 4-antenna online status), starts today's
// morning trip (even on weekends), records boardings at the first two stops, and writes a fresh vehicle_live fix
// (+ NOTIFY sf_live) so OpenStreetMap fleet and rider tracking views render moving buses immediately on staging.
func refreshDemoLive(ctx context.Context, conn *pgx.Conn, tenantID int64, now time.Time, secretHash string) error {
	return pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var isDemo bool
		if err := tx.QueryRow(ctx, `SELECT is_demo FROM tenants WHERE id = $1`, tenantID).Scan(&isDemo); err != nil {
			return err
		}
		if !isDemo {
			return fmt.Errorf("refused: tenant %d is not a demo tenant", tenantID)
		}
		if _, err := tx.Exec(ctx, `UPDATE tenant_settings SET live_location = true, updated_at = $2 WHERE tenant_id = $1`,
			tenantID, now); err != nil {
			return fmt.Errorf("enable live_location: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE alerts SET status = 'resolved', resolved_at = $2,
				resolution = 'Unit reconnected on staging live refresh'
			WHERE tenant_id = $1 AND kind = 'unit_offline' AND status <> 'resolved'`,
			tenantID, now); err != nil {
			return fmt.Errorf("resolve stale demo unit_offline alerts: %w", err)
		}

		vRows, err := tx.Query(ctx, `SELECT id FROM vehicles WHERE tenant_id = $1 AND status = 'active' ORDER BY id`, tenantID)
		if err != nil {
			return err
		}
		var vehicles []int64
		for vRows.Next() {
			var id int64
			if err := vRows.Scan(&id); err != nil {
				vRows.Close()
				return err
			}
			vehicles = append(vehicles, id)
		}
		vRows.Close()
		if err := vRows.Err(); err != nil {
			return err
		}

		today := ymd(now)
		const onlineStatus = `{"v":1,"online":true,"rdr":{"ok":true,"ant":"1111"}}`

		for vi, vehID := range vehicles {
			var unitID int64
			err := tx.QueryRow(ctx, `SELECT id FROM bus_units
				WHERE tenant_id = $1 AND vehicle_id = $2 AND status = 'installed'`, tenantID, vehID).Scan(&unitID)
			switch {
			case err == nil:
				if _, err := tx.Exec(ctx, `UPDATE bus_units SET last_seen_at = $2, last_status = $3::jsonb WHERE id = $1`,
					unitID, now, onlineStatus); err != nil {
					return fmt.Errorf("refresh unit %d: %w", unitID, err)
				}
			case errors.Is(err, pgx.ErrNoRows):
				uid := fmt.Sprintf("SB-%06X", int((tenantID*16+int64(vi+1))&0xFFFFFF))
				allocAt := now.Add(-24 * time.Hour)
				if err := tx.QueryRow(ctx, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status,
						allocated_at, installed_at, last_seen_at, last_status)
					VALUES ($1, 'sim', $2, $3, $4, 'installed', $5, $5, $6, $7::jsonb)
					ON CONFLICT (uid) DO UPDATE
						SET tenant_id = EXCLUDED.tenant_id,
						    vehicle_id = EXCLUDED.vehicle_id,
						    status = 'installed',
						    allocated_at = COALESCE(bus_units.allocated_at, EXCLUDED.allocated_at),
						    installed_at = COALESCE(bus_units.installed_at, EXCLUDED.installed_at),
						    last_seen_at = EXCLUDED.last_seen_at,
						    last_status = EXCLUDED.last_status
					RETURNING id`, uid, secretHash, tenantID, vehID, allocAt, now, onlineStatus).Scan(&unitID); err != nil {
					return fmt.Errorf("install demo unit %s: %w", uid, err)
				}
			default:
				return err
			}

			var routeID int64
			var driverCrew, attendantCrew *int64
			err = tx.QueryRow(ctx, `SELECT id, driver_crew_id, attendant_crew_id FROM routes
				WHERE tenant_id = $1 AND vehicle_id = $2 AND direction = 'to_school' AND is_active
				ORDER BY id LIMIT 1`, tenantID, vehID).Scan(&routeID, &driverCrew, &attendantCrew)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}

			var tripID int64
			var activeRouteID int64
			var startedAt time.Time
			wantStart := now.Add(-time.Duration(12+vi*2) * time.Minute)
			err = tx.QueryRow(ctx, `SELECT id, route_id, coalesce(started_at, $3) FROM trips
				WHERE tenant_id = $1 AND vehicle_id = $2 AND status = 'started'`,
				tenantID, vehID, wantStart).Scan(&tripID, &activeRouteID, &startedAt)
			switch {
			case err == nil:
				if startedAt.After(now) {
					startedAt = wantStart
				}
				if _, err := tx.Exec(ctx, `UPDATE trips SET unit_id = $3, started_at = $4 WHERE tenant_id = $1 AND id = $2`,
					tenantID, tripID, unitID, startedAt); err != nil {
					return err
				}
			case errors.Is(err, pgx.ErrNoRows):
				activeRouteID = routeID
				startedAt = wantStart
				if err := tx.QueryRow(ctx, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id,
						driver_crew_id, attendant_crew_id, status, started_at, started_by, inspection_ok)
					VALUES ($1, $2, $3::date, $4, $5, $6, $7, 'started', $8, 'unit', true)
					ON CONFLICT (tenant_id, route_id, service_date) DO UPDATE
						SET status = 'started',
						    vehicle_id = EXCLUDED.vehicle_id,
						    unit_id = EXCLUDED.unit_id,
						    started_at = EXCLUDED.started_at,
						    started_by = 'unit',
						    ended_at = NULL,
						    ended_by = NULL,
						    version = trips.version + 1
					RETURNING id`,
					tenantID, routeID, today, vehID, unitID, driverCrew, attendantCrew, startedAt).Scan(&tripID); err != nil {
					return fmt.Errorf("start demo trip on route %d: %w", routeID, err)
				}
			default:
				return err
			}

			sRows, err := tx.Query(ctx, `SELECT id, lat, lon, planned_offset_s FROM stops
				WHERE tenant_id = $1 AND route_id = $2 AND is_active ORDER BY seq`, tenantID, activeRouteID)
			if err != nil {
				return err
			}
			var stops []liveStopRow
			for sRows.Next() {
				var st liveStopRow
				if err := sRows.Scan(&st.id, &st.lat, &st.lon, &st.offsetS); err != nil {
					sRows.Close()
					return err
				}
				stops = append(stops, st)
			}
			sRows.Close()
			if err := sRows.Err(); err != nil {
				return err
			}
			if len(stops) == 0 {
				continue
			}

			reached := min(2, len(stops)-1)
			if reached < 1 {
				reached = 1
			}
			reachedStopIDs := make([]int64, 0, reached)
			for si := 0; si < reached; si++ {
				arr := startedAt.Add(time.Duration(stops[si].offsetS) * time.Second)
				if arr.After(now.Add(-2 * time.Minute)) {
					arr = startedAt.Add(time.Duration(si*3+1) * time.Minute)
				}
				dep := arr.Add(45 * time.Second)
				if _, err := tx.Exec(ctx, `INSERT INTO trip_stops (tenant_id, trip_id, stop_id, arrived_at, departed_at)
					VALUES ($1, $2, $3, $4, $5)
					ON CONFLICT (tenant_id, trip_id, stop_id) DO UPDATE
						SET arrived_at = EXCLUDED.arrived_at, departed_at = EXCLUDED.departed_at`,
					tenantID, tripID, stops[si].id, arr, dep); err != nil {
					return fmt.Errorf("trip stop %d: %w", stops[si].id, err)
				}
				reachedStopIDs = append(reachedStopIDs, stops[si].id)
			}

			if _, err := tx.Exec(ctx, `INSERT INTO boardings (tenant_id, trip_id, student_id, unit_id, kind, method,
					at, stop_id, lat, lon, source_key)
				SELECT s.tenant_id, $2, s.id, $3, 'board', 'rfid',
				       ts.arrived_at + interval '15 seconds', s.to_stop_id, st.lat, st.lon,
				       'demo-live:' || $2::text || ':' || s.id::text || ':board'
				FROM students s
				JOIN stops st ON st.tenant_id = s.tenant_id AND st.id = s.to_stop_id
				JOIN trip_stops ts ON ts.tenant_id = s.tenant_id AND ts.trip_id = $2 AND ts.stop_id = s.to_stop_id
				WHERE s.tenant_id = $1 AND s.status = 'active' AND s.transport
				  AND s.to_route_id = $4 AND s.to_stop_id = ANY($5)
				  AND NOT EXISTS (
				      SELECT 1 FROM absences ab
				      WHERE ab.tenant_id = s.tenant_id AND ab.student_id = s.id AND ab.on_date = $6::date
				        AND ab.direction IN ('to_school', 'both')
				  )
				ON CONFLICT (tenant_id, source_key) DO NOTHING`,
				tenantID, tripID, unitID, activeRouteID, reachedStopIDs, today); err != nil {
				return fmt.Errorf("live boardings on trip %d: %w", tripID, err)
			}

			fromIdx := reached - 1
			toIdx := min(reached, len(stops)-1)
			fromSt, toSt := stops[fromIdx], stops[toIdx]
			const frac = 0.55
			lat := round5(fromSt.lat + (toSt.lat-fromSt.lat)*frac)
			lon := round5(fromSt.lon + (toSt.lon-fromSt.lon)*frac)
			brg := int(math.Round(math.Atan2(toSt.lon-fromSt.lon, toSt.lat-fromSt.lat)*180/math.Pi)) % 360
			if brg < 0 {
				brg += 360
			}
			hdg16 := int16(brg)
			spd32 := float32(26 + (vi%4)*3)
			spd64 := float64(spd32)
			fixAt := now.Add(-15 * time.Second)
			if !fixAt.After(startedAt) {
				fixAt = startedAt.Add(time.Second)
			}
			nextStopID := toSt.id
			etaNext := now.Add(3 * time.Minute)

			if _, err := tx.Exec(ctx, `INSERT INTO vehicle_live (tenant_id, vehicle_id, unit_id, trip_id, at, lat, lon,
					speed_kmh, heading, next_stop_id, eta_next_at, online)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, true)
				ON CONFLICT (tenant_id, vehicle_id) DO UPDATE
					SET unit_id = EXCLUDED.unit_id,
					    trip_id = EXCLUDED.trip_id,
					    at = EXCLUDED.at,
					    lat = EXCLUDED.lat,
					    lon = EXCLUDED.lon,
					    speed_kmh = EXCLUDED.speed_kmh,
					    heading = EXCLUDED.heading,
					    next_stop_id = EXCLUDED.next_stop_id,
					    eta_next_at = EXCLUDED.eta_next_at,
					    online = true`,
				tenantID, vehID, unitID, tripID, fixAt, lat, lon, spd32, hdg16, nextStopID, etaNext); err != nil {
				return fmt.Errorf("upsert vehicle_live for vehicle %d: %w", vehID, err)
			}

			noticeBytes, err := json.Marshal(liveNoticePayload{
				TenantID:  tenantID,
				VehicleID: vehID,
				UnitID:    unitID,
				TripID:    &tripID,
				At:        fixAt.Unix(),
				Lat:       lat,
				Lon:       lon,
				SpeedKmh:  &spd64,
				Heading:   &brg,
				Online:    true,
			})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `SELECT pg_notify('sf_live', $1)`, string(noticeBytes)); err != nil {
				return err
			}
		}
		return nil
	})
}
