// Package scenario loads and validates simulator scenarios (tools/simulator/scenarios/*.json). A scenario is one
// school's bus run: the route as a path of waypoints (some of them stops), the riders with their cards, what happens
// at each stop (taps, SOS), the unit faults to inject (power cut, lost signal) and the results the platform must
// produce. Every run seeds the scenario into two new schools with the same cards, so the checks also prove that
// nothing crosses between schools.
package scenario

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Scenario is one parsed scenario file.
type Scenario struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Route       Route     `json:"route"`
	ReportS     int       `json:"report_s"` // fix interval (default 10)
	Students    []Student `json:"students"`
	Actions     []Action  `json:"actions"`
	Faults      []Fault   `json:"faults"`
	// UnitStart: the unit starts the trip itself (TRIP_START by "btn") OffsetS after the bus arrives at Stop; until
	// then it has no trip and its taps are no_trip, which the server re-checks once the trip starts (M4.2). Absent =
	// the trip was started on the server before the run and comes in the retained config.
	UnitStart *UnitStart `json:"unit_start,omitempty"`
	// RevR: the unit is a Rev R (tapless UHF, docs/12 §0; protocol M8R.3): no fixes (records carry tq:1 and no
	// position), no photos; STOPPED / MOVING at each stop, a cabin SCAN (why "stop") 20 s after moving off with the
	// changes since the previous scan, DOOR events from the door actions, and after the route IGN_OFF and empty-bus
	// SCANs 2 and 10 min later. The server reconciles door events with the scans into boardings (M8R.4, docs/05 §3):
	// they carry no stop (stop names come from the tracker, M8R.2), so a Rev R boarding's expected stop is "".
	RevR bool `json:"rev_r,omitempty"`
	// AutoStart: M8R.26 — the seeded trip starts scheduled with planned_start <= runStart (no driver app start and
	// no unit TRIP_START); the server starts it automatically on the first active-school card read.
	AutoStart bool   `json:"auto_start,omitempty"`
	Expect    Expect `json:"expect"`
}

// UnitStart is where the unit starts its trip.
type UnitStart struct {
	Stop    string `json:"stop"`
	OffsetS int    `json:"offset_s"`
}

// Route is the bus route: waypoints in driving order; waypoints with a Stop name are the route's stops.
type Route struct {
	Code      string     `json:"code"`
	Direction string     `json:"direction"` // to_school | from_school
	SpeedKmh  float64    `json:"speed_kmh"`
	DwellS    int        `json:"dwell_s"` // time stopped at each stop (default 60)
	Path      []Waypoint `json:"path"`
}

// Waypoint is one point of the path; Stop names a stop there (RadiusM default 60). A Detour point is driven but left
// out of the route's stored path (the polyline route deviation is measured against, M4.3a); it can't be a stop.
type Waypoint struct {
	At      [2]float64 `json:"at"` // [lat, lon]
	Stop    string     `json:"stop,omitempty"`
	RadiusM int        `json:"radius_m,omitempty"`
	Detour  bool       `json:"detour,omitempty"`
}

// Student is one rider: card UID, the stop they ride from/to, and how many guardians are linked (default 1).
type Student struct {
	Name      string `json:"name"`
	Card      string `json:"card"`
	Stop      string `json:"stop"`
	Guardians int    `json:"guardians"`
}

// Action happens OffsetS seconds after the bus arrives at Stop: a tap of a student's card (Tap = student name) or of
// an unknown card (UID), or an SOS press (SOS = source, e.g. "btn1"; ClearAfterS > 0 clears it at the key that much
// later). Photo (default true) makes the unit send a photo with a tap.
type Action struct {
	Stop        string `json:"stop"`
	OffsetS     int    `json:"offset_s"`
	Tap         string `json:"tap,omitempty"`
	UID         string `json:"uid,omitempty"`
	Photo       *bool  `json:"photo,omitempty"`
	SOS         string `json:"sos,omitempty"`
	ClearAfterS int    `json:"clear_after_s,omitempty"`
	// Door (Rev R only) = student name: their card is counted at the door, Dir "in" (got on) or "out" (got off).
	// Missed: the child gets on/off but the door read is missed (no DOOR; only the cabin scans can tell). Ghost: a
	// DOOR is counted but the child doesn't move (someone else's movement at the door).
	Door   string `json:"door,omitempty"`
	Dir    string `json:"dir,omitempty"`
	Missed bool   `json:"missed,omitempty"`
	Ghost  bool   `json:"ghost,omitempty"`
	// CrewPos (M8R.30 / M8R.29): driver phone GPS fix at Stop (or At if set), OffsetS after arriving at Stop.
	CrewPos bool        `json:"crew_pos,omitempty"`
	At      *[2]float64 `json:"at,omitempty"`
}

// WantsPhoto reports whether a tap sends a photo.
func (a Action) WantsPhoto() bool { return a.Photo == nil || *a.Photo }

// Fault is a unit fault, AtS seconds after the run starts, lasting DurS: power_cut (external power lost: POWER_CUT,
// then POWER_RESTORE; the unit runs on its battery) or offline (signal lost: the connection drops without a
// DISCONNECT, so the broker sends the Last Will; the journal keeps everything and replays it in seq order on
// reconnect).
type Fault struct {
	Kind string `json:"kind"`
	AtS  int    `json:"at_s"`
	DurS int    `json:"dur_s"`
}

// Fault kinds.
const (
	FaultPowerCut = "power_cut"
	FaultOffline  = "offline"
)

// Expect is what the platform must hold for each school after the run.
type Expect struct {
	// Boardings in time order: the server's board/alight decisions (duplicates make none).
	Boardings []Boarding `json:"boardings"`
	// TapResults counts unit_events TAP rows per result (board, alight, duplicate, unknown_card, no_trip).
	TapResults map[string]int `json:"tap_results"`
	// Alerts in time order.
	Alerts []Alert `json:"alerts"`
	// Photos is the number of boarding photos filed for the school.
	Photos int `json:"photos"`
	// Live: the bus's vehicle_live row reaches the last fix (ingest flushes it every 30 s, so the run waits).
	Live bool `json:"live"`
	// Trip: who started and ended the run's trip (checked when given; the trip must be completed).
	Trip *TripExpect `json:"trip,omitempty"`
	// TripStartedBy checks trips.started_by (and status in started/completed) when the trip may still be running (Rev R).
	TripStartedBy string `json:"trip_started_by,omitempty"`
	// TripEndCommand (M8R.29): unit_commands holds a queued/sent/acked TRIP_END command for the bus's unit and trip.
	TripEndCommand bool `json:"trip_end_command,omitempty"`
	// TripPushes counts the school's trip_started / arrived_school push rows (M4.4b), checked when given.
	TripPushes map[string]int `json:"trip_pushes,omitempty"`
	// SOS checks every SOS alert of the school (M4.5), when given.
	SOS *SOSExpect `json:"sos,omitempty"`
	// Events counts the unit's unit_events rows per kind (e.g. DOOR, SCAN), for the kinds given.
	Events map[string]int `json:"events,omitempty"`
	// EventResults counts the unit's unit_events rows per kind and result (e.g. DOOR: board, pending, alight,
	// withdrawn), for the kinds given; a kind's other results must be absent.
	EventResults map[string]map[string]int `json:"event_results,omitempty"`
	// Presence (M8R.12): at each offline fault the run waits until bus_units shows the unit offline, and after the
	// reconnect until it shows it online again — no fix needed. Needs an offline fault.
	Presence bool `json:"presence,omitempty"`
}

// SOSExpect is what each SOS alert must show: its staff pushes queued at once (urgent 'sos' rows, never to
// parents), the unit's SOS_CLEAR recorded, and its status (a clear leaves it open until a human acknowledges).
type SOSExpect struct {
	StaffPushed bool   `json:"staff_pushed"`
	Cleared     bool   `json:"cleared"`
	Status      string `json:"status"`
}

// TripExpect is the trip's expected start/end sources (trips.started_by / ended_by).
type TripExpect struct {
	StartedBy string `json:"started_by"`
	EndedBy   string `json:"ended_by"`
}

// Boarding is one expected boarding: the student, board/alight, and the stop it was matched to ("" = off-stop).
// Rev R runs also check Method (door / scan) and Flagged (got off judged from two absent scans, docs/05 §3).
type Boarding struct {
	Student string `json:"student"`
	Kind    string `json:"kind"`
	Stop    string `json:"stop"`
	Method  string `json:"method,omitempty"`
	Flagged bool   `json:"flagged,omitempty"`
}

// Alert is one expected alert.
type Alert struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Photo    bool   `json:"photo"`
}

var (
	nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{1,15}$`) // school codes are "sim-<name>-a-xxxxxx" (≤ 30)
	codeRE = regexp.MustCompile(`^[A-Z0-9-]{2,12}$`)
	// protocol.CardIDPattern (docs/13 §3): 4/7/10-byte UIDs or UHF EPC ids of 96/128 bits, as rfid_cards (M8R.5).
	cardRE = regexp.MustCompile(`^(?:[0-9A-F]{8}|[0-9A-F]{14}|[0-9A-F]{20}|[0-9A-F]{24}|[0-9A-F]{32})$`)
	kindRE = regexp.MustCompile(`^[A-Z_]{2,24}$`) // unit_events.kind
)

// MaxDuration bounds a run: the timeline is placed in the recent past (it ends about now), inside the unit's
// allocation and today's positions partition.
const MaxDuration = 90 * 60 // seconds

// Load reads and validates a scenario file.
func Load(path string) (*Scenario, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- the operator names the scenario
	if err != nil {
		return nil, fmt.Errorf("scenario: %w", err)
	}
	return Parse(b)
}

// Parse decodes (unknown fields refused) and validates a scenario, filling defaults.
func Parse(b []byte) (*Scenario, error) {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	var sc Scenario
	if err := dec.Decode(&sc); err != nil {
		return nil, fmt.Errorf("scenario: %w", err)
	}
	if sc.ReportS == 0 {
		sc.ReportS = 10
	}
	if sc.Route.DwellS == 0 {
		sc.Route.DwellS = 60
	}
	for i := range sc.Route.Path {
		if sc.Route.Path[i].Stop != "" && sc.Route.Path[i].RadiusM == 0 {
			sc.Route.Path[i].RadiusM = 60
		}
	}
	for i := range sc.Students {
		if sc.Students[i].Guardians == 0 {
			sc.Students[i].Guardians = 1
		}
	}
	if err := sc.validate(); err != nil {
		return nil, fmt.Errorf("scenario %q: %w", sc.Name, err)
	}
	return &sc, nil
}

func (sc *Scenario) validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if !nameRE.MatchString(sc.Name) {
		bad("name must match %s", nameRE)
	}
	r := sc.Route
	if !codeRE.MatchString(r.Code) {
		bad("route.code must match %s", codeRE)
	}
	if r.Direction != "to_school" && r.Direction != "from_school" {
		bad("route.direction must be to_school or from_school")
	}
	if r.SpeedKmh <= 0 || r.SpeedKmh > 80 {
		bad("route.speed_kmh must be in (0, 80]")
	}
	if r.DwellS < 0 || r.DwellS > 600 {
		bad("route.dwell_s must be in [0, 600]")
	}
	if sc.ReportS < 1 || sc.ReportS > 60 {
		bad("report_s must be in [1, 60]")
	}
	if len(r.Path) < 2 {
		bad("route.path needs at least two waypoints")
	}
	stops := map[string]bool{}
	for i, w := range r.Path {
		if w.At[0] < -90 || w.At[0] > 90 || w.At[1] < -180 || w.At[1] > 180 || (w.At[0] == 0 && w.At[1] == 0) {
			bad("route.path[%d]: bad coordinates", i)
		}
		if w.Detour && (w.Stop != "" || i == 0 || i == len(r.Path)-1) {
			bad("route.path[%d]: a detour point is neither a stop nor the path's first or last point", i)
		}
		if w.Stop == "" {
			continue
		}
		if stops[w.Stop] {
			bad("route.path[%d]: stop %q twice", i, w.Stop)
		}
		stops[w.Stop] = true
		if w.RadiusM < 20 || w.RadiusM > 300 {
			bad("route.path[%d]: radius_m must be in [20, 300]", i)
		}
	}
	if len(stops) == 0 {
		bad("route.path has no stop")
	}
	students := map[string]bool{}
	cards := map[string]bool{}
	for i, s := range sc.Students {
		if s.Name == "" || students[s.Name] {
			bad("students[%d]: name empty or repeated", i)
		}
		students[s.Name] = true
		if !cardRE.MatchString(s.Card) || cards[s.Card] {
			bad("students[%d]: card must be 8/14/20 uppercase hex digits, unique", i)
		}
		cards[s.Card] = true
		if !stops[s.Stop] {
			bad("students[%d]: unknown stop %q", i, s.Stop)
		}
		if s.Guardians < 1 || s.Guardians > 4 {
			bad("students[%d]: guardians must be 1–4", i)
		}
	}
	for i, a := range sc.Actions {
		if !stops[a.Stop] {
			bad("actions[%d]: unknown stop %q", i, a.Stop)
		}
		if a.OffsetS < 0 || a.OffsetS > r.DwellS {
			bad("actions[%d]: offset_s must be within the stop's dwell (0–%d)", i, r.DwellS)
		}
		n := 0
		if a.Tap != "" {
			n++
			if !students[a.Tap] {
				bad("actions[%d]: unknown student %q", i, a.Tap)
			}
		}
		if a.UID != "" {
			n++
			if !cardRE.MatchString(a.UID) || cards[a.UID] {
				bad("actions[%d]: uid must be a card UID no student holds", i)
			}
		}
		if a.SOS != "" {
			n++
			if len(a.SOS) > 16 {
				bad("actions[%d]: sos source longer than 16", i)
			}
		}
		if a.Door != "" {
			n++
			if !students[a.Door] || (a.Dir != "in" && a.Dir != "out") {
				bad("actions[%d]: door needs a known student and dir in or out", i)
			}
		} else if a.Dir != "" || a.Missed || a.Ghost {
			bad("actions[%d]: dir, missed and ghost only with door", i)
		}
		if a.Missed && a.Ghost {
			bad("actions[%d]: a door action is missed or ghost, not both", i)
		}
		if a.CrewPos {
			n++
			if a.At != nil && (a.At[0] < -90 || a.At[0] > 90 || a.At[1] < -180 || a.At[1] > 180 || (a.At[0] == 0 && a.At[1] == 0)) {
				bad("actions[%d]: bad crew_pos coordinates", i)
			}
		} else if a.At != nil {
			bad("actions[%d]: at only with crew_pos", i)
		}
		if n != 1 {
			bad("actions[%d]: exactly one of tap, uid, sos, door, crew_pos", i)
		}
		if sc.RevR && (a.Tap != "" || a.UID != "") {
			bad("actions[%d]: a Rev R unit takes no taps (door actions)", i)
		}
		if !sc.RevR && a.Door != "" {
			bad("actions[%d]: door actions need rev_r", i)
		}
		if sc.RevR && a.SOS != "" {
			bad("actions[%d]: a Rev R unit has no SOS button", i)
		}
		if a.ClearAfterS < 0 || (a.ClearAfterS > 0 && a.SOS == "") {
			bad("actions[%d]: clear_after_s only with sos", i)
		}
	}
	for i, f := range sc.Faults {
		if f.Kind != FaultPowerCut && f.Kind != FaultOffline {
			bad("faults[%d]: kind must be power_cut or offline", i)
		}
		if f.AtS < 1 || f.DurS < 1 {
			bad("faults[%d]: at_s and dur_s must be positive", i)
		}
	}
	if sc.Expect.Presence && !slices.ContainsFunc(sc.Faults, func(f Fault) bool { return f.Kind == FaultOffline }) {
		bad("expect.presence needs an offline fault")
	}
	if sc.RevR && (sc.UnitStart != nil || sc.Expect.Live || sc.Expect.Photos != 0) {
		bad("rev_r: no unit_start (no trip button), no live position, no photos")
	}
	if sc.AutoStart && sc.UnitStart != nil {
		bad("auto_start and unit_start cannot both be set")
	}
	for k, n := range sc.Expect.Events {
		if !kindRE.MatchString(k) || n < 0 {
			bad("expect.events: %q must be an event kind with a count ≥ 0", k)
		}
	}
	if us := sc.UnitStart; us != nil {
		if !stops[us.Stop] {
			bad("unit_start: unknown stop %q", us.Stop)
		}
		if us.OffsetS < 0 || us.OffsetS > r.DwellS {
			bad("unit_start: offset_s must be within the stop's dwell (0–%d)", r.DwellS)
		}
	}
	if te := sc.Expect.Trip; te != nil {
		for _, by := range []string{te.StartedBy, te.EndedBy} {
			switch by {
			case "driver_app", "unit", "auto", "admin":
			default:
				bad("expect.trip: started_by/ended_by must be driver_app, unit, auto or admin")
			}
		}
	}
	if by := sc.Expect.TripStartedBy; by != "" {
		switch by {
		case "driver_app", "unit", "auto", "admin":
		default:
			bad("expect.trip_started_by: must be driver_app, unit, auto or admin")
		}
	}
	for i, b := range sc.Expect.Boardings {
		if !students[b.Student] || (b.Kind != "board" && b.Kind != "alight") || (b.Stop != "" && !stops[b.Stop]) {
			bad("expect.boardings[%d]: unknown student/stop or kind not board/alight", i)
		}
		if sc.RevR != (b.Method != "") || (b.Method != "" && b.Method != "door" && b.Method != "scan") ||
			(b.Flagged && !sc.RevR) {
			bad("expect.boardings[%d]: method (door or scan) and flagged only, and method always, on rev_r", i)
		}
	}
	for k, rs := range sc.Expect.EventResults {
		if !kindRE.MatchString(k) {
			bad("expect.event_results: %q is not an event kind", k)
		}
		for r, n := range rs {
			if r == "" || n < 0 {
				bad("expect.event_results[%s]: %q must be a result with a count ≥ 0", k, r)
			}
		}
	}
	for k := range sc.Expect.TapResults {
		switch k {
		case "board", "alight", "duplicate", "unknown_card", "no_trip":
		default:
			bad("expect.tap_results: unknown result %q", k)
		}
	}
	return errors.Join(errs...)
}

// StopNames are the stops in driving order.
func (sc *Scenario) StopNames() []string {
	var out []string
	for _, w := range sc.Route.Path {
		if w.Stop != "" {
			out = append(out, w.Stop)
		}
	}
	return out
}

// StudentByName returns the named student.
func (sc *Scenario) StudentByName(name string) (Student, bool) {
	for _, s := range sc.Students {
		if s.Name == name {
			return s, true
		}
	}
	return Student{}, false
}

// HasCrewPos reports whether the scenario simulates any crew phone GPS fixes.
func (sc *Scenario) HasCrewPos() bool {
	return slices.ContainsFunc(sc.Actions, func(a Action) bool { return a.CrewPos })
}
