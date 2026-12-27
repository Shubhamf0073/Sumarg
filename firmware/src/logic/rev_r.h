// Rev R UHF boarding unit state machine (M8R.6, docs/05 §3, docs/12 §0, docs/13, docs/02 A33/A35).
// Pure C++17: zero Arduino/ESP-IDF headers, zero heap allocations, zero GPIO pins (M8R.21).
// Designed to fit comfortably in ESP32-S3-MINI-1-N8 internal SRAM (no PSRAM).
#pragma once
#include <array>
#include <cstddef>
#include <cstdint>

#include "codec.h"

namespace sf {

enum class Antenna : std::uint8_t { Door = 0, C1 = 1, C2 = 2, C3 = 3 };

enum class RfMode : std::uint8_t { Idle, DoorWatch, CabinScan };

// Current RF/SP4T hardware state. Invariant: while round_active is true, antenna, mode and power_dbm never change.
struct RfState {
    RfMode mode = RfMode::Idle;
    Antenna antenna = Antenna::Door;
    std::uint8_t power_dbm = 0;   // 0 while Idle
    bool round_active = false;
};

enum class CardState : std::uint8_t { Out, AtDoor, In };

struct MotionConfig {
    std::uint16_t move_confirm_s = 5;   // sustained accel activity before Stopped -> Moving
    std::uint16_t stop_confirm_s = 5;   // sustained stillness before Moving -> Stopped
};

// Per-card tracking slot (32 bytes exact).
struct CardEntry {
    std::uint32_t win_start_ms = 0;
    std::uint32_t hold_start_ms = 0;
    std::int16_t peak_rssi = kNoRssi;
    std::uint8_t win_reads = 0;
    std::uint8_t missed_scans = 0;
    CardState state = CardState::Out;
    CardState prior_state = CardState::Out;
    // Bits 0..1: first_ant, 2..3: last_ant, 4: has_hold, 5: seen_in_trip.
    std::uint8_t flags = 0;
    Uid uid{};

    Antenna first_ant() const { return static_cast<Antenna>(flags & 0x03U); }
    void set_first_ant(Antenna a) {
        flags = static_cast<std::uint8_t>((flags & ~0x03U) | (static_cast<std::uint8_t>(a) & 0x03U));
    }
    Antenna last_ant() const { return static_cast<Antenna>((flags >> 2) & 0x03U); }
    void set_last_ant(Antenna a) {
        flags = static_cast<std::uint8_t>((flags & ~0x0CU) | ((static_cast<std::uint8_t>(a) & 0x03U) << 2));
    }
    bool has_hold() const { return (flags & 0x10U) != 0; }
    void set_has_hold(bool v) { flags = v ? static_cast<std::uint8_t>(flags | 0x10U) : static_cast<std::uint8_t>(flags & ~0x10U); }
    bool seen_in_trip() const { return (flags & 0x20U) != 0; }
    void set_seen_in_trip(bool v) {
        flags = v ? static_cast<std::uint8_t>(flags | 0x20U) : static_cast<std::uint8_t>(flags & ~0x20U);
    }
};
static_assert(sizeof(CardEntry) == 32, "CardEntry must stay <= 32 bytes for N8 SRAM");

// Invoked synchronously with each encoded v1 JSON event (valid only during the callback).
using EventSink = void (*)(const char* json, std::size_t len, void* ctx);

// Optional card predicate (e.g., school EPC prefix filter against highway FASTags). Return false to ignore UID.
using CardFilter = bool (*)(const Uid& uid, void* ctx);

// Rev R logic core. Caller owns tx_buf (static on MCU; >= 4608 B for a full 128-card EPC-128 scan — deltas that
// overflow tx_buf fall back automatically to a full-list SCAN; >= 9216 B avoids fallback on extreme 128+128 swaps).
class RevRLogic {
public:
    static constexpr std::size_t kScanQueueCap = 4;

    RevRLogic(EventSink sink, void* ctx, char* tx_buf, std::size_t tx_cap,
              ScanSettings scan = {}, MotionConfig motion = {});

    // Configuration & trip lifecycle (safe during active rounds: RF state updates wait for end_round).
    void set_scan_settings(const ScanSettings& scan);
    const ScanSettings& scan_settings() const { return scan_; }
    void set_motion_config(const MotionConfig& motion) { motion_ = motion; }
    const MotionConfig& motion_config() const { return motion_; }
    // Optional filter applied before slot allocation or curr_scan_ insertion. Default nullptr accepts all valid UIDs.
    void set_card_filter(CardFilter fn, void* filter_ctx = nullptr);

    // Trip lifecycle. Preserves pending/active/queued Empty safety scans on trip end, and preserves pre-start
    // onboard cards/baseline when attaching a newly auto-started trip_id > 0 from trip_id == 0 while ign_on_ (M8R.26).
    void set_trip(std::uint32_t trip_id, RouteDir dir, std::uint16_t expected_riders);
    std::uint32_t trip_id() const { return trip_id_; }
    RouteDir trip_dir() const { return trip_dir_; }

    // Resume monotonic counters from journal after reboot (M8R.23). 0 is normalised to 1.
    void set_seq(std::uint32_t next_seq) { next_seq_ = next_seq == 0 ? 1 : next_seq; }
    void set_scan_id(std::uint32_t next_id) { next_scan_id_ = next_id == 0 ? 1 : next_id; }

    // Hardware inputs (now_ms: monotonic ms, wrap-safe; epoch_s: event timestamp in seconds).
    void on_ignition(bool ign_on, std::uint32_t now_ms, std::uint32_t epoch_s);
    void on_accel(bool active, std::uint32_t now_ms, std::uint32_t epoch_s);
    // Returns true if this read triggered a qualified DOOR event.
    bool on_tag_read(const Uid& uid, Antenna ant, std::int16_t rssi_dbm, std::uint32_t now_ms, std::uint32_t epoch_s);
    // Door-pod "scan now" button; returns true if a Button cabin scan was started or queued.
    bool on_scan_button(std::uint32_t now_ms, std::uint32_t epoch_s);
    void tick(std::uint32_t now_ms, std::uint32_t epoch_s);

    // SP4T & R300 inventory round gating: antenna/mode/power only change when round_active is false.
    bool begin_round(std::uint32_t now_ms);
    void end_round(std::uint32_t now_ms, std::uint32_t epoch_s);
    const RfState& rf_state() const { return rf_; }

    // Observable state for drivers and host tests.
    bool ignition_on() const { return ign_on_; }
    bool is_moving() const { return moving_; }
    bool scan_active() const { return scan_active_; }
    ScanWhy active_scan_why() const { return scan_why_; }
    std::uint32_t prev_scan_id() const { return prev_scan_id_; }
    std::uint32_t next_seq() const { return next_seq_; }
    std::uint32_t next_scan_id() const { return next_scan_id_; }
    std::uint32_t led_pulses() const { return led_pulses_; }
    bool take_led_pulse();
    std::uint32_t encode_errors() const { return encode_errors_; }
    std::size_t card_count() const { return card_count_; }
    std::uint16_t distinct_seen_in() const { return distinct_seen_in_; }
    const CardEntry* find_card(const Uid& uid) const;

private:
    static bool elapsed(std::uint32_t now_ms, std::uint32_t since_ms, std::uint32_t dur_ms) {
        return static_cast<std::uint32_t>(now_ms - since_ms) >= dur_ms;
    }

    RfMode desired_mode() const;
    void apply_mode(RfMode mode);
    void advance_antenna();
    void emit_tx(int len);
    void emit_motion(bool stopped, std::uint32_t epoch_s);
    void emit_ignition(bool on, std::uint32_t epoch_s);
    void enter_moving(std::uint32_t now_ms, std::uint32_t epoch_s);
    void enter_stopped(std::uint32_t now_ms, std::uint32_t epoch_s);

    CardEntry* find_card_mut(const Uid& uid);
    CardEntry* find_or_alloc_card(const Uid& uid, bool allow_evict, std::uint32_t now_ms);
    void expire_at_door_cards(std::uint32_t now_ms);
    void expire_all_at_door_to_prior();
    void insert_curr_scan(const Uid& uid);
    bool contains_sorted(const std::array<Uid, kMaxScanList>& list, std::size_t n, const Uid& uid) const;

    void enqueue_scan(ScanWhy why);
    bool pop_scan(ScanWhy& out);
    bool has_queued_scan(ScanWhy why) const;
    bool has_pending_empty_scans() const;
    void request_scan(ScanWhy why, std::uint32_t now_ms);
    void start_scan(ScanWhy why, std::uint32_t now_ms);
    void finalize_scan(std::uint32_t now_ms, std::uint32_t epoch_s);
    void cancel_active_and_queued_scans();
    void maybe_trigger_campus_half_scan(std::uint32_t now_ms);
    void schedule_empty_scans(std::uint32_t now_ms);

    EventSink sink_ = nullptr;
    void* ctx_ = nullptr;
    CardFilter card_filter_ = nullptr;
    void* card_filter_ctx_ = nullptr;
    char* tx_buf_ = nullptr;
    std::size_t tx_cap_ = 0;

    ScanSettings scan_{};
    MotionConfig motion_{};
    RfState rf_{};

    std::uint32_t trip_id_ = 0;
    RouteDir trip_dir_ = RouteDir::Unknown;
    std::uint16_t expected_riders_ = 0;
    std::uint16_t distinct_seen_in_ = 0;
    bool campus_board_scan_fired_ = false;
    bool campus_board_scan_done_ = false;
    bool campus_half_scan_fired_ = false;
    bool campus_check_pending_ = false;
    bool depart_scan_done_ = false;

    bool ign_on_ = false;
    bool moving_ = false;
    bool accel_active_ = false;
    bool move_timing_ = false;
    bool still_timing_ = false;
    std::uint32_t move_since_ms_ = 0;
    std::uint32_t still_since_ms_ = 0;

    bool scan_active_ = false;
    bool scan_finish_pending_ = false;
    bool cancel_scan_pending_ = false;
    bool mode_sync_pending_ = false;
    ScanWhy scan_why_ = ScanWhy::Stop;
    std::uint32_t scan_start_ms_ = 0;

    bool scan_scheduled_ = false;
    ScanWhy scan_sched_why_ = ScanWhy::Stop;
    std::uint32_t scan_sched_start_ms_ = 0;
    std::uint32_t scan_sched_delay_ms_ = 0;

    std::array<ScanWhy, kScanQueueCap> scan_queue_{};
    std::uint8_t scan_queue_head_ = 0;
    std::uint8_t scan_queue_count_ = 0;

    std::uint32_t empty_base_ms_ = 0;
    std::array<std::uint32_t, kMaxEmptyScans> empty_due_ms_{};
    std::array<bool, kMaxEmptyScans> empty_fired_{};
    std::uint8_t empty_pending_count_ = 0;

    std::uint32_t next_seq_ = 1;
    std::uint32_t next_scan_id_ = 1;
    std::uint32_t prev_scan_id_ = 0;
    std::uint32_t led_pulses_ = 0;
    bool led_pulse_pending_ = false;
    std::uint32_t encode_errors_ = 0;

    std::size_t card_count_ = 0;
    std::array<CardEntry, kMaxScanList> cards_{};

    std::size_t prev_scan_count_ = 0;
    std::size_t curr_scan_count_ = 0;
    std::array<Uid, kMaxScanList> prev_scan_{};
    std::array<Uid, kMaxScanList> curr_scan_{};
    std::array<Uid, kMaxScanList> diff_in_{};
    std::array<Uid, kMaxScanList> diff_out_{};
};

static_assert(sizeof(RevRLogic) <= 16384, "RevRLogic must fit comfortably in ESP32-S3-MINI-1-N8 SRAM (no PSRAM)");

}  // namespace sf
