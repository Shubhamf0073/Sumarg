// Package marks is the driver app's manual attendance mark (docs/04 "Driver / attendant app", docs/05 §3): when a
// card is forgotten or the reader fails, the driver or attendant marks a child on the running trip's roster by hand
// or by scanning the QR on the ID card. The server decides board/alight/duplicate by the tap rule, under the same
// per-student lock as ingest's taps, and parents hear about it as for a tap (human decisions 2026-12-17).
package marks

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the trip's manual marks.
const Path = "/api/crew/trips/{id}/boardings"

// Register adds the manual mark operation.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "crew-mark", Method: http.MethodPost, Path: Path, Tags: []string{"crew"},
		Summary: "Manual mark (driver or attendant) of a student on the running trip's roster, by hand or by the ID " +
			"card's QR; the server decides board, alight or duplicate. Once per Idempotency-Key",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, markOp)
}

// MarkRequest is the crew's mark.
type MarkRequest struct {
	Reason    string   `json:"reason" enum:"card_forgotten,reader_fault,qr"`
	StudentID *int64   `json:"student_id,omitempty" minimum:"1" doc:"required unless reason is qr"`
	QR        *string  `json:"qr,omitempty" maxLength:"100" doc:"the ID card's QR: <school code>:<admission no>; required with reason qr"`
	Lat       *float64 `json:"lat,omitempty" minimum:"-90" maximum:"90" doc:"the phone's position, with lon: the stop"`
	Lon       *float64 `json:"lon,omitempty" minimum:"-180" maximum:"180"`
}

// MarkedBoarding is the mark as stored (a duplicate: the boarding it repeats).
type MarkedBoarding struct {
	ID     int64     `json:"id"`
	Kind   string    `json:"kind" enum:"board,alight"`
	At     time.Time `json:"at"`
	Method string    `json:"method" enum:"rfid,manual,door,scan"`
	StopID *int64    `json:"stop_id" doc:"null = off-stop"`
}

// MarkResult is what the server decided.
type MarkResult struct {
	Result   string          `json:"result" enum:"board,alight,duplicate"`
	Boarding *MarkedBoarding `json:"boarding" doc:"the new boarding; for a duplicate, the student's latest on the trip"`
}

type markIn struct {
	ID   int64  `path:"id" minimum:"1"`
	Key  string `header:"Idempotency-Key" required:"true" minLength:"8" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
	Body MarkRequest
}

type markOut struct{ Body MarkResult }

func markOp(ctx context.Context, in *markIn) (*markOut, error) {
	r, err := mark(ctx, in.ID, in.Key, in.Body)
	if err != nil {
		return nil, err
	}
	return &markOut{Body: *r}, nil
}
