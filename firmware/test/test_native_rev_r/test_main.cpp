// Host tests for Rev R pure C++17 boarding logic (M8R.6, docs/05 §3, docs/13).
// Run: pio test -e native (or make fw-test).
#include <unity.h>

#include <ArduinoJson.h>

#include <cstdio>
#include <cstring>
#include <string>
#include <vector>

#include "../../include/build_config.h"
#include "../../src/logic/rev_r.h"

using namespace sf;

namespace {

struct RecordedEvent {
    std::string raw;
    std::string kind;
    std::uint32_t seq = 0;
    std::uint32_t t = 0;
    std::string raw_body;
};

struct EventLog {
    std::vector<RecordedEvent> evs;

    static void sink(const char* json, std::size_t len, void* ctx) {
        auto* self = static_cast<EventLog*>(ctx);
        RecordedEvent e;
        e.raw.assign(json, len);
        JsonDocument doc;
        TEST_ASSERT_TRUE_MESSAGE(deserializeJson(doc, e.raw) == DeserializationError::Ok, e.raw.c_str());
        e.kind = doc["k"].as<const char*>();
        e.seq = doc["s"].as<std::uint32_t>();
        e.t = doc["t"].as<std::uint32_t>();
        self->evs.push_back(std::move(e));
    }

    void clear() { evs.clear(); }

    JsonDocument parse(std::size_t i) const {
        TEST_ASSERT_TRUE(i < evs.size());
        JsonDocument doc;
        TEST_ASSERT_TRUE(deserializeJson(doc, evs[i].raw) == DeserializationError::Ok);
        return doc;
    }

    int count_kind(const char* k) const {
        int n = 0;
        for (const auto& e : evs) {
            if (e.kind == k) ++n;
        }
        return n;
    }
};

static char g_tx_buf[9216];

static Uid epc(std::uint16_t n) {
    char hex[33];
    std::snprintf(hex, sizeof hex, "E28011606000020856E4F1A2B3C4%04X", static_cast<unsigned>(n));
    Uid u;
    TEST_ASSERT_TRUE(uid_from_hex(hex, u));
    return u;
}

static void run_scan_rounds(RevRLogic& logic, std::uint32_t& now_ms, std::uint32_t& epoch_s,
                            const std::vector<Uid>& tags, std::uint32_t step_ms = 1000) {
    const std::uint32_t end_ms = now_ms + static_cast<std::uint32_t>(logic.scan_settings().dur_s) * 1000U;
    bool fed = false;
    while (logic.scan_active()) {
        TEST_ASSERT_TRUE(logic.begin_round(now_ms));
        if (!fed) {
            for (const Uid& u : tags) {
                logic.on_tag_read(u, logic.rf_state().antenna, -60, now_ms, epoch_s);
            }
            fed = true;
        }
        now_ms += step_ms;
        epoch_s += step_ms / 1000U;
        logic.tick(now_ms, epoch_s);
        logic.end_round(now_ms, epoch_s);
        if (static_cast<std::int32_t>(now_ms - end_ms) > 60000) TEST_FAIL_MESSAGE("scan did not terminate");
    }
}

}  // namespace

void setUp() {}
void tearDown() {}

static void test_memory_budget_and_wraparound() {
    TEST_ASSERT_EQUAL_UINT(32, sizeof(CardEntry));
    TEST_ASSERT_TRUE(sizeof(RevRLogic) <= 16384);

    EventLog log;
    ScanSettings cfg;
    cfg.hold_s = 60;
    cfg.win_s = 3;
    cfg.delay_s = 20;
    cfg.dur_s = 12;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    logic.set_trip(10, RouteDir::ToSchool, 20);

    std::uint32_t now_ms = 0xFFFFF800U;   // ~2.048 s before uint32_t wrap
    std::uint32_t epoch_s = 1764390000U;
    logic.on_ignition(true, now_ms, epoch_s);
    const Uid a = epc(1);
    TEST_ASSERT_FALSE(logic.on_tag_read(a, Antenna::Door, -65, now_ms, epoch_s));
    now_ms += 2900U;   // wrapped past 0
    epoch_s += 3U;
    TEST_ASSERT_TRUE(logic.on_tag_read(a, Antenna::Door, -60, now_ms, epoch_s));
    TEST_ASSERT_EQUAL_INT(1, log.count_kind("DOOR"));

    // Hold-off blocks across wrap, expires at +60000 ms.
    TEST_ASSERT_FALSE(logic.on_tag_read(a, Antenna::Door, -40, now_ms + 59999U, epoch_s + 60U));
    TEST_ASSERT_TRUE(logic.on_tag_read(a, Antenna::Door, -40, now_ms + 60000U, epoch_s + 60U));
    TEST_ASSERT_EQUAL_INT(2, log.count_kind("DOOR"));

    // Motion + delay + scan across wrap.
    now_ms = 0xFFFFFC00U;
    logic.on_accel(true, now_ms, epoch_s);
    now_ms += 5000U;
    logic.tick(now_ms, epoch_s + 5U);
    TEST_ASSERT_TRUE(logic.is_moving());
    now_ms += 20000U;
    logic.tick(now_ms, epoch_s + 25U);
    TEST_ASSERT_TRUE(logic.scan_active());
    now_ms += 12000U;
    logic.tick(now_ms, epoch_s + 37U);
    TEST_ASSERT_FALSE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(1, log.count_kind("SCAN"));
}

static void test_card_door_transitions_and_holdoff() {
    EventLog log;
    ScanSettings cfg;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    logic.set_trip(123, RouteDir::ToSchool, 30);
    logic.on_ignition(true, 0, 1764390000);
    log.clear();

    // Invalid UID rejected.
    Uid bad;
    TEST_ASSERT_FALSE(logic.on_tag_read(bad, Antenna::Door, -40, 100, 1764390000));
    TEST_ASSERT_EQUAL_UINT(0, logic.card_count());

    // 1 weak read enters AtDoor, expires after win_s (3 s) back to Out.
    const Uid a = epc(1);
    TEST_ASSERT_FALSE(logic.on_tag_read(a, Antenna::Door, -68, 1000, 1764390001));
    const CardEntry* ca = logic.find_card(a);
    TEST_ASSERT_NOT_NULL(ca);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::AtDoor), static_cast<int>(ca->state));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::Door), static_cast<int>(ca->first_ant()));
    logic.tick(4000, 1764390004);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::Out), static_cast<int>(ca->state));
    TEST_ASSERT_EQUAL_UINT(0, log.evs.size());

    // 2 weak reads within win_s (at 5000 and 7999) qualifies -> DOOR In, peak RSSI, LED pulse.
    TEST_ASSERT_FALSE(logic.on_tag_read(a, Antenna::Door, -66, 5000, 1764390005));
    TEST_ASSERT_TRUE(logic.on_tag_read(a, Antenna::Door, -58, 7999, 1764390007));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(ca->state));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::Door), static_cast<int>(ca->first_ant()));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::Door), static_cast<int>(ca->last_ant()));
    TEST_ASSERT_EQUAL_UINT32(1, logic.led_pulses());
    TEST_ASSERT_TRUE(logic.take_led_pulse());
    TEST_ASSERT_FALSE(logic.take_led_pulse());
    {
        JsonDocument d = log.parse(0);
        TEST_ASSERT_EQUAL_STRING("DOOR", d["k"].as<const char*>());
        TEST_ASSERT_EQUAL_STRING("I", d["d"]["r"].as<const char*>());
        TEST_ASSERT_EQUAL_INT(-58, d["d"]["rs"].as<int>());
        TEST_ASSERT_EQUAL_UINT32(123, d["d"]["trip"].as<std::uint32_t>());
    }

    // Hold-off blocks duplicate reads for 60 s, then allows IN -> OUT on Antenna::Door.
    TEST_ASSERT_FALSE(logic.on_tag_read(a, Antenna::Door, -40, 20000, 1764390020));
    TEST_ASSERT_FALSE(logic.on_tag_read(a, Antenna::Door, -40, 67998, 1764390067));
    TEST_ASSERT_EQUAL_UINT(1, log.evs.size());
    TEST_ASSERT_TRUE(logic.on_tag_read(a, Antenna::Door, -50, 67999, 1764390067));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::Out), static_cast<int>(ca->state));
    TEST_ASSERT_EQUAL_UINT32(1, logic.led_pulses());   // no LED pulse for Out
    {
        JsonDocument d = log.parse(1);
        TEST_ASSERT_EQUAL_STRING("O", d["d"]["r"].as<const char*>());
        TEST_ASSERT_EQUAL_INT(-50, d["d"]["rs"].as<int>());
    }

    // Single strong read (>= -55 dBm) qualifies immediately; boundary -56 dBm does not.
    const Uid b = epc(2);
    TEST_ASSERT_FALSE(logic.on_tag_read(b, Antenna::Door, -56, 70000, 1764390070));
    const Uid c = epc(3);
    TEST_ASSERT_TRUE(logic.on_tag_read(c, Antenna::Door, -55, 70100, 1764390070));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(c)->state));

    // Exact win_s boundary expires first read and starts new window (reads == 1).
    const Uid d_uid = epc(4);
    TEST_ASSERT_FALSE(logic.on_tag_read(d_uid, Antenna::Door, -70, 80000, 1764390080));
    TEST_ASSERT_FALSE(logic.on_tag_read(d_uid, Antenna::Door, -70, 83000, 1764390083));
    TEST_ASSERT_TRUE(logic.on_tag_read(d_uid, Antenna::Door, -70, 84000, 1764390084));

    // Custom config overrides: reads=3, win_s=5, strong_dbm=-45, hold_s=10, pwr_door_dbm=18, pwr_cabin_dbm=28.
    ScanSettings custom;
    custom.reads = 3;
    custom.win_s = 5;
    custom.strong_dbm = -45;
    custom.hold_s = 10;
    custom.pwr_door_dbm = 18;
    custom.pwr_cabin_dbm = 28;
    logic.set_scan_settings(custom);
    TEST_ASSERT_EQUAL_UINT8(18, logic.rf_state().power_dbm);
    const Uid e = epc(5);
    TEST_ASSERT_FALSE(logic.on_tag_read(e, Antenna::Door, -50, 90000, 1764390090));   // not strong vs -45
    TEST_ASSERT_FALSE(logic.on_tag_read(e, Antenna::Door, -50, 91000, 1764390091));
    TEST_ASSERT_TRUE(logic.on_tag_read(e, Antenna::Door, -50, 94999, 1764390094));    // 3rd in 5 s
    TEST_ASSERT_FALSE(logic.on_tag_read(e, Antenna::Door, -40, 104998, 1764390104));
    TEST_ASSERT_TRUE(logic.on_tag_read(e, Antenna::Door, -40, 104999, 1764390104));   // hold_s = 10 s
}

static void test_sp4t_antenna_never_switches_mid_round() {
    EventLog log;
    ScanSettings cfg;
    cfg.pwr_door_dbm = 20;
    cfg.pwr_cabin_dbm = 26;
    cfg.dur_s = 4;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);

    logic.on_ignition(true, 0, 1764390000);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::DoorWatch), static_cast<int>(logic.rf_state().mode));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::Door), static_cast<int>(logic.rf_state().antenna));
    TEST_ASSERT_EQUAL_UINT8(20, logic.rf_state().power_dbm);

    // DoorWatch toggles Door <-> C1 strictly between rounds.
    TEST_ASSERT_TRUE(logic.begin_round(0));
    TEST_ASSERT_FALSE(logic.begin_round(1));   // re-entrant rejected
    // Mutating events during an active round MUST NOT alter antenna, mode, or power_dbm.
    ScanSettings new_cfg = cfg;
    new_cfg.pwr_door_dbm = 22;
    logic.set_scan_settings(new_cfg);
    TEST_ASSERT_EQUAL_UINT8(20, logic.rf_state().power_dbm);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::Door), static_cast<int>(logic.rf_state().antenna));
    logic.end_round(500, 1764390000);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::C1), static_cast<int>(logic.rf_state().antenna));
    TEST_ASSERT_EQUAL_UINT8(22, logic.rf_state().power_dbm);

    // Button pressed mid-round must NOT switch from DoorWatch/C1 to CabinScan/Door until end_round.
    TEST_ASSERT_TRUE(logic.begin_round(500));
    TEST_ASSERT_TRUE(logic.on_scan_button(600, 1764390000));
    TEST_ASSERT_FALSE(logic.on_scan_button(650, 1764390000));   // duplicate ignored
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::DoorWatch), static_cast<int>(logic.rf_state().mode));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::C1), static_cast<int>(logic.rf_state().antenna));
    TEST_ASSERT_EQUAL_UINT8(22, logic.rf_state().power_dbm);
    logic.end_round(1000, 1764390001);

    // Now CabinScan starts cleanly on Antenna::Door at pwr_cabin_dbm (26).
    const Antenna seq[] = {Antenna::Door, Antenna::C1, Antenna::C2, Antenna::C3, Antenna::Door};
    std::uint32_t t_ms = 1000;
    for (int i = 0; i < 4; ++i) {
        TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::CabinScan), static_cast<int>(logic.rf_state().mode));
        TEST_ASSERT_EQUAL_INT(static_cast<int>(seq[i]), static_cast<int>(logic.rf_state().antenna));
        TEST_ASSERT_EQUAL_UINT8(26, logic.rf_state().power_dbm);
        TEST_ASSERT_TRUE(logic.begin_round(t_ms));
        t_ms += 1000;
        // On final round (i == 3), tick hits dur_s == 4 s mid-round: must stay on C3/CabinScan until end_round!
        logic.tick(t_ms, 1764390001 + (t_ms / 1000));
        if (i == 3) {
            TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::CabinScan), static_cast<int>(logic.rf_state().mode));
            TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::C3), static_cast<int>(logic.rf_state().antenna));
            TEST_ASSERT_TRUE(logic.scan_active());
        }
        logic.end_round(t_ms, 1764390001 + (t_ms / 1000));
    }
    TEST_ASSERT_FALSE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::DoorWatch), static_cast<int>(logic.rf_state().mode));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::Door), static_cast<int>(logic.rf_state().antenna));
    TEST_ASSERT_EQUAL_UINT8(22, logic.rf_state().power_dbm);

    // Ignition-on mid-round during an Empty scan cancels without emitting and waits for end_round to switch.
    logic.on_ignition(false, 10000, 1764390010);
    logic.tick(130000, 1764390130);   // 2 min empty scan starts
    TEST_ASSERT_TRUE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Empty), static_cast<int>(logic.active_scan_why()));
    log.clear();
    TEST_ASSERT_TRUE(logic.begin_round(130000));
    logic.on_ignition(true, 130200, 1764390130);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::CabinScan), static_cast<int>(logic.rf_state().mode));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::Door), static_cast<int>(logic.rf_state().antenna));
    logic.end_round(131000, 1764390131);
    TEST_ASSERT_FALSE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::DoorWatch), static_cast<int>(logic.rf_state().mode));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::Door), static_cast<int>(logic.rf_state().antenna));
    TEST_ASSERT_EQUAL_INT(0, log.count_kind("SCAN"));
    TEST_ASSERT_EQUAL_INT(1, log.count_kind("IGN_ON"));
}

static void test_motion_ignition_and_empty_scans() {
    EventLog log;
    ScanSettings cfg;
    MotionConfig mcfg;
    mcfg.move_confirm_s = 5;
    mcfg.stop_confirm_s = 5;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg, mcfg);
    logic.set_trip(77, RouteDir::ToSchool, 20);

    // Accel pulses with ignition off never trigger MOVING.
    logic.on_accel(true, 0, 1764390000);
    logic.tick(10000, 1764390010);
    TEST_ASSERT_FALSE(logic.is_moving());
    TEST_ASSERT_EQUAL_UINT(0, log.evs.size());

    // IGN_ON enters DoorWatch.
    logic.on_ignition(true, 20000, 1764390020);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::DoorWatch), static_cast<int>(logic.rf_state().mode));
    TEST_ASSERT_EQUAL_STRING("IGN_ON", log.evs.back().kind.c_str());

    // Brief bump (< 5 s) does not trigger MOVING.
    logic.on_accel(true, 21000, 1764390021);
    logic.tick(25999, 1764390025);
    logic.on_accel(false, 25999, 1764390025);
    logic.tick(30000, 1764390030);
    TEST_ASSERT_FALSE(logic.is_moving());
    TEST_ASSERT_EQUAL_INT(0, log.count_kind("MOVING"));

    // Sustained motion for 5 s -> MOVING, stops within 20 s cancels unstarted scan.
    logic.on_accel(true, 31000, 1764390031);
    logic.tick(36000, 1764390036);
    TEST_ASSERT_TRUE(logic.is_moving());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::Idle), static_cast<int>(logic.rf_state().mode));
    logic.on_accel(false, 40000, 1764390040);
    logic.tick(45000, 1764390045);
    TEST_ASSERT_FALSE(logic.is_moving());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::DoorWatch), static_cast<int>(logic.rf_state().mode));
    logic.tick(70000, 1764390070);
    TEST_ASSERT_FALSE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(0, log.count_kind("SCAN"));

    // Move off -> 20 s later -> 12 s cabin scan ("stop").
    std::uint32_t now_ms = 80000;
    std::uint32_t epoch_s = 1764390080;
    logic.on_accel(true, now_ms, epoch_s);
    now_ms += 5000;
    epoch_s += 5;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.is_moving());
    now_ms += 19999;
    epoch_s += 19;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_FALSE(logic.scan_active());
    now_ms += 1;
    epoch_s += 1;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Stop), static_cast<int>(logic.active_scan_why()));
    const Uid left = epc(9);
    run_scan_rounds(logic, now_ms, epoch_s, {left});
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::Idle), static_cast<int>(logic.rf_state().mode));
    TEST_ASSERT_NOT_EQUAL(0, logic.prev_scan_id());

    // IGN_OFF while moving -> STOPPED then IGN_OFF -> Empty scans at 2 min and 10 min with pv absent & full list.
    const std::size_t before_off = log.evs.size();
    const std::uint32_t off_ms = now_ms;
    logic.on_ignition(false, off_ms, epoch_s);
    TEST_ASSERT_FALSE(logic.is_moving());
    TEST_ASSERT_EQUAL_STRING("STOPPED", log.evs[before_off].kind.c_str());
    TEST_ASSERT_EQUAL_STRING("IGN_OFF", log.evs[before_off + 1].kind.c_str());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::Idle), static_cast<int>(logic.rf_state().mode));

    // 2 min empty scan.
    now_ms = off_ms + 119999U;
    logic.tick(now_ms, epoch_s + 119U);
    TEST_ASSERT_FALSE(logic.scan_active());
    now_ms = off_ms + 120000U;
    epoch_s += 120U;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Empty), static_cast<int>(logic.active_scan_why()));
    run_scan_rounds(logic, now_ms, epoch_s, {left});
    TEST_ASSERT_EQUAL_UINT32(0, logic.prev_scan_id());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::Idle), static_cast<int>(logic.rf_state().mode));
    {
        JsonDocument d = log.parse(log.evs.size() - 1);
        TEST_ASSERT_EQUAL_STRING("empty", d["d"]["why"].as<const char*>());
        TEST_ASSERT_TRUE(d["d"]["pv"].isNull());
        TEST_ASSERT_EQUAL_UINT(1, d["d"]["in"].size());
        TEST_ASSERT_EQUAL_UINT(1, d["d"]["n"].as<unsigned>());
        TEST_ASSERT_EQUAL_INT(0, d["d"]["emp"].as<int>());
    }

    // 10 min empty scan (0 cards).
    now_ms = off_ms + 600000U;
    epoch_s += 480U;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.scan_active());
    run_scan_rounds(logic, now_ms, epoch_s, {});
    {
        JsonDocument d = log.parse(log.evs.size() - 1);
        TEST_ASSERT_EQUAL_STRING("empty", d["d"]["why"].as<const char*>());
        TEST_ASSERT_TRUE(d["d"]["pv"].isNull());
        TEST_ASSERT_EQUAL_UINT(0, d["d"]["in"].size());
        TEST_ASSERT_EQUAL_UINT(0, d["d"]["n"].as<unsigned>());
        TEST_ASSERT_EQUAL_INT(1, d["d"]["emp"].as<int>());
    }

    // IGN_ON before 2 min cancels pending empty scans.
    const std::uint32_t on2 = now_ms + 10000;
    logic.on_ignition(true, on2, epoch_s + 10);
    logic.on_ignition(false, on2 + 1000, epoch_s + 11);
    logic.on_ignition(true, on2 + 60000, epoch_s + 70);
    const int scans_before = log.count_kind("SCAN");
    logic.tick(on2 + 700000, epoch_s + 710);
    TEST_ASSERT_FALSE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(scans_before, log.count_kind("SCAN"));
}

static void test_scan_delta_and_missed_scan_hysteresis() {
    EventLog log;
    ScanSettings cfg;
    cfg.dur_s = 4;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    logic.set_trip(200, RouteDir::ToSchool, 10);
    std::uint32_t now_ms = 0;
    std::uint32_t epoch_s = 1764390000;
    logic.on_ignition(true, now_ms, epoch_s);

    const Uid a = epc(10), b = epc(11), c = epc(12);

    // Scan 1: [A, B] -> full list (pv absent).
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, {b, a});
    {
        JsonDocument d = log.parse(log.evs.size() - 1);
        TEST_ASSERT_EQUAL_UINT32(1, d["d"]["id"].as<std::uint32_t>());
        TEST_ASSERT_TRUE(d["d"]["pv"].isNull());
        TEST_ASSERT_EQUAL_UINT(2, d["d"]["in"].size());
        TEST_ASSERT_EQUAL_UINT(2, d["d"]["n"].as<unsigned>());
        TEST_ASSERT_EQUAL_INT(0, d["d"]["emp"].as<int>());
    }
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(a)->state));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(b)->state));

    // Scan 2: [A, B] identical -> pv=1, empty in/out, n=2, emp=0.
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, {a, b});
    {
        JsonDocument d = log.parse(log.evs.size() - 1);
        TEST_ASSERT_EQUAL_UINT32(2, d["d"]["id"].as<std::uint32_t>());
        TEST_ASSERT_EQUAL_UINT32(1, d["d"]["pv"].as<std::uint32_t>());
        TEST_ASSERT_EQUAL_UINT(0, d["d"]["in"].size());
        TEST_ASSERT_EQUAL_UINT(0, d["d"]["out"].size());
        TEST_ASSERT_EQUAL_UINT(2, d["d"]["n"].as<unsigned>());
        TEST_ASSERT_EQUAL_INT(0, d["d"]["emp"].as<int>());
    }

    // Scan 3: [B, C] -> pv=2, in=[C], out=[A]. Single miss keeps A as In (missed_scans == 1)!
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, {b, c});
    {
        JsonDocument d = log.parse(log.evs.size() - 1);
        char hex_a[33], hex_c[33];
        uid_to_hex(a, hex_a, sizeof hex_a);
        uid_to_hex(c, hex_c, sizeof hex_c);
        TEST_ASSERT_EQUAL_UINT32(3, d["d"]["id"].as<std::uint32_t>());
        TEST_ASSERT_EQUAL_UINT32(2, d["d"]["pv"].as<std::uint32_t>());
        TEST_ASSERT_EQUAL_UINT(1, d["d"]["in"].size());
        TEST_ASSERT_EQUAL_STRING(hex_c, d["d"]["in"][0].as<const char*>());
        TEST_ASSERT_EQUAL_UINT(1, d["d"]["out"].size());
        TEST_ASSERT_EQUAL_STRING(hex_a, d["d"]["out"][0].as<const char*>());
    }
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(a)->state));
    TEST_ASSERT_EQUAL_UINT8(1, logic.find_card(a)->missed_scans);

    // Scan 4: [B, C] again -> A absent twice in a row -> flips to Out! Also miss C once (stays In).
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, {b});
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::Out), static_cast<int>(logic.find_card(a)->state));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(c)->state));
    TEST_ASSERT_EQUAL_UINT8(1, logic.find_card(c)->missed_scans);

    // Scan 5: [C] -> C returns, missed_scans resets to 0.
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, {c});
    TEST_ASSERT_EQUAL_UINT8(0, logic.find_card(c)->missed_scans);

    // Scan 6: empty cabin (0 cards) -> emp=1, n=0.
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, {});
    {
        JsonDocument d = log.parse(log.evs.size() - 1);
        TEST_ASSERT_EQUAL_UINT32(5, d["d"]["pv"].as<std::uint32_t>());
        TEST_ASSERT_EQUAL_UINT(0, d["d"]["n"].as<unsigned>());
        TEST_ASSERT_EQUAL_INT(1, d["d"]["emp"].as<int>());
        TEST_ASSERT_EQUAL_UINT(1, d["d"]["out"].size());
    }
}

static void test_from_school_three_departure_scans() {
    auto run_case = [](std::uint16_t expected) {
        EventLog log;
        ScanSettings cfg;
        cfg.dur_s = 4;
        cfg.delay_s = 20;
        MotionConfig mcfg;
        mcfg.move_confirm_s = 5;
        mcfg.stop_confirm_s = 5;
        static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg, mcfg);
        logic = RevRLogic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg, mcfg);
        logic.set_trip(300, RouteDir::FromSchool, expected);
        std::uint32_t now_ms = 0;
        std::uint32_t epoch_s = 1764395000;
        logic.on_ignition(true, now_ms, epoch_s);

        // Card #1 boards -> DOOR In + Campus scan #1 starts.
        TEST_ASSERT_TRUE(logic.on_tag_read(epc(1), Antenna::Door, -45, now_ms, epoch_s));
        TEST_ASSERT_TRUE(logic.scan_active());
        TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Campus), static_cast<int>(logic.active_scan_why()));

        // Read up to 15 total (15*2 = 30, NOT > 30 and NOT > 31): scan #2 must NOT queue.
        std::vector<Uid> first_half;
        for (std::uint16_t i = 1; i <= 15; ++i) first_half.push_back(epc(i));
        run_scan_rounds(logic, now_ms, epoch_s, first_half);
        TEST_ASSERT_FALSE(logic.scan_active());   // no scan #2 yet
        TEST_ASSERT_EQUAL_UINT16(15, logic.distinct_seen_in());
        {
            JsonDocument d = log.parse(log.evs.size() - 1);
            TEST_ASSERT_EQUAL_STRING("camp", d["d"]["why"].as<const char*>());
        }

        // 16th distinct rider (16*2 = 32 > 30 and > 31) triggers Campus scan #2!
        TEST_ASSERT_TRUE(logic.on_tag_read(epc(16), Antenna::Door, -45, now_ms, epoch_s));
        TEST_ASSERT_TRUE(logic.scan_active());
        TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Campus), static_cast<int>(logic.active_scan_why()));
        std::vector<Uid> all = first_half;
        all.push_back(epc(16));
        run_scan_rounds(logic, now_ms, epoch_s, all);
        {
            JsonDocument d = log.parse(log.evs.size() - 1);
            TEST_ASSERT_EQUAL_STRING("camp", d["d"]["why"].as<const char*>());
        }

        // Move off campus -> delay_s (20 s) -> scan #3 is "dep".
        logic.on_accel(true, now_ms, epoch_s);
        now_ms += 5000;
        epoch_s += 5;
        logic.tick(now_ms, epoch_s);
        TEST_ASSERT_TRUE(logic.is_moving());
        now_ms += 20000;
        epoch_s += 20;
        logic.tick(now_ms, epoch_s);
        TEST_ASSERT_TRUE(logic.scan_active());
        TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Depart), static_cast<int>(logic.active_scan_why()));
        run_scan_rounds(logic, now_ms, epoch_s, all);
        {
            JsonDocument d = log.parse(log.evs.size() - 1);
            TEST_ASSERT_EQUAL_STRING("dep", d["d"]["why"].as<const char*>());
        }

        // Next stop and move-off -> scan #4 is "stop".
        logic.on_accel(false, now_ms, epoch_s);
        now_ms += 5000;
        epoch_s += 5;
        logic.tick(now_ms, epoch_s);
        logic.on_accel(true, now_ms, epoch_s);
        now_ms += 5000;
        epoch_s += 5;
        logic.tick(now_ms, epoch_s);
        now_ms += 20000;
        epoch_s += 20;
        logic.tick(now_ms, epoch_s);
        TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Stop), static_cast<int>(logic.active_scan_why()));
    };

    run_case(30);   // even: 15 no, 16 yes
    run_case(31);   // odd:  15 no, 16 yes

    // Also verify scan #2 queues cleanly if >50% is crossed INSIDE scan #1.
    EventLog log;
    ScanSettings cfg;
    cfg.dur_s = 4;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    logic.set_trip(301, RouteDir::FromSchool, 10);
    std::uint32_t now_ms = 0;
    std::uint32_t epoch_s = 1764396000;
    logic.on_ignition(true, now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.on_tag_read(epc(1), Antenna::Door, -45, now_ms, epoch_s));
    TEST_ASSERT_TRUE(logic.scan_active());
    std::vector<Uid> six;
    for (std::uint16_t i = 1; i <= 6; ++i) six.push_back(epc(i));   // 6*2 = 12 > 10
    TEST_ASSERT_TRUE(logic.begin_round(now_ms));
    for (const Uid& u : six) logic.on_tag_read(u, Antenna::Door, -60, now_ms, epoch_s);
    now_ms += 4000;
    epoch_s += 4;
    logic.tick(now_ms, epoch_s);
    logic.end_round(now_ms, epoch_s);
    // Scan #2 automatically started on Antenna::Door!
    TEST_ASSERT_TRUE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Campus), static_cast<int>(logic.active_scan_why()));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(Antenna::Door), static_cast<int>(logic.rf_state().antenna));
    run_scan_rounds(logic, now_ms, epoch_s, six);
    TEST_ASSERT_FALSE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(2, log.count_kind("SCAN"));
}

static void test_full_128_epc_scan_and_buffer_guard() {
    EventLog log;
    ScanSettings cfg;
    cfg.dur_s = 4;
    static char buf_4k5[4608];
    static RevRLogic logic(EventLog::sink, &log, buf_4k5, sizeof buf_4k5, cfg);
    logic.set_trip(400, RouteDir::ToSchool, 128);
    std::uint32_t now_ms = 0;
    std::uint32_t epoch_s = 1764397000;
    logic.on_ignition(true, now_ms, epoch_s);

    std::vector<Uid> tags;
    for (std::uint16_t i = 0; i < 129; ++i) tags.push_back(epc(i));
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, tags);

    TEST_ASSERT_EQUAL_UINT32(0, logic.encode_errors());
    JsonDocument d = log.parse(log.evs.size() - 1);
    TEST_ASSERT_EQUAL_UINT(kMaxScanList, d["d"]["in"].size());
    TEST_ASSERT_EQUAL_UINT(kMaxScanList, d["d"]["n"].as<unsigned>());
    TEST_ASSERT_EQUAL_INT(0, d["d"]["emp"].as<int>());

    // Too-small tx buffer fails gracefully without corrupting state.
    EventLog bad_log;
    char tiny[32];
    static RevRLogic bad_logic(EventLog::sink, &bad_log, tiny, sizeof tiny, cfg);
    bad_logic.on_ignition(true, 0, 1764397000);
    TEST_ASSERT_EQUAL_UINT32(1, bad_logic.encode_errors());
    TEST_ASSERT_EQUAL_UINT32(1, bad_logic.next_seq());
    TEST_ASSERT_EQUAL_UINT(0, bad_log.evs.size());
}

static void test_set_trip_preserves_empty_scans_and_m8r26_prestart() {
    // Bug 1: set_trip(0, ...) after IGN_OFF must NOT cancel pending or active Empty child-safety scans.
    EventLog log;
    ScanSettings cfg;
    cfg.dur_s = 4;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    logic.set_trip(10, RouteDir::ToSchool, 20);
    std::uint32_t now_ms = 0;
    std::uint32_t epoch_s = 1764400000;
    logic.on_ignition(true, now_ms, epoch_s);
    now_ms = 10000;
    epoch_s += 10;
    logic.on_ignition(false, now_ms, epoch_s);
    logic.set_trip(0, RouteDir::Unknown, 0);   // TRIP_END right after IGN_OFF

    // 2 min empty scan starts; inject child tag then send another set_trip(0) mid-scan!
    now_ms += 120000;
    epoch_s += 120;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Empty), static_cast<int>(logic.active_scan_why()));
    const Uid left = epc(42);
    TEST_ASSERT_TRUE(logic.begin_round(now_ms));
    logic.on_tag_read(left, Antenna::Door, -60, now_ms, epoch_s);
    logic.set_trip(0, RouteDir::Unknown, 0);   // must NOT wipe curr_scan_count_!
    now_ms += 4000;
    epoch_s += 4;
    logic.tick(now_ms, epoch_s);
    logic.end_round(now_ms, epoch_s);
    {
        JsonDocument d = log.parse(log.evs.size() - 1);
        TEST_ASSERT_EQUAL_STRING("empty", d["d"]["why"].as<const char*>());
        TEST_ASSERT_EQUAL_UINT(1, d["d"]["in"].size());
        TEST_ASSERT_EQUAL_UINT(1, d["d"]["n"].as<unsigned>());
        TEST_ASSERT_EQUAL_INT(0, d["d"]["emp"].as<int>());
        TEST_ASSERT_TRUE(d["d"]["trip"].isNull());
    }
    // 10 min empty scan still fires too.
    now_ms = 10000 + 600000;
    epoch_s = 1764400610;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Empty), static_cast<int>(logic.active_scan_why()));
    run_scan_rounds(logic, now_ms, epoch_s, {});
    TEST_ASSERT_EQUAL_INT(2, log.count_kind("SCAN"));

    // Bug 2: M8R.26 auto-start (trip_id 0 -> >0 while ign_on_) preserves onboard cards, hold-offs & prev_scan baseline.
    EventLog log2;
    logic = RevRLogic(EventLog::sink, &log2, g_tx_buf, sizeof g_tx_buf, cfg);
    now_ms = 0;
    epoch_s = 1764401000;
    logic.on_ignition(true, now_ms, epoch_s);
    const Uid a = epc(1), b = epc(2), c = epc(3);
    TEST_ASSERT_TRUE(logic.on_tag_read(a, Antenna::Door, -45, now_ms, epoch_s));
    TEST_ASSERT_TRUE(logic.on_tag_read(b, Antenna::Door, -45, now_ms, epoch_s));
    TEST_ASSERT_FALSE(logic.on_tag_read(c, Antenna::Door, -65, now_ms, epoch_s));   // AtDoor
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, {a, b});
    const std::uint32_t pre_scan_id = logic.prev_scan_id();
    TEST_ASSERT_NOT_EQUAL(0, pre_scan_id);

    // Server auto-starts trip 500 (FromSchool, expected=3): 2*2 > 3 triggers Campus half-scan on next tick!
    logic.set_trip(500, RouteDir::FromSchool, 3);
    TEST_ASSERT_EQUAL_UINT32(pre_scan_id, logic.prev_scan_id());
    TEST_ASSERT_EQUAL_UINT16(2, logic.distinct_seen_in());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(a)->state));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(b)->state));
    TEST_ASSERT_TRUE(logic.find_card(a)->has_hold());
    TEST_ASSERT_NOT_NULL(logic.find_card(c));

    now_ms += 100;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Campus), static_cast<int>(logic.active_scan_why()));
    run_scan_rounds(logic, now_ms, epoch_s, {a, b});
    {
        JsonDocument d = log2.parse(log2.evs.size() - 1);
        TEST_ASSERT_EQUAL_UINT32(pre_scan_id, d["d"]["pv"].as<std::uint32_t>());
        TEST_ASSERT_EQUAL_UINT32(500, d["d"]["trip"].as<std::uint32_t>());
    }

    // Switching between two different non-zero trips performs a full reset.
    logic.set_trip(501, RouteDir::ToSchool, 10);
    TEST_ASSERT_EQUAL_UINT32(0, logic.prev_scan_id());
    TEST_ASSERT_EQUAL_UINT(0, logic.card_count());
    TEST_ASSERT_EQUAL_UINT16(0, logic.distinct_seen_in());
}

static bool school_epc_only(const Uid& uid, void* ctx) {
    if (ctx != nullptr) ++(*static_cast<int*>(ctx));
    return uid.len == 16 && uid.b[0] == 0xE2 && uid.b[1] == 0x80 && uid.b[2] == 0x11 && uid.b[3] == 0x60;
}

static Uid fastag(std::uint16_t n) {
    char hex[25];
    std::snprintf(hex, sizeof hex, "34161FA8203289720000%04X", static_cast<unsigned>(n));
    Uid u;
    TEST_ASSERT_TRUE(uid_from_hex(hex, u));
    return u;
}

static void test_card_filter_and_three_tier_fastag_eviction() {
    EventLog log;
    ScanSettings cfg;
    cfg.dur_s = 4;
    cfg.win_s = 10;
    cfg.hold_s = 60;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    int filter_calls = 0;
    logic.set_card_filter(school_epc_only, &filter_calls);
    logic.on_ignition(true, 0, 1764402000);

    // FASTag ignored in DoorWatch without consuming any slot.
    TEST_ASSERT_FALSE(logic.on_tag_read(fastag(1), Antenna::Door, -35, 100, 1764402000));
    TEST_ASSERT_EQUAL_INT(1, filter_calls);
    TEST_ASSERT_EQUAL_UINT(0, logic.card_count());
    // FASTag ignored in CabinScan too; school EPC accepted.
    TEST_ASSERT_TRUE(logic.on_scan_button(200, 1764402000));
    std::uint32_t now_ms = 200;
    std::uint32_t epoch_s = 1764402000;
    run_scan_rounds(logic, now_ms, epoch_s, {fastag(2), epc(1)});
    {
        JsonDocument d = log.parse(log.evs.size() - 1);
        TEST_ASSERT_EQUAL_UINT(1, d["d"]["n"].as<unsigned>());
        TEST_ASSERT_EQUAL_UINT(1, d["d"]["in"].size());
    }

    // Without CardFilter: verify 3-tier eviction under 128-slot saturation.
    // 1) Tier 3 protects real student (In or bounced AtDoor with prior_state == In) against 200 transient FASTags.
    logic = RevRLogic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    logic.set_trip(600, RouteDir::ToSchool, 10);
    now_ms = 1000;
    epoch_s = 1764403000;
    logic.on_ignition(true, now_ms, epoch_s);
    const Uid rider = epc(99);
    TEST_ASSERT_TRUE(logic.on_tag_read(rider, Antenna::Door, -45, now_ms, epoch_s));
    now_ms += 61000;   // hold expires; give 1 weak bounce -> AtDoor with prior_state == In
    epoch_s += 61;
    TEST_ASSERT_FALSE(logic.on_tag_read(rider, Antenna::Door, -70, now_ms, epoch_s));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::AtDoor), static_cast<int>(logic.find_card(rider)->state));
    // Flood with 200 single-read transient FASTags; oldest transient AtDoor gets evicted, rider NEVER evicted!
    for (std::uint16_t i = 1; i <= 200; ++i) {
        TEST_ASSERT_FALSE(logic.on_tag_read(fastag(i), Antenna::Door, -70, now_ms + i, epoch_s));
    }
    TEST_ASSERT_EQUAL_UINT(kMaxScanList, logic.card_count());
    TEST_ASSERT_NOT_NULL(logic.find_card(rider));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(rider)->prior_state));
    TEST_ASSERT_NULL(logic.find_card(fastag(1)));     // oldest evicted
    TEST_ASSERT_NOT_NULL(logic.find_card(fastag(200)));

    // 2) Student's 1st weak read survives 70 more transient FASTags (FIFO eviction) and qualifies on 2nd read.
    const Uid student = epc(100);
    now_ms += 250;
    TEST_ASSERT_FALSE(logic.on_tag_read(student, Antenna::Door, -70, now_ms, epoch_s));
    for (std::uint16_t i = 201; i <= 270; ++i) {
        TEST_ASSERT_FALSE(logic.on_tag_read(fastag(i), Antenna::Door, -70, now_ms + (i - 200), epoch_s));
    }
    TEST_ASSERT_NOT_NULL(logic.find_card(student));
    TEST_ASSERT_TRUE(logic.on_tag_read(student, Antenna::Door, -70, now_ms + 80, epoch_s));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(student)->state));

    // 3) Tier 1 prefers Out (!has_hold && !seen_in_trip) over Tier 2 Out (seen_in_trip / has_hold), and all In never evict.
    logic = RevRLogic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    now_ms = 1000;
    epoch_s = 1764404000;
    logic.on_ignition(true, now_ms, epoch_s);
    const Uid tier2_hold = epc(1);
    const Uid tier2_seen = epc(2);
    const Uid tier1_old = epc(3);
    // Board & alight tier2_seen, then let hold expire (stays Out with has_hold=false, seen_in_trip=true).
    TEST_ASSERT_TRUE(logic.on_tag_read(tier2_hold, Antenna::Door, -45, now_ms, epoch_s));
    TEST_ASSERT_TRUE(logic.on_tag_read(tier2_seen, Antenna::Door, -45, now_ms, epoch_s));
    TEST_ASSERT_TRUE(logic.on_tag_read(tier2_seen, Antenna::Door, -45, now_ms + 60000, epoch_s));
    now_ms += 120001;
    epoch_s += 120;
    logic.tick(now_ms, epoch_s);
    // Now alight tier2_hold so it stays Out with active has_hold=true and seen_in_trip=true.
    TEST_ASSERT_TRUE(logic.on_tag_read(tier2_hold, Antenna::Door, -45, now_ms, epoch_s));
    TEST_ASSERT_TRUE(logic.find_card(tier2_hold)->has_hold());
    TEST_ASSERT_FALSE(logic.find_card(tier2_seen)->has_hold());
    // tier1_old gets 1 weak read and expires back to Out (!has_hold, !seen_in_trip).
    TEST_ASSERT_FALSE(logic.on_tag_read(tier1_old, Antenna::Door, -70, now_ms, epoch_s));
    now_ms += 11000;
    epoch_s += 11;
    logic.tick(now_ms, epoch_s);
    // Fill remaining 125 slots with CardState::In students.
    for (std::uint16_t i = 10; i < 135; ++i) {
        TEST_ASSERT_TRUE(logic.on_tag_read(epc(i), Antenna::Door, -45, now_ms, epoch_s));
    }
    TEST_ASSERT_EQUAL_UINT(kMaxScanList, logic.card_count());
    // 1st eviction removes tier1_old; 2nd removes tier2_seen (Out, !has_hold); 3rd removes tier2_hold (Out, has_hold).
    TEST_ASSERT_TRUE(logic.on_tag_read(epc(200), Antenna::Door, -45, now_ms + 1, epoch_s));
    TEST_ASSERT_NULL(logic.find_card(tier1_old));
    TEST_ASSERT_NOT_NULL(logic.find_card(tier2_seen));
    TEST_ASSERT_NOT_NULL(logic.find_card(tier2_hold));
    TEST_ASSERT_TRUE(logic.on_tag_read(epc(201), Antenna::Door, -45, now_ms + 2, epoch_s));
    TEST_ASSERT_NULL(logic.find_card(tier2_seen));
    TEST_ASSERT_NOT_NULL(logic.find_card(tier2_hold));
    TEST_ASSERT_TRUE(logic.on_tag_read(epc(202), Antenna::Door, -45, now_ms + 3, epoch_s));
    TEST_ASSERT_NULL(logic.find_card(tier2_hold));
    // Now all 128 slots are CardState::In -> 129th card is dropped, ZERO In riders evicted!
    TEST_ASSERT_FALSE(logic.on_tag_read(epc(203), Antenna::Door, -45, now_ms + 4, epoch_s));
    TEST_ASSERT_NULL(logic.find_card(epc(203)));
    TEST_ASSERT_NOT_NULL(logic.find_card(epc(10)));
}

static void test_delta_overflow_falls_back_to_full_scan() {
    EventLog log;
    ScanSettings cfg;
    cfg.dur_s = 4;
    static char buf_journal[JOURNAL_RECORD_MAX];
    TEST_ASSERT_EQUAL_UINT(4608, sizeof buf_journal);
    static RevRLogic logic(EventLog::sink, &log, buf_journal, sizeof buf_journal, cfg);
    logic.set_trip(700, RouteDir::ToSchool, 128);
    std::uint32_t now_ms = 0;
    std::uint32_t epoch_s = 1764405000;
    logic.on_ignition(true, now_ms, epoch_s);

    std::vector<Uid> first_batch, second_batch;
    for (std::uint16_t i = 0; i < 128; ++i) first_batch.push_back(epc(i));
    for (std::uint16_t i = 128; i < 256; ++i) second_batch.push_back(epc(i));

    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, first_batch);
    TEST_ASSERT_EQUAL_UINT32(1, logic.prev_scan_id());

    // Disjoint 128-out + 128-in delta (~9 KB) overflows 4608 B -> automatic fallback to full-list SCAN (pv absent)!
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, second_batch);
    TEST_ASSERT_EQUAL_UINT32(0, logic.encode_errors());
    TEST_ASSERT_EQUAL_UINT32(2, logic.prev_scan_id());
    {
        JsonDocument d = log.parse(log.evs.size() - 1);
        TEST_ASSERT_EQUAL_UINT32(2, d["d"]["id"].as<std::uint32_t>());
        TEST_ASSERT_TRUE(d["d"]["pv"].isNull());
        TEST_ASSERT_EQUAL_UINT(128, d["d"]["in"].size());
        TEST_ASSERT_EQUAL_UINT(128, d["d"]["n"].as<unsigned>());
    }
}

static void test_cabin_scan_newly_in_arms_holdoff() {
    EventLog log;
    ScanSettings cfg;
    cfg.dur_s = 4;
    cfg.hold_s = 60;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    logic.set_trip(710, RouteDir::ToSchool, 10);
    std::uint32_t now_ms = 0;
    std::uint32_t epoch_s = 1764406000;
    logic.on_ignition(true, now_ms, epoch_s);

    const Uid a = epc(55);
    const Uid b = epc(56);
    TEST_ASSERT_TRUE(logic.on_tag_read(b, Antenna::Door, -45, now_ms, epoch_s));
    now_ms = 50000;   // b has 10 s hold left
    epoch_s += 50;
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms, epoch_s));
    run_scan_rounds(logic, now_ms, epoch_s, {a, b});   // finishes at now_ms = 54000

    // Card a was newly promoted to In by cabin scan -> hold_s (60 s) armed from 54000.
    TEST_ASSERT_TRUE(logic.find_card(a)->has_hold());
    TEST_ASSERT_FALSE(logic.on_tag_read(a, Antenna::Door, -40, now_ms + 59999U, epoch_s + 59U));
    TEST_ASSERT_TRUE(logic.on_tag_read(a, Antenna::Door, -40, now_ms + 60000U, epoch_s + 60U));
    // Card b was already In before the scan -> its original hold from t=0 expires at 60000, not 114000!
    TEST_ASSERT_TRUE(logic.on_tag_read(b, Antenna::Door, -40, 60000U, 1764406060U));
}

static void test_depart_scan_retries_after_campus_gate_stop() {
    EventLog log;
    ScanSettings cfg;
    cfg.dur_s = 4;
    cfg.delay_s = 20;
    MotionConfig mcfg{5, 5};
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg, mcfg);
    logic.set_trip(720, RouteDir::FromSchool, 30);
    std::uint32_t now_ms = 0;
    std::uint32_t epoch_s = 1764407000;
    logic.on_ignition(true, now_ms, epoch_s);

    // Creep forward to campus gate, stop after 6 s (before 20 s delay_s completes).
    logic.on_accel(true, now_ms, epoch_s);
    now_ms += 5000;
    epoch_s += 5;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.is_moving());
    now_ms += 6000;
    epoch_s += 6;
    logic.on_accel(false, now_ms, epoch_s);
    now_ms += 5000;
    epoch_s += 5;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_FALSE(logic.is_moving());
    now_ms += 25000;
    epoch_s += 25;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_EQUAL_INT(0, log.count_kind("SCAN"));   // Depart cancelled before starting

    // Pull onto highway -> 20 s later Depart MUST still fire!
    logic.on_accel(true, now_ms, epoch_s);
    now_ms += 5000;
    epoch_s += 5;
    logic.tick(now_ms, epoch_s);
    now_ms += 20000;
    epoch_s += 20;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Depart), static_cast<int>(logic.active_scan_why()));
    run_scan_rounds(logic, now_ms, epoch_s, {epc(1)});

    // After Depart completes, the next stop move-off emits "stop".
    logic.on_accel(false, now_ms, epoch_s);
    now_ms += 5000;
    epoch_s += 5;
    logic.tick(now_ms, epoch_s);
    logic.on_accel(true, now_ms, epoch_s);
    now_ms += 5000;
    epoch_s += 5;
    logic.tick(now_ms, epoch_s);
    now_ms += 20000;
    epoch_s += 20;
    logic.tick(now_ms, epoch_s);
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Stop), static_cast<int>(logic.active_scan_why()));
}

static void test_cranking_brownout_retries_campus_scan() {
    EventLog log;
    ScanSettings cfg;
    cfg.dur_s = 4;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    logic.set_trip(730, RouteDir::FromSchool, 30);
    std::uint32_t now_ms = 0;
    std::uint32_t epoch_s = 1764408000;
    logic.on_ignition(true, now_ms, epoch_s);

    // Card #1 boards -> starts Campus scan; starter cranking drops IGN_OFF 1 s later, cancelling it.
    TEST_ASSERT_TRUE(logic.on_tag_read(epc(1), Antenna::Door, -45, now_ms, epoch_s));
    TEST_ASSERT_TRUE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Campus), static_cast<int>(logic.active_scan_why()));
    now_ms += 1000;
    epoch_s += 1;
    logic.on_ignition(false, now_ms, epoch_s);
    TEST_ASSERT_FALSE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(0, log.count_kind("SCAN"));

    // 1 s later IGN_ON recovers -> Campus scan immediately retries!
    now_ms += 1000;
    epoch_s += 1;
    logic.on_ignition(true, now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.scan_active());
    TEST_ASSERT_EQUAL_INT(static_cast<int>(ScanWhy::Campus), static_cast<int>(logic.active_scan_why()));
    run_scan_rounds(logic, now_ms, epoch_s, {epc(1)});
    TEST_ASSERT_EQUAL_INT(1, log.count_kind("SCAN"));
    {
        JsonDocument d = log.parse(log.evs.size() - 1);
        TEST_ASSERT_EQUAL_STRING("camp", d["d"]["why"].as<const char*>());
    }

    // Once completed, another ignition cycle does NOT spuriously re-trigger Campus.
    logic.on_ignition(false, now_ms + 1000, epoch_s + 1);
    logic.on_ignition(true, now_ms + 2000, epoch_s + 2);
    TEST_ASSERT_FALSE(logic.scan_active());
}

static void test_parked_button_battery_guard() {
    EventLog log;
    ScanSettings cfg;
    cfg.dur_s = 4;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    std::uint32_t now_ms = 0;
    std::uint32_t epoch_s = 1764409000;

    // Cold boot: button refused.
    TEST_ASSERT_FALSE(logic.on_scan_button(now_ms, epoch_s));
    TEST_ASSERT_FALSE(logic.scan_active());

    // After IGN_OFF, inside 2..10 min empty-scan window: button allowed.
    logic.on_ignition(true, now_ms, epoch_s);
    now_ms += 5000;
    epoch_s += 5;
    logic.on_ignition(false, now_ms, epoch_s);
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms + 1000, epoch_s + 1));
    now_ms += 1000;
    epoch_s += 1;
    run_scan_rounds(logic, now_ms, epoch_s, {});
    TEST_ASSERT_EQUAL_INT(static_cast<int>(RfMode::Idle), static_cast<int>(logic.rf_state().mode));

    // Fire 2 min empty scan, button still allowed before 10 min empty scan.
    now_ms = 5000 + 120000;
    epoch_s = 1764409125;
    logic.tick(now_ms, epoch_s);
    run_scan_rounds(logic, now_ms, epoch_s, {});
    TEST_ASSERT_TRUE(logic.on_scan_button(now_ms + 1000, epoch_s + 1));
    now_ms += 1000;
    epoch_s += 1;
    run_scan_rounds(logic, now_ms, epoch_s, {});

    // After 10 min empty scan completes, parked cold button is refused!
    now_ms = 5000 + 600000;
    epoch_s = 1764409605;
    logic.tick(now_ms, epoch_s);
    run_scan_rounds(logic, now_ms, epoch_s, {});
    TEST_ASSERT_FALSE(logic.on_scan_button(now_ms + 60000, epoch_s + 60));
    TEST_ASSERT_FALSE(logic.scan_active());
}

static void test_door_watch_requires_door_antenna() {
    EventLog log;
    ScanSettings cfg;
    static RevRLogic logic(EventLog::sink, &log, g_tx_buf, sizeof g_tx_buf, cfg);
    logic.set_trip(740, RouteDir::ToSchool, 10);
    logic.on_ignition(true, 0, 1764410000);
    log.clear();

    const Uid a = epc(77);
    // Strong C1/C2/C3 reads cannot board an Out card or allocate a slot.
    for (Antenna ant : {Antenna::C1, Antenna::C2, Antenna::C3}) {
        TEST_ASSERT_FALSE(logic.on_tag_read(a, ant, -40, 1000, 1764410001));
    }
    TEST_ASSERT_EQUAL_UINT(0, logic.card_count());
    // Weak Door read + strong C1 read does NOT qualify either.
    TEST_ASSERT_FALSE(logic.on_tag_read(a, Antenna::Door, -70, 2000, 1764410002));
    TEST_ASSERT_FALSE(logic.on_tag_read(a, Antenna::C1, -40, 2500, 1764410002));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::AtDoor), static_cast<int>(logic.find_card(a)->state));
    // Strong Door read boards card.
    TEST_ASSERT_TRUE(logic.on_tag_read(a, Antenna::Door, -45, 3000, 1764410003));
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(a)->state));
    // After hold_s expires, strong C1/C2/C3 reads must NEVER flip In -> Out!
    for (Antenna ant : {Antenna::C1, Antenna::C2, Antenna::C3}) {
        TEST_ASSERT_FALSE(logic.on_tag_read(a, ant, -40, 70000, 1764410070));
    }
    TEST_ASSERT_EQUAL_INT(static_cast<int>(CardState::In), static_cast<int>(logic.find_card(a)->state));
    TEST_ASSERT_EQUAL_INT(1, log.count_kind("DOOR"));
}

int main() {
    UNITY_BEGIN();
    RUN_TEST(test_memory_budget_and_wraparound);
    RUN_TEST(test_card_door_transitions_and_holdoff);
    RUN_TEST(test_sp4t_antenna_never_switches_mid_round);
    RUN_TEST(test_motion_ignition_and_empty_scans);
    RUN_TEST(test_scan_delta_and_missed_scan_hysteresis);
    RUN_TEST(test_from_school_three_departure_scans);
    RUN_TEST(test_full_128_epc_scan_and_buffer_guard);
    RUN_TEST(test_set_trip_preserves_empty_scans_and_m8r26_prestart);
    RUN_TEST(test_card_filter_and_three_tier_fastag_eviction);
    RUN_TEST(test_delta_overflow_falls_back_to_full_scan);
    RUN_TEST(test_cabin_scan_newly_in_arms_holdoff);
    RUN_TEST(test_depart_scan_retries_after_campus_gate_stop);
    RUN_TEST(test_cranking_brownout_retries_campus_scan);
    RUN_TEST(test_parked_button_battery_guard);
    RUN_TEST(test_door_watch_requires_door_antenna);
    return UNITY_END();
}
