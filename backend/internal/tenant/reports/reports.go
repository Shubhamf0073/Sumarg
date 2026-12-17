// Package reports is the portal's CSV reports, a student's data export and the audit trail (docs/04 "School portal",
// docs/05 §2, docs/07 §3; M6.2). Reads run in the request's read-only tx; the export is a POST because it is audited.
package reports

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// Routes.
const (
	PathReport = "/api/school/reports/{kind}.csv"
	PathExport = "/api/school/students/{id}/export.csv"
	PathAudit  = "/api/school/audit"
)

// maxDays is the longest report range (to − from).
const maxDays = 92

// Register adds the report, export and audit operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "reports-csv", Method: http.MethodGet, Path: PathReport, Tags: []string{"school"},
		Summary:   "A CSV report of my scope over IST dates from … to (at most 92 days)",
		Responses: csvResponses(),
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
			http.StatusUnprocessableEntity},
	}, report)
	huma.Register(api, huma.Operation{
		OperationID: "students-export", Method: http.MethodPost, Path: PathExport, Tags: []string{"school"},
		Summary:   "A student's records for a parent's request (boardings with trip times), audited",
		Responses: csvResponses(),
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, export)
	huma.Register(api, huma.Operation{
		OperationID: "audit-list", Method: http.MethodGet, Path: PathAudit, Tags: []string{"school"},
		Summary: "Audit trail of my scope, newest first (paged by before)",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, auditList)
}

type reportIn struct {
	Kind  string `path:"kind" enum:"boardings,trips,alerts,incidents"`
	From  string `query:"from" format:"date" required:"true" doc:"IST date"`
	To    string `query:"to" format:"date" required:"true" doc:"IST date, at most 92 days after from"`
	Route int64  `query:"route" minimum:"0" doc:"one route of my scope (0 or absent = all)"`
}

var (
	errDate = httpx.NewError(http.StatusUnprocessableEntity, "date_invalid",
		"Pick a range of at most 92 days, from before to.")
	errRoute = httpx.NewError(http.StatusNotFound, "not_found", "No such route.")
	errNoTx  = errors.New("reports: no request transaction")
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

// dateRange parses from/to (IST dates) and checks to ≥ from and to − from ≤ maxDays.
func dateRange(f, t string) (from, to time.Time, err error) {
	from, e1 := time.ParseInLocation(time.DateOnly, f, clock.IST)
	to, e2 := time.ParseInLocation(time.DateOnly, t, clock.IST)
	if e1 != nil || e2 != nil || to.Before(from) || to.Sub(from) > maxDays*24*time.Hour {
		return time.Time{}, time.Time{}, errDate
	}
	return from, to, nil
}

func pgDate(t time.Time) pgtype.Date {
	return pgtype.Date{Time: time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
}

func report(ctx context.Context, in *reportIn) (*csvOut, error) {
	p, err := auth.Require(ctx, perms.Reports)
	if err != nil {
		return nil, err
	}
	from, to, err := dateRange(in.From, in.To)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	var route *int64
	if in.Route > 0 {
		if _, err := q.ReportRouteInScope(ctx, in.Route, p.Scope()); errors.Is(err, pgx.ErrNoRows) {
			return nil, errRoute
		} else if err != nil {
			return nil, fmt.Errorf("reports: route: %w", err)
		}
		route = &in.Route
	}
	var body []byte
	switch in.Kind {
	case "boardings":
		body, err = boardings(ctx, q, tenantq.ReportBoardingsParams{FromDate: pgDate(from), ToDate: pgDate(to),
			Route: route, Scope: p.Scope(), Lim: maxRows + 1})
	case "trips":
		body, err = trips(ctx, q, tenantq.ReportTripsParams{FromDate: pgDate(from), ToDate: pgDate(to),
			Route: route, Scope: p.Scope(), Lim: maxRows + 1})
	case "alerts":
		body, err = alerts(ctx, q, tenantq.ReportAlertsParams{FromAt: from, UntilAt: to.AddDate(0, 0, 1),
			Route: route, Scope: p.Scope(), Lim: maxRows + 1})
	case "incidents":
		body, err = incidents(ctx, q, tenantq.ReportIncidentsParams{FromAt: from, UntilAt: to.AddDate(0, 0, 1),
			Route: route, Scope: p.Scope(), Lim: maxRows + 1})
	default: // the enum tag refuses anything else
		return nil, errDate
	}
	if err != nil {
		return nil, err
	}
	return download(in.Kind+"_"+in.From+"_"+in.To+".csv", body), nil
}

func boardings(ctx context.Context, q *tenantq.Queries, arg tenantq.ReportBoardingsParams) ([]byte, error) {
	rs, err := q.ReportBoardings(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("reports: boardings: %w", err)
	}
	return table([]string{"date", "route", "direction", "trip_id", "admission_no", "student", "class", "section",
		"event", "method", "time", "stop", "voided_at", "void_reason"}, len(rs), func(i int) []string {
		r := rs[i]
		return []string{r.Day, r.Route, r.Direction, strconv.FormatInt(r.TripID, 10), r.AdmissionNo, r.Student,
			r.ClassName, r.Section, r.Kind, r.Method, r.At, str(r.Stop), r.VoidedAt, str(r.VoidReason)}
	})
}

// km is metres as kilometres with one decimal ("" when unknown).
func km(m *int32) string {
	if m == nil {
		return ""
	}
	return strconv.FormatFloat(float64(*m)/1000, 'f', 1, 64)
}

func trips(ctx context.Context, q *tenantq.Queries, arg tenantq.ReportTripsParams) ([]byte, error) {
	rs, err := q.ReportTrips(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("reports: trips: %w", err)
	}
	return table([]string{"date", "route", "direction", "bus", "driver", "attendant", "status", "started_at",
		"started_by", "ended_at", "ended_by", "km", "boarded", "cancel_reason"}, len(rs), func(i int) []string {
		r := rs[i]
		return []string{r.Day, r.Route, r.Direction, r.Bus, str(r.Driver), str(r.Attendant), r.Status, r.StartedAt,
			str(r.StartedBy), r.EndedAt, str(r.EndedBy), km(r.DistanceM), strconv.Itoa(int(r.Boarded)),
			str(r.CancelReason)}
	})
}

func alerts(ctx context.Context, q *tenantq.Queries, arg tenantq.ReportAlertsParams) ([]byte, error) {
	rs, err := q.ReportAlerts(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("reports: alerts: %w", err)
	}
	return table([]string{"id", "time", "kind", "severity", "status", "bus", "route", "trip_id", "source",
		"acknowledged_at", "resolved_at", "minutes_to_ack", "resolution"}, len(rs), func(i int) []string {
		r := rs[i]
		return []string{strconv.FormatInt(r.ID, 10), r.At, r.Kind, r.Severity, r.Status, str(r.Bus), str(r.Route),
			id(r.TripID), r.Source, r.AcknowledgedAt, r.ResolvedAt, r.MinutesToAck, str(r.Resolution)}
	})
}

func incidents(ctx context.Context, q *tenantq.Queries, arg tenantq.ReportIncidentsParams) ([]byte, error) {
	rs, err := q.ReportIncidents(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("reports: incidents: %w", err)
	}
	return table([]string{"id", "time", "kind", "status", "bus", "route", "trip_id", "reported_by", "description",
		"photos", "resolution"}, len(rs), func(i int) []string {
		r := rs[i]
		return []string{strconv.FormatInt(r.ID, 10), r.At, r.Kind, r.Status, str(r.Bus), str(r.Route), id(r.TripID),
			r.ReportedBy, r.Description, strconv.Itoa(int(r.Photos)), str(r.Resolution)}
	})
}
