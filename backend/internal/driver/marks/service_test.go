package marks

import (
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
)

func TestParseQR(t *testing.T) {
	for _, c := range []struct {
		qr, want string
		ok       bool
	}{
		{"dps-bopal:A1234", "A1234", true},
		{" DPS-BOPAL : A/12 ", "A/12", true}, // codes are lower case; the card may print upper
		{"dps-bopal:A:1", "A:1", true},       // only the first colon splits
		{"other-school:A1234", "", false},
		{"dps-bopal:", "", false},
		{"dps-bopal", "", false},
		{"", "", false},
	} {
		got, ok := parseQR(c.qr, "dps-bopal")
		if got != c.want || ok != c.ok {
			t.Errorf("parseQR(%q) = %q, %v; want %q, %v", c.qr, got, ok, c.want, c.ok)
		}
	}
}

func TestDecide(t *testing.T) {
	for _, c := range []struct {
		name string
		last *tenantq.CrewLastBoardingRow
		want string
	}{
		{"first mark boards", nil, "board"},
		{"right after a board", &tenantq.CrewLastBoardingRow{Kind: "board", Recent: true}, "duplicate"},
		{"right after an alight", &tenantq.CrewLastBoardingRow{Kind: "alight", Recent: true}, "duplicate"},
		{"on the bus", &tenantq.CrewLastBoardingRow{Kind: "board"}, "alight"},
		{"got off earlier", &tenantq.CrewLastBoardingRow{Kind: "alight"}, "board"},
	} {
		if got := decide(c.last); got != c.want {
			t.Errorf("%s: decide = %q, want %q", c.name, got, c.want)
		}
	}
}
