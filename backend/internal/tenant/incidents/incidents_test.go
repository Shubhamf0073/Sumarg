package incidents

import "testing"

func TestAllowed(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"open", "in_progress", true}, {"open", "resolved", true}, {"in_progress", "resolved", true},
		{"in_progress", "in_progress", false}, {"resolved", "in_progress", false}, {"resolved", "resolved", false},
		{"open", "open", false},
	} {
		if got := allowed(c.from, c.to); got != c.ok {
			t.Errorf("%s → %s = %v, want %v", c.from, c.to, got, c.ok)
		}
	}
}
