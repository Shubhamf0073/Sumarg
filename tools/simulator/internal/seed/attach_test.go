package seed

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/scenario"
)

// planTaps: every rider taps on and off once, the expected boardings follow the driving order, and the result is a
// valid scenario in both directions.
func TestPlanTaps(t *testing.T) {
	for _, tc := range []struct {
		dir  string
		path []string
		want []scenario.Boarding
	}{
		{"to_school", []string{"A", "B", "Gate"}, []scenario.Boarding{
			{Student: "Asha", Kind: "board", Stop: "A"}, {Student: "Bina", Kind: "board", Stop: "B"},
			{Student: "Asha", Kind: "alight", Stop: "Gate"}, {Student: "Bina", Kind: "alight", Stop: "Gate"}}},
		{"from_school", []string{"Gate", "B", "A"}, []scenario.Boarding{
			{Student: "Bina", Kind: "board", Stop: "Gate"}, {Student: "Asha", Kind: "board", Stop: "Gate"},
			{Student: "Bina", Kind: "alight", Stop: "B"}, {Student: "Asha", Kind: "alight", Stop: "A"}}},
	} {
		sc := scenario.Scenario{Name: AttachName, Expect: scenario.Expect{TapResults: map[string]int{}},
			Route: scenario.Route{Code: "R-01", Direction: tc.dir, SpeedKmh: 25, DwellS: 60}}
		for i, name := range tc.path {
			sc.Route.Path = append(sc.Route.Path, scenario.Waypoint{At: [2]float64{23 + float64(i)/100, 72.5}, Stop: name})
		}
		// Riders in their stop's driving order, as LoadAttach reads them.
		asha := scenario.Student{Name: "Asha", Card: "DE000100", Stop: "A", Guardians: 1}
		bina := scenario.Student{Name: "Bina", Card: "DE000101", Stop: "B", Guardians: 2}
		sc.Students = []scenario.Student{asha, bina}
		if tc.dir == "from_school" {
			sc.Students = []scenario.Student{bina, asha}
		}
		planTaps(&sc)
		if !slices.Equal(sc.Expect.Boardings, tc.want) {
			t.Errorf("%s: boardings %v, want %v", tc.dir, sc.Expect.Boardings, tc.want)
		}
		if sc.Expect.TapResults["board"] != 2 || sc.Expect.TapResults["alight"] != 2 {
			t.Errorf("%s: tap results %v", tc.dir, sc.Expect.TapResults)
		}
		for _, a := range sc.Actions {
			if a.WantsPhoto() {
				t.Errorf("%s: a tap asks for a photo (Rev R has no camera)", tc.dir)
			}
		}
		b, err := json.Marshal(sc)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := scenario.Parse(b); err != nil {
			t.Errorf("%s: %v", tc.dir, err)
		}
	}
}
