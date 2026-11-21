package users

import (
	"errors"
	"testing"
)

func id(n int64) *int64 { return &n }

func TestCheckCreate(t *testing.T) {
	owner := actor{ID: 1, Role: "owner"}
	admin := actor{ID: 2, Role: "admin"}
	campusAdmin := actor{ID: 3, Role: "admin", Campus: id(10)}
	for _, tc := range []struct {
		name string
		a    actor
		u    shape
		err  error
	}{
		{"owner makes owner", owner, shape{Role: "owner"}, nil},
		{"owner on a campus", owner, shape{Role: "owner", Campus: id(10)}, errOwnerCampus},
		{"admin can't make owner", admin, shape{Role: "owner"}, errForbidden},
		{"admin makes admin", admin, shape{Role: "admin"}, nil},
		{"admin makes driver", admin, shape{Role: "driver", Campus: id(11)}, nil},
		{"campus admin on own campus", campusAdmin, shape{Role: "transport_manager", Campus: id(10)}, nil},
		{"campus admin, other campus", campusAdmin, shape{Role: "driver", Campus: id(11)}, errCampusNotFound},
		{"campus admin, all campuses", campusAdmin, shape{Role: "admin"}, errCampusNotFound},
		{"transport manager role ranks below", actor{Role: "transport_manager"}, shape{Role: "admin"}, errForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkCreate(tc.a, tc.u); !errors.Is(err, tc.err) {
				t.Fatalf("got %v, want %v", err, tc.err)
			}
		})
	}
}

func TestCheckUpdate(t *testing.T) {
	owner := actor{ID: 1, Role: "owner"}
	admin := actor{ID: 2, Role: "admin"}
	campusAdmin := actor{ID: 3, Role: "admin", Campus: id(10)}
	active := func(role string, campus *int64) shape { return shape{Role: role, Campus: campus, Active: true} }
	for _, tc := range []struct {
		name          string
		a             actor
		target        int64
		before, after shape
		err           error
	}{
		{"admin edits admin", admin, 9, active("admin", nil), active("transport_manager", nil), nil},
		{"admin can't edit owner", admin, 9, active("owner", nil), active("owner", nil), errForbidden},
		{"admin can't promote to owner", admin, 9, active("admin", nil), active("owner", nil), errForbidden},
		{"owner demotes owner", owner, 9, active("owner", nil), active("admin", nil), nil},
		{"own name is fine", admin, 2, active("admin", nil), active("admin", nil), nil},
		{"own role", owner, 1, active("owner", nil), active("admin", nil), errSelf},
		{"own campus", admin, 2, active("admin", nil), active("admin", id(10)), errSelf},
		{"own active", admin, 2, active("admin", nil), shape{Role: "admin"}, errSelf},
		{"portal to crew", owner, 9, active("admin", nil), active("driver", nil), errFamily},
		{"crew to portal", owner, 9, active("driver", nil), active("transport_manager", nil), errFamily},
		{"driver to attendant", admin, 9, active("driver", id(10)), active("attendant", id(10)), nil},
		{"campus admin moves off campus", campusAdmin, 9, active("driver", id(10)), active("driver", id(11)),
			errCampusNotFound},
		{"campus admin makes all-campus", campusAdmin, 9, active("driver", id(10)), active("driver", nil),
			errCampusNotFound},
		{"owner given a campus", owner, 9, active("admin", nil), active("owner", id(10)), errOwnerCampus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkUpdate(tc.a, tc.target, tc.before, tc.after); !errors.Is(err, tc.err) {
				t.Fatalf("got %v, want %v", err, tc.err)
			}
		})
	}
}

func TestLosesOwner(t *testing.T) {
	o := shape{Role: "owner", Active: true}
	for _, tc := range []struct {
		before, after shape
		want          bool
	}{
		{o, o, false},
		{o, shape{Role: "admin", Active: true}, true},
		{o, shape{Role: "owner"}, true},
		{shape{Role: "owner"}, shape{Role: "admin"}, false},
		{shape{Role: "admin", Active: true}, shape{Role: "admin"}, false},
	} {
		if got := losesOwner(tc.before, tc.after); got != tc.want {
			t.Errorf("losesOwner(%+v, %+v) = %v", tc.before, tc.after, got)
		}
	}
}

func TestClean(t *testing.T) {
	blank, bad, ok := " ", "nope", " a@b.in "
	if f, err := clean(UserFields{Name: " Asha ", Email: &blank}); err != nil || f.Name != "Asha" || f.Email != nil {
		t.Fatalf("blank email: %+v %v", f, err)
	}
	for _, e := range []string{bad, "a@", "@", "x @y", "Asha <a@b.in>"} {
		if _, err := clean(UserFields{Name: "Asha", Email: &e}); !errors.Is(err, errValue) {
			t.Fatalf("bad email %q: %v", e, err)
		}
	}
	if f, _ := clean(UserFields{Name: "Asha", Email: &ok}); *f.Email != "a@b.in" {
		t.Fatalf("email not trimmed: %q", *f.Email)
	}
}
