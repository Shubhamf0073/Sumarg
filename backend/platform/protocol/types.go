package protocol

import "encoding/json"

// Telemetry is one telemetry batch (telemetry.v1.json).
type Telemetry struct {
	V    int      `json:"v"`
	DID  string   `json:"did"`
	FW   string   `json:"fw"`
	BT   int64    `json:"bt,omitempty"`
	Recs []Record `json:"recs"`
	Evs  []Event  `json:"evs,omitempty"`
}

// Record is one periodic sample. Pointers keep "absent" distinct from zero.
type Record struct {
	S  int64    `json:"s"`
	T  int64    `json:"t"`
	TQ *int     `json:"tq,omitempty"`
	La *float64 `json:"la,omitempty"`
	Lo *float64 `json:"lo,omitempty"`
	Sp *float64 `json:"sp,omitempty"`
	Hd *int     `json:"hd,omitempty"`
	Al *float64 `json:"al,omitempty"`
	Sa *int     `json:"sa,omitempty"`
	Hp *float64 `json:"hp,omitempty"`
	Ig *int     `json:"ig,omitempty"`
	Mv *int     `json:"mv,omitempty"`
	W  *int     `json:"w,omitempty"`
	Fu *int     `json:"fu,omitempty"`
	Vi *int     `json:"vi,omitempty"`
	Vb *int     `json:"vb,omitempty"`
	Dm *int     `json:"dm,omitempty"`
	Tl *float64 `json:"tl,omitempty"`
	Cq *int     `json:"cq,omitempty"`
}

// Event is an edge event; D holds kind-specific details (see DumpDetail).
type Event struct {
	S  int64           `json:"s"`
	T  int64           `json:"t"`
	K  string          `json:"k"`
	La *float64        `json:"la,omitempty"`
	Lo *float64        `json:"lo,omitempty"`
	D  json.RawMessage `json:"d,omitempty"`
}

// DumpDetail is Event.D for k = "DUMP". Fx entries are [dt_ms after T0, la, lo, hdop, sats].
// Integer fields may arrive as 41.0 (valid JSON Schema integers), which encoding/json refuses for
// int: consumers that must not fail on such payloads decode the numbers as float64 (docs/06 §3).
type DumpDetail struct {
	DurS    *int         `json:"dur_s,omitempty"`
	TiltMax *float64     `json:"tilt_max,omitempty"`
	WBefore *int         `json:"w_before,omitempty"`
	WAfter  *int         `json:"w_after,omitempty"`
	Src     string       `json:"src,omitempty"`
	T0      *int64       `json:"t0,omitempty"`
	Fx      [][5]float64 `json:"fx,omitempty"`
}

// Sumarg event kinds (Event.K) and their details.
const (
	KindTap       = "TAP"
	KindSOS       = "SOS"
	KindSOSClear  = "SOS_CLEAR"
	KindTripStart = "TRIP_START"
	KindTripEnd   = "TRIP_END"
)

// Previa Fleet event kinds ingest acts on (M4.3a, docs/05 §4); the others are stored only.
const (
	KindPowerCut     = "POWER_CUT"
	KindPowerRestore = "POWER_RESTORE"
	KindTamper       = "TAMPER"
)

// SchoolKinds are the event kinds ingest must store (taps, SOS, trip boundaries); a batch holding one is never
// acknowledged without storing it (invariant 5).
var SchoolKinds = []string{KindTap, KindSOS, KindSOSClear, KindTripStart, KindTripEnd}

// TAP results (TapDetail.R): the unit's decision, a hint — the server decides board/alight.
const (
	TapBoard     = "B"
	TapAlight    = "A"
	TapDuplicate = "D"
	TapUnknown   = "U"
	TapNoTrip    = "N"
)

// TapDetail is Event.D for k = "TAP". Ph = 1: a JPEG follows on photo/{Event.S}.
type TapDetail struct {
	UID  string `json:"uid"`
	R    string `json:"r"`
	Trip *int64 `json:"trip,omitempty"`
	Ph   *int   `json:"ph,omitempty"`
}

// SOSDetail is Event.D for k = "SOS".
type SOSDetail struct {
	Src string `json:"src,omitempty"`
}

// SOSClearDetail is Event.D for k = "SOS_CLEAR".
type SOSClearDetail struct {
	By string `json:"by,omitempty"`
}

// TripDetail is Event.D for k = "TRIP_START" / "TRIP_END".
type TripDetail struct {
	Trip int64  `json:"trip"`
	By   string `json:"by,omitempty"`
}

// Status is the retained birth/health/LWT message (status.v1.json).
type Status struct {
	V      int           `json:"v"`
	Online bool          `json:"online"`
	DID    string        `json:"did,omitempty"`
	FW     string        `json:"fw,omitempty"`
	HW     string        `json:"hw,omitempty"`
	IMEI   string        `json:"imei,omitempty"`
	ICCID  string        `json:"iccid,omitempty"`
	CfgVer *int          `json:"cfgVer,omitempty"`
	Boot   *int64        `json:"boot,omitempty"`
	Reset  string        `json:"reset,omitempty"`
	CSQ    *int          `json:"csq,omitempty"`
	Op     string        `json:"op,omitempty"`
	RAT    string        `json:"rat,omitempty"`
	SD     *StatusSD     `json:"sd,omitempty"`
	GPS    *StatusGPS    `json:"gps,omitempty"`
	VB     *int          `json:"vb,omitempty"`
	VI     *int          `json:"vi,omitempty"`
	DIP    string        `json:"dip,omitempty"`
	Rdr    *StatusOK     `json:"rdr,omitempty"`
	Cam    *StatusOK     `json:"cam,omitempty"`
	Roster *StatusRoster `json:"roster,omitempty"`
	Trip   *int64        `json:"trip,omitempty"`
}

// StatusOK is Status.Rdr / Status.Cam: a peripheral's health.
type StatusOK struct {
	OK bool `json:"ok"`
}

// StatusRoster is Status.Roster: the roster version the unit holds and its card count.
type StatusRoster struct {
	Ver int `json:"ver"`
	N   int `json:"n"`
}

// StatusSD is Status.SD.
type StatusSD struct {
	OK      bool `json:"ok"`
	FreeMB  int  `json:"freeMb"`
	Backlog int  `json:"backlog"`
}

// StatusGPS is Status.GPS.
type StatusGPS struct {
	Fix  int `json:"fix"`
	Sats int `json:"sats"`
}

// Ack is a device's reply to a command or config (ack.v1.json).
type Ack struct {
	V   int             `json:"v"`
	ID  string          `json:"id"`
	OK  bool            `json:"ok"`
	T   int64           `json:"t"`
	Err string          `json:"err,omitempty"`
	R   json.RawMessage `json:"r,omitempty"`
}

// Config is the retained full device configuration (config.v1.json). Sub-objects whose shape is
// device-specific are kept raw; Dump and Broker are typed because cloud code builds them.
type Config struct {
	V      int             `json:"v"`
	CfgVer int             `json:"cfgVer"`
	TK     string          `json:"tk"`
	Report json.RawMessage `json:"report"`
	Motion json.RawMessage `json:"motion,omitempty"`
	Inputs json.RawMessage `json:"inputs,omitempty"`
	IMU    json.RawMessage `json:"imu,omitempty"`
	Weight json.RawMessage `json:"weight,omitempty"`
	Speed  json.RawMessage `json:"speed,omitempty"`
	Buzzer json.RawMessage `json:"buzzer,omitempty"`
	FW     json.RawMessage `json:"fw,omitempty"`
	Dump   *ConfigDump     `json:"dump,omitempty"`
	Broker *ConfigBroker   `json:"broker,omitempty"`
	School *ConfigSchool   `json:"school,omitempty"`
	Routes []ConfigRoute   `json:"routes,omitempty"`
	Roster *ConfigRoster   `json:"roster,omitempty"`
	Tap    *ConfigTap      `json:"tap,omitempty"`
	Trip   *ConfigTrip     `json:"trip,omitempty"`
}

// ConfigSchool is Config.School.
type ConfigSchool struct {
	TZ       string `json:"tz,omitempty"`
	SpeedKmh *int   `json:"speedKmh,omitempty"`
}

// ConfigRoute is one of Config.Routes. Geo holds the stops in order as [la, lo, radius m].
type ConfigRoute struct {
	ID    int64  `json:"id"`
	Code  string `json:"code,omitempty"`
	Dir   string `json:"dir,omitempty"`
	Start string `json:"start,omitempty"`
	// Trip is the route's trip the unit may start itself (button/geofence): running on the route, else today's
	// scheduled one; 0 = none (M4.2b, additive).
	Trip int64        `json:"trip,omitempty"`
	Geo  [][3]float64 `json:"geo,omitempty"`
}

// MaxRosterCards is config.roster.cards' maxItems (the unit's MAX_ROSTER, docs/14 §5).
const MaxRosterCards = 128

// MaxRosterNameLen is the longest first name the schema accepts; the unit keeps at most this many bytes.
const MaxRosterNameLen = 15

// ConfigRoster is Config.Roster: card uid + first name only (docs/07 §3), each card as [uid, name].
type ConfigRoster struct {
	Ver   int64       `json:"ver"`
	Cards [][2]string `json:"cards"`
}

// ConfigTap is Config.Tap.
type ConfigTap struct {
	DedupeS  *int   `json:"dedupeS,omitempty"`
	MinRideS *int   `json:"minRideS,omitempty"`
	Photo    *bool  `json:"photo,omitempty"`
	JpegQ    *int   `json:"jpegQ,omitempty"`
	Frame    string `json:"frame,omitempty"`
}

// ConfigTrip is Config.Trip: the trip running now (absent = none).
type ConfigTrip struct {
	ID    int64 `json:"id"`
	Route int64 `json:"route"`
}

// ConfigDump is Config.Dump. FixHz defaults to DefaultDumpFixHz when absent.
type ConfigDump struct {
	FixHz *int `json:"fixHz,omitempty"`
}

// DefaultDumpFixHz is the schema default for config.dump.fixHz.
const DefaultDumpFixHz = 2

// ConfigBroker is Config.Broker: the broker for the device's next connection (always TLS).
type ConfigBroker struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Sumarg command types (Command.Type) and their payloads.
const (
	CmdTripStart = "TRIP_START"
	CmdTripEnd   = "TRIP_END"
	CmdSOSClear  = "SOS_CLEAR"
)

// TripStartParams is Command.P for TRIP_START (both required); TRIP_END carries only Trip.
type TripStartParams struct {
	Trip  int64 `json:"trip"`
	Route int64 `json:"route"`
}

// Command is a one-shot cloud -> device command (command.v1.json).
type Command struct {
	V    int             `json:"v"`
	ID   string          `json:"id"`
	Type string          `json:"type"`
	Exp  int64           `json:"exp,omitempty"`
	P    json.RawMessage `json:"p,omitempty"`
}
