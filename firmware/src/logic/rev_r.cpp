// Implementation of Rev R pure C++17 boarding logic (M8R.6). Zero heap allocations, zero Arduino/IDF headers.
#include "rev_r.h"

#include <algorithm>
#include <cstring>

namespace sf {

namespace {

std::uint32_t sec_to_ms(std::uint32_t s) { return s * 1000U; }

bool valid_rssi(std::int16_t rssi_dbm) { return rssi_dbm >= -127 && rssi_dbm <= 0; }

}  // namespace

RevRLogic::RevRLogic(EventSink sink, void* ctx, char* tx_buf, std::size_t tx_cap, ScanSettings scan,
                     MotionConfig motion)
    : sink_(sink), ctx_(ctx), tx_buf_(tx_buf), tx_cap_(tx_cap), scan_(scan), motion_(motion) {}

void RevRLogic::set_scan_settings(const ScanSettings& scan) {
    scan_ = scan;
    if (scan_.empty_count > kMaxEmptyScans) scan_.empty_count = static_cast<std::uint8_t>(kMaxEmptyScans);
    if (rf_.round_active) {
        mode_sync_pending_ = true;
        return;
    }
    if (rf_.mode == RfMode::DoorWatch) rf_.power_dbm = scan_.pwr_door_dbm;
    else if (rf_.mode == RfMode::CabinScan) rf_.power_dbm = scan_.pwr_cabin_dbm;
}

void RevRLogic::set_card_filter(CardFilter fn, void* filter_ctx) {
    card_filter_ = fn;
    card_filter_ctx_ = filter_ctx;
}

void RevRLogic::set_trip(std::uint32_t trip_id, RouteDir dir, std::uint16_t expected_riders) {
    const bool attach_prestart = (trip_id_ == 0 && trip_id != 0 && ign_on_);
    const bool same_active_trip = (trip_id_ != 0 && trip_id == trip_id_);
    const bool empty_active = (scan_active_ && scan_why_ == ScanWhy::Empty);

    trip_id_ = trip_id;
    trip_dir_ = dir;
    expected_riders_ = expected_riders;

    if (attach_prestart || same_active_trip) {
        std::uint16_t seen = 0;
        for (std::size_t i = 0; i < card_count_; ++i) {
            if (cards_[i].state == CardState::In) {
                cards_[i].set_seen_in_trip(true);
                ++seen;
            }
        }
        distinct_seen_in_ = seen;
        if (trip_dir_ == RouteDir::FromSchool && !moving_) campus_check_pending_ = true;
        return;
    }

    // Full reset for a new trip or trip end (trip_id == 0).
    // Empty-bus child-safety scans (M8R.13) intentionally run with trip = 0 post-IGN_OFF: never cancel them.
    distinct_seen_in_ = 0;
    campus_board_scan_fired_ = false;
    campus_board_scan_done_ = false;
    campus_half_scan_fired_ = false;
    campus_check_pending_ = false;
    depart_scan_done_ = false;

    card_count_ = 0;
    prev_scan_id_ = 0;
    prev_scan_count_ = 0;
    if (!empty_active) curr_scan_count_ = 0;
    scan_scheduled_ = false;
    led_pulse_pending_ = false;
}

bool RevRLogic::take_led_pulse() {
    if (!led_pulse_pending_) return false;
    led_pulse_pending_ = false;
    return true;
}

RfMode RevRLogic::desired_mode() const {
    if (ign_on_ && !moving_) return RfMode::DoorWatch;
    return RfMode::Idle;
}

void RevRLogic::apply_mode(RfMode mode) {
    rf_.mode = mode;
    rf_.antenna = Antenna::Door;
    switch (mode) {
        case RfMode::Idle: rf_.power_dbm = 0; break;
        case RfMode::DoorWatch: rf_.power_dbm = scan_.pwr_door_dbm; break;
        case RfMode::CabinScan: rf_.power_dbm = scan_.pwr_cabin_dbm; break;
    }
}

void RevRLogic::advance_antenna() {
    if (rf_.mode == RfMode::DoorWatch) {
        rf_.antenna = (rf_.antenna == Antenna::Door) ? Antenna::C1 : Antenna::Door;
        rf_.power_dbm = scan_.pwr_door_dbm;
    } else if (rf_.mode == RfMode::CabinScan) {
        const auto next = static_cast<std::uint8_t>((static_cast<std::uint8_t>(rf_.antenna) + 1U) & 0x03U);
        rf_.antenna = static_cast<Antenna>(next);
        rf_.power_dbm = scan_.pwr_cabin_dbm;
    }
}

void RevRLogic::emit_tx(int len) {
    if (len <= 0 || tx_buf_ == nullptr || tx_cap_ == 0) {
        ++encode_errors_;
        return;
    }
    if (++next_seq_ == 0) next_seq_ = 1;
    if (sink_ != nullptr) sink_(tx_buf_, static_cast<std::size_t>(len), ctx_);
}

void RevRLogic::emit_motion(bool stopped, std::uint32_t epoch_s) {
    if (tx_buf_ == nullptr || tx_cap_ == 0) {
        ++encode_errors_;
        return;
    }
    emit_tx(encode_motion(tx_buf_, tx_cap_, next_seq_, epoch_s, stopped, trip_id_));
}

void RevRLogic::emit_ignition(bool on, std::uint32_t epoch_s) {
    if (tx_buf_ == nullptr || tx_cap_ == 0) {
        ++encode_errors_;
        return;
    }
    emit_tx(encode_ignition(tx_buf_, tx_cap_, next_seq_, epoch_s, on, trip_id_));
}

void RevRLogic::cancel_active_and_queued_scans() {
    scan_queue_head_ = 0;
    scan_queue_count_ = 0;
    scan_scheduled_ = false;
    scan_finish_pending_ = false;
    if (!scan_active_) return;
    if (rf_.round_active) {
        cancel_scan_pending_ = true;
    } else {
        scan_active_ = false;
        curr_scan_count_ = 0;
    }
}

void RevRLogic::schedule_empty_scans(std::uint32_t now_ms) {
    empty_base_ms_ = now_ms;
    const std::uint8_t n = scan_.empty_count <= kMaxEmptyScans ? scan_.empty_count : static_cast<std::uint8_t>(kMaxEmptyScans);
    empty_pending_count_ = n;
    for (std::uint8_t i = 0; i < n; ++i) {
        empty_due_ms_[i] = static_cast<std::uint32_t>(scan_.empty_m[i]) * 60000U;
        empty_fired_[i] = false;
    }
}

void RevRLogic::on_ignition(bool ign_on, std::uint32_t now_ms, std::uint32_t epoch_s) {
    if (ign_on == ign_on_) return;
    ign_on_ = ign_on;
    accel_active_ = false;
    move_timing_ = false;
    still_timing_ = false;

    if (ign_on_) {
        emit_ignition(true, epoch_s);
        empty_pending_count_ = 0;
        empty_fired_.fill(false);
        if (scan_active_ && scan_why_ == ScanWhy::Empty) {
            if (rf_.round_active) {
                cancel_scan_pending_ = true;
            } else {
                scan_active_ = false;
                scan_finish_pending_ = false;
                curr_scan_count_ = 0;
            }
        }
        // Drop any queued Empty scans before entering DoorWatch.
        std::array<ScanWhy, kScanQueueCap> kept{};
        std::uint8_t kept_n = 0;
        ScanWhy item = ScanWhy::Stop;
        while (pop_scan(item)) {
            if (item != ScanWhy::Empty && kept_n < kScanQueueCap) kept[kept_n++] = item;
        }
        scan_queue_ = kept;
        scan_queue_head_ = 0;
        scan_queue_count_ = kept_n;

        if (!scan_active_ || cancel_scan_pending_) {
            if (rf_.round_active) mode_sync_pending_ = true;
            else apply_mode(RfMode::DoorWatch);
        }
        // Cranking/brownout retry: re-trigger initial Campus scan if it was cancelled before completing.
        if (trip_dir_ == RouteDir::FromSchool && !moving_ && !depart_scan_done_ && !campus_board_scan_done_ &&
            (campus_board_scan_fired_ || distinct_seen_in_ > 0)) {
            campus_board_scan_fired_ = true;
            request_scan(ScanWhy::Campus, now_ms);
        }
    } else {
        if (moving_) {
            moving_ = false;
            emit_motion(true, epoch_s);
        }
        emit_ignition(false, epoch_s);
        expire_all_at_door_to_prior();
        cancel_active_and_queued_scans();
        schedule_empty_scans(now_ms);
        if (rf_.round_active) mode_sync_pending_ = true;
        else apply_mode(RfMode::Idle);
    }
}

void RevRLogic::enter_moving(std::uint32_t now_ms, std::uint32_t epoch_s) {
    moving_ = true;
    move_timing_ = false;
    still_timing_ = false;
    emit_motion(false, epoch_s);
    expire_all_at_door_to_prior();

    if (!scan_active_) {
        if (rf_.round_active) mode_sync_pending_ = true;
        else apply_mode(RfMode::Idle);
    }

    ScanWhy why = ScanWhy::Stop;
    if (trip_dir_ == RouteDir::FromSchool && !depart_scan_done_) {
        why = ScanWhy::Depart;
    }

    if (scan_.delay_s == 0) {
        scan_scheduled_ = false;
        if (why == ScanWhy::Depart &&
            ((scan_active_ && scan_why_ == ScanWhy::Depart && !cancel_scan_pending_) ||
             has_queued_scan(ScanWhy::Depart))) {
            return;
        }
        request_scan(why, now_ms);
    } else {
        scan_scheduled_ = true;
        scan_sched_why_ = why;
        scan_sched_start_ms_ = now_ms;
        scan_sched_delay_ms_ = sec_to_ms(scan_.delay_s);
    }
}

void RevRLogic::enter_stopped(std::uint32_t /*now_ms*/, std::uint32_t epoch_s) {
    moving_ = false;
    move_timing_ = false;
    still_timing_ = false;
    emit_motion(true, epoch_s);
    scan_scheduled_ = false;

    if (!scan_active_ && scan_queue_count_ == 0) {
        if (rf_.round_active) mode_sync_pending_ = true;
        else apply_mode(desired_mode());
    }
}

void RevRLogic::on_accel(bool active, std::uint32_t now_ms, std::uint32_t epoch_s) {
    accel_active_ = active;
    if (!ign_on_) {
        move_timing_ = false;
        still_timing_ = false;
        return;
    }
    if (!moving_) {
        if (active) {
            if (!move_timing_) {
                move_timing_ = true;
                move_since_ms_ = now_ms;
            }
            if (elapsed(now_ms, move_since_ms_, sec_to_ms(motion_.move_confirm_s))) {
                enter_moving(now_ms, epoch_s);
            }
        } else {
            move_timing_ = false;
        }
    } else {
        if (!active) {
            if (!still_timing_) {
                still_timing_ = true;
                still_since_ms_ = now_ms;
            }
            if (elapsed(now_ms, still_since_ms_, sec_to_ms(motion_.stop_confirm_s))) {
                enter_stopped(now_ms, epoch_s);
            }
        } else {
            still_timing_ = false;
        }
    }
}

CardEntry* RevRLogic::find_card_mut(const Uid& uid) {
    for (std::size_t i = 0; i < card_count_; ++i) {
        if (cards_[i].uid == uid) return &cards_[i];
    }
    return nullptr;
}

const CardEntry* RevRLogic::find_card(const Uid& uid) const {
    for (std::size_t i = 0; i < card_count_; ++i) {
        if (cards_[i].uid == uid) return &cards_[i];
    }
    return nullptr;
}

CardEntry* RevRLogic::find_or_alloc_card(const Uid& uid, bool allow_evict, std::uint32_t now_ms) {
    if (CardEntry* existing = find_card_mut(uid)) return existing;
    if (card_count_ < kMaxScanList) {
        CardEntry& slot = cards_[card_count_++];
        slot = CardEntry{};
        slot.uid = uid;
        return &slot;
    }
    if (!allow_evict) return nullptr;

    // 3-tier FASTag / foreign-UHF flood eviction (never evict CardState::In).
    // Tier 1: Out with !has_hold() && !seen_in_trip() (oldest win_start_ms).
    CardEntry* victim = nullptr;
    std::uint32_t best_age = 0;
    for (std::size_t i = 0; i < card_count_; ++i) {
        CardEntry& c = cards_[i];
        if (c.state == CardState::Out && !c.has_hold() && !c.seen_in_trip()) {
            const std::uint32_t age = now_ms - c.win_start_ms;
            if (victim == nullptr || age > best_age) {
                victim = &c;
                best_age = age;
            }
        }
    }

    // Tier 2: Any Out card (preferring !has_hold(), oldest win_start_ms / hold_start_ms).
    if (victim == nullptr) {
        bool best_no_hold = false;
        std::uint32_t best_hold_age = 0;
        for (std::size_t i = 0; i < card_count_; ++i) {
            CardEntry& c = cards_[i];
            if (c.state != CardState::Out) continue;
            const bool no_hold = !c.has_hold();
            const std::uint32_t hold_age = now_ms - c.hold_start_ms;
            const std::uint32_t win_age = now_ms - c.win_start_ms;
            if (victim == nullptr || (no_hold && !best_no_hold) ||
                (no_hold == best_no_hold &&
                 (no_hold ? (win_age > best_age)
                          : (hold_age > best_hold_age || (hold_age == best_hold_age && win_age > best_age))))) {
                victim = &c;
                best_no_hold = no_hold;
                best_hold_age = hold_age;
                best_age = win_age;
            }
        }
    }

    // Tier 3: Stale AtDoor card (win_reads <= 1, never evicting an In rider bounced to AtDoor).
    if (victim == nullptr) {
        for (std::size_t i = 0; i < card_count_; ++i) {
            CardEntry& c = cards_[i];
            if (c.state == CardState::AtDoor && c.prior_state != CardState::In && c.win_reads <= 1) {
                const std::uint32_t age = now_ms - c.win_start_ms;
                if (victim == nullptr || age > best_age) {
                    victim = &c;
                    best_age = age;
                }
            }
        }
    }

    if (victim == nullptr) return nullptr;
    *victim = CardEntry{};
    victim->uid = uid;
    return victim;
}

void RevRLogic::expire_at_door_cards(std::uint32_t now_ms) {
    const std::uint32_t win_ms = sec_to_ms(scan_.win_s);
    const std::uint32_t hold_ms = sec_to_ms(scan_.hold_s);
    for (std::size_t i = 0; i < card_count_; ++i) {
        CardEntry& c = cards_[i];
        if (c.has_hold() && elapsed(now_ms, c.hold_start_ms, hold_ms)) {
            c.set_has_hold(false);
        }
        if (c.state == CardState::AtDoor && elapsed(now_ms, c.win_start_ms, win_ms)) {
            c.state = c.prior_state;
            c.win_reads = 0;
        }
    }
}

void RevRLogic::expire_all_at_door_to_prior() {
    for (std::size_t i = 0; i < card_count_; ++i) {
        if (cards_[i].state == CardState::AtDoor) {
            cards_[i].state = cards_[i].prior_state;
            cards_[i].win_reads = 0;
        }
    }
}

void RevRLogic::insert_curr_scan(const Uid& uid) {
    auto first = curr_scan_.begin();
    auto last = curr_scan_.begin() + curr_scan_count_;
    auto it = std::lower_bound(first, last, uid);
    if (it != last && *it == uid) return;
    if (curr_scan_count_ >= kMaxScanList) return;
    const std::size_t pos = static_cast<std::size_t>(it - first);
    for (std::size_t i = curr_scan_count_; i > pos; --i) {
        curr_scan_[i] = curr_scan_[i - 1];
    }
    curr_scan_[pos] = uid;
    ++curr_scan_count_;
}

bool RevRLogic::contains_sorted(const std::array<Uid, kMaxScanList>& list, std::size_t n, const Uid& uid) const {
    auto first = list.begin();
    auto last = list.begin() + n;
    auto it = std::lower_bound(first, last, uid);
    return it != last && *it == uid;
}

void RevRLogic::enqueue_scan(ScanWhy why) {
    if (scan_queue_count_ >= kScanQueueCap) return;
    const std::size_t idx = (static_cast<std::size_t>(scan_queue_head_) + scan_queue_count_) % kScanQueueCap;
    scan_queue_[idx] = why;
    ++scan_queue_count_;
}

bool RevRLogic::pop_scan(ScanWhy& out) {
    if (scan_queue_count_ == 0) return false;
    out = scan_queue_[scan_queue_head_];
    scan_queue_head_ = static_cast<std::uint8_t>((scan_queue_head_ + 1U) % kScanQueueCap);
    --scan_queue_count_;
    return true;
}

bool RevRLogic::has_queued_scan(ScanWhy why) const {
    for (std::uint8_t i = 0; i < scan_queue_count_; ++i) {
        const std::size_t idx = (static_cast<std::size_t>(scan_queue_head_) + i) % kScanQueueCap;
        if (scan_queue_[idx] == why) return true;
    }
    return false;
}

bool RevRLogic::has_pending_empty_scans() const {
    for (std::uint8_t i = 0; i < empty_pending_count_; ++i) {
        if (!empty_fired_[i]) return true;
    }
    return false;
}

void RevRLogic::start_scan(ScanWhy why, std::uint32_t now_ms) {
    expire_all_at_door_to_prior();
    curr_scan_count_ = 0;
    scan_active_ = true;
    scan_finish_pending_ = false;
    cancel_scan_pending_ = false;
    scan_why_ = why;
    scan_start_ms_ = now_ms;
    apply_mode(RfMode::CabinScan);
}

void RevRLogic::request_scan(ScanWhy why, std::uint32_t now_ms) {
    if (scan_active_ || rf_.round_active || scan_queue_count_ > 0) {
        enqueue_scan(why);
        return;
    }
    start_scan(why, now_ms);
}

void RevRLogic::maybe_trigger_campus_half_scan(std::uint32_t now_ms) {
    if (trip_dir_ != RouteDir::FromSchool || moving_ || depart_scan_done_ || campus_half_scan_fired_) return;
    if (expected_riders_ > 0 && static_cast<std::uint32_t>(distinct_seen_in_) * 2U > expected_riders_) {
        campus_half_scan_fired_ = true;
        request_scan(ScanWhy::Campus, now_ms);
    }
}

bool RevRLogic::on_tag_read(const Uid& uid, Antenna ant, std::int16_t rssi_dbm, std::uint32_t now_ms,
                            std::uint32_t epoch_s) {
    if (!uid.valid()) return false;
    if (rf_.mode == RfMode::Idle) return false;
    if (card_filter_ != nullptr && !card_filter_(uid, card_filter_ctx_)) return false;

    if (rf_.mode == RfMode::CabinScan) {
        if (!cancel_scan_pending_) {
            insert_curr_scan(uid);
            if (scan_why_ != ScanWhy::Empty) {
                if (CardEntry* c = find_or_alloc_card(uid, true, now_ms)) {
                    if (!c->seen_in_trip()) {
                        c->set_seen_in_trip(true);
                        ++distinct_seen_in_;
                        maybe_trigger_campus_half_scan(now_ms);
                    }
                }
            }
        }
        return false;
    }

    // RfMode::DoorWatch: only Antenna::Door may qualify doorway transitions (stray C1..C3 reads never flip In <-> Out).
    if (!ign_on_ || ant != Antenna::Door) return false;
    CardEntry* c = find_or_alloc_card(uid, true, now_ms);
    if (c == nullptr) return false;

    const std::uint32_t win_ms = sec_to_ms(scan_.win_s);
    const std::uint32_t hold_ms = sec_to_ms(scan_.hold_s);
    if (c->has_hold() && elapsed(now_ms, c->hold_start_ms, hold_ms)) {
        c->set_has_hold(false);
    }
    if (c->state == CardState::AtDoor && elapsed(now_ms, c->win_start_ms, win_ms)) {
        c->state = c->prior_state;
        c->win_reads = 0;
    }
    if (c->has_hold()) return false;

    const bool rssi_ok = valid_rssi(rssi_dbm);
    const std::int16_t clean_rssi = rssi_ok ? rssi_dbm : kNoRssi;
    if (c->state != CardState::AtDoor) {
        c->prior_state = c->state;
        c->state = CardState::AtDoor;
        c->win_start_ms = now_ms;
        c->win_reads = 1;
        c->peak_rssi = clean_rssi;
        c->set_first_ant(ant);
        c->set_last_ant(ant);
    } else {
        if (c->win_reads < 255) ++c->win_reads;
        if (rssi_ok && (c->peak_rssi == kNoRssi || rssi_dbm > c->peak_rssi)) {
            c->peak_rssi = rssi_dbm;
        }
        c->set_last_ant(ant);
    }

    const bool strong = rssi_ok && (rssi_dbm >= scan_.strong_dbm);
    const bool qualified = strong || (c->win_reads >= scan_.reads);
    if (!qualified) return false;

    const DoorDir dir = (c->prior_state == CardState::Out) ? DoorDir::In : DoorDir::Out;
    if (tx_buf_ == nullptr || tx_cap_ == 0) {
        ++encode_errors_;
        return false;
    }
    const int len = encode_door(tx_buf_, tx_cap_, next_seq_, epoch_s, c->uid, dir, trip_id_, c->peak_rssi);
    if (len <= 0) {
        ++encode_errors_;
        return false;
    }

    c->state = (dir == DoorDir::In) ? CardState::In : CardState::Out;
    c->prior_state = c->state;
    c->win_reads = 0;
    c->missed_scans = 0;
    if (scan_.hold_s > 0) {
        c->set_has_hold(true);
        c->hold_start_ms = now_ms;
    } else {
        c->set_has_hold(false);
    }

    emit_tx(len);

    if (dir == DoorDir::In) {
        ++led_pulses_;
        led_pulse_pending_ = true;
        if (!c->seen_in_trip()) {
            c->set_seen_in_trip(true);
            ++distinct_seen_in_;
        }
        if (trip_dir_ == RouteDir::FromSchool && !moving_ && !depart_scan_done_) {
            if (!campus_board_scan_fired_) {
                campus_board_scan_fired_ = true;
                request_scan(ScanWhy::Campus, now_ms);
            }
            maybe_trigger_campus_half_scan(now_ms);
        }
    }
    return true;
}

bool RevRLogic::on_scan_button(std::uint32_t now_ms, std::uint32_t /*epoch_s*/) {
    // Battery-drain guard: refuse button scans when parked cold after the post-IGN_OFF empty-scan window.
    if (!ign_on_ && empty_pending_count_ == 0 && !scan_active_) return false;
    if (scan_active_ && !cancel_scan_pending_) return false;
    // Avoid double-queueing Button scans while waiting for an active round to end.
    if (has_queued_scan(ScanWhy::Button)) return false;
    request_scan(ScanWhy::Button, now_ms);
    return true;
}

void RevRLogic::finalize_scan(std::uint32_t now_ms, std::uint32_t epoch_s) {
    expire_all_at_door_to_prior();

    const ScanWhy why = scan_why_;
    const bool empty_scan = (why == ScanWhy::Empty);
    const std::uint32_t scan_id = next_scan_id_;

    ScanResult sr;
    sr.id = scan_id;
    sr.why = why;
    sr.found = static_cast<std::uint16_t>(curr_scan_count_);
    sr.trip = trip_id_;

    if (empty_scan || prev_scan_id_ == 0) {
        sr.prev = 0;
        sr.in = curr_scan_count_ > 0 ? curr_scan_.data() : nullptr;
        sr.in_n = curr_scan_count_;
        sr.out = nullptr;
        sr.out_n = 0;
    } else {
        std::size_t i = 0;
        std::size_t j = 0;
        std::size_t in_n = 0;
        std::size_t out_n = 0;
        while (i < prev_scan_count_ && j < curr_scan_count_) {
            if (prev_scan_[i] == curr_scan_[j]) {
                ++i;
                ++j;
            } else if (prev_scan_[i] < curr_scan_[j]) {
                diff_out_[out_n++] = prev_scan_[i++];
            } else {
                diff_in_[in_n++] = curr_scan_[j++];
            }
        }
        while (i < prev_scan_count_) diff_out_[out_n++] = prev_scan_[i++];
        while (j < curr_scan_count_) diff_in_[in_n++] = curr_scan_[j++];

        sr.prev = prev_scan_id_;
        sr.in = in_n > 0 ? diff_in_.data() : nullptr;
        sr.in_n = in_n;
        sr.out = out_n > 0 ? diff_out_.data() : nullptr;
        sr.out_n = out_n;
    }

    int len = -1;
    if (tx_buf_ != nullptr && tx_cap_ > 0) {
        len = encode_scan(tx_buf_, tx_cap_, next_seq_, epoch_s, sr);
        // Delta overflow fallback (e.g., 128-out + 128-in swap > 4608 B): retry as a full-list scan.
        if (len < 0 && sr.prev != 0) {
            sr.prev = 0;
            sr.in = curr_scan_count_ > 0 ? curr_scan_.data() : nullptr;
            sr.in_n = curr_scan_count_;
            sr.out = nullptr;
            sr.out_n = 0;
            len = encode_scan(tx_buf_, tx_cap_, next_seq_, epoch_s, sr);
        }
    }

    if (len > 0) {
        if (++next_scan_id_ == 0) next_scan_id_ = 1;
        if (why == ScanWhy::Depart) depart_scan_done_ = true;
        else if (why == ScanWhy::Campus) campus_board_scan_done_ = true;
        if (empty_scan) {
            prev_scan_id_ = 0;
            prev_scan_count_ = 0;
            if (!has_pending_empty_scans()) empty_pending_count_ = 0;
        } else {
            prev_scan_id_ = scan_id;
            prev_scan_count_ = curr_scan_count_;
            std::copy(curr_scan_.begin(), curr_scan_.begin() + curr_scan_count_, prev_scan_.begin());

            // Update stable card states: found -> In (missed_scans = 0, newly_in arms hold_s);
            // absent In -> flip Out on 2nd miss.
            for (std::size_t k = 0; k < curr_scan_count_; ++k) {
                if (CardEntry* c = find_or_alloc_card(curr_scan_[k], true, now_ms)) {
                    const bool newly_in = (c->state != CardState::In);
                    c->state = CardState::In;
                    c->prior_state = CardState::In;
                    c->missed_scans = 0;
                    if (newly_in && scan_.hold_s > 0) {
                        c->hold_start_ms = now_ms;
                        c->set_has_hold(true);
                    }
                }
            }
            for (std::size_t k = 0; k < card_count_; ++k) {
                CardEntry& c = cards_[k];
                if (c.state == CardState::In && !contains_sorted(curr_scan_, curr_scan_count_, c.uid)) {
                    if (c.missed_scans < 255) ++c.missed_scans;
                    if (c.missed_scans >= 2) {
                        c.state = CardState::Out;
                        c.prior_state = CardState::Out;
                        c.missed_scans = 0;
                    }
                }
            }
        }
        emit_tx(len);
    } else {
        ++encode_errors_;
    }

    scan_active_ = false;
    scan_finish_pending_ = false;
    curr_scan_count_ = 0;

    ScanWhy next_why = ScanWhy::Stop;
    if (pop_scan(next_why)) {
        start_scan(next_why, now_ms);
    } else {
        apply_mode(desired_mode());
    }
}

void RevRLogic::tick(std::uint32_t now_ms, std::uint32_t epoch_s) {
    expire_at_door_cards(now_ms);

    if (campus_check_pending_) {
        campus_check_pending_ = false;
        if (ign_on_ && trip_dir_ == RouteDir::FromSchool && !moving_ && !depart_scan_done_) {
            if (!campus_board_scan_done_ && !campus_board_scan_fired_ && distinct_seen_in_ > 0) {
                campus_board_scan_fired_ = true;
                if (expected_riders_ > 0 && static_cast<std::uint32_t>(distinct_seen_in_) * 2U > expected_riders_) {
                    campus_half_scan_fired_ = true;
                }
                request_scan(ScanWhy::Campus, now_ms);
            } else {
                maybe_trigger_campus_half_scan(now_ms);
            }
        }
    }

    if (ign_on_) {
        if (!moving_ && move_timing_ && elapsed(now_ms, move_since_ms_, sec_to_ms(motion_.move_confirm_s))) {
            enter_moving(now_ms, epoch_s);
        } else if (moving_ && still_timing_ && elapsed(now_ms, still_since_ms_, sec_to_ms(motion_.stop_confirm_s))) {
            enter_stopped(now_ms, epoch_s);
        }
    }

    if (scan_active_ && !cancel_scan_pending_ && elapsed(now_ms, scan_start_ms_, sec_to_ms(scan_.dur_s))) {
        if (rf_.round_active) {
            scan_finish_pending_ = true;
        } else {
            finalize_scan(now_ms, epoch_s);
        }
    }

    if (scan_scheduled_ && elapsed(now_ms, scan_sched_start_ms_, scan_sched_delay_ms_)) {
        scan_scheduled_ = false;
        request_scan(scan_sched_why_, now_ms);
    }

    if (!ign_on_ && empty_pending_count_ > 0 && !scan_active_ && scan_queue_count_ == 0) {
        // Pick the earliest-due unfired empty-bus scan.
        int best = -1;
        for (std::uint8_t i = 0; i < empty_pending_count_; ++i) {
            if (!empty_fired_[i] && elapsed(now_ms, empty_base_ms_, empty_due_ms_[i])) {
                if (best < 0 || empty_due_ms_[i] < empty_due_ms_[best]) best = i;
            }
        }
        if (best >= 0) {
            empty_fired_[best] = true;
            request_scan(ScanWhy::Empty, now_ms);
        }
    }
}

bool RevRLogic::begin_round(std::uint32_t /*now_ms*/) {
    if (rf_.mode == RfMode::Idle || rf_.round_active) return false;
    rf_.round_active = true;
    return true;
}

void RevRLogic::end_round(std::uint32_t now_ms, std::uint32_t epoch_s) {
    if (!rf_.round_active) return;
    rf_.round_active = false;

    bool transitioned = false;
    if (cancel_scan_pending_) {
        cancel_scan_pending_ = false;
        scan_active_ = false;
        scan_finish_pending_ = false;
        curr_scan_count_ = 0;
        transitioned = true;
    } else if (scan_active_ && (scan_finish_pending_ || elapsed(now_ms, scan_start_ms_, sec_to_ms(scan_.dur_s)))) {
        finalize_scan(now_ms, epoch_s);
        transitioned = true;
    }

    if (!scan_active_) {
        ScanWhy next_why = ScanWhy::Stop;
        if (pop_scan(next_why)) {
            start_scan(next_why, now_ms);
        } else if (rf_.mode != desired_mode()) {
            apply_mode(desired_mode());
        } else if (rf_.mode == RfMode::DoorWatch && !transitioned) {
            advance_antenna();   // also refreshes power_dbm if set_scan_settings ran mid-round
        } else if (mode_sync_pending_) {
            apply_mode(desired_mode());
        }
    } else if (!transitioned) {
        // Only advance when continuing the same active scan round; a newly started scan begins on Antenna::Door.
        advance_antenna();
    }
    mode_sync_pending_ = false;
}

}  // namespace sf
