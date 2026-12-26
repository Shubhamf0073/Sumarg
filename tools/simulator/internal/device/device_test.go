package device

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/motion"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/scenario"
)

const examples = "../../../../backend/platform/protocol/testdata/examples/"

func load(t *testing.T, name string) (*scenario.Scenario, *motion.Plan) {
	t.Helper()
	sc, err := scenario.Load("../../scenarios/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return sc, motion.New(sc)
}

func testConfig(sc *scenario.Scenario) Config {
	c := Config{TK: "sim-x", CfgVer: 3, Trip: 77, Route: 5, Roster: map[string]string{}, RosterVer: 1, DedupeS: 5,
		MinRideS: 90, Photo: true}
	for _, s := range sc.Students {
		c.Roster[s.Card] = strings.Fields(s.Name)[0]
	}
	return c
}

var start = time.Unix(1764390000, 0)

// sent is what the broker receives, in order (the journal included, after the reconnect).
func sent(t *testing.T, res Result) (tels []protocol.Telemetry, photos []int64, order []string) {
	t.Helper()
	for _, op := range res.Ops {
		switch {
		case op.Kind == OpDrop:
			order = append(order, "drop")
		case op.Kind == OpReconnect:
			order = append(order, "reconnect")
		case op.Channel == "telemetry":
			var tel protocol.Telemetry
			if err := json.Unmarshal(op.Payload, &tel); err != nil {
				t.Fatal(err)
			}
			tels = append(tels, tel)
			order = append(order, "telemetry")
		case strings.HasPrefix(op.Channel, "photo/"):
			seq, err := strconv.ParseInt(strings.TrimPrefix(op.Channel, "photo/"), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			photos = append(photos, seq)
			order = append(order, "photo")
		}
	}
	return tels, photos, order
}

func TestSeqsBatchesPhotos(t *testing.T) {
	for _, name := range []string{"morning-route", "offline-replay"} {
		t.Run(name, func(t *testing.T) {
			sc, plan := load(t, name)
			res, err := Run(sc, plan, "SB-0A0A0A", testConfig(sc), start, 101)
			if err != nil {
				t.Fatal(err)
			}
			tels, photos, _ := sent(t, res)
			var seqs []int64
			wantPhoto := map[int64]bool{}
			for _, tel := range tels {
				if tel.DID != "SB-0A0A0A" || tel.V != 1 {
					t.Errorf("envelope %+v", tel)
				}
				if len(tel.Recs) > batchRecords {
					t.Errorf("batch of %d records", len(tel.Recs))
				}
				for _, r := range tel.Recs {
					seqs = append(seqs, r.S)
					if r.La == nil || r.Lo == nil {
						t.Errorf("record %d without a position", r.S)
					}
				}
				for _, e := range tel.Evs {
					seqs = append(seqs, e.S)
					if e.K == protocol.KindTap {
						var d protocol.TapDetail
						if err := json.Unmarshal(e.D, &d); err != nil {
							t.Fatal(err)
						}
						if d.Ph != nil && *d.Ph == 1 {
							wantPhoto[e.S] = true
						}
					}
				}
			}
			// Sent in journal order, each seq once, no gap.
			if !slices.IsSorted(seqs) || len(seqs) != int(res.LastSeq-res.FirstSeq+1) || seqs[0] != 101 ||
				seqs[len(seqs)-1] != res.LastSeq || len(seqs) != res.Records+res.Events {
				t.Errorf("seqs %v (result %d..%d)", seqs, res.FirstSeq, res.LastSeq)
			}
			if !maps.Equal(wantPhoto, toSet(photos)) || len(photos) != res.Photos {
				t.Errorf("photos %v, taps with ph=1 %v", photos, wantPhoto)
			}
		})
	}
}

func toSet(v []int64) map[int64]bool {
	m := map[int64]bool{}
	for _, x := range v {
		m[x] = true
	}
	return m
}

// A photo follows the telemetry that holds its TAP (ingest also accepts the other order, docs/13 §3).
func TestPhotoAfterItsTap(t *testing.T) {
	sc, plan := load(t, "morning-route")
	res, err := Run(sc, plan, "SB-0A0A0A", testConfig(sc), start, 1)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, op := range res.Ops {
		if op.Channel == "telemetry" {
			var tel protocol.Telemetry
			_ = json.Unmarshal(op.Payload, &tel)
			for _, e := range tel.Evs {
				seen[e.S] = true
			}
		}
		if s, ok := strings.CutPrefix(op.Channel, "photo/"); ok {
			n, _ := strconv.ParseInt(s, 10, 64)
			if !seen[n] {
				t.Errorf("photo %d before its TAP", n)
			}
			if len(op.Payload) > 60*1024 || op.Payload[0] != 0xFF || op.Payload[1] != 0xD8 || op.Payload[2] != 0xFF {
				t.Errorf("photo %d: not a small JPEG", n)
			}
		}
	}
}

func TestTapHints(t *testing.T) {
	sc, plan := load(t, "morning-route")
	res, err := Run(sc, plan, "SB-0A0A0A", testConfig(sc), start, 1)
	if err != nil {
		t.Fatal(err)
	}
	tels, _, _ := sent(t, res)
	var rs []string
	for _, tel := range tels {
		for _, e := range tel.Evs {
			if e.K == protocol.KindTap {
				var d protocol.TapDetail
				_ = json.Unmarshal(e.D, &d)
				if d.Trip == nil || *d.Trip != 77 {
					t.Errorf("tap %d: trip %v", e.S, d.Trip)
				}
				rs = append(rs, d.R)
			}
		}
	}
	// board, quick second tap, unknown card, board, alight, alight
	if want := []string{"B", "D", "U", "B", "A", "A"}; !slices.Equal(rs, want) {
		t.Errorf("hints %v, want %v", rs, want)
	}

	// No trip in the config: every tap is N, without a trip id, and there are no TRIP_* events.
	cfg := testConfig(sc)
	cfg.Trip = 0
	res, err = Run(sc, plan, "SB-0A0A0A", cfg, start, 1)
	if err != nil {
		t.Fatal(err)
	}
	tels, _, _ = sent(t, res)
	for _, tel := range tels {
		for _, e := range tel.Evs {
			if strings.HasPrefix(e.K, "TRIP_") {
				t.Errorf("%s without a trip", e.K)
			}
			if e.K == protocol.KindTap && (!strings.Contains(string(e.D), `"r":"N"`) || strings.Contains(string(e.D), "trip")) {
				t.Errorf("no trip: %s", e.D)
			}
		}
	}
}

func TestOfflineJournal(t *testing.T) {
	sc, plan := load(t, "offline-replay")
	res, err := Run(sc, plan, "SB-0A0A0A", testConfig(sc), start, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, _, order := sent(t, res)
	drop, rec := slices.Index(order, "drop"), slices.Index(order, "reconnect")
	if drop < 0 || rec != drop+1 {
		t.Fatalf("order %v: nothing may be sent between the drop and the reconnect", order)
	}
	var birth protocol.Status
	for _, op := range res.Ops {
		if op.Kind == OpReconnect {
			if err := json.Unmarshal(op.Payload, &birth); err != nil {
				t.Fatal(err)
			}
			if op.AtS != 340 {
				t.Errorf("reconnect at %.0f s, want 340", op.AtS)
			}
		}
	}
	if !birth.Online || birth.SD == nil || birth.SD.Backlog == 0 {
		t.Errorf("birth after the outage: %+v", birth)
	}
	// The journal (ops after the reconnect that were made while offline) holds a tap and its photo.
	kinds := map[string]bool{}
	for _, op := range res.Ops[rec+1:] {
		if op.AtS >= 340 {
			break
		}
		if strings.HasPrefix(op.Channel, "photo/") {
			kinds["photo"] = true
		}
		if strings.Contains(string(op.Payload), `"k":"TAP"`) {
			kinds["tap"] = true
		}
		if strings.Contains(string(op.Payload), `"k":"POWER_RESTORE"`) {
			kinds["restore"] = true
		}
	}
	if !kinds["tap"] || !kinds["photo"] || !kinds["restore"] {
		t.Errorf("journal replayed %v, want a tap, its photo and POWER_RESTORE", kinds)
	}
	// While the power is cut the records show no supply voltage.
	tels, _, _ := sent(t, res)
	cut := 0
	for _, tel := range tels {
		for _, r := range tel.Recs {
			if r.Vi != nil && *r.Vi == 0 {
				cut++
			}
		}
	}
	if cut == 0 {
		t.Error("no record during the power cut")
	}
}

// The events have exactly the shape of the protocol examples the firmware codec is tested against.
func TestEventsMatchExamples(t *testing.T) {
	shapes := map[string]string{}
	for _, f := range []string{"telemetry.v1.tap.json", "telemetry.v1.sos.json"} {
		b, err := os.ReadFile(examples + f)
		if err != nil {
			t.Fatal(err)
		}
		var tel protocol.Telemetry
		if err := json.Unmarshal(b, &tel); err != nil {
			t.Fatal(err)
		}
		for _, e := range tel.Evs {
			if _, ok := shapes[e.K]; !ok && e.La != nil {
				shapes[e.K] = shape(t, e)
			}
		}
	}
	sc, plan := load(t, "morning-route")
	res, err := Run(sc, plan, "SB-0A0A0A", testConfig(sc), start, 1)
	if err != nil {
		t.Fatal(err)
	}
	tels, _, _ := sent(t, res)
	checked := map[string]bool{}
	for _, tel := range tels {
		for _, e := range tel.Evs {
			want, ok := shapes[e.K]
			if !ok {
				continue
			}
			if got := shape(t, e); got != want {
				t.Errorf("%s: shape %s, example %s", e.K, got, want)
			}
			checked[e.K] = true
		}
	}
	for _, k := range []string{protocol.KindTap, protocol.KindSOS} {
		if !checked[k] {
			t.Errorf("%s not compared", k)
		}
	}
}

// shape is the event's keys and its d's keys.
func shape(t *testing.T, e protocol.Event) string {
	t.Helper()
	b, _ := json.Marshal(e)
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	keys := slices.Sorted(maps.Keys(m))
	var d map[string]any
	if len(e.D) > 0 {
		if err := json.Unmarshal(e.D, &d); err != nil {
			t.Fatal(err)
		}
	}
	return strings.Join(keys, ",") + " d:" + strings.Join(slices.Sorted(maps.Keys(d)), ",")
}

// The unit reads routes[].trip (M4.2b) from the documented config: the trip it may start itself on each route.
func TestConfigFromRouteTrips(t *testing.T) {
	b, err := os.ReadFile(examples + "config.v1.bus.json")
	if err != nil {
		t.Fatal(err)
	}
	var pc protocol.Config
	if err := json.Unmarshal(b, &pc); err != nil {
		t.Fatal(err)
	}
	c := ConfigFrom(pc)
	if c.RouteTrips[9] != 123 || len(c.RouteTrips) != 1 || c.Trip != 123 || c.Route != 9 {
		t.Fatalf("config: %+v", c)
	}
	pc.Routes[0].Trip = 0
	if c = ConfigFrom(pc); c.RouteTrips != nil {
		t.Fatalf("route without trip: %+v", c.RouteTrips)
	}
}

// A Rev R unit (M8R.3): no position on records or events, STOPPED/MOVING at each stop, DOOR events from the door
// actions, a cabin SCAN 20 s after moving off with the changes since the previous one, IGN_OFF and two full-list
// empty-bus SCANs after the route, no TRIP_END or photos; every payload validates (flush checks) and matches the
// examples' shapes.
func TestRevR(t *testing.T) {
	sc, plan := load(t, "rev-r-protocol")
	cfg := testConfig(sc)
	res, err := Run(sc, plan, "SB-0A0A0B", cfg, start, 1)
	if err != nil {
		t.Fatal(err)
	}
	tels, photos, _ := sent(t, res)
	if len(photos) != 0 {
		t.Fatalf("photos %v", photos)
	}
	var kinds []string
	var scans []protocol.ScanDetail
	for _, tel := range tels {
		for _, r := range tel.Recs {
			if r.La != nil || r.Lo != nil || r.TQ == nil || *r.TQ != 1 {
				t.Fatalf("rev r record %+v: no position, network time", r)
			}
		}
		for _, e := range tel.Evs {
			if e.La != nil {
				t.Fatalf("%s carries a position", e.K)
			}
			kinds = append(kinds, e.K)
			if e.K == protocol.KindScan {
				var d protocol.ScanDetail
				if err := json.Unmarshal(e.D, &d); err != nil {
					t.Fatal(err)
				}
				scans = append(scans, d)
			}
		}
	}
	want := []string{"STOPPED", "DOOR", "MOVING", "SCAN", "STOPPED", "DOOR", "MOVING", "SCAN", "STOPPED", "DOOR",
		"DOOR", "IGN_OFF", "SCAN", "SCAN"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("events %v\nwant   %v", kinds, want)
	}
	aarav, diya := "04A1B2C3D4E5F6", "0A1B2C3D"
	got, _ := json.Marshal(scans)
	wantScans := `[{"id":1,"why":"stop","in":["` + aarav + `"],"n":1,"emp":0,"trip":77},` +
		`{"id":2,"why":"stop","pv":1,"in":["` + diya + `"],"n":2,"emp":0,"trip":77},` +
		`{"id":3,"why":"empty","n":0,"emp":1},{"id":4,"why":"empty","n":0,"emp":1}]`
	if string(got) != wantScans {
		t.Errorf("scans %s\nwant  %s", got, wantScans)
	}
	if last := tels[len(tels)-1].Evs; last[len(last)-1].T != start.Unix()+int64(plan.DurationS())+EmptyScansS {
		t.Errorf("last empty-bus scan at %d", last[len(last)-1].T)
	}

	shapes := map[string]string{}
	b, err := os.ReadFile(examples + "telemetry.v1.rev-r.json")
	if err != nil {
		t.Fatal(err)
	}
	var ex protocol.Telemetry
	if err := json.Unmarshal(b, &ex); err != nil {
		t.Fatal(err)
	}
	for _, e := range ex.Evs {
		shapes[e.K] = shape(t, e)
	}
	for _, tel := range tels {
		for _, e := range tel.Evs {
			if w, ok := shapes[e.K]; ok && e.K != protocol.KindScan { // a scan's keys follow pv (examples: both)
				if g := shape(t, e); g != w {
					t.Errorf("%s: shape %s, example %s", e.K, g, w)
				}
			}
		}
	}

	cfg.RevR = true
	birth, err := Birth("SB-0A0A0B", cfg, start.Unix(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var st protocol.Status
	if err := json.Unmarshal(birth, &st); err != nil {
		t.Fatal(err)
	}
	if st.GPS != nil || st.Cam != nil || st.Rdr.Ant != "1111" || st.Mdm == nil {
		t.Errorf("rev r birth %s", birth)
	}
}

// Rev R door faults (M8R.4 scenarios): a missed door read sends no DOOR but the card still moves (the cabin scan
// finds it); a ghost read sends the DOOR but the card stays (the next scan still has it, no "out").
func TestRevRMissedAndGhost(t *testing.T) {
	events := func(name string) (doors []protocol.DoorDetail, scans []protocol.ScanDetail) {
		t.Helper()
		sc, plan := load(t, name)
		res, err := Run(sc, plan, "SB-0A0A0C", testConfig(sc), start, 1)
		if err != nil {
			t.Fatal(err)
		}
		tels, _, _ := sent(t, res)
		for _, tel := range tels {
			for _, e := range tel.Evs {
				switch e.K {
				case protocol.KindDoor:
					var d protocol.DoorDetail
					if err := json.Unmarshal(e.D, &d); err != nil {
						t.Fatal(err)
					}
					doors = append(doors, d)
				case protocol.KindScan:
					var d protocol.ScanDetail
					if err := json.Unmarshal(e.D, &d); err != nil {
						t.Fatal(err)
					}
					scans = append(scans, d)
				}
			}
		}
		return doors, scans
	}
	s1, s2 := "E28011606000020800000065", "E28011606000020800000066"

	doors, scans := events("rev-r-missed")
	if len(doors) != 3 || slices.ContainsFunc(doors, func(d protocol.DoorDetail) bool {
		return d.UID == s2 && d.R == protocol.DoorIn
	}) {
		t.Fatalf("missed: doors %+v (Student-2's in must not be sent)", doors)
	}
	if !slices.Equal(scans[0].In, []string{s1, s2}) {
		t.Fatalf("missed: first scan in %v, want both cards", scans[0].In)
	}

	doors, scans = events("rev-r-withdrawn")
	if len(doors) != 3 || doors[1].UID != s1 || doors[1].R != protocol.DoorOut {
		t.Fatalf("ghost: doors %+v (the ghost out is sent)", doors)
	}
	if len(scans[1].Out) != 0 || scans[1].N != 1 {
		t.Fatalf("ghost: scan after Sola %+v, the card is still in", scans[1])
	}

	// Rev R from-school campus departure scans (M8R.14): camp, camp, dep, stop, empty, empty.
	_, scans = events("rev-r-not-on-bus")
	var whys []string
	for _, sc := range scans {
		whys = append(whys, sc.Why)
	}
	if want := []string{"camp", "camp", "dep", "stop", "empty", "empty"}; !slices.Equal(whys, want) {
		t.Fatalf("rev-r-not-on-bus scan whys = %v, want %v", whys, want)
	}
}

// Rev R automatic trip end (M8R.29): emits OpCrewPos fixes outside and inside campus geofence without consuming seq,
// and ends with 0-card empty-bus scans.
func TestRevRAutoEnd(t *testing.T) {
	sc, plan := load(t, "rev-r-auto-end")
	if !sc.HasCrewPos() {
		t.Fatal("HasCrewPos = false, want true")
	}
	res, err := Run(sc, plan, "SB-0A0A0D", testConfig(sc), start, 1)
	if err != nil {
		t.Fatal(err)
	}
	var fixes []CrewFix
	for _, op := range res.Ops {
		if op.Kind != OpCrewPos {
			continue
		}
		var f CrewFix
		if err := json.Unmarshal(op.Payload, &f); err != nil {
			t.Fatal(err)
		}
		fixes = append(fixes, f)
	}
	if len(fixes) != 2 {
		t.Fatalf("crew_pos ops = %d, want 2", len(fixes))
	}
	if fixes[0].Lat != 23.03 || fixes[0].Lon != 72.5 || fixes[1].Lat != 23.042 || fixes[1].Lon != 72.516 {
		t.Fatalf("crew_pos coords = %+v, want [23.03,72.5] and [23.042,72.516]", fixes)
	}
	if int(res.LastSeq-res.FirstSeq+1) != res.Records+res.Events {
		t.Fatalf("seq count mismatch with crew_pos: %d..%d vs %d+%d", res.FirstSeq, res.LastSeq, res.Records, res.Events)
	}
	var scans []protocol.ScanDetail
	tels, _, _ := sent(t, res)
	for _, tel := range tels {
		for _, e := range tel.Evs {
			if e.K == protocol.KindScan {
				var d protocol.ScanDetail
				_ = json.Unmarshal(e.D, &d)
				scans = append(scans, d)
			}
		}
	}
	if len(scans) != 4 || scans[2].Why != protocol.ScanEmpty || scans[2].N != 0 || scans[3].N != 0 {
		t.Fatalf("scans = %+v, want 4 scans ending with two 0-card empty scans", scans)
	}
}
