package vehicles

import (
	"errors"
	"testing"
)

func ptr(s string) *string { return &s }

func TestParams(t *testing.T) {
	base := func() VehicleFields {
		return VehicleFields{CampusID: 1, RegNo: "GJ01AB1234", Label: " Bus 1 ", Seats: 40, Ownership: "school",
			Status: "active"}
	}
	for _, tc := range []struct {
		name string
		edit func(*VehicleFields)
		err  error
	}{
		{name: "trims label", edit: func(*VehicleFields) {}},
		{name: "school drops contractor", edit: func(f *VehicleFields) { f.ContractorName = ptr("Shree Travels") }},
		{name: "contractor needs a name", edit: func(f *VehicleFields) { f.Ownership = "contractor" }, err: errValue},
		{name: "contractor blank name", edit: func(f *VehicleFields) {
			f.Ownership, f.ContractorName = "contractor", ptr("  ")
		}, err: errValue},
		{name: "contractor ok", edit: func(f *VehicleFields) {
			f.Ownership, f.ContractorName = "contractor", ptr(" Shree Travels ")
		}},
		{name: "bad date", edit: func(f *VehicleFields) { f.PucExpiry = ptr("2027-02-30") }, err: errValue},
		{name: "blank date is null", edit: func(f *VehicleFields) { f.FitnessExpiry = ptr("") }},
		{name: "date", edit: func(f *VehicleFields) { f.InsuranceExpiry = ptr("2027-03-15") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := base()
			tc.edit(&f)
			out, err := params(f)
			if !errors.Is(err, tc.err) {
				t.Fatalf("err %v, want %v", err, tc.err)
			}
			if err != nil {
				return
			}
			if out.Label != "Bus 1" {
				t.Fatalf("label %q", out.Label)
			}
			switch tc.name {
			case "school drops contractor":
				if out.ContractorName != nil {
					t.Fatal("school bus kept a contractor")
				}
			case "contractor ok":
				if out.ContractorName == nil || *out.ContractorName != "Shree Travels" {
					t.Fatalf("contractor %v", out.ContractorName)
				}
			case "blank date is null":
				if out.FitnessExpiry.Valid {
					t.Fatal("blank date stored")
				}
			case "date":
				if got := dateOut(out.InsuranceExpiry); got == nil || *got != "2027-03-15" {
					t.Fatalf("date round trip %v", got)
				}
			}
		})
	}
}
