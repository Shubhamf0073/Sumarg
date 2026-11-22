package routes

import (
	"slices"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/maps"
)

func TestRoutePointsAndOffsets(t *testing.T) {
	campus := maps.Point{Lat: 23.03, Lon: 72.58}
	a, b, c := maps.Point{Lat: 23.1, Lon: 72.6}, maps.Point{Lat: 23.2, Lon: 72.6}, maps.Point{Lat: 23.3, Lon: 72.6}
	legs := maps.Path{Legs: []time.Duration{90 * time.Second, 150*time.Second + 400*time.Millisecond, 61 * time.Second}}
	for _, tc := range []struct {
		dir     string
		points  []maps.Point
		offsets []int32
	}{
		// The bus starts at the first stop and drives to school: legs a→b, b→c, c→campus.
		{"to_school", []maps.Point{a, b, c, campus}, []int32{0, 90, 240}},
		// It starts at school: legs campus→a, a→b, b→c.
		{"from_school", []maps.Point{campus, a, b, c}, []int32{90, 240, 301}},
	} {
		if got := routePoints(tc.dir, campus, []maps.Point{a, b, c}); !slices.Equal(got, tc.points) {
			t.Errorf("%s points %v, want %v", tc.dir, got, tc.points)
		}
		if got := plannedOffsets(tc.dir, 3, legs); !slices.Equal(got, tc.offsets) {
			t.Errorf("%s offsets %v, want %v", tc.dir, got, tc.offsets)
		}
	}
	// One stop: to_school is stop → campus (offset 0), from_school campus → stop.
	one := maps.Path{Legs: []time.Duration{5 * time.Minute}}
	if got := plannedOffsets("to_school", 1, one); !slices.Equal(got, []int32{0}) {
		t.Errorf("one stop to_school: %v", got)
	}
	if got := plannedOffsets("from_school", 1, one); !slices.Equal(got, []int32{300}) {
		t.Errorf("one stop from_school: %v", got)
	}
}

func TestSamePositions(t *testing.T) {
	a, b := maps.Point{Lat: 23.1, Lon: 72.6}, maps.Point{Lat: 23.2, Lon: 72.6}
	for _, tc := range []struct {
		name         string
		stored, sent []maps.Point
		want         bool
	}{
		{"same", []maps.Point{a, b}, []maps.Point{a, b}, true},
		{"both empty", nil, []maps.Point{}, true},
		{"reordered", []maps.Point{a, b}, []maps.Point{b, a}, false},
		{"moved", []maps.Point{a, b}, []maps.Point{a, {Lat: 23.2000001, Lon: 72.6}}, false},
		{"added", []maps.Point{a}, []maps.Point{a, b}, false},
		{"removed", []maps.Point{a, b}, []maps.Point{a}, false},
	} {
		if got := samePositions(tc.stored, tc.sent); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func TestClockTime(t *testing.T) {
	for _, s := range []string{"00:00", "07:10", "23:59"} {
		v, err := clockTime(s)
		if err != nil || clockString(v) != s {
			t.Errorf("%s → %v %v → %s", s, v, err, clockString(v))
		}
	}
	if _, err := clockTime("24:00"); err == nil {
		t.Error("24:00 accepted")
	}
}
