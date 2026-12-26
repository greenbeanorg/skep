// A planned move on a guest's page (ADR 0014 amendment 11, D20). The fake
// answers as the API does; refusals and views are copied from the Go code
// (docs/decisions/0014-evidence/9b1b-facts-20261224.md).

import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { BACKGROUND_HEADER } from "@/api/client";
import type { Container, MoveView } from "@/api/types";
import { resetQuorum } from "@/app/quorum";
import {
  ADMIN,
  CLUSTER2,
  J,
  JP,
  LANGRISHE,
  OPERATOR,
  SELF,
  STAR,
  VIEWER,
  backupFile,
  backupList,
  jobView,
  refusal,
  renderApp,
  replicated,
  replicationView,
  setAsideList,
  replicaList,
} from "@/pages/backups/testing";
import { cluster, fakeApi, type Call, type Replier, type Reply } from "@/pages/cluster/testing";

import { ABORT_TEXT, STEP_TEXT, STEP_UNKNOWN, abortOffered, abortReason, lostSnapshots, stepsOf } from "./moveText";

const M1 = "77777777-7777-4777-8777-777777777777";
const S1 = "88888888-8888-4888-8888-888888888888";
const S2 = "99999999-9999-4999-8999-999999999999";
const VM_ID = "0b0b6f4e-5d0c-4a52-9a43-0d2f8a1f3c11";
const VP = `/api/v1/vms/${VM_ID}`;

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
});
afterEach(() => {
  resetQuorum();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const ok = (body: unknown, servedBy?: string): Reply => ({ status: 200, body, headers: servedBy ? { "Skep-Node": servedBy } : undefined });

function view(over: Partial<MoveView> = {}): MoveView {
  return { guest_id: J.id, moving: false, activation_pending: false, last_move: null, start_failed: false, ...over } as MoveView;
}
/** The jail leaving smith for star. */
function movingAt(step: string | undefined, over: Partial<MoveView> = {}): MoveView {
  return view({
    moving: true,
    move_id: M1,
    from: SELF,
    to: STAR,
    ...(step ? { step: step as MoveView["step"], message: `message of ${step}`, since: new Date(Date.now() - 5_000).toISOString() } : {}),
    ...over,
  });
}
const last = (result: string, detail = "", over = {}) => ({ move_id: M1, from: SELF, to: STAR, result, detail, ...over }) as MoveView["last_move"];
const RUNNING: Container = { ...J, state: "running", desired_state: "running", started_once: true };
const LEAVING = { ...RUNNING, moving: { state: "leaving", move_id: M1 } } as Container;

function vmDoc(over: Record<string, unknown> = {}) {
  return {
    id: VM_ID,
    name: "mb-v1",
    engine: "bhyve",
    firmware: "uefi",
    cpu_count: 1,
    memory_bytes: 1 << 29,
    provisioned: true,
    desired_state: "stopped",
    observed: { state: "stopped" },
    node_id: SELF,
    config: {},
    disks: [],
    nics: [],
    created_at: "2026-12-15T00:00:00Z",
    updated_at: "2026-12-15T00:00:00Z",
    ...over,
  };
}
const snap = (id: string, name: string) => ({ id, name, created_at: "2026-12-15T00:00:00Z", used_bytes: 0, clones: [], disks: [] });

function replies(extra: Record<string, Replier> = {}): Record<string, Replier> {
  return {
    "GET /api/v1/cluster": ok(CLUSTER2),
    [`GET ${JP}`]: ok(RUNNING),
    [`GET ${JP}/snapshots`]: ok({ items: [] }),
    [`GET ${JP}/console-log`]: ok({ text: "", truncated: false }),
    [`GET ${JP}/replication`]: ok(replicated()),
    [`GET ${JP}/backup-job`]: ok(jobView()),
    [`GET ${JP}/move`]: ok(view()),
    [`GET ${VP}`]: ok(vmDoc()),
    [`GET ${VP}/snapshots`]: ok({ items: [] }),
    [`GET ${VP}/replication`]: ok(replicated({ guest_id: VM_ID })),
    [`GET ${VP}/backup-job`]: ok(jobView({ guest_id: VM_ID })),
    [`GET ${VP}/move`]: ok(view({ guest_id: VM_ID })),
    ...extra,
  };
}

const user = () => userEvent.setup({ advanceTimers: (ms) => vi.advanceTimersByTime(ms) });
const card = async () => within(await screen.findByTestId("move-card"));
const sent = (calls: Call[], method: string, path: string) => calls.filter((c) => c.key === `${method} ${path}`);
const pass = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
const guestCallsWithNode = (calls: Call[]) => calls.filter((c) => /\/(vms|containers)\/[^?]*\?.*node=/.test(c.key));

describe("the words of a move", () => {
  it("steps: a guest that did not run has no copying while running, no stopping, no starting", () => {
    expect(stepsOf(false)).toEqual(["marking", "last_copy", "confirming", "changing_owner", "activating"]);
    expect(stepsOf(true)).toEqual(["marking", "copying", "stopping", "last_copy", "confirming", "changing_owner", "activating", "starting"]);
    for (const s of stepsOf(true)) expect(STEP_TEXT[s]).toBeTruthy();
  });

  it("abort is offered up to confirming, and with no step while the old node owns the guest (D12)", () => {
    for (const s of ["marking", "copying", "stopping", "last_copy", "confirming"]) expect(abortOffered(movingAt(s), SELF), s).toBe(true);
    for (const s of ["changing_owner", "activating", "starting", "converting", "aborting"]) expect(abortOffered(movingAt(s), SELF), s).toBe(false);
    expect(abortOffered(movingAt(undefined), SELF)).toBe(true);
    expect(abortOffered(movingAt(undefined), STAR)).toBe(false);
    expect(abortOffered(movingAt(undefined, { activation_pending: true }), SELF)).toBe(false);
    expect(abortOffered(view(), SELF)).toBe(false);
  });

  it("an unknown detail shows the raw word", () => {
    expect(abortReason("operator")).toBe("it was asked to abort");
    expect(abortReason("brand_new")).toBe("brand_new");
  });

  it("snapshots: the operator's name once however many disks, and a ZFS name by hand as it is (D10)", () => {
    const own = [snap(S1, "before-update")] as never;
    const zfs = [`tank/skep/vms/a/disk0@skep-${S1}`, `tank/skep/vms/a/disk1@skep-${S1}`, "tank/skep/vms/a/disk0@byhand"];
    expect(lostSnapshots(own, zfs).map((s) => s.label)).toEqual(["before-update", "tank/skep/vms/a/disk0@byhand"]);
    expect(lostSnapshots([], [`tank/a@skep-${S2}`]).map((s) => s.label)).toEqual([`tank/a@skep-${S2}`]);
  });
});

describe("the Move card", () => {
  it("no setting: set up replication first, and nothing else", async () => {
    fakeApi(replies({ [`GET ${JP}/replication`]: ok(replicationView()) }));
    renderApp(`/containers/${J.id}`);
    const c = await card();
    expect((await c.findByTestId("move-needs-replication")).textContent).toBe("Set up replication to the node you want to move it to first.");
    expect(c.queryByTestId("move-actions")).toBeNull();
    expect(c.queryByTestId("last-move")).toBeNull();
  });

  it("ready, and not ready: the button stays enabled", async () => {
    fakeApi(replies({ [`GET ${JP}/replication`]: ok(replicated({ replica_ready: { ready: false, missing_bridges: [] } as never })) }));
    renderApp(`/containers/${J.id}`);
    const c = await card();
    expect(await c.findByRole("button", { name: "Move to star" })).toBeEnabled();
    expect(c.getByTestId("move-replica").textContent).toMatch(/^no ready replica yet/);
    expect(c.queryByText("ready")).toBeNull();
  });

  it.each([...Object.keys(ABORT_TEXT), "brand_new"])("an aborted move says why: %s", async (detail) => {
    fakeApi(replies({ [`GET ${JP}`]: ok(J), [`GET ${JP}/move`]: ok(view({ last_move: last("aborted", detail) })) }));
    renderApp(`/containers/${J.id}`);
    const t = await (await card()).findByTestId("last-move");
    expect(t.textContent).toBe(`aborted (from smith to star): ${ABORT_TEXT[detail] ?? detail}. The guest is not running now.`);
  });

  it("start_failed is a warning to start it", async () => {
    fakeApi(replies({ [`GET ${JP}`]: ok(J), [`GET ${JP}/move`]: ok(view({ last_move: last("completed", "start_failed"), start_failed: true })) }));
    renderApp(`/containers/${J.id}`);
    expect((await (await card()).findByTestId("last-move")).textContent).toContain("It moved, but did not start on star: start it");
  });

  it("an unreadable answer of the move is said, and the card stays", async () => {
    fakeApi(replies({ [`GET ${JP}/move`]: { status: 503, body: { error: { code: "no_quorum", message: "x", details: { outcome: "not_written" } } } } }));
    renderApp(`/containers/${J.id}`);
    const c = await card();
    expect(await c.findByTestId("last-move-unreadable")).toBeInTheDocument();
    expect(c.getByRole("button", { name: "Move to star" })).toBeEnabled();
  });

  it("below feature level 2 it says what the other cards say", async () => {
    fakeApi(replies({ "GET /api/v1/cluster": ok(cluster({ feature_level: 1, max_feature_level: 2 })) }));
    renderApp(`/containers/${J.id}`);
    const c = await card();
    expect(await c.findByTestId("level-note")).toBeInTheDocument();
    expect(c.queryByRole("button", { name: /Move to/ })).toBeNull();
  });

  it.each([
    ["viewer", VIEWER],
    ["operator", OPERATOR],
  ])("a %s sees the card and the notice without buttons (D19)", async (_r, permissions) => {
    fakeApi(replies({ [`GET ${JP}`]: ok(LEAVING), [`GET ${JP}/move`]: ok(movingAt("copying")) }), { permissions });
    renderApp(`/containers/${J.id}`);
    expect(await screen.findByTestId("move-progress")).toBeInTheDocument();
    expect(await (await card()).findByTestId("move-target")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Move to/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /Abort/ })).toBeNull();
  });
});

describe("the dialog", () => {
  const start = (extra: Record<string, Replier> = {}) =>
    replies({
      [`POST ${JP}/move`]: {
        status: 202,
        body: { move_id: M1, guest_id: J.id, from: SELF, to: STAR, was_running: true, media_dropped: [], snapshots_discarded: [] },
      },
      ...extra,
    });

  it("no snapshot: one button, and discard_snapshots is false", async () => {
    const calls = fakeApi(start());
    renderApp(`/containers/${J.id}`);
    await user().click(await (await card()).findByRole("button", { name: "Move to star" }));
    const d = within(await screen.findByRole("dialog"));
    expect(d.getByTestId("move-facts").textContent).toContain("A move needs both nodes up; it is not high availability.");
    expect(d.getByTestId("move-facts").textContent).toContain("Its backup files stay on smith");
    const b = await d.findByRole("button", { name: "Move w4-j1" });
    await waitFor(() => expect(b).toBeEnabled());
    expect(d.queryByTestId("typed-name")).toBeNull();
    expect(sent(calls, "POST", `${JP}/move`)).toHaveLength(0);
    await user().click(b);
    await waitFor(() => expect(sent(calls, "POST", `${JP}/move`)).toHaveLength(1));
    expect(JSON.stringify(sent(calls, "POST", `${JP}/move`)[0]?.body)).toBe(`{"to":"${STAR}","discard_snapshots":false}`);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("with snapshots: their names, the exact name typed, and only then discard_snapshots true (V5)", async () => {
    const calls = fakeApi(start({ [`GET ${JP}/snapshots`]: ok({ items: [snap(S1, "before-update")] }) }));
    renderApp(`/containers/${J.id}`);
    const u = user();
    await u.click(await (await card()).findByRole("button", { name: "Move to star" }));
    const d = within(await screen.findByRole("dialog"));
    expect((await d.findByTestId("move-snapshots")).textContent).toContain("before-update");
    const b = d.getByRole("button", { name: /Destroy the snapshots and move/ });
    const field = d.getByTestId("typed-name");
    for (const wrong of ["w4-j", "W4-J1", "w4-j1 "]) {
      await u.clear(field);
      await u.type(field, wrong + "{Enter}");
      expect(b, wrong).toBeDisabled();
    }
    expect(sent(calls, "POST", `${JP}/move`)).toHaveLength(0);
    await u.clear(field);
    await u.type(field, "w4-j1");
    await u.click(b);
    await waitFor(() => expect(sent(calls, "POST", `${JP}/move`)).toHaveLength(1));
    expect(JSON.stringify(sent(calls, "POST", `${JP}/move`)[0]?.body)).toBe(`{"to":"${STAR}","discard_snapshots":true}`);
  });

  it("snapshots that cannot be read keep the button off until a reload succeeds", async () => {
    let fail = true;
    fakeApi(start({ [`GET ${JP}/snapshots`]: () => (fail ? { status: 500, body: { error: { code: "internal", message: "x" } } } : ok({ items: [] })) }));
    renderApp(`/containers/${J.id}`);
    const u = user();
    await u.click(await (await card()).findByRole("button", { name: "Move to star" }));
    const d = within(await screen.findByRole("dialog"));
    expect(await d.findByTestId("move-snapshots-unreadable")).toBeInTheDocument();
    expect(d.getByRole("button", { name: "Move w4-j1" })).toBeDisabled();
    fail = false;
    await u.click(d.getByRole("button", { name: "Read them again" }));
    await waitFor(() => expect(d.getByRole("button", { name: "Move w4-j1" })).toBeEnabled());
  });

  it("a has_snapshots refusal lists them by the operator's names, a VM of two disks and one by hand (D10)", async () => {
    let made = false;
    const calls = fakeApi(
      replies({
        [`GET ${VP}/snapshots`]: () => ok({ items: made ? [snap(S1, "nightly")] : [] }),
        [`POST ${VP}/move`]: (c) => {
          made = true;
          if ((c.body as { discard_snapshots: boolean }).discard_snapshots) {
            return { status: 202, body: { move_id: M1, guest_id: VM_ID, from: SELF, to: STAR, was_running: false, media_dropped: [], snapshots_discarded: [] } };
          }
          return refusal("move_refused", "has_snapshots", "the guest has snapshots of its own", {
            snapshots: [`tank/v/disk0@skep-${S1}`, `tank/v/disk1@skep-${S1}`, "tank/v/disk0@byhand"],
          });
        },
      }),
    );
    renderApp(`/vms/${VM_ID}`);
    const u = user();
    await u.click(await (await card()).findByRole("button", { name: "Move to star" }));
    const d = within(await screen.findByRole("dialog"));
    expect(d.getByTestId("move-facts").textContent).toContain("stays stopped");
    await waitFor(() => expect(d.getByRole("button", { name: "Move mb-v1" })).toBeEnabled());
    await u.click(d.getByRole("button", { name: "Move mb-v1" }));
    const list = await d.findByTestId("move-snapshots");
    await waitFor(() => expect(within(list).getAllByRole("listitem").map((x) => x.textContent)).toEqual(["nightly", "tank/v/disk0@byhand"]));
    expect(sent(calls, "POST", `${VP}/move`)).toHaveLength(1);
    await u.type(d.getByTestId("typed-name"), "mb-v1");
    await u.click(d.getByRole("button", { name: /Destroy the snapshots/ }));
    await waitFor(() => expect(sent(calls, "POST", `${VP}/move`)).toHaveLength(2));
    expect(sent(calls, "POST", `${VP}/move`)[1]?.body).toEqual({ to: STAR, discard_snapshots: true });
  });

  it("any other refusal closes the dialog and is said on the card; a lost answer is not repeated (V4)", async () => {
    let n = 0;
    const calls = fakeApi(
      replies({
        [`POST ${JP}/move`]: () => {
          n++;
          if (n > 1) throw new TypeError("network");
          return refusal("move_refused", "not_ready", "star has not said its replica is ready");
        },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const u = user();
    const c = await card();
    for (const words of ["The target has not said yet that its replica is ready", "The outcome is unknown"]) {
      await u.click(await c.findByRole("button", { name: "Move to star" }));
      const b = within(await screen.findByRole("dialog")).getByRole("button", { name: "Move w4-j1" });
      await waitFor(() => expect(b).toBeEnabled());
      await u.click(b);
      await waitFor(() => expect(c.getByTestId("move-error").textContent).toContain(words));
      expect(screen.queryByRole("dialog")).toBeNull();
    }
    await pass(15_000);
    expect(sent(calls, "POST", `${JP}/move`)).toHaveLength(2);
  });

  it("a stopping VM, and attached media, are said", async () => {
    fakeApi(
      replies({
        [`GET ${VP}`]: ok(vmDoc({ observed: { state: "stopping" }, disks: [{ id: "d", bus: "ahci-cd", media: "fbsd.iso", slot: 1 }] })),
      }),
    );
    renderApp(`/vms/${VM_ID}`);
    await user().click(await (await card()).findByRole("button", { name: "Move to star" }));
    expect((await screen.findByTestId("move-stopping")).textContent).toContain("although it was asked to stop");
    expect(screen.getByTestId("move-media").textContent).toContain("fbsd.iso");
  });
});

describe("the notice", () => {
  it("a guest that ran: every step, the present one marked with its message and time; what is refused is off, Stop stays (D14)", async () => {
    fakeApi(replies({ [`GET ${JP}`]: ok(LEAVING), [`GET ${JP}/move`]: () => ok(movingAt("copying")) }));
    renderApp(`/containers/${J.id}`);
    const n = within(await screen.findByTestId("move-progress"));
    await waitFor(() => expect(n.getAllByRole("listitem")).toHaveLength(8));
    expect(n.getByText(STEP_TEXT.copying)).toHaveAttribute("aria-current", "step");
    expect(n.getByTestId("move-step-now").textContent).toMatch(/^Now: message of copying \(for \d+s\)$/);
    for (const name of ["Edit", "Delete", "Restart", "Replicate now", "Back up now", "Turn off", "Move to star"]) {
      for (const b of screen.getAllByRole("button", { name: new RegExp(`^${name}`) })) expect(b, name).toBeDisabled();
    }
    expect(screen.getByRole("button", { name: "Stop" })).toBeEnabled();
    expect(screen.getByTestId("stop-while-moving")).toBeInTheDocument();
    expect(screen.getAllByTestId("moving-reason").length).toBeGreaterThan(2);
  });

  it("a running VM: Stop and Force stop stay, Clone, Restart and snapshots are off (D14)", async () => {
    fakeApi(
      replies({
        [`GET ${VP}`]: ok(vmDoc({ observed: { state: "running" }, moving: { state: "leaving", move_id: M1 } })),
        [`GET ${VP}/move`]: () => ok(movingAt("stopping", { guest_id: VM_ID })),
      }),
    );
    renderApp(`/vms/${VM_ID}`);
    await screen.findByTestId("move-progress");
    for (const name of ["Stop", "Force stop"]) expect(screen.getByRole("button", { name })).toBeEnabled();
    for (const name of [/^Restart/, /^Clone/, /^Take snapshot|^Snapshot|^New snapshot|^Create snapshot/]) {
      for (const b of screen.getAllByRole("button", { name })) expect(b, String(name)).toBeDisabled();
    }
  });

  it("a guest that did not run: no stopping, even while the step says so; an empty step is no error; steps out of order are fine", async () => {
    let step: string | undefined = "stopping";
    fakeApi(
      replies({
        [`GET ${VP}`]: ok(vmDoc({ moving: { state: "leaving", move_id: M1 } })),
        [`GET ${VP}/move`]: () => ok(movingAt(step, { guest_id: VM_ID })),
      }),
    );
    renderApp(`/vms/${VM_ID}`);
    const n = within(await screen.findByTestId("move-progress"));
    expect(n.getAllByRole("listitem")).toHaveLength(5);
    expect(n.queryByText(/message of stopping/)).toBeNull();
    step = undefined;
    await waitFor(() => expect(n.getByTestId("move-step-now").textContent).toBe(STEP_UNKNOWN), { timeout: 4000 });
    for (const s of ["confirming", "last_copy", "activating"]) {
      step = s;
      await waitFor(() => expect(n.getByTestId("move-step-now").textContent).toContain(`message of ${s}`), { timeout: 4000 });
    }
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("abort: confirmed once, sent with the move's ID, then aborting until the state says it ended", async () => {
    let v = movingAt("stopping");
    let doc: Container = LEAVING;
    const calls = fakeApi(
      replies({
        [`GET ${JP}`]: () => ok(doc),
        [`GET ${JP}/move`]: () => ok(v),
        [`POST ${JP}/move/abort`]: { status: 202, body: { move_id: M1, guest_id: J.id } },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const u = user();
    await u.click(await screen.findByRole("button", { name: "Abort the move" }));
    const d = within(await screen.findByRole("dialog"));
    expect(sent(calls, "POST", `${JP}/move/abort`)).toHaveLength(0);
    await u.click(d.getByRole("button", { name: "Abort the move" }));
    expect(await screen.findByTestId("move-aborting")).toBeInTheDocument();
    expect(sent(calls, "POST", `${JP}/move/abort`).map((c) => c.body)).toEqual([{ move_id: M1 }]);
    expect(screen.queryByRole("button", { name: "Abort the move" })).toBeNull();
    v = view({ last_move: last("aborted", "operator") });
    doc = RUNNING;
    await waitFor(() => expect(screen.queryByTestId("move-progress")).toBeNull(), { timeout: 4000 });
    expect(screen.getByTestId("last-move").textContent).toBe("aborted (from smith to star): it was asked to abort.");
    await waitFor(() => expect(screen.getByRole("button", { name: "Edit" })).toBeInTheDocument());
    await waitFor(() => expect(screen.getByRole("button", { name: "Restart" })).toBeEnabled(), { timeout: 4000 });
    expect(screen.queryByTestId("arrived-notice")).toBeNull();
  });

  it.each([
    ["too_late", "It is too late to abort"],
    ["no_move", "There is no such move to abort"],
  ])("abort refused %s is said in words, and the state is read again", async (reason, words) => {
    const calls = fakeApi(
      replies({
        [`GET ${JP}`]: ok(LEAVING),
        [`GET ${JP}/move`]: () => ok(movingAt("confirming")),
        [`POST ${JP}/move/abort`]: refusal("move_refused", reason, "x"),
      }),
    );
    renderApp(`/containers/${J.id}`);
    const u = user();
    await u.click(await screen.findByRole("button", { name: "Abort the move" }));
    const before = sent(calls, "GET", `${JP}/move`).length;
    await u.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Abort the move" }));
    expect((await screen.findByTestId("abort-error")).textContent).toContain(words);
    await waitFor(() => expect(sent(calls, "GET", `${JP}/move`).length).toBeGreaterThan(before));
    expect(sent(calls, "POST", `${JP}/move/abort`)).toHaveLength(1);
  });
});

describe("the page follows the guest (D13, D15, D16)", () => {
  it("through a whole move: smith, moving, refusals, star, not ready, ready", async () => {
    let doc: Reply = ok(RUNNING);
    let v = view();
    let repl = replicated();
    const calls = fakeApi(
      replies({
        [`GET ${JP}`]: () => doc,
        [`GET ${JP}/move`]: () => ok(v),
        [`GET ${JP}/replication`]: () => ok(repl),
        [`POST ${JP}/move`]: () => {
          v = movingAt("marking");
          doc = ok(LEAVING);
          return { status: 202, body: { move_id: M1, guest_id: J.id, from: SELF, to: STAR, was_running: true, media_dropped: [], snapshots_discarded: [] } };
        },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const u = user();
    await u.click(await (await card()).findByRole("button", { name: "Move to star" }));
    const b = within(await screen.findByRole("dialog")).getByRole("button", { name: "Move w4-j1" });
    await waitFor(() => expect(b).toBeEnabled());
    await u.click(b);
    expect((await screen.findByTestId("move-progress")).textContent).toContain("Moving to star");

    // The owner changed: star activates the guest and refuses to read it.
    doc = refusal("resource_busy", "activating", "the guest is being activated on this node after a move; try again shortly", { guest_id: J.id });
    v = movingAt("activating", { activation_pending: true });
    expect((await screen.findByTestId("activating-notice", {}, { timeout: 5000 })).textContent).toContain("It is being activated on star");
    expect(screen.queryByText("resource_busy")).toBeNull();
    expect(screen.getByRole("heading", { name: "w4-j1" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Abort the move" })).toBeNull();
    const mark = calls.length;

    // It arrived; smith has not reported its replica.
    doc = ok({ ...RUNNING, node_id: STAR }, STAR);
    v = view({ last_move: last("completed") });
    repl = replicated({ setting: { target: SELF, target_name: "smith", interval_s: 900 }, replica_ready: null, replica: null } as never);
    expect((await screen.findByTestId("arrived-notice", {}, { timeout: 5000 })).textContent).toContain("w4-j1 is on star now");
    await waitFor(() => expect(screen.queryByTestId("move-progress")).toBeNull(), { timeout: 4000 });
    const c = await card();
    await waitFor(() => expect(c.getByTestId("move-target").textContent).toBe("smith"), { timeout: 4000 });
    expect(c.getByTestId("move-replica").textContent).toBe("no ready replica yet: smith is turning its copy into the replica (about half a minute)");
    expect(c.getByTestId("last-move").textContent).toBe("completed, from smith to star");
    expect(screen.getByTestId("address").textContent).toBe(`/containers/${J.id}`);

    repl = replicated({ setting: { target: SELF, target_name: "smith", interval_s: 900 } } as never);
    await pass(11_000);
    await waitFor(() => expect(c.getByTestId("move-replica").textContent).toBe("ready"));
    // Nothing for the old node after the owner changed, and no node on a guest route.
    expect(calls.slice(mark).filter((x) => x.key.includes("node=smith") || x.key.includes(`node=${SELF}`))).toEqual([]);
    expect(guestCallsWithNode(calls)).toEqual([]);
    expect(sent(calls, "POST", `${JP}/move`)).toHaveLength(1);
    await u.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByTestId("arrived-notice")).toBeNull();
  });

  it("not ready after three minutes: look at that node's health, with its dashboard", async () => {
    fakeApi(
      replies({
        [`GET ${JP}`]: ok(RUNNING, STAR),
        [`GET ${JP}/move`]: ok(view({ last_move: last("completed", "", { from: LANGRISHE }) })),
        [`GET ${JP}/replication`]: ok(
          replicated({ setting: { target: LANGRISHE, target_name: "langrishe", interval_s: 900 }, replica_ready: null, replica: null } as never),
        ),
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card();
    expect((await c.findByTestId("move-replica")).textContent).toContain("about half a minute");
    await pass(181_000);
    expect(c.getByTestId("move-replica").textContent).toContain("langrishe has not reported its replica ready");
    expect(c.getByTestId("target-dashboard")).toHaveAttribute("href", "/?node=langrishe");
  });

  it("opened during the activation: the ordinary notice, it goes on reading, and after 60 s the error", async () => {
    const activating = refusal("resource_busy", "activating", "the guest is being activated on this node after a move; try again shortly", { guest_id: J.id });
    let doc: Reply = activating;
    fakeApi(replies({ [`GET ${JP}`]: () => doc, [`GET ${JP}/move`]: () => ok(movingAt("activating", { activation_pending: true })) }));
    renderApp(`/containers/${J.id}`);
    expect((await screen.findByTestId("activating-notice")).textContent).toContain("star");
    expect(screen.queryByText("resource_busy")).toBeNull();
    await pass(75_000);
    await waitFor(() => expect(screen.getByText("resource_busy")).toBeInTheDocument(), { timeout: 4000 });
    doc = ok(RUNNING, STAR);
    await pass(120_000);
    expect(await screen.findByRole("heading", { name: "w4-j1" })).toBeInTheDocument();
  });

  it("an open dialog stays while the guest moves; its button is off, and on again after", async () => {
    let doc: Container = RUNNING;
    let v = view();
    fakeApi(replies({ [`GET ${JP}`]: () => ok(doc), [`GET ${JP}/move`]: () => ok(v) }));
    renderApp(`/containers/${J.id}`);
    const u = user();
    await u.click(await screen.findByRole("button", { name: /^(Take|Create|New) ?.*snapshot/i }));
    const d = within(await screen.findByRole("dialog"));
    await u.type(d.getAllByRole("textbox")[0]!, "s1");
    const submit = d.getAllByRole("button").at(-1)!;
    expect(submit).toBeEnabled();
    doc = LEAVING;
    v = movingAt("copying");
    await waitFor(() => expect(submit).toBeDisabled(), { timeout: 5000 });
    expect(d.getByTestId("moving-reason").textContent).toBe("The guest is moving.");
    doc = RUNNING;
    v = view({ last_move: last("aborted", "operator") });
    await waitFor(() => expect(submit).toBeEnabled(), { timeout: 5000 });
  });
});

describe("requests and lists", () => {
  it("GET …/move every 10 s in the background, every second while it moves, once for the card and the notice (D6, V3)", async () => {
    let v = view();
    const calls = fakeApi(replies({ [`GET ${JP}/move`]: () => ok(v) }));
    renderApp(`/containers/${J.id}`);
    await card();
    await waitFor(() => expect(sent(calls, "GET", `${JP}/move`)).toHaveLength(1));
    await pass(8_000);
    expect(sent(calls, "GET", `${JP}/move`)).toHaveLength(1);
    v = movingAt("copying");
    for (let i = 0; i < 12; i++) await pass(250);
    const n = sent(calls, "GET", `${JP}/move`).length;
    for (let i = 0; i < 20; i++) await pass(250);
    const more = sent(calls, "GET", `${JP}/move`).length - n;
    expect(more).toBeGreaterThanOrEqual(4);
    expect(more).toBeLessThanOrEqual(6);
    for (const c of sent(calls, "GET", `${JP}/move`).slice(1)) expect(c.headers[BACKGROUND_HEADER]).toBeTruthy();
  });

  it("the lists show a moving badge, and read no move (D17, V3)", async () => {
    const calls = fakeApi(replies({ "GET /api/v1/containers?limit=200": ok({ items: [LEAVING, { ...RUNNING, id: "x", name: "other" }] }) }));
    renderApp("/containers");
    expect(await screen.findByText("moving")).toBeInTheDocument();
    expect(screen.getAllByText("moving")).toHaveLength(1);
    await pass(12_000);
    expect(calls.filter((c) => c.key.endsWith("/move"))).toEqual([]);
  });

  it("restore over a guest that moved away: who owns it, and every list is read again (D15)", async () => {
    const calls = fakeApi(
      replies({
        "GET /api/v1/backups": ok(backupList([backupFile()])),
        "GET /api/v1/ha/set-aside": ok(setAsideList()),
        "GET /api/v1/replicas": ok(replicaList()),
        "GET /api/v1/cluster/guests": ok({
          items: [{ id: J.id, name: "w4-j1", kind: "container", owner: { node_id: SELF, node_name: "smith" }, state: "present", flagged: false, time: "" }],
        }),
        "POST /api/v1/backups/restore": refusal("restore_refused", "not_owner", "restore over the original runs on the node that owns the guest; ask with --node star", {
          owner: STAR,
          owner_name: "star",
        }),
      }),
      { permissions: ADMIN },
    );
    renderApp("/backups");
    const u = user();
    await u.click(await screen.findByRole("button", { name: /Restore over/ }));
    const d = within(await screen.findByRole("dialog"));
    await u.type(d.getByTestId("typed-name"), "w4-j1");
    const before = calls.filter((c) => c.key === "GET /api/v1/cluster/guests").length;
    await u.click(d.getAllByRole("button").at(-1)!);
    expect(await screen.findByText(/The guest is on star now/)).toBeInTheDocument();
    await waitFor(() => expect(calls.filter((c) => c.key === "GET /api/v1/cluster/guests").length).toBeGreaterThan(before));
  });
});

// The faults the second reader of this step found.
describe("what outlives a move", () => {
  const activating = refusal("resource_busy", "activating", "the guest is being activated on this node after a move; try again shortly", { guest_id: J.id });
  const to = (id: string, name: string) => replicated({ setting: { target: id, target_name: name, interval_s: 900 } } as never);

  it("an abort's confirmation belongs to its move: it does not open by itself on the next one", async () => {
    let v = movingAt("copying");
    fakeApi(replies({ [`GET ${JP}`]: ok(LEAVING), [`GET ${JP}/move`]: () => ok(v) }));
    renderApp(`/containers/${J.id}`);
    await user().click(await screen.findByRole("button", { name: "Abort the move" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    v = view({ last_move: last("aborted", "operator") });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull(), { timeout: 4000 });
    v = movingAt("copying", { move_id: S2 });
    await pass(11_000);
    expect(await screen.findByTestId("move-progress")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("a refused abort is not shown beside a later move", async () => {
    let v = movingAt("copying");
    fakeApi(replies({ [`GET ${JP}`]: ok(LEAVING), [`GET ${JP}/move`]: () => ok(v), [`POST ${JP}/move/abort`]: refusal("move_refused", "too_late", "x") }));
    renderApp(`/containers/${J.id}`);
    const u = user();
    await u.click(await screen.findByRole("button", { name: "Abort the move" }));
    await u.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Abort the move" }));
    expect(await screen.findByTestId("abort-error")).toBeInTheDocument();
    v = movingAt("copying", { move_id: S2 });
    await waitFor(() => expect(screen.queryByTestId("abort-error")).toBeNull(), { timeout: 4000 });
  });

  it.each([
    ["Move", "move-card", "Move to star", "Move w4-j1"],
    ["Replication", "replication-card", "Change", "Save"],
  ])("the open %s dialog stays as it was when someone else moves the guest; its button stays off", async (_, where, opens, submits) => {
    let doc: Reply = ok(RUNNING);
    let v = view();
    let repl = to(STAR, "star");
    const calls = fakeApi(replies({ [`GET ${JP}`]: () => doc, [`GET ${JP}/move`]: () => ok(v), [`GET ${JP}/replication`]: () => ok(repl) }));
    renderApp(`/containers/${J.id}`);
    const u = user();
    await u.click(await within(await screen.findByTestId(where)).findByRole("button", { name: opens }));
    const dialog = await screen.findByRole("dialog");
    const title = within(dialog).getByRole("heading").textContent;
    if (submits === "Save") {
      await u.clear(within(dialog).getByRole("textbox"));
      await u.type(within(dialog).getByRole("textbox"), "42");
    }
    await waitFor(() => expect(within(dialog).getByRole("button", { name: submits })).toBeEnabled());
    doc = activating;
    v = movingAt("activating", { activation_pending: true });
    await screen.findByTestId("activating-notice", {}, { timeout: 4000 });
    doc = ok({ ...RUNNING, node_id: STAR }, STAR);
    v = view({ last_move: last("completed") });
    repl = to(SELF, "smith");
    await waitFor(() => expect(screen.getByTestId("move-target").textContent).toBe("smith"), { timeout: 5000 });
    await waitFor(() => expect(within(dialog).getByTestId("left-reason")).toBeInTheDocument(), { timeout: 5000 });
    expect(screen.getByRole("dialog")).toBe(dialog);
    expect(within(dialog).getByRole("heading").textContent).toBe(title);
    expect(within(dialog).getByRole("button", { name: submits })).toBeDisabled();
    if (submits === "Save") expect(within(dialog).getByRole("textbox")).toHaveValue("42");
    expect(calls.filter((c) => !c.key.startsWith("GET"))).toEqual([]);
  });

  it("Escape during the request does not lose a has_snapshots refusal", async () => {
    let answer: ((r: Reply) => void) | undefined;
    fakeApi(
      replies({
        [`POST ${JP}/move`]: () => new Promise<Reply>((r) => (answer = r)) as never,
      }),
    );
    renderApp(`/containers/${J.id}`);
    const u = user();
    await u.click(await (await card()).findByRole("button", { name: "Move to star" }));
    const dialog = await screen.findByRole("dialog");
    const b = within(dialog).getByRole("button", { name: "Move w4-j1" });
    await waitFor(() => expect(b).toBeEnabled());
    await u.click(b);
    await waitFor(() => expect(answer).toBeDefined());
    act(() => void dialog.dispatchEvent(new Event("cancel", { cancelable: true })));
    expect(screen.getByRole("dialog")).toBe(dialog);
    answer!(refusal("move_refused", "has_snapshots", "x", { snapshots: [`zroot/j@skep-${S1}`] }));
    expect(await within(dialog).findByTestId("move-snapshots")).toBeInTheDocument();
  });

  it("while the new node refuses every read, the cards keep what they showed; the console log is read again once it serves", async () => {
    let refuses = false;
    let owner = SELF;
    let v = view();
    const log = { text: "old boot", truncated: false };
    const guarded = (f: () => Reply) => () => (refuses ? activating : f());
    fakeApi(
      replies({
        [`GET ${JP}`]: guarded(() => ok(RUNNING, owner)),
        [`GET ${JP}/move`]: () => ok(v),
        [`GET ${JP}/console-log`]: guarded(() => ok(log)),
        [`GET ${JP}/snapshots`]: guarded(() => ok({ items: [snap(S1, "nightly")] })),
        [`GET ${JP}/replication`]: guarded(() => ok(owner === STAR ? to(SELF, "smith") : to(STAR, "star"))),
      }),
    );
    renderApp(`/containers/${J.id}`);
    await waitFor(() => expect(screen.getByTestId("console-log").textContent).toBe("old boot"));
    await screen.findByText("nightly");
    v = movingAt("changing_owner");
    await pass(10_500);
    await screen.findByTestId("move-progress");
    refuses = true;
    v = movingAt("activating", { activation_pending: true });
    await screen.findByTestId("activating-notice", {}, { timeout: 4000 });
    await pass(3_000);
    expect(screen.getByTestId("console-log").textContent).toBe("old boot");
    expect(screen.getByText("nightly")).toBeInTheDocument();
    expect(screen.getByTestId("move-target").textContent).toBe("star");
    refuses = false;
    log.text = "new boot";
    owner = STAR;
    v = view({ last_move: last("completed") });
    await screen.findByTestId("arrived-notice", {}, { timeout: 4000 });
    await waitFor(() => expect(screen.getByTestId("console-log").textContent).toBe("new boot"));
    await waitFor(() => expect(screen.getByTestId("move-target").textContent).toBe("smith"));
  });

  it("from star to langrishe, logged in to smith: nothing is asked of star after the owner changed (D15)", async () => {
    let doc: Reply = ok({ ...RUNNING, node_id: STAR }, STAR);
    let v = view();
    const legs = { from: STAR, to: LANGRISHE };
    const calls = fakeApi(
      replies({
        [`GET ${JP}`]: () => doc,
        [`GET ${JP}/move`]: () => ok(v),
        [`GET ${JP}/replication`]: ok(to(LANGRISHE, "langrishe")),
        "GET /api/v1/backups?node=star": ok(backupList([])),
        [`GET /api/v1/backups?node=${STAR}`]: ok(backupList([])),
      }),
    );
    renderApp(`/containers/${J.id}`);
    await waitFor(() => expect(screen.getByTestId("guest-node").textContent).toContain("star"));
    await waitFor(() => expect(calls.some((c) => c.key.includes(`node=${STAR}`) || c.key.includes("node=star"))).toBe(true));
    v = movingAt("activating", { ...legs, activation_pending: true });
    doc = activating;
    await screen.findByTestId("activating-notice", {}, { timeout: 4000 });
    const mark = calls.length;
    doc = ok({ ...RUNNING, node_id: LANGRISHE }, LANGRISHE);
    v = view({ last_move: last("completed", "", legs) });
    await screen.findByTestId("arrived-notice", {}, { timeout: 4000 });
    await pass(12_000);
    expect(screen.getByTestId("guest-node").textContent).toContain("langrishe");
    const later = calls.slice(mark).map((c) => c.key);
    expect(later.length).toBeGreaterThan(5);
    expect(later.filter((k) => k.includes("node=star") || k.includes(`node=${STAR}`))).toEqual([]);
  });

  it("a started move that is never seen does not keep the page asking every second", async () => {
    const calls = fakeApi(
      replies({
        // Another move has ended since: this one's ID is not seen again.
        [`GET ${JP}/move`]: ok(view({ last_move: last("completed", "", { move_id: S2 }) })),
        [`POST ${JP}/move`]: { status: 202, body: { move_id: M1, guest_id: J.id, from: SELF, to: STAR, was_running: true, media_dropped: [], snapshots_discarded: [] } },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const u = user();
    await u.click(await (await card()).findByRole("button", { name: "Move to star" }));
    const b = within(await screen.findByRole("dialog")).getByRole("button", { name: "Move w4-j1" });
    await waitFor(() => expect(b).toBeEnabled());
    await u.click(b);
    for (let i = 0; i < 40; i++) await pass(1_000);
    const before = sent(calls, "GET", `${JP}/move`).length;
    expect(before).toBeGreaterThan(20);
    for (let i = 0; i < 20; i++) await pass(1_000);
    expect(sent(calls, "GET", `${JP}/move`).length - before).toBeLessThanOrEqual(3);
  });

  it("a Skep snapshot the guest's list lacks is listed once however many disks it covers (D10)", () => {
    expect(lostSnapshots([], [`tank/v/disk0@skep-${S2}`, `tank/v/disk1@skep-${S2}`]).map((s) => s.label)).toEqual([`tank/v/disk0@skep-${S2}`]);
  });
});
