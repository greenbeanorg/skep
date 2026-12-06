import { describe, expect, it } from "vitest";

import { ApiError } from "@/api/client";

import { describeError } from "./errors";

function noQuorum(details: Record<string, unknown>): ApiError {
  return new ApiError(503, "no_quorum", "the write was sent, its result is unknown", { details });
}

describe("describeError: no_quorum", () => {
  it("an unknown outcome is unknown whatever the reason", () => {
    for (const reason of ["no_quorum", "degraded_session", undefined]) {
      const d = describeError(noQuorum({ reason, outcome: "unknown" }));
      expect(d.title).toBe("The outcome is unknown");
      expect(d.text).toContain("It was not repeated");
      expect(`${d.title} ${d.text}`).not.toContain("Nothing was written");
    }
  });

  it("a refusal with nothing written says so", () => {
    expect(describeError(noQuorum({ reason: "no_quorum", outcome: "not_written" }))).toMatchObject({
      title: "Refused: this node has no quorum",
      text: expect.stringContaining("Nothing was written") as string,
    });
    expect(describeError(noQuorum({ reason: "degraded_session", outcome: "not_written" })).title).toBe(
      "Refused: this session was opened without quorum",
    );
    expect(describeError(noQuorum({ outcome: "not_written" })).title).toBe("Nothing was written");
  });
});
