package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func examplesDir(t *testing.T) string {
	t.Helper()
	return filepath.Join("testdata", "examples")
}

func TestValidate_AllExamples(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(examplesDir(t), "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples found: %v", err)
	}
	for _, f := range files {
		kind := strings.SplitN(filepath.Base(f), ".", 2)[0]
		b, err := os.ReadFile(f) // #nosec G304 -- test fixture path
		if err != nil {
			t.Fatal(err)
		}
		if err := Validate(kind, b); err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
		}
	}
}

func readExample(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(examplesDir(t), name)) // #nosec G304 -- test fixture path
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestValidate_RejectsBadDumpBurst(t *testing.T) {
	m := readExample(t, "telemetry.v1.dump-burst.json")
	ev := m["evs"].([]any)[1].(map[string]any)
	fx := ev["d"].(map[string]any)["fx"].([]any)
	fx[0] = fx[0].([]any)[:4]
	b, _ := json.Marshal(m)
	if err := Validate("telemetry", b); err == nil {
		t.Fatal("a 4-element fx item must be rejected")
	}
}

func TestValidate_UnknownFieldAllowed(t *testing.T) {
	m := readExample(t, "telemetry.v1.haul-dump.json")
	m["recs"].([]any)[0].(map[string]any)["zz"] = 1
	b, _ := json.Marshal(m)
	if err := Validate("telemetry", b); err != nil {
		t.Fatalf("unknown fields must be allowed in v1: %v", err)
	}
}

func TestValidate_DeviceIDMustBeSumargUnit(t *testing.T) {
	for _, did := range []string{"PV-A1B2C3", "SB-A1B2C3D4", "SB-a1b2c3", "SB-12345"} {
		m := readExample(t, "telemetry.v1.bus.json")
		m["did"] = did
		b, _ := json.Marshal(m)
		if err := Validate("telemetry", b); err == nil {
			t.Errorf("did %q must be rejected", did)
		}
	}
}

func TestWhere(t *testing.T) {
	m := readExample(t, "telemetry.v1.bus.json")
	m["recs"].([]any)[1].(map[string]any)["la"] = 123.0
	b, _ := json.Marshal(m)
	err := Validate("telemetry", b)
	if got := Where(err); got != "/recs/1/la" {
		t.Fatalf("Where = %q (err %v)", got, err)
	}
	if Where(errors.New("x")) != "" || Where(nil) != "" {
		t.Fatal("non-validation errors have no location")
	}
}

func TestValidate_UnknownKind(t *testing.T) {
	if err := Validate("nope", []byte(`{}`)); err == nil {
		t.Fatal("unknown kind must error")
	}
}

func TestParseTopic_Table(t *testing.T) {
	cases := []struct {
		in      string
		ok      bool
		tk, dev string
		ch      string
		seq     uint64
	}{
		{"v1/t/acme/d/SB-A1B2C3/telemetry", true, "acme", "SB-A1B2C3", "telemetry", 0},
		{"v1/t/_pool/d/SB-A1B2C3/status", true, "_pool", "SB-A1B2C3", "status", 0},
		{"v1/t/acme/d/SB-A1B2C3/cmd", true, "acme", "SB-A1B2C3", "cmd", 0},
		{"v1/t/acme/d/SB-A1B2C3/photo/4021", true, "acme", "SB-A1B2C3", "photo", 4021},
		{"v1/t/acme/d/SB-A1B2C3/photo/0", true, "acme", "SB-A1B2C3", "photo", 0},
		{"v1/t/acme/d/SB-A1B2C3/photo", false, "", "", "", 0},
		{"v1/t/acme/d/SB-A1B2C3/photo/x1", false, "", "", "", 0},
		{"v1/t/acme/d/SB-A1B2C3/photo/12345678901", false, "", "", "", 0},
		{"v1/t/acme/d/SB-A1B2C3/photo/1/2", false, "", "", "", 0},
		{"v1/t/acme/d/PV-A1B2C3/telemetry", false, "", "", "", 0}, // Previa Fleet ids are not Sumarg units
		{"v1/t/acme/d/SB-A1B2C3D4/telemetry", false, "", "", "", 0},
		{"v1/t/acme/d/SB-a1b2c3/telemetry", false, "", "", "", 0},
		{"v2/t/acme/d/SB-A1B2C3/telemetry", false, "", "", "", 0},
		{"v1/t/acme/d/SB-XYZ/telemetry", false, "", "", "", 0},
		{"v1/t/acme/d/SB-A1B2C3/other", false, "", "", "", 0},
		{"v1/t/Acme/d/SB-A1B2C3/telemetry", false, "", "", "", 0},
		{"v1/t/acme/d/SB-A1B2C3/telemetry/extra", false, "", "", "", 0},
	}
	for _, c := range cases {
		got, err := ParseTopic(c.in)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.in, err, c.ok)
			continue
		}
		if c.ok && (got.Version != 1 || got.TenantKey != c.tk || got.DeviceID != c.dev || got.Channel != c.ch ||
			got.PhotoSeq != c.seq) {
			t.Errorf("%s: got %+v", c.in, got)
		}
		if c.ok && got.String() != c.in {
			t.Errorf("%s: String() = %q", c.in, got.String())
		}
	}
}

// jsonTags collects the json tag names of a struct type.
func jsonTags(typ reflect.Type) map[string]bool {
	out := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if name != "" && name != "-" {
			out[name] = true
		}
	}
	return out
}

func schemaProps(t *testing.T, file string, path ...any) []string {
	t.Helper()
	b, err := schemaFS.ReadFile("schemas/" + file)
	if err != nil {
		t.Fatal(err)
	}
	var node any
	if err := json.Unmarshal(b, &node); err != nil {
		t.Fatal(err)
	}
	for _, p := range path {
		switch k := p.(type) {
		case string:
			node = node.(map[string]any)[k]
		case int:
			node = node.([]any)[k]
		}
	}
	var props []string
	for k := range node.(map[string]any)["properties"].(map[string]any) {
		props = append(props, k)
	}
	return props
}

// Hand-written types must cover every schema property (drift guard instead of generated types).
func TestTypes_CoverSchemaProperties(t *testing.T) {
	checks := []struct {
		name  string
		typ   reflect.Type
		props []string
	}{
		{"telemetry", reflect.TypeOf(Telemetry{}), schemaProps(t, "telemetry.v1.json")},
		{"record", reflect.TypeOf(Record{}), schemaProps(t, "telemetry.v1.json", "$defs", "record")},
		{"event", reflect.TypeOf(Event{}), schemaProps(t, "telemetry.v1.json", "$defs", "event")},
		{"status", reflect.TypeOf(Status{}), schemaProps(t, "status.v1.json")},
		{"ack", reflect.TypeOf(Ack{}), schemaProps(t, "ack.v1.json")},
		{"config", reflect.TypeOf(Config{}), schemaProps(t, "config.v1.json")},
		{"config.dump", reflect.TypeOf(ConfigDump{}), schemaProps(t, "config.v1.json", "properties", "dump")},
		{"config.broker", reflect.TypeOf(ConfigBroker{}), schemaProps(t, "config.v1.json", "properties", "broker")},
		{"command", reflect.TypeOf(Command{}), schemaProps(t, "command.v1.json")},
		{"dump detail", reflect.TypeOf(DumpDetail{}), schemaProps(t, "telemetry.v1.json", "$defs", "event", "allOf", 0, "then", "properties", "d")},
		{"tap detail", reflect.TypeOf(TapDetail{}), eventDetailProps(t, KindTap)},
		{"sos detail", reflect.TypeOf(SOSDetail{}), eventDetailProps(t, KindSOS)},
		{"sos clear detail", reflect.TypeOf(SOSClearDetail{}), eventDetailProps(t, KindSOSClear)},
		{"trip start detail", reflect.TypeOf(TripDetail{}), eventDetailProps(t, KindTripStart)},
		{"trip end detail", reflect.TypeOf(TripDetail{}), eventDetailProps(t, KindTripEnd)},
		{"status.roster", reflect.TypeOf(StatusRoster{}), schemaProps(t, "status.v1.json", "properties", "roster")},
		{"status.rdr", reflect.TypeOf(StatusReader{}), schemaProps(t, "status.v1.json", "properties", "rdr")},
		{"status.mdm", reflect.TypeOf(StatusModem{}), schemaProps(t, "status.v1.json", "properties", "mdm")},
		{"status.cam", reflect.TypeOf(StatusOK{}), schemaProps(t, "status.v1.json", "properties", "cam")},
		{"door detail", reflect.TypeOf(DoorDetail{}), eventDetailProps(t, KindDoor)},
		{"scan detail", reflect.TypeOf(ScanDetail{}), eventDetailProps(t, KindScan)},
		{"stopped detail", reflect.TypeOf(MotionDetail{}), eventDetailProps(t, KindStopped)},
		{"moving detail", reflect.TypeOf(MotionDetail{}), eventDetailProps(t, KindMoving)},
		{"config.scan", reflect.TypeOf(ConfigScan{}), schemaProps(t, "config.v1.json", "properties", "scan")},
		{"config.school", reflect.TypeOf(ConfigSchool{}), schemaProps(t, "config.v1.json", "properties", "school")},
		{"config.route", reflect.TypeOf(ConfigRoute{}), schemaProps(t, "config.v1.json", "properties", "routes", "items")},
		{"config.roster", reflect.TypeOf(ConfigRoster{}), schemaProps(t, "config.v1.json", "properties", "roster")},
		{"config.tap", reflect.TypeOf(ConfigTap{}), schemaProps(t, "config.v1.json", "properties", "tap")},
		{"config.trip", reflect.TypeOf(ConfigTrip{}), schemaProps(t, "config.v1.json", "properties", "trip")},
	}
	for _, c := range checks {
		tags := jsonTags(c.typ)
		for _, p := range c.props {
			if !tags[p] {
				t.Errorf("%s: schema property %q has no Go field", c.name, p)
			}
		}
	}
}

func TestDumpDetail_Decode(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(examplesDir(t), "telemetry.v1.dump-burst.json")) // #nosec G304
	if err != nil {
		t.Fatal(err)
	}
	var tm Telemetry
	if err := json.Unmarshal(b, &tm); err != nil {
		t.Fatal(err)
	}
	var d DumpDetail
	if err := json.Unmarshal(tm.Evs[1].D, &d); err != nil {
		t.Fatal(err)
	}
	if d.T0 == nil || *d.T0 != 1759470101 || len(d.Fx) != 82 || d.Fx[2][0] != 1000 {
		t.Fatalf("decoded dump detail = t0 %v, %d fixes", d.T0, len(d.Fx))
	}
}

func dumpBurstWithFx(t *testing.T, item []any) []byte {
	t.Helper()
	m := readExample(t, "telemetry.v1.dump-burst.json")
	m["evs"].([]any)[1].(map[string]any)["d"].(map[string]any)["fx"].([]any)[0] = item
	b, _ := json.Marshal(m)
	return b
}

// dt_ms and sats are integers; dt_ms is at most 600000 (10 minutes).
func TestValidate_FxIntegerFields(t *testing.T) {
	for name, item := range map[string][]any{
		"fractional dt_ms": {500.5, 23.0, 72.5, 0.9, 9},
		"fractional sats":  {500, 23.0, 72.5, 0.9, 9.5},
		"dt_ms too large":  {600001, 23.0, 72.5, 0.9, 9},
	} {
		if err := Validate("telemetry", dumpBurstWithFx(t, item)); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

// Extra trailing columns in an fx item are allowed, so the tuple can grow within v1.
func TestValidate_FxExtraColumnAllowed(t *testing.T) {
	if err := Validate("telemetry", dumpBurstWithFx(t, []any{500, 23.0, 72.5, 0.9, 9, 3})); err != nil {
		t.Fatalf("a 6-column fx item must be accepted: %v", err)
	}
}

func TestValidate_BrokerHostPattern(t *testing.T) {
	m := readExample(t, "config.v1.broker.json")
	m["broker"].(map[string]any)["host"] = "mqtts://mqtt.example.com/x"
	b, _ := json.Marshal(m)
	if err := Validate("config", b); err == nil {
		t.Fatal("a broker host with a scheme or path must be rejected")
	}
}

func TestTopic_Kind(t *testing.T) {
	for ch, kind := range map[string]string{"telemetry": "telemetry", "status": "status", "ack": "ack", "config": "config", "cmd": "command"} {
		if got := (Topic{Version: 1, Channel: ch}).Kind(); got != kind {
			t.Errorf("Kind(%s) = %s, want %s", ch, got, kind)
		}
	}
}

func TestValidate_DumpDetailTypes(t *testing.T) {
	for name, d := range map[string]string{
		"dur_s as string":     `{"dur_s":"41"}`,
		"negative w_after":    `{"w_after":-1}`,
		"fractional w_before": `{"w_before":2310.5}`,
		"src not a string":    `{"src":7}`,
	} {
		msg := []byte(`{"v":1,"did":"PV-A1B2C3","fw":"0.4.0","recs":[],"evs":[{"s":1,"t":1759470142,"k":"DUMP","d":` + d + `}]}`)
		if err := Validate("telemetry", msg); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

// eventDetailProps is the properties of event.d in the allOf branch for kind.
func eventDetailProps(t *testing.T, kind string) []string {
	t.Helper()
	b, err := schemaFS.ReadFile("schemas/telemetry.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Defs struct {
			Event struct {
				AllOf []struct {
					If struct {
						Properties struct {
							K struct {
								Const string `json:"const"`
							} `json:"k"`
						} `json:"properties"`
					} `json:"if"`
				} `json:"allOf"`
			} `json:"event"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	for i, br := range s.Defs.Event.AllOf {
		if br.If.Properties.K.Const == kind {
			return schemaProps(t, "telemetry.v1.json", "$defs", "event", "allOf", i, "then", "properties", "d")
		}
	}
	t.Fatalf("no allOf branch for %s", kind)
	return nil
}

func TestSchoolKinds_InSchemaEnum(t *testing.T) {
	var s struct {
		Defs struct {
			Event struct {
				Properties struct {
					K struct {
						Enum []string `json:"enum"`
					} `json:"k"`
				} `json:"properties"`
			} `json:"event"`
		} `json:"$defs"`
	}
	b, _ := schemaFS.ReadFile("schemas/telemetry.v1.json")
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	enum := map[string]bool{}
	for _, k := range s.Defs.Event.Properties.K.Enum {
		enum[k] = true
	}
	for _, k := range SchoolKinds {
		if !enum[k] {
			t.Errorf("%s is not in the telemetry k enum", k)
		}
	}
}

// mutate applies f to an example and reports whether the result validates.
func mutate(t *testing.T, kind, name string, f func(m map[string]any)) error {
	t.Helper()
	m := readExample(t, name)
	f(m)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return Validate(kind, b)
}

func evD(m map[string]any, i int) map[string]any {
	return m["evs"].([]any)[i].(map[string]any)["d"].(map[string]any)
}

func TestValidate_SchoolEvents(t *testing.T) {
	cases := []struct {
		name string
		file string
		f    func(m map[string]any)
		ok   bool
	}{
		{"tap lowercase uid", "telemetry.v1.tap.json", func(m map[string]any) { evD(m, 1)["uid"] = "04a1b2c3d4e5f6" }, false},
		{"tap 5-byte uid", "telemetry.v1.tap.json", func(m map[string]any) { evD(m, 1)["uid"] = "04A1B2C3D4" }, false},
		{"tap 10-byte uid", "telemetry.v1.tap.json", func(m map[string]any) { evD(m, 1)["uid"] = "04A1B2C3D4E5F6A7B8C9" }, true},
		{"tap unknown result", "telemetry.v1.tap.json", func(m map[string]any) { evD(m, 1)["r"] = "X" }, false},
		{"tap without uid", "telemetry.v1.tap.json", func(m map[string]any) { delete(evD(m, 1), "uid") }, false},
		{"tap without d", "telemetry.v1.tap.json", func(m map[string]any) {
			delete(m["evs"].([]any)[1].(map[string]any), "d")
		}, false},
		{"tap trip 0", "telemetry.v1.tap.json", func(m map[string]any) { evD(m, 1)["trip"] = 0 }, false},
		{"tap ph 2", "telemetry.v1.tap.json", func(m map[string]any) { evD(m, 1)["ph"] = 2 }, false},
		{"tap extra field", "telemetry.v1.tap.json", func(m map[string]any) { evD(m, 1)["zz"] = 1 }, true},
		{"trip start without trip", "telemetry.v1.tap.json", func(m map[string]any) { delete(evD(m, 0), "trip") }, false},
		{"trip end by unknown", "telemetry.v1.tap.json", func(m map[string]any) { evD(m, 4)["by"] = "app" }, false},
		{"sos other button", "telemetry.v1.sos.json", func(m map[string]any) { evD(m, 0)["src"] = "btn3" }, true},
		{"sos without d", "telemetry.v1.sos.json", func(m map[string]any) {
			delete(m["evs"].([]any)[0].(map[string]any), "d")
		}, true},
		// Rev R (M8R.3): door events, cabin scans, stopped/moving; card ids widened to UHF EPC.
		{"tap 96-bit epc", "telemetry.v1.tap.json", func(m map[string]any) { evD(m, 1)["uid"] = "E2801160600002084A1B2C3D" }, true},
		{"door 128-bit epc", "telemetry.v1.rev-r.json", func(m map[string]any) {
			evD(m, 1)["uid"] = "E28011606000020856E4F1A2B3C4D5E6"
		}, true},
		{"door 100-bit epc", "telemetry.v1.rev-r.json", func(m map[string]any) {
			evD(m, 1)["uid"] = "E2801160600002084A1B2C3D0"
		}, false},
		{"door lowercase epc", "telemetry.v1.rev-r.json", func(m map[string]any) {
			evD(m, 1)["uid"] = "e2801160600002084a1b2c3d"
		}, false},
		{"door without r", "telemetry.v1.rev-r.json", func(m map[string]any) { delete(evD(m, 1), "r") }, false},
		{"door r B", "telemetry.v1.rev-r.json", func(m map[string]any) { evD(m, 1)["r"] = "B" }, false},
		{"door without d", "telemetry.v1.rev-r.json", func(m map[string]any) {
			delete(m["evs"].([]any)[1].(map[string]any), "d")
		}, false},
		{"door rssi positive", "telemetry.v1.rev-r.json", func(m map[string]any) { evD(m, 1)["rs"] = 3 }, false},
		{"scan without id", "telemetry.v1.rev-r.json", func(m map[string]any) { delete(evD(m, 4), "id") }, false},
		{"scan without n", "telemetry.v1.rev-r.json", func(m map[string]any) { delete(evD(m, 4), "n") }, false},
		{"scan unknown reason", "telemetry.v1.rev-r.json", func(m map[string]any) { evD(m, 4)["why"] = "school" }, false},
		{"scan out without pv", "telemetry.v1.rev-r.json", func(m map[string]any) { delete(evD(m, 4), "pv") }, false},
		{"scan full list", "telemetry.v1.rev-r.json", func(m map[string]any) {
			delete(evD(m, 4), "pv")
			delete(evD(m, 4), "out")
		}, true},
		{"scan repeated card", "telemetry.v1.rev-r.json", func(m map[string]any) {
			evD(m, 4)["in"] = []any{"E2801160600002084A1B2C3D", "E2801160600002084A1B2C3D"}
		}, false},
		{"scan bad card", "telemetry.v1.rev-r.json", func(m map[string]any) { evD(m, 4)["in"] = []any{"XYZ"} }, false},
		{"scan emp 2", "telemetry.v1.rev-r.json", func(m map[string]any) { evD(m, 4)["emp"] = 2 }, false},
		{"stopped without d", "telemetry.v1.rev-r.json", func(m map[string]any) {
			delete(m["evs"].([]any)[0].(map[string]any), "d")
		}, true},
		{"moving trip 0", "telemetry.v1.rev-r.json", func(m map[string]any) { evD(m, 3)["trip"] = 0 }, false},
		{"unknown kind", "telemetry.v1.sos.json", func(m map[string]any) {
			m["evs"].([]any)[0].(map[string]any)["k"] = "PANIC"
		}, false},
	}
	for _, c := range cases {
		err := mutate(t, "telemetry", c.file, c.f)
		if (err == nil) != c.ok {
			t.Errorf("%s: ok=%v, got %v", c.name, c.ok, err)
		}
	}
}

func TestValidate_SchoolConfig(t *testing.T) {
	cards := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = []any{fmt.Sprintf("%08X", i), "Ana"}
		}
		return out
	}
	cases := []struct {
		name string
		f    func(m map[string]any)
		ok   bool
	}{
		{"129 cards", func(m map[string]any) { m["roster"].(map[string]any)["cards"] = cards(129) }, false},
		{"128 cards", func(m map[string]any) { m["roster"].(map[string]any)["cards"] = cards(128) }, true},
		{"name over 15", func(m map[string]any) {
			m["roster"].(map[string]any)["cards"] = []any{[]any{"0A1B2C3D", "Abcdefghijklmnop"}}
		}, false},
		{"empty name", func(m map[string]any) { m["roster"].(map[string]any)["cards"] = []any{[]any{"0A1B2C3D", ""}} }, false},
		{"card without name", func(m map[string]any) { m["roster"].(map[string]any)["cards"] = []any{[]any{"0A1B2C3D"}} }, false},
		{"roster without ver", func(m map[string]any) { delete(m["roster"].(map[string]any), "ver") }, false},
		{"trip without route", func(m map[string]any) { delete(m["trip"].(map[string]any), "route") }, false},
		{"no trip", func(m map[string]any) { delete(m, "trip") }, true},
		{"route start 24:00", func(m map[string]any) {
			m["routes"].([]any)[0].(map[string]any)["start"] = "24:00"
		}, false},
		{"stop radius 5 m", func(m map[string]any) {
			m["routes"].([]any)[0].(map[string]any)["geo"] = []any{[]any{23.0, 72.5, 5}}
		}, false},
		{"frame UXGA", func(m map[string]any) { m["tap"].(map[string]any)["frame"] = "UXGA" }, false},
		{"128-bit epc card", func(m map[string]any) {
			m["roster"].(map[string]any)["cards"] = []any{[]any{"E28011606000020856E4F1A2B3C4D5E6", "Ana"}}
		}, true},
		{"18-hex card", func(m map[string]any) {
			m["roster"].(map[string]any)["cards"] = []any{[]any{"E28011606000020856", "Ana"}}
		}, false},
		{"scan reads 0", func(m map[string]any) { m["scan"] = map[string]any{"reads": 0} }, false},
		{"scan strong -10", func(m map[string]any) { m["scan"] = map[string]any{"strong": -10} }, false},
		{"scan emptyM 5 items", func(m map[string]any) { m["scan"] = map[string]any{"emptyM": []any{1, 2, 3, 4, 5}} }, false},
		{"scan pwrC 26", func(m map[string]any) { m["scan"] = map[string]any{"pwrC": 26} }, true},
	}
	for _, c := range cases {
		err := mutate(t, "config", "config.v1.bus.json", c.f)
		if (err == nil) != c.ok {
			t.Errorf("%s: ok=%v, got %v", c.name, c.ok, err)
		}
	}
}

func TestValidate_SchoolCommands(t *testing.T) {
	if err := mutate(t, "command", "command.v1.trip-start.json", func(m map[string]any) {
		delete(m["p"].(map[string]any), "route")
	}); err == nil {
		t.Error("TRIP_START without route must be refused")
	}
	if err := mutate(t, "command", "command.v1.trip-end.json", func(m map[string]any) { delete(m, "p") }); err == nil {
		t.Error("TRIP_END without p must be refused")
	}
}

func TestSchoolTypes_Decode(t *testing.T) {
	b, _ := os.ReadFile(filepath.Join(examplesDir(t), "telemetry.v1.tap.json")) // #nosec G304 -- test fixture path
	var tel Telemetry
	if err := json.Unmarshal(b, &tel); err != nil {
		t.Fatal(err)
	}
	var tap TapDetail
	if err := json.Unmarshal(tel.Evs[1].D, &tap); err != nil {
		t.Fatal(err)
	}
	if tel.Evs[1].K != KindTap || tap.UID != "04A1B2C3D4E5F6" || tap.R != TapBoard || *tap.Trip != 123 || *tap.Ph != 1 {
		t.Errorf("tap = %+v", tap)
	}
	b, _ = os.ReadFile(filepath.Join(examplesDir(t), "config.v1.bus.json")) // #nosec G304 -- test fixture path
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if c.Roster == nil || len(c.Roster.Cards) != 2 || c.Roster.Cards[1] != [2]string{"0A1B2C3D", "Diya"} ||
		c.Trip == nil || c.Trip.ID != 123 || len(c.Routes) != 1 || c.Routes[0].Geo[1][2] != 120 {
		t.Errorf("config = %+v", c)
	}
	// Built configs validate (M3.5 marshals Config).
	out, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate("config", out); err != nil {
		t.Errorf("marshalled config: %v", err)
	}
}

func TestRevRTypes_Decode(t *testing.T) {
	b, _ := os.ReadFile(filepath.Join(examplesDir(t), "telemetry.v1.rev-r.json")) // #nosec G304 -- test fixture path
	var tel Telemetry
	if err := json.Unmarshal(b, &tel); err != nil {
		t.Fatal(err)
	}
	var door DoorDetail
	if err := json.Unmarshal(tel.Evs[1].D, &door); err != nil {
		t.Fatal(err)
	}
	if tel.Evs[1].K != KindDoor || door.UID != "E2801160600002084A1B2C3D" || door.R != DoorIn || *door.Rs != -48 {
		t.Errorf("door = %+v", door)
	}
	var scan ScanDetail
	if err := json.Unmarshal(tel.Evs[4].D, &scan); err != nil {
		t.Fatal(err)
	}
	if tel.Evs[4].K != KindScan || scan.ID != 41 || scan.Why != ScanStop || *scan.Pv != 40 || len(scan.In) != 1 ||
		len(scan.Out) != 1 || scan.N != 31 || *scan.Trip != 123 {
		t.Errorf("scan = %+v", scan)
	}
	if tel.Recs[0].La != nil || *tel.Recs[0].TQ != 1 {
		t.Errorf("rev r record = %+v: no fix, network time", tel.Recs[0])
	}
	b, _ = os.ReadFile(filepath.Join(examplesDir(t), "status.v1.rev-r-birth.json")) // #nosec G304 -- test fixture path
	var st Status
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	if st.Cam != nil || st.GPS != nil || st.Rdr == nil || st.Rdr.Ant != "1111" || st.Mdm == nil || !st.Mdm.OK {
		t.Errorf("rev r status = %+v", st)
	}
	b, _ = os.ReadFile(filepath.Join(examplesDir(t), "config.v1.rev-r.json")) // #nosec G304 -- test fixture path
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if c.Scan == nil || *c.Scan.Reads != 2 || len(c.Scan.EmptyM) != 2 || c.Roster.Cards[1][0] != "E28011606000020856E4F1A2B3C4D5E6" {
		t.Errorf("rev r config = %+v", c)
	}
	out, _ := json.Marshal(c)
	if err := Validate("config", out); err != nil {
		t.Errorf("marshalled rev r config: %v", err)
	}
}

// ValidCardID and the schemas' card id pattern must agree (ingest filters rosters with it).
func TestValidCardID_MatchesSchema(t *testing.T) {
	for _, id := range []string{"0A1B2C3D", "04A1B2C3D4E5F6", "04A1B2C3D4E5F6A7B8C9", "E2801160600002084A1B2C3D",
		"E28011606000020856E4F1A2B3C4D5E6", "", "0a1b2c3d", "0A1B2C3", "04A1B2C3D4", "E2801160600002084A1B2C3D0",
		"E28011606000020856E4F1A2B3C4D5E6F", "0A1B2C3G"} {
		m := readExample(t, "config.v1.bus.json")
		m["roster"].(map[string]any)["cards"] = []any{[]any{id, "Ana"}}
		b, _ := json.Marshal(m)
		if schemaOK := Validate("config", b) == nil; schemaOK != ValidCardID(id) {
			t.Errorf("%q: schema %v, ValidCardID %v", id, schemaOK, ValidCardID(id))
		}
	}
	for _, k := range BoardingKinds {
		if !slices.Contains(SchoolKinds, k) {
			t.Errorf("boarding kind %s is not a school kind", k)
		}
	}
}
