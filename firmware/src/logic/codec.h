// Protocol v1 codec for the Sumarg additions (docs/13 §3, §6): writes the TAP / SOS / SOS_CLEAR / TRIP_* telemetry
// events and the Rev R DOOR / SCAN / STOPPED / MOVING events (M8R.3), and reads the roster, tap and scan settings,
// school, routes (stop geofences, start, today's trip) and running trip from the retained config. Keys exactly as
// backend/platform/protocol/schemas; the host tests check the output against testdata/examples.
// Pure C++17, no heap: events are written with snprintf into the caller's buffer, the config is parsed by
// ArduinoJson into a caller-owned Arena (fixed capacity, docs/14 §10).
#pragma once
#include <cstddef>
#include <cstdint>

#include <ArduinoJson.h>

#include "boarding.h"

namespace sf {

// Bump allocator over a caller-owned buffer, for ArduinoJson. reset() between documents; never touches the heap.
class Arena : public ArduinoJson::Allocator {
public:
    Arena(void* buf, std::size_t cap) : buf_(static_cast<unsigned char*>(buf)), cap_(cap) {}
    void reset() { used_ = 0; last_ = nullptr; }
    std::size_t used() const { return used_; }

    void* allocate(std::size_t size) override;
    void deallocate(void*) override {}
    void* reallocate(void* ptr, std::size_t new_size) override;

private:
    unsigned char* buf_;
    std::size_t cap_;
    std::size_t used_ = 0;
    unsigned char* last_ = nullptr;   // last block handed out (grows in place)
};

// Card id as the protocol writes it: uppercase hex of a 4/7/10-byte UID or a 12/16-byte (96/128-bit) UHF EPC.
// out needs 2*len+1 bytes (33 for any).
bool uid_to_hex(const Uid& uid, char* out, std::size_t n);
// Strict: uppercase hex only, 8/14/20/24/32 digits.
bool uid_from_hex(const char* hex, Uid& out);

// Position attached to an event (absent without a fix).
struct EventFix {
    bool valid = false;
    double la = 0;
    double lo = 0;
};

// Each encoder writes one telemetry event object ({"s","t","k",["la","lo"],"d"}) and returns its length, or -1 if
// it does not fit in n bytes or an argument is out of the schema's range. trip 0 = none.
int encode_tap(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const EventFix& fix, const Uid& uid,
               TapResult r, std::uint32_t trip, bool photo);
// src: which button (≤ 16 chars of [a-z0-9_]), or nullptr to leave d out.
int encode_sos(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const EventFix& fix, const char* src);
// by: "key" or "cmd" (≤ 16 chars of [a-z0-9_]), or nullptr.
int encode_sos_clear(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const EventFix& fix,
                     const char* by);
enum class TripBy : std::uint8_t { None, Button, Command, Geofence };
// start = TRIP_START, else TRIP_END. trip must be ≥ 1.
int encode_trip(char* buf, std::size_t n, bool start, std::uint32_t seq, std::uint32_t t, const EventFix& fix,
                std::uint32_t trip, TripBy by);

// Rev R events (no fix: the unit has no GNSS, so these carry no la/lo). trip 0 = none (left out).

// DOOR: a card counted at the door while stopped; dir is the unit's hint. rssi = peak dBm (-127..0), or kNoRssi.
enum class DoorDir : std::uint8_t { In, Out };
constexpr std::int16_t kNoRssi = 1;
int encode_door(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const Uid& uid, DoorDir dir,
                std::uint32_t trip, std::int16_t rssi);

// SCAN reasons (d.why): after a stop, campus boarding, departure from campus, empty-bus, door-pod button.
enum class ScanWhy : std::uint8_t { Stop, Campus, Depart, Empty, Button };
constexpr std::size_t kMaxScanList = 128;   // SCAN.d.in / out maxItems

// One cabin scan's result as changes against scan prev (in = found now, not on prev; out = on prev, not found now).
// prev 0 = none: in is every card found (always so for Empty). found = cards found (≤ 255); emp follows from it.
struct ScanResult {
    std::uint32_t id = 0;      // ≥ 1, rising per unit
    ScanWhy why = ScanWhy::Stop;
    std::uint32_t prev = 0;
    const Uid* in = nullptr;
    std::size_t in_n = 0;
    const Uid* out = nullptr;
    std::size_t out_n = 0;
    std::uint16_t found = 0;
    std::uint32_t trip = 0;
};
// -1 also when the lists break the schema: over 128, a repeated card, out without prev, Empty with prev, or an in
// list longer than found. A full scan of 35 EPC cards needs ~1 KB.
int encode_scan(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const ScanResult& scan);

// STOPPED (stopped = true) / MOVING: the unit's own stopped/moving state (accelerometer + ignition).
int encode_motion(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, bool stopped, std::uint32_t trip);

// IGN_ON (on = true) / IGN_OFF: ignition line transition (no fix on Rev R). trip 0 = none (left out).
int encode_ignition(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, bool on, std::uint32_t trip);

// The result letter TAP.d.r carries for r.
char tap_result_code(TapResult r);

constexpr std::size_t kMaxNameBytes = sizeof(RosterEntry::short_name) - 1;   // 15 = config.roster name maxLength

enum class Frame : std::uint8_t { VGA, QVGA };

struct TapSettings {
    LedgerConfig ledger;   // dedupeS, minRideS
    bool photo = true;
    std::uint8_t jpeg_q = 12;
    Frame frame = Frame::VGA;
};

// config.scan (Rev R, docs/05 §3): absent keys keep these defaults.
constexpr std::size_t kMaxEmptyScans = 4;   // config.scan.emptyM maxItems
struct ScanSettings {
    std::uint8_t reads = 2;         // door reads within win_s that count a card
    std::uint8_t win_s = 3;
    std::int8_t strong_dbm = -55;   // one read at or above this counts
    std::uint16_t hold_s = 60;      // hold-off between two changes of one card
    std::uint16_t delay_s = 20;     // cabin scan this long after moving off
    std::uint8_t dur_s = 12;        // cabin scan length
    std::array<std::uint8_t, kMaxEmptyScans> empty_m{{2, 10}};   // empty-bus scans, minutes after ignition off
    std::uint8_t empty_count = 2;
    std::uint8_t pwr_door_dbm = 20;
    std::uint8_t pwr_cabin_dbm = 26;
};

constexpr std::size_t kMaxRoutes = 16;       // config.routes maxItems
constexpr std::size_t kMaxRouteStops = 64;   // config.routes[].geo maxItems
constexpr std::uint32_t kMaxId = 0x7fffffffU;   // every trip/route id the unit holds (docs/13 §6)

// One stop geofence of config.routes[].geo. float keeps ~1 m at Indian latitudes (radius ≥ 10 m).
struct RouteStop {
    float la = 0;
    float lo = 0;
    std::uint16_t radius_m = 0;
};

// config.routes[].dir: used by Rev R campus departure scans (docs/05 §3).
enum class RouteDir : std::uint8_t { Unknown, ToSchool, FromSchool };

// One config.routes[] entry: what the trip state machine needs (docs/14 §4). code is not kept.
struct RouteGeo {
    std::uint32_t id = 0;
    std::uint32_t trip = 0;        // routes[].trip: the trip the unit may start itself; 0 = none
    RouteDir dir = RouteDir::Unknown;
    std::int16_t start_min = -1;   // start as minutes after school-local midnight; -1 = absent
    std::uint8_t stop_count = 0;
    std::array<RouteStop, kMaxRouteStops> stops{};
};

// What the unit takes from config.v1 for taps and trips. Absent blocks keep these defaults; has_roster says whether
// the config carried a roster (absent = keep the one the unit has).
template <std::size_t N>
struct UnitConfig {
    std::uint32_t cfg_ver = 0;
    bool has_roster = false;
    std::uint32_t roster_ver = 0;
    std::array<RosterEntry, N> cards{};
    std::size_t card_count = 0;
    TapSettings tap;
    ScanSettings scan;
    std::int32_t speed_kmh = -1;   // school.speedKmh; -1 = absent
    std::uint32_t trip_id = 0;     // config.trip; 0 = no trip running
    std::uint32_t trip_route = 0;
    std::array<RouteGeo, kMaxRoutes> routes{};   // absent = none (the server leaves routes out when the bus has none)
    std::size_t route_count = 0;
};

enum class ConfigError : std::uint8_t {
    Ok,
    Json,          // not JSON, or the arena is too small
    Missing,       // v / cfgVer absent or not v1
    BadValue,      // a value outside the schema (uid, ranges, frame, trip, routes, scan)
    TooManyCards,  // more cards than this unit holds
};

// Parses json into out (only the keys above; everything else is skipped by a filter, so Previa Fleet blocks and
// routes[].code don't use arena). Set skip_route_geo = true on Rev R (ESP32-S3-MINI-1-N8, no PSRAM, ADR A35) to
// skip routes[].geo stop geofence arrays so 16 routes + 128 EPC cards fit inside REV_R_CONFIG_ARENA_BYTES.
// On error out is left partly written: decode into a scratch copy and swap on Ok.
// A UnitConfig is ~16 KB with its routes: keep it and its scratch copy static or in PSRAM, never on a task's stack.
// Duplicate uids are caught by Roster::load, which the caller runs on out.cards.
template <std::size_t N>
ConfigError decode_config(const char* json, std::size_t len, Arena& arena, UnitConfig<N>& out,
                          bool skip_route_geo = false);

// Copies name into dst (kMaxNameBytes + NUL), cut on a UTF-8 boundary. Returns false for an empty name.
bool copy_name(const char* name, char (&dst)[kMaxNameBytes + 1]);

}  // namespace sf

#include "codec_impl.h"
