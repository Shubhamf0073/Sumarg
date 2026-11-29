// Non-template part of codec.h. Also instantiates decode_config for the firmware's roster size.
#include "codec.h"

#include <cstdarg>
#include <cstdio>
#include <cstring>

#include "../../include/build_config.h"

namespace sf {

namespace {

constexpr std::size_t kAlign = alignof(std::max_align_t);
constexpr std::size_t kHeader = kAlign;   // block size stored in front of each block

std::size_t round_up(std::size_t n) { return (n + kAlign - 1) & ~(kAlign - 1); }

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
    // First block: align the start of the caller's buffer.
    std::size_t start = used_;
    if (start == 0) {
        auto addr = reinterpret_cast<std::uintptr_t>(buf_);
        start = (kAlign - addr % kAlign) % kAlign;
    }
    std::size_t need = kHeader + round_up(size);
    if (start > cap_ || need > cap_ - start) return nullptr;
    unsigned char* p = buf_ + start + kHeader;
    block_size(p) = size;
    used_ = start + need;
    last_ = p;
    return p;
}

void* Arena::reallocate(void* ptr, std::size_t new_size) {
    if (ptr == nullptr) return allocate(new_size);
    auto* p = static_cast<unsigned char*>(ptr);
    std::size_t old = block_size(p);
    if (p == last_) {   // the newest block grows or shrinks in place
        std::size_t off = static_cast<std::size_t>(p - buf_);
        std::size_t r = round_up(new_size);
        if (r > cap_ - off) return nullptr;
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
    if (n != 8 && n != 14 && n != 20) return false;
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

template ConfigError decode_config<MAX_ROSTER>(const char*, std::size_t, Arena&, UnitConfig<MAX_ROSTER>&);

}  // namespace sf
