// Package positions records the crew phone's GPS position during a running trip (M8R.30, docs/02 A38, docs/09 V39).
// Fixes are kept in trip_crew_positions strictly apart from bus tracker positions (never on live maps or stop
// detection), used only for the M8R.29 campus-return trip-end check, and purged on each school's position_retention_days.
package positions

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/ratelimit"
)

// Path is the crew phone position upload endpoint for a running trip.
const Path = "/api/crew/trips/{id}/positions"

const reportsPerMinute = 12

type depsKey struct{}

type deps struct {
	clk   clock.Clock
	limit *ratelimit.Limiter
}

// Provide attaches the clock and per-crew rate limiter (12 requests/min per tenant+user) to the request context.
func Provide(clk clock.Clock) func(http.Handler) http.Handler {
	if clk == nil {
		clk = clock.System{}
	}
	d := deps{clk: clk, limit: ratelimit.New(clk, reportsPerMinute, time.Minute)}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), depsKey{}, d)))
		})
	}
}

func getDeps(ctx context.Context) deps {
	if d, ok := ctx.Value(depsKey{}).(deps); ok {
		return d
	}
	return deps{clk: clock.System{}}
}

// Register adds the crew trip position operation.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "crew-trip-positions", Method: http.MethodPost, Path: Path, Tags: []string{"crew"},
		Summary: "Report crew phone GPS fixes (driver or attendant) while their trip is running; used only for the " +
			"campus-return automatic trip-end check (M8R.29/M8R.30), never for live maps",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked, http.StatusTooManyRequests},
	}, reportOp)
}

// FixIn is one phone GPS fix reported by the crew app.
type FixIn struct {
	At        time.Time `json:"at" doc:"fix timestamp (RFC 3339)"`
	Lat       float64   `json:"lat" minimum:"-90" maximum:"90"`
	Lon       float64   `json:"lon" minimum:"-180" maximum:"180"`
	AccuracyM *float32  `json:"accuracy_m,omitempty" minimum:"0" maximum:"50000" doc:"horizontal accuracy in metres (fixes > 200 m are ignored)"`
}

// ReportRequest carries a small batch of phone fixes (1..20) from the foreground or background location task.
type ReportRequest struct {
	Fixes []FixIn `json:"fixes" minItems:"1" maxItems:"20"`
}

// ReportResult counts how many fixes were stored vs ignored (duplicate, coarse, or out-of-window).
type ReportResult struct {
	Stored  int `json:"stored"`
	Ignored int `json:"ignored"`
}

type reportIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body ReportRequest
}

type reportOut struct{ Body ReportResult }

func reportOp(ctx context.Context, in *reportIn) (*reportOut, error) {
	r, err := report(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &reportOut{Body: *r}, nil
}
