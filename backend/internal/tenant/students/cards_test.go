package students

import "testing"

func TestNormalizeUID(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"04A1B2C3", "04A1B2C3", true},
		{" 04:a1:b2:c3 ", "04A1B2C3", true},
		{"04-a1-b2-c3-d4-e5-f6", "04A1B2C3D4E5F6", true},
		{"04 A1 B2 C3 D4 E5 F6 07 08 09", "04A1B2C3D4E5F6070809", true},
		{"0a1b2c3d\t", "0A1B2C3D", true},
		{"1234567890", "", false}, // 10 digits: a reader's decimal output, or 5 bytes
		{"04A1B2C", "", false},    // odd length
		{"04A1B2C3D4E5F6070809AA", "", false},
		{"GHIJKLMN", "", false},
		{"04A1_B2C3", "", false},
		{"", "", false},
	} {
		got, ok := NormalizeUID(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("NormalizeUID(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
