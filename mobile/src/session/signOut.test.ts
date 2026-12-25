import { afterEach, beforeEach, describe, expect, it, jest } from "@jest/globals";

jest.mock("../api/client", () => ({ api: {} }));
jest.mock("../driver/tripLocation", () => ({ stopCrewTripLocation: async () => {} }));
jest.mock("./store", () => ({ clearSession: async () => {} }));

import { signOut } from "./signOut";

describe("signOut", () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });
  afterEach(() => {
    jest.useRealTimers();
  });

  const deps = (logout: () => Promise<unknown>) => {
    const order: string[] = [];
    return {
      order,
      deps: {
        logout: async () => {
          order.push("logout");
          return logout();
        },
        clearCache: () => {
          order.push("cache");
        },
        clearSession: async () => {
          order.push("session");
        },
        stopLocation: async () => {
          order.push("stopLocation");
        },
        waitMs: 1000,
      },
    };
  };

  it("ends the server session, stops background location, then clears the phone", async () => {
    const { order, deps: d } = deps(async () => undefined);
    await signOut(d);
    expect(order).toEqual(["logout", "stopLocation", "cache", "session"]);
  });

  it("still signs out when the server call fails", async () => {
    const { order, deps: d } = deps(async () => {
      throw new TypeError("Network request failed");
    });
    await signOut(d);
    expect(order).toEqual(["logout", "stopLocation", "cache", "session"]);
  });

  it("still signs out when the server never answers", async () => {
    const { order, deps: d } = deps(() => new Promise(() => {}));
    const p = signOut(d);
    await jest.advanceTimersByTimeAsync(1000);
    await p;
    expect(order).toEqual(["logout", "stopLocation", "cache", "session"]);
  });
});
