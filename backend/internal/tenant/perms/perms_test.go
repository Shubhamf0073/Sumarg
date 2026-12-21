package perms

import (
	"slices"
	"testing"
)

func TestOfMatchesDocs05(t *testing.T) {
	web, drv, par, stf := clientWeb, clientDriver, clientParent, clientStaff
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
		// the staff app gets the alerts inbox only, nothing of the portal's (M8R.27)
		{"owner", stf, []string{StaffAlerts}},
		{"admin", stf, []string{StaffAlerts}},
		{"transport_manager", stf, []string{StaffAlerts}},
		{"driver", stf, []string{}},
		{"parent", stf, []string{}},
		{"owner", web, []string{Live, Reports, Settings, Transport}},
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
		for _, p := range []string{Settings, Transport, Live, CrewTrips, Children, Reports, StaffAlerts} {
			if Has(tc.role, tc.client, p) != slices.Contains(tc.want, p) {
				t.Errorf("Has(%s, %s, %s) disagrees with Of", tc.role, tc.client, p)
			}
		}
	}
}
