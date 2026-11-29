// Package live is the payload of NOTIFY sf_live: ingest sends one per bus when a newer fix is stored or the bus's
// unit goes on/offline (docs/02 §1); the api keeps the same map in memory from it (M4.1).
package live

// Channel is the Postgres NOTIFY channel.
const Channel = "sf_live"

// Notice is one bus's latest state. Keys are short: one is sent per fix (every ~10 s per moving bus), and NOTIFY
// payloads stay far below Postgres's 8000-byte limit.
type Notice struct {
	TenantID  int64    `json:"tn"`
	VehicleID int64    `json:"vh"`
	UnitID    int64    `json:"un"`
	TripID    *int64   `json:"tr,omitempty"`
	At        int64    `json:"at"` // unix seconds of the fix
	Lat       float64  `json:"la"`
	Lon       float64  `json:"lo"`
	SpeedKmh  *float64 `json:"sp,omitempty"`
	Heading   *int     `json:"hd,omitempty"`
	Online    bool     `json:"on"`
}
