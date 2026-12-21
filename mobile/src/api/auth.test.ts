import { describe, expect, it, jest } from "@jest/globals";

jest.mock("expo-notifications", () => ({}));
jest.mock("expo-secure-store", () => ({}));

import {
  CODE_RE,
  changePinErrorKey,
  MOBILE_RE,
  normalise,
  SCHOOL_CODE_RE,
  signInErrorKey,
} from "./auth";

describe("signInErrorKey", () => {
  it("maps statuses to one line each, without saying whether the mobile is known", () => {
    expect(signInErrorKey(401, "bad_credentials")).toBe("auth.err.badCode");
    expect(signInErrorKey(429, "rate_limited")).toBe("auth.err.tooMany");
    expect(signInErrorKey(423, "school_closed")).toBe("auth.err.schoolClosed");
    expect(signInErrorKey(422)).toBe("auth.err.invalid");
    expect(signInErrorKey(500)).toBe("auth.err.network");
    expect(signInErrorKey(401, "bad_credentials", "auth.err.badPin")).toBe("auth.err.badPin");
    // Staff app: a password an admin set is changed on the portal first (M8R.27).
    expect(signInErrorKey(401, "bad_credentials", "auth.err.badPassword")).toBe(
      "auth.err.badPassword",
    );
    expect(signInErrorKey(403, "secret_change_required", "auth.err.badPassword")).toBe(
      "auth.err.setPasswordFirst",
    );
  });
});

describe("changePinErrorKey", () => {
  it("maps the change-PIN answers", () => {
    expect(changePinErrorKey(422, "current_secret_wrong")).toBe("pin.err.wrong");
    expect(changePinErrorKey(422, "value_invalid")).toBe("pin.err.same");
    expect(changePinErrorKey(409, "secret_changed")).toBe("pin.err.changed");
    expect(changePinErrorKey(423, "tenant_read_only")).toBe("pin.err.readOnly");
    expect(changePinErrorKey(400, "validation_failed")).toBe("pin.err.invalid");
    expect(changePinErrorKey(500)).toBe("auth.err.network");
  });
});

describe("normalise", () => {
  it.each([
    ["98765 43210", "9876543210"],
    ["+91 98765-43210", "9876543210"],
    ["09876543210", "9876543210"],
    ["9876543210", "9876543210"],
  ])("mobile %s", (raw, want) => {
    const n = normalise({ school_code: "  DPS-Bopal ", mobile: raw });
    expect(n).toEqual({ school_code: "dps-bopal", mobile: want });
    expect(SCHOOL_CODE_RE.test(n.school_code) && MOBILE_RE.test(n.mobile)).toBe(true);
  });

  it("does not invent a valid mobile", () => {
    expect(MOBILE_RE.test(normalise({ school_code: "x", mobile: "12345" }).mobile)).toBe(false);
    expect(MOBILE_RE.test(normalise({ school_code: "x", mobile: "5876543210" }).mobile)).toBe(
      false,
    );
  });

  it("checks codes", () => {
    expect(CODE_RE.test("012345")).toBe(true);
    expect(CODE_RE.test("12345")).toBe(false);
  });
});
