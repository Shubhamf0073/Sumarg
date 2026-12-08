package live

import (
	"encoding/json"
	"errors"
	"testing"
)

func notice(tenant, vehicle, at int64, lat float64, online bool) Notice {
	return Notice{TenantID: tenant, VehicleID: vehicle, At: at, Lat: lat, Lon: 72.5, Online: online}
}

func TestApplyKeepsNewest(t *testing.T) {
	tests := []struct {
		name    string
		in      []Notice
		wantLat float64
		wantOn  bool
	}{
		{"newer replaces", []Notice{notice(1, 7, 100, 1, true), notice(1, 7, 110, 2, true)}, 2, true},
		{"older ignored", []Notice{notice(1, 7, 110, 2, true), notice(1, 7, 100, 1, true)}, 2, true},
		{"same fix, offline notice applies", []Notice{notice(1, 7, 110, 2, true), notice(1, 7, 110, 2, false)}, 2, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := NewMap()
			for _, n := range tc.in {
				m.Apply(n)
			}
			got, ok := m.Get(1, 7)
			if !ok || got.Lat != tc.wantLat || got.Online != tc.wantOn {
				t.Fatalf("got %+v %v, want lat %v online %v", got, ok, tc.wantLat, tc.wantOn)
			}
		})
	}
}

func TestBusesAreKeyedByTenant(t *testing.T) {
	m := NewMap()
	m.Apply(notice(1, 7, 100, 1, true))
	if _, ok := m.Get(2, 7); ok {
		t.Fatal("tenant 2 sees tenant 1's vehicle 7")
	}
}

func TestWarm(t *testing.T) {
	m := NewMap()
	if done, _ := m.Warmed(1); done {
		t.Fatal("warm before any load")
	}
	m.Apply(notice(1, 7, 200, 9, true)) // heard live since start
	_, gen := m.Warmed(1)
	m.Warm(1, gen, []Notice{
		notice(1, 7, 200, 1, false), // same fix from vehicle_live: what was heard live wins
		notice(1, 8, 150, 3, true),  // not heard yet: loaded
		notice(2, 9, 150, 4, true),  // another school's row: ignored
	})
	if n, _ := m.Get(1, 7); n.Lat != 9 || !n.Online {
		t.Fatalf("live entry overwritten by vehicle_live: %+v", n)
	}
	if n, ok := m.Get(1, 8); !ok || n.Lat != 3 {
		t.Fatalf("vehicle 8 not warmed: %+v %v", n, ok)
	}
	if _, ok := m.Get(2, 9); ok {
		t.Fatal("warm for school 1 loaded school 2's row")
	}
	if done, _ := m.Warmed(1); !done {
		t.Fatal("school 1 not marked warm")
	}
	if done, _ := m.Warmed(2); done {
		t.Fatal("school 2 marked warm by school 1's load")
	}

	// A newer vehicle_live row (notices missed while LISTEN was down) replaces the entry.
	m.Reset()
	if done, _ := m.Warmed(1); done {
		t.Fatal("still warm after Reset")
	}
	_, gen = m.Warmed(1)
	m.Warm(1, gen, []Notice{notice(1, 7, 300, 5, true)})
	if n, _ := m.Get(1, 7); n.Lat != 5 {
		t.Fatalf("newer vehicle_live row not taken: %+v", n)
	}
}

// A load that started before a Reset merges its rows but doesn't mark the school warm: the next request reloads.
func TestWarmAcrossReset(t *testing.T) {
	m := NewMap()
	_, gen := m.Warmed(1)
	m.Reset()
	m.Warm(1, gen, []Notice{notice(1, 7, 100, 1, true)})
	if done, _ := m.Warmed(1); done {
		t.Fatal("stale load marked the school warm")
	}
	if _, ok := m.Get(1, 7); !ok {
		t.Fatal("rows of the stale load dropped")
	}
}

func TestNilMapIsEmpty(t *testing.T) {
	var m *Map
	if done, _ := m.Warmed(1); !done {
		t.Fatal("nil map asks to be warmed")
	}
	m.Warm(1, 0, []Notice{notice(1, 7, 1, 1, true)})
	if _, ok := m.Get(1, 7); ok {
		t.Fatal("nil map returned a bus")
	}
}

func TestDecode(t *testing.T) {
	sp := 31.5
	want := Notice{TenantID: 3, VehicleID: 4, UnitID: 5, At: 1700000000, Lat: 23.1, Lon: 72.6, SpeedKmh: &sp, Online: true}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(string(b))
	if err != nil || got.VehicleID != 4 || got.TenantID != 3 || *got.SpeedKmh != sp {
		t.Fatalf("Decode = %+v, %v", got, err)
	}
	for _, bad := range []string{`not json`, `{"tn":0,"vh":4}`, `{"tn":3}`, `{}`} {
		if _, err := Decode(bad); !errors.Is(err, ErrBadNotice) {
			t.Errorf("Decode(%q) err = %v, want ErrBadNotice", bad, err)
		}
	}
}
