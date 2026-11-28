// Package calendar is the school portal's Settings → Calendar: the weekdays with trips and the holidays the daily
// trip job skips (docs/04 "School portal", docs/05 §1).
package calendar

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// Register adds the calendar operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "calendar-get", Method: http.MethodGet, Path: "/api/school/calendar", Tags: []string{"school"},
		Summary: "The school's weekdays with trips and its holidays from today on",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "calendar-school-days", Method: http.MethodPut, Path: "/api/school/calendar/school-days",
		Tags:    []string{"school"},
		Summary: "Set the weekdays with trips (all-campus owner/admin); applies from the next trip run",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity, http.StatusLocked},
	}, setDays)
	huma.Register(api, huma.Operation{
		OperationID: "holidays-create", Method: http.MethodPost, Path: "/api/school/holidays", Tags: []string{"school"},
		Summary:       "Add a school-wide holiday (all-campus owner/admin); today cancels today's trips not yet started",
		DefaultStatus: http.StatusCreated,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, create)
	huma.Register(api, huma.Operation{
		OperationID: "holidays-remove", Method: http.MethodDelete, Path: "/api/school/holidays/{id}",
		Tags:          []string{"school"},
		Summary:       "Remove a holiday (all-campus owner/admin); trips it cancelled stay cancelled",
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusLocked},
	}, remove)
}

// ── shapes ──

// Holiday is one school-wide day without trips.
type Holiday struct {
	ID     int64  `json:"id"`
	OnDate string `json:"on_date" format:"date" doc:"IST date"`
	Name   string `json:"name"`
}

// Calendar is the settings page.
type Calendar struct {
	SchoolDays []int16   `json:"school_days" doc:"ISO weekdays with trips, 1 = Monday … 7 = Sunday, ascending"`
	Holidays   []Holiday `json:"holidays" doc:"from today (IST) on, by date"`
}

type calendarOut struct{ Body Calendar }

type daysIn struct {
	Body struct {
		SchoolDays []int16 `json:"school_days" minItems:"1" maxItems:"7" uniqueItems:"true" doc:"ISO weekdays, 1 = Monday"`
	}
}

// HolidayFields are what a school enters.
type HolidayFields struct {
	OnDate string `json:"on_date" format:"date" doc:"today up to 400 days ahead (IST)"`
	Name   string `json:"name" minLength:"1" maxLength:"80" pattern:"\\S" doc:"Diwali, Annual day …"`
}

type createIn struct{ Body HolidayFields }

type createOut struct {
	Body struct {
		Holiday        Holiday `json:"holiday"`
		TripsCancelled int64   `json:"trips_cancelled" doc:"today's trips not yet started, cancelled by a holiday for today"`
	}
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

func get(ctx context.Context, _ *struct{}) (*calendarOut, error) {
	c, err := getCalendar(ctx)
	if err != nil {
		return nil, err
	}
	return &calendarOut{Body: *c}, nil
}

func setDays(ctx context.Context, in *daysIn) (*calendarOut, error) {
	c, err := setSchoolDays(ctx, in.Body.SchoolDays)
	if err != nil {
		return nil, err
	}
	return &calendarOut{Body: *c}, nil
}

func create(ctx context.Context, in *createIn) (*createOut, error) {
	h, n, err := addHoliday(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	out := &createOut{}
	out.Body.Holiday, out.Body.TripsCancelled = *h, n
	return out, nil
}

func remove(ctx context.Context, in *idIn) (*struct{}, error) {
	if err := removeHoliday(ctx, in.ID); err != nil {
		return nil, err
	}
	return &struct{}{}, nil
}
