package students

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errUID = httpx.NewError(http.StatusUnprocessableEntity, "uid_invalid",
		"That isn't a card id: expect 24 or 32 hex characters (a UHF card's EPC), or 8, 14 or 20 (an older card). "+
			"Set the desk reader to hex output, or type the id.")
	errCardInUse = httpx.NewError(http.StatusConflict, "card_in_use",
		"That card is already issued to another student. Revoke it there first.")
	errStudentLeft = httpx.NewError(http.StatusConflict, "student_left",
		"This student has left. Cards are issued to active students only.")
	errNoCard = httpx.NewError(http.StatusNotFound, "not_found", "This student has no card.")
)

// Card is a student's current RFID card.
type Card struct {
	UID      string    `json:"uid" doc:"hex, uppercase"`
	IssuedAt time.Time `json:"issued_at"`
}

var hexUID = regexp.MustCompile(`^[0-9A-F]+$`)

// NormalizeUID turns what a desk reader (USB, keyboard mode: types the id + Enter) or a person typed into the stored
// form: spaces, ':' and '-' dropped, uppercased; a UHF EPC of 96 or 128 bits (24/32 hex, what the Rev R unit reads) or
// a 4-, 7- or 10-byte ISO 14443 UID (8/14/20 hex, older cards, docs/09 V26) — the lengths of protocol.CardIDPattern.
// Decimal output is refused, not converted: its byte order differs by reader model.
func NormalizeUID(s string) (string, bool) {
	u := strings.ToUpper(strings.NewReplacer(" ", "", ":", "", "-", "", "\t", "").Replace(strings.TrimSpace(s)))
	if !hexUID.MatchString(u) {
		return "", false
	}
	switch len(u) {
	case 8, 14, 20, 24, 32:
		return u, true
	}
	return "", false
}

// routeIDs are the student's routes, for the roster bump.
func routeIDs(ids ...*int64) []int64 {
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id != nil {
			out = append(out, *id)
		}
	}
	return out
}

func bumpRosters(ctx context.Context, q *tenantq.Queries, routes []int64) error {
	if len(routes) == 0 {
		return nil
	}
	if err := q.BumpRosters(ctx, routes, []int64{}); err != nil {
		return fmt.Errorf("students: bump rosters: %w", err)
	}
	return nil
}

func activeCard(ctx context.Context, q *tenantq.Queries, studentID int64) (*Card, error) {
	c, err := q.ActiveCard(ctx, studentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("students: active card: %w", err)
	}
	return &Card{UID: c.Uid, IssuedAt: c.IssuedAt}, nil
}

// issueCard gives an active student a card, replacing their current one (revoked "replaced"). The same uid again
// (a second tap at the desk) returns the current card unchanged. The buses of the student's routes get a new roster
// version in the same tx.
func issueCard(ctx context.Context, studentID int64, raw string) (*Card, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	uid, ok := NormalizeUID(raw)
	if !ok {
		return nil, errUID
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	s, err := q.LockStudentForCard(ctx, studentID, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("students: lock for card: %w", err)
	}
	if s.Status != "active" {
		return nil, errStudentLeft
	}
	cur, err := activeCard(ctx, q, studentID)
	if err != nil {
		return nil, err
	}
	if cur != nil && cur.UID == uid {
		return cur, nil
	}
	inUse, err := q.CardInUse(ctx, uid, studentID)
	if err != nil {
		return nil, fmt.Errorf("students: card in use: %w", err)
	}
	if inUse {
		return nil, errCardInUse
	}
	changes := map[string]any{"uid": uid}
	summary := "Issued card " + uid + " to " + s.Name
	if cur != nil {
		reason := "replaced"
		if _, err := q.RevokeCard(ctx, &reason, studentID); err != nil {
			return nil, fmt.Errorf("students: revoke replaced card: %w", err)
		}
		changes["replaced"] = cur.UID
		summary = "Replaced the card of " + s.Name + " with " + uid
	}
	c, err := q.IssueCard(ctx, studentID, uid)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return nil, errCardInUse
		}
		return nil, fmt.Errorf("students: issue card: %w", err)
	}
	if err := bumpRosters(ctx, q, routeIDs(s.ToRouteID, s.FromRouteID)); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "card.issued", Entity: "student", EntityID: studentID,
		Summary: summary, Changes: changes}); err != nil {
		return nil, err
	}
	return &Card{UID: c.Uid, IssuedAt: c.IssuedAt}, nil
}

// revokeCard revokes the student's current card (lost, damaged, returned…); no current card → 404.
func revokeCard(ctx context.Context, studentID int64, reason string) error {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return err
	}
	reason = strings.Join(strings.Fields(reason), " ")
	if reason == "" {
		return errValue
	}
	q, err := queries(ctx)
	if err != nil {
		return err
	}
	s, err := q.LockStudentForCard(ctx, studentID, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return fmt.Errorf("students: lock for card: %w", err)
	}
	c, err := q.RevokeCard(ctx, &reason, studentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNoCard
	}
	if err != nil {
		return fmt.Errorf("students: revoke card: %w", err)
	}
	if err := bumpRosters(ctx, q, routeIDs(s.ToRouteID, s.FromRouteID)); err != nil {
		return err
	}
	return audit.Record(ctx, q, p, audit.Entry{Action: "card.revoked", Entity: "student", EntityID: studentID,
		Summary: "Revoked the card of " + s.Name + " (" + reason + ")", Changes: map[string]any{"uid": c.Uid, "reason": reason}})
}

// rosterChanged: does this edit change what the student's buses carry for them (first name, which buses, whether
// they ride at all)? Stops don't matter to the unit.
func rosterChanged(before, after tenantq.Student) bool {
	return before.Name != after.Name || before.Status != after.Status || before.Transport != after.Transport ||
		!same(before.ToRouteID, after.ToRouteID) || !same(before.FromRouteID, after.FromRouteID)
}

// afterStudentEdit keeps rosters in step with a saved edit: when a carded student's roster entry changed, the buses
// of the old and the new routes get a new roster version. A student who leaves keeps their card (it drops off the
// rosters, which only carry active students), so a mistaken "left" undone puts the same card back; staff revoke it to
// free the uid.
func afterStudentEdit(ctx context.Context, q *tenantq.Queries, before, after tenantq.Student) error {
	if !rosterChanged(before, after) {
		return nil
	}
	cur, err := activeCard(ctx, q, after.ID)
	if err != nil || cur == nil {
		return err
	}
	return bumpRosters(ctx, q, routeIDs(before.ToRouteID, before.FromRouteID, after.ToRouteID, after.FromRouteID))
}
