package calendar

import (
	"slices"
	"testing"
)

func TestNormalizeDays(t *testing.T) {
	cases := []struct {
		in   []int16
		want []int16
		ok   bool
	}{
		{[]int16{5, 1, 3, 2, 4}, []int16{1, 2, 3, 4, 5}, true},
		{[]int16{6}, []int16{6}, true},
		{[]int16{1, 2, 3, 4, 5, 6, 7}, []int16{1, 2, 3, 4, 5, 6, 7}, true},
		{nil, nil, false},
		{[]int16{0, 1}, nil, false},
		{[]int16{1, 8}, nil, false},
		{[]int16{2, 2}, nil, false},
	}
	for _, c := range cases {
		got, ok := NormalizeDays(c.in)
		if ok != c.ok || !slices.Equal(got, c.want) {
			t.Errorf("NormalizeDays(%v) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
	if s := dayNames([]int16{1, 2, 6}); s != "Mon, Tue, Sat" {
		t.Errorf("dayNames = %q", s)
	}
}
