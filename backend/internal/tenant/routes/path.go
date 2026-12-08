package routes

import (
	"context"
	"math"
	"net/http"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/maps"
)

// Deps are what the routes services need from outside the request: the Routes API client (nil = not configured,
// stops save without a path) and the browser key handed to the portal's map.
type Deps struct {
	Router     maps.Router
	BrowserKey string
}

type depsKey struct{}

// Provide makes d available to the routes services (mounted next to auth.Provide; registerAPI stays config-free).
func Provide(d Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), depsKey{}, d)))
		})
	}
}

func depsFrom(ctx context.Context) Deps {
	d, _ := ctx.Value(depsKey{}).(Deps) // not mounted = not configured
	return d
}

// routePoints is the drive Google is asked for: to_school the bus starts at the first stop and ends at the campus;
// from_school it starts at the campus and ends at the last stop.
func routePoints(direction string, campus maps.Point, stops []maps.Point) []maps.Point {
	pts := make([]maps.Point, 0, len(stops)+1)
	if direction == "from_school" {
		pts = append(pts, campus)
		return append(pts, stops...)
	}
	pts = append(pts, stops...)
	return append(pts, campus)
}

// plannedOffsets turns the legs of routePoints' drive into each stop's seconds from the route start (rounded).
// to_school: stop 0 is the start (0 s), stop k is after legs 0..k-1. from_school: the start is the campus, so stop k
// is after legs 0..k.
func plannedOffsets(direction string, stops int, p maps.Path) []int32 {
	out := make([]int32, stops)
	var sum float64
	first := 0
	if direction == "from_school" {
		first = 1
	}
	for k := range stops {
		if k+first > 0 {
			sum += p.Legs[k+first-1].Seconds()
		}
		out[k] = int32(min(math.Round(sum), math.MaxInt32))
	}
	return out
}

// samePositions: the ordered positions are what is stored, so the stored path (and Google's offsets) still hold.
func samePositions(stored []maps.Point, sent []maps.Point) bool {
	if len(stored) != len(sent) {
		return false
	}
	for i := range stored {
		if stored[i] != sent[i] {
			return false
		}
	}
	return true
}

// BrowserKey is the referrer-restricted Maps browser key for pages that draw a map (empty = not configured).
func BrowserKey(ctx context.Context) string { return depsFrom(ctx).BrowserKey }
