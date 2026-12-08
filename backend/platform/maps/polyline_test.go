package maps

import (
	"math"
	"testing"
)

func TestDecodePolyline(t *testing.T) {
	// Google's documented example.
	got, err := DecodePolyline("_p~iF~ps|U_ulLnnqC_mqNvxq`@")
	if err != nil {
		t.Fatal(err)
	}
	want := []Point{{38.5, -120.2}, {40.7, -120.95}, {43.252, -126.453}}
	if len(got) != len(want) {
		t.Fatalf("got %d points, want %d", len(got), len(want))
	}
	for i := range want {
		if math.Abs(got[i].Lat-want[i].Lat) > 1e-9 || math.Abs(got[i].Lon-want[i].Lon) > 1e-9 {
			t.Errorf("point %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestDecodePolylineBad(t *testing.T) {
	for name, s := range map[string]string{
		"truncated":   "_p~iF~ps|",
		"odd values":  "_p~iF",
		"bad byte":    "_p~iF ps|U",
		"long varint": "~~~~~~~~~~~~~~~~~~~~",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodePolyline(s); err == nil {
				t.Errorf("DecodePolyline(%q) = nil error", s)
			}
		})
	}
	if p, err := DecodePolyline(""); err != nil || len(p) != 0 {
		t.Errorf("empty = %v, %v", p, err)
	}
}

func FuzzDecodePolyline(f *testing.F) {
	f.Add("_p~iF~ps|U_ulLnnqC_mqNvxq`@")
	f.Fuzz(func(t *testing.T, s string) { _, _ = DecodePolyline(s) })
}
