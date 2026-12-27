// Host tests for the protocol codec (docs/13 §3, §6): the events the unit writes match the backend's examples, and
// the config the server builds decodes. Run: pio test -e native
#include <unity.h>

#include <cstdio>
#include <cstring>
#include <limits>
#include <string>

#include "../../include/build_config.h"
#include "../../src/logic/codec.h"

using namespace sf;

#ifndef PROTOCOL_EXAMPLES
#error "PROTOCOL_EXAMPLES must point at backend/platform/protocol/testdata/examples (platformio.ini)"
#endif

alignas(std::max_align_t) static unsigned char g_arena[CONFIG_ARENA_BYTES];
static Arena arena(g_arena, sizeof g_arena);

static std::string read_example(const char* name) {
    std::string path = std::string(PROTOCOL_EXAMPLES) + "/" + name;
    std::FILE* f = std::fopen(path.c_str(), "rb");
    if (f == nullptr) TEST_FAIL_MESSAGE(path.c_str());
    std::string s;
    char buf[1024];
    for (std::size_t n; (n = std::fread(buf, 1, sizeof buf, f)) > 0;) s.append(buf, n);
    std::fclose(f);
    return s;
}

// Re-serialises JSON through ArduinoJson so number formatting (23.040210 vs 23.04021) and spacing don't matter;
// key order does, and the encoders follow the schema's order.
static std::string canon(ArduinoJson::JsonVariantConst v) {
    std::string out;
    ArduinoJson::serializeJson(v, out);
    return out;
}

static std::string canon_text(const char* json) {
    ArduinoJson::JsonDocument doc;
    TEST_ASSERT_TRUE(ArduinoJson::deserializeJson(doc, json) == ArduinoJson::DeserializationError::Ok);
    return canon(doc.as<ArduinoJson::JsonVariantConst>());
}

// Asserts that the encoded event equals evs[i] of an example batch.
static void assert_event(const char* example, std::size_t i, const char* encoded) {
    std::string src = read_example(example);
    ArduinoJson::JsonDocument doc;
    TEST_ASSERT_TRUE(ArduinoJson::deserializeJson(doc, src) == ArduinoJson::DeserializationError::Ok);
    TEST_ASSERT_EQUAL_STRING(canon(doc["evs"][i]).c_str(), canon_text(encoded).c_str());
}

static Uid uid_of(const char* hex) {
    Uid u;
    TEST_ASSERT_TRUE(uid_from_hex(hex, u));
    return u;
}

void setUp() {}
void tearDown() {}

static void test_uid_hex() {
    const char* ok[] = {"0A1B2C3D", "04A1B2C3D4E5F6", "04A1B2C3D4E5F6A7B8C9", "E2801160600002084A1B2C3D",
                        "E28011606000020856E4F1A2B3C4D5E6"};
    for (const char* h : ok) {
        Uid u = uid_of(h);
        char out[33];
        TEST_ASSERT_TRUE(uid_to_hex(u, out, sizeof out));
        TEST_ASSERT_EQUAL_STRING(h, out);
    }
    Uid u;
    const char* bad[] = {"0a1b2c3d", "0A1B2C3", "0A1B2C3D4E", "0A1B2C3G", "", "E28011606000020856",
                         "E2801160600002084A1B2C3D0", "E28011606000020856E4F1A2B3C4D5E6F7"};
    for (const char* h : bad) TEST_ASSERT_FALSE(uid_from_hex(h, u));
    char small[8];
    TEST_ASSERT_FALSE(uid_to_hex(uid_of("0A1B2C3D"), small, sizeof small));   // needs 9
}

static void test_events_match_tap_example() {
    char buf[256];
    const EventFix stop{true, 23.040210, 72.510330};
    TEST_ASSERT_GREATER_THAN(0, encode_trip(buf, sizeof buf, true, 500, 1764390000, EventFix{true, 23.0311, 72.5024},
                                            123, TripBy::Command));
    assert_event("telemetry.v1.tap.json", 0, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_tap(buf, sizeof buf, 502, 1764390110, stop, uid_of("04A1B2C3D4E5F6"),
                                           TapResult::Board, 123, true));
    assert_event("telemetry.v1.tap.json", 1, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_tap(buf, sizeof buf, 503, 1764390112, stop, uid_of("04A1B2C3D4E5F6"),
                                           TapResult::Duplicate, 123, false));
    assert_event("telemetry.v1.tap.json", 2, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_tap(buf, sizeof buf, 504, 1764390125, stop, uid_of("0BADCAFE"),
                                           TapResult::Unknown, 123, true));
    assert_event("telemetry.v1.tap.json", 3, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_trip(buf, sizeof buf, false, 505, 1764393600, EventFix{}, 123, TripBy::Button));
    assert_event("telemetry.v1.tap.json", 4, buf);
}

static void test_events_match_sos_example() {
    char buf[256];
    TEST_ASSERT_GREATER_THAN(0, encode_sos(buf, sizeof buf, 610, 1764390300, EventFix{true, 23.041, 72.512}, "btn1"));
    assert_event("telemetry.v1.sos.json", 0, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_sos_clear(buf, sizeof buf, 611, 1764390420, EventFix{}, "key"));
    assert_event("telemetry.v1.sos.json", 1, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_tap(buf, sizeof buf, 612, 1764390500, EventFix{}, uid_of("0A1B2C3D"),
                                           TapResult::NoTrip, 0, false));
    assert_event("telemetry.v1.sos.json", 2, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_sos(buf, sizeof buf, 1, 1764390300, EventFix{}, nullptr));
    TEST_ASSERT_EQUAL_STRING("{\"s\":1,\"t\":1764390300,\"k\":\"SOS\"}", buf);
}

static void test_encoders_refuse() {
    char buf[256];
    Uid none;   // len 0
    TEST_ASSERT_EQUAL_INT(-1, encode_tap(buf, sizeof buf, 1, 1, EventFix{}, none, TapResult::Board, 1, false));
    TEST_ASSERT_EQUAL_INT(-1, encode_trip(buf, sizeof buf, true, 1, 1, EventFix{}, 0, TripBy::Button));
    TEST_ASSERT_EQUAL_INT(-1, encode_sos(buf, sizeof buf, 1, 1, EventFix{}, "btn\"1"));   // would need escaping
    TEST_ASSERT_EQUAL_INT(-1, encode_sos(buf, sizeof buf, 1, 1, EventFix{}, "abcdefghijklmnopq"));   // > 16
    TEST_ASSERT_EQUAL_INT(-1, encode_sos(buf, sizeof buf, 1, 1, EventFix{true, 91, 0}, "btn1"));
    // Too small a buffer: -1, never a truncated event.
    char small[40];
    TEST_ASSERT_EQUAL_INT(-1, encode_tap(small, sizeof small, 502, 1764390110, EventFix{true, 23.04, 72.51},
                                         uid_of("04A1B2C3D4E5F6"), TapResult::Board, 123, true));
}

// Rev R (M8R.3): door events, cabin scans and stopped/moving match the backend's examples.
static void test_events_match_rev_r_example() {
    char buf[1024];
    const Uid aarav = uid_of("E2801160600002084A1B2C3D"), diya = uid_of("E28011606000020856E4F1A2B3C4D5E6");
    TEST_ASSERT_GREATER_THAN(0, encode_motion(buf, sizeof buf, 600, 1764390060, true, 123));
    assert_event("telemetry.v1.rev-r.json", 0, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_door(buf, sizeof buf, 602, 1764390104, aarav, DoorDir::In, 123, -48));
    assert_event("telemetry.v1.rev-r.json", 1, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_door(buf, sizeof buf, 603, 1764390109, diya, DoorDir::Out, 123, -61));
    assert_event("telemetry.v1.rev-r.json", 2, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_motion(buf, sizeof buf, 604, 1764390130, false, 123));
    assert_event("telemetry.v1.rev-r.json", 3, buf);
    ScanResult s;
    s.id = 41;
    s.why = ScanWhy::Stop;
    s.prev = 40;
    s.in = &aarav;
    s.in_n = 1;
    s.out = &diya;
    s.out_n = 1;
    s.found = 31;
    s.trip = 123;
    TEST_ASSERT_GREATER_THAN(0, encode_scan(buf, sizeof buf, 605, 1764390162, s));
    assert_event("telemetry.v1.rev-r.json", 4, buf);

    ScanResult e;   // empty-bus scans: a full list, no trip
    e.id = 52;
    e.why = ScanWhy::Empty;
    TEST_ASSERT_GREATER_THAN(0, encode_scan(buf, sizeof buf, 701, 1764399832, e));
    assert_event("telemetry.v1.empty-scan.json", 1, buf);
    e.id = 53;
    e.in = &aarav;
    e.in_n = 1;
    e.found = 1;
    TEST_ASSERT_GREATER_THAN(0, encode_scan(buf, sizeof buf, 702, 1764400312, e));
    assert_event("telemetry.v1.empty-scan.json", 2, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_motion(buf, sizeof buf, 1, 1764390060, true, 0));
    TEST_ASSERT_EQUAL_STRING("{\"s\":1,\"t\":1764390060,\"k\":\"STOPPED\"}", buf);
    TEST_ASSERT_GREATER_THAN(0, encode_door(buf, sizeof buf, 1, 1764390060, aarav, DoorDir::Out, 0, kNoRssi));
    TEST_ASSERT_EQUAL_STRING("{\"s\":1,\"t\":1764390060,\"k\":\"DOOR\",\"d\":{\"uid\":\"E2801160600002084A1B2C3D\",\"r\":\"O\"}}", buf);
    TEST_ASSERT_GREATER_THAN(0, encode_ignition(buf, sizeof buf, 700, 1764399700, false, 0));
    assert_event("telemetry.v1.empty-scan.json", 0, buf);
    TEST_ASSERT_GREATER_THAN(0, encode_ignition(buf, sizeof buf, 701, 1764399701, true, 123));
    TEST_ASSERT_EQUAL_STRING("{\"s\":701,\"t\":1764399701,\"k\":\"IGN_ON\",\"d\":{\"trip\":123}}", buf);
    TEST_ASSERT_GREATER_THAN(0, encode_ignition(buf, sizeof buf, 702, 1764399702, false, 123));
    TEST_ASSERT_EQUAL_STRING("{\"s\":702,\"t\":1764399702,\"k\":\"IGN_OFF\",\"d\":{\"trip\":123}}", buf);
    TEST_ASSERT_EQUAL_INT(-1, encode_ignition(buf, sizeof buf, 1, 1, true, 0x80000000U));
    char ign_small[16];
    TEST_ASSERT_EQUAL_INT(-1, encode_ignition(ign_small, sizeof ign_small, 1, 1, true, 0));
}

static void test_rev_r_encoders_refuse() {
    char buf[1024];
    const Uid a = uid_of("E2801160600002084A1B2C3D"), b = uid_of("0A1B2C3D");
    Uid none;
    TEST_ASSERT_EQUAL_INT(-1, encode_door(buf, sizeof buf, 1, 1, none, DoorDir::In, 0, kNoRssi));
    TEST_ASSERT_EQUAL_INT(-1, encode_door(buf, sizeof buf, 1, 1, a, DoorDir::In, 0, 5));      // rssi > 0
    TEST_ASSERT_EQUAL_INT(-1, encode_door(buf, sizeof buf, 1, 1, a, DoorDir::In, 0x80000000U, kNoRssi));
    const Uid twice[] = {a, a};
    const Uid two[] = {a, b};
    ScanResult s;
    s.id = 1;
    s.found = 2;
    TEST_ASSERT_GREATER_THAN(0, encode_scan(buf, sizeof buf, 1, 1, s));
    s.id = 0;
    TEST_ASSERT_EQUAL_INT(-1, encode_scan(buf, sizeof buf, 1, 1, s));                 // id 0
    s.id = 1;
    s.in = twice;
    s.in_n = 2;
    TEST_ASSERT_EQUAL_INT(-1, encode_scan(buf, sizeof buf, 1, 1, s));                 // a card twice
    s.in = two;
    s.found = 1;
    TEST_ASSERT_EQUAL_INT(-1, encode_scan(buf, sizeof buf, 1, 1, s));                 // full list longer than found
    s.found = 2;
    s.out = &a;
    s.out_n = 1;
    TEST_ASSERT_EQUAL_INT(-1, encode_scan(buf, sizeof buf, 1, 1, s));                 // out without prev
    s.out_n = 0;
    s.why = ScanWhy::Empty;
    s.prev = 7;
    TEST_ASSERT_EQUAL_INT(-1, encode_scan(buf, sizeof buf, 1, 1, s));                 // empty scan as changes
    s.why = ScanWhy::Stop;
    s.found = 256;
    TEST_ASSERT_EQUAL_INT(-1, encode_scan(buf, sizeof buf, 1, 1, s));
    s.found = 2;
    char small[60];
    TEST_ASSERT_EQUAL_INT(-1, encode_scan(small, sizeof small, 1, 1, s));             // never a truncated event
}

// A full cabin of 128 EPC-128 cards, every one new: the longest SCAN the unit writes fits a 4.5 KB buffer.
static void test_scan_full_cabin_fits() {
    static Uid cards[kMaxScanList];
    for (std::size_t i = 0; i < kMaxScanList; ++i) {
        char hex[33];
        std::snprintf(hex, sizeof hex, "E28011606000020856E4F1A2B3C4%04X", static_cast<unsigned>(i));
        cards[i] = uid_of(hex);
    }
    static char buf[4608];
    ScanResult s;
    s.id = 4294967295U;
    s.why = ScanWhy::Depart;
    s.in = cards;
    s.in_n = kMaxScanList;
    s.found = 255;
    s.trip = 2147483647U;
    TEST_ASSERT_GREATER_THAN(0, encode_scan(buf, sizeof buf, 4294967295U, 4294967295U, s));
    ArduinoJson::JsonDocument doc;
    TEST_ASSERT_TRUE(ArduinoJson::deserializeJson(doc, buf) == ArduinoJson::DeserializationError::Ok);
    TEST_ASSERT_EQUAL_UINT(kMaxScanList, doc["d"]["in"].size());
    s.in_n = kMaxScanList + 1;
    TEST_ASSERT_EQUAL_INT(-1, encode_scan(buf, sizeof buf, 1, 1, s));
}

static UnitConfig<MAX_ROSTER> g_cfg;

static ConfigError decode(const std::string& json) { return decode_config(json.data(), json.size(), arena, g_cfg); }

static void test_decode_bus_config() {
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok), static_cast<int>(decode(read_example("config.v1.bus.json"))));
    TEST_ASSERT_EQUAL_UINT32(18, g_cfg.cfg_ver);
    TEST_ASSERT_TRUE(g_cfg.has_roster);
    TEST_ASSERT_EQUAL_UINT32(17, g_cfg.roster_ver);
    TEST_ASSERT_EQUAL_UINT(2, g_cfg.card_count);
    TEST_ASSERT_EQUAL_STRING("Aarav", g_cfg.cards[0].short_name);
    TEST_ASSERT_EQUAL_UINT32(5, g_cfg.tap.ledger.dedupe_s);
    TEST_ASSERT_EQUAL_UINT32(90, g_cfg.tap.ledger.min_ride_s);
    TEST_ASSERT_TRUE(g_cfg.tap.photo);
    TEST_ASSERT_EQUAL_UINT8(12, g_cfg.tap.jpeg_q);
    TEST_ASSERT_TRUE(g_cfg.tap.frame == Frame::VGA);
    TEST_ASSERT_EQUAL_INT32(40, g_cfg.speed_kmh);
    TEST_ASSERT_EQUAL_UINT32(123, g_cfg.trip_id);
    TEST_ASSERT_EQUAL_UINT32(9, g_cfg.trip_route);
    TEST_ASSERT_EQUAL_UINT(1, g_cfg.route_count);   // routes[] (M4.2b)
    const RouteGeo& r = g_cfg.routes[0];
    TEST_ASSERT_EQUAL_UINT32(9, r.id);
    TEST_ASSERT_EQUAL_UINT32(123, r.trip);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RouteDir::ToSchool), static_cast<int>(r.dir));
    TEST_ASSERT_EQUAL_INT16(6 * 60 + 50, r.start_min);
    TEST_ASSERT_EQUAL_UINT8(2, r.stop_count);
    TEST_ASSERT_FLOAT_WITHIN(1e-5f, 23.04021f, r.stops[0].la);
    TEST_ASSERT_FLOAT_WITHIN(1e-5f, 72.51033f, r.stops[0].lo);
    TEST_ASSERT_EQUAL_UINT16(150, r.stops[0].radius_m);
    TEST_ASSERT_FLOAT_WITHIN(1e-5f, 72.52240f, r.stops[1].lo);
    TEST_ASSERT_EQUAL_UINT16(120, r.stops[1].radius_m);
    // The cards load into the roster the ledger uses.
    static Roster<MAX_ROSTER> roster;
    TEST_ASSERT_TRUE(roster.load(g_cfg.cards.data(), g_cfg.card_count));
    int i = roster.find(uid_of("0A1B2C3D"));
    TEST_ASSERT_TRUE(i >= 0);
    TEST_ASSERT_EQUAL_STRING("Diya", roster.at(static_cast<std::size_t>(i)).short_name);
}

static void test_decode_fleet_config_keeps_defaults() {
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok),
                          static_cast<int>(decode(read_example("config.v1.default.json"))));
    TEST_ASSERT_EQUAL_UINT32(13, g_cfg.cfg_ver);
    TEST_ASSERT_FALSE(g_cfg.has_roster);   // keep the unit's roster
    TEST_ASSERT_EQUAL_UINT32(0, g_cfg.trip_id);
    TEST_ASSERT_EQUAL_UINT(0, g_cfg.route_count);
    TEST_ASSERT_EQUAL_UINT32(LedgerConfig{}.dedupe_s, g_cfg.tap.ledger.dedupe_s);
    TEST_ASSERT_EQUAL_INT32(-1, g_cfg.speed_kmh);
}

static std::string with_roster(const std::string& cards) {
    return "{\"v\":1,\"cfgVer\":2,\"tk\":\"acme\",\"report\":{\"movingS\":10,\"idleS\":60,\"offS\":600},"
           "\"roster\":{\"ver\":3,\"cards\":[" + cards + "]}}";
}

static void test_decode_full_roster_fits() {
    std::string cards;
    for (int i = 0; i < MAX_ROSTER; ++i) {
        char c[40];
        std::snprintf(c, sizeof c, "%s[\"%014X\",\"Abcdefghijklmno\"]", i ? "," : "", i + 1);
        cards += c;
    }
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok), static_cast<int>(decode(with_roster(cards))));
    TEST_ASSERT_EQUAL_UINT(MAX_ROSTER, g_cfg.card_count);
    TEST_ASSERT_TRUE(arena.used() < sizeof g_arena);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::TooManyCards),
                          static_cast<int>(decode(with_roster(cards + ",[\"0A1B2C3D\",\"X\"]"))));
}

// The largest config the server may send (16 routes × 64 stops, 128 cards) decodes within the arena.
static void test_decode_max_routes_fit() {
    std::string json = "{\"v\":1,\"cfgVer\":2,\"routes\":[";
    for (std::size_t r = 0; r < kMaxRoutes; ++r) {
        char head[120];
        std::snprintf(head, sizeof head, "%s{\"id\":%u,\"code\":\"R-%02u\",\"dir\":\"to_school\",\"start\":\"23:59\","
                      "\"trip\":2147483647,\"geo\":[", r ? "," : "", static_cast<unsigned>(r + 1),
                      static_cast<unsigned>(r));
        json += head;
        for (std::size_t i = 0; i < kMaxRouteStops; ++i) {
            char st[48];
            std::snprintf(st, sizeof st, "%s[-23.123456,-172.654321,2000]", i ? "," : "");
            json += st;
        }
        json += "]}";
    }
    json += "],\"roster\":{\"ver\":3,\"cards\":[";
    for (int i = 0; i < MAX_ROSTER; ++i) {
        char c[48];
        std::snprintf(c, sizeof c, "%s[\"%020X\",\"Abcdefghijklmno\"]", i ? "," : "", i + 1);
        json += c;
    }
    json += "]}}";
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok), static_cast<int>(decode(json)));
    TEST_ASSERT_TRUE(arena.used() < sizeof g_arena);
    TEST_ASSERT_EQUAL_UINT(kMaxRoutes, g_cfg.route_count);
    TEST_ASSERT_EQUAL_UINT(MAX_ROSTER, g_cfg.card_count);
    const RouteGeo& last = g_cfg.routes[kMaxRoutes - 1];
    TEST_ASSERT_EQUAL_UINT32(kMaxRoutes, last.id);
    TEST_ASSERT_EQUAL_UINT32(kMaxId, last.trip);
    TEST_ASSERT_EQUAL_INT16(23 * 60 + 59, last.start_min);
    TEST_ASSERT_EQUAL_UINT8(kMaxRouteStops, last.stop_count);
    TEST_ASSERT_FLOAT_WITHIN(1e-4f, -172.654321f, last.stops[kMaxRouteStops - 1].lo);
    // A route without trip/start/geo is fine; one more stop or route is not.
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok),
                          static_cast<int>(decode("{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":4}]}")));
    TEST_ASSERT_EQUAL_UINT32(0, g_cfg.routes[0].trip);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RouteDir::Unknown), static_cast<int>(g_cfg.routes[0].dir));
    TEST_ASSERT_EQUAL_INT16(-1, g_cfg.routes[0].start_min);
    TEST_ASSERT_EQUAL_UINT8(0, g_cfg.routes[0].stop_count);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok),
                          static_cast<int>(decode("{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":5,\"dir\":\"from_school\"}]}")));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RouteDir::FromSchool), static_cast<int>(g_cfg.routes[0].dir));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::BadValue),
                          static_cast<int>(decode("{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":5,\"dir\":\"sideways\"}]}")));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::BadValue),
                          static_cast<int>(decode("{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":5,\"dir\":42}]}")));
    std::string more_stops = json;
    more_stops.replace(more_stops.find("]}"), 2, ",[1,1,10]]}");
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::BadValue), static_cast<int>(decode(more_stops)));
    std::string more_routes = json;
    more_routes.replace(more_routes.find("],\"roster\""), 1, ",{\"id\":99}]");
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::BadValue), static_cast<int>(decode(more_routes)));
}

static void test_decode_refuses() {
    struct Case {
        const char* json;
        ConfigError want;
    } cases[] = {
        {"nope", ConfigError::Json},
        {"{\"v\":2,\"cfgVer\":1}", ConfigError::Missing},
        {"{\"v\":1}", ConfigError::Missing},
        {"{\"v\":1,\"cfgVer\":1,\"roster\":{\"ver\":1,\"cards\":[[\"0a1b2c3d\",\"A\"]]}}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"roster\":{\"ver\":1,\"cards\":[[\"0A1B2C3D\",\"\"]]}}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"roster\":{\"ver\":1,\"cards\":[[\"0A1B2C3D\"]]}}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"roster\":{\"cards\":[]}}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"tap\":{\"dedupeS\":0}}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"tap\":{\"frame\":\"UXGA\"}}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"tap\":{\"photo\":1}}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"trip\":{\"id\":5}}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"trip\":{\"id\":0,\"route\":1}}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"school\":{\"speedKmh\":500}}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"routes\":[{\"code\":\"R-1\"}]}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":0}]}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":1,\"trip\":2147483648}]}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":1,\"start\":\"24:00\"}]}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":1,\"start\":\"6:50\"}]}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":1,\"geo\":[[23,72]]}]}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":1,\"geo\":[[91,72,50]]}]}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":1,\"geo\":[[23,72,5]]}]}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":1,\"geo\":[[23,72,50.5]]}]}", ConfigError::BadValue},
        {"{\"v\":1,\"cfgVer\":1,\"routes\":[{\"id\":1,\"geo\":[[\"23\",72,50]]}]}", ConfigError::BadValue},
    };
    for (const Case& c : cases) {
        TEST_ASSERT_EQUAL_INT_MESSAGE(static_cast<int>(c.want), static_cast<int>(decode(c.json)), c.json);
    }
    // An arena too small for the document fails cleanly.
    alignas(std::max_align_t) static unsigned char tiny[256];
    Arena small(tiny, sizeof tiny);
    std::string bus = read_example("config.v1.bus.json");
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Json),
                          static_cast<int>(decode_config(bus.data(), bus.size(), small, g_cfg)));
}

static void test_duplicate_cards_refused_by_roster() {
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok),
                          static_cast<int>(decode(with_roster("[\"0A1B2C3D\",\"A\"],[\"0A1B2C3D\",\"B\"]"))));
    static Roster<MAX_ROSTER> roster;
    TEST_ASSERT_FALSE(roster.load(g_cfg.cards.data(), g_cfg.card_count));
}

static void test_names_cut_on_utf8_boundary() {
    char dst[kMaxNameBytes + 1];
    TEST_ASSERT_TRUE(copy_name("Aarav", dst));
    TEST_ASSERT_EQUAL_STRING("Aarav", dst);
    TEST_ASSERT_TRUE(copy_name("Abcdefghijklmnopqrst", dst));
    TEST_ASSERT_EQUAL_STRING("Abcdefghijklmno", dst);
    TEST_ASSERT_TRUE(copy_name("Abcdefghijklmn\xC3\xA9", dst));   // é would straddle byte 15
    TEST_ASSERT_EQUAL_STRING("Abcdefghijklmn", dst);
    TEST_ASSERT_TRUE(copy_name("\xE0\xA4\x86\xE0\xA4\xB0\xE0\xA4\xB5\xE0\xA4\xB5\xE0\xA4\xB5\xE0\xA4\xB5", dst));
    TEST_ASSERT_EQUAL_UINT(15, std::strlen(dst));                  // five 3-byte Devanagari characters
    TEST_ASSERT_FALSE(copy_name("", dst));
}

static void test_decode_rev_r_config() {
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok), static_cast<int>(decode(read_example("config.v1.rev-r.json"))));
    TEST_ASSERT_EQUAL_UINT(2, g_cfg.card_count);
    TEST_ASSERT_EQUAL_UINT8(16, g_cfg.cards[1].uid.len);
    TEST_ASSERT_EQUAL_UINT8(2, g_cfg.scan.reads);
    TEST_ASSERT_EQUAL_INT8(-55, g_cfg.scan.strong_dbm);
    TEST_ASSERT_EQUAL_UINT16(20, g_cfg.scan.delay_s);
    TEST_ASSERT_EQUAL_UINT8(2, g_cfg.scan.empty_count);
    TEST_ASSERT_EQUAL_UINT8(10, g_cfg.scan.empty_m[1]);
    TEST_ASSERT_EQUAL_UINT8(26, g_cfg.scan.pwr_cabin_dbm);
    // Absent block: the defaults; partial block: the rest keep theirs.
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok),
                          static_cast<int>(decode(R"({"v":1,"cfgVer":3,"tk":"acme","report":{},"scan":{"holdS":90,"emptyM":[5]}})")));
    TEST_ASSERT_EQUAL_UINT16(90, g_cfg.scan.hold_s);
    TEST_ASSERT_EQUAL_UINT8(1, g_cfg.scan.empty_count);
    TEST_ASSERT_EQUAL_UINT8(5, g_cfg.scan.empty_m[0]);
    TEST_ASSERT_EQUAL_UINT8(2, g_cfg.scan.reads);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok), static_cast<int>(decode(read_example("config.v1.bus.json"))));
    TEST_ASSERT_EQUAL_UINT16(60, g_cfg.scan.hold_s);   // a later config without scan resets to the defaults
    const char* bad[] = {
        R"({"v":1,"cfgVer":3,"scan":{"reads":0}})",
        R"({"v":1,"cfgVer":3,"scan":{"strong":-10}})",
        R"({"v":1,"cfgVer":3,"scan":{"pwrC":34}})",
        R"({"v":1,"cfgVer":3,"scan":{"emptyM":[]}})",
        R"({"v":1,"cfgVer":3,"scan":{"emptyM":[1,2,3,4,5]}})",
        R"({"v":1,"cfgVer":3,"scan":{"emptyM":[0]}})",
        R"({"v":1,"cfgVer":3,"scan":5})",
        R"({"v":1,"cfgVer":3,"roster":{"ver":1,"cards":[["E28011606000020856","Ana"]]}})",
    };
    for (const char* j : bad)
        TEST_ASSERT_EQUAL_INT_MESSAGE(static_cast<int>(ConfigError::BadValue), static_cast<int>(decode(j)), j);
}

static void test_decode_skip_route_geo_fits_rev_r_arena() {
    TEST_ASSERT_EQUAL_UINT(4608, JOURNAL_RECORD_MAX);
    // Worst-case Rev R config: 16 routes × 64 stops + 128 EPC-128 (32-hex) cards.
    std::string json = "{\"v\":1,\"cfgVer\":9,\"routes\":[";
    for (std::size_t r = 0; r < kMaxRoutes; ++r) {
        char head[120];
        std::snprintf(head, sizeof head, "%s{\"id\":%u,\"code\":\"R-%02u\",\"dir\":\"from_school\",\"start\":\"14:30\","
                      "\"trip\":2147483647,\"geo\":[", r ? "," : "", static_cast<unsigned>(r + 1),
                      static_cast<unsigned>(r));
        json += head;
        for (std::size_t i = 0; i < kMaxRouteStops; ++i) {
            char st[48];
            std::snprintf(st, sizeof st, "%s[23.123456,72.654321,150]", i ? "," : "");
            json += st;
        }
        json += "]}";
    }
    json += "],\"roster\":{\"ver\":4,\"cards\":[";
    for (int i = 0; i < MAX_ROSTER; ++i) {
        char c[64];
        std::snprintf(c, sizeof c, "%s[\"E28011606000020856E4F1A2B3C4%04X\",\"Abcdefghijklmno\"]", i ? "," : "", i);
        json += c;
    }
    json += "]}}";

    alignas(std::max_align_t) static unsigned char rev_r_buf[REV_R_CONFIG_ARENA_BYTES];
    Arena rev_r_arena(rev_r_buf, sizeof rev_r_buf);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ConfigError::Ok),
                          static_cast<int>(decode_config(json.data(), json.size(), rev_r_arena, g_cfg, true)));
    TEST_ASSERT_TRUE(rev_r_arena.used() < sizeof rev_r_buf);
    TEST_ASSERT_EQUAL_UINT(kMaxRoutes, g_cfg.route_count);
    TEST_ASSERT_EQUAL_UINT(MAX_ROSTER, g_cfg.card_count);
    for (std::size_t r = 0; r < kMaxRoutes; ++r) {
        TEST_ASSERT_EQUAL_UINT8(0, g_cfg.routes[r].stop_count);
        TEST_ASSERT_EQUAL_INT(static_cast<int>(RouteDir::FromSchool), static_cast<int>(g_cfg.routes[r].dir));
        TEST_ASSERT_EQUAL_UINT32(kMaxId, g_cfg.routes[r].trip);
    }
    TEST_ASSERT_EQUAL_UINT8(16, g_cfg.cards[MAX_ROSTER - 1].uid.len);
}

static void test_decode_int64_overflow_rejected() {
    struct Case {
        const char* json;
        ConfigError want;
    } cases[] = {
        {R"({"v":4294967297,"cfgVer":1})", ConfigError::Missing},
        {R"({"v":1,"cfgVer":4294967297})", ConfigError::BadValue},
        {R"({"v":1,"cfgVer":1,"roster":{"ver":4294967296,"cards":[]}})", ConfigError::BadValue},
        {R"({"v":1,"cfgVer":1,"routes":[{"id":4294967297}]})", ConfigError::BadValue},
        {R"({"v":1,"cfgVer":1,"routes":[{"id":1,"trip":4294967297}]})", ConfigError::BadValue},
        {R"({"v":1,"cfgVer":1,"trip":{"id":4294967297,"route":1}})", ConfigError::BadValue},
        {R"({"v":1,"cfgVer":1,"scan":{"reads":4294967298}})", ConfigError::BadValue},
        {R"({"v":1,"cfgVer":1,"school":{"speedKmh":4294967336}})", ConfigError::BadValue},
    };
    for (const Case& c : cases) {
        TEST_ASSERT_EQUAL_INT_MESSAGE(static_cast<int>(c.want), static_cast<int>(decode(c.json)), c.json);
    }
}

static void test_arena_reallocate() {
    alignas(std::max_align_t) static unsigned char buf[256];
    Arena a(buf, sizeof buf);
    auto* p = static_cast<char*>(a.allocate(8));
    std::memcpy(p, "abcdefg", 8);
    TEST_ASSERT_EQUAL_PTR(p, a.reallocate(p, 40));   // newest block grows in place
    const std::size_t used_before = a.used();
    TEST_ASSERT_NULL(a.reallocate(p, std::numeric_limits<std::size_t>::max()));
    TEST_ASSERT_NULL(a.reallocate(p, std::numeric_limits<std::size_t>::max() - 4));
    TEST_ASSERT_EQUAL_UINT(used_before, a.used());
    auto* q = static_cast<char*>(a.allocate(8));
    auto* p2 = static_cast<char*>(a.reallocate(p, 64));
    TEST_ASSERT_TRUE(p2 != p && p2 != q);
    TEST_ASSERT_EQUAL_STRING("abcdefg", p2);
    TEST_ASSERT_NULL(a.allocate(1024));
    TEST_ASSERT_NULL(a.allocate(std::numeric_limits<std::size_t>::max()));
    TEST_ASSERT_NULL(a.allocate(std::numeric_limits<std::size_t>::max() - 1));
}

int main() {
    UNITY_BEGIN();
    RUN_TEST(test_uid_hex);
    RUN_TEST(test_events_match_tap_example);
    RUN_TEST(test_events_match_sos_example);
    RUN_TEST(test_encoders_refuse);
    RUN_TEST(test_events_match_rev_r_example);
    RUN_TEST(test_rev_r_encoders_refuse);
    RUN_TEST(test_scan_full_cabin_fits);
    RUN_TEST(test_decode_rev_r_config);
    RUN_TEST(test_decode_bus_config);
    RUN_TEST(test_decode_fleet_config_keeps_defaults);
    RUN_TEST(test_decode_full_roster_fits);
    RUN_TEST(test_decode_max_routes_fit);
    RUN_TEST(test_decode_skip_route_geo_fits_rev_r_arena);
    RUN_TEST(test_decode_int64_overflow_rejected);
    RUN_TEST(test_decode_refuses);
    RUN_TEST(test_duplicate_cards_refused_by_roster);
    RUN_TEST(test_names_cut_on_utf8_boundary);
    RUN_TEST(test_arena_reallocate);
    return UNITY_END();
}
