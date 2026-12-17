// Package announcements is the portal's announcements to parents (docs/04 "School portal", docs/05 §4; M6.1): the
// list, and a new one pushed at once to the guardians of the active students in its reach. Posting is for the owner
// and admins only (human decision 2026-12-17); school-wide only by an all-campus user.
package announcements

import (
	"context"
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

// Path is the collection's route.
const Path = "/api/school/announcements"

// Register adds the announcement operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "announcements-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Announcements of my scope, newest first (paged by before)",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "announcements-create", Method: http.MethodPost, Path: Path, Tags: []string{"school"},
		Summary: "Post an announcement (owner/admin): pushed at once to the guardians in its reach — the school, " +
			"a campus or a route",
		DefaultStatus: http.StatusCreated,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, create)
}

// AnnouncementRef is a named row.
type AnnouncementRef struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

// Announcement is one announcement.
type Announcement struct {
	ID         int64            `json:"id"`
	Title      string           `json:"title"`
	Body       string           `json:"body"`
	Campus     *AnnouncementRef `json:"campus" doc:"label = the campus name; a route's campus too"`
	Route      *AnnouncementRef `json:"route" doc:"label = code · name"`
	CreatedBy  AnnouncementRef  `json:"created_by" doc:"label = the user's name"`
	CreatedAt  time.Time        `json:"created_at"`
	Recipients *int64           `json:"recipients,omitempty" doc:"guardians pushed (in the create answer only)"`
}

type listIn struct {
	Before int64 `query:"before" minimum:"0" doc:"cursor from the previous page's next"`
	Limit  int32 `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type listOut struct {
	Body struct {
		Items []Announcement `json:"items"`
		Next  *int64         `json:"next" doc:"null on the last page"`
	}
}

// NewAnnouncement is the create body: neither campus nor route = the whole school.
type NewAnnouncement struct {
	Title    string `json:"title" minLength:"1" maxLength:"80"`
	Body     string `json:"body" minLength:"1" maxLength:"1000"`
	CampusID *int64 `json:"campus_id,omitempty" minimum:"1"`
	RouteID  *int64 `json:"route_id,omitempty" minimum:"1" doc:"its campus is implied"`
}

type createIn struct{ Body NewAnnouncement }

type itemOut struct{ Body Announcement }

var (
	errNotFound  = httpx.NewError(http.StatusNotFound, "not_found", "No such campus or route.")
	errScope     = httpx.NewError(http.StatusForbidden, "campus_scope", "Only a user who covers every campus can post to the whole school.")
	errInactive  = httpx.NewError(http.StatusConflict, "campus_inactive", "That campus is switched off.")
	errBoth      = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "Pick a campus or a route, not both.")
	errBlank     = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "Give it a title and a message.")
	errNoTx      = errors.New("announcements: no request transaction")
	postingRoles = map[string]bool{"owner": true, "admin": true}
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func rows(ctx context.Context, q *tenantq.Queries, before *int64, scope *int64, lim int32) ([]Announcement, error) {
	rs, err := q.ListAnnouncements(ctx, before, scope, lim)
	if err != nil {
		return nil, fmt.Errorf("announcements: list: %w", err)
	}
	out := make([]Announcement, 0, len(rs))
	for _, r := range rs {
		a := Announcement{ID: r.ID, Title: r.Title, Body: r.Body, CreatedBy: AnnouncementRef{ID: r.CreatedBy, Label: r.CreatorName},
			CreatedAt: r.CreatedAt}
		if r.CampusID != nil && r.CampusName != nil {
			a.Campus = &AnnouncementRef{ID: *r.CampusID, Label: *r.CampusName}
		}
		if r.RouteID != nil {
			a.Route = &AnnouncementRef{ID: *r.RouteID, Label: *r.RouteCode + " · " + *r.RouteName}
		}
		out = append(out, a)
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
	items, err := rows(ctx, q, before, p.Scope(), in.Limit+1)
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

// create posts an announcement and queues its pushes in the same tx (audited).
func create(ctx context.Context, in *createIn) (*itemOut, error) {
	p, err := auth.RequireWrite(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	if !postingRoles[p.Role] {
		return nil, auth.ErrForbidden
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	b := in.Body
	title := strings.Join(strings.Fields(b.Title), " ")
	body := strings.TrimSpace(b.Body)
	if title == "" || body == "" {
		return nil, errBlank
	}
	arg := tenantq.CreateAnnouncementParams{Title: title, Body: body, UserID: p.UserID}
	reach := "the whole school"
	switch {
	case b.CampusID != nil && b.RouteID != nil:
		return nil, errBoth
	case b.RouteID != nil:
		r, err := q.AnnouncementRoute(ctx, *b.RouteID, p.Scope())
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("announcements: route: %w", err)
		}
		if !r.CampusActive {
			return nil, errInactive
		}
		arg.RouteID, reach = &r.ID, "a route"
	case b.CampusID != nil:
		c, err := q.AnnouncementCampus(ctx, *b.CampusID, p.Scope())
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("announcements: campus: %w", err)
		}
		if !c.IsActive {
			return nil, errInactive
		}
		arg.CampusID, reach = &c.ID, "a campus"
	case p.CampusID != nil:
		return nil, errScope
	}
	row, err := q.CreateAnnouncement(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("announcements: create: %w", err)
	}
	n, err := q.QueueAnnouncementPush(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("announcements: push: %w", err)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "announcement.created", Entity: "announcement",
		EntityID: row.ID, Summary: fmt.Sprintf("Announced to %s (%d guardians): %s", reach, n, title),
		Changes: map[string]any{"title": title, "campus_id": arg.CampusID, "route_id": arg.RouteID,
			"recipients": n}}); err != nil {
		return nil, err
	}
	before := row.ID + 1
	items, err := rows(ctx, q, &before, p.Scope(), 1)
	if err != nil {
		return nil, err
	}
	if len(items) != 1 || items[0].ID != row.ID {
		return nil, errNotFound
	}
	items[0].Recipients = &n
	return &itemOut{Body: items[0]}, nil
}
