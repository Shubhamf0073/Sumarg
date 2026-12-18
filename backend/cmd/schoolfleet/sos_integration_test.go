//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	crewsos "github.com/Shubhamf0073/previa-school-fleet/backend/internal/driver/sos"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/alerts"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/worker"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

func sosCall(tok, install, key string, body any) call {
	c := crewPost(tok, install, crewsos.Path, body)
	if key != "" {
		c.headers["Idempotency-Key"] = key
	}
	return c
}

func ackPath(id int64) string { return strings.Replace(alerts.PathAck, "{id}", fmt.Sprint(id), 1) }

// TestSOS: an SOS from the unit's button or the driver app raises a critical alert and pushes the campus's owner/
// admin/transport managers at once and again every minute — a unit's SOS_CLEAR doesn't stop it — until someone
// acknowledges it in the portal, whose siren lists it meanwhile (docs/05 §7; human decisions 2026-12-16). Every school
// on its own data; a campus user sees only their campus's.
func TestSOS(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	ca, cb := e.crewSchool(t, a), e.crewSchool(t, b)
	mainA := e.campusOf(t, a)
	var eastA int64
	e.q(t, `INSERT INTO campuses (tenant_id, code, name, lat, lon) VALUES ($1, 'EAST', 'East', 23.1, 72.6) RETURNING id`,
		&eastA, a.id)
	oa, ob := e.owner(t, a), e.owner(t, b)
	tmMain := e.staffSession(t, a, "transport_manager", &mainA)
	tmEast := e.staffSession(t, a, "transport_manager", &eastA)
	e.exec(t, `INSERT INTO users (tenant_id, name, mobile, role, password_hash, is_active)
		VALUES ($1, 'Gone', $2, 'admin', 'x', false)`, a.id, randomMobile(t))
	// A's staff who see bus 1 (main campus): every active owner/admin/transport manager of main or all campuses.
	staffA := e.count(t, `SELECT count(*) FROM users WHERE tenant_id = $1 AND is_active
		AND role IN ('owner', 'admin', 'transport_manager') AND (campus_id IS NULL OR campus_id = $2)`, a.id, mainA)
	if staffA < 2 {
		t.Fatalf("staff of A = %d", staffA)
	}
	pushes := func(alert int64) (n int, rounds []string) {
		var raw string
		e.q(t, `SELECT count(*) || '|' || coalesce(string_agg(DISTINCT title || '#' || (data->>'round'), ',' ORDER BY title || '#' || (data->>'round')), '')
			FROM notifications WHERE event = 'sos' AND (data->>'alert_id')::bigint = $1`, &raw, alert)
		p := strings.SplitN(raw, "|", 2)
		_, _ = fmt.Sscan(p[0], &n)
		if p[1] != "" {
			rounds = strings.Split(p[1], ",")
		}
		return n, rounds
	}
	sirenIDs := func(p portal) []int64 {
		r := e.do(t, schoolCall(p, http.MethodGet, alerts.PathSOS, nil))
		wantCode(t, "siren list", r, http.StatusOK, "")
		return listIDs(t, r)
	}

	// ── Unit SOS (A) on the running trip: alert + one urgent push per staff member who sees the bus, at once. ──
	e.exec(t, `UPDATE trips SET status = 'started', started_at = now() - interval '5 minutes', started_by = 'admin'
		WHERE id = $1`, ca.t1)
	var uidA string
	e.q(t, `SELECT uid FROM bus_units WHERE id = $1`, &uidA, ca.unit)
	store := ingest.DBPipeline{DB: ingest.InPlatform(e.plat), FilesDir: t.TempDir()}
	unitA := ingest.Unit{ID: ca.unit, UID: uidA, TenantID: a.id, VehicleID: &ca.bus, Status: "installed"}
	now := time.Now()
	lat, lon := 23.01, 72.5
	sosEv := ingest.Event{Seq: 1, At: now.Add(-2 * time.Second), Kind: "SOS", Lat: &lat, Lon: &lon,
		D: []byte(`{"src":"btn1"}`)}
	if _, err := store.StoreEvents(ctx, unitA, []ingest.Event{sosEv}, now); err != nil {
		t.Fatal(err)
	}
	var unitAlert int64
	e.q(t, `SELECT id FROM alerts WHERE tenant_id = $1 AND kind = 'sos' AND source = 'unit' AND trip_id = $2
		AND severity = 'critical'`, &unitAlert, a.id, ca.t1)
	if n, r := pushes(unitAlert); n != staffA || !slices.Equal(r, []string{"SOS#1"}) {
		t.Fatalf("first round: %d %v, want %d [SOS#1]", n, r, staffA)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE event = 'sos' AND (data->>'alert_id')::bigint = $1
		AND guardian_id IS NOT NULL`, unitAlert); n != 0 {
		t.Fatalf("parents pushed: %d", n)
	}
	// A resend raises and pushes nothing more.
	if res, err := store.StoreEvents(ctx, unitA, []ingest.Event{sosEv}, now.Add(time.Second)); err != nil || res.Resent != 1 {
		t.Fatalf("resend: %+v %v", res, err)
	}
	if n, _ := pushes(unitAlert); n != staffA {
		t.Fatalf("after resend: %d pushes", n)
	}

	// ── Repeats: not before ~a minute; then a round per minute, "not acknowledged". ──
	clk := worker.AlertClock{DB: e.plat, Log: slog.New(slog.DiscardHandler), Clock: clock.System{}}
	check := func(at time.Time) {
		t.Helper()
		if _, err := clk.Check(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	check(now.Add(30 * time.Second))
	if n, _ := pushes(unitAlert); n != staffA {
		t.Fatalf("repeat too soon: %d", n)
	}
	check(now.Add(61 * time.Second))
	check(now.Add(62 * time.Second)) // the same minute again: no extra round
	if n, r := pushes(unitAlert); n != 2*staffA || !slices.Equal(r, []string{"SOS#1", "SOS — not acknowledged#2"}) {
		t.Fatalf("second round: %d %v", n, r)
	}

	// ── SOS_CLEAR at the unit: recorded, the alert stays open and keeps ringing (human decision 2026-12-16). ──
	clr := ingest.Event{Seq: 2, At: now.Add(70 * time.Second), Kind: "SOS_CLEAR", D: []byte(`{"by":"key"}`)}
	if _, err := store.StoreEvents(ctx, unitA, []ingest.Event{clr}, now.Add(70*time.Second)); err != nil {
		t.Fatal(err)
	}
	var st, by string
	e.q(t, `SELECT status || '|' || coalesce(details->>'cleared_by', '-') FROM alerts WHERE id = $1`, &st, unitAlert)
	if st, by, _ = strings.Cut(st, "|"); st != "open" || by != "key" {
		t.Fatalf("after clear: %s %s", st, by)
	}
	check(now.Add(122 * time.Second))
	if n, _ := pushes(unitAlert); n != 3*staffA {
		t.Fatalf("third round after clear: %d", n)
	}

	// ── Portal siren: A's owner and main-campus manager list it (cleared_at shown); B and the east manager don't. ──
	r := e.do(t, schoolCall(oa, http.MethodGet, alerts.PathSOS, nil))
	wantCode(t, "owner siren", r, http.StatusOK, "")
	if !slices.Contains(listIDs(t, r), unitAlert) || !strings.Contains(r.raw, `"cleared_at":"`) ||
		!strings.Contains(r.raw, `"position":"unit"`) {
		t.Fatalf("owner siren: %s", r.raw)
	}
	if !slices.Contains(sirenIDs(tmMain), unitAlert) {
		t.Fatal("main-campus manager doesn't see the SOS")
	}
	if slices.Contains(sirenIDs(tmEast), unitAlert) || slices.Contains(sirenIDs(ob), unitAlert) {
		t.Fatal("SOS seen out of scope")
	}

	// ── Acknowledge: other school / other campus → 404, the app → 403; A's manager → acknowledged, repeats stop. ──
	wantCode(t, "B acks A's", e.do(t, schoolCall(ob, http.MethodPost, ackPath(unitAlert), nil)), http.StatusNotFound, "not_found")
	wantCode(t, "east acks main's", e.do(t, schoolCall(tmEast, http.MethodPost, ackPath(unitAlert), nil)),
		http.StatusNotFound, "not_found")
	install := "install-sos-" + strings.ToLower(randomMobile(t))
	tokA := e.pinSession(t, a, install)
	wantCode(t, "driver acks", e.do(t, crewPost(tokA, install, ackPath(unitAlert), nil)), http.StatusForbidden, "")
	r = e.do(t, schoolCall(tmMain, http.MethodPost, ackPath(unitAlert), nil))
	wantCode(t, "ack", r, http.StatusOK, "")
	if r.body["status"] != "acknowledged" || r.body["kind"] != "sos" {
		t.Fatalf("ack: %s", r.raw)
	}
	wantCode(t, "ack again", e.do(t, schoolCall(oa, http.MethodPost, ackPath(unitAlert), nil)), http.StatusOK, "")
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'alert.acknowledged'
		AND entity_id = $2`, a.id, unitAlert); n != 1 {
		t.Fatalf("ack audit rows = %d", n)
	}
	if slices.Contains(sirenIDs(oa), unitAlert) {
		t.Fatal("acknowledged SOS still rings")
	}
	check(now.Add(5 * time.Minute))
	if n, _ := pushes(unitAlert); n != 3*staffA {
		t.Fatalf("pushed after ack: %d", n)
	}

	// ── Driver app: the attendant may press it too (no trip given → the running one), with the phone's position. ──
	r = e.do(t, pinCall(a.code, ca.attendantPhone, driverPIN, install+"-att"))
	wantCode(t, "attendant login", r, http.StatusOK, "")
	attTok, _ := r.body["token"].(string)
	key := "sos-" + strings.ToLower(randomMobile(t))
	r = e.do(t, sosCall(attTok, install+"-att", key, map[string]any{"lat": 23.02, "lon": 72.51}))
	wantCode(t, "attendant sos", r, http.StatusOK, "")
	appAlert := idOf(r)
	if tid, _ := r.body["trip_id"].(float64); int64(tid) != ca.t1 || r.body["status"] != "open" {
		t.Fatalf("attendant sos: %s", r.raw)
	}
	if n, _ := pushes(appAlert); n != staffA {
		t.Fatalf("app sos pushes: %d", n)
	}
	var body string
	e.q(t, `SELECT body FROM notifications WHERE event = 'sos' AND (data->>'alert_id')::bigint = $1 LIMIT 1`, &body, appAlert)
	if !strings.Contains(body, "driver app") {
		t.Fatalf("app sos body %q", body)
	}
	// A retry with the same key → the same alert, nothing new.
	r = e.do(t, sosCall(attTok, install+"-att", key, map[string]any{"lat": 23.02, "lon": 72.51}))
	if wantCode(t, "retry", r, http.StatusOK, ""); idOf(r) != appAlert {
		t.Fatalf("retry raised another: %s", r.raw)
	}
	if n, _ := pushes(appAlert); n != staffA || e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1
		AND action = 'alert.sos'`, a.id) != 1 {
		t.Fatalf("retry pushed or audited again: %d", n)
	}
	r = e.do(t, schoolCall(oa, http.MethodGet, alerts.PathSOS, nil))
	if !strings.Contains(r.raw, `"position":"app"`) || !strings.Contains(r.raw, `"raised_by":"Attendant"`) {
		t.Fatalf("app sos on the siren: %s", r.raw)
	}

	// Refusals: tomorrow's trip and the other school's trip → 404; half a position → 422; no key → 400; portal → 403.
	other := "k-" + strings.ToLower(randomMobile(t))
	wantCode(t, "tomorrow's trip", e.do(t, sosCall(tokA, install, other, map[string]any{"trip_id": ca.t3})),
		http.StatusNotFound, "not_found")
	wantCode(t, "B's trip", e.do(t, sosCall(tokA, install, other, map[string]any{"trip_id": cb.t1})),
		http.StatusNotFound, "not_found")
	wantCode(t, "lat only", e.do(t, sosCall(tokA, install, other, map[string]any{"lat": 23.0})),
		http.StatusUnprocessableEntity, "")
	wantCode(t, "no key", e.do(t, sosCall(tokA, install, "", nil)), http.StatusBadRequest, "validation_failed")
	owner := schoolCall(oa, http.MethodPost, crewsos.Path, nil)
	owner.headers["Idempotency-Key"] = other
	wantCode(t, "portal on crew sos", e.do(t, owner), http.StatusForbidden, "")

	// ── School B's driver, no position: the bus's last fix, a trip of today; B's staff only. ──
	e.exec(t, `INSERT INTO vehicle_live (tenant_id, vehicle_id, at, lat, lon) VALUES ($1, $2, now() - interval '30 seconds', 21.17, 72.83)
		ON CONFLICT (tenant_id, vehicle_id) DO UPDATE SET at = EXCLUDED.at, lat = EXCLUDED.lat, lon = EXCLUDED.lon`,
		b.id, cb.bus)
	installB := install + "-b"
	tokB := e.pinSession(t, b, installB)
	r = e.do(t, sosCall(tokB, installB, other, nil)) // the same key as A's refused calls: per user, no clash
	wantCode(t, "B sos", r, http.StatusOK, "")
	bAlert := idOf(r)
	var details []byte
	var la float64
	e.q(t, `SELECT details FROM alerts WHERE id = $1`, &details, bAlert)
	e.q(t, `SELECT lat FROM alerts WHERE id = $1`, &la, bAlert)
	var d map[string]any
	if err := json.Unmarshal(details, &d); err != nil || d["position"] != "bus" || d["pos_at"] == nil || la != 21.17 {
		t.Fatalf("B sos position: %s lat %v", details, la)
	}
	if tid, _ := r.body["trip_id"].(float64); int64(tid) != cb.t1 && int64(tid) != cb.t2 {
		t.Fatalf("B sos trip: %s", r.raw)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE event = 'sos' AND (data->>'alert_id')::bigint = $1
		AND tenant_id <> $2`, bAlert, b.id); n != 0 {
		t.Fatalf("B's SOS pushed outside B: %d", n)
	}
	if slices.Contains(sirenIDs(oa), bAlert) || !slices.Contains(sirenIDs(ob), bAlert) {
		t.Fatal("B's SOS on the wrong siren")
	}

	// ── SOS off (Phase 1, SOS_ENABLED=false → NoSOS): a unit SOS is kept as an event, result ignored, and raises no
	// alert and no push (human decision 2026-12-18). ──
	off := ingest.DBPipeline{DB: ingest.InPlatform(e.plat), FilesDir: t.TempDir(), NoSOS: true}
	alertsBefore := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = 'sos'`, a.id)
	pushesBefore := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'sos'`, a.id)
	offEv := ingest.Event{Seq: 90, At: time.Now().Add(-time.Second), Kind: "SOS", Lat: &lat, Lon: &lon,
		D: []byte(`{"src":"btn1"}`)}
	if res, err := off.StoreEvents(ctx, unitA, []ingest.Event{offEv}, time.Now()); err != nil || res.Stored != 1 ||
		res.Alerts != 0 {
		t.Fatalf("SOS off: %+v %v", res, err)
	}
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = 'sos'`, a.id); n != alertsBefore {
		t.Fatalf("SOS off raised an alert: %d → %d", alertsBefore, n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'sos'`, a.id); n != pushesBefore {
		t.Fatalf("SOS off pushed: %d → %d", pushesBefore, n)
	}
	var result string
	e.q(t, `SELECT result FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND seq = 90`, &result, a.id, ca.unit)
	if result != "ignored" {
		t.Fatalf("SOS off event result %q, want ignored", result)
	}
}
