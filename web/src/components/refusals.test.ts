import { describe, expect, it } from "vitest";

import { ApiError } from "@/api/client";

import { describeError } from "./errors";
import { REFUSAL_CODES, REFUSAL_REASONS, REFUSAL_TEXT, describeRefusal } from "./refusals";

// Step 9a-4, D17: every reason of R7's list (REFUSAL_REASONS, from
// docs/decisions/0014-evidence/9a4-facts-20261215.md) has a text; an
// unknown one falls back to the server's words; the gate's resource_busy
// is said in words.
describe("refusals in plain words", () => {
  it("every reason of R7's list has a text, for each of the four codes", () => {
    const missing: string[] = [];
    for (const code of REFUSAL_CODES) {
      for (const reason of REFUSAL_REASONS[code]) {
        const t = REFUSAL_TEXT[code][reason];
        if (!t || t.trim() === "" || t === reason) missing.push(`${code}/${reason}`);
      }
    }
    expect(missing).toEqual([]);
    const counted = REFUSAL_CODES.map((c) => `${c}: ${REFUSAL_REASONS[c].length}`);
    expect(counted).toEqual(["replication_refused: 23", "backup_refused: 11", "restore_refused: 20", "set_aside_refused: 4"]);
  });

  it("each reason's text is the title and the server's words follow; nothing changed is said for restores and discards", () => {
    const e = new ApiError(409, "restore_refused", "the guest is running; stop it first: a restore over the original needs it stopped", {
      details: { reason: "running", guest_id: "g", state: "running" },
      method: "POST",
    });
    expect(describeError(e)).toEqual({
      title: "The guest must be stopped first",
      text: "the guest is running; stop it first: a restore over the original needs it stopped. Nothing was changed.",
    });
    const clones = new ApiError(409, "restore_refused", "the guest's snapshots have clones (w4-c1, w4-c2); delete them first", {
      details: { reason: "has_clones", clones: ["w4-c1", "w4-c2"] },
    });
    expect(describeError(clones).text).toContain("w4-c1, w4-c2");
  });

  it("a reason the table does not have falls back to the server's message, never a code alone", () => {
    const e = new ApiError(409, "replication_refused", "the target refused: this node is not a member", {
      details: { reason: "not_member", status: 403 },
    });
    expect(describeRefusal(e)).toEqual({ title: "Refused", text: "the target refused: this node is not a member." });
    const none = new ApiError(409, "backup_refused", "backups are not available on this host", {});
    expect(describeRefusal(none)?.text).toBe("backups are not available on this host.");
  });

  it("the gate's resource_busy says the guest is busy and that nothing changed", () => {
    const e = new ApiError(
      409,
      "resource_busy",
      "a restore over the original of this guest has not been settled; the agent settles it within a minute, and the health check set_aside names it until then",
      { details: { task_id: "t-over" } },
    );
    expect(describeError(e).title).toBe("The guest is busy with another task");
    expect(describeError(e).text).toContain("Nothing was changed");
  });

  it("other errors are not taken for refusals", () => {
    expect(describeRefusal(new ApiError(409, "conflict", "x", {}))).toBeUndefined();
  });
});
