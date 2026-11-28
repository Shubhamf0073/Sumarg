package calendar

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errNotFound  = httpx.NewError(http.StatusNotFound, "not_found", "No such holiday.")
	errDuplicate = httpx.NewError(http.StatusConflict, "duplicate", "That date is already a holiday.")
	errDate      = httpx.NewError(http.StatusUnprocessableEntity, "date_invalid",
		"A holiday can be today or up to 400 days ahead.")
	errValue = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the values isn't accepted. Check the form and try again.")
	errNoSettings = errors.New("calendar: the school has no settings row")
	errNoTx       = errors.New("calendar: no request transaction")
)

// readers: the school's managers and its transport staff see the calendar (it is school-wide, so no campus scope).
var readers = []string{perms.Settings, perms.Transport}

// defaultDays is tenant_settings.school_days's default, shown for a school without a settings row.
var defaultDays = []int16{1, 2, 3, 4, 5}

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

// writer: the calendar belongs to the whole school, so only an all-campus settings user changes it.
func writer(ctx context.Context) (*auth.Principal, *tenantq.Queries, error) {
	p, err := auth.RequireWrite(ctx, perms.Settings)
	if err != nil {
		return nil, nil, err
	}
	if err := p.RequireAllCampuses(); err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	return p, q, nil
}

func getCalendar(ctx context.Context) (*Calendar, error) {
	if _, err := auth.Require(ctx, readers...); err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	days, err := q.GetSchoolDays(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		days = defaultDays
	} else if err != nil {
		return nil, fmt.Errorf("calendar: school days: %w", err)
	}
	return calendarOf(ctx, q, days)
}

func calendarOf(ctx context.Context, q *tenantq.Queries, days []int16) (*Calendar, error) {
	rows, err := q.ListUpcomingHolidays(ctx)
	if err != nil {
		return nil, fmt.Errorf("calendar: holidays: %w", err)
	}
	c := &Calendar{SchoolDays: sorted(days), Holidays: make([]Holiday, 0, len(rows))}
	for _, r := range rows {
		c.Holidays = append(c.Holidays, Holiday{ID: r.ID, OnDate: dateOut(r.OnDate), Name: r.Name})
	}
	return c, nil
}

// NormalizeDays checks ISO weekdays (1–7, each once, at least one) and returns them ascending.
func NormalizeDays(days []int16) ([]int16, bool) {
	out := sorted(days)
	if len(out) == 0 || len(slices.Compact(slices.Clone(out))) != len(out) || out[0] < 1 || out[len(out)-1] > 7 {
		return nil, false
	}
	return out, true
}

func sorted(days []int16) []int16 {
	out := slices.Clone(days)
	slices.Sort(out)
	return out
}

func setSchoolDays(ctx context.Context, days []int16) (*Calendar, error) {
	p, q, err := writer(ctx)
	if err != nil {
		return nil, err
	}
	days, ok := NormalizeDays(days)
	if !ok {
		return nil, errValue
	}
	before, err := q.LockSchoolCalendar(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoSettings // every school gets its row in the onboarding wizard
	}
	if err != nil {
		return nil, fmt.Errorf("calendar: lock: %w", err)
	}
	after, err := q.SetSchoolDays(ctx, days)
	if err != nil {
		return nil, dbError(err)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "calendar.school_days", Entity: "tenant_settings",
		EntityID: p.TenantID, Summary: "School days now " + dayNames(after),
		Changes: map[string]any{"before": sorted(before), "after": after}}); err != nil {
		return nil, err
	}
	return calendarOf(ctx, q, after)
}

// addHoliday saves a holiday and, for today, cancels today's trips that haven't started (docs/05 §1). The settings
// row is locked first, so the trip job (which holds it FOR SHARE) can't create today's trips around it.
func addHoliday(ctx context.Context, f HolidayFields) (*Holiday, int64, error) {
	p, q, err := writer(ctx)
	if err != nil {
		return nil, 0, err
	}
	name := strings.Join(strings.Fields(f.Name), " ")
	d, err := time.Parse(time.DateOnly, f.OnDate)
	if err != nil {
		return nil, 0, errDate
	}
	if name == "" {
		return nil, 0, errValue
	}
	if _, err := q.LockSchoolCalendar(ctx); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("calendar: lock: %w", err) // no settings row = no trips to race with
	}
	r, err := q.CreateHoliday(ctx, pgtype.Date{Time: d, Valid: true}, name, p.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, errDate
	}
	if err != nil {
		return nil, 0, dbError(err)
	}
	ids, err := q.CancelTripsForHoliday(ctx, r.OnDate)
	if err != nil {
		return nil, 0, fmt.Errorf("calendar: cancel trips: %w", err)
	}
	cancelled := int64(len(ids))
	if cancelled > 0 { // the riders' guardians hear of it, in this tx (docs/05 §6)
		if _, err := q.QueueTripCancelled(ctx, ids); err != nil {
			return nil, 0, fmt.Errorf("calendar: notify: %w", err)
		}
	}
	h := Holiday{ID: r.ID, OnDate: dateOut(r.OnDate), Name: r.Name}
	changes := map[string]any{"after": h}
	summary := "Added holiday " + h.Name + " on " + h.OnDate
	if cancelled > 0 {
		changes["trips_cancelled"] = cancelled
		summary += fmt.Sprintf(" (%d trips cancelled)", cancelled)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "holiday.added", Entity: "holiday", EntityID: h.ID,
		Summary: summary, Changes: changes}); err != nil {
		return nil, 0, err
	}
	return &h, cancelled, nil
}

func removeHoliday(ctx context.Context, id int64) error {
	p, q, err := writer(ctx)
	if err != nil {
		return err
	}
	r, err := q.RemoveHoliday(ctx, p.UserID, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return fmt.Errorf("calendar: remove: %w", err)
	}
	h := Holiday{ID: r.ID, OnDate: dateOut(r.OnDate), Name: r.Name}
	return audit.Record(ctx, q, p, audit.Entry{Action: "holiday.removed", Entity: "holiday", EntityID: h.ID,
		Summary: "Removed holiday " + h.Name + " on " + h.OnDate, Changes: map[string]any{"before": h}})
}

var weekdayNames = [...]string{"", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

func dayNames(days []int16) string {
	names := make([]string, 0, len(days))
	for _, d := range days {
		if d >= 1 && d <= 7 {
			names = append(names, weekdayNames[d])
		}
	}
	return strings.Join(names, ", ")
}

func dateOut(d pgtype.Date) string { return d.Time.Format(time.DateOnly) }

// dbError maps constraint violations to 4xx (request validation catches most first; Postgres is the backstop).
func dbError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("calendar: %w", err)
	}
	switch pg.Code {
	case "23505":
		return errDuplicate
	case "23514":
		return errValue
	}
	return fmt.Errorf("calendar: sqlstate %s constraint %q", pg.Code, pg.ConstraintName)
}
