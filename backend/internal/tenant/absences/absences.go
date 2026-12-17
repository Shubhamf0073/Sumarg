// Package absences is the portal's list of absences parents marked (docs/04 "School portal", docs/05 §8; M6.1).
// Staff read them; parents mark and cancel them in the app (internal/parent/actions).
package absences

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// Path is the list's route.
const Path = "/api/school/absences"

// maxDays is the longest range one list covers.
const maxDays = 31

// Register adds the absences list.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "absences-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Standing absences of my scope on from … to (IST; default today … today + 7, at most 31 days), " +
			"by date",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity},
	}, list)
}

// AbsenceRoute is a named row.
type AbsenceRoute struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

// AbsentStudent is the absent child.
type AbsentStudent struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ClassName string `json:"class_name"`
	Section   string `json:"section"`
}

// Absence is one absence as listed.
type Absence struct {
	ID        int64         `json:"id"`
	OnDate    string        `json:"on_date" format:"date"`
	Direction string        `json:"direction" enum:"to_school,from_school,both"`
	Reason    string        `json:"reason"`
	Student   AbsentStudent `json:"student"`
	ToRoute   *AbsenceRoute `json:"to_route" doc:"label = the route code"`
	FromRoute *AbsenceRoute `json:"from_route" doc:"label = the route code"`
	MarkedBy  *string       `json:"marked_by" doc:"the guardian's name"`
	CreatedAt time.Time     `json:"created_at"`
}

type listIn struct {
	From  string `query:"from" format:"date" doc:"IST date; default today"`
	To    string `query:"to" format:"date" doc:"IST date; default from + 7 days"`
	After string `query:"after" maxLength:"40" doc:"cursor from the previous page's next"`
	Limit int32  `query:"limit" minimum:"1" maximum:"200" default:"100"`
}

type listOut struct {
	Body struct {
		Items []Absence `json:"items"`
		Next  *string   `json:"next" doc:"null on the last page"`
	}
}

var (
	errDate = httpx.NewError(http.StatusUnprocessableEntity, "date_invalid",
		"Pick a range of at most 31 days, from before to.")
	errCursor = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "That page cursor isn't valid.")
	errNoTx   = errors.New("absences: no request transaction")
)

func day(s string) (time.Time, bool) {
	d, err := time.Parse(time.DateOnly, s)
	return d, err == nil
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

// cursor is "<date>.<id>" of the last row of a page.
func cursor(s string) (time.Time, int64, bool) {
	d, id, ok := strings.Cut(s, ".")
	if !ok {
		return time.Time{}, 0, false
	}
	t, ok := day(d)
	n, err := strconv.ParseInt(id, 10, 64)
	return t, n, ok && err == nil && n > 0
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	p, err := auth.Require(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	q := tenantq.New(tx)
	var from, to time.Time
	if in.From == "" {
		today, err := q.TodayIST(ctx)
		if err != nil {
			return nil, fmt.Errorf("absences: today: %w", err)
		}
		from = today.Time
	} else if from, ok = day(in.From); !ok {
		return nil, errDate
	}
	if in.To == "" {
		to = from.AddDate(0, 0, 7)
	} else if to, ok = day(in.To); !ok {
		return nil, errDate
	}
	if to.Before(from) || to.Sub(from) > maxDays*24*time.Hour {
		return nil, errDate
	}
	afterDate, afterID := from.AddDate(0, 0, -1), int64(0)
	if in.After != "" {
		if afterDate, afterID, ok = cursor(in.After); !ok {
			return nil, errCursor
		}
	}
	rows, err := q.ListAbsences(ctx, tenantq.ListAbsencesParams{FromDate: pgDate(from), ToDate: pgDate(to),
		AfterDate: pgDate(afterDate), AfterID: afterID, Scope: p.Scope(), Lim: in.Limit + 1})
	if err != nil {
		return nil, fmt.Errorf("absences: list: %w", err)
	}
	out := &listOut{}
	if len(rows) > int(in.Limit) {
		rows = rows[:in.Limit]
		last := rows[in.Limit-1]
		n := last.OnDate.Time.Format(time.DateOnly) + "." + strconv.FormatInt(last.ID, 10)
		out.Body.Next = &n
	}
	out.Body.Items = make([]Absence, 0, len(rows))
	for _, r := range rows {
		a := Absence{ID: r.ID, OnDate: r.OnDate.Time.Format(time.DateOnly), Direction: r.Direction, Reason: r.Reason,
			Student:  AbsentStudent{ID: r.StudentID, Name: r.StudentName, ClassName: r.ClassName, Section: r.Section},
			MarkedBy: r.MarkedBy, CreatedAt: r.CreatedAt}
		if r.ToRouteID != nil {
			a.ToRoute = &AbsenceRoute{ID: *r.ToRouteID, Label: *r.ToRouteCode}
		}
		if r.FromRouteID != nil {
			a.FromRoute = &AbsenceRoute{ID: *r.FromRouteID, Label: *r.FromRouteCode}
		}
		out.Body.Items = append(out.Body.Items, a)
	}
	return out, nil
}
