import { describe, expect, it } from "@jest/globals";
import { type Draft, requestDetails } from "./request";

const empty: Draft = {
  direction: "to_school",
  name: "",
  mobile: "",
  relation: null,
  note: "",
  stopId: null,
};

describe("requestDetails", () => {
  it("stop change needs a note and keeps the direction", () => {
    expect(requestDetails("stop_change", empty)).toBeNull();
    expect(
      requestDetails("stop_change", { ...empty, direction: "from_school", note: " Maple St " }),
    ).toEqual({
      direction: "from_school",
      note: "Maple St",
    });
  });
  it("stop change with a picked stop: note optional", () => {
    expect(requestDetails("stop_change", { ...empty, stopId: 42 })).toEqual({
      direction: "to_school",
      stop_id: 42,
    });
    expect(requestDetails("stop_change", { ...empty, stopId: 42, note: "from Monday" })).toEqual({
      direction: "to_school",
      stop_id: 42,
      note: "from Monday",
    });
  });
  it("pickup person needs name, a valid mobile and a relation", () => {
    const d = { ...empty, name: "Ravi", mobile: "+91 98765 43210", relation: "sibling" as const };
    expect(requestDetails("pickup_person", d)).toEqual({
      name: "Ravi",
      mobile: "9876543210",
      relation: "sibling",
    });
    expect(requestDetails("pickup_person", { ...d, mobile: "12345" })).toBeNull();
    expect(requestDetails("pickup_person", { ...d, relation: null })).toBeNull();
    expect(requestDetails("pickup_person", { ...d, name: " " })).toBeNull();
  });
  it("contact: note required, mobile optional but valid when given", () => {
    expect(requestDetails("contact", { ...empty, note: "new number" })).toEqual({
      note: "new number",
    });
    expect(requestDetails("contact", { ...empty, note: "x", mobile: "09876543210" })).toEqual({
      note: "x",
      mobile: "9876543210",
    });
    expect(requestDetails("contact", { ...empty, note: "x", mobile: "555" })).toBeNull();
  });
  it("other needs a note and sends nothing else", () => {
    expect(requestDetails("other", { ...empty, name: "x" })).toBeNull();
    expect(requestDetails("other", { ...empty, name: "x", note: "hello" })).toEqual({
      note: "hello",
    });
  });
});
