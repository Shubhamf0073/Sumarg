// Template part of codec.h (decode_config). Included from codec.h only.
#pragma once
#include <cstdint>
#include <cstring>
#include <limits>

namespace sf {
namespace detail {

// An optional integer in [lo, hi]: true if absent (out untouched) or valid, false if present and invalid.
// Uses int64_t so 32-bit platforms (ESP32 Xtensa) never truncate >2^31-1 values into valid integers.
template <typename T>
bool opt_int(ArduinoJson::JsonVariantConst v, std::int64_t lo, std::int64_t hi, T& out) {
    if (v.isNull()) return true;
    if (!v.is<std::int64_t>()) return false;
    std::int64_t x = v.as<std::int64_t>();
    if (x < lo || x > hi) return false;
    out = static_cast<T>(x);
    return true;
}

// "HH:MM" (00:00–23:59) as minutes after midnight, or -1.
inline int hhmm_minutes(const char* s) {
    if (s == nullptr || std::strlen(s) != 5 || s[2] != ':') return -1;
    for (int i : {0, 1, 3, 4})
        if (s[i] < '0' || s[i] > '9') return -1;
    int h = (s[0] - '0') * 10 + (s[1] - '0');
    int m = (s[3] - '0') * 10 + (s[4] - '0');
    if (h > 23 || m > 59) return -1;
    return h * 60 + m;
}

// One config.routes[] entry into r (docs/13 §6). false = outside the schema.
inline bool decode_route(ArduinoJson::JsonObjectConst o, RouteGeo& r, bool skip_route_geo) {
    using namespace ArduinoJson;
    if (o.isNull() || o["id"].isNull() || !opt_int(o["id"], 1, kMaxId, r.id)) return false;
    r.trip = 0;
    if (!opt_int(o["trip"], 1, kMaxId, r.trip)) return false;
    r.dir = RouteDir::Unknown;
    JsonVariantConst dir = o["dir"];
    if (!dir.isNull()) {
        const char* d = dir.as<const char*>();
        if (d == nullptr) return false;
        if (std::strcmp(d, "to_school") == 0) r.dir = RouteDir::ToSchool;
        else if (std::strcmp(d, "from_school") == 0) r.dir = RouteDir::FromSchool;
        else return false;
    }
    r.start_min = -1;
    JsonVariantConst start = o["start"];
    if (!start.isNull()) {
        int m = hhmm_minutes(start.as<const char*>());
        if (m < 0) return false;
        r.start_min = static_cast<std::int16_t>(m);
    }
    r.stop_count = 0;
    if (skip_route_geo) return true;
    JsonVariantConst geo = o["geo"];
    if (geo.isNull()) return true;
    JsonArrayConst stops = geo;
    if (stops.isNull() || stops.size() > kMaxRouteStops) return false;
    for (JsonVariantConst g : stops) {
        JsonArrayConst p = g;
        if (p.isNull() || p.size() < 3 || !p[0].is<double>() || !p[1].is<double>()) return false;
        double la = p[0].as<double>(), lo = p[1].as<double>();
        if (!(la >= -90 && la <= 90) || !(lo >= -180 && lo <= 180)) return false;
        RouteStop& st = r.stops[r.stop_count];
        if (p[2].isNull() || !opt_int(p[2], 10, 2000, st.radius_m)) return false;
        st.la = static_cast<float>(la);
        st.lo = static_cast<float>(lo);
        ++r.stop_count;
    }
    return true;
}

// config.scan into s (docs/13 §6). false = outside the schema; absent keys keep s's values.
inline bool decode_scan(ArduinoJson::JsonVariantConst v, ScanSettings& s) {
    using namespace ArduinoJson;
    if (v.isNull()) return true;
    if (!v.is<JsonObjectConst>()) return false;
    if (!opt_int(v["reads"], 1, 10, s.reads) || !opt_int(v["winS"], 1, 30, s.win_s) ||
        !opt_int(v["strong"], -90, -20, s.strong_dbm) || !opt_int(v["holdS"], 0, 600, s.hold_s) ||
        !opt_int(v["delayS"], 0, 300, s.delay_s) || !opt_int(v["durS"], 2, 60, s.dur_s) ||
        !opt_int(v["pwrD"], 10, 33, s.pwr_door_dbm) || !opt_int(v["pwrC"], 10, 33, s.pwr_cabin_dbm))
        return false;
    JsonVariantConst em = v["emptyM"];
    if (em.isNull()) return true;
    JsonArrayConst list = em;
    if (list.isNull() || list.size() < 1 || list.size() > kMaxEmptyScans) return false;
    std::uint8_t k = 0;
    for (JsonVariantConst m : list) {
        if (m.isNull() || !opt_int(m, 1, 60, s.empty_m[k])) return false;
        ++k;
    }
    s.empty_count = k;
    return true;
}

}  // namespace detail

template <std::size_t N>
ConfigError decode_config(const char* json, std::size_t len, Arena& arena, UnitConfig<N>& out, bool skip_route_geo) {
    using namespace ArduinoJson;
    arena.reset();
    JsonDocument filter(&arena);
    filter["v"] = true;
    filter["cfgVer"] = true;
    filter["roster"] = true;
    filter["tap"] = true;
    filter["trip"] = true;
    filter["scan"] = true;
    filter["school"]["speedKmh"] = true;
    filter["routes"][0]["id"] = true;
    filter["routes"][0]["dir"] = true;
    filter["routes"][0]["trip"] = true;
    filter["routes"][0]["start"] = true;
    if (!skip_route_geo) filter["routes"][0]["geo"] = true;
    if (filter.overflowed()) return ConfigError::Json;

    JsonDocument doc(&arena);
    if (deserializeJson(doc, json, len, DeserializationOption::Filter(filter)) != DeserializationError::Ok ||
        doc.overflowed())
        return ConfigError::Json;
    JsonObjectConst root = doc.as<JsonObjectConst>();
    if (root.isNull() || !root["v"].is<std::int64_t>() || root["v"].as<std::int64_t>() != 1)
        return ConfigError::Missing;
    if (!root["cfgVer"].is<std::int64_t>() || root["cfgVer"].as<std::int64_t>() < 1) return ConfigError::Missing;
    if (root["cfgVer"].as<std::int64_t>() > static_cast<std::int64_t>(std::numeric_limits<std::uint32_t>::max()))
        return ConfigError::BadValue;
    // Field by field: a temporary UnitConfig would put N roster entries (~3.5 KB) on the task's stack.
    out.has_roster = false;
    out.roster_ver = 0;
    out.card_count = 0;
    out.tap = TapSettings{};
    out.scan = ScanSettings{};
    out.speed_kmh = -1;
    out.trip_id = 0;
    out.trip_route = 0;
    out.route_count = 0;
    out.cfg_ver = static_cast<std::uint32_t>(root["cfgVer"].as<std::int64_t>());

    JsonVariantConst roster = root["roster"];
    if (!roster.isNull()) {
        JsonArrayConst cards = roster["cards"];
        if (!roster["ver"].is<std::int64_t>() || roster["ver"].as<std::int64_t>() < 0 ||
            roster["ver"].as<std::int64_t>() >
                static_cast<std::int64_t>(std::numeric_limits<std::uint32_t>::max()) ||
            cards.isNull())
            return ConfigError::BadValue;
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
        out.roster_ver = static_cast<std::uint32_t>(roster["ver"].as<std::int64_t>());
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

    if (!detail::decode_scan(root["scan"], out.scan)) return ConfigError::BadValue;

    if (!detail::opt_int(root["school"]["speedKmh"], 0, 200, out.speed_kmh)) return ConfigError::BadValue;

    JsonVariantConst routes = root["routes"];
    if (!routes.isNull()) {
        JsonArrayConst list = routes;
        if (list.isNull() || list.size() > kMaxRoutes) return ConfigError::BadValue;
        for (JsonVariantConst r : list) {
            if (!detail::decode_route(r.as<JsonObjectConst>(), out.routes[out.route_count], skip_route_geo))
                return ConfigError::BadValue;
            ++out.route_count;
        }
    }

    JsonVariantConst trip = root["trip"];
    if (!trip.isNull()) {
        if (trip["id"].isNull() || trip["route"].isNull() ||
            !detail::opt_int(trip["id"], 1, kMaxId, out.trip_id) ||
            !detail::opt_int(trip["route"], 1, kMaxId, out.trip_route))
            return ConfigError::BadValue;
    }
    return ConfigError::Ok;
}

}  // namespace sf
