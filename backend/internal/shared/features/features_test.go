package features

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOffWithoutProvide(t *testing.T) {
	if got := From(httptest.NewRequest(http.MethodGet, "/", nil).Context()); got != (Switches{}) {
		t.Fatalf("switches without Provide = %+v, want all off", got)
	}
}

func TestProvide(t *testing.T) {
	want := Switches{LiveLocation: true}
	var got Switches
	Provide(want)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = From(r.Context()) })).
		ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if got != want {
		t.Fatalf("From = %+v, want %+v", got, want)
	}
}

// TestSchoolNeedsBothHalves: the config is the master off; a school's setting alone turns nothing on.
func TestSchoolNeedsBothHalves(t *testing.T) {
	cases := []struct {
		server             Switches
		live, photo        bool
		wantLive, wantPhot bool
	}{
		{Switches{}, true, true, false, false},
		{Switches{LiveLocation: true, BoardingPhotos: true}, false, false, false, false},
		{Switches{LiveLocation: true, BoardingPhotos: true}, true, false, true, false},
		{Switches{LiveLocation: true, BoardingPhotos: true}, false, true, false, true},
	}
	for i, c := range cases {
		got := c.server.School(c.live, c.photo)
		if got.LiveLocation != c.wantLive || got.BoardingPhotos != c.wantPhot {
			t.Errorf("case %d: %+v", i, got)
		}
	}
	if !(Switches{SOS: true}).School(false, false).SOS {
		t.Error("SOS lost its server value")
	}
}
