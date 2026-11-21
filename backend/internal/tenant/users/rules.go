package users

import (
	"net/http"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errForbidden = httpx.NewError(http.StatusForbidden, "forbidden",
		"You can't give or change a role above your own.")
	errSelf = httpx.NewError(http.StatusForbidden, "forbidden",
		"You can't change your own role, campus or active state. Ask another owner or admin.")
	errFamily = httpx.NewError(http.StatusUnprocessableEntity, "role_family",
		"A portal user can't become driver/attendant (or the other way). Add a new user instead.")
	errOwnerCampus = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"An owner covers every campus: leave the campus empty.")
)

// rank orders roles (docs/05 §2): nobody makes or edits a user above their own role. An admin may manage admins.
var rank = map[string]int{"owner": 3, "admin": 2, "transport_manager": 1, "driver": 0, "attendant": 0}

// outranks: actor may not act on (or grant) role.
func outranks(role, actor string) bool { return rank[role] > rank[actor] }

func isCrew(role string) bool { return role == "driver" || role == "attendant" }

// actor is the signed-in owner/admin.
type actor struct {
	ID     int64
	Role   string
	Campus *int64
}

// shape is what the rules look at in a user.
type shape struct {
	Role   string
	Campus *int64
	Active bool
}

func sameCampus(a, b *int64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// inScope: a campus-scoped actor reaches only users on their own campus (never an all-campus user).
func (a actor) inScope(campus *int64) bool {
	return a.Campus == nil || (campus != nil && *campus == *a.Campus)
}

// checkCreate applies the rules to a new user. Out of scope → errCampusNotFound (404, as if it didn't exist).
func checkCreate(a actor, u shape) error {
	if outranks(u.Role, a.Role) {
		return errForbidden
	}
	if !a.inScope(u.Campus) {
		return errCampusNotFound
	}
	if u.Role == "owner" && u.Campus != nil {
		return errOwnerCampus
	}
	return nil
}

// checkUpdate applies the rules to an edit of target (before, already found in the actor's scope) into after. The
// last-owner rule needs the database and is checked by the service.
func checkUpdate(a actor, targetID int64, before, after shape) error {
	if outranks(before.Role, a.Role) || outranks(after.Role, a.Role) {
		return errForbidden
	}
	if targetID == a.ID && (before.Role != after.Role || !sameCampus(before.Campus, after.Campus) ||
		before.Active != after.Active) {
		return errSelf
	}
	if isCrew(before.Role) != isCrew(after.Role) {
		return errFamily
	}
	if !a.inScope(after.Campus) {
		return errCampusNotFound
	}
	if after.Role == "owner" && after.Campus != nil {
		return errOwnerCampus
	}
	return nil
}

// losesOwner: the edit takes an active owner away (demotion or deactivation).
func losesOwner(before, after shape) bool {
	return before.Role == "owner" && before.Active && (after.Role != "owner" || !after.Active)
}
