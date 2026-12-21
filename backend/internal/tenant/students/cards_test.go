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
		{"1234567890", "", false},                                                       // 10 digits: a reader's decimal output, or 5 bytes
		{"04A1B2C", "", false},                                                          // odd length
		{"04A1B2C3D4E5F6070809AA", "", false},                                           // 22
		{"e2 80 11 70 00 00 02 0a 1b 2c 3d 4e", "E28011700000020A1B2C3D4E", true},       // EPC-96 as a UHF desk reader types it
		{"E2801170000002 0A1B2C3D4E5F6A7B8C", "E28011700000020A1B2C3D4E5F6A7B8C", true}, // EPC-128
		{"E28011700000020A1B2C3D", "", false},                                           // 22
		{"E28011700000020A1B2C3D4E5F", "", false},                                       // 26
		{"E28011700000020A1B2C3D4E5F6A7B8C9DAE", "", false},                             // 36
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
