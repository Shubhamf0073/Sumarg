package crew

import (
	"errors"
	"testing"
)

func ptr(s string) *string { return &s }

func TestParams(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    string
		f       CrewRecordFields
		err     error
		licence string
	}{
		{name: "driver ok, licence normalised", kind: "driver",
			f:       CrewRecordFields{LicenceNo: ptr(" gj01 2011-0012345 "), LicenceExpiry: ptr("2030-04-01"), Status: "active"},
			licence: "GJ0120110012345"},
		{name: "driver without licence", kind: "driver", f: CrewRecordFields{LicenceExpiry: ptr("2030-04-01"), Status: "active"},
			err: errValue},
		{name: "driver blank licence", kind: "driver",
			f: CrewRecordFields{LicenceNo: ptr("  "), LicenceExpiry: ptr("2030-04-01"), Status: "active"}, err: errValue},
		{name: "driver without expiry", kind: "driver", f: CrewRecordFields{LicenceNo: ptr("GJ0120110012345"), Status: "active"},
			err: errValue},
		{name: "bad licence chars", kind: "attendant", f: CrewRecordFields{LicenceNo: ptr("GJ01/2011"), Status: "active"},
			err: errValue},
		{name: "short licence", kind: "attendant", f: CrewRecordFields{LicenceNo: ptr("AB12"), Status: "active"}, err: errValue},
		{name: "attendant needs nothing", kind: "attendant", f: CrewRecordFields{Status: "on_leave"}},
		{name: "bad date", kind: "attendant", f: CrewRecordFields{MedicalCheckedOn: ptr("2026-02-30"), Status: "active"},
			err: errValue},
		{name: "blank date is null", kind: "attendant", f: CrewRecordFields{PoliceVerifiedOn: ptr(""), Status: "active"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := params(tc.kind, tc.f)
			if !errors.Is(err, tc.err) {
				t.Fatalf("err %v, want %v", err, tc.err)
			}
			if err != nil {
				return
			}
			if tc.licence != "" && (out.LicenceNo == nil || *out.LicenceNo != tc.licence) {
				t.Fatalf("licence %v, want %s", out.LicenceNo, tc.licence)
			}
			if out.PoliceVerifiedOn.Valid {
				t.Fatal("blank date stored")
			}
		})
	}
}
