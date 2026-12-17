package absences

import "testing"

func TestCursor(t *testing.T) {
	for _, c := range []struct {
		in string
		ok bool
	}{
		{"2026-12-18.42", true}, {"2026-12-18", false}, {"2026-13-01.4", false}, {"2026-12-18.0", false},
		{"2026-12-18.-3", false}, {"x.4", false}, {"", false}, {"2026-12-18.4.5", false},
	} {
		_, _, ok := cursor(c.in)
		if ok != c.ok {
			t.Errorf("cursor(%q) ok = %v, want %v", c.in, ok, c.ok)
		}
	}
	d, id, _ := cursor("2026-12-18.42")
	if d.Format("2006-01-02") != "2026-12-18" || id != 42 {
		t.Errorf("parsed %v %d", d, id)
	}
}
