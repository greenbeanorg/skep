import { describe, expect, it } from "vitest";

import { membersByName } from "./members";

const m = (id: string, name: string) => ({ id, name });

describe("membersByName (web run W2 fix, F1)", () => {
  it("orders by name without case, ties by node ID", () => {
    const sorted = membersByName([m("3", "star"), m("1", "Star"), m("2", "langrishe"), m("4", "Smith"), m("0", "star")]);
    expect(sorted.map((x) => `${x.name}/${x.id}`)).toEqual(["langrishe/2", "Smith/4", "star/0", "Star/1", "star/3"]);
  });

  it("returns a copy and leaves the input as it was", () => {
    const input = [m("2", "b"), m("1", "a")];
    const sorted = membersByName(input);
    expect(sorted.map((x) => x.name)).toEqual(["a", "b"]);
    expect(input.map((x) => x.name)).toEqual(["b", "a"]);
  });
});
