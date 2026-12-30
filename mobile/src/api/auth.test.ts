import { afterEach, beforeEach, describe, expect, it, jest } from "@jest/globals";

const mockSaveSession = jest.fn(async (_session: unknown) => {});
const mockGetItemAsync = jest.fn(async (_k: string) => "123e4567-e89b-12d3-a456-426614174000");

jest.mock("expo-notifications", () => ({}));
jest.mock("expo-secure-store", () => ({
  getItemAsync: (k: string) => mockGetItemAsync(k),
  setItemAsync: jest.fn(async () => {}),
  deleteItemAsync: jest.fn(async () => {}),
}));
jest.mock("../session/store", () => ({
  saveSession: (s: unknown) => mockSaveSession(s),
  clearSession: jest.fn(async () => {}),
  setMustChangePin: jest.fn(async () => {}),
  currentPrincipal: jest.fn(() => null),
  currentToken: jest.fn(() => null),
}));

import {
  CODE_RE,
  changePinErrorKey,
  fetchAuthConfig,
  MOBILE_RE,
  normalise,
  requestCode,
  requestStudentCode,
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

describe("staging zero-2FA auth flow (M12.0)", () => {
  const realFetch = globalThis.fetch;

  beforeEach(() => {
    mockSaveSession.mockClear();
  });

  afterEach(() => {
    globalThis.fetch = realFetch;
  });

  it("fetchAuthConfig returns server flag and fails closed to false on error", async () => {
    globalThis.fetch = jest.fn(async () =>
      new Response(JSON.stringify({ staging_disable_2fa: true }), {
        status: 200,
        headers: { "content-type": "application/json" },
      }),
    ) as unknown as typeof fetch;
    await expect(fetchAuthConfig()).resolves.toEqual({ staging_disable_2fa: true });

    globalThis.fetch = jest.fn(async () => new Response("nope", { status: 500 })) as unknown as typeof fetch;
    await expect(fetchAuthConfig()).resolves.toEqual({ staging_disable_2fa: false });

    globalThis.fetch = jest.fn(async () => {
      throw new TypeError("offline");
    }) as unknown as typeof fetch;
    await expect(fetchAuthConfig()).resolves.toEqual({ staging_disable_2fa: false });
  });

  it("requestCode supports 1-step staging_direct session and normal 202 empty-body OTP", async () => {
    const mockFetch = jest.fn(async (input: RequestInfo | URL) => {
      const req = input as Request;
      const body = JSON.parse(await req.clone().text()) as { install_id?: string };
      expect(body.install_id).toBe("123e4567-e89b-12d3-a456-426614174000");
      expect(req.headers.get("X-Install-Id")).toBe("123e4567-e89b-12d3-a456-426614174000");
      return new Response(
        JSON.stringify({
          staging_direct: true,
          token: "1.parent-direct",
          client: "parent_app",
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      );
    });
    globalThis.fetch = mockFetch as unknown as typeof fetch;

    await expect(
      requestCode({ school_code: "demo", mobile: "9100000001" }),
    ).resolves.toEqual({ stagingDirect: true });
    expect(mockSaveSession).toHaveBeenCalledWith({
      token: "1.parent-direct",
      principal: "parent",
    });

    mockSaveSession.mockClear();
    globalThis.fetch = jest.fn(async () => new Response(null, { status: 202 })) as unknown as typeof fetch;
    await expect(
      requestCode({ school_code: "demo", mobile: "9100000001" }),
    ).resolves.toEqual({ stagingDirect: false });
    expect(mockSaveSession).not.toHaveBeenCalled();
  });

  it("requestStudentCode supports 1-step staging_direct session and normal 200 empty-body OTP", async () => {
    globalThis.fetch = jest.fn(async (input: RequestInfo | URL) => {
      const req = input as Request;
      const body = JSON.parse(await req.clone().text()) as { install_id?: string };
      expect(body.install_id).toBe("123e4567-e89b-12d3-a456-426614174000");
      return new Response(
        JSON.stringify({
          staging_direct: true,
          token: "2.student-direct",
          client: "student_app",
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      );
    }) as unknown as typeof fetch;

    await expect(
      requestStudentCode({ school_code: "demo-uni", mobile: "9200000001" }),
    ).resolves.toEqual({ stagingDirect: true });
    expect(mockSaveSession).toHaveBeenCalledWith({
      token: "2.student-direct",
      principal: "student",
    });

    mockSaveSession.mockClear();
    globalThis.fetch = jest.fn(async () => new Response("", { status: 200 })) as unknown as typeof fetch;
    await expect(
      requestStudentCode({ school_code: "demo-uni", mobile: "9200000001" }),
    ).resolves.toEqual({ stagingDirect: false });
    expect(mockSaveSession).not.toHaveBeenCalled();
  });

  it("parses structured JSON error codes on parseAs text endpoints and trims staging tokens", async () => {
    globalThis.fetch = jest.fn(async () =>
      new Response(JSON.stringify({ code: "school_closed" }), {
        status: 423,
        headers: { "content-type": "application/json" },
      }),
    ) as unknown as typeof fetch;
    await expect(
      requestCode({ school_code: "demo", mobile: "9100000001" }),
    ).rejects.toMatchObject({ key: "auth.err.schoolClosed" });

    // Status 403 only maps to schoolClosed when JSON error .code is parsed from the text body.
    globalThis.fetch = jest.fn(async () =>
      new Response(JSON.stringify({ code: "school_closed" }), {
        status: 403,
        headers: { "content-type": "application/json" },
      }),
    ) as unknown as typeof fetch;
    await expect(
      requestStudentCode({ school_code: "demo-uni", mobile: "9200000001" }),
    ).rejects.toMatchObject({ key: "auth.err.schoolClosed" });

    // Whitespace-only token is rejected rather than saved.
    globalThis.fetch = jest.fn(async () =>
      new Response(JSON.stringify({ staging_direct: true, token: "   \n " }), {
        status: 200,
        headers: { "content-type": "application/json" },
      }),
    ) as unknown as typeof fetch;
    await expect(
      requestCode({ school_code: "demo", mobile: "9100000001" }),
    ).rejects.toMatchObject({ key: "auth.err.network" });
    expect(mockSaveSession).not.toHaveBeenCalled();
  });
});
