//go:build integration

package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/vehicles"
)

func vehiclePath(id int64) string { return fmt.Sprintf("%s/%d", vehicles.Path, id) }

func vehicleBody(campus int64, reg string) map[string]any {
	return map[string]any{"campus_id": campus, "reg_no": reg, "label": "Bus " + reg[len(reg)-2:],
		"make_model": "Tata Starbus", "seats": 40, "ownership": "school", "status": "active",
		"fitness_expiry": "2027-01-12", "insurance_expiry": "2027-03-15"}
}

func vehiclePatch(v map[string]any, version int) map[string]any {
	out := map[string]any{"version": version}
	for k, x := range v {
		out[k] = x
	}
	return out
}

// seedVehicle is the GJ01AB1234 bus every seeded school has on MAIN.
func (e *authEnv) seedVehicle(t *testing.T, s school) int64 {
	t.Helper()
	var id int64
	e.q(t, `SELECT id FROM vehicles WHERE tenant_id = $1 AND reg_no = 'GJ01AB1234'`, &id, s.id)
	return id
}

func TestVehiclesTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	seedA := e.seedVehicle(t, a)

	// Add a vehicle; it's audited with the stored values.
	body := vehicleBody(mainA, "GJ01CD5678")
	r := e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, body))
	wantCode(t, "create", r, http.StatusCreated, "")
	v1 := idOf(r)
	if r.body["version"].(float64) != 1 || r.body["insurance_expiry"] != "2027-03-15" || r.body["puc_expiry"] != nil {
		t.Fatalf("created: %s", r.raw)
	}
	var n int
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'vehicle.created' AND entity_id = $2
		AND user_id = $3 AND changes->'after'->>'reg_no' = 'GJ01CD5678'`, &n, a.id, v1, a.ownerID)
	if n != 1 {
		t.Fatalf("create audit rows: %d", n)
	}
	wantCode(t, "duplicate reg", e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, vehicleBody(mainA, "GJ01AB1234"))),
		http.StatusConflict, "duplicate")
	// The same registration in the other school is the other school's business.
	wantCode(t, "same reg, other school", e.do(t, schoolCall(ob, http.MethodPost, vehicles.Path,
		vehicleBody(mainB, "GJ01CD5678"))), http.StatusCreated, "")

	// Each school lists only its own; paging by id.
	la := e.do(t, schoolCall(oa, http.MethodGet, vehicles.Path, nil))
	wantCode(t, "list A", la, http.StatusOK, "")
	if ids := listIDs(t, la); !slices.Equal(ids, []int64{seedA, v1}) {
		t.Fatalf("A lists %v, want %v", ids, []int64{seedA, v1})
	}
	if ids := listIDs(t, e.do(t, schoolCall(ob, http.MethodGet, vehicles.Path, nil))); slices.Contains(ids, v1) ||
		slices.Contains(ids, seedA) || len(ids) != 2 {
		t.Fatalf("B lists %v", ids)
	}
	p1 := e.do(t, schoolCall(oa, http.MethodGet, vehicles.Path+"?limit=1", nil))
	if ids := listIDs(t, p1); !slices.Equal(ids, []int64{seedA}) || p1.body["next"] == nil {
		t.Fatalf("page 1: %s", p1.raw)
	}
	p2 := e.do(t, schoolCall(oa, http.MethodGet, fmt.Sprintf("%s?limit=1&after=%d", vehicles.Path, seedA), nil))
	if ids := listIDs(t, p2); !slices.Equal(ids, []int64{v1}) || p2.body["next"] != nil {
		t.Fatalf("page 2: %s", p2.raw)
	}

	// The other school's vehicle and campus don't exist for B.
	wantCode(t, "B gets A's vehicle", e.do(t, schoolCall(ob, http.MethodGet, vehiclePath(v1), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "B edits A's vehicle", e.do(t, schoolCall(ob, http.MethodPatch, vehiclePath(v1),
		vehiclePatch(vehicleBody(mainB, "GJ01CD5678"), 1))), http.StatusNotFound, "not_found")
	wantCode(t, "B adds on A's campus", e.do(t, schoolCall(ob, http.MethodPost, vehicles.Path,
		vehicleBody(mainA, "GJ05EF1111"))), http.StatusNotFound, "not_found")
	wantCode(t, "B moves its bus to A's campus", e.do(t, schoolCall(ob, http.MethodPatch, vehiclePath(e.seedVehicle(t, b)),
		vehiclePatch(vehicleBody(mainA, "GJ01AB1234"), 1))), http.StatusNotFound, "not_found")

	// Edit at the loaded version; stale is refused; the registration can change but not to a taken one.
	body["status"], body["puc_expiry"] = "off_road", "2026-12-01"
	r = e.do(t, schoolCall(oa, http.MethodPatch, vehiclePath(v1), vehiclePatch(body, 1)))
	wantCode(t, "edit", r, http.StatusOK, "")
	if r.body["status"] != "off_road" || r.body["version"].(float64) != 2 || r.body["puc_expiry"] != "2026-12-01" {
		t.Fatalf("edited: %s", r.raw)
	}
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'vehicle.updated' AND entity_id = $2
		AND changes->'before'->>'status' = 'active' AND changes->'after'->>'status' = 'off_road'`, &n, a.id, v1)
	if n != 1 {
		t.Fatalf("edit audit rows: %d", n)
	}
	wantCode(t, "stale edit", e.do(t, schoolCall(oa, http.MethodPatch, vehiclePath(v1), vehiclePatch(body, 1))),
		http.StatusConflict, "vehicle_changed")
	taken := vehicleBody(mainA, "GJ01AB1234")
	wantCode(t, "reg taken", e.do(t, schoolCall(oa, http.MethodPatch, vehiclePath(v1), vehiclePatch(taken, 2))),
		http.StatusConflict, "duplicate")

	// Contractor buses need the contractor; a school bus drops it.
	c := vehicleBody(mainA, "GJ01GH2222")
	c["ownership"] = "contractor"
	wantCode(t, "contractor without name", e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, c)),
		http.StatusUnprocessableEntity, "value_invalid")
	c["contractor_name"] = "Shree Travels"
	wantCode(t, "contractor", e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, c)), http.StatusCreated, "")
	sb := vehicleBody(mainA, "GJ01GH3333")
	sb["contractor_name"] = "Ignored"
	if r := e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, sb)); r.code != http.StatusCreated ||
		r.body["contractor_name"] != nil {
		t.Fatalf("school bus with contractor: %d %s", r.code, r.raw)
	}

	// Request validation.
	for name, edit := range map[string]func(map[string]any){
		"lowercase reg": func(m map[string]any) { m["reg_no"] = "gj01ab9999" },
		"spaced reg":    func(m map[string]any) { m["reg_no"] = "GJ 01 AB 9999" },
		"few seats":     func(m map[string]any) { m["seats"] = 2 },
		"bad status":    func(m map[string]any) { m["status"] = "scrapped" },
		"blank label":   func(m map[string]any) { m["label"] = "  " },
	} {
		m := vehicleBody(mainA, "GJ01AB9999")
		edit(m)
		wantCode(t, name, e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, m)),
			http.StatusBadRequest, "validation_failed")
	}
}

// Nothing goes onto an inactive campus, and the campus lock makes a racing deactivation see the write.
func TestVehiclesInactiveCampus(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)
	r = e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, vehicleBody(east, "GJ01EE0001")))
	wantCode(t, "bus on east", r, http.StatusCreated, "")
	onEast := idOf(r)
	ret := vehicleBody(east, "GJ01EE0001")
	ret["status"] = "retired"
	wantCode(t, "retire", e.do(t, schoolCall(oa, http.MethodPatch, vehiclePath(onEast), vehiclePatch(ret, 1))),
		http.StatusOK, "")
	wantCode(t, "deactivate east", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(east),
		patchBody(campusBody("EAST"), 1, false))), http.StatusOK, "")

	wantCode(t, "add on inactive", e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, vehicleBody(east, "GJ01EE0002"))),
		http.StatusConflict, "campus_inactive")
	ret["label"] = "Old bus" // a retired bus on the inactive campus can still be corrected
	wantCode(t, "edit retired there", e.do(t, schoolCall(oa, http.MethodPatch, vehiclePath(onEast),
		vehiclePatch(ret, 2))), http.StatusOK, "")
	ret["status"] = "active"
	wantCode(t, "reactivate there", e.do(t, schoolCall(oa, http.MethodPatch, vehiclePath(onEast),
		vehiclePatch(ret, 3))), http.StatusConflict, "campus_inactive")
	seed := e.seedVehicle(t, a)
	wantCode(t, "move onto inactive", e.do(t, schoolCall(oa, http.MethodPatch, vehiclePath(seed),
		vehiclePatch(func() map[string]any { m := vehicleBody(east, "GJ01AB1234"); m["status"] = "off_road"; return m }(), 1))),
		http.StatusConflict, "campus_inactive")
	var n int
	e.q(t, `SELECT count(*) FROM vehicles WHERE tenant_id = $1 AND campus_id = $2`, &n, a.id, east)
	if n != 1 {
		t.Fatalf("east has %d vehicles", n)
	}

	// Race: a deactivation holds MAIN's row lock; the add waits on its FOR SHARE and, once the deactivation commits,
	// reads is_active = false.
	ctx := context.Background()
	got := make(chan resp, 1)
	err := e.plat(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE campuses SET is_active = false, version = version + 1 WHERE id = $1`,
			mainA); err != nil {
			return err
		}
		go func() {
			got <- e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, vehicleBody(mainA, "GJ01RR0001")))
		}()
		for deadline := time.Now().Add(10 * time.Second); ; {
			var waiting int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_locks
				WHERE NOT granted AND pg_backend_pid() = ANY (pg_blocking_pids(pid))`).Scan(&waiting); err != nil {
				return err
			}
			if waiting > 0 {
				return nil
			}
			select {
			case r := <-got:
				return fmt.Errorf("add didn't wait for the campus lock: %d %s", r.code, r.raw)
			default:
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("add never waited on the campus lock")
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, "add racing deactivation", <-got, http.StatusConflict, "campus_inactive")
}

func TestVehiclesRoles(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	seed := e.seedVehicle(t, a)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)
	r = e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, vehicleBody(east, "GJ01EE0001")))
	wantCode(t, "bus on east", r, http.StatusCreated, "")
	onEast := idOf(r)

	// All-campus admin and transport manager work on any campus.
	for _, role := range []string{"admin", "transport_manager"} {
		p := e.staffSession(t, a, role, nil)
		if ids := listIDs(t, e.do(t, schoolCall(p, http.MethodGet, vehicles.Path, nil))); !slices.Contains(ids, seed) ||
			!slices.Contains(ids, onEast) {
			t.Fatalf("%s lists %v", role, ids)
		}
		reg := map[string]string{"admin": "GJ01AA0001", "transport_manager": "GJ01AA0002"}[role]
		wantCode(t, role+" adds on east", e.do(t, schoolCall(p, http.MethodPost, vehicles.Path, vehicleBody(east, reg))),
			http.StatusCreated, "")
	}

	// A campus-scoped transport manager (or admin) reaches only MAIN's buses and can't add or move one elsewhere.
	for _, role := range []string{"transport_manager", "admin"} {
		p := e.staffSession(t, a, role, &mainA)
		if ids := listIDs(t, e.do(t, schoolCall(p, http.MethodGet, vehicles.Path, nil))); !slices.Equal(ids, []int64{seed}) {
			t.Fatalf("scoped %s lists %v", role, ids)
		}
		wantCode(t, role+" gets other campus's bus", e.do(t, schoolCall(p, http.MethodGet, vehiclePath(onEast), nil)),
			http.StatusNotFound, "not_found")
		wantCode(t, role+" edits other campus's bus", e.do(t, schoolCall(p, http.MethodPatch, vehiclePath(onEast),
			vehiclePatch(vehicleBody(mainA, "GJ01EE0001"), 1))), http.StatusNotFound, "not_found")
		wantCode(t, role+" adds on other campus", e.do(t, schoolCall(p, http.MethodPost, vehicles.Path,
			vehicleBody(east, "GJ01SS0001"))), http.StatusNotFound, "not_found")
		var v int
		e.q(t, `SELECT version FROM vehicles WHERE id = $1`, &v, seed)
		wantCode(t, role+" moves own bus away", e.do(t, schoolCall(p, http.MethodPatch, vehiclePath(seed),
			vehiclePatch(vehicleBody(east, "GJ01AB1234"), v))), http.StatusNotFound, "not_found")
		own := vehicleBody(mainA, "GJ01AB1234")
		own["label"] = "Bus 1 (" + role + ")"
		wantCode(t, role+" edits own", e.do(t, schoolCall(p, http.MethodPatch, vehiclePath(seed), vehiclePatch(own, v))),
			http.StatusOK, "")
	}

	// The driver app has no school-portal permissions.
	tok := e.pinSession(t, a, installOne)
	c := meWithBearer(tok, installOne)
	c.path = vehicles.Path
	wantCode(t, "driver lists", e.do(t, c), http.StatusForbidden, "forbidden")

	noCSRF := schoolCall(oa, http.MethodPost, vehicles.Path, vehicleBody(mainA, "GJ01NC0001"))
	delete(noCSRF.headers, auth.CSRFHeader)
	wantCode(t, "no csrf", e.do(t, noCSRF), http.StatusForbidden, "csrf_failed")
}

// A suspended school reads its fleet but changes nothing; a parent has no /school access.
func TestVehiclesReadOnlyAndParent(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	seed := e.seedVehicle(t, a)
	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)

	wantCode(t, "suspended lists", e.do(t, schoolCall(oa, http.MethodGet, vehicles.Path, nil)), http.StatusOK, "")
	wantCode(t, "suspended adds", e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, vehicleBody(mainA, "GJ01SU0001"))),
		http.StatusLocked, "tenant_read_only")
	wantCode(t, "suspended edits", e.do(t, schoolCall(oa, http.MethodPatch, vehiclePath(seed),
		vehiclePatch(vehicleBody(mainA, "GJ01AB1234"), 1))), http.StatusLocked, "tenant_read_only")
	var n, v int
	e.q(t, `SELECT count(*) FROM vehicles WHERE tenant_id = $1`, &n, a.id)
	e.q(t, `SELECT version FROM vehicles WHERE id = $1`, &v, seed)
	if n != 1 || v != 1 {
		t.Fatalf("read-only writes changed A: %d vehicles, version %d", n, v)
	}
	wantCode(t, "B still adds", e.do(t, schoolCall(ob, http.MethodPost, vehicles.Path, vehicleBody(mainB, "GJ01SU0001"))),
		http.StatusCreated, "")

	g := e.guardian(t, b, randomMobile(t), true)
	tok := e.parentToken(t, b, g, installOne)
	c := meWithBearer(tok, installOne)
	c.path = vehicles.Path
	wantCode(t, "parent lists vehicles", e.do(t, c), http.StatusForbidden, "forbidden")
}
