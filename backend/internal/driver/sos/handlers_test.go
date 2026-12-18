package sos

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestSOSOffByDefault: SOS is off in Phase 1 (human decision 2026-12-18): without Provide(true) the operation refuses
// before touching anything, so an old app build can't raise an alert.
func TestSOSOffByDefault(t *testing.T) {
	if _, err := raiseOp(context.Background(), &raiseIn{Key: "k-12345678"}); !errors.Is(err, errDisabled) {
		t.Fatalf("no switch: %v, want sos_disabled", err)
	}
	var seen bool
	Provide(false)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = enabled(r.Context()) })).
		ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, Path, nil))
	if seen {
		t.Fatal("Provide(false) switched SOS on")
	}
	Provide(true)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = enabled(r.Context()) })).
		ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, Path, nil))
	if !seen {
		t.Fatal("Provide(true) left SOS off")
	}
}
