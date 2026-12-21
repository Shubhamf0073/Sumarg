package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

func TestFirstName(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Aarav Shah", "Aarav"},
		{"  Diya  ", "Diya"},
		{"", "-"},
		{"   ", "-"},
		{"Venkatanarasimharajuvaripeta Rao", "Venkatanarasimh"},
		{"આરવ પટેલ", "આરવ"},
		{"ગગગગગગગગગગગગગગગગગગ", "ગગગગગગગગગગગગગગગ"}, // 18 runes → 15, never a broken character
	} {
		if got := firstName(tc.in); got != tc.want {
			t.Errorf("firstName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func busInput() UnitConfigInput {
	v := int64(4)
	return UnitConfigInput{UnitID: 1, UID: "SB-1A2B3C", TenantID: 7, TenantCode: "acme", VehicleID: &v,
		Status: "installed", SpeedKmh: 40, PhotoOnTap: true, RosterVer: 17,
		Routes: []ConfigRouteInput{{ID: 9, Code: "R-03", Dir: "to_school", Start: "06:50", Trip: 123,
			Stops: [][3]float64{{23.04021, 72.51033, 150}, {23.05110, 72.52240, 120}}}},
		Cards: []RosterCard{{UID: "04A1B2C3D4E5F6", Name: "Aarav Shah"}, {UID: "0A1B2C3D", Name: "Diya Patel"}},
		Trip:  &protocol.ConfigTrip{ID: 123, Route: 9}}
}

// The built config is the documented example (docs/13 §6), minus the Previa Fleet keys Sumarg doesn't send.
func TestBuildConfigMatchesExample(t *testing.T) {
	b, err := buildConfig(busInput())
	if err != nil {
		t.Fatal(err)
	}
	got, err := encodeConfig(b.cfg, 18)
	if err != nil {
		t.Fatal(err)
	}
	ex, err := os.ReadFile(filepath.Join("..", "..", "platform", "protocol", "testdata", "examples",
		"config.v1.bus.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(ex, &want); err != nil {
		t.Fatal(err)
	}
	delete(want, "speed")
	delete(want, "fw")
	var g map[string]any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(g) != fmt.Sprint(want) {
		t.Errorf("config\n got  %v\n want %v", g, want)
	}
}

func TestBuildConfig(t *testing.T) {
	base, err := buildConfig(busInput())
	if err != nil {
		t.Fatal(err)
	}

	t.Run("hash ignores cfgVer and follows the data", func(t *testing.T) {
		again, _ := buildConfig(busInput())
		if !bytes.Equal(again.hash, base.hash) {
			t.Error("same data, different hash")
		}
		in := busInput()
		in.Trip = nil
		ended, _ := buildConfig(in)
		if bytes.Equal(ended.hash, base.hash) {
			t.Error("trip ended, same hash")
		}
		in = busInput()
		in.Cards[1].Name = "Diya Shah" // the first name is all the unit gets: no new config
		renamed, _ := buildConfig(in)
		if !bytes.Equal(renamed.hash, base.hash) {
			t.Error("surname change moved the hash")
		}
	})

	t.Run("allocated, not installed: school and tap only", func(t *testing.T) {
		in := busInput()
		in.VehicleID, in.Status = nil, "allocated"
		b, err := buildConfig(in)
		if err != nil {
			t.Fatal(err)
		}
		if b.cfg.Roster != nil || b.cfg.Routes != nil || b.cfg.Trip != nil {
			t.Errorf("bus data in an uninstalled unit's config: %+v", b.cfg)
		}
		if _, err := encodeConfig(b.cfg, 1); err != nil {
			t.Error(err)
		}
	})

	t.Run("empty roster is still a roster", func(t *testing.T) {
		in := busInput()
		in.Cards = nil
		b, _ := buildConfig(in)
		body, err := encodeConfig(b.cfg, 1)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), `"roster":{"ver":17,"cards":[]}`) {
			t.Errorf("roster: %s", body)
		}
	})

	t.Run("cards the unit can't read are left out", func(t *testing.T) {
		in := busInput()
		in.Cards = append(in.Cards, RosterCard{UID: "0A1B2C3D4", Name: "Odd"}, RosterCard{UID: "0A1B2C3D", Name: "Dup"})
		b, err := buildConfig(in)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.cfg.Roster.Cards) != 2 || b.skipped != 2 {
			t.Errorf("cards %v skipped %d", b.cfg.Roster.Cards, b.skipped)
		}
	})

	t.Run("UHF EPC cards (Rev R) are kept", func(t *testing.T) {
		in := busInput()
		in.Cards = append(in.Cards, RosterCard{UID: "E2801160600002084A1B2C3D", Name: "Ira"},
			RosterCard{UID: "E28011606000020856E4F1A2B3C4D5E6", Name: "Kabir"},
			RosterCard{UID: "E2801160600002084A1B2C3D0", Name: "Odd"})
		b, err := buildConfig(in)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.cfg.Roster.Cards) != 4 || b.skipped != 1 {
			t.Errorf("cards %v skipped %d", b.cfg.Roster.Cards, b.skipped)
		}
		if _, err := encodeConfig(b.cfg, 1); err != nil {
			t.Error(err)
		}
	})

	t.Run("more than 128 cards: not built", func(t *testing.T) {
		in := busInput()
		in.Cards = nil
		for i := range protocol.MaxRosterCards + 1 {
			in.Cards = append(in.Cards, RosterCard{UID: fmt.Sprintf("%08X", i+1), Name: "Kid"})
		}
		if _, err := buildConfig(in); !errors.Is(err, errRosterTooBig) {
			t.Errorf("err = %v", err)
		}
		in.Cards = in.Cards[:protocol.MaxRosterCards]
		b, err := buildConfig(in)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := encodeConfig(b.cfg, 1); err != nil {
			t.Error(err)
		}
	})

	t.Run("routes and stops cut to the protocol's limits", func(t *testing.T) {
		in := busInput()
		stops := make([][3]float64, 70)
		for i := range stops {
			stops[i] = [3]float64{23, 72, 60}
		}
		in.Routes = nil
		for i := range 18 {
			in.Routes = append(in.Routes, ConfigRouteInput{ID: int64(i + 1), Code: "R-01", Dir: "to_school",
				Start: "07:00", Stops: stops})
		}
		b, err := buildConfig(in)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.cfg.Routes) != 16 || len(b.cfg.Routes[0].Geo) != 64 {
			t.Errorf("routes %d, stops %d", len(b.cfg.Routes), len(b.cfg.Routes[0].Geo))
		}
		if _, err := encodeConfig(b.cfg, 1); err != nil {
			t.Error(err)
		}
	})

	t.Run("invalid config is never encoded", func(t *testing.T) {
		in := busInput()
		in.Trip = &protocol.ConfigTrip{ID: 1 << 31, Route: 9} // over the unit's int32
		b, _ := buildConfig(in)
		if _, err := encodeConfig(b.cfg, 1); err == nil || strings.Contains(err.Error(), "2147483648") {
			t.Errorf("err = %v (must fail and not quote the value)", err)
		}
		// A route id or routes[].trip over the unit's int32: the route (or its trip) is left out, the rest published.
		in = busInput()
		in.Trip = nil
		in.Routes[0].Trip = 1 << 31
		in.Routes = append(in.Routes, ConfigRouteInput{ID: 1 << 31, Trip: 5})
		b, _ = buildConfig(in)
		if _, err := encodeConfig(b.cfg, 1); err != nil || len(b.cfg.Routes) != 1 || b.cfg.Routes[0].Trip != 0 ||
			b.skipped != 2 {
			t.Errorf("over int32: err %v, routes %+v, skipped %d", err, b.cfg.Routes, b.skipped)
		}
		if _, err := encodeConfig(base.cfg, 0); err == nil {
			t.Error("cfgVer 0 accepted")
		}
	})
}
