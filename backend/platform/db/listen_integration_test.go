//go:build integration

package db_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
)

// Listen delivers NOTIFY payloads on its channel only, and after its connection is killed it LISTENs again
// (OnListen runs once more) and keeps delivering.
func TestListenDeliversAndReconnects(t *testing.T) {
	appURL := os.Getenv("TEST_APP_URL")
	if appURL == "" {
		t.Skip("TEST_APP_URL not set")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pool, err := db.OpenApp(ctx, config.Secret(appURL), db.Options{Name: "test-listen", MaxConns: 3})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	channel := "test_listen_" + strings.ToLower(randomSuffix(t))

	listened := make(chan struct{}, 4)
	got := make(chan string, 16)
	done := make(chan error, 1)
	go func() {
		done <- db.Bind(pool).Listen(ctx, db.Listener{
			Channel:  channel,
			OnListen: func() { listened <- struct{}{} },
			OnNotify: func(p string) { got <- p },
			Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()
	wait := func(what string) {
		t.Helper()
		select {
		case <-listened:
		case <-time.After(10 * time.Second):
			t.Fatalf("no LISTEN (%s)", what)
		}
	}
	expect := func(want string) {
		t.Helper()
		select {
		case p := <-got:
			if p != want {
				t.Fatalf("payload %q, want %q", p, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("payload %q never arrived", want)
		}
	}
	notify := func(ch, payload string) {
		t.Helper()
		if _, err := pool.Exec(ctx, "SELECT pg_notify($1, $2)", ch, payload); err != nil {
			t.Fatal(err)
		}
	}

	wait("first")
	notify(channel+"_other", "not mine")
	notify(channel, "one")
	expect("one")

	// Kill the listening backend (same role: allowed); Listen reconnects and LISTENs again.
	var killed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE usename = current_user AND query = 'LISTEN "' || $1 || '"') k`, channel).Scan(&killed); err != nil {
		t.Fatal(err)
	}
	if killed != 1 {
		t.Fatalf("terminated %d listening backends, want 1", killed)
	}
	wait("after the connection was killed")
	notify(channel, "two")
	expect("two")

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Listen returned %v after cancel, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Listen did not return after cancel")
	}
}
