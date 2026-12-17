// Package incidents is the driver app's incident report (docs/04 "Driver / attendant app"): a breakdown, accident,
// medical or other event on a trip, with up to four small JPEG photos. Recorded and audited only — staff see it in the
// portal (M6); the photos expire like boarding photos (human decision 2026-12-17, invariant 6).
package incidents

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the crew's incident reports.
const Path = "/api/crew/incidents"

// MaxPhotos is how many photos one report carries.
const MaxPhotos = 4

// Register adds the incident operation.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "crew-incident", Method: http.MethodPost, Path: Path, Tags: []string{"crew"},
		Summary: "Report an incident (driver or attendant) with up to 4 JPEG photos of at most 64 KB each. Once " +
			"per Idempotency-Key (a retry → the same incident)",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, reportOp)
}

// IncidentForm is the report's multipart form.
type IncidentForm struct {
	Kind        string          `form:"kind" required:"true" enum:"breakdown,accident,medical,student_issue,traffic,harassment,other"`
	Description string          `form:"description" required:"true" minLength:"1" maxLength:"1000"`
	TripID      int64           `form:"trip_id" required:"false" minimum:"0" doc:"one of my trips today or still running; 0/omitted → as SOS"`
	Photos      []huma.FormFile `form:"photos" required:"false" contentType:"image/jpeg" doc:"0–4 JPEGs, each ≤ 64 KB"`
}

// CrewIncident is the stored report.
type CrewIncident struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"`
	Status string    `json:"status" enum:"open,in_progress,resolved"`
	TripID *int64    `json:"trip_id"`
	Photos int       `json:"photos"`
}

type reportIn struct {
	Key     string `header:"Idempotency-Key" required:"true" minLength:"8" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
	RawBody huma.MultipartFormFiles[IncidentForm]
}

type reportOut struct{ Body CrewIncident }

func reportOp(ctx context.Context, in *reportIn) (*reportOut, error) {
	f := in.RawBody.Data()
	defer closeAll(f.Photos)
	r, err := report(ctx, in.Key, *f)
	if err != nil {
		return nil, err
	}
	return &reportOut{Body: *r}, nil
}

func closeAll(fs []huma.FormFile) {
	for _, f := range fs {
		if f.File != nil {
			_ = f.Close()
		}
	}
}

// Provide puts FILES_DIR in each request's context (main mounts it; an unmounted API refuses photos with a 500).
func Provide(filesDir string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), dirKey{}, filesDir)))
		})
	}
}

type dirKey struct{}

func filesDir(ctx context.Context) string {
	d, _ := ctx.Value(dirKey{}).(string)
	return d
}
