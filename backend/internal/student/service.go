package student

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/features"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errTripNotFound         = httpx.NewError(http.StatusNotFound, "not_found", "No such trip.")
	errAbsenceNotFound      = httpx.NewError(http.StatusNotFound, "not_found", "No such absence.")
	errAnnouncementNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such announcement.")
	errParentMarked         = httpx.NewError(http.StatusConflict, "parent_marked_absence",
		"This absence was marked by your parent or guardian. Ask them to cancel it.")
	errCutoff = httpx.NewError(http.StatusConflict, "absence_cutoff",
		"It's too late to change that day: to-school until 6:00 AM, from-school until 12:00 noon.")
	errAbsenceExists = httpx.NewError(http.StatusConflict, "absence_exists",
		"You are already marked absent for that day.")
	errTooFar = httpx.NewError(http.StatusUnprocessableEntity, "date_invalid",
		"An absence can be marked for today or up to 30 days ahead.")
	errValue = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the values isn't accepted. Check the form and try again.")
	errNoTx = errors.New("student: no request transaction")
)

func startRead(ctx context.Context) (*auth.Principal, *tenantq.Queries, error) {
	p, err := auth.Require(ctx, perms.Self)
	if err != nil {
		return nil, nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, nil, errNoTx
	}
	return p, tenantq.New(tx), nil
}

func startWrite(ctx context.Context) (*auth.Principal, *tenantq.Queries, error) {
	p, err := auth.RequireWrite(ctx, perms.Self)
	if err != nil {
		return nil, nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, nil, errNoTx
	}
	return p, tenantq.New(tx), nil
}

// GetMe returns the student's MeBody with active feature switches.
func GetMe(ctx context.Context) (*auth.MeBody, error) {
	p, err := auth.Require(ctx, perms.Self)
	if err != nil {
		return nil, err
	}
	b, err := auth.MeBodyFor(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("student me: %w", err)
	}
	return &b, nil
}

// GetHome returns the student home screen and Digital Bus Pass metadata in 3 SQL queries.
func GetHome(ctx context.Context) (*StudentHome, error) {
	p, q, err := startRead(ctx)
	if err != nil {
		return nil, err
	}
	prof, err := q.StudentHomeProfile(ctx, p.StudentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, auth.ErrUnauthenticated
	}
	if err != nil {
		return nil, fmt.Errorf("student home: profile: %w", err)
	}
	legs, err := q.StudentHomeLegs(ctx, p.StudentID)
	if err != nil {
		return nil, fmt.Errorf("student home: legs: %w", err)
	}
	ann, err := q.StudentAnnouncements(ctx, p.StudentID)
	if err != nil {
		return nil, fmt.Errorf("student home: announcements: %w", err)
	}
	liveOn := features.From(ctx).LiveLocation && prof.LiveLocation
	trips := make([]StudentTodayTrip, 0, len(legs))
	for _, l := range legs {
		status := "none"
		if l.TripStatus != nil {
			status = *l.TripStatus
		}
		t := StudentTodayTrip{
			Direction:    l.Direction,
			Route:        StudentRouteRef{ID: l.RouteID, Code: l.RouteCode, Name: l.RouteName},
			TripID:       l.TripID,
			Status:       status,
			Stage:        legStage(status, l.Absent, l.BoardedAt, l.AlightedAt),
			PlannedStart: clockString(l.PlannedStart),
			StartedAt:    l.StartedAt,
			EndedAt:      l.EndedAt,
			BoardedAt:    l.BoardedAt,
			AlightedAt:   l.AlightedAt,
			Absent:       l.Absent,
			BusLabel:     trimOpt(l.BusLabel),
			BusRegNo:     trimOpt(l.BusRegNo),
			DriverName:   trimOpt(l.DriverName),
		}
		if l.StopID != nil {
			sr := &StudentStopRef{ID: *l.StopID, PlannedOffsetS: deref(l.StopOffsetS)}
			if liveOn {
				sr.Name = deref(l.StopName)
			}
			t.Stop = sr
		}
		trips = append(trips, t)
	}
	notices := make([]StudentAnnouncement, 0, len(ann))
	for _, a := range ann {
		notices = append(notices, StudentAnnouncement{ID: a.ID, Title: a.Title, Body: a.Body, CreatedAt: a.CreatedAt})
	}
	var cardLast4 *string
	if prof.CardLast4 != "" {
		c := prof.CardLast4
		cardLast4 = &c
	}
	return &StudentHome{
		Today:               prof.Today.Time.Format(time.DateOnly),
		Language:            prof.Language,
		SelfAbsenceEnabled:  prof.SelfAbsenceEnabled,
		UnreadNotifications: prof.UnreadNotifications,
		Student: StudentProfile{
			ID: prof.ID, Name: prof.Name, FirstName: prof.FirstName,
			AdmissionNo: prof.AdmissionNo, ClassName: prof.ClassName, Section: prof.Section,
			CampusID: prof.CampusID, CampusName: prof.CampusName, CardLast4: cardLast4,
			Transport: prof.Transport, ServerTime: prof.ServerTime,
		},
		Trips:         trips,
		Announcements: notices,
	}, nil
}

// GetTrip returns the timeline of a trip on one of this student's own routes (last 14 days), with own boardings only.
func GetTrip(ctx context.Context, id int64) (*StudentTrip, error) {
	p, q, err := startRead(ctx)
	if err != nil {
		return nil, err
	}
	r, err := q.StudentTrip(ctx, id, p.StudentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errTripNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("student trip: %w", err)
	}
	sw, err := auth.SchoolFeatures(ctx)
	if err != nil {
		return nil, err
	}
	stops, err := q.StudentTripStops(ctx, r.ID)
	if err != nil {
		return nil, fmt.Errorf("student trip: stops: %w", err)
	}
	bs, err := q.StudentTripBoardings(ctx, r.ID, p.StudentID)
	if err != nil {
		return nil, fmt.Errorf("student trip: boardings: %w", err)
	}
	start := routeStart(r.ServiceDate, r.PlannedStart)
	out := &StudentTrip{
		ID: r.ID, ServiceDate: r.ServiceDate.Time.Format(time.DateOnly), Status: r.Status,
		StartedAt: r.StartedAt, EndedAt: r.EndedAt,
		Route:     StudentTripRoute{StudentRouteRef: StudentRouteRef{ID: r.RouteID, Code: r.RouteCode, Name: r.RouteName}, Direction: r.Direction},
		Bus:       StudentTripBus{Label: r.BusLabel, RegNo: r.RegNo},
		Stops:     make([]StudentTripStop, 0, len(stops)),
		Boardings: make([]StudentTripBoarding, 0, len(bs)),
	}
	if sw.LiveLocation {
		out.Polyline = r.Polyline
	}
	for _, s := range stops {
		ts := StudentTripStop{
			ID: s.ID, Seq: s.Seq,
			PlannedAt: start.Add(time.Duration(s.PlannedOffsetS) * time.Second),
			ArrivedAt: s.ArrivedAt, DepartedAt: s.DepartedAt, Skipped: s.Skipped,
		}
		if sw.LiveLocation {
			ts.Name = s.Name
			lat, lon := s.Lat, s.Lon
			ts.Lat, ts.Lon = &lat, &lon
		}
		out.Stops = append(out.Stops, ts)
	}
	for _, b := range bs {
		out.Boardings = append(out.Boardings, StudentTripBoarding{
			BoardingID: b.ID, Kind: b.Kind, At: b.At, StopID: b.StopID, Method: b.Method,
		})
	}
	return out, nil
}

// ListAbsences returns the student's own standing absences from today (IST) onwards.
func ListAbsences(ctx context.Context) ([]StudentAbsence, error) {
	p, q, err := startRead(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.StudentAbsences(ctx, p.StudentID)
	if err != nil {
		return nil, fmt.Errorf("student absences: %w", err)
	}
	out := make([]StudentAbsence, 0, len(rows))
	for _, r := range rows {
		out = append(out, StudentAbsence{
			ID: r.ID, OnDate: r.OnDate.Time.Format(time.DateOnly), Direction: r.Direction,
			Reason: r.Reason, ByStudent: r.ByStudent, CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

// CreateAbsence marks the student absent (when tenant_settings.student_self_absence is true), atomically notifies
// active linked guardians with app_enabled = true, and records audit_log.
func CreateAbsence(ctx context.Context, in StudentAbsenceFields) (*StudentAbsence, error) {
	day, err := time.Parse(time.DateOnly, in.Date)
	if err != nil {
		return nil, errValue.Wrap(err)
	}
	p, q, err := startWrite(ctx)
	if err != nil {
		return nil, err
	}
	st, err := q.StudentForAbsence(ctx, p.StudentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errAbsenceNotFound // self-absence disabled (or inactive): strict 404
	}
	if err != nil {
		return nil, fmt.Errorf("student absence: check: %w", err)
	}
	switch {
	case !absenceOpen(day, st.NowIst.Time, in.Direction):
		return nil, errCutoff
	case absenceTooFar(day, st.NowIst.Time):
		return nil, errTooFar
	}
	reason := strings.TrimSpace(in.Reason)
	r, err := q.CreateStudentAbsence(ctx, st.ID, pgtype.Date{Time: day, Valid: true}, in.Direction, reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errAbsenceExists
	}
	if err != nil {
		return nil, fmt.Errorf("student absence: insert: %w", err)
	}
	if _, err := q.QueueStudentAbsenceAck(ctx, r.ID); err != nil {
		return nil, fmt.Errorf("student absence: notify guardians: %w", err)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{
		Action: "absence.created", Entity: "absence", EntityID: r.ID,
		Summary: fmt.Sprintf("Student %d marked self absent on %s (%s)", st.ID, in.Date, in.Direction),
		Changes: map[string]any{"after": map[string]any{
			"student_id": st.ID, "on_date": in.Date, "direction": in.Direction, "reason": reason, "by_student": true,
		}},
	}); err != nil {
		return nil, err
	}
	return &StudentAbsence{
		ID: r.ID, OnDate: r.OnDate.Time.Format(time.DateOnly), Direction: r.Direction,
		Reason: r.Reason, ByStudent: r.ByStudent, CreatedAt: r.CreatedAt,
	}, nil
}

// CancelAbsence cancels a student-marked absence before cutoff; refuses parent-marked absences with 409.
func CancelAbsence(ctx context.Context, id int64) error {
	p, q, err := startWrite(ctx)
	if err != nil {
		return err
	}
	fs, err := q.SchoolFeatureSettings(ctx)
	if err != nil {
		return fmt.Errorf("student absence cancel: settings: %w", err)
	}
	if !fs.StudentSelfAbsence {
		return errAbsenceNotFound
	}
	a, err := q.StudentAbsenceForCancel(ctx, id, p.StudentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errAbsenceNotFound
	}
	if err != nil {
		return fmt.Errorf("student absence cancel: %w", err)
	}
	if !a.ByStudent {
		return errParentMarked
	}
	if !absenceOpen(a.OnDate.Time, a.NowIst.Time, a.Direction) {
		return errCutoff
	}
	n, err := q.CancelStudentAbsence(ctx, a.ID, p.StudentID)
	if err != nil {
		return fmt.Errorf("student absence cancel: update: %w", err)
	}
	if n == 0 {
		return errAbsenceNotFound
	}
	if _, err := q.QueueStudentAbsenceCancelAck(ctx, a.ID); err != nil {
		return fmt.Errorf("student absence cancel: notify guardians: %w", err)
	}
	day := a.OnDate.Time.Format(time.DateOnly)
	return audit.Record(ctx, q, p, audit.Entry{
		Action: "absence.cancelled", Entity: "absence", EntityID: a.ID,
		Summary: fmt.Sprintf("Student %d cancelled own absence on %s (%s)", a.StudentID, day, a.Direction),
		Changes: map[string]any{"before": map[string]any{
			"student_id": a.StudentID, "on_date": day, "direction": a.Direction, "by_student": true,
		}},
	})
}

// MarkAnnouncementRead records that this student read an in-scope announcement.
func MarkAnnouncementRead(ctx context.Context, id int64) error {
	p, q, err := startWrite(ctx)
	if err != nil {
		return err
	}
	found, err := q.MarkStudentAnnouncementRead(ctx, id, p.StudentID)
	if err != nil {
		return fmt.Errorf("student announcement read: %w", err)
	}
	if !found {
		return errAnnouncementNotFound
	}
	return nil
}

// ListNotifications returns the student's own push notifications of the last 30 days, keyset-paged by id.
func ListNotifications(ctx context.Context, after int64, limit int32) ([]StudentNotification, *int64, error) {
	p, q, err := startRead(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.StudentNotifications(ctx, p.StudentID, after, limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("student notifications: %w", err)
	}
	var next *int64
	if len(rows) > int(limit) {
		rows = rows[:limit]
		n := rows[limit-1].ID
		next = &n
	}
	out := make([]StudentNotification, 0, len(rows))
	for _, r := range rows {
		n := StudentNotification{ID: r.ID, Event: r.Event, Title: r.Title, Body: r.Body, At: r.CreatedAt,
			Data: map[string]any{}}
		if len(r.Data) > 0 {
			if err := json.Unmarshal(r.Data, &n.Data); err != nil {
				return nil, nil, fmt.Errorf("student notifications: data of %d: %w", r.ID, err)
			}
		}
		out = append(out, n)
	}
	return out, next, nil
}

func routeStart(d pgtype.Date, t pgtype.Time) time.Time {
	y, m, day := d.Time.Date()
	return time.Date(y, m, day, 0, 0, 0, 0, clock.IST).Add(time.Duration(t.Microseconds) * time.Microsecond).UTC()
}

func clockString(t pgtype.Time) string {
	if !t.Valid {
		return ""
	}
	m := t.Microseconds / 6e7
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func trimOpt(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	if v == "" {
		return nil
	}
	return &v
}

func legStage(status string, absent bool, boardedAt, alightedAt *time.Time) string {
	if status == "cancelled" {
		return "cancelled"
	}
	if alightedAt != nil && (boardedAt == nil || !boardedAt.After(*alightedAt)) {
		return "completed"
	}
	if boardedAt != nil {
		if status == "completed" {
			return "completed"
		}
		return "boarded"
	}
	if absent {
		return "absent"
	}
	switch status {
	case "completed":
		return "completed"
	case "started":
		return "in_transit"
	case "scheduled":
		return "scheduled"
	default:
		return "none"
	}
}
