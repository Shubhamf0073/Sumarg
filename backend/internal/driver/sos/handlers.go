// Package sos is the driver app's SOS button (docs/04 "Driver / attendant app", docs/05 §7): a critical sos alert
// with a location, urgent pushes to the campus's owner/admin/transport managers repeated every minute and the portal's
// siren, until a human acknowledges. Either crew member of the trip may press it (human decision 2026-12-16).
package sos

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// errDisabled: SOS is off for every school in Phase 1 (human decision 2026-12-18, docs/02 A34, docs/05 §7). An
// older app build that still shows the button gets this instead of raising an alert.
var errDisabled = httpx.NewError(http.StatusForbidden, "sos_disabled",
	"SOS is switched off. Call the school's transport desk directly.")

type enabledKey struct{}

// Provide tells the SOS operation whether SOS is on (config SOS_ENABLED). Without it, SOS is refused.
func Provide(enabled bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), enabledKey{}, enabled)))
		})
	}
}

func enabled(ctx context.Context) bool {
	on, _ := ctx.Value(enabledKey{}).(bool)
	return on
}

// Path is the SOS action.
const Path = "/api/crew/sos"

// Register adds the crew SOS operation.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "crew-sos", Method: http.MethodPost, Path: Path, Tags: []string{"crew"},
		Summary: "SOS (driver or attendant): a critical alert for the school, pushed every minute and ringing the " +
			"portal until acknowledged. Once per Idempotency-Key (a retry → the same alert)",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, raiseOp)
}

// Request is the app's SOS.
type Request struct {
	TripID *int64   `json:"trip_id,omitempty" minimum:"1" doc:"one of my trips, today's or still running (else 404); omitted → my running trip, else today's nearest"`
	Lat    *float64 `json:"lat,omitempty" minimum:"-90" maximum:"90" doc:"the phone's position, with lon; omitted → the bus's last fix"`
	Lon    *float64 `json:"lon,omitempty" minimum:"-180" maximum:"180"`
}

// Alert is the raised SOS.
type Alert struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	TripID *int64    `json:"trip_id"`
	Status string    `json:"status" enum:"open,acknowledged,resolved"`
}

type raiseIn struct {
	Key  string   `header:"Idempotency-Key" required:"true" minLength:"8" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
	Body *Request `required:"false"`
}

type raiseOut struct{ Body Alert }

func raiseOp(ctx context.Context, in *raiseIn) (*raiseOut, error) {
	if !enabled(ctx) {
		return nil, errDisabled
	}
	var req Request
	if in.Body != nil {
		req = *in.Body
	}
	a, err := raise(ctx, in.Key, req)
	if err != nil {
		return nil, err
	}
	return &raiseOut{Body: *a}, nil
}
