// Package features carries the product switches from the server config to the handlers (M8R.11). The apps and the
// portal read them from GET /api/me and GET /api/admin/me, so a switch turns on without an app release.
//
// Rev R units have no SOS buttons, no GNSS and no camera (docs/02 A33, A34): every switch defaults to off.
// Live location and boarding photos also need the school's own setting (tenant_settings.live_location,
// tenant_settings.photo_on_tap): the config is the master off, the school setting lets one pilot school go first.
package features

import (
	"context"
	"net/http"
)

// Switches are the server-wide halves of the product switches (config SOS_ENABLED, LIVE_LOCATION_ENABLED,
// BOARDING_PHOTOS_ENABLED).
type Switches struct {
	SOS            bool
	LiveLocation   bool
	BoardingPhotos bool
}

// School combines the server switches with one school's settings: a feature is on only when both halves are.
// SOS has no school half (off for every school in Phase 1, docs/05 §7).
func (s Switches) School(liveLocation, photoOnTap bool) Switches {
	return Switches{SOS: s.SOS, LiveLocation: s.LiveLocation && liveLocation, BoardingPhotos: s.BoardingPhotos && photoOnTap}
}

type key struct{}

// Provide makes s available to the handlers.
func Provide(s Switches) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), key{}, s)))
		})
	}
}

// From returns the server switches; without Provide every switch is off.
func From(ctx context.Context) Switches {
	s, _ := ctx.Value(key{}).(Switches)
	return s
}
