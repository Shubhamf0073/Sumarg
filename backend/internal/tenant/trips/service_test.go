package trips

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestClockString(t *testing.T) {
	for _, c := range []struct {
		us   int64
		want string
	}{{0, "00:00"}, {(7*60 + 10) * 6e7, "07:10"}, {(23*60 + 59) * 6e7, "23:59"}} {
		if got := clockString(pgtype.Time{Microseconds: c.us, Valid: true}); got != c.want {
			t.Errorf("clockString(%d) = %q, want %q", c.us, got, c.want)
		}
	}
}

func TestDateIn(t *testing.T) {
	for in, ok := range map[string]bool{"2026-11-28": true, "": false, "28-11-2026": false, "2026-02-30": false} {
		if _, got := dateIn(in); got != ok {
			t.Errorf("dateIn(%q) ok = %v, want %v", in, got, ok)
		}
	}
}

func TestCrewRef(t *testing.T) {
	if crewRef(nil, nil) != nil {
		t.Error("no crew id should be nil")
	}
	id, name := int64(4), "Ravi"
	if c := crewRef(&id, &name); c == nil || c.ID != 4 || c.Name != "Ravi" {
		t.Errorf("crewRef = %+v", c)
	}
}
