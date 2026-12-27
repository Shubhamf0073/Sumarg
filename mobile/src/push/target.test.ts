import { describe, expect, it } from "@jest/globals";
import type { Session } from "../session/principal";
import { pushData, tapTarget } from "./target";

const parent: Session = { token: "1.a", principal: "parent" };
const student: Session = { token: "1.s", principal: "student" };
const driver: Session = { token: "1.b", principal: "driver" };
const staff: Session = { token: "1.c", principal: "staff" };

const req = (content: unknown, trigger: unknown = null) => ({
  content: { data: content },
  trigger,
});

describe("pushData", () => {
  it("reads content.data, then Android's remoteMessage.data, then the iOS payload", () => {
    expect(pushData(req({ screen: "home" }))).toEqual({ screen: "home" });
    expect(
      pushData(
        req({}, { type: "push", remoteMessage: { data: { screen: "child", student_id: "4" } } }),
      ),
    ).toEqual({ screen: "child", student_id: "4" });
    expect(
      pushData(req(null, { type: "push", payload: { aps: {}, screen: "tracking", trip_id: "9" } })),
    ).toEqual({ aps: {}, screen: "tracking", trip_id: "9" });
  });

  it("is null without a screen or for junk", () => {
    expect(pushData(req({ event: "boarded" }))).toBeNull();
    expect(pushData(null)).toBeNull();
    expect(pushData("x")).toBeNull();
    expect(pushData({ content: { data: [1] } })).toBeNull();
  });
});

describe("tapTarget", () => {
  it("opens the screen a parent push names", () => {
    expect(tapTarget(req({ screen: "child", student_id: "7", trip_id: "3" }), parent)).toEqual({
      pathname: "/(parent)/child/[id]",
      params: { id: "7" },
    });
    // Live location off (the server says so in /api/me; off until it answers): a tracking push opens the trip.
    expect(tapTarget(req({ screen: "tracking", trip_id: "3" }), parent)).toEqual({
      pathname: "/(parent)/trip/[id]",
      params: { id: "3" },
    });
    expect(tapTarget(req({ screen: "home" }), parent)).toEqual({
      pathname: "/(parent)/parent-home",
    });
  });

  it("opens nothing signed out, for a driver, on the PIN screen, or for a staff alert", () => {
    const child = req({ screen: "child", student_id: "7" });
    expect(tapTarget(child, null)).toBeNull();
    expect(tapTarget(child, driver)).toBeNull();
    expect(tapTarget(child, { ...driver, mustChangePin: true })).toBeNull();
    expect(tapTarget(req({ screen: "alert", alert_id: "2" }), parent)).toBeNull();
    expect(tapTarget(req({ screen: "alert", alert_id: "2" }), driver)).toBeNull();
  });

  it("opens the alerts inbox with the pushed alert for staff, and nothing a parent push names", () => {
    expect(tapTarget(req({ screen: "alert", alert_id: "42", kind: "sos" }), staff)).toEqual({
      pathname: "/(staff)/staff-alerts",
      params: { alert: "42" },
    });
    expect(
      tapTarget(
        req({}, { type: "push", remoteMessage: { data: { screen: "alert", alert_id: 9 } } }),
        staff,
      ),
    ).toEqual({ pathname: "/(staff)/staff-alerts", params: { alert: "9" } });
    expect(tapTarget(req({ screen: "alert", alert_id: "x" }), staff)).toEqual({
      pathname: "/(staff)/staff-alerts",
    });
    expect(tapTarget(req({ screen: "child", student_id: "7" }), staff)).toBeNull();
  });

  it("routes student pushes inside /(student) only and drops parent/staff screens", () => {
    expect(tapTarget(req({ screen: "home" }), student)).toEqual({
      pathname: "/(student)/student-home",
    });
    expect(tapTarget(req({ screen: "trip", trip_id: "11" }), student)).toEqual({
      pathname: "/(student)/student-home",
    });
    expect(tapTarget(req({ screen: "pass" }), student)).toEqual({
      pathname: "/(student)/student-pass",
    });
    expect(tapTarget(req({ screen: "announcements" }), student)).toEqual({
      pathname: "/(student)/student-notices",
    });
    expect(tapTarget(req({ screen: "notifications" }), student)).toEqual({
      pathname: "/(student)/student-notices",
    });
    expect(tapTarget(req({ screen: "alert", alert_id: "42" }), student)).toBeNull();
    expect(tapTarget(req({ screen: "child", student_id: "7" }), student)).toBeNull();
  });
});
