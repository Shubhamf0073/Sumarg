package trips

import (
	"slices"
	"testing"
)

func TestFailedItems(t *testing.T) {
	ok := InspectionItems{Tyres: "ok", Brakes: "ok", Lights: "ok", EmKit: "ok", Fire: "ok", FirstAid: "ok", Other: "ok"}
	for _, c := range []struct {
		name string
		edit func(*InspectionItems)
		want []string
	}{
		{"all ok", func(*InspectionItems) {}, nil},
		{"two fail, form order", func(i *InspectionItems) { i.Other, i.Brakes = "fail", "fail" }, []string{"brakes", "other"}},
		{"anything but ok fails", func(i *InspectionItems) { i.FirstAid = "" }, []string{"firstaid"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			items := ok
			c.edit(&items)
			got := failedItems(Inspection{Items: items})
			if !slices.Equal(got, c.want) {
				t.Fatalf("failed = %v, want %v", got, c.want)
			}
			if s := inspectionSummary(got); (len(c.want) == 0) != (s == "Inspection passed") {
				t.Fatalf("summary %q", s)
			}
		})
	}
}
