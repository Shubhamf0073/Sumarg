// Non-template part of codec.h. Also instantiates decode_config for the firmware's roster size.
#include "codec.h"

#include <cstdarg>
#include <cstdio>
#include <cstring>
#include <limits>

#include "../../include/build_config.h"

namespace sf {

namespace {

constexpr std::size_t kAlign = alignof(std::max_align_t);
constexpr std::size_t kHeader = kAlign;   // block size stored in front of each block

bool checked_round_up(std::size_t n, std::size_t& out) {
    if (n > std::numeric_limits<std::size_t>::max() - (kAlign - 1)) return false;
    out = (n + kAlign - 1) & ~(kAlign - 1);
    return true;
}

std::size_t& block_size(unsigned char* p) { return *reinterpret_cast<std::size_t*>(p - kHeader); }

// Appends to a fixed buffer; ok() turns false (and stays false) once anything didn't fit.
class Writer {
public:
    Writer(char* buf, std::size_t n) : buf_(buf), n_(n) {
        if (n_ > 0) buf_[0] = '\0';
        else ok_ = false;
    }
    void put(const char* fmt, ...) __attribute__((format(printf, 2, 3))) {
        if (!ok_) return;
        va_list ap;
        va_start(ap, fmt);
        int w = std::vsnprintf(buf_ + len_, n_ - len_, fmt, ap);
        va_end(ap);
        if (w < 0 || static_cast<std::size_t>(w) >= n_ - len_) {
            ok_ = false;
            return;
        }
        len_ += static_cast<std::size_t>(w);
    }
    int result() const { return ok_ ? static_cast<int>(len_) : -1; }

private:
    char* buf_;
    std::size_t n_;
    std::size_t len_ = 0;
    bool ok_ = true;
};

// The protocol's free-text detail values the unit sends: short, [a-z0-9_], so no JSON escaping is needed.
bool plain_token(const char* s) {
    if (s == nullptr || *s == '\0') return false;
    std::size_t n = 0;
    for (; s[n] != '\0'; ++n) {
        char c = s[n];
        if (n >= 16 || !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_')) return false;
    }
    return true;
}

void head(Writer& w, std::uint32_t seq, std::uint32_t t, const char* kind, const EventFix& fix) {
    w.put("{\"s\":%lu,\"t\":%lu,\"k\":\"%s\"", static_cast<unsigned long>(seq), static_cast<unsigned long>(t), kind);
    if (fix.valid) w.put(",\"la\":%.6f,\"lo\":%.6f", fix.la, fix.lo);
}

bool fix_ok(const EventFix& fix) {
    return !fix.valid || (fix.la >= -90 && fix.la <= 90 && fix.lo >= -180 && fix.lo <= 180);
}

int hexval(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}

}  // namespace

void* Arena::allocate(std::size_t size) {
    if (buf_ == nullptr) return nullptr;
    // First block: align the start of the caller's buffer.
    std::size_t start = used_;
    if (start == 0) {
        auto addr = reinterpret_cast<std::uintptr_t>(buf_);
        start = (kAlign - addr % kAlign) % kAlign;
    }
    std::size_t rounded = 0;
    if (!checked_round_up(size, rounded) || rounded > std::numeric_limits<std::size_t>::max() - kHeader) return nullptr;
    std::size_t need = kHeader + rounded;
    if (start > cap_ || need > cap_ - start) return nullptr;
    unsigned char* p = buf_ + start + kHeader;
    block_size(p) = size;
    used_ = start + need;
    last_ = p;
    return p;
}

void* Arena::reallocate(void* ptr, std::size_t new_size) {
    if (ptr == nullptr) return allocate(new_size);
    if (buf_ == nullptr) return nullptr;
    auto* p = static_cast<unsigned char*>(ptr);
    std::size_t old = block_size(p);
    if (p == last_) {   // the newest block grows or shrinks in place
        std::size_t off = static_cast<std::size_t>(p - buf_);
        std::size_t r = 0;
        if (!checked_round_up(new_size, r) || off > cap_ || r > cap_ - off) return nullptr;
        used_ = off + r;
        block_size(p) = new_size;
        return p;
    }
    if (new_size <= old) {
        block_size(p) = new_size;
        return p;
    }
    void* q = allocate(new_size);
    if (q != nullptr) std::memcpy(q, p, old);
    return q;
}

bool uid_to_hex(const Uid& uid, char* out, std::size_t n) {
    static const char kHex[] = "0123456789ABCDEF";
    if (!uid.valid() || out == nullptr || n < 2u * uid.len + 1) return false;
    for (std::uint8_t i = 0; i < uid.len; ++i) {
        out[2 * i] = kHex[uid.b[i] >> 4];
        out[2 * i + 1] = kHex[uid.b[i] & 0x0F];
    }
    out[2 * uid.len] = '\0';
    return true;
}

bool uid_from_hex(const char* hex, Uid& out) {
    if (hex == nullptr) return false;
    std::size_t n = std::strlen(hex);
    if (n != 8 && n != 14 && n != 20 && n != 24 && n != 32) return false;
    Uid u;
    for (std::size_t i = 0; i < n / 2; ++i) {
        int hi = hexval(hex[2 * i]), lo = hexval(hex[2 * i + 1]);
        if (hi < 0 || lo < 0) return false;
        u.b[i] = static_cast<std::uint8_t>(hi << 4 | lo);
    }
    u.len = static_cast<std::uint8_t>(n / 2);
    out = u;
    return true;
}

char tap_result_code(TapResult r) {
    switch (r) {
        case TapResult::Board: return 'B';
        case TapResult::Alight: return 'A';
        case TapResult::Duplicate: return 'D';
        case TapResult::Unknown: return 'U';
        case TapResult::NoTrip: return 'N';
    }
    return '?';
}

int encode_tap(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const EventFix& fix, const Uid& uid,
               TapResult r, std::uint32_t trip, bool photo) {
    char hex[2 * kMaxUidLen + 1];
    char code = tap_result_code(r);
    if (!fix_ok(fix) || !uid_to_hex(uid, hex, sizeof hex) || code == '?') return -1;
    Writer w(buf, n);
    head(w, seq, t, "TAP", fix);
    w.put(",\"d\":{\"uid\":\"%s\",\"r\":\"%c\"", hex, code);
    if (trip != 0) w.put(",\"trip\":%lu", static_cast<unsigned long>(trip));
    w.put(",\"ph\":%d}}", photo ? 1 : 0);
    return w.result();
}

static int encode_token_event(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const EventFix& fix,
                              const char* kind, const char* key, const char* value) {
    if (!fix_ok(fix) || (value != nullptr && !plain_token(value))) return -1;
    Writer w(buf, n);
    head(w, seq, t, kind, fix);
    if (value != nullptr) w.put(",\"d\":{\"%s\":\"%s\"}", key, value);
    w.put("}");
    return w.result();
}

int encode_sos(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const EventFix& fix, const char* src) {
    return encode_token_event(buf, n, seq, t, fix, "SOS", "src", src);
}

int encode_sos_clear(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const EventFix& fix,
                     const char* by) {
    return encode_token_event(buf, n, seq, t, fix, "SOS_CLEAR", "by", by);
}

int encode_trip(char* buf, std::size_t n, bool start, std::uint32_t seq, std::uint32_t t, const EventFix& fix,
                std::uint32_t trip, TripBy by) {
    if (!fix_ok(fix) || trip == 0) return -1;
    Writer w(buf, n);
    head(w, seq, t, start ? "TRIP_START" : "TRIP_END", fix);
    w.put(",\"d\":{\"trip\":%lu", static_cast<unsigned long>(trip));
    switch (by) {
        case TripBy::Button: w.put(",\"by\":\"btn\""); break;
        case TripBy::Command: w.put(",\"by\":\"cmd\""); break;
        case TripBy::Geofence: w.put(",\"by\":\"geo\""); break;
        case TripBy::None: break;
    }
    w.put("}}");
    return w.result();
}

static const char* scan_why_token(ScanWhy why) {
    switch (why) {
        case ScanWhy::Stop: return "stop";
        case ScanWhy::Campus: return "camp";
        case ScanWhy::Depart: return "dep";
        case ScanWhy::Empty: return "empty";
        case ScanWhy::Button: return "btn";
    }
    return nullptr;
}

// A list SCAN.d.in/out may carry: ≤ 128 valid cards, none twice.
static bool scan_list_ok(const Uid* list, std::size_t n) {
    if (n > kMaxScanList || (n > 0 && list == nullptr)) return false;
    for (std::size_t i = 0; i < n; ++i) {
        if (!list[i].valid()) return false;
        for (std::size_t j = 0; j < i; ++j)
            if (list[j] == list[i]) return false;
    }
    return true;
}

static void put_uids(Writer& w, const char* key, const Uid* list, std::size_t n) {
    char hex[2 * kMaxUidLen + 1];
    w.put(",\"%s\":[", key);
    for (std::size_t i = 0; i < n; ++i) {
        uid_to_hex(list[i], hex, sizeof hex);   // valid: checked by scan_list_ok
        w.put(i == 0 ? "\"%s\"" : ",\"%s\"", hex);
    }
    w.put("]");
}

int encode_door(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const Uid& uid, DoorDir dir,
                std::uint32_t trip, std::int16_t rssi) {
    char hex[2 * kMaxUidLen + 1];
    if (!uid_to_hex(uid, hex, sizeof hex) || trip > kMaxId || (rssi != kNoRssi && (rssi < -127 || rssi > 0)))
        return -1;
    Writer w(buf, n);
    head(w, seq, t, "DOOR", EventFix{});
    w.put(",\"d\":{\"uid\":\"%s\",\"r\":\"%c\"", hex, dir == DoorDir::In ? 'I' : 'O');
    if (trip != 0) w.put(",\"trip\":%lu", static_cast<unsigned long>(trip));
    if (rssi != kNoRssi) w.put(",\"rs\":%d", static_cast<int>(rssi));
    w.put("}}");
    return w.result();
}

int encode_scan(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const ScanResult& s) {
    const char* why = scan_why_token(s.why);
    if (why == nullptr || s.id == 0 || s.trip > kMaxId || s.found > 255) return -1;
    if (!scan_list_ok(s.in, s.in_n) || !scan_list_ok(s.out, s.out_n)) return -1;
    if (s.in_n > s.found) return -1;                                    // in is always among the cards found
    if (s.prev == 0 && s.out_n > 0) return -1;                          // a full list: nothing went out
    if (s.why == ScanWhy::Empty && s.prev != 0) return -1;              // empty-bus scans are never changes
    Writer w(buf, n);
    head(w, seq, t, "SCAN", EventFix{});
    w.put(",\"d\":{\"id\":%lu,\"why\":\"%s\"", static_cast<unsigned long>(s.id), why);
    if (s.prev != 0) w.put(",\"pv\":%lu", static_cast<unsigned long>(s.prev));
    put_uids(w, "in", s.in, s.in_n);
    if (s.prev != 0) put_uids(w, "out", s.out, s.out_n);
    w.put(",\"n\":%u,\"emp\":%d", static_cast<unsigned>(s.found), s.found == 0 ? 1 : 0);
    if (s.trip != 0) w.put(",\"trip\":%lu", static_cast<unsigned long>(s.trip));
    w.put("}}");
    return w.result();
}

static int encode_trip_opt_event(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, const char* kind,
                                 std::uint32_t trip) {
    if (trip > kMaxId) return -1;
    Writer w(buf, n);
    head(w, seq, t, kind, EventFix{});
    if (trip != 0) w.put(",\"d\":{\"trip\":%lu}", static_cast<unsigned long>(trip));
    w.put("}");
    return w.result();
}

int encode_motion(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, bool stopped, std::uint32_t trip) {
    return encode_trip_opt_event(buf, n, seq, t, stopped ? "STOPPED" : "MOVING", trip);
}

int encode_ignition(char* buf, std::size_t n, std::uint32_t seq, std::uint32_t t, bool on, std::uint32_t trip) {
    return encode_trip_opt_event(buf, n, seq, t, on ? "IGN_ON" : "IGN_OFF", trip);
}

bool copy_name(const char* name, char (&dst)[kMaxNameBytes + 1]) {
    if (name == nullptr || *name == '\0') return false;
    std::size_t n = std::strlen(name);
    if (n > kMaxNameBytes) {
        n = kMaxNameBytes;
        // Back off continuation bytes (10xxxxxx) so a multi-byte character is not cut in half.
        while (n > 0 && (static_cast<unsigned char>(name[n]) & 0xC0) == 0x80) --n;
    }
    std::memcpy(dst, name, n);
    dst[n] = '\0';
    return n > 0;
}

template ConfigError decode_config<MAX_ROSTER>(const char*, std::size_t, Arena&, UnitConfig<MAX_ROSTER>&, bool);

}  // namespace sf
