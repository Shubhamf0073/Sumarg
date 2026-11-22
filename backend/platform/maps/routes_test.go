package maps

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
)

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := NewClient(config.Secret("server-key"))
	c.Endpoint = srv.URL
	return c
}

func TestRouteRequestAndResponse(t *testing.T) {
	var got request
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("X-Goog-Api-Key") != "server-key" ||
			r.Header.Get("X-Goog-FieldMask") != fieldMask || r.URL.RawQuery != "" {
			t.Errorf("request: %s %s key=%q mask=%q", r.Method, r.URL, r.Header.Get("X-Goog-Api-Key"),
				r.Header.Get("X-Goog-FieldMask"))
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"routes":[{"distanceMeters":4200,"polyline":{"encodedPolyline":"abc"},
			"legs":[{"duration":"95s"},{"duration":"120.5s"},{}]}]}`))
	})
	pts := []Point{{23.1, 72.6}, {23.2, 72.6}, {23.3, 72.6}, {23.03, 72.58}}
	p, err := c.Route(context.Background(), pts)
	if err != nil {
		t.Fatal(err)
	}
	if p.Polyline != "abc" || p.DistanceM != 4200 ||
		!slices.Equal(p.Legs, []time.Duration{95 * time.Second, 120*time.Second + 500*time.Millisecond, 0}) {
		t.Fatalf("path %+v", p)
	}
	if got.Origin.Location.LatLng.Latitude != 23.1 || got.Destination.Location.LatLng.Latitude != 23.03 ||
		len(got.Intermediates) != 2 || got.Intermediates[1].Location.LatLng.Latitude != 23.3 ||
		got.TravelMode != "DRIVE" || got.RoutingPreference != "TRAFFIC_UNAWARE" {
		t.Fatalf("sent %+v", got)
	}
}

func TestRouteFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		is     error
	}{
		"http error":   {http.StatusForbidden, `{"error":{"message":"API key server-key not valid"}}`, nil},
		"no route":     {http.StatusOK, `{}`, ErrNoRoute},
		"leg count":    {http.StatusOK, `{"routes":[{"polyline":{"encodedPolyline":"x"},"legs":[{"duration":"1s"},{"duration":"1s"}]}]}`, nil},
		"bad duration": {http.StatusOK, `{"routes":[{"polyline":{"encodedPolyline":"x"},"legs":[{"duration":"soon"}]}]}`, nil},
		"not json":     {http.StatusOK, `<html>`, nil},
	} {
		c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		})
		_, err := c.Route(context.Background(), []Point{{1, 1}, {2, 2}})
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if tc.is != nil && !errors.Is(err, tc.is) {
			t.Errorf("%s: %v", name, err)
		}
		if strings.Contains(err.Error(), "server-key") {
			t.Errorf("%s: error carries the key or body: %v", name, err)
		}
	}
	c := NewClient(config.Secret("k"))
	for _, n := range []int{0, 1, MaxIntermediates + 3} {
		if _, err := c.Route(context.Background(), make([]Point, n)); err == nil {
			t.Errorf("%d points accepted", n)
		}
	}
	if NewClient(config.Secret("")) != nil {
		t.Error("client without a key")
	}
}
