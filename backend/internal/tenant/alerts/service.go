package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such alert.")
	errNoTx     = errors.New("alerts: no request transaction")
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

// sosDetails is what the siren reads from an SOS alert's details.
type sosDetails struct {
	Position  string     `json:"position"`
	PosAt     *time.Time `json:"pos_at"`
	ClearedAt *time.Time `json:"cleared_at"`
	Pushes    int        `json:"pushes"`
}

// openSOS lists the open SOS alerts of the caller's scope (docs/05 §7).
func openSOS(ctx context.Context) (*SOSList, error) {
	p, err := auth.Require(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.OpenSOS(ctx, p.CampusID)
	if err != nil {
		return nil, fmt.Errorf("alerts: open sos: %w", err)
	}
	out := &SOSList{Items: make([]SOS, 0, len(rows))}
	for _, r := range rows {
		var d sosDetails
		_ = json.Unmarshal(r.Details, &d) // written by the server; a missing field reads as zero
		pos := d.Position
		if pos == "" { // a unit's SOS carries its own fix (or none)
			pos = "none"
			if r.Lat != nil {
				pos = "unit"
			}
		}
		out.Items = append(out.Items, SOS{ID: r.ID, At: r.At, Source: r.Source, Bus: r.Bus, Route: r.Route,
			TripID: r.TripID, Lat: r.Lat, Lon: r.Lon, Position: pos, PosAt: d.PosAt, RaisedBy: r.RaisedBy,
			ClearedAt: d.ClearedAt, Pushes: d.Pushes})
	}
	return out, nil
}

// acknowledge marks an open alert of the caller's scope acknowledged (audited); an SOS stops repeating. Another
// school's or campus's alert → 404; one already acknowledged or resolved → returned unchanged. From the portal or
// the staff app (M8R.27).
func acknowledge(ctx context.Context, id int64) (*Ack, error) {
	p, err := auth.RequireWrite(ctx, perms.Live, perms.StaffAlerts)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	r, err := q.AcknowledgeAlert(ctx, id, p.CampusID, p.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("alerts: acknowledge: %w", err)
	}
	if r.Changed {
		if err := audit.Record(ctx, q, p, audit.Entry{Action: "alert.acknowledged", Entity: "alert", EntityID: id,
			Summary: "Acknowledged a " + r.Kind + " alert", Changes: map[string]any{"kind": r.Kind}}); err != nil {
			return nil, err
		}
	}
	return &Ack{ID: r.ID, Kind: r.Kind, Status: r.Status, AcknowledgedAt: r.AcknowledgedAt}, nil
}
