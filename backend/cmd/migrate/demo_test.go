package main

import (
	"math"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/maps"
)

func TestCheckDemoSecrets(t *testing.T) {
	for _, tc := range []struct {
		name, pw, pin string
		ok            bool
	}{
		{"good", "correct-horse-battery", "042917", true},
		{"short password", "short", "042917", false},
		{"pin too short", "correct-horse-battery", "12345", false},
		{"pin not digits", "correct-horse-battery", "12a456", false},
		{"both empty", "", "", false},
		{"example placeholder", "__GENERATE_DEMO__", "042917", false},
	} {
		if err := checkDemoSecrets(tc.pw, tc.pin); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok=%v", tc.name, err, tc.ok)
		}
	}
}

// The history is the five weekdays before today's IST date, oldest first, even when UTC is still on the day before.
func TestPastSchoolDays(t *testing.T) {
	// Monday 21 Dec 2026, 02:00 IST = Sunday 20:30 UTC.
	now := time.Date(2026, 12, 20, 20, 30, 0, 0, time.UTC)
	got := pastSchoolDays(now, 5)
	want := []string{"2026-12-14", "2026-12-15", "2026-12-16", "2026-12-17", "2026-12-18"}
	if len(got) != len(want) {
		t.Fatalf("got %d days, want %d", len(got), len(want))
	}
	for i, d := range got {
		if ymd(d) != want[i] || d.Location() != clock.IST || d.Hour() != 0 {
			t.Errorf("day %d = %v, want %s at IST midnight", i, d, want[i])
		}
	}
}

func TestEncodePolylineRoundTrip(t *testing.T) {
	pts := [][2]float64{{23.0331, 72.4642}, {23.04, 72.45}, {22.99, 72.53123}}
	got, err := maps.DecodePolyline(encodePolyline(pts))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(pts) {
		t.Fatalf("decoded %d points, want %d", len(got), len(pts))
	}
	for i, p := range got {
		if math.Abs(p.Lat-pts[i][0]) > 1e-5 || math.Abs(p.Lon-pts[i][1]) > 1e-5 {
			t.Errorf("point %d = %+v, want %v", i, p, pts[i])
		}
	}
	// The Google documentation example.
	if s := encodePolyline([][2]float64{{38.5, -120.2}, {40.7, -120.95}, {43.252, -126.453}}); s != "_p~iF~ps|U_ulLnnqC_mqNvxq`@" {
		t.Errorf("example = %q", s)
	}
}

func TestPathMetres(t *testing.T) {
	// 0.01° of latitude ≈ 1,112 m.
	if m := pathMetres([][2]float64{{23, 72.5}, {23.01, 72.5}}); math.Abs(m-1112) > 5 {
		t.Errorf("pathMetres = %.0f, want ≈ 1112", m)
	}
}

// Every bus's stops are distinct and every rider count adds up to the plan (4 buses, 64 riders).
func TestDemoShape(t *testing.T) {
	if len(demoBuses) != 4 {
		t.Fatalf("%d buses", len(demoBuses))
	}
	riders := 0
	for _, b := range demoBuses {
		seen := map[string]bool{}
		for _, s := range b.stops {
			if seen[s] {
				t.Errorf("%s: stop %q twice", b.label, s)
			}
			seen[s] = true
		}
		riders += len(b.stops) * demoRidersPerStop
	}
	if riders != 64 {
		t.Errorf("riders = %d, want 64", riders)
	}
	for di := range demoDays {
		n := 0
		for s := range riders {
			if absent(di, s, riders) {
				n++
			}
		}
		if n != 2 {
			t.Errorf("day %d: %d absences, want 2", di, n)
		}
	}
}

func TestUniversityDemoShape(t *testing.T) {
	if len(demoUniBuses) != 2 {
		t.Fatalf("%d uni buses, want 2", len(demoUniBuses))
	}
	riders := 0
	for _, b := range demoUniBuses {
		seen := map[string]bool{}
		for _, s := range b.stops {
			if seen[s] {
				t.Errorf("%s: stop %q twice", b.label, s)
			}
			seen[s] = true
		}
		riders += len(b.stops) * demoRidersPerStop
	}
	if riders != 32 {
		t.Errorf("uni riders = %d, want 32", riders)
	}
}
