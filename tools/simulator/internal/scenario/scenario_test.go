package scenario

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestScenarioFilesLoad(t *testing.T) {
	files, err := filepath.Glob("../../scenarios/*.json")
	if err != nil || len(files) < 2 {
		t.Fatalf("scenario files: %v %v", files, err)
	}
	for _, f := range files {
		sc, err := Load(f)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if want := strings.TrimSuffix(filepath.Base(f), ".json"); sc.Name != want {
			t.Errorf("%s: name %q, want the file name", f, sc.Name)
		}
	}
}

const valid = `{"name":"x-run","route":{"code":"R-01","direction":"to_school","speed_kmh":20,
 "path":[{"at":[23.0,72.5],"stop":"A"},{"at":[23.01,72.5],"stop":"B"}]},
 "students":[{"name":"Kid One","card":"0A1B2C3D","stop":"A"}],
 "actions":[{"stop":"A","offset_s":5,"tap":"Kid One"}],
 "expect":{"boardings":[{"student":"Kid One","kind":"board","stop":"A"}],"tap_results":{"board":1}}}`

func TestDefaults(t *testing.T) {
	sc, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if sc.ReportS != 10 || sc.Route.DwellS != 60 || sc.Route.Path[0].RadiusM != 60 || sc.Students[0].Guardians != 1 {
		t.Errorf("defaults: %+v", sc)
	}
	if !sc.Actions[0].WantsPhoto() {
		t.Error("photo should default to true")
	}
}

func TestRefused(t *testing.T) {
	for name, edit := range map[string][2]string{
		"unknown field":       {`"report_s"`, `"reportS"`},
		"bad name":            {`"x-run"`, `"X run"`},
		"bad direction":       {`"to_school"`, `"north"`},
		"lowercase card":      {`"0A1B2C3D"`, `"0a1b2c3d"`},
		"card of 5 bytes":     {`"0A1B2C3D"`, `"0A1B2C3D4E"`},
		"unknown stop":        {`"stop":"A"}]`, `"stop":"Z"}]`},
		"unknown student":     {`"tap":"Kid One"`, `"tap":"Nobody"`},
		"offset past dwell":   {`"offset_s":5`, `"offset_s":61`},
		"two things":          {`"tap":"Kid One"`, `"tap":"Kid One","sos":"btn1"`},
		"bad result":          {`{"board":1}`, `{"boarded":1}`},
		"speed":               {`"speed_kmh":20`, `"speed_kmh":0`},
		"detour stop":         {`"stop":"B"}]`, `"stop":"B","detour":true}]`},
		"door without rev_r":  {`"tap":"Kid One"`, `"door":"Kid One","dir":"in"`},
		"missed without door": {`"tap":"Kid One"`, `"tap":"Kid One","missed":true`},
		"tap on rev_r":        {`"students"`, `"rev_r":true,"students"`},
		"at without crew_pos": {`"tap":"Kid One"`, `"tap":"Kid One","at":[23.0,72.5]`},
		"bad crew_pos at":     {`"tap":"Kid One"`, `"crew_pos":true,"at":[0,0]`},
	} {
		in := strings.Replace(valid, edit[0], edit[1], 1)
		if in == valid && name != "unknown field" {
			t.Fatalf("%s: edit did not apply", name)
		}
		if name == "unknown field" {
			in = strings.Replace(valid, `"students"`, `"reportS":10,"students"`, 1)
		}
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
