package auth

import "testing"

func TestAllowedBeforePINChange(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{PathMe, true}, {PathCrewPIN, true}, {PathPushToken, true}, {PathLogout, true},
		{"/api/crew/today", false}, {"/api/school/campuses", false}, {PathMePassword, false}, {PathMe + "/", false},
	} {
		if got := allowedBeforePINChange(tc.path); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.path, got, tc.want)
		}
	}
}
