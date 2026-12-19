import { describe, expect, it } from "vitest";

import { ApiError, toApiError } from "@/api/client";

import { describeError } from "./errors";

const noQuorum = (details: Record<string, unknown>, message = "m") => new ApiError(503, "no_quorum", message, { details });

describe("describeError: the quorum refusals (web run W1, D5, D8)", () => {
  it("a node without quorum", () => {
    const d = describeError(noQuorum({ reason: "no_quorum", outcome: "not_written" }));
    expect(d.title).toBe("Refused: this node has no quorum");
    expect(d.text).toContain("Nothing was written");
  });

  it("a degraded session", () => {
    const d = describeError(noQuorum({ reason: "degraded_session", outcome: "not_written" }));
    expect(d.title).toBe("Refused: this session was opened without quorum");
    expect(d.text).toContain("Log in again once the cluster has quorum");
  });

  it("an unknown outcome is never presented as a failure that can simply be repeated", () => {
    const d = describeError(noQuorum({ outcome: "unknown" }, "no answer came"));
    expect(d.title).toBe("The outcome is unknown");
    expect(d.text).toContain("no answer came");
    expect(d.text).toContain("It was not repeated");
  });

  it("nothing written, with the server's message", () => {
    const d = describeError(noQuorum({ outcome: "not_written" }, "skep-cluster is not reachable"));
    expect(d).toEqual({ title: "Nothing was written", text: "skep-cluster is not reachable" });
  });

  it("the cluster's refusal carries its reason", () => {
    const d = describeError(new ApiError(409, "cluster_refused", "the cluster refused (refused): star is being removed"));
    expect(d.title).toBe("The cluster refused");
    expect(d.text).toContain("star is being removed");
  });

  it("another 503 is unchanged", () => {
    expect(describeError(new ApiError(503, "node_draining", "in maintenance")).title).toBe("The service is not available");
  });
});

describe("describeError: an answer that could not be read (step 9a-4 review fix F4)", () => {
  it("client_error has its own text, not 'cannot be reached'", () => {
    const d = describeError(toApiError(new TypeError("body stream ended early")));
    expect(d).toEqual({
      title: "The answer could not be read",
      text: "skep-api answered, but the answer was cut short or was not what this page expects. Reload; if it stays, look at the browser's console.",
    });
  });

  it("network_error keeps its text", () => {
    const d = describeError(new ApiError(0, "network_error", "skep-api cannot be reached."));
    expect(d).toEqual({ title: "skep-api cannot be reached", text: "Check that the service is running on the host." });
  });
});
