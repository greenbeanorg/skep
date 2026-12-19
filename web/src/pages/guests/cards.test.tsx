// The Replication and Backups cards of a guest's page (ADR 0014, step
// 9a-4, D6 to D12, D21, D22). The fake answers as the API does; refusals
// are copied from the Go code (facts R7).

import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { BACKGROUND_HEADER } from "@/api/client";
import { resetQuorum } from "@/app/quorum";
import { cluster, fakeApi, type Call, type Replier } from "@/pages/cluster/testing";
import {
  ADMIN,
  CLUSTER2,
  J,
  JP,
  OPERATOR,
  VIEWER,
  backupFile,
  backupList,
  jobView,
  refusal,
  renderApp,
  replicated,
  replicationView,
  task,
} from "@/pages/backups/testing";

import { dailyHourText, nameMatches } from "./common";
import { intervalText, parseMinutes } from "./ReplicationCard";
import { parseKeep } from "./BackupsCard";

afterEach(() => {
  resetQuorum();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function replies(extra: Record<string, Replier> = {}): Record<string, Replier> {
  return {
    "GET /api/v1/cluster": { status: 200, body: CLUSTER2 },
    [`GET ${JP}`]: { status: 200, body: J },
    [`GET ${JP}/snapshots`]: { status: 200, body: { items: [] } },
    [`GET ${JP}/console-log`]: { status: 200, body: { text: "", truncated: false } },
    [`GET ${JP}/replication`]: { status: 200, body: replicationView() },
    [`GET ${JP}/backup-job`]: { status: 200, body: jobView() },
    ...extra,
  };
}

const card = async (id: "replication-card" | "backups-card") => within(await screen.findByTestId(id));
const keys = (calls: Call[], method: string, path: string) => calls.filter((c) => c.key === `${method} ${path}`);

describe("the cards' small rules", () => {
  it("the typed name matches exactly: no trimming, no case folding", () => {
    expect(nameMatches("w4-j1", "w4-j1")).toBe(true);
    expect(nameMatches("w4-j1 ", "w4-j1")).toBe(false);
    expect(nameMatches("W4-J1", "w4-j1")).toBe(false);
    expect(nameMatches("w4-j", "w4-j1")).toBe(false);
    expect(nameMatches("", "")).toBe(false);
  });

  it("minutes from 1 to 10080, keep from 1 to 365", () => {
    expect(parseMinutes("15")).toEqual({ minutes: 15 });
    expect(parseMinutes("0").problem).toBeTruthy();
    expect(parseMinutes("10081").problem).toBeTruthy();
    expect(parseMinutes("1.5").problem).toBeTruthy();
    expect(parseMinutes("10080")).toEqual({ minutes: 10080 });
    expect(parseKeep("7")).toEqual({ keep: 7 });
    expect(parseKeep("0").problem).toBeTruthy();
    expect(parseKeep("366").problem).toBeTruthy();
    expect(intervalText(900)).toBe("15 minutes");
    expect(intervalText(3600)).toBe("1 hour");
    expect(intervalText(604800)).toBe("7 days");
  });

  it("the daily hour is said in UTC with the local time beside it", () => {
    expect(dailyHourText(2, new Date("2026-12-15T12:00:00Z"))).toMatch(/^02:00 UTC \(.+ your time\)$/);
  });
});

describe("a guest with no setting and no job", () => {
  it("reads only its two documents more than before, and says not replicated, no daily backup (V3)", async () => {
    const calls = fakeApi(replies());
    renderApp(`/containers/${J.id}`);
    expect(await (await card("replication-card")).findByTestId("not-replicated")).toBeInTheDocument();
    const b = await card("backups-card");
    expect(await b.findByText("No daily backup")).toBeInTheDocument();
    expect(b.getByTestId("daily-hour").textContent).toMatch(/^02:00 UTC/);
    await waitFor(() => expect(keys(calls, "GET", `${JP}/backup-job`).length).toBeGreaterThan(0));
    const added = calls.filter((c) => /replication|backup|replicas|set-aside/.test(c.key)).map((c) => c.key);
    expect(new Set(added)).toEqual(new Set([`GET ${JP}/replication`, `GET ${JP}/backup-job`]));
  });

  it("a VM's page has the same two cards on the VM's routes", async () => {
    const VM_ID = "0b0b6f4e-5d0c-4a52-9a43-0d2f8a1f3c11";
    const vm = {
      id: VM_ID,
      name: "w4-v1",
      engine: "bhyve",
      firmware: "uefi",
      cpu_count: 1,
      memory_bytes: 1 << 30,
      provisioned: true,
      desired_state: "stopped",
      observed: { state: "stopped" },
      node_id: "n1",
      config: {},
      disks: [],
      nics: [],
      created_at: "2026-12-15T00:00:00Z",
      updated_at: "2026-12-15T00:00:00Z",
    };
    const calls = fakeApi({
      ...replies(),
      [`GET /api/v1/vms/${VM_ID}`]: { status: 200, body: vm },
      [`GET /api/v1/vms/${VM_ID}/snapshots`]: { status: 200, body: { items: [] } },
      [`GET /api/v1/vms/${VM_ID}/replication`]: { status: 200, body: replicationView({ guest_id: VM_ID }) },
      [`GET /api/v1/vms/${VM_ID}/backup-job`]: { status: 200, body: jobView({ guest_id: VM_ID }) },
    });
    renderApp(`/vms/${VM_ID}`);
    expect(await (await card("replication-card")).findByTestId("not-replicated")).toBeInTheDocument();
    expect(await (await card("backups-card")).findByText("No daily backup")).toBeInTheDocument();
    expect(keys(calls, "GET", `/api/v1/vms/${VM_ID}/replication`).length).toBeGreaterThan(0);
    expect(calls.some((c) => c.key.includes(`/vms/${VM_ID}/replication?node=`))).toBe(false);
  });
});

describe("the Replication card's states (D8)", () => {
  it("a setting with a ready replica, the last copy, the next one and its mode", async () => {
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: replicated() } }));
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    expect(await c.findByTestId("repl-target")).toHaveTextContent("star");
    expect(c.getByTestId("repl-interval")).toHaveTextContent("15 minutes");
    expect(c.getByTestId("repl-ready")).toHaveTextContent("replica ready");
    expect(c.getByTestId("repl-last")).toHaveTextContent("incremental copy");
    expect(c.getByTestId("repl-next")).toHaveTextContent("2026-12-15 10:15 UTC");
    expect(c.getByTestId("repl-next")).toHaveTextContent("(an incremental copy)");
    expect(c.getByTestId("repl-replica")).toHaveTextContent("ready");
  });

  it("a running copy is a link to its task; late, waiting and failures are said", async () => {
    const v = replicated({ run_task_id: "t-run" });
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: v } }));
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    expect(await c.findByTestId("repl-running")).toHaveAttribute("href", "/tasks/t-run");
    expect(c.getByTestId("repl-next")).toHaveTextContent("after the copy that runs now");
  });

  it("late, waiting with the server's words, failures in a row, the last error", async () => {
    const base = replicated();
    const v = replicated({
      schedule: {
        ...base.schedule!,
        late: true,
        waiting: "maintenance",
        waiting_message: "the guest's node or its target is in maintenance",
        failures_in_a_row: 3,
        next_run_at: null,
        next_mode: "full",
        last_run: { task_id: "t-f", status: "failed", started_at: "2026-12-15T09:00:00Z", error_code: "replication_refused", reason: "mac_in_use" },
      },
    });
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: v } }));
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    expect(await c.findByText("late")).toBeInTheDocument();
    expect(c.getByTestId("repl-next")).toHaveTextContent("waits (maintenance): the guest's node or its target is in maintenance");
    expect(c.getByTestId("repl-next")).toHaveTextContent("a full copy");
    expect(c.getByTestId("repl-failures")).toHaveTextContent("3");
    expect(c.getByTestId("repl-last")).toHaveTextContent("(replication_refused: mac_in_use)");
  });

  it("the target that could not be asked: replica_error in words", async () => {
    const v = replicated({ replica: null, replica_error: { code: "node_unreachable", message: "star cannot be reached" } });
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: v } }));
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    expect(await c.findByTestId("repl-replica")).toHaveTextContent("star could not be asked: star cannot be reached (node_unreachable)");
  });

  it("missing bridges on the target are named", async () => {
    const v = replicated({ replica_ready: { ready: false, missing_bridges: ["bridge1"] } });
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: v } }));
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    expect(await c.findByTestId("repl-ready")).toHaveTextContent("replica not ready");
    expect(c.getByTestId("repl-ready")).toHaveTextContent("It lacks the bridges bridge1.");
  });
});

describe("the Replication card's actions (D9)", () => {
  it("set: the target among the other members by name, 15 minutes, the body byte for byte, the first copy followed", async () => {
    const calls = fakeApi(
      replies({
        [`PUT ${JP}/replication`]: {
          status: 200,
          body: { guest_id: J.id, setting: { target: "s", target_name: "star", interval_s: 900 }, outcome: "applied", task_id: "t-first" },
        },
        "GET /api/v1/tasks/t-first": { status: 200, body: task("t-first", { type: "guest.replicate", status: "running" }) },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    await userEvent.click(await c.findByRole("button", { name: "Set up replication" }));
    const dialog = await screen.findByRole("dialog");
    const options = within(dialog)
      .getAllByRole("option")
      .map((o) => o.textContent);
    expect(options).toEqual(["Choose a node…", "langrishe", "star"]);
    const save = within(dialog).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    await userEvent.selectOptions(within(dialog).getByLabelText("Target"), "star");
    expect(within(dialog).getByLabelText("Interval, in minutes")).toHaveValue("15");
    await userEvent.click(save);
    await waitFor(() => expect(keys(calls, "PUT", `${JP}/replication`)).toHaveLength(1));
    expect(keys(calls, "PUT", `${JP}/replication`)[0]?.body).toEqual({ target: "star", interval_s: 900 });
    expect(JSON.stringify(keys(calls, "PUT", `${JP}/replication`)[0]?.body)).toBe('{"target":"star","interval_s":900}');
    await waitFor(() => expect(keys(calls, "GET", "/api/v1/tasks/t-first").length).toBeGreaterThan(0));
  });

  it("an interval out of bounds cannot be saved", async () => {
    fakeApi(replies());
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    await userEvent.click(await c.findByRole("button", { name: "Set up replication" }));
    const dialog = await screen.findByRole("dialog");
    await userEvent.selectOptions(within(dialog).getByLabelText("Target"), "star");
    const field = within(dialog).getByLabelText("Interval, in minutes");
    await userEvent.clear(field);
    await userEvent.type(field, "0");
    expect(within(dialog).getByRole("button", { name: "Save" })).toBeDisabled();
    await userEvent.clear(field);
    await userEvent.type(field, "10081");
    expect(within(dialog).getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("a change of target needs the tick box under the discard sentence", async () => {
    const calls = fakeApi(
      replies({
        [`GET ${JP}/replication`]: { status: 200, body: replicated() },
        [`PUT ${JP}/replication`]: {
          status: 200,
          body: { guest_id: J.id, setting: { target: "l", target_name: "langrishe", interval_s: 1800 }, outcome: "applied" },
        },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    await userEvent.click(await c.findByRole("button", { name: "Change" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).queryByTestId("discard-warning")).toBeNull();
    await userEvent.selectOptions(within(dialog).getByLabelText("Target"), "langrishe");
    expect(within(dialog).getByText("The replica on star is discarded")).toBeInTheDocument();
    const field = within(dialog).getByLabelText("Interval, in minutes");
    await userEvent.clear(field);
    await userEvent.type(field, "30");
    const save = within(dialog).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    await userEvent.click(save);
    expect(keys(calls, "PUT", `${JP}/replication`)).toHaveLength(0);
    await userEvent.click(within(dialog).getByRole("checkbox"));
    await userEvent.click(save);
    await waitFor(() => expect(keys(calls, "PUT", `${JP}/replication`)).toHaveLength(1));
    expect(JSON.stringify(keys(calls, "PUT", `${JP}/replication`)[0]?.body)).toBe('{"target":"langrishe","interval_s":1800}');
  });

  it("turn off: the tick box, the body, and the replica left on star with the link to star's page", async () => {
    const calls = fakeApi(
      replies({
        [`GET ${JP}/replication`]: { status: 200, body: replicated() },
        [`PUT ${JP}/replication`]: {
          status: 200,
          body: {
            guest_id: J.id,
            setting: null,
            outcome: "applied",
            replica_left: {
              target: "s",
              target_name: "star",
              reason: "node_unreachable",
              message: "the copy on star stays there until it is discarded on star",
            },
          },
        },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    await userEvent.click(await c.findByRole("button", { name: "Turn off" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("The replica on star is discarded")).toBeInTheDocument();
    const off = within(dialog).getByRole("button", { name: "Turn off" });
    expect(off).toBeDisabled();
    await userEvent.click(within(dialog).getByRole("checkbox"));
    await userEvent.click(off);
    await waitFor(() => expect(keys(calls, "PUT", `${JP}/replication`)).toHaveLength(1));
    expect(JSON.stringify(keys(calls, "PUT", `${JP}/replication`)[0]?.body)).toBe('{"target":null}');
    const left = await c.findByTestId("replica-left");
    expect(left).toHaveTextContent("The copy on star was left there");
    expect(left).toHaveTextContent("node_unreachable");
    expect(within(left).getByTestId("replica-left-link")).toHaveAttribute("href", "/backups?node=star");
  });

  it("unchanged, first_run_refused and clear_refused are each said in words", async () => {
    let answer: unknown = { guest_id: J.id, setting: { target: "s", target_name: "star", interval_s: 900 }, outcome: "unchanged" };
    fakeApi(
      replies({
        [`GET ${JP}/replication`]: { status: 200, body: replicated() },
        [`PUT ${JP}/replication`]: () => ({ status: 200, body: answer }),
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    const save = async () => {
      await userEvent.click(await c.findByRole("button", { name: "Change" }));
      await userEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Save" }));
    };
    await save();
    expect(await c.findByText("Nothing was written")).toBeInTheDocument();
    answer = {
      guest_id: J.id,
      setting: { target: "s", target_name: "star", interval_s: 900 },
      outcome: "applied",
      first_run_refused: { code: "replication_refused", message: "this node's copy of the cluster state does not show the new setting yet" },
    };
    await save();
    expect(await c.findByTestId("first-run-refused")).toHaveTextContent("does not show the new setting yet");
    answer = {
      guest_id: J.id,
      setting: null,
      outcome: "applied",
      clear_refused: { code: "agent_unavailable", message: "the host agent is not reachable" },
    };
    await userEvent.click(await c.findByRole("button", { name: "Turn off" }));
    const dialog = await screen.findByRole("dialog");
    await userEvent.click(within(dialog).getByRole("checkbox"));
    await userEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
    expect(await c.findByTestId("clear-refused")).toHaveTextContent("the host agent is not reachable");
  });

  it("replicate now: one POST, its task followed; a refusal in words", async () => {
    let refuse = true;
    const calls = fakeApi(
      replies({
        [`GET ${JP}/replication`]: { status: 200, body: replicated() },
        [`POST ${JP}/replication/run`]: () =>
          refuse
            ? refusal("replication_refused", "maintenance", "the guest's node or its target is in maintenance")
            : { status: 202, body: task("t-now", { type: "guest.replicate" }) },
        "GET /api/v1/tasks/t-now": { status: 200, body: task("t-now", { type: "guest.replicate", status: "succeeded" }) },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    await userEvent.click(await c.findByRole("button", { name: "Replicate now" }));
    expect(await c.findByText("The guest's node or its target is in maintenance")).toBeInTheDocument();
    expect(keys(calls, "POST", `${JP}/replication/run`)).toHaveLength(1);
    refuse = false;
    await userEvent.click(c.getByRole("button", { name: "Replicate now" }));
    await waitFor(() => expect(keys(calls, "GET", "/api/v1/tasks/t-now").length).toBeGreaterThan(0));
    expect(keys(calls, "POST", `${JP}/replication/run`)).toHaveLength(2);
  });
});

describe("the Backups card (D10, D11)", () => {
  it("a job, a failed daily backup, the last refusal in words, and the guest's files on its node", async () => {
    const v = jobView({
      job: { keep: 2 },
      schedule: {
        last_daily: { task_id: "t-d", status: "failed", started_at: "2026-12-15T02:00:01Z", error_code: "backup_refused", reason: "no_space" },
        next_run_at: "2026-12-15T02:20:00Z",
        waiting: "",
        waiting_message: "",
        failures_in_a_row: 2,
        last_refusal: { at: "2026-12-15T02:10:00Z", reason: "directory_unsafe", message: "the backup directory is not safe: /var is writable by group" },
      },
    });
    const files = backupList([
      backupFile(),
      backupFile({ path: "x/older.skepbak", backup_id: "b-2", created: "2026-12-14T02:00:00Z" }),
      backupFile({ path: "y/other.skepbak", guest_id: "someone-else", backup_id: "b-3" }),
    ]);
    fakeApi(replies({ [`GET ${JP}/backup-job`]: { status: 200, body: v }, "GET /api/v1/backups": { status: 200, body: files } }));
    renderApp(`/containers/${J.id}`);
    const c = await card("backups-card");
    expect(await c.findByTestId("job")).toHaveTextContent("Daily, keeping its newest 2 backup files");
    expect(c.getByTestId("last-daily")).toHaveTextContent("failed");
    expect(c.getByTestId("last-daily")).toHaveTextContent("The backup directory has not enough free space");
    expect(c.getByTestId("last-refusal")).toHaveTextContent("The backup directory is not safe");
    expect(c.getByTestId("last-refusal")).toHaveTextContent("/var is writable by group (directory_unsafe)");
    expect(c.getByTestId("next-daily")).toHaveTextContent("2026-12-15 02:20 UTC");
    expect(c.getByTestId("job-failures")).toHaveTextContent("2");
    expect(await c.findByTestId("files-line")).toHaveTextContent("2 backup files of this guest in its node's directory, the newest 2026-12-15 10:00 UTC");
    expect(c.getByTestId("files-link")).toHaveAttribute("href", "/backups");
  });

  it("a running daily backup reads the card every 2 s, else every 10 s, in the background (D6)", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const running = jobView({
      job: { keep: 2 },
      schedule: { last_daily: null, next_run_at: null, waiting: "", waiting_message: "", failures_in_a_row: 0, last_refusal: null },
    });
    const calls = fakeApi(replies({ [`GET ${JP}/backup-job`]: { status: 200, body: running } }));
    renderApp(`/containers/${J.id}`);
    expect(await (await card("backups-card")).findByTestId("next-daily")).toHaveTextContent("after the backup that runs now");
    const before = keys(calls, "GET", `${JP}/backup-job`).length;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2_100);
    });
    await waitFor(() => expect(keys(calls, "GET", `${JP}/backup-job`).length).toBeGreaterThan(before));
    expect(keys(calls, "GET", `${JP}/backup-job`).at(-1)?.headers[BACKGROUND_HEADER]).toBe("1");
    // The Replication card has nothing running: every 10 s.
    const replBefore = keys(calls, "GET", `${JP}/replication`).length;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_100);
    });
    await waitFor(() => expect(keys(calls, "GET", `${JP}/replication`).length).toBeGreaterThan(replBefore));
    const timed = keys(calls, "GET", `${JP}/replication`).slice(replBefore);
    expect(timed.length).toBeLessThanOrEqual(2);
    expect(timed.every((c) => c.headers[BACKGROUND_HEADER] === "1")).toBe(true);
  });

  it("back up now: keep not applied in the server's words, the task followed, what keep N removed", async () => {
    const calls = fakeApi(
      replies({
        [`POST ${JP}/backups`]: {
          status: 202,
          body: { ...task("t-b"), keep_not_applied: "keep N is not applied: the guest has no backup job" },
        },
        "GET /api/v1/tasks/t-b": {
          status: 200,
          body: task("t-b", {
            status: "succeeded",
            events: [],
            result: {
              backup_id: "b",
              guest_id: J.id,
              file: "f",
              size_bytes: 1,
              datasets: [],
              seconds: 1,
              keep: { keep: 2, removed: [{ file: `${J.id}/old.skepbak`, backup_id: "b0", bytes: 1048576 }], left_alone: 0 },
            },
          }),
        },
        "GET /api/v1/backups": { status: 200, body: backupList([backupFile()]) },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card("backups-card");
    await userEvent.click(await c.findByRole("button", { name: "Back up now" }));
    expect(await c.findByTestId("keep-note")).toHaveTextContent("keep N is not applied: the guest has no backup job.");
    expect(await c.findByTestId("keep-done")).toHaveTextContent(`Keep 2: removed 1 older backup file:${J.id}/old.skepbak (1.0 MiB)`);
    expect(keys(calls, "POST", `${JP}/backups`)).toHaveLength(1);
  });

  it("set and turn off the daily backup: the bodies, the keep sentence, unchanged", async () => {
    let job: unknown = jobView();
    const calls = fakeApi(
      replies({
        [`GET ${JP}/backup-job`]: () => ({ status: 200, body: job }),
        [`PUT ${JP}/backup-job`]: (call) => {
          const b = call.body as { enabled: boolean; keep?: number };
          job = jobView({ job: b.enabled ? { keep: b.keep ?? 0 } : null });
          return { status: 200, body: { ...(job as object), outcome: "applied" } };
        },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card("backups-card");
    await userEvent.click(await c.findByRole("button", { name: "Set daily backup" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByTestId("keep-sentence")).toHaveTextContent(
      "only its newest N backup files in its own folder of the backup directory stay; a file copied to the directory's top level or renamed is never removed",
    );
    expect(within(dialog).getByLabelText("Keep N")).toHaveValue("7");
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(keys(calls, "PUT", `${JP}/backup-job`)).toHaveLength(1));
    expect(JSON.stringify(keys(calls, "PUT", `${JP}/backup-job`)[0]?.body)).toBe('{"enabled":true,"keep":7}');
    expect(await c.findByText("Daily, keeping its newest 7 backup files")).toBeInTheDocument();
    await userEvent.click(c.getByRole("button", { name: "Turn off" }));
    const off = await screen.findByRole("dialog");
    expect(off).toHaveTextContent("No backup file is removed.");
    await userEvent.click(within(off).getByRole("button", { name: "Turn off" }));
    await waitFor(() => expect(keys(calls, "PUT", `${JP}/backup-job`)).toHaveLength(2));
    expect(JSON.stringify(keys(calls, "PUT", `${JP}/backup-job`)[1]?.body)).toBe('{"enabled":false}');
  });
});

describe("a card that cannot be read (D12)", () => {
  it("no quorum on one card: it says why and offers a reload; the page and the other card stay", async () => {
    const calls = fakeApi(
      replies({
        [`GET ${JP}/backup-job`]: {
          status: 503,
          body: {
            error: {
              code: "no_quorum",
              message: "this node's copy of the cluster state is not current: the backup job cannot be read or written now",
              details: { outcome: "not_written" },
            },
          },
        },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const b = await card("backups-card");
    expect(await b.findByTestId("card-unreadable")).toHaveTextContent("The guest's daily backup job cannot be read now");
    expect(b.queryByRole("button", { name: "Back up now" })).toBeNull();
    expect(await (await card("replication-card")).findByTestId("not-replicated")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "w4-j1" })).toBeInTheDocument();
    const n = keys(calls, "GET", `${JP}/backup-job`).length;
    await userEvent.click(b.getByTestId("reload"));
    await waitFor(() => expect(keys(calls, "GET", `${JP}/backup-job`).length).toBe(n + 1));
  });

  it("the owner cannot be reached: the forward's text names it", async () => {
    fakeApi(
      replies({
        [`GET ${JP}/replication`]: {
          status: 503,
          body: { error: { code: "node_unreachable", message: "x", details: { node_name: "langrishe", outcome: "not_sent" } } },
        },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    expect(await c.findByText("langrishe cannot be reached")).toBeInTheDocument();
  });

  it("below feature level 2 each card says so and offers no action", async () => {
    fakeApi(replies({ "GET /api/v1/cluster": { status: 200, body: cluster({ feature_level: 1 }) } }));
    renderApp(`/containers/${J.id}`);
    const r = await card("replication-card");
    const b = await card("backups-card");
    expect(await r.findByTestId("level-note")).toHaveTextContent("raise it to 2 first");
    expect(await b.findByTestId("level-note")).toBeInTheDocument();
    await r.findByTestId("not-replicated");
    expect(r.queryByRole("button", { name: "Set up replication" })).toBeNull();
    expect(b.queryByRole("button", { name: "Back up now" })).toBeNull();
  });
});

describe("roles (D21)", () => {
  it.each([
    ["a viewer", VIEWER],
    ["an operator", OPERATOR],
  ])("%s reads both cards and sees no action", async (_who, permissions) => {
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: replicated() }, [`GET ${JP}/backup-job`]: { status: 200, body: jobView({ job: { keep: 2 } }) } }), {
      permissions,
    });
    renderApp(`/containers/${J.id}`);
    const r = await card("replication-card");
    const b = await card("backups-card");
    expect(await r.findByTestId("repl-target")).toHaveTextContent("star");
    expect(await b.findByTestId("job")).toBeInTheDocument();
    expect(r.queryByTestId("replication-actions")).toBeNull();
    expect(b.queryByTestId("backup-actions")).toBeNull();
  });

  it("an administrator sees the actions; a 403 that still arrives is said in the shared text", async () => {
    fakeApi(
      replies({
        [`POST ${JP}/backups`]: {
          status: 403,
          body: { error: { code: "forbidden", message: "your role does not allow this", details: { permission: "backup:manage" } } },
        },
      }),
      { permissions: ADMIN },
    );
    renderApp(`/containers/${J.id}`);
    const b = await card("backups-card");
    await userEvent.click(await b.findByRole("button", { name: "Back up now" }));
    expect(await b.findByText("Your role does not allow this")).toBeInTheDocument();
    expect(b.getByText("It needs the permission backup:manage.")).toBeInTheDocument();
  });
});

describe("no change is repeated (D7)", () => {
  it("an unknown outcome of a forward: one request, the unknown-outcome text, and the card read again", async () => {
    const calls = fakeApi(
      replies({
        [`PUT ${JP}/replication`]: {
          status: 503,
          body: { error: { code: "node_unreachable", message: "x", details: { node_name: "langrishe", outcome: "unknown" } } },
        },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    await userEvent.click(await c.findByRole("button", { name: "Set up replication" }));
    const dialog = await screen.findByRole("dialog");
    await userEvent.selectOptions(within(dialog).getByLabelText("Target"), "star");
    const reads = keys(calls, "GET", `${JP}/replication`).length;
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await c.findByText("The outcome on langrishe is unknown")).toBeInTheDocument();
    await waitFor(() => expect(keys(calls, "GET", `${JP}/replication`).length).toBeGreaterThan(reads));
    expect(keys(calls, "PUT", `${JP}/replication`)).toHaveLength(1);
  });

  it("a lost connection after the change was sent: the outcome is unknown, one request", async () => {
    const calls = fakeApi(replies());
    const inner = globalThis.fetch;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init: RequestInit = {}) => {
        if ((init.method ?? "GET") === "POST" && url === `${JP}/backups`) {
          calls.push({ key: `POST ${url}`, headers: {}, body: undefined });
          throw new TypeError("Failed to fetch");
        }
        return inner(url, init);
      }),
    );
    renderApp(`/containers/${J.id}`);
    const b = await card("backups-card");
    await userEvent.click(await b.findByRole("button", { name: "Back up now" }));
    expect(await b.findByText("The outcome is unknown")).toBeInTheDocument();
    expect(keys(calls, "POST", `${JP}/backups`)).toHaveLength(1);
  });
});
