package perms

import (
	"slices"
	"testing"
)

func TestOfMatchesDocs05(t *testing.T) {
	web, drv, par := clientWeb, clientDriver, clientParent
	for _, tc := range []struct {
		role, client string
		want         []string
	}{
		{"owner", web, []string{Live, Reports, Settings, Transport}},
		{"admin", web, []string{Live, Reports, Settings, Transport}},
		{"transport_manager", web, []string{Live, Reports, Transport}},
		{"driver", drv, []string{CrewTrips}},
		{"attendant", drv, []string{CrewTrips}},
		{"parent", par, []string{Children}},
		// a permission is used from its own client only
		{"owner", drv, []string{}},
		{"owner", par, []string{}},
		{"driver", web, []string{}},
		{"parent", web, []string{}},
		{"unknown", web, []string{}},
		{"", web, []string{}},
	} {
		got := Of(tc.role, tc.client)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s/%s: %v, want %v", tc.role, tc.client, got, tc.want)
		}
		for _, p := range []string{Settings, Transport, Live, CrewTrips, Children, Reports} {
			if Has(tc.role, tc.client, p) != slices.Contains(tc.want, p) {
				t.Errorf("Has(%s, %s, %s) disagrees with Of", tc.role, tc.client, p)
			}
		}
	}
}
