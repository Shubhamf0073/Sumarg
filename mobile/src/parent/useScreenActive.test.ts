import { describe, expect, it } from "@jest/globals";
import { pollingAllowed } from "./useScreenActive";

describe("pollingAllowed", () => {
  it("polls only on a focused screen with the app in front", () => {
    expect(pollingAllowed(true, "active")).toBe(true);
    expect(pollingAllowed(false, "active")).toBe(false);
    expect(pollingAllowed(true, "background")).toBe(false);
    expect(pollingAllowed(true, "inactive")).toBe(false);
  });
});
