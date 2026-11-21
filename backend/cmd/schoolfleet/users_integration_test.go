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
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/users"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/argon2id"
)

func userPath(id int64, rest ...string) string {
	p := fmt.Sprintf("%s/%d", users.Path, id)
	for _, r := range rest {
		p += r
	}
	return p
}

func userBody(role, mobile string, campus *int64) map[string]any {
	m := map[string]any{"name": "Asha " + role, "mobile": mobile, "role": role}
	if campus != nil {
		m["campus_id"] = *campus
	}
	return m
}

func userPatch(u map[string]any, version int, active bool) map[string]any {
	out := map[string]any{"version": version, "is_active": active}
	for _, k := range []string{"name", "mobile", "role", "campus_id", "email"} {
		if v, ok := u[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out
}

// staffUser adds a portal user that can sign in with ownerPass and returns its id, mobile and session.
func (e *authEnv) staffUser(t *testing.T, s school, role string, campus *int64) (int64, string, portal) {
	t.Helper()
	mobile := randomMobile(t)
	pw, err := argon2id.Hash(ownerPass)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	e.q(t, `INSERT INTO users (tenant_id, campus_id, name, mobile, role, password_hash, must_change_secret)
		VALUES ($1, $2, $3, $4, $5, $6, false) RETURNING id`, &id, s.id, campus, role, mobile, role, pw)
	r := e.do(t, portalLoginCall(s.code, mobile, ownerPass))
	if r.code != http.StatusOK {
		t.Fatalf("%s login: %d %s", role, r.code, r.raw)
	}
	return id, mobile, portal{sid: cookie(t, r, auth.SessionCookie), csrf: cookie(t, r, auth.CSRFCookie)}
}

func (e *authEnv) userVersion(t *testing.T, id int64) int {
	t.Helper()
	var v int
	e.q(t, `SELECT version FROM users WHERE id = $1`, &v, id)
	return v
}

func issued(t *testing.T, r resp) (user map[string]any, link, pin string) {
	t.Helper()
	user, _ = r.body["user"].(map[string]any)
	if l, ok := r.body["link"].(map[string]any); ok {
		link, _ = l["url"].(string)
	}
	pin, _ = r.body["pin"].(string)
	return user, link, pin
}

func TestUsersTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)

	// A transport manager gets a one-time link (no PIN); it sets a password that signs in.
	tmMobile := randomMobile(t)
	r := e.do(t, schoolCall(oa, http.MethodPost, users.Path, userBody("transport_manager", tmMobile, &mainA)))
	wantCode(t, "create tm", r, http.StatusCreated, "")
	u, link, pin := issued(t, r)
	tm := int64(u["id"].(float64))
	if link == "" || pin != "" || u["secret_set"] != false || u["is_active"] != true {
		t.Fatalf("created tm: %s", r.raw)
	}
	wantCode(t, "tm can't sign in yet", e.do(t, portalLoginCall(a.code, tmMobile, ownerPass)), http.StatusUnauthorized,
		"bad_credentials")
	wantCode(t, "set password", e.do(t, setPasswordCall(linkToken(t, resp{body: r.body["link"].(map[string]any)}), "a long new password")),
		http.StatusNoContent, "")
	wantCode(t, "tm signs in", e.do(t, portalLoginCall(a.code, tmMobile, "a long new password")), http.StatusOK, "")

	// A driver gets a 6-digit PIN (no link) that signs in on the app.
	drMobile := randomMobile(t)
	r = e.do(t, schoolCall(oa, http.MethodPost, users.Path, userBody("driver", drMobile, &mainA)))
	wantCode(t, "create driver", r, http.StatusCreated, "")
	u, link, pin = issued(t, r)
	dr := int64(u["id"].(float64))
	if link != "" || len(pin) != 6 {
		t.Fatalf("created driver: %s", r.raw)
	}
	var must bool
	e.q(t, `SELECT must_change_secret FROM users WHERE id = $1`, &must, dr)
	if !must {
		t.Fatal("new driver isn't flagged must_change_secret")
	}
	wantCode(t, "driver signs in", e.do(t, pinCall(a.code, drMobile, pin, installOne)), http.StatusOK, "")

	// Audited, without the secrets.
	var n int
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'user.created' AND entity_id = ANY($2)
		AND user_id = $3 AND changes->'after'->>'mobile' IS NOT NULL AND changes::text NOT LIKE '%' || $4 || '%'
		AND changes::text NOT LIKE '%set-password%'`, &n, a.id, []int64{tm, dr}, a.ownerID, pin)
	if n != 2 {
		t.Fatalf("create audit rows: %d", n)
	}

	wantCode(t, "mobile taken", e.do(t, schoolCall(oa, http.MethodPost, users.Path, userBody("admin", tmMobile, nil))),
		http.StatusConflict, "duplicate")
	wantCode(t, "same mobile, other school", e.do(t, schoolCall(ob, http.MethodPost, users.Path,
		userBody("admin", tmMobile, nil))), http.StatusCreated, "")
	wantCode(t, "owner on a campus", e.do(t, schoolCall(oa, http.MethodPost, users.Path,
		userBody("owner", randomMobile(t), &mainA))), http.StatusUnprocessableEntity, "value_invalid")

	// Each school lists only its own.
	ids := listIDs(t, e.do(t, schoolCall(oa, http.MethodGet, users.Path, nil)))
	if !slices.Contains(ids, tm) || !slices.Contains(ids, dr) || !slices.Contains(ids, a.ownerID) ||
		slices.Contains(ids, b.ownerID) {
		t.Fatalf("A lists %v", ids)
	}
	if ids := listIDs(t, e.do(t, schoolCall(ob, http.MethodGet, users.Path, nil))); slices.Contains(ids, tm) {
		t.Fatalf("B lists %v", ids)
	}

	// A's users and campus don't exist for B.
	for name, c := range map[string]call{
		"get":   schoolCall(ob, http.MethodGet, userPath(tm), nil),
		"patch": schoolCall(ob, http.MethodPatch, userPath(tm), userPatch(userBody("transport_manager", tmMobile, &mainB), 1, false)),
		"link":  schoolCall(ob, http.MethodPost, userPath(tm, "/password-link"), nil),
		"pin":   schoolCall(ob, http.MethodPost, userPath(dr, "/pin"), nil),
		"add on A's campus": schoolCall(ob, http.MethodPost, users.Path,
			userBody("driver", randomMobile(t), &mainA)),
	} {
		wantCode(t, "B "+name, e.do(t, c), http.StatusNotFound, "not_found")
	}
	e.q(t, `SELECT count(*) FROM users WHERE id = $1 AND is_active AND campus_id = $2`, &n, tm, mainA)
	if n != 1 {
		t.Fatal("B's patch changed A's user")
	}

	// Edits are version-locked; family stays.
	body := userBody("transport_manager", tmMobile, &mainA)
	body["name"] = "Asha Patel"
	v := e.userVersion(t, tm)
	wantCode(t, "edit", e.do(t, schoolCall(oa, http.MethodPatch, userPath(tm), userPatch(body, v, true))),
		http.StatusOK, "")
	wantCode(t, "stale", e.do(t, schoolCall(oa, http.MethodPatch, userPath(tm), userPatch(body, v, true))),
		http.StatusConflict, "user_changed")
	body["role"] = "driver"
	wantCode(t, "portal → crew", e.do(t, schoolCall(oa, http.MethodPatch, userPath(tm), userPatch(body, v+1, true))),
		http.StatusUnprocessableEntity, "role_family")

	// The right kind of secret per user.
	wantCode(t, "pin for portal user", e.do(t, schoolCall(oa, http.MethodPost, userPath(tm, "/pin"), nil)),
		http.StatusConflict, "user_kind")
	wantCode(t, "link for driver", e.do(t, schoolCall(oa, http.MethodPost, userPath(dr, "/password-link"), nil)),
		http.StatusConflict, "user_kind")

	// Nothing goes onto an inactive campus.
	r = e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)
	wantCode(t, "deactivate east", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(east),
		patchBody(campusBody("EAST"), 1, false))), http.StatusOK, "")
	wantCode(t, "add on inactive", e.do(t, schoolCall(oa, http.MethodPost, users.Path,
		userBody("driver", randomMobile(t), &east))), http.StatusConflict, "campus_inactive")
}

// A PIN reset signs the driver out everywhere; the old PIN stops working.
func TestUsersPINReset(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	tok := e.pinSession(t, a, installOne)
	e.exec(t, `UPDATE users SET failed_logins = 3, fail_window_count = 3, fail_window_start = now() WHERE id = $1`,
		a.driverID)
	r := e.do(t, schoolCall(oa, http.MethodPost, userPath(a.driverID, "/pin"), nil))
	wantCode(t, "reset", r, http.StatusCreated, "")
	pin, _ := r.body["pin"].(string)
	if len(pin) != 6 {
		t.Fatalf("reset: %s", r.raw)
	}
	var must bool // checked before any sign-in touches the counters
	e.q(t, `SELECT must_change_secret AND failed_logins = 0 AND fail_window_count = 0 AND fail_window_start IS NULL FROM users
		WHERE id = $1`, &must, a.driverID)
	if !must {
		t.Fatal("reset PIN isn't flagged must_change_secret, or the failure window wasn't cleared")
	}
	wantCode(t, "old session", e.do(t, meWithBearer(tok, installOne)), http.StatusUnauthorized, "unauthenticated")
	if pin != driverPIN {
		wantCode(t, "old pin", e.do(t, pinCall(a.code, driverMobile, driverPIN, installOne)), http.StatusUnauthorized,
			"bad_credentials")
	}
	r = e.do(t, pinCall(a.code, driverMobile, pin, installOne))
	wantCode(t, "new pin", r, http.StatusOK, "")
	var n int
	e.q(t, `SELECT count(*) FROM audit_log WHERE action = 'user.pin_reset' AND entity_id = $1
		AND changes::text NOT LIKE '%' || $2 || '%'`, &n, a.driverID, pin)
	if n != 1 {
		t.Fatalf("pin audit rows: %d", n)
	}
}

// Rank, self and scope rules, deactivation and reactivation.
func TestUsersRoles(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	mainA := e.campusOf(t, a)
	adminID, _, admin := e.staffUser(t, a, "admin", nil)

	// An admin can't make, edit or take over an owner, but manages admins.
	wantCode(t, "admin makes owner", e.do(t, schoolCall(admin, http.MethodPost, users.Path,
		userBody("owner", randomMobile(t), nil))), http.StatusForbidden, "forbidden")
	wantCode(t, "admin edits owner", e.do(t, schoolCall(admin, http.MethodPatch, userPath(a.ownerID),
		userPatch(map[string]any{"name": "X", "mobile": ownerMobile, "role": "owner"}, e.userVersion(t, a.ownerID),
			true))), http.StatusForbidden, "forbidden")
	wantCode(t, "admin links owner", e.do(t, schoolCall(admin, http.MethodPost, userPath(a.ownerID, "/password-link"),
		nil)), http.StatusForbidden, "forbidden")
	a2ID, a2Mobile, a2 := e.staffUser(t, a, "admin", nil)
	var mobile string
	e.q(t, `SELECT mobile FROM users WHERE id = $1`, &mobile, adminID)
	wantCode(t, "admin changes own role", e.do(t, schoolCall(admin, http.MethodPatch, userPath(adminID),
		userPatch(map[string]any{"name": "admin", "mobile": mobile, "role": "transport_manager"}, 1, true))),
		http.StatusForbidden, "forbidden")
	wantCode(t, "admin deactivates self", e.do(t, schoolCall(admin, http.MethodPatch, userPath(adminID),
		userPatch(map[string]any{"name": "admin", "mobile": mobile, "role": "admin"}, 1, false))),
		http.StatusForbidden, "forbidden")

	// Deactivating another admin ends their sessions and links at once.
	wantCode(t, "a2 signed in", e.do(t, meWithCookie(a2.sid)), http.StatusOK, "")
	wantCode(t, "link for a2", e.do(t, schoolCall(admin, http.MethodPost, userPath(a2ID, "/password-link"), nil)),
		http.StatusCreated, "")
	a2Body := map[string]any{"name": "admin", "mobile": a2Mobile, "role": "admin"}
	r := e.do(t, schoolCall(admin, http.MethodPatch, userPath(a2ID), userPatch(a2Body, e.userVersion(t, a2ID), false)))
	wantCode(t, "deactivate a2", r, http.StatusOK, "")
	if u, _, _ := issued(t, r); u["is_active"] != false {
		t.Fatalf("deactivated: %s", r.raw)
	}
	wantCode(t, "a2 session ended", e.do(t, meWithCookie(a2.sid)), http.StatusUnauthorized, "unauthenticated")
	var n int
	e.q(t, `SELECT count(*) FROM user_secret_links WHERE user_id = $1 AND used_at IS NULL`, &n, a2ID)
	if n != 0 {
		t.Fatalf("a2 has %d live links", n)
	}
	wantCode(t, "link for inactive", e.do(t, schoolCall(admin, http.MethodPost, userPath(a2ID, "/password-link"), nil)),
		http.StatusConflict, "user_kind")

	// Reactivating drops the old password for a new link.
	r = e.do(t, schoolCall(admin, http.MethodPatch, userPath(a2ID), userPatch(a2Body, e.userVersion(t, a2ID), true)))
	wantCode(t, "reactivate a2", r, http.StatusOK, "")
	if _, link, _ := issued(t, r); link == "" {
		t.Fatalf("reactivated without a link: %s", r.raw)
	}
	wantCode(t, "old password gone", e.do(t, portalLoginCall(a.code, a2Mobile, ownerPass)), http.StatusUnauthorized,
		"bad_credentials")

	// A transport manager doesn't manage users; neither does the driver app.
	_, _, tm := e.staffUser(t, a, "transport_manager", nil)
	wantCode(t, "tm lists", e.do(t, schoolCall(tm, http.MethodGet, users.Path, nil)), http.StatusForbidden, "forbidden")
	wantCode(t, "tm adds", e.do(t, schoolCall(tm, http.MethodPost, users.Path, userBody("driver", randomMobile(t), nil))),
		http.StatusForbidden, "forbidden")
	c := meWithBearer(e.pinSession(t, a, installOne), installOne)
	c.path = users.Path
	wantCode(t, "driver lists", e.do(t, c), http.StatusForbidden, "forbidden")

	// A campus-scoped admin reaches only their campus's users and can't make all-campus ones.
	r = e.do(t, schoolCall(admin, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)
	r = e.do(t, schoolCall(admin, http.MethodPost, users.Path, userBody("driver", randomMobile(t), &east)))
	wantCode(t, "driver on east", r, http.StatusCreated, "")
	u, _, _ := issued(t, r)
	onEast := int64(u["id"].(float64))
	scopedID, _, scoped := e.staffUser(t, a, "admin", &mainA)
	ids := listIDs(t, e.do(t, schoolCall(scoped, http.MethodGet, users.Path, nil)))
	if !slices.Contains(ids, a.driverID) || !slices.Contains(ids, scopedID) || slices.Contains(ids, onEast) ||
		slices.Contains(ids, a.ownerID) {
		t.Fatalf("scoped admin lists %v", ids)
	}
	for name, c := range map[string]call{
		"gets east driver": schoolCall(scoped, http.MethodGet, userPath(onEast), nil),
		"gets owner":       schoolCall(scoped, http.MethodGet, userPath(a.ownerID), nil),
		"adds on east":     schoolCall(scoped, http.MethodPost, users.Path, userBody("driver", randomMobile(t), &east)),
		"adds all-campus":  schoolCall(scoped, http.MethodPost, users.Path, userBody("driver", randomMobile(t), nil)),
		"moves driver away": schoolCall(scoped, http.MethodPatch, userPath(a.driverID), userPatch(
			map[string]any{"name": "Driver", "mobile": driverMobile, "role": "driver", "campus_id": east},
			e.userVersion(t, a.driverID), true)),
	} {
		wantCode(t, "scoped "+name, e.do(t, c), http.StatusNotFound, "not_found")
	}
	wantCode(t, "scoped adds on own", e.do(t, schoolCall(scoped, http.MethodPost, users.Path,
		userBody("attendant", randomMobile(t), &mainA))), http.StatusCreated, "")

	// A suspended school changes nothing.
	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)
	wantCode(t, "suspended adds", e.do(t, schoolCall(e.owner(t, a), http.MethodPost, users.Path,
		userBody("driver", randomMobile(t), nil))), http.StatusLocked, "tenant_read_only")
}

// The last active owner stays, even when two owners demote each other at the same moment.
func TestUsersLastOwner(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	o2, o2Mobile, o2s := e.staffUser(t, a, "owner", nil)

	wantCode(t, "owner demotes self", e.do(t, schoolCall(oa, http.MethodPatch, userPath(a.ownerID),
		userPatch(map[string]any{"name": "Owner", "mobile": ownerMobile, "role": "admin"},
			e.userVersion(t, a.ownerID), true))), http.StatusForbidden, "forbidden")

	// Race: a demotion of o2 holds o2's row lock; o2 (still an owner when its request starts) demotes the seeded
	// owner. Its LockActiveOwners waits, then sees o2 is no longer an owner → last_owner.
	ctx := context.Background()
	got := make(chan resp, 1)
	err := e.plat(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET role = 'admin', version = version + 1 WHERE id = $1`, o2); err != nil {
			return err
		}
		demote := map[string]any{"name": "Owner", "mobile": ownerMobile, "role": "admin"}
		go func() {
			got <- e.do(t, schoolCall(o2s, http.MethodPatch, userPath(a.ownerID),
				userPatch(demote, e.userVersion(t, a.ownerID), true)))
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
				return fmt.Errorf("demotion didn't wait for the owners lock: %d %s", r.code, r.raw)
			default:
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("demotion never waited on the owners lock")
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, "demote racing demotion", <-got, http.StatusConflict, "last_owner")
	var owners int
	e.q(t, `SELECT count(*) FROM users WHERE tenant_id = $1 AND role = 'owner' AND is_active`, &owners, a.id)
	if owners != 1 {
		t.Fatalf("%d active owners", owners)
	}

	// With two owners, one may deactivate the other.
	e.exec(t, `UPDATE users SET role = 'owner' WHERE id = $1`, o2)
	o2Body := map[string]any{"name": "owner", "mobile": o2Mobile, "role": "owner"}
	wantCode(t, "owner deactivates o2", e.do(t, schoolCall(oa, http.MethodPatch, userPath(o2),
		userPatch(o2Body, e.userVersion(t, o2), false))), http.StatusOK, "")
}
