// Package guardians is the school portal's Guardians screen and a student's guardians with their pickup
// permissions (docs/04 "School portal", docs/05 §2), and invites (an SMS with the school's link, /i/<school code>).
package guardians

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the collection's route; an item is Path + "/{id}". StudentPath is a student's guardians.
const (
	Path        = "/api/school/guardians"
	StudentPath = "/api/school/students/{id}/guardians"
)

// Register adds the guardian operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "guardians-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Guardians of the school (a campus-scoped user gets those linked to their campus's students), paged by id",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "guardians-get", Method: http.MethodGet, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "One guardian with their children",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "guardians-update", Method: http.MethodPatch, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "Edit a guardian (transport), conditional on version; a new mobile or app off ends their sessions",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, update)
	huma.Register(api, huma.Operation{
		OperationID: "guardians-invite", Method: http.MethodPost, Path: Path + "/{id}/invite", Tags: []string{"school"},
		Summary:       "Send a guardian the invite SMS (at most one per guardian per IST day) and get the school's invite link",
		DefaultStatus: http.StatusAccepted,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusLocked},
	}, invite)
	huma.Register(api, huma.Operation{
		OperationID: "student-guardians-get", Method: http.MethodGet, Path: StudentPath, Tags: []string{"school"},
		Summary: "A student's guardians and pickup permissions, primary first",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, getForStudent)
	huma.Register(api, huma.Operation{
		OperationID: "student-guardians-set", Method: http.MethodPut, Path: StudentPath, Tags: []string{"school"},
		Summary: "Replace a student's guardians (by mobile: new ones are made, known ones linked as stored)",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, setForStudent)
}

// ── shapes ──

// GuardianFields are what the school edits on a guardian.
type GuardianFields struct {
	Name       string `json:"name" minLength:"1" maxLength:"120" pattern:"\\S"`
	Mobile     string `json:"mobile" pattern:"^[6-9][0-9]{9}$" doc:"10-digit Indian mobile; the parent app login"`
	Language   string `json:"language" enum:"en,gu,hi" doc:"language of their notifications"`
	AppEnabled bool   `json:"app_enabled" doc:"may sign in to the parent app"`
}

// Guardian is a guardian as the portal shows it.
type Guardian struct {
	ID int64 `json:"id"`
	GuardianFields
	Version   int32     `json:"version" doc:"send it back on PATCH"`
	CreatedAt time.Time `json:"created_at"`
}

// GuardianListItem is a guardians-list row.
type GuardianListItem struct {
	Guardian
	Children int32 `json:"children" doc:"students currently linked (in the user's scope)"`
}

// GuardianChild is one of a guardian's students.
type GuardianChild struct {
	StudentID   int64  `json:"student_id"`
	Name        string `json:"name"`
	AdmissionNo string `json:"admission_no"`
	Relation    string `json:"relation" enum:"mother,father,guardian,grandparent,sibling,other"`
	IsPrimary   bool   `json:"is_primary"`
	CanPickup   bool   `json:"can_pickup"`
}

// GuardianDetail is a guardian with their children.
type GuardianDetail struct {
	Guardian
	Children []GuardianChild `json:"children"`
}

// GuardianSummary is the guardian part of a student's guardian row.
type GuardianSummary struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Mobile     string `json:"mobile"`
	Language   string `json:"language" enum:"en,gu,hi"`
	AppEnabled bool   `json:"app_enabled"`
}

// StudentGuardian is one of a student's guardians.
type StudentGuardian struct {
	Guardian  GuardianSummary `json:"guardian"`
	Relation  string          `json:"relation" enum:"mother,father,guardian,grandparent,sibling,other"`
	IsPrimary bool            `json:"is_primary"`
	CanPickup bool            `json:"can_pickup" doc:"may receive the child at the drop stop"`
}

// StudentGuardianIn is one guardian in a student's guardians save.
type StudentGuardianIn struct {
	Mobile    string `json:"mobile" pattern:"^[6-9][0-9]{9}$"`
	Name      string `json:"name" minLength:"1" maxLength:"120" pattern:"\\S" doc:"used only when the mobile is new to the school"`
	Language  string `json:"language" enum:"en,gu,hi" default:"en" doc:"used only when the mobile is new to the school"`
	Relation  string `json:"relation" enum:"mother,father,guardian,grandparent,sibling,other"`
	IsPrimary bool   `json:"is_primary" doc:"at most one per student"`
	CanPickup bool   `json:"can_pickup" doc:"may receive the child at the drop stop"`
	// LinkExisting confirms linking a guardian the school already has under this mobile with another name.
	LinkExisting bool `json:"link_existing,omitempty" doc:"confirm linking the school's guardian with this mobile though the stored name differs (else 409 guardian_exists)"`
}

type listIn struct {
	After int64  `query:"after" minimum:"0" doc:"cursor from the previous page's next"`
	Limit int32  `query:"limit" minimum:"1" maximum:"200" default:"50"`
	Q     string `query:"q" maxLength:"60" doc:"name contains, or mobile starts with"`
}

type listOut struct {
	Body struct {
		Items []GuardianListItem `json:"items"`
		Next  *int64             `json:"next" doc:"null on the last page"`
	}
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type detailOut struct{ Body GuardianDetail }

// GuardianUpdate replaces every editable field.
type GuardianUpdate struct {
	Version int32 `json:"version" minimum:"1"`
	GuardianFields
}

type updateIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body GuardianUpdate
}

type guardianOut struct{ Body Guardian }

// Invite is the answer to an invite: the school's link (the same for every guardian) and whether an SMS was queued.
type Invite struct {
	Path   string `json:"path" doc:"the school's invite page, /i/<school code>, on the portal's own origin"`
	Queued bool   `json:"queued" doc:"false: this guardian was already sent an invite today (IST), so no new SMS"`
}

type inviteOut struct{ Body Invite }

type linksOut struct {
	Body struct {
		Items []StudentGuardian `json:"items"`
	}
}

type setIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		Guardians []StudentGuardianIn `json:"guardians" maxItems:"6"`
	}
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	items, next, err := listGuardians(ctx, *in)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}

func get(ctx context.Context, in *idIn) (*detailOut, error) {
	d, err := getGuardian(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &detailOut{Body: *d}, nil
}

func update(ctx context.Context, in *updateIn) (*guardianOut, error) {
	g, err := updateGuardian(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &guardianOut{Body: *g}, nil
}

func invite(ctx context.Context, in *idIn) (*inviteOut, error) {
	v, err := inviteGuardian(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &inviteOut{Body: *v}, nil
}

func getForStudent(ctx context.Context, in *idIn) (*linksOut, error) {
	items, err := studentLinks(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out := &linksOut{}
	out.Body.Items = items
	return out, nil
}

func setForStudent(ctx context.Context, in *setIn) (*linksOut, error) {
	items, err := setStudentLinks(ctx, in.ID, in.Body.Guardians)
	if err != nil {
		return nil, err
	}
	out := &linksOut{}
	out.Body.Items = items
	return out, nil
}
