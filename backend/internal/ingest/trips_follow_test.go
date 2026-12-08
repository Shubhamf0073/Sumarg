package ingest

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

func TestTripCommand(t *testing.T) {
	exp := time.Unix(1764393600, 0)
	for _, c := range []struct {
		name, typ   string
		trip, route int64
		wantP       string
		wantErr     bool
	}{
		{"start carries the route", protocol.CmdTripStart, 123, 9, `{"route":9,"trip":123}`, false},
		{"end carries only the trip", "TRIP_END", 123, 9, `{"trip":123}`, false},
		{"trip id beyond the protocol", protocol.CmdTripStart, 1 << 31, 9, "", true},
		{"route id beyond the protocol", protocol.CmdTripStart, 5, 1 << 31, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			body, err := tripCommand(c.typ, c.trip, c.route, exp)
			if c.wantErr {
				if !errors.Is(err, ErrBadCommand) {
					t.Fatalf("err = %v, want ErrBadCommand", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var cmd protocol.Command
			if err := json.Unmarshal(body, &cmd); err != nil {
				t.Fatal(err)
			}
			if cmd.Type != c.typ || cmd.Exp != exp.Unix() || cmd.V != 1 || cmd.ID != "" || string(cmd.P) != c.wantP {
				t.Fatalf("command = %s", body)
			}
		})
	}
}

func TestTripFollowUpPokeNeverBlocks(t *testing.T) {
	f := &TripFollowUp{poke: make(chan struct{}, 1)}
	for range 5 {
		f.Poke() // a burst of notices makes one pending round
	}
	if len(f.poke) != 1 {
		t.Fatalf("pending pokes = %d, want 1", len(f.poke))
	}
}
