package units

import (
	"os"
	"slices"
	"testing"
)

func TestHealth(t *testing.T) {
	ex := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile("../../../platform/protocol/testdata/examples/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, tc := range []struct {
		name     string
		raw      []byte
		online   bool
		ant      string
		resets   int
		problems []string
	}{
		{name: "rev r birth", raw: ex("status.v1.rev-r-birth.json"), online: true, ant: "1111", problems: []string{}},
		{name: "rev b birth", raw: ex("status.v1.bus-birth.json"), online: true, resets: -1, problems: []string{}},
		{name: "last will", raw: ex("status.v1.lwt.json"), resets: -1, problems: []string{}},
		{name: "never sent", resets: -1, problems: []string{}},
		{name: "rev r went offline, keeps its health", online: false, ant: "1001", resets: 3,
			raw:      []byte(`{"v":1,"online":false,"rdr":{"ok":true,"ant":"1001"},"mdm":{"ok":false,"rst":3}}`),
			problems: []string{"antenna C1", "antenna C2", "modem"}},
		{name: "reader and camera down", online: true, resets: -1,
			raw:      []byte(`{"v":1,"online":true,"rdr":{"ok":false},"cam":{"ok":false}}`),
			problems: []string{"reader", "camera"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := health(tc.raw)
			if h.Online != tc.online || !slices.Equal(h.Problems, tc.problems) {
				t.Fatalf("health = %+v, want online %v problems %v", h, tc.online, tc.problems)
			}
			if got := deref(h.Antennas); got != tc.ant {
				t.Fatalf("antennas = %q, want %q", got, tc.ant)
			}
			if r := h.ModemResets; (tc.resets < 0) != (r == nil) || (r != nil && *r != tc.resets) {
				t.Fatalf("modem resets = %v, want %d", r, tc.resets)
			}
		})
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
