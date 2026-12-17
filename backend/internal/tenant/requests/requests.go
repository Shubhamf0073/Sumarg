// Package requests is the portal's inbox of parent requests (docs/04 "School portal", docs/05 §8; M6.1): list,
// approve, reject. A decision pushes request_update to the child's guardians; approving changes nothing else —
// staff make the change by hand (human decision 2026-12-17).
package requests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// Paths: the list and the two decisions.
const (
	Path        = "/api/school/requests"
	PathApprove = "/api/school/requests/{id}/approve"
	PathReject  = "/api/school/requests/{id}/reject"
)

// Register adds the request operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "requests-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Parent requests of my scope, newest first (paged by before)",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, list)
	errs := []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
		http.StatusUnprocessableEntity, http.StatusLocked}
	huma.Register(api, huma.Operation{
		OperationID: "requests-approve", Method: http.MethodPost, Path: PathApprove, Tags: []string{"school"},
		Summary: "Approve an open request (pushes the guardians; make the change itself by hand)", Errors: errs,
	}, approve)
	huma.Register(api, huma.Operation{
		OperationID: "requests-reject", Method: http.MethodPost, Path: PathReject, Tags: []string{"school"},
		Summary: "Reject an open request with a response (pushes the guardians)", Errors: errs,
	}, reject)
}

// RequestStudent is the request's child.
type RequestStudent struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ClassName string `json:"class_name"`
	Section   string `json:"section"`
}

// RequestSender is who sent it.
type RequestSender struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Mobile string `json:"mobile"`
}

// SchoolRequest is one parent request as listed.
type SchoolRequest struct {
	ID        int64           `json:"id"`
	Kind      string          `json:"kind" enum:"stop_change,pickup_person,contact,other"`
	Details   json.RawMessage `json:"details" doc:"as the parent sent it, by kind (docs/04 parent requests)"`
	Status    string          `json:"status" enum:"open,approved,rejected,closed"`
	Student   RequestStudent  `json:"student"`
	SentBy    RequestSender   `json:"sent_by"`
	CreatedAt time.Time       `json:"created_at"`
	HandledBy *string         `json:"handled_by"`
	HandledAt *time.Time      `json:"handled_at"`
	Response  *string         `json:"response"`
}

type listIn struct {
	Status string `query:"status" enum:"open,handled,all" default:"open"`
	Before int64  `query:"before" minimum:"0" doc:"cursor from the previous page's next"`
	Limit  int32  `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type listOut struct {
	Body struct {
		Items []SchoolRequest `json:"items"`
		Next  *int64          `json:"next" doc:"null on the last page"`
	}
}

// RequestDecision is the approve/reject body.
type RequestDecision struct {
	Response string `json:"response,omitempty" maxLength:"300" doc:"to the parent; required to reject"`
}

type decideIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body RequestDecision
}

type itemOut struct{ Body SchoolRequest }

var (
	errNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such request.")
	errHandled  = httpx.NewError(http.StatusConflict, "request_handled", "This request was already handled.")
	errNoTx     = errors.New("requests: no request transaction")
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func rows(ctx context.Context, q *tenantq.Queries, status string, before *int64, scope *int64, lim int32) ([]SchoolRequest, error) {
	rs, err := q.ListRequests(ctx, status, before, scope, lim)
	if err != nil {
		return nil, fmt.Errorf("requests: list: %w", err)
	}
	out := make([]SchoolRequest, 0, len(rs))
	for _, r := range rs {
		d := r.Details
		if len(d) == 0 {
			d = []byte("{}")
		}
		out = append(out, SchoolRequest{ID: r.ID, Kind: r.Kind, Details: d, Status: r.Status,
			Student:   RequestStudent{ID: r.StudentID, Name: r.StudentName, ClassName: r.ClassName, Section: r.Section},
			SentBy:    RequestSender{ID: r.GuardianID, Name: r.GuardianName, Mobile: r.GuardianMobile},
			CreatedAt: r.CreatedAt, HandledBy: r.HandledBy, HandledAt: r.HandledAt, Response: r.Response})
	}
	return out, nil
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	p, err := auth.Require(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	var before *int64
	if in.Before > 0 {
		before = &in.Before
	}
	items, err := rows(ctx, q, in.Status, before, p.Scope(), in.Limit+1)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	if len(items) > int(in.Limit) {
		items = items[:in.Limit]
		n := items[in.Limit-1].ID
		out.Body.Next = &n
	}
	out.Body.Items = items
	return out, nil
}

func approve(ctx context.Context, in *decideIn) (*itemOut, error) { return decide(ctx, in, "approved") }
func reject(ctx context.Context, in *decideIn) (*itemOut, error)  { return decide(ctx, in, "rejected") }

// decide approves or rejects an open request of the caller's scope, queues request_update for the child's active
// guardians and audits it, all in the request tx.
func decide(ctx context.Context, in *decideIn, status string) (*itemOut, error) {
	p, err := auth.RequireWrite(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	resp := strings.Join(strings.Fields(in.Body.Response), " ")
	if status == "rejected" && resp == "" {
		return nil, httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "Tell the parent why.")
	}
	r, err := q.HandleRequest(ctx, tenantq.HandleRequestParams{Status: status, UserID: p.UserID, Response: resp,
		ID: in.ID, Scope: p.Scope()})
	if errors.Is(err, pgx.ErrNoRows) {
		exists, xerr := q.RequestExists(ctx, in.ID, p.Scope())
		if xerr != nil {
			return nil, fmt.Errorf("requests: exists: %w", xerr)
		}
		if exists {
			return nil, errHandled
		}
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("requests: %s: %w", status, err)
	}
	if _, err := q.QueueRequestUpdate(ctx, r.ID); err != nil {
		return nil, fmt.Errorf("requests: push: %w", err)
	}
	verb := map[string]string{"approved": "Approved", "rejected": "Rejected"}[status]
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "request." + status, Entity: "request", EntityID: r.ID,
		Summary: verb + " a " + strings.ReplaceAll(r.Kind, "_", " ") + " request",
		Changes: map[string]any{"kind": r.Kind, "student_id": r.StudentID, "response": resp}}); err != nil {
		return nil, err
	}
	before := r.ID + 1
	items, err := rows(ctx, q, "all", &before, p.Scope(), 1)
	if err != nil {
		return nil, err
	}
	if len(items) != 1 || items[0].ID != r.ID {
		return nil, errNotFound
	}
	return &itemOut{Body: items[0]}, nil
}
