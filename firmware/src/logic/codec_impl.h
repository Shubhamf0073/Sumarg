// Template part of codec.h (decode_config). Included from codec.h only.
#pragma once
#include <cstring>

namespace sf {
namespace detail {

// An optional integer in [lo, hi]: true if absent (out untouched) or valid, false if present and invalid.
template <typename T>
bool opt_int(ArduinoJson::JsonVariantConst v, long lo, long hi, T& out) {
    if (v.isNull()) return true;
    if (!v.is<long>()) return false;
    long x = v.as<long>();
    if (x < lo || x > hi) return false;
    out = static_cast<T>(x);
    return true;
}

}  // namespace detail

template <std::size_t N>
ConfigError decode_config(const char* json, std::size_t len, Arena& arena, UnitConfig<N>& out) {
    using namespace ArduinoJson;
    arena.reset();
    JsonDocument filter(&arena);
    filter["v"] = true;
    filter["cfgVer"] = true;
    filter["roster"] = true;
    filter["tap"] = true;
    filter["trip"] = true;
    filter["school"]["speedKmh"] = true;
    if (filter.overflowed()) return ConfigError::Json;

    JsonDocument doc(&arena);
    if (deserializeJson(doc, json, len, DeserializationOption::Filter(filter)) != DeserializationError::Ok ||
        doc.overflowed())
        return ConfigError::Json;
    JsonObjectConst root = doc.as<JsonObjectConst>();
    if (root.isNull() || root["v"].as<long>() != 1 || !root["v"].is<long>()) return ConfigError::Missing;
    if (!root["cfgVer"].is<long>() || root["cfgVer"].as<long>() < 1) return ConfigError::Missing;
    // Field by field: a temporary UnitConfig would put N roster entries (~3.5 KB) on the task's stack.
    out.has_roster = false;
    out.roster_ver = 0;
    out.card_count = 0;
    out.tap = TapSettings{};
    out.speed_kmh = -1;
    out.trip_id = 0;
    out.trip_route = 0;
    out.cfg_ver = static_cast<std::uint32_t>(root["cfgVer"].as<long>());

    JsonVariantConst roster = root["roster"];
    if (!roster.isNull()) {
        JsonArrayConst cards = roster["cards"];
        if (!roster["ver"].is<long>() || roster["ver"].as<long>() < 0 || cards.isNull()) return ConfigError::BadValue;
        if (cards.size() > N) return ConfigError::TooManyCards;
        std::size_t i = 0;
        for (JsonVariantConst c : cards) {
            JsonArrayConst pair = c;
            if (pair.isNull() || pair.size() < 2 || !pair[0].is<const char*>() || !pair[1].is<const char*>())
                return ConfigError::BadValue;
            if (!uid_from_hex(pair[0].as<const char*>(), out.cards[i].uid) ||
                !copy_name(pair[1].as<const char*>(), out.cards[i].short_name))
                return ConfigError::BadValue;
            ++i;
        }
        out.has_roster = true;
        out.roster_ver = static_cast<std::uint32_t>(roster["ver"].as<long>());
        out.card_count = i;
    }

    JsonVariantConst tap = root["tap"];
    if (!tap.isNull()) {
        if (!detail::opt_int(tap["dedupeS"], 1, 60, out.tap.ledger.dedupe_s) ||
            !detail::opt_int(tap["minRideS"], 0, 3600, out.tap.ledger.min_ride_s) ||
            !detail::opt_int(tap["jpegQ"], 4, 63, out.tap.jpeg_q))
            return ConfigError::BadValue;
        JsonVariantConst photo = tap["photo"];
        if (!photo.isNull()) {
            if (!photo.is<bool>()) return ConfigError::BadValue;
            out.tap.photo = photo.as<bool>();
        }
        JsonVariantConst frame = tap["frame"];
        if (!frame.isNull()) {
            const char* f = frame.as<const char*>();
            if (f == nullptr) return ConfigError::BadValue;
            if (std::strcmp(f, "VGA") == 0) out.tap.frame = Frame::VGA;
            else if (std::strcmp(f, "QVGA") == 0) out.tap.frame = Frame::QVGA;
            else return ConfigError::BadValue;
        }
    }

    if (!detail::opt_int(root["school"]["speedKmh"], 0, 200, out.speed_kmh)) return ConfigError::BadValue;

    JsonVariantConst trip = root["trip"];
    if (!trip.isNull()) {
        constexpr long kMaxId = 0x7fffffffL;
        if (trip["id"].isNull() || trip["route"].isNull() ||
            !detail::opt_int(trip["id"], 1, kMaxId, out.trip_id) ||
            !detail::opt_int(trip["route"], 1, kMaxId, out.trip_route))
            return ConfigError::BadValue;
    }
    return ConfigError::Ok;
}

}  // namespace sf
