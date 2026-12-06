import { describe, expect, it } from "vitest";

import { ApiError } from "@/api/client";

import { describeError, isNodeError, isUnknownNode } from "./errors";

// Web run W2, D8: a forward that cannot be made, in plain words, one text
// per code, naming the node; for a change, the outcome.
function forward(code: string, outcome: "not_written" | "unknown", method = "GET"): ApiError {
  return new ApiError(503, code, "server text", {
    details: { node_id: "33333333-3333-4333-8333-333333333333", node_name: "star", outcome },
    node: "star",
    method,
  });
}

const CODES: Record<string, string> = {
  node_unreachable: "star cannot be reached",
  node_behind: "star has not caught up yet",
  node_clock_skew: "star's clock is too far off",
  node_version_mismatch: "star runs another build",
};

describe("describeError: a forward that cannot be made", () => {
  for (const [code, title] of Object.entries(CODES)) {
    it(`${code}, a read: names the node, and says nothing about writing`, () => {
      const d = describeError(forward(code, "not_written"));
      expect(d.title).toBe(title);
      expect(d.text).toContain("star");
      expect(d.text).not.toContain("Nothing was done");
    });

    it(`${code}, a change with nothing written: says nothing was done`, () => {
      const d = describeError(forward(code, "not_written", "POST"));
      expect(d.title).toBe(title);
      expect(d.text).toContain("Nothing was done.");
    });

    it(`${code}, a change with an unknown outcome: the unknown-outcome text, never "nothing was done"`, () => {
      const d = describeError(forward(code, "unknown", "DELETE"));
      expect(d.title).toBe("The outcome on star is unknown");
      expect(d.text).toContain("It was not repeated");
      expect(d.text).not.toContain("Nothing was done");
    });
  }

  it("a read with an unknown outcome says no complete answer came", () => {
    const d = describeError(forward("node_unreachable", "unknown"));
    expect(d.title).toBe("star cannot be reached");
    expect(d.text).toContain("No complete answer came back.");
  });

  it("names the node by ID when its name is not given", () => {
    const e = new ApiError(503, "node_unreachable", "x", { details: { node_id: "id-9", outcome: "not_written" }, method: "GET" });
    expect(describeError(e).title).toBe("id-9 cannot be reached");
  });

  it("a node no member has, on a request that named it", () => {
    const e = new ApiError(404, "not_found", "no node is named nosuchnode in this cluster", {
      node: "nosuchnode",
      details: { reason: "unknown_node", node: "nosuchnode" },
    });
    expect(isUnknownNode(e)).toBe(true);
    expect(isNodeError(e)).toBe(true);
    expect(describeError(e)).toEqual({
      title: "No node is named nosuchnode",
      text: expect.stringContaining("not a member of this cluster") as string,
    });
  });

  it("an unknown node is recognised by the reason, whatever the message says", () => {
    const e = new ApiError(404, "not_found", "something else entirely", { details: { reason: "unknown_node", node: "x" } });
    expect(isUnknownNode(e)).toBe(true);
    expect(describeError(e).title).toBe("No node is named x");
  });

  it("an unknown node with no name given never says undefined", () => {
    for (const details of [{ reason: "unknown_node" }, { reason: "unknown_node", node: "" }, { reason: "unknown_node", node: 7 }]) {
      const d = describeError(new ApiError(404, "not_found", "m", { details }));
      expect(d).toEqual({
        title: "No such node",
        text: "The address names a node that is not a member of this cluster: the link may be out of date.",
      });
      expect(d.title + d.text).not.toContain("undefined");
    }
  });

  it("another 404 is not an unknown node", () => {
    expect(isUnknownNode(new ApiError(404, "not_found", "task not found", { node: "star" }))).toBe(false);
    // The old message without the reason is no longer enough.
    expect(isUnknownNode(new ApiError(404, "not_found", "no node is named x in this cluster", { node: "x" }))).toBe(false);
  });

  it("the reason with another code or status is not an unknown node", () => {
    const details = { reason: "unknown_node", node: "x" };
    expect(isUnknownNode(new ApiError(404, "forbidden", "m", { node: "x", details }))).toBe(false);
    expect(isUnknownNode(new ApiError(400, "not_found", "m", { node: "x", details }))).toBe(false);
    expect(isUnknownNode(new ApiError(503, "no_quorum", "m", { node: "x", details }))).toBe(false);
  });
});
