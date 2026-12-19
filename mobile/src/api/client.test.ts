import { afterEach, beforeEach, describe, expect, it, jest } from "@jest/globals";
import { RequestTimeout, timedFetch } from "./client";

describe("timedFetch", () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });
  afterEach(() => {
    jest.useRealTimers();
  });

  it("passes a response through when it arrives in time", async () => {
    const ok = new Response(null, { status: 202 });
    const f = timedFetch(1000, async () => ok);
    await expect(f(new Request("https://example.invalid/api/x"))).resolves.toBe(ok);
  });

  it("rejects and aborts a request that never settles", async () => {
    let seen: AbortSignal | undefined;
    const f = timedFetch(1000, (req) => {
      seen = req.signal;
      return new Promise<Response>(() => {}); // a stalled connection: never answers, ignores the abort
    });
    const p = f(new Request("https://example.invalid/api/x"));
    jest.advanceTimersByTime(1000);
    await expect(p).rejects.toBeInstanceOf(RequestTimeout);
    expect(seen?.aborted).toBe(true);
  });

  it("passes a network error through", async () => {
    const f = timedFetch(1000, async () => {
      throw new TypeError("Network request failed");
    });
    await expect(f(new Request("https://example.invalid/api/x"))).rejects.toThrow(
      "Network request failed",
    );
  });
});
