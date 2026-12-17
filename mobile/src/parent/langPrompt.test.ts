import { describe, expect, it } from "@jest/globals";
import { langSuggestion } from "./langPrompt";

describe("langSuggestion", () => {
  it("offers the phone's gu/hi over a different saved language", () => {
    expect(langSuggestion("en", "gu", false)).toBe("gu");
    expect(langSuggestion("gu", "hi", false)).toBe("hi");
  });
  it("offers nothing once asked, when they match, or for an English/other phone", () => {
    expect(langSuggestion("en", "gu", true)).toBeNull();
    expect(langSuggestion("gu", "gu", false)).toBeNull();
    expect(langSuggestion("gu", "en", false)).toBeNull();
    expect(langSuggestion("en", "fr", false)).toBeNull();
    expect(langSuggestion("en", null, false)).toBeNull();
  });
});
