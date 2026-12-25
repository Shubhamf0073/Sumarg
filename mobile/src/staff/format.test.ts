import { describe, expect, it, jest } from "@jest/globals";

jest.mock("expo-secure-store", () => ({}));

import { type InboxAlert, withAck, withoutAlert } from "../api/staff";
import en from "../i18n/en.json";
import { alertParam, kindKey, severityTone, staffDeepLink, where } from "./format";

const alert = (id: number, status: InboxAlert["status"] = "open") =>
  ({ id, status, acknowledged_at: null }) as InboxAlert;

describe("kindKey", () => {
  it("names every kind the inbox lists, and a new one as a bus alert", () => {
    for (const k of [
      "sos",
      "overspeed",
      "not_dropped",
      "inspection_failed",
      "unit_offline",
      "left_on_bus",
      "not_on_bus",
    ]) {
      expect(kindKey(k)).toBe(`alert.kind.${k}`);
      expect(en[kindKey(k)]).toBeTruthy();
    }
    expect(kindKey("bus_on_fire")).toBe("alert.kind.other"); // a kind newer than this build
  });
});

describe("severityTone", () => {
  it("colours critical red and high amber", () => {
    expect(severityTone("critical")).toBe("red");
    expect(severityTone("high")).toBe("amber");
    expect(severityTone("normal")).toBe("sub");
  });
});

describe("where", () => {
  it("joins what is known", () => {
    expect(where({ bus: { id: 1, label: "Bus 12" }, route: { id: 2, label: "R-01" } })).toBe(
      "Bus 12 · R-01",
    );
    expect(where({ bus: { id: 1, label: "Bus 12" }, route: null })).toBe("Bus 12");
    expect(where({ bus: null, route: null })).toBe("");
  });
});

describe("alertParam / staffDeepLink", () => {
  it("reads a positive id only", () => {
    expect(alertParam("42")).toBe(42);
    expect(alertParam(["7", "8"])).toBe(7);
    for (const bad of [undefined, "", "0", "-1", "4x", "01"]) expect(alertParam(bad)).toBeNull();
  });

  it("opens the inbox for an alert push only", () => {
    expect(staffDeepLink({ screen: "alert", alert_id: 5 })).toEqual({
      pathname: "/(staff)/staff-alerts",
      params: { alert: "5" },
    });
    expect(staffDeepLink({ screen: "alert" })).toEqual({ pathname: "/(staff)/staff-alerts" });
    expect(staffDeepLink({ screen: "home" })).toBeNull();
  });
});

describe("inbox cache updates", () => {
  it("acknowledging changes only that alert", () => {
    const got = withAck([alert(1), alert(2)], 2, {
      status: "acknowledged",
      acknowledged_at: "2026-12-21T04:00:00Z",
    });
    expect(got?.map((a) => [a.id, a.status])).toEqual([
      [1, "open"],
      [2, "acknowledged"],
    ]);
    expect(
      withAck(undefined, 2, { status: "acknowledged", acknowledged_at: null }),
    ).toBeUndefined();
  });

  it("a resolved alert leaves the active list", () => {
    expect(withoutAlert([alert(1), alert(2)], 1)?.map((a) => a.id)).toEqual([2]);
  });
});
