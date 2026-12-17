import { describe, expect, it } from "@jest/globals";
import type { CrewStudent, CrewTrip } from "../api/crew";
import { actions, base64Bytes, newKey, pickTrip, placeOf, smallPictureSize, tally } from "./logic";

const student = (id: number, extra: Partial<CrewStudent> = {}): CrewStudent => ({
  id,
  first_name: `S${id}`,
  class_name: "Grade 3",
  section: "B",
  has_photo: false,
  absent: false,
  ...extra,
});

const trip = (id: number, extra: Partial<CrewTrip> = {}): CrewTrip =>
  ({
    id,
    status: "scheduled",
    service_date: "2026-12-17",
    planned_start: "07:00",
    role: "driver",
    route: { id: 1, code: "R-01", name: "East", direction: "to_school" },
    bus: "GJ01",
    inspection_ok: null,
    inspection_overridden: false,
    started_at: null,
    ended_at: null,
    stops: [],
    off_stop: [],
    ...extra,
  }) as CrewTrip;

describe("newKey", () => {
  it("fits the server's Idempotency-Key pattern", () => {
    const k = newKey(1_765_000_000_000, () => 0.5);
    expect(k).toMatch(/^[A-Za-z0-9_-]{8,64}$/);
    expect(newKey()).not.toBe(newKey());
  });
});

describe("pickTrip", () => {
  const trips = [trip(1, { status: "completed" }), trip(2), trip(3, { status: "started" })];
  it("prefers the asked-for, then the running, then the next scheduled", () => {
    expect(pickTrip(trips, 1)?.id).toBe(1);
    expect(pickTrip(trips)?.id).toBe(3);
    expect(pickTrip(trips.slice(0, 2))?.id).toBe(2);
    expect(pickTrip(trips.slice(0, 1))?.id).toBe(1);
    expect(pickTrip([], 9)).toBeUndefined();
  });
});

describe("place and tally", () => {
  it("counts on, off, waiting and absent children", () => {
    const at = "2026-12-17T01:30:00Z";
    const t = trip(1, {
      stops: [
        {
          id: 10,
          seq: 1,
          name: "Gate",
          lat: 0,
          lon: 0,
          planned_offset_s: 0,
          students: [
            student(1, { last: { kind: "board", at, method: "rfid" } }),
            student(2, { absent: true }),
            student(3, { absent: true, last: { kind: "board", at, method: "manual" } }),
          ],
        },
      ],
      off_stop: [student(4), student(5, { last: { kind: "alight", at, method: "rfid" } })],
    });
    expect(placeOf(student(2, { absent: true }))).toBe("absent");
    expect(tally(t)).toEqual({ on: 2, off: 1, waiting: 1, absent: 1 });
  });
});

describe("actions", () => {
  it("lets the driver inspect and start a checked trip, the attendant only mark", () => {
    expect(actions(trip(1))).toEqual({ inspect: true, start: false, end: false, mark: false });
    expect(actions(trip(1, { inspection_ok: true })).start).toBe(true);
    expect(actions(trip(1, { inspection_ok: false, inspection_overridden: true })).start).toBe(
      true,
    );
    expect(actions(trip(1, { status: "started" }))).toEqual({
      inspect: false,
      start: false,
      end: true,
      mark: true,
    });
    expect(actions(trip(1, { status: "started", role: "attendant" }))).toEqual({
      inspect: false,
      start: false,
      end: false,
      mark: true,
    });
    expect(actions(trip(1, { role: "attendant", inspection_ok: true })).start).toBe(false);
  });
});

describe("photos", () => {
  it("measures base64 and picks a small picture size", () => {
    expect(base64Bytes("AAAA")).toBe(3);
    expect(base64Bytes("AAA=")).toBe(2);
    expect(base64Bytes("AA==")).toBe(1);
    expect(smallPictureSize(["4032x3024", "640x480", "352x288", "1920x1080"])).toBe("640x480");
    expect(smallPictureSize(["352x288", "320x240"])).toBe("320x240");
    expect(smallPictureSize(["Photo", "High"])).toBeUndefined();
  });
});
