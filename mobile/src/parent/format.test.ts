import { describe, expect, it } from "@jest/globals";
import {
  absenceDates,
  addDays,
  decodePolyline,
  deepLink,
  errorKey,
  istDate,
  istTime,
  minutesUntil,
  plannedAt,
  tripStateKey,
} from "./format";

describe("IST formatting", () => {
  it("shows UTC times in IST", () => {
    expect(istTime("2026-12-17T01:42:00Z")).toBe("07:12");
    expect(istTime("2026-12-17T20:00:00+00:00")).toBe("01:30");
    expect(istDate("2026-12-17T20:00:00Z")).toBe("2026-12-18");
  });
  it("is empty for null or garbage", () => {
    expect(istTime(null)).toBe("");
    expect(istTime("nope")).toBe("");
    expect(istDate(undefined)).toBe("");
  });
  it("adds calendar days across a month end", () => {
    expect(addDays("2026-12-31", 1)).toBe("2027-01-01");
    expect(addDays("2026-12-17", 30)).toBe("2027-01-16");
  });
  it("counts minutes up, never negative", () => {
    const now = Date.parse("2026-12-17T02:00:00Z");
    expect(minutesUntil("2026-12-17T02:04:01Z", now)).toBe(5);
    expect(minutesUntil("2026-12-17T01:50:00Z", now)).toBe(0);
    expect(minutesUntil(null, now)).toBeNull();
  });
});

describe("tripStateKey", () => {
  const base = { status: "started", absent: false, boarded_at: null, alighted_at: null } as const;
  it("puts absence and missing trips first", () => {
    expect(tripStateKey({ ...base, absent: true, boarded_at: "x" })).toBe("trip.absent");
    expect(tripStateKey({ ...base, status: "none" })).toBe("trip.none");
    expect(tripStateKey({ ...base, status: "cancelled" })).toBe("trip.cancelled");
  });
  it("follows the child: alighted > on board > bus running", () => {
    expect(tripStateKey({ ...base, boarded_at: "a", alighted_at: "b" })).toBe("trip.alighted");
    expect(tripStateKey({ ...base, boarded_at: "a" })).toBe("trip.onBoard");
    expect(tripStateKey(base)).toBe("trip.running");
    expect(tripStateKey({ ...base, status: "completed" })).toBe("trip.completed");
    expect(tripStateKey({ ...base, status: "scheduled" })).toBe("trip.scheduled");
  });
});

describe("errorKey", () => {
  it("maps known codes and falls back to the network line", () => {
    expect(errorKey("absence_cutoff")).toBe("err.absenceCutoff");
    expect(errorKey("request_open")).toBe("err.requestOpen");
    expect(errorKey("no_trip")).toBe("live.noTrip");
    expect(errorKey("weird")).toBe("auth.err.network");
    expect(errorKey(undefined)).toBe("auth.err.network");
  });
});

describe("decodePolyline", () => {
  it("decodes Google's reference example", () => {
    expect(decodePolyline("_p~iF~ps|U_ulLnnqC_mqNvxq`@")).toEqual([
      { latitude: 38.5, longitude: -120.2 },
      { latitude: 40.7, longitude: -120.95 },
      { latitude: 43.252, longitude: -126.453 },
    ]);
  });
  it("keeps what decoded from a truncated string", () => {
    expect(decodePolyline("_p~iF~ps|U_ulL")).toEqual([{ latitude: 38.5, longitude: -120.2 }]);
    expect(decodePolyline("")).toEqual([]);
  });
});

describe("deepLink", () => {
  it("sends tracking pushes to the trip or home while there is no live map (M8R.10)", () => {
    expect(deepLink({ screen: "tracking", trip_id: 4 }, false)).toEqual({
      pathname: "/(parent)/trip/[id]",
      params: { id: "4" },
    });
    expect(deepLink({ screen: "tracking" }, false)).toEqual({ pathname: "/(parent)/parent-home" });
  });
  it("routes the server's screens", () => {
    expect(deepLink({ screen: "tracking", trip_id: 4, stop_id: 9 }, true)).toEqual({
      pathname: "/(parent)/tracking",
      params: { trip_id: "4" },
    });
    expect(deepLink({ screen: "trip", trip_id: "12" })).toEqual({
      pathname: "/(parent)/trip/[id]",
      params: { id: "12" },
    });
    expect(deepLink({ screen: "child", student_id: 7 })).toEqual({
      pathname: "/(parent)/child/[id]",
      params: { id: "7" },
    });
    expect(deepLink({ screen: "home", trip_id: 4 })).toEqual({ pathname: "/(parent)/parent-home" });
    expect(deepLink({ screen: "requests", student_id: 7 })).toEqual({
      pathname: "/(parent)/requests",
    });
  });
  it("ignores staff screens and bad ids", () => {
    expect(deepLink({ screen: "alert", alert_id: 3 })).toBeNull();
    expect(deepLink({ screen: "trip", trip_id: "1;drop" })).toBeNull();
    expect(deepLink({})).toBeNull();
  });
});

describe("absence dates and planned times", () => {
  it("offers today and 30 days ahead", () => {
    const d = absenceDates("2026-12-17");
    expect(d).toHaveLength(31);
    expect(d[0]).toBe("2026-12-17");
    expect(d[30]).toBe("2027-01-16");
  });
  it("adds a stop's offset to the route start", () => {
    expect(plannedAt("07:10", 1320)).toBe("07:32");
    expect(plannedAt("23:50", 1200)).toBe("00:10");
    expect(plannedAt("07:00", 89)).toBe("07:01");
  });
});
