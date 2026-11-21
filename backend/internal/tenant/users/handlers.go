// Package users is the school portal's Settings → Users: staff and crew logins (docs/04 "School portal",
// docs/05 §2, §10).
package users

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the collection's route; an item is Path + "/{id}".
const Path = "/api/school/users"

var writeErrors = []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
	http.StatusUnprocessableEntity, http.StatusLocked}

// Register adds the user operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "users-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Staff and crew of the school (a campus-scoped admin gets only their campus's), paged by id",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "users-get", Method: http.MethodGet, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "One user",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "users-create", Method: http.MethodPost, Path: Path, Tags: []string{"school"},
		Summary:       "Add a user (settings): portal roles get a one-time set-password link, crew a PIN — shown once",
		DefaultStatus: http.StatusCreated, Errors: writeErrors,
	}, create)
	huma.Register(api, huma.Operation{
		OperationID: "users-update", Method: http.MethodPatch, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "Edit a user (settings), conditional on version; deactivating ends their sessions",
		Errors:  writeErrors,
	}, update)
	huma.Register(api, huma.Operation{
		OperationID: "users-password-link", Method: http.MethodPost, Path: Path + "/{id}/password-link",
		Tags: []string{"school"}, Summary: "New one-time set-password link for a portal user (older ones spent)",
		DefaultStatus: http.StatusCreated, Errors: writeErrors,
	}, newLink)
	huma.Register(api, huma.Operation{
		OperationID: "users-pin", Method: http.MethodPost, Path: Path + "/{id}/pin", Tags: []string{"school"},
		Summary:       "New PIN for a driver/attendant (shown once; sessions ended)",
		DefaultStatus: http.StatusCreated, Errors: writeErrors,
	}, newPIN)
}

// ── shapes ──

// UserFields are what a school edits.
type UserFields struct {
	CampusID *int64  `json:"campus_id,omitempty" minimum:"1" doc:"empty = all campuses (always for an owner)"`
	Name     string  `json:"name" minLength:"1" maxLength:"120" pattern:"\\S"`
	Mobile   string  `json:"mobile" pattern:"^[6-9][0-9]{9}$"`
	Email    *string `json:"email,omitempty" maxLength:"254"`
	Role     string  `json:"role" enum:"owner,admin,transport_manager,driver,attendant"`
}

// User is a user as the portal shows it. Secrets never leave the server except once, in Issued.
type User struct {
	ID int64 `json:"id"`
	UserFields
	SecretSet bool      `json:"secret_set" doc:"the user has set their own password/PIN"`
	IsActive  bool      `json:"is_active"`
	Version   int32     `json:"version" doc:"send it back on PATCH"`
	CreatedAt time.Time `json:"created_at"`
}

// Link is a one-time set-password link, shown once; hand it to the person directly.
type Link struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Issued is a user with the secret just issued to them (link for portal roles, PIN for crew), if any.
type Issued struct {
	User User    `json:"user"`
	Link *Link   `json:"link,omitempty"`
	PIN  *string `json:"pin,omitempty" doc:"6 digits, shown once"`
}

type listIn struct {
	After int64 `query:"after" minimum:"0" doc:"cursor from the previous page's next"`
	Limit int32 `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type listOut struct {
	Body struct {
		Items []User `json:"items"`
		Next  *int64 `json:"next" doc:"null on the last page"`
	}
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type userOut struct{ Body User }

type issuedOut struct{ Body Issued }

type createIn struct{ Body UserFields }

// UserUpdate replaces every editable field.
type UserUpdate struct {
	Version int32 `json:"version" minimum:"1"`
	UserFields
	IsActive bool `json:"is_active"`
}

type updateIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body UserUpdate
}

type linkOut struct{ Body Link }

type pinOut struct {
	Body struct {
		PIN string `json:"pin" doc:"6 digits, shown once"`
	}
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	items, next, err := listUsers(ctx, in.After, in.Limit)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}

func get(ctx context.Context, in *idIn) (*userOut, error) {
	u, err := getUser(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &userOut{Body: *u}, nil
}

func create(ctx context.Context, in *createIn) (*issuedOut, error) {
	r, err := createUser(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &issuedOut{Body: *r}, nil
}

func update(ctx context.Context, in *updateIn) (*issuedOut, error) {
	r, err := updateUser(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &issuedOut{Body: *r}, nil
}

func newLink(ctx context.Context, in *idIn) (*linkOut, error) {
	l, err := issueLink(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &linkOut{Body: *l}, nil
}

func newPIN(ctx context.Context, in *idIn) (*pinOut, error) {
	pin, err := resetPIN(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out := &pinOut{}
	out.Body.PIN = pin
	return out, nil
}
