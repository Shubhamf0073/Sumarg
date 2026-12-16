//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/worker"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// fakePush records what reached each token and answers per token: "dead-…" is unregistered, "flaky-…" fails for now.
type fakePush struct {
	mu   sync.Mutex
	sent map[string][]worker.PushMessage
}

func (f *fakePush) Send(_ context.Context, m worker.PushMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.HasPrefix(m.Token, "dead-"):
		return fmt.Errorf("fcm: http 404 UNREGISTERED: %w", worker.ErrTokenInvalid)
	case strings.HasPrefix(m.Token, "auth-"):
		return fmt.Errorf("fcm: http 401 UNAUTHENTICATED: %w", worker.ErrPushAuth)
	case strings.HasPrefix(m.Token, "flaky-"):
		return errors.New("fcm: http 503 UNAVAILABLE")
	}
	f.sent[m.Token] = append(f.sent[m.Token], m)
	return nil
}

func (f *fakePush) to(token string) []worker.PushMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sent[token]
}

// TestPushSender (M4.4, docs/05 §6, M1.3a), every school on its own data: a queued push goes only to the live
// tokens of the recipient's app sessions (not revoked, expired, read-only, nor another guardian's or school's), in
// the guardian's language; staff get English; no live token or the app switched off → skipped; a dead token is
// marked invalid; a failing send is retried after 30 s and fails for good on the 4th try.
func TestPushSender(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	fake := &fakePush{sent: map[string][]worker.PushMessage{}}
	w := worker.PushWorker{DB: e.plat, Push: fake, Log: slog.New(slog.DiscardHandler), Clock: clock.System{}}

	session := func(s school, guardian, user *int64, client, extra string) int64 {
		var id int64
		e.q(t, `INSERT INTO sessions (tenant_id, token_hash, guardian_id, user_id, client, expires_at, read_only, revoked_at)
			SELECT $1, $2::bytea, $3, $4, $5, now() + interval '30 days', false, NULL RETURNING id`, &id,
			s.id, []byte(randomUID(t)), guardian, user, client)
		if extra != "" {
			e.exec(t, `UPDATE sessions SET `+extra+` WHERE id = $1`, id)
		}
		return id
	}
	token := func(s school, sess int64, tok string) {
		e.exec(t, `INSERT INTO push_tokens (tenant_id, session_id, platform, fcm_token, app_version)
			VALUES ($1, $2, 'android', $3, '1.0.0')`, s.id, sess, tok)
	}
	queue := func(s school, guardian, user *int64, event, data string) int64 {
		var id int64
		e.q(t, `INSERT INTO notifications (tenant_id, guardian_id, user_id, event, channel, title, body, data, dedupe_key)
			VALUES ($1, $2, $3, $4, 'push', 'STORED', 'stored body', $5::jsonb, $6) RETURNING id`, &id,
			s.id, guardian, user, event, data, randomUID(t))
		return id
	}
	type rowState struct {
		status, err string
		attempts    int
	}
	state := func(id int64) rowState {
		var raw string
		e.q(t, `SELECT status || '|' || coalesce(error, '') || '|' || attempts FROM notifications WHERE id = $1`, &raw, id)
		p := strings.SplitN(raw, "|", 3)
		n, _ := strconv.Atoi(p[2])
		return rowState{status: p[0], err: p[1], attempts: n}
	}

	type fixture struct {
		s                          school
		lang, live, staffTok       string
		boarded, delay, staffAlert int64
		noToken, disabled, dead    int64
		flaky, auth                int64
		deadTok, flakyTok          string
	}
	delayData := `{"screen":"tracking","trip_id":1,"stop_id":2,"late_min":12,"bus":"Bus 12"}`
	setup := func(s school, lang string) fixture {
		f := fixture{s: s, lang: lang}
		g := e.guardian(t, s, randomMobile(t), true)
		e.exec(t, `UPDATE guardians SET language = $2 WHERE id = $1`, g, lang)
		f.live = "live-" + randomUID(t)
		token(s, session(s, &g, nil, "parent_app", ""), f.live)
		// Tokens that must never be pushed to: a revoked, an expired and a read-only session's, and an already
		// invalid token.
		token(s, session(s, &g, nil, "parent_app", "revoked_at = now()"), "revoked-"+randomUID(t))
		token(s, session(s, &g, nil, "parent_app", "expires_at = now() - interval '1 minute'"), "expired-"+randomUID(t))
		token(s, session(s, &g, nil, "parent_app", "read_only = true"), "readonly-"+randomUID(t))
		gone := session(s, &g, nil, "parent_app", "")
		token(s, gone, "invalid-"+randomUID(t))
		e.exec(t, `UPDATE push_tokens SET invalid_at = now() WHERE session_id = $1`, gone)

		f.boarded = queue(s, &g, nil, "boarded",
			`{"screen":"child","student_id":7,"at":"`+time.Now().UTC().Format(time.RFC3339)+`","bus":"Bus 12","first_name":"Aarav"}`)
		f.delay = queue(s, &g, nil, "delay", delayData)

		owner := s.ownerID
		f.staffTok = "staff-" + randomUID(t)
		token(s, session(s, nil, &owner, "driver_app", ""), f.staffTok)
		f.staffAlert = queue(s, nil, &owner, "alert", `{"screen":"alert","alert_id":5,"kind":"sos"}`)

		lonely := e.guardian(t, s, randomMobile(t), true)
		f.noToken = queue(s, &lonely, nil, "delay", delayData)
		off := e.guardian(t, s, randomMobile(t), false)
		token(s, session(s, &off, nil, "parent_app", ""), "off-"+randomUID(t))
		f.disabled = queue(s, &off, nil, "delay", delayData)

		gd := e.guardian(t, s, randomMobile(t), true)
		f.deadTok = "dead-" + randomUID(t)
		token(s, session(s, &gd, nil, "parent_app", ""), f.deadTok)
		f.dead = queue(s, &gd, nil, "delay", delayData)

		gf := e.guardian(t, s, randomMobile(t), true)
		f.flakyTok = "flaky-" + randomUID(t)
		token(s, session(s, &gf, nil, "parent_app", ""), f.flakyTok)
		f.flaky = queue(s, &gf, nil, "delay", delayData)

		ga := e.guardian(t, s, randomMobile(t), true)
		token(s, session(s, &ga, nil, "parent_app", ""), "auth-"+randomUID(t))
		f.auth = queue(s, &ga, nil, "delay", delayData)
		return f
	}
	fa, fb := setup(a, "gu"), setup(b, "hi")
	// School B has the SMS fallback on: the reason says why it wasn't sent either.
	e.exec(t, `INSERT INTO tenant_settings (tenant_id, sms_fallback) VALUES ($1, true)
		ON CONFLICT (tenant_id) DO UPDATE SET sms_fallback = EXCLUDED.sms_fallback`, b.id)

	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}

	for _, f := range []fixture{fa, fb} {
		id := f.s.id
		got := fake.to(f.live)
		if len(got) != 2 {
			t.Fatalf("%d: live token got %d pushes, want 2", id, len(got))
		}
		wantDelay := map[string]string{"gu": "Bus 12 લગભગ 12 મિનિટ મોડી ચાલી રહી છે",
			"hi": "Bus 12 लगभग 12 मिनट देरी से चल रही है"}[f.lang]
		bodies := map[string]bool{got[0].Body: true, got[1].Body: true}
		if !bodies[wantDelay] {
			t.Fatalf("%d: no %s delay text in %v", id, f.lang, bodies)
		}
		for _, m := range got {
			if m.Data["notification_id"] != strconv.FormatInt(f.boarded, 10) &&
				m.Data["notification_id"] != strconv.FormatInt(f.delay, 10) {
				t.Fatalf("%d: another row reached this guardian: %v", id, m.Data)
			}
			if m.Body == "stored body" {
				t.Fatalf("%d: %s guardian got the English text", id, f.lang)
			}
		}
		staff := fake.to(f.staffTok)
		if len(staff) != 1 || staff[0].Body != "stored body" || staff[0].Channel != "alerts" ||
			staff[0].Data["alert_id"] != "5" {
			t.Fatalf("%d: staff push %+v", id, staff)
		}
		for _, row := range []int64{f.boarded, f.delay, f.staffAlert} {
			if st := state(row); st.status != "sent" || st.attempts != 1 {
				t.Fatalf("%d: row %d %+v, want sent", id, row, st)
			}
		}
		noTok := "no live push token"
		if f.s.id == b.id {
			noTok = "no live push token (SMS fallback: no DLT template for this event yet)"
		}
		if st := state(f.noToken); st.status != "skipped" || st.err != noTok || st.attempts != 0 {
			t.Fatalf("%d: no-token row %+v", id, st)
		}
		if st := state(f.disabled); st.status != "skipped" || st.err != "guardian app disabled" {
			t.Fatalf("%d: app-disabled row %+v", id, st)
		}
		if st := state(f.dead); st.status != "skipped" || st.err != noTok {
			t.Fatalf("%d: dead-token row %+v", id, st)
		}
		if n := e.count(t, `SELECT count(*) FROM push_tokens WHERE tenant_id = $1 AND fcm_token = $2 AND invalid_at IS NOT NULL`,
			id, f.deadTok); n != 1 {
			t.Fatalf("%d: dead token not marked invalid", id)
		}
		if st := state(f.flaky); st.status != "queued" || st.attempts != 1 || st.err != "fcm: http 503 UNAVAILABLE" {
			t.Fatalf("%d: flaky row %+v", id, st)
		}
		if n := e.count(t, `SELECT count(*) FROM notifications WHERE id = $1
			AND next_attempt_at BETWEEN now() + interval '20 seconds' AND now() + interval '40 seconds'`, f.flaky); n != 1 {
			t.Fatalf("%d: flaky row not put back by 30 s", id)
		}
		// The sender not authorised (a revoked key, a wrong project) isn't the device's fault: no try is counted, the
		// token stays, the row comes back in 2 min (human decision 2026-12-16, after review).
		if st := state(f.auth); st.status != "queued" || st.attempts != 0 || !strings.Contains(st.err, "UNAUTHENTICATED") {
			t.Fatalf("%d: auth row %+v", id, st)
		}
		if n := e.count(t, `SELECT count(*) FROM notifications WHERE id = $1
			AND next_attempt_at BETWEEN now() + interval '100 seconds' AND now() + interval '140 seconds'`, f.auth); n != 1 {
			t.Fatalf("%d: auth row not put back by 2 min", id)
		}
		if n := e.count(t, `SELECT count(*) FROM push_tokens WHERE tenant_id = $1 AND fcm_token LIKE 'auth-%'
			AND invalid_at IS NULL`, id); n != 1 {
			t.Fatalf("%d: token retired for an auth failure", id)
		}
	}
	// Nothing reached a revoked, expired, read-only, invalid or disabled guardian's token.
	for tok := range fake.sent {
		for _, bad := range []string{"revoked-", "expired-", "readonly-", "invalid-", "off-"} {
			if strings.HasPrefix(tok, bad) {
				t.Fatalf("pushed to a %s token", bad)
			}
		}
	}

	// The 4th failed try is the last: A's flaky row, due again with 3 tries spent, fails for good; B's is left alone.
	e.exec(t, `UPDATE notifications SET attempts = 3, next_attempt_at = now() WHERE id = $1`, fa.flaky)
	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if st := state(fa.flaky); st.status != "failed" || st.attempts != 4 {
		t.Fatalf("A flaky after 4 tries %+v", st)
	}
	if st := state(fb.flaky); st.status != "queued" || st.attempts != 1 {
		t.Fatalf("B flaky touched by A's retry %+v", st)
	}
	// A sent row is never sent again.
	if n := len(fake.to(fa.live)); n != 2 {
		t.Fatalf("A live token got %d pushes after a second drain", n)
	}
}

// TestApproachPush (M4.4, docs/05 §5): every minute, a running trip whose bus is fresh queues one 'approaching' row
// per stop and guardian once the stop's ETA is within approach_minutes or the bus is within 1.5 km — only in the
// school with notify_approach on, never for an absent child, never twice.
func TestApproachPush(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	la, lb := e.liveSchool(t, a), e.liveSchool(t, b)
	clk := worker.AlertClock{DB: e.plat, Log: slog.New(slog.DiscardHandler), Clock: clock.System{}}
	today := "(now() AT TIME ZONE 'Asia/Kolkata')::date"

	setup := func(ls liveSchool) (stop1, stop2 int64) {
		// Stop 1 is where the bus is; stop 2 is 3 km on and 20 min away by plan. The child gets on at stop 1; a
		// second child of another guardian at stop 1 is absent today.
		e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
			VALUES ($1, $2, 1, 'Maple Street', 23.0, 72.5, 1200) RETURNING id`, &stop1, ls.id, ls.route)
		e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
			VALUES ($1, $2, 2, 'Oak Road', 23.027, 72.5, 2400) RETURNING id`, &stop2, ls.id, ls.route)
		e.exec(t, `UPDATE students SET to_stop_id = $2 WHERE tenant_id = $1 AND to_route_id = $3`, ls.id, stop1, ls.route)
		var absent int64
		e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, to_stop_id)
			VALUES ($1, $2, 'L-009', 'Away', 'Grade 2', $3, $4) RETURNING id`, &absent, ls.id, e.campusOf(t, ls.school),
			ls.route, stop1)
		g := e.guardian(t, ls.school, randomMobile(t), true)
		e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
			VALUES ($1, $2, $3, 'mother', true)`, ls.id, absent, g)
		e.exec(t, `INSERT INTO absences (tenant_id, student_id, on_date, direction) VALUES ($1, $2, `+today+`, 'to_school')`,
			ls.id, absent)
		e.exec(t, `INSERT INTO vehicle_live (tenant_id, vehicle_id, trip_id, at, lat, lon)
			VALUES ($1, $2, $3, now() - interval '10 seconds', 23.0, 72.5)`, ls.id, ls.bus1, ls.trip)
		return stop1, stop2
	}
	sa, _ := setup(la)
	setup(lb)
	e.exec(t, `INSERT INTO tenant_settings (tenant_id, notify_approach) VALUES ($1, false)
		ON CONFLICT (tenant_id) DO UPDATE SET notify_approach = EXCLUDED.notify_approach`, b.id)

	for range 2 { // the second minute adds nothing
		if _, err := clk.Check(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	rows := func(s school) int {
		return e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'approaching'`, s.id)
	}
	if n := rows(a); n != 1 {
		t.Fatalf("A approaching rows = %d, want 1 (the present child's guardian at stop 1)", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'approaching'
		AND guardian_id = $2 AND channel = 'push' AND (data->>'stop_id')::bigint = $3 AND data->>'screen' = 'tracking'
		AND body LIKE '% is about % min from Maple Street'`, a.id, la.guardian, sa); n != 1 {
		t.Fatal("A approaching row: wrong guardian, stop or text")
	}
	if n := rows(b); n != 0 {
		t.Fatalf("B (notify_approach off) approaching rows = %d", n)
	}
}
