import { describe, expect, it } from "@jest/globals";
import { homeGroup, LANDING, redirectTarget, type Session } from "./principal";

const parent: Session = { token: "t1.x", principal: "parent" };
const student: Session = { token: "t1.s", principal: "student" };
const driver: Session = { token: "t1.y", principal: "driver" };
const staff: Session = { token: "t1.z", principal: "staff" };

describe("homeGroup", () => {
  it("sends signed-out users to the auth stack", () => {
    expect(homeGroup(null)).toBe("(auth)");
  });

  it("picks the tab set from the principal", () => {
    expect(homeGroup(parent)).toBe("(parent)");
    expect(homeGroup(student)).toBe("(student)");
    expect(homeGroup(driver)).toBe("(driver)");
    expect(homeGroup(staff)).toBe("(staff)");
    // the PIN screen is the crew's: a staff or student session never lands there
    expect(homeGroup({ ...staff, mustChangePin: true })).toBe("(staff)");
    expect(homeGroup({ ...student, mustChangePin: true })).toBe("(student)");
  });

  it("keeps a driver on an admin-set PIN on the change screen", () => {
    expect(homeGroup({ ...driver, mustChangePin: true })).toBe("(pin)");
    expect(homeGroup({ ...parent, mustChangePin: true })).toBe("(parent)");
  });

  it("has a landing screen for every group", () => {
    for (const g of ["(auth)", "(parent)", "(student)", "(driver)", "(staff)", "(pin)"] as const) {
      expect(LANDING[g]).toContain(g);
    }
  });
});

describe("redirectTarget", () => {
  it("waits for the session and the navigator", () => {
    expect(redirectTarget(false, true, null, undefined)).toBeNull();
    expect(redirectTarget(true, false, null, undefined)).toBeNull();
  });

  it("sends the start address to the user's landing screen", () => {
    expect(redirectTarget(true, true, null, undefined)).toBe("/(auth)/login");
    expect(redirectTarget(true, true, parent, undefined)).toBe("/(parent)/parent-home");
    expect(redirectTarget(true, true, student, undefined)).toBe("/(student)/student-home");
    expect(redirectTarget(true, true, student, "(parent)")).toBe("/(student)/student-home");
    expect(redirectTarget(true, true, driver, undefined)).toBe("/(driver)/driver-home");
    expect(redirectTarget(true, true, staff, undefined)).toBe("/(staff)/staff-alerts");
    expect(redirectTarget(true, true, staff, "(parent)")).toBe("/(staff)/staff-alerts");
    expect(redirectTarget(true, true, { ...driver, mustChangePin: true }, undefined)).toBe(
      "/(pin)/change-pin",
    );
  });

  it("moves a user out of another group or the not-found screen", () => {
    expect(redirectTarget(true, true, null, "(parent)")).toBe("/(auth)/login");
    expect(redirectTarget(true, true, parent, "(driver)")).toBe("/(parent)/parent-home");
    expect(redirectTarget(true, true, student, "(driver)")).toBe("/(student)/student-home");
    expect(redirectTarget(true, true, driver, "+not-found")).toBe("/(driver)/driver-home");
  });

  it("stays when the user is already in their group", () => {
    expect(redirectTarget(true, true, null, "(auth)")).toBeNull();
    expect(redirectTarget(true, true, parent, "(parent)")).toBeNull();
    expect(redirectTarget(true, true, student, "(student)")).toBeNull();
    expect(redirectTarget(true, true, { ...driver, mustChangePin: true }, "(pin)")).toBeNull();
  });
});
