// Package device is the virtual SB unit: it turns a scenario's timeline into the exact MQTT operations the firmware
// would make (docs/13, docs/14): one seq for records and events, batches of 6 records or 60 s while moving or at once
// on a priority event, a photo after the batch holding its TAP, a journal that keeps everything while the signal is
// lost and replays it in seq order after the reconnect. No I/O: the publisher sends the operations.
package device

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/motion"
	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/scenario"
)

// Firmware and hardware the virtual unit reports.
const (
	FW = "0.1.0-sim"
	HW = "sim"
)

// OpKind is what the publisher does.
type OpKind int

// Operations.
const (
	OpPublish   OpKind = iota // publish Payload on the unit's Channel topic (QoS 1, wait for the PUBACK)
	OpDrop                    // lose the signal: close the connection without DISCONNECT (the broker sends the LWT)
	OpReconnect               // signal back: connect, publish the birth (Payload), subscribe config + cmd
	OpCrewPos                 // driver phone GPS fix into trip_crew_positions (M8R.30 / M8R.29)
)

// CrewFix is the payload of an OpCrewPos operation.
type CrewFix struct {
	At        time.Time `json:"at"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	AccuracyM float32   `json:"accuracy_m"`
}

// Op is one operation, AtS seconds into the run.
type Op struct {
	Kind    OpKind
	AtS     float64
	Channel string // telemetry, status, photo/{seq}
	Payload []byte
	Retain  bool
}

// Config is what the unit uses from its retained config.v1 (docs/13 §6).
type Config struct {
	TK        string
	CfgVer    int
	Trip      int64 // 0 = no trip running
	StartTrip int64 // the trip the unit starts itself at the scenario's unit_start (Trip is 0 until then)
	Route     int64
	// RouteTrips is config.routes[].trip by route id: the trip the unit may start itself on each route (M4.2b).
	RouteTrips map[int64]int64
	Roster     map[string]string // card uid → first name
	RosterVer  int64
	DedupeS    int
	MinRideS   int
	Photo      bool
	// RevR: a Rev R unit (scenario rev_r): its birth has reader antennas and modem health, no GPS or camera.
	RevR bool
}

// Defaults the firmware uses when config.tap leaves a value out (docs/14 §5).
const (
	defaultDedupeS  = 10
	defaultMinRideS = 90
)

// ConfigFrom reads the parts the unit uses.
func ConfigFrom(c protocol.Config) Config {
	out := Config{TK: c.TK, CfgVer: c.CfgVer, Roster: map[string]string{}, DedupeS: defaultDedupeS,
		MinRideS: defaultMinRideS, Photo: true}
	if c.Trip != nil {
		out.Trip, out.Route = c.Trip.ID, c.Trip.Route
	}
	for _, r := range c.Routes {
		if r.Trip != 0 {
			if out.RouteTrips == nil {
				out.RouteTrips = map[int64]int64{}
			}
			out.RouteTrips[r.ID] = r.Trip
		}
	}
	if c.Roster != nil {
		out.RosterVer = c.Roster.Ver
		for _, card := range c.Roster.Cards {
			out.Roster[card[0]] = card[1]
		}
	}
	if c.Tap != nil {
		if c.Tap.DedupeS != nil {
			out.DedupeS = *c.Tap.DedupeS
		}
		if c.Tap.MinRideS != nil {
			out.MinRideS = *c.Tap.MinRideS
		}
		if c.Tap.Photo != nil {
			out.Photo = *c.Tap.Photo
		}
	}
	return out
}

// Result is a run's operations and what they hold.
type Result struct {
	Ops               []Op
	FirstSeq, LastSeq int64
	Records, Events   int
	Taps, Photos      int
	LastFix           protocol.Record
}

// Batching (docs/13 §3).
const (
	batchRecords = 6
	batchMovingS = 60
)

// priority events are sent at once.
var priority = map[string]bool{protocol.KindTap: true, protocol.KindSOS: true, protocol.KindSOSClear: true,
	protocol.KindTripStart: true, protocol.KindTripEnd: true, "POWER_CUT": true, "POWER_RESTORE": true,
	protocol.KindDoor: true, protocol.KindScan: true}

// Rev R timing (config.scan defaults, docs/13 §6).
const (
	scanDelayS = 20
	emptyScan1 = 120
	emptyScan2 = 600
)

// EmptyScansS is how long after the route a Rev R run goes on (its last empty-bus scan).
const EmptyScansS = emptyScan2

// item is one thing on the timeline.
type item struct {
	atS     float64
	order   int // ties: events, fix, reconnect, trip end
	fix     bool
	kind    string // event kind, or "drop" / "reconnect"
	scanWhy string // SCAN d.why override (camp, dep, stop, empty)
	act     scenario.Action
}

type unit struct {
	uid     string
	cfg     Config
	start   time.Time
	plan    *motion.Plan
	seq     int64
	online  bool
	recs    []protocol.Record
	evs     []protocol.Event
	photos  []int64 // seqs of this batch's taps that send a photo
	firstAt float64
	backlog []Op
	res     Result
	cut     bool
	// tap state per card: last tap and last board/alight (seconds into the run)
	lastTap    map[string]float64
	lastChange map[string]float64
	boarded    map[string]bool
	// Rev R: cards inside (from door events) and the previous cabin scan
	inside   map[string]bool
	scanID   int64
	lastScan map[string]bool // nil = no scan yet
}

// Run plays sc for the unit uid with its config, the run starting at start; the first record or event gets firstSeq.
// Every telemetry and status payload is checked against the v1 schema.
func Run(sc *scenario.Scenario, plan *motion.Plan, uid string, cfg Config, start time.Time, firstSeq int64) (Result, error) {
	cfg.RevR = sc.RevR
	u := &unit{uid: uid, cfg: cfg, start: start, plan: plan, seq: firstSeq - 1, online: true,
		lastTap: map[string]float64{}, lastChange: map[string]float64{}, boarded: map[string]bool{},
		inside: map[string]bool{}}
	u.res.FirstSeq = firstSeq
	end := plan.DurationS()
	for _, it := range timeline(sc, plan, cfg) {
		if err := u.step(sc, it); err != nil {
			return Result{}, err
		}
		end = math.Max(end, it.atS)
	}
	if err := u.flush(end); err != nil {
		return Result{}, err
	}
	if !u.online { // the run ends while offline: the signal comes back at the end
		if err := u.reconnect(end); err != nil {
			return Result{}, err
		}
	}
	u.res.LastSeq = u.seq
	return u.res, nil
}

func timeline(sc *scenario.Scenario, plan *motion.Plan, cfg Config) []item {
	total := plan.DurationS()
	// The trip comes from the retained config (started on the server), so the unit sends no TRIP_START of its own —
	// unless the scenario has the unit start it (unit_start: TRIP_START by "btn"); the driver ends it at the unit
	// (TRIP_END by "btn") when the bus reaches the end of the route.
	var items []item
	for t := 0.0; t <= total; t += float64(sc.ReportS) {
		items = append(items, item{atS: t, order: 2, fix: true})
	}
	for _, a := range sc.Actions {
		w, _ := plan.Stop(a.Stop)
		at := w.ArriveS + float64(a.OffsetS)
		switch {
		case a.CrewPos:
			items = append(items, item{atS: at, order: 2, kind: "crew_pos", act: a})
		case a.Door != "":
			items = append(items, item{atS: at, order: 1, kind: protocol.KindDoor, act: a})
		case a.SOS != "":
			items = append(items, item{atS: at, order: 1, kind: protocol.KindSOS, act: a})
			if a.ClearAfterS > 0 {
				items = append(items, item{atS: at + float64(a.ClearAfterS), order: 1, kind: protocol.KindSOSClear})
			}
		default:
			items = append(items, item{atS: at, order: 1, kind: protocol.KindTap, act: a})
		}
	}
	for _, f := range sc.Faults {
		from, to := float64(f.AtS), math.Min(float64(f.AtS+f.DurS), total)
		switch f.Kind {
		case scenario.FaultPowerCut:
			items = append(items, item{atS: from, order: 1, kind: "POWER_CUT"},
				item{atS: to, order: 1, kind: "POWER_RESTORE"})
		case scenario.FaultOffline:
			items = append(items, item{atS: from, order: 1, kind: "drop"}, item{atS: to, order: 3, kind: "reconnect"})
		}
	}
	if sc.RevR { // stopped/moving, a cabin scan after each stop, empty-bus scans after the route
		names := sc.StopNames()
		fromSchool := sc.Route.Direction == "from_school"
		for i, n := range names {
			w, _ := plan.Stop(n)
			items = append(items, item{atS: w.ArriveS, order: 0, kind: protocol.KindStopped})
			if fromSchool && i == 0 {
				// Two campus scans while loading at the campus before moving off (M8R.13/M8R.14, docs/05 §3).
				for _, dt := range []float64{scanDelayS, 2 * scanDelayS} {
					if w.ArriveS+dt < w.DepartS {
						items = append(items, item{atS: w.ArriveS + dt, order: 1, kind: protocol.KindScan,
							scanWhy: protocol.ScanCampus, act: scenario.Action{Stop: n}})
					}
				}
			}
			if i < len(names)-1 || w.DepartS < total {
				why := protocol.ScanStop
				if fromSchool && i == 0 {
					why = protocol.ScanDepart
				}
				items = append(items, item{atS: w.DepartS, order: 1, kind: protocol.KindMoving},
					item{atS: math.Min(w.DepartS+scanDelayS, total), order: 1, kind: protocol.KindScan,
						scanWhy: why, act: scenario.Action{Stop: n}})
			}
		}
		items = append(items, item{atS: total, order: 5, kind: "IGN_OFF"},
			item{atS: total + emptyScan1, order: 1, kind: protocol.KindScan, scanWhy: protocol.ScanEmpty,
				act: scenario.Action{Stop: "empty"}},
			item{atS: total + emptyScan2, order: 1, kind: protocol.KindScan, scanWhy: protocol.ScanEmpty,
				act: scenario.Action{Stop: "empty"}})
	}
	if us := sc.UnitStart; us != nil && cfg.StartTrip != 0 { // before a tap at the same moment
		w, _ := plan.Stop(us.Stop)
		items = append(items, item{atS: w.ArriveS + float64(us.OffsetS), order: 0, kind: protocol.KindTripStart})
	}
	if !sc.RevR && (cfg.Trip != 0 || cfg.StartTrip != 0) { // a Rev R unit has no trip button (the app ends it)
		items = append(items, item{atS: total, order: 4, kind: protocol.KindTripEnd})
	}
	slices.SortStableFunc(items, func(a, b item) int {
		if a.atS != b.atS {
			if a.atS < b.atS {
				return -1
			}
			return 1
		}
		return a.order - b.order
	})
	return items
}

func (u *unit) step(sc *scenario.Scenario, it item) error {
	switch {
	case it.fix:
		return u.fix(it.atS)
	case it.kind == "drop":
		if err := u.flush(it.atS); err != nil {
			return err
		}
		u.online = false
		u.res.Ops = append(u.res.Ops, Op{Kind: OpDrop, AtS: it.atS})
		return nil
	case it.kind == "reconnect":
		return u.reconnect(it.atS)
	case it.kind == protocol.KindTap:
		return u.tap(sc, it)
	case it.kind == protocol.KindDoor:
		return u.door(sc, it)
	case it.kind == protocol.KindScan:
		return u.scan(it)
	case it.kind == "crew_pos":
		return u.crewPos(it)
	}
	var d any
	switch it.kind {
	case protocol.KindTripStart:
		u.cfg.Trip = u.cfg.StartTrip // taps from now on carry it
		d = protocol.TripDetail{Trip: u.cfg.Trip, By: "btn"}
	case protocol.KindTripEnd:
		d = protocol.TripDetail{Trip: u.cfg.Trip, By: "btn"}
	case protocol.KindSOS:
		d = protocol.SOSDetail{Src: it.act.SOS}
	case protocol.KindSOSClear:
		d = protocol.SOSClearDetail{By: "key"}
	case protocol.KindStopped, protocol.KindMoving:
		if u.cfg.Trip != 0 {
			d = protocol.MotionDetail{Trip: ptr(u.cfg.Trip)}
		}
	case "POWER_CUT":
		u.cut = true
	case "POWER_RESTORE":
		u.cut = false
	}
	_, err := u.event(it.atS, it.kind, d)
	return err
}

func (u *unit) at(s float64) int64 { return u.start.Add(motion.Seconds(s)).Unix() }

func (u *unit) nextSeq() int64 {
	u.seq++
	return u.seq
}

func round6(v float64) *float64 {
	r := math.Round(v*1e6) / 1e6
	return &r
}

func ptr[T any](v T) *T { return &v }

func (u *unit) fix(s float64) error {
	m := u.plan.At(s)
	mv := 0
	if m.Moving {
		mv = 1
	}
	vi := 25300 // 24 V bus supply, mV
	if u.cut {
		vi = 0
	}
	rec := protocol.Record{S: u.nextSeq(), T: u.at(s), La: round6(m.Lat), Lo: round6(m.Lon),
		Sp: ptr(math.Round(m.SpeedKmh*10) / 10), Hd: ptr(m.HeadingDeg), Sa: ptr(11), Hp: ptr(0.8), Ig: ptr(1),
		Mv: ptr(mv), Vi: ptr(vi), Vb: ptr(8100), Cq: ptr(20)}
	if u.cfg.RevR { // no GNSS: network time, no position
		rec = protocol.Record{S: rec.S, T: rec.T, TQ: ptr(1), Ig: ptr(1), Mv: ptr(mv), Vi: ptr(vi), Vb: ptr(4100),
			Cq: ptr(18)}
	}
	if len(u.recs) == 0 {
		u.firstAt = s
	}
	u.recs = append(u.recs, rec)
	u.res.Records++
	u.res.LastFix = rec
	if len(u.recs) >= batchRecords || (m.Moving && s-u.firstAt >= batchMovingS) {
		return u.flush(s)
	}
	return nil
}

func (u *unit) event(s float64, kind string, d any) (int64, error) {
	m := u.plan.At(s)
	ev := protocol.Event{S: u.nextSeq(), T: u.at(s), K: kind, La: round6(m.Lat), Lo: round6(m.Lon)}
	if u.cfg.RevR {
		ev.La, ev.Lo = nil, nil
	}
	if d != nil {
		b, err := json.Marshal(d)
		if err != nil {
			return 0, fmt.Errorf("device: %w", err)
		}
		ev.D = b
	}
	u.evs = append(u.evs, ev)
	u.res.Events++
	if priority[kind] {
		return ev.S, u.flush(s)
	}
	return ev.S, nil
}

// tap: the unit's local decision is only a hint (the server decides, docs/05 §3).
func (u *unit) tap(sc *scenario.Scenario, it item) error {
	uid := it.act.UID
	if it.act.Tap != "" {
		st, _ := sc.StudentByName(it.act.Tap)
		uid = st.Card
	}
	r := u.decide(uid, it.atS)
	d := protocol.TapDetail{UID: uid, R: r, Ph: ptr(0)}
	if r != protocol.TapNoTrip {
		d.Trip = ptr(u.cfg.Trip)
	}
	photo := u.cfg.Photo && it.act.WantsPhoto()
	if photo {
		d.Ph = ptr(1)
	}
	u.res.Taps++
	// The photo goes after the batch that holds the TAP: remember its seq before the flush.
	seq := u.seq + 1
	if photo {
		u.photos = append(u.photos, seq)
	}
	_, err := u.event(it.atS, protocol.KindTap, d)
	return err
}

// door: a Rev R door event; the unit's direction is a hint (the server decides, docs/05 §3).
func (u *unit) door(sc *scenario.Scenario, it item) error {
	st, _ := sc.StudentByName(it.act.Door)
	d := protocol.DoorDetail{UID: st.Card, R: protocol.DoorIn, Rs: ptr(-50)}
	if it.act.Dir == "out" {
		d.R = protocol.DoorOut
	}
	if !it.act.Ghost { // a ghost read: someone else moved at the door, the card stays where it was
		u.inside[st.Card] = d.R == protocol.DoorIn
	}
	if it.act.Missed { // the child moved but the door didn't count them: only the cabin scans can tell
		return nil
	}
	if u.cfg.Trip != 0 {
		d.Trip = ptr(u.cfg.Trip)
	}
	_, err := u.event(it.atS, protocol.KindDoor, d)
	return err
}

// scan: a Rev R cabin scan finds the cards inside; after a stop it sends the changes since the previous scan, an
// empty-bus scan (act.Stop "empty") the full list.
func (u *unit) scan(it item) error {
	found := map[string]bool{}
	for c, in := range u.inside {
		if in {
			found[c] = true
		}
	}
	u.scanID++
	why := it.scanWhy
	if why == "" {
		why = protocol.ScanStop
		if it.act.Stop == "empty" {
			why = protocol.ScanEmpty
		}
	}
	d := protocol.ScanDetail{ID: u.scanID, Why: why, N: len(found), Emp: ptr(0)} // empty lists left out
	if len(found) == 0 {
		d.Emp = ptr(1)
	}
	if d.Why != protocol.ScanEmpty && u.lastScan != nil {
		d.Pv = ptr(u.scanID - 1)
		for c := range u.lastScan {
			if !found[c] {
				d.Out = append(d.Out, c)
			}
		}
	}
	for c := range found {
		if d.Pv == nil || !u.lastScan[c] {
			d.In = append(d.In, c)
		}
	}
	slices.Sort(d.In)
	slices.Sort(d.Out)
	if u.cfg.Trip != 0 && d.Why != protocol.ScanEmpty {
		d.Trip = ptr(u.cfg.Trip)
	}
	u.lastScan = found
	_, err := u.event(it.atS, protocol.KindScan, d)
	return err
}

func (u *unit) crewPos(it item) error {
	m := u.plan.At(it.atS)
	lat, lon := m.Lat, m.Lon
	if it.act.At != nil {
		lat, lon = it.act.At[0], it.act.At[1]
	}
	b, err := json.Marshal(CrewFix{
		At:        u.start.Add(motion.Seconds(it.atS)),
		Lat:       *round6(lat),
		Lon:       *round6(lon),
		AccuracyM: 10,
	})
	if err != nil {
		return fmt.Errorf("device: crew_pos: %w", err)
	}
	u.res.Ops = append(u.res.Ops, Op{Kind: OpCrewPos, AtS: it.atS, Channel: "phone", Payload: b})
	return nil
}

func (u *unit) decide(uid string, s float64) string {
	if u.cfg.Trip == 0 {
		return protocol.TapNoTrip
	}
	if _, ok := u.cfg.Roster[uid]; !ok {
		return protocol.TapUnknown
	}
	last, seen := u.lastTap[uid]
	u.lastTap[uid] = s
	if seen && s-last < float64(u.cfg.DedupeS) {
		return protocol.TapDuplicate
	}
	if ch, ok := u.lastChange[uid]; ok && s-ch < float64(u.cfg.MinRideS) {
		return protocol.TapDuplicate
	}
	u.lastChange[uid] = s
	u.boarded[uid] = !u.boarded[uid]
	if u.boarded[uid] {
		return protocol.TapBoard
	}
	return protocol.TapAlight
}

func (u *unit) flush(s float64) error {
	if len(u.recs) == 0 && len(u.evs) == 0 {
		return nil
	}
	tel := protocol.Telemetry{V: 1, DID: u.uid, FW: FW, BT: u.at(s), Recs: u.recs, Evs: u.evs}
	if tel.Recs == nil {
		tel.Recs = []protocol.Record{}
	}
	b, err := json.Marshal(tel)
	if err != nil {
		return fmt.Errorf("device: %w", err)
	}
	if err := protocol.Validate("telemetry", b); err != nil {
		return fmt.Errorf("device: telemetry at %.0f s: %w", s, err)
	}
	u.send(Op{Kind: OpPublish, AtS: s, Channel: "telemetry", Payload: b})
	for _, seq := range u.photos {
		u.send(Op{Kind: OpPublish, AtS: s, Channel: fmt.Sprintf("photo/%d", seq), Payload: JPEG(seq)})
		u.res.Photos++
	}
	u.recs, u.evs, u.photos = nil, nil, nil
	return nil
}

// send publishes now, or keeps the operation in the journal while the signal is lost.
func (u *unit) send(op Op) {
	if u.online {
		u.res.Ops = append(u.res.Ops, op)
		return
	}
	u.backlog = append(u.backlog, op)
}

func (u *unit) reconnect(s float64) error {
	birth, err := Birth(u.uid, u.cfg, u.start.Unix(), len(u.backlog))
	if err != nil {
		return err
	}
	u.online = true
	u.res.Ops = append(u.res.Ops, Op{Kind: OpReconnect, AtS: s, Channel: "status", Payload: birth, Retain: true})
	u.res.Ops = append(u.res.Ops, u.backlog...) // the journal, in seq order
	u.backlog = nil
	return nil
}

// Birth is the unit's status message after each connect (docs/13 §4).
func Birth(uid string, cfg Config, boot int64, backlog int) ([]byte, error) {
	st := protocol.Status{V: 1, Online: true, DID: uid, FW: FW, HW: HW, CfgVer: ptr(cfg.CfgVer), Boot: ptr(boot),
		Reset: "POWERON", CSQ: ptr(20), RAT: "LTE", SD: &protocol.StatusSD{OK: true, FreeMB: 7300, Backlog: backlog},
		GPS: &protocol.StatusGPS{Fix: 3, Sats: 11}, VB: ptr(8100), VI: ptr(25300), Rdr: &protocol.StatusReader{OK: true},
		Cam: &protocol.StatusOK{OK: true}, Roster: &protocol.StatusRoster{Ver: int(cfg.RosterVer), N: len(cfg.Roster)}}
	if cfg.RevR { // no GNSS, no camera: reader antennas and modem health instead (docs/13 §4)
		st.GPS, st.Cam, st.VB = nil, nil, ptr(4100)
		st.Rdr = &protocol.StatusReader{OK: true, Ant: "1111"}
		st.Mdm = &protocol.StatusModem{OK: true, Rst: ptr(0)}
	}
	if cfg.Trip != 0 {
		st.Trip = ptr(cfg.Trip)
	}
	b, err := json.Marshal(st)
	if err != nil {
		return nil, fmt.Errorf("device: %w", err)
	}
	if err := protocol.Validate("status", b); err != nil {
		return nil, fmt.Errorf("device: birth: %w", err)
	}
	return b, nil
}

// JPEG is a small synthetic JPEG for the tap with this seq (SOI, APP0, filler, EOI; ingest checks the markers and
// the size only).
func JPEG(seq int64) []byte {
	var b bytes.Buffer
	b.Write([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00})
	fill := fmt.Sprintf("sumarg-sim-photo-%d|", seq)
	for b.Len() < 1500 {
		b.WriteString(fill)
	}
	b.Write([]byte{0xFF, 0xD9})
	return b.Bytes()
}
