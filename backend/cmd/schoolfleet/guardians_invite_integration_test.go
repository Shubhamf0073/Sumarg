//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/guardians"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/students"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/worker"
)

func invitePath(id int64) string { return fmt.Sprintf("%s/%d/invite", guardians.Path, id) }

func TestGuardianInvite(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA := e.campusOf(t, a)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "second campus", r, http.StatusCreated, "")
	eastA := idOf(r)
	r = e.do(t, schoolCall(oa, http.MethodPost, students.Path, studentBody(mainA, "A1")))
	wantCode(t, "student", r, http.StatusCreated, "")
	s1 := idOf(r)

	// The worker drains every school's outbox; mobiles unique to this run keep other tests' rows apart.
	m1, m2 := fmt.Sprintf("93%08d", a.id%100_000_000), fmt.Sprintf("92%08d", a.id%100_000_000)
	r = e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s1), setGuardians(
		linkBody(m1, "Meera Shah", "mother", true, true), linkBody(m2, "Raj Shah", "father", false, false))))
	wantCode(t, "link guardians", r, http.StatusOK, "")
	ids := linkedIDs(t, r)
	mother, father := ids[0], ids[1]
	wantCode(t, "father app off", e.do(t, schoolCall(oa, http.MethodPatch, guardianPath(father),
		map[string]any{"version": 1, "name": "Raj Shah", "mobile": m2, "language": "gu", "app_enabled": false})),
		http.StatusOK, "")

	// Invite: the school's link (code only, no per-guardian token), one SMS queued, audited without the mobile.
	r = e.do(t, schoolCall(oa, http.MethodPost, invitePath(mother), nil))
	wantCode(t, "invite", r, http.StatusAccepted, "")
	if r.body["path"] != "/i/"+a.code || r.body["queued"] != true {
		t.Fatalf("invite: %s", r.raw)
	}
	// Again the same day: no second SMS.
	r = e.do(t, schoolCall(oa, http.MethodPost, invitePath(mother), nil))
	wantCode(t, "invite again", r, http.StatusAccepted, "")
	if r.body["queued"] != false || r.body["path"] != "/i/"+a.code {
		t.Fatalf("invite again: %s", r.raw)
	}
	countInvites := func() int {
		return e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND guardian_id = $2
			AND event = 'invite' AND channel = 'sms'`, a.id, mother)
	}
	if n := countInvites(); n != 1 {
		t.Fatalf("invite rows: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'guardian.invited'
		AND entity_id = $2 AND coalesce(changes::text, '') NOT LIKE '%'||$3||'%'`, a.id, mother, m1); n != 1 {
		t.Fatalf("invite audit rows: %d", n)
	}

	// App access off → refused; nothing queued.
	wantCode(t, "invite app off", e.do(t, schoolCall(oa, http.MethodPost, invitePath(father), nil)),
		http.StatusConflict, "app_disabled")
	// The other school and another campus's user don't see the guardian.
	wantCode(t, "B invites A's guardian", e.do(t, schoolCall(ob, http.MethodPost, invitePath(mother), nil)),
		http.StatusNotFound, "not_found")
	tm := e.staffSession(t, a, "transport_manager", &eastA)
	wantCode(t, "east invites main guardian", e.do(t, schoolCall(tm, http.MethodPost, invitePath(mother), nil)),
		http.StatusNotFound, "not_found")
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE event = 'invite' AND guardian_id = $1`, father); n != 0 {
		t.Fatalf("app-off invite rows: %d", n)
	}

	// The worker sends it with the school's short name and code.
	sms := &fakeSMS{}
	w := worker.OTPSender{DB: e.plat, Keys: e.keys, SMS: sms, Log: slog.New(slog.DiscardHandler)}
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := sms.invitesTo(m1)
	if len(got) != 1 || got[0].Code != a.code || got[0].School != "T" || len(sms.to(m1)) != 0 {
		t.Fatalf("invites sent %+v", got)
	}
	status := func() (st, reason string) {
		const last = ` FROM notifications WHERE tenant_id = $1 AND guardian_id = $2 AND event = 'invite'
			ORDER BY id DESC LIMIT 1`
		e.q(t, `SELECT status`+last, &st, a.id, mother)
		e.q(t, `SELECT coalesce(error, '')`+last, &reason, a.id, mother)
		return st, reason
	}
	if st, _ := status(); st != "sent" {
		t.Fatalf("after send: %s", st)
	}

	// The next day (IST) another invite may go; with no invite template configured it is skipped, not retried.
	e.exec(t, `UPDATE notifications SET dedupe_key = dedupe_key || '-yesterday' WHERE tenant_id = $1 AND guardian_id = $2
		AND event = 'invite'`, a.id, mother)
	r = e.do(t, schoolCall(oa, http.MethodPost, invitePath(mother), nil))
	if r.body["queued"] != true {
		t.Fatalf("next day: %s", r.raw)
	}
	sms.fail = worker.ErrNoTemplate
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	st, reason := status()
	if st != "skipped" || reason != "invite template not configured" || countInvites() != 2 {
		t.Fatalf("no template: %s %q", st, reason)
	}
}
