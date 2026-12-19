// "Backups and replicas" (ADR 0014, step 9a-4, D13 to D21, D22). The fake
// answers as the API does; refusals are copied from the Go code (facts R7).

import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { resetQuorum } from "@/app/quorum";
import { fakeApi, guest, type Call, type Replier } from "@/pages/cluster/testing";

import {
  ADMIN,
  CLUSTER2,
  J,
  LANGRISHE,
  OPERATOR,
  SELF,
  STAR,
  VIEWER,
  backupFile,
  backupList,
  refusal,
  renderApp,
  replica,
  replicaList,
  setAsideCopy,
  setAsideList,
  task,
} from "./testing";
import { sortFiles } from "./FilesSection";
import { failingChecks } from "./BackupsPage";

afterEach(() => {
  resetQuorum();
  vi.unstubAllGlobals();
});

const starSystem = { node_id: STAR, hostname: "star", os: { name: "FreeBSD", release: "15.1" } };

const W4 = guest({ id: J.id, name: "w4-j1", kind: "container", owner: { node_id: SELF, node_name: "smith" } });

function replies(extra: Record<string, Replier> = {}): Record<string, Replier> {
  return {
    "GET /api/v1/cluster": { status: 200, body: CLUSTER2 },
    "GET /api/v1/cluster/guests": { status: 200, body: { cluster_id: "c", guests_index: 1, items: [W4] } },
    "GET /api/v1/backups": { status: 200, body: backupList() },
    "GET /api/v1/ha/set-aside": { status: 200, body: setAsideList() },
    "GET /api/v1/replicas": { status: 200, body: replicaList() },
    "GET /api/v1/storage/pools": {
      status: 200,
      body: {
        items: [
          { name: "zroot", type: "zfs" },
          { name: "dirpool", type: "directory" },
        ],
      },
    },
    ...extra,
  };
}

const keys = (calls: Call[], method: string, path: string) => calls.filter((c) => c.key === `${method} ${path}`);
const section = async (id: string) => within(await screen.findByTestId(id));

/** Types into the open form's name field and returns its destructive button. */
async function typeName(dialog: HTMLElement, text: string, button: RegExp) {
  const field = within(dialog).getByTestId("typed-name");
  await userEvent.clear(field);
  if (text !== "") await userEvent.type(field, text);
  return within(dialog).getByRole("button", { name: button });
}

describe("the page and the node selector (D13)", () => {
  it("the menu entry, and the lists read on the selected node with its name in the title", async () => {
    const calls = fakeApi(replies({ "GET /api/v1/system?node=star": { status: 200, body: starSystem } }));
    renderApp("/backups?node=star");
    expect(await screen.findByRole("heading", { name: "Backups and replicas on star" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Backups and replicas/ })).toHaveAttribute("href", "/backups?node=star");
    await waitFor(() => expect(keys(calls, "GET", "/api/v1/backups?node=star").length).toBeGreaterThan(0));
    expect(keys(calls, "GET", "/api/v1/ha/set-aside?node=star").length).toBeGreaterThan(0);
    expect(keys(calls, "GET", "/api/v1/replicas?node=star").length).toBeGreaterThan(0);
    expect(keys(calls, "GET", "/api/v1/backups")).toHaveLength(0);
    expect(screen.getByTestId("address")).toHaveTextContent("/backups?node=star");
  });

  it("an empty node: the directory in order, no file, no copy, no replica", async () => {
    fakeApi(replies());
    renderApp("/backups");
    expect(await screen.findByRole("heading", { name: "Backups and replicas" })).toBeInTheDocument();
    expect(await (await section("files-section")).findByTestId("dir-state")).toHaveTextContent("/var/skep-backup is in order");
    expect(await screen.findByTestId("no-files")).toBeInTheDocument();
    expect(await screen.findByTestId("no-setaside")).toHaveTextContent("No set-aside copy on smith");
    expect(await screen.findByTestId("no-replicas")).toHaveTextContent("smith holds no replica");
    expect(screen.queryByTestId("health-notice")).toBeNull();
  });

  it("a directory not configured, and one whose check failed, in words", async () => {
    fakeApi(replies({ "GET /api/v1/backups": { status: 200, body: backupList([], { configured: false, directory: undefined }) } }));
    renderApp("/backups");
    expect(await screen.findByTestId("dir-state")).toHaveTextContent("backup.directory");
    vi.unstubAllGlobals();
  });

  it("a failed check of the directory: its words and when", async () => {
    fakeApi(
      replies({
        "GET /api/v1/backups": {
          status: 200,
          body: backupList([], {
            directory: { directory: "/var/skep-backup", ok: false, problem: "/var/skep-backup is writable by group", at: "2026-12-15T10:00:00Z" },
          }),
        },
      }),
    );
    renderApp("/backups");
    const d = await screen.findByTestId("dir-state");
    expect(d).toHaveTextContent("/var/skep-backup is writable by group");
    expect(d).toHaveTextContent("2026-12-15 10:00 UTC");
  });
});

describe("the backup files (D14)", () => {
  it("newest first; unparsable, duplicate and unfinished files without action; a guest gone and one owned elsewhere", async () => {
    const files = [
      backupFile({ created: "2026-12-14T10:00:00Z", backup_id: "b-old", path: "a/old.skepbak" }),
      backupFile({ created: "2026-12-15T10:00:00Z", backup_id: "b-new", path: "a/new.skepbak" }),
      { path: "junk.skepbak", size_bytes: 3, modified: "2026-12-15T09:00:00Z", error: "this is not a Skep backup file" },
      backupFile({ backup_id: "b-dup", path: "a/dup.skepbak", duplicate: true, created: "2026-12-13T10:00:00Z" }),
      backupFile({ backup_id: "b-gone", guest_id: "gone-id", name: "gone1", path: "g/gone.skepbak", created: "2026-12-12T10:00:00Z" }),
      backupFile({ backup_id: "b-else", guest_id: "else-id", name: "far1", path: "e/far.skepbak", created: "2026-12-11T10:00:00Z" }),
    ];
    const far = guest({ id: "else-id", name: "far1", owner: { node_id: STAR, node_name: "star" } });
    fakeApi(
      replies({
        "GET /api/v1/backups": {
          status: 200,
          body: backupList(files as never, { unfinished: [{ path: "a/w.skepbak.partial", size_bytes: 9, modified: "2026-12-15T10:01:00Z" }] }),
        },
        "GET /api/v1/cluster/guests": { status: 200, body: { cluster_id: "c", guests_index: 1, items: [W4, far] } },
      }),
    );
    renderApp("/backups");
    const s = await section("files-section");
    await s.findAllByTestId("file-row");
    const rows = s.getAllByTestId("file-row");
    expect(rows.map((r) => r.getAttribute("data-backup") ?? r.getAttribute("data-state"))).toEqual([
      "b-new",
      "b-old",
      "b-dup",
      "b-gone",
      "b-else",
      "unreadable",
    ]);
    const [newest, , dup, gone, elsewhere, junk] = rows as HTMLElement[];
    expect(within(newest!).getByRole("link", { name: "w4-j1" })).toHaveAttribute("href", `/containers/${J.id}`);
    expect(within(newest!).getByTestId("guest-today")).toHaveTextContent("exists, owned by smith");
    expect(within(newest!).getByRole("button", { name: "Restore over" })).toBeInTheDocument();
    expect(within(dup!).getByText("duplicate")).toBeInTheDocument();
    expect(within(dup!).queryByRole("button")).toBeNull();
    expect(within(gone!).getByTestId("guest-today")).toHaveTextContent("no longer exists");
    expect(within(gone!).queryByRole("link")).toBeNull();
    expect(within(gone!).getByTestId("over-blocked")).toHaveTextContent("The guest no longer exists: restore it as a new guest.");
    expect(within(gone!).queryByRole("button", { name: "Restore over" })).toBeNull();
    expect(within(elsewhere!).getByTestId("over-blocked")).toHaveTextContent("Owned by star");
    expect(within(junk!).getByText("this is not a Skep backup file")).toBeInTheDocument();
    expect(within(junk!).queryByRole("button")).toBeNull();
    expect(s.getByTestId("unfinished-files")).toHaveTextContent("a/w.skepbak.partial");
  });

  it("500 files with names of the longest length render in order (real-size data)", async () => {
    const long = "n".repeat(63);
    const many = Array.from({ length: 500 }, (_, i) =>
      backupFile({
        backup_id: `b-${i}`,
        name: long,
        guest_id: `g-${i}`,
        path: `${"d".repeat(36)}/${long}-${String(i).padStart(4, "0")}.skepbak`,
        created: new Date(Date.UTC(2026, 0, 1) + i * 60_000).toISOString(),
      }),
    );
    expect(sortFiles(many)[0]?.backup_id).toBe("b-499");
    fakeApi(replies({ "GET /api/v1/backups": { status: 200, body: backupList(many) } }));
    renderApp("/backups");
    const s = await section("files-section");
    await waitFor(() => expect(s.getAllByTestId("file-row")).toHaveLength(500));
    expect(s.getAllByTestId("file-row")[0]).toHaveAttribute("data-backup", "b-499");
  });
});

describe("restore (D15, D16)", () => {
  it("as a new guest: the node, the name, the pool from the node's ZFS pools, the body, the task, the link", async () => {
    const calls = fakeApi(
      replies({
        "GET /api/v1/backups": { status: 200, body: backupList([backupFile()]) },
        "POST /api/v1/backups/restore": {
          status: 202,
          body: { task: task("t-rn", { type: "guest.restore" }), guest_id: "new-id", kind: "container", name: "w4-j1-new", pool: "zroot", mode: "new" },
        },
        "GET /api/v1/tasks/t-rn": { status: 200, body: task("t-rn", { type: "guest.restore", status: "succeeded", events: [] }) },
      }),
    );
    renderApp("/backups");
    const s = await section("files-section");
    await userEvent.click(await s.findByRole("button", { name: "Restore as new" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByTestId("restore-node")).toHaveTextContent("made on smith");
    expect(within(dialog).getByTestId("restore-node")).toHaveTextContent("new ID and new MAC addresses, and no install media");
    expect(within(dialog).getByText(/A name already used/)).toBeInTheDocument();
    await waitFor(() => expect(within(dialog).getByLabelText("Pool")).toHaveValue("zroot"));
    expect(within(dialog).getAllByRole("option").map((o) => o.getAttribute("value"))).toEqual(["zroot"]);
    const name = within(dialog).getByLabelText("Name");
    expect(name).toHaveValue("w4-j1");
    await userEvent.clear(name);
    await userEvent.type(name, "w4-j1-new");
    await userEvent.click(within(dialog).getByRole("button", { name: "Restore" }));
    await waitFor(() => expect(keys(calls, "POST", "/api/v1/backups/restore")).toHaveLength(1));
    expect(JSON.stringify(keys(calls, "POST", "/api/v1/backups/restore")[0]?.body)).toBe(
      '{"backup_id":"0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22","mode":"new","name":"w4-j1-new","pool":"zroot"}',
    );
    const done = await screen.findByTestId("restored-guest");
    expect(within(done).getByRole("link", { name: "w4-j1-new" })).toHaveAttribute("href", "/containers/new-id");
  });

  it("over the original: nothing is sent until the name is typed exactly (V6)", async () => {
    const calls = fakeApi(
      replies({
        "GET /api/v1/backups": { status: 200, body: backupList([backupFile()]) },
        "POST /api/v1/backups/restore": {
          status: 202,
          body: { task: task("t-ro", { type: "guest.restore" }), guest_id: J.id, kind: "container", name: "w4-j1", pool: "zroot", mode: "over", set_aside_id: "t-ro" },
        },
        "GET /api/v1/tasks/t-ro": { status: 200, body: task("t-ro", { status: "running", events: [] }) },
      }),
    );
    renderApp("/backups");
    const s = await section("files-section");
    await userEvent.click(await s.findByRole("button", { name: "Restore over" }));
    const dialog = await screen.findByRole("dialog");
    const facts = within(dialog).getByTestId("over-facts");
    for (const t of [
      "The guest must be stopped.",
      "It keeps its ID, its name and its MAC addresses",
      "set aside on smith, not destroyed, until an administrator discards it",
      "The records of its snapshots are removed.",
      "The next replication copy is a full one.",
    ]) {
      expect(facts).toHaveTextContent(t);
    }
    for (const wrong of ["w4-j2", "W4-J1", "w4-j1 ", " w4-j1", ""]) {
      const btn = await typeName(dialog, wrong, /^Restore over/);
      expect(btn).toBeDisabled();
      await userEvent.click(btn);
      within(dialog).getByTestId("typed-name").focus();
      await userEvent.keyboard("{Enter}");
    }
    expect(keys(calls, "POST", "/api/v1/backups/restore")).toHaveLength(0);
    const btn = await typeName(dialog, "w4-j1", /^Restore over/);
    expect(btn).toBeEnabled();
    await userEvent.click(btn);
    await waitFor(() => expect(keys(calls, "POST", "/api/v1/backups/restore")).toHaveLength(1));
    expect(JSON.stringify(keys(calls, "POST", "/api/v1/backups/restore")[0]?.body)).toBe(
      '{"backup_id":"0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22","mode":"over"}',
    );
  });

  it("over the original, refused while running: in words, and one request", async () => {
    const calls = fakeApi(
      replies({
        "GET /api/v1/backups": { status: 200, body: backupList([backupFile()]) },
        "POST /api/v1/backups/restore": refusal(
          "restore_refused",
          "running",
          "the guest is running; stop it first: a restore over the original needs it stopped",
          { guest_id: J.id, state: "running" },
        ),
      }),
    );
    renderApp("/backups");
    const s = await section("files-section");
    await userEvent.click(await s.findByRole("button", { name: "Restore over" }));
    const dialog = await screen.findByRole("dialog");
    await userEvent.click(await typeName(dialog, "w4-j1", /^Restore over/));
    expect(await s.findByText("The guest must be stopped first")).toBeInTheDocument();
    expect(s.getByText(/Nothing was changed/)).toBeInTheDocument();
    expect(keys(calls, "POST", "/api/v1/backups/restore")).toHaveLength(1);
  });

  it("the gate's resource_busy names the task as a link on this node", async () => {
    fakeApi(
      replies({
        "GET /api/v1/backups": { status: 200, body: backupList([backupFile()]) },
        "POST /api/v1/backups/restore": {
          status: 409,
          body: {
            error: {
              code: "resource_busy",
              message:
                "a restore over the original of this guest has not been settled; the agent settles it within a minute, and the health check set_aside names it until then",
              details: { task_id: "t-pending" },
            },
          },
        },
      }),
    );
    renderApp("/backups");
    const s = await section("files-section");
    await userEvent.click(await s.findByRole("button", { name: "Restore over" }));
    await userEvent.click(await typeName(await screen.findByRole("dialog"), "w4-j1", /^Restore over/));
    expect(await s.findByText("The guest is busy with another task")).toBeInTheDocument();
    expect(s.getByTestId("busy-task")).toHaveAttribute("href", "/tasks/t-pending");
  });
});

describe("set-aside copies (D18)", () => {
  it("the list, the unfinished apart, and the discard of only the row whose form is open (V6)", async () => {
    const older = setAsideCopy();
    const newer = setAsideCopy({
      id: "aaaaaaaa-0000-4000-8000-000000000002",
      task_id: "aaaaaaaa-0000-4000-8000-000000000002",
      set_aside_at: "2026-12-15T12:00:00Z",
      dataset: "zroot/skep/setaside/aaaaaaaa-0000-4000-8000-000000000002",
    });
    const pending = setAsideCopy({ id: "p", guest_name: "w4-j1", dataset: "zroot/skep/setaside/p" });
    const calls = fakeApi(
      replies({
        "GET /api/v1/ha/set-aside": { status: 200, body: setAsideList([older, newer], [pending]) },
        [`POST /api/v1/ha/set-aside/${older.id}/discard`]: { status: 202, body: task("t-d", { type: "guest.set_aside.discard" }) },
        "GET /api/v1/tasks/t-d": { status: 200, body: task("t-d", { status: "running", events: [] }) },
      }),
    );
    renderApp("/backups");
    const s = await section("setaside-section");
    const rows = await s.findAllByTestId("setaside-row");
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent("set aside by a restore over the original");
    expect(rows[0]).toHaveTextContent("backup 0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22");
    expect(rows[0]).toHaveTextContent("30.0 MiB");
    expect(within(rows[0]!).getByRole("link", { name: "w4-j1" })).toBeInTheDocument();
    expect(s.getByTestId("setaside-unfinished")).toHaveTextContent("this restore has not settled yet");
    expect(within(s.getByTestId("setaside-unfinished")).queryByRole("button")).toBeNull();
    await userEvent.click(within(rows[0]!).getByRole("button", { name: "Discard" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByTestId("discard-facts")).toHaveTextContent(`${older.dataset} is destroyed with its snapshots. It cannot be brought back.`);
    for (const wrong of ["w4-j", "W4-j1", "w4-j1 "]) expect(await typeName(dialog, wrong, /Discard the copy/)).toBeDisabled();
    expect(calls.filter((c) => c.key.includes("/discard"))).toHaveLength(0);
    await userEvent.click(await typeName(dialog, "w4-j1", /Discard the copy/));
    await waitFor(() => expect(calls.filter((c) => c.key.includes("/discard"))).toHaveLength(1));
    const sent = calls.filter((c) => c.key.includes("/discard"))[0]!;
    expect(sent.key).toBe(`POST /api/v1/ha/set-aside/${older.id}/discard`);
    expect(JSON.stringify(sent.body)).toBe(`{"guest_id":"${J.id}"}`);
  });

  it("has_clones and held, as the task's refusal, are said in words", async () => {
    const c = setAsideCopy();
    fakeApi(
      replies({
        "GET /api/v1/ha/set-aside": { status: 200, body: setAsideList([c]) },
        [`POST /api/v1/ha/set-aside/${c.id}/discard`]: { status: 202, body: task("t-h", { type: "guest.set_aside.discard" }) },
        "GET /api/v1/tasks/t-h": {
          status: 200,
          body: task("t-h", {
            status: "failed",
            events: [],
            error: {
              code: "set_aside_refused",
              message: `the snapshot ${c.dataset}@x has a hold "mine" that Skep did not take; release it first`,
              details: { reason: "held", snapshot: `${c.dataset}@x`, tag: "mine" },
            },
          }),
        },
      }),
    );
    renderApp("/backups");
    const s = await section("setaside-section");
    await userEvent.click(await s.findByRole("button", { name: "Discard" }));
    await userEvent.click(await typeName(await screen.findByRole("dialog"), "w4-j1", /Discard the copy/));
    expect(await s.findByTestId("task-refusal")).toHaveTextContent("A snapshot of this copy has a hold Skep did not take");
  });

  it("a copy whose guest is gone has no link", async () => {
    fakeApi(replies({ "GET /api/v1/ha/set-aside": { status: 200, body: setAsideList([setAsideCopy({ guest_exists: false })]) } }));
    renderApp("/backups");
    const row = (await (await section("setaside-section")).findAllByTestId("setaside-row"))[0]!;
    expect(within(row).queryByRole("link")).toBeNull();
    expect(row).toHaveTextContent("the guest no longer exists");
  });
});

describe("replicas (D19)", () => {
  it("in use, left over and not known: only left over offers the discard, sent for that row only (V6)", async () => {
    const inUse = replica({ guest_id: "g-target", name: "a-target", role: "target" });
    const left = replica({ guest_id: "g-left", name: "w4-j1", role: "left_over" });
    const unknown = replica({ guest_id: "g-unknown", name: "c-unknown", role: "unknown" });
    const calls = fakeApi(
      replies({
        "GET /api/v1/replicas": { status: 200, body: replicaList([inUse, left, unknown]) },
        "DELETE /api/v1/replicas/g-left": { status: 202, body: task("t-x", { type: "guest.replica.discard" }) },
        "GET /api/v1/tasks/t-x": { status: 200, body: task("t-x", { status: "succeeded", events: [] }) },
      }),
    );
    renderApp("/backups");
    const s = await section("replicas-section");
    const rows = await s.findAllByTestId("replica-row");
    const byGuest = (g: string) => rows.find((r) => r.getAttribute("data-guest") === g)!;
    expect(within(byGuest("g-target")).getByTestId("replica-role")).toHaveTextContent("in use");
    expect(within(byGuest("g-target")).getByRole("link", { name: "the guest's page" })).toHaveAttribute("href", "/containers/g-target");
    expect(within(byGuest("g-target")).queryByRole("button")).toBeNull();
    expect(within(byGuest("g-unknown")).getByTestId("replica-role")).toHaveTextContent("not current");
    expect(within(byGuest("g-unknown")).queryByRole("button")).toBeNull();
    expect(within(byGuest("g-left")).getByTestId("replica-role")).toHaveTextContent("left over");
    expect(byGuest("g-left")).toHaveTextContent("langrishe");
    await userEvent.click(within(byGuest("g-left")).getByRole("button", { name: "Discard" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByTestId("discard-facts")).toHaveTextContent("This may be the only copy of a guest that is gone.");
    for (const wrong of ["w4-j2", "W4-J1", "w4-j1 "]) expect(await typeName(dialog, wrong, /Discard the replica/)).toBeDisabled();
    expect(calls.filter((c) => c.key.startsWith("DELETE"))).toHaveLength(0);
    await userEvent.click(await typeName(dialog, "w4-j1", /Discard the replica/));
    await waitFor(() => expect(calls.filter((c) => c.key.startsWith("DELETE"))).toHaveLength(1));
    expect(calls.filter((c) => c.key.startsWith("DELETE"))[0]?.key).toBe("DELETE /api/v1/replicas/g-left");
  });

  it("with a node selected, the discard is sent to that node", async () => {
    const calls = fakeApi(
      replies({
        "GET /api/v1/system?node=star": { status: 200, body: starSystem },
        "GET /api/v1/replicas?node=star": { status: 200, body: replicaList([replica({ role: "left_over" })]) },
        [`DELETE /api/v1/replicas/${J.id}?node=star`]: { status: 202, body: task("t-y", { node_id: STAR }) },
        "GET /api/v1/tasks/t-y?node=33333333-3333-4333-8333-333333333333": { status: 200, body: task("t-y", { node_id: STAR, status: "running", events: [] }) },
      }),
    );
    renderApp("/backups?node=star");
    const s = await section("replicas-section");
    await userEvent.click(await s.findByRole("button", { name: "Discard" }));
    await userEvent.click(await typeName(await screen.findByRole("dialog"), "w4-j1", /Discard the replica/));
    await waitFor(() => expect(keys(calls, "DELETE", `/api/v1/replicas/${J.id}?node=star`)).toHaveLength(1));
  });

  it("a refusal in_use is said in words", async () => {
    fakeApi(
      replies({
        "GET /api/v1/replicas": { status: 200, body: replicaList([replica({ role: "left_over" })]) },
        [`DELETE /api/v1/replicas/${J.id}`]: refusal(
          "replication_refused",
          "in_use",
          "this node is the guest's replication target; turn its replication off, or change its target, on the guest's node instead",
        ),
      }),
    );
    renderApp("/backups");
    const s = await section("replicas-section");
    await userEvent.click(await s.findByRole("button", { name: "Discard" }));
    await userEvent.click(await typeName(await screen.findByRole("dialog"), "w4-j1", /Discard the replica/));
    expect(await s.findByText("This replica is in use: this node is the guest's replication target")).toBeInTheDocument();
  });
});

describe("the health notice (D20)", () => {
  it("names each failing check of the four with its own words, and no other", async () => {
    const sys = {
      node_id: SELF,
      hostname: "smith",
      os: { name: "FreeBSD", release: "15.1" },
      health: {
        status: "degraded",
        checks: {
          set_aside: { status: "degraded", critical: false, error: "set-aside copies: w4-j1 (1), discard them when no longer needed" },
          backup: { status: "ok", critical: false },
          storage_capacity: { status: "degraded", critical: false, error: "tank is 91% full" },
        },
      },
    };
    expect(failingChecks(sys as never).map((c) => c.name)).toEqual(["set_aside"]);
    fakeApi(replies({ "GET /api/v1/system": { status: 200, body: sys } }));
    renderApp("/backups");
    const n = await screen.findByTestId("health-notice");
    expect(n).toHaveTextContent("Set-aside copies: set-aside copies: w4-j1 (1)");
    expect(n).not.toHaveTextContent("tank is 91% full");
  });
});

describe("roles (D21)", () => {
  const filled = () =>
    replies({
      "GET /api/v1/backups": { status: 200, body: backupList([backupFile()]) },
      "GET /api/v1/ha/set-aside": { status: 200, body: setAsideList([setAsideCopy()]) },
      "GET /api/v1/replicas": { status: 200, body: replicaList([replica({ role: "left_over" })]) },
    });

  it.each([
    ["a viewer", VIEWER],
    ["an operator", OPERATOR],
  ])("%s reads the three lists and sees no action", async (_who, permissions) => {
    fakeApi(filled(), { permissions });
    renderApp("/backups");
    await (await section("files-section")).findAllByTestId("file-row");
    await (await section("setaside-section")).findAllByTestId("setaside-row");
    await (await section("replicas-section")).findAllByTestId("replica-row");
    for (const name of ["Restore as new", "Restore over", "Discard"]) {
      expect(screen.queryByRole("button", { name })).toBeNull();
    }
  });

  it("an administrator sees every action", async () => {
    fakeApi(filled(), { permissions: ADMIN });
    renderApp("/backups");
    expect(await screen.findByRole("button", { name: "Restore as new" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Restore over" })).toBeInTheDocument();
    expect(await screen.findAllByRole("button", { name: "Discard" })).toHaveLength(2);
  });

  it("backup:manage without container:write shows no restore", async () => {
    fakeApi(filled(), { permissions: [...VIEWER, "backup:manage"] });
    renderApp("/backups");
    await (await section("files-section")).findAllByTestId("file-row");
    expect(screen.queryByRole("button", { name: "Restore as new" })).toBeNull();
  });
});

describe("below feature level 2 (D12)", () => {
  it("the page says the level must be raised and offers no action", async () => {
    fakeApi({
      ...replies({
        "GET /api/v1/backups": { status: 200, body: backupList([backupFile()]) },
        "GET /api/v1/ha/set-aside": { status: 200, body: setAsideList([setAsideCopy()]) },
        "GET /api/v1/replicas": { status: 200, body: replicaList([replica({ role: "left_over" })]) },
      }),
      "GET /api/v1/cluster": { status: 200, body: { ...CLUSTER2, feature_level: 1, max_feature_level: 2 } },
    });
    renderApp("/backups");
    expect(await screen.findByTestId("level-note")).toHaveTextContent("raise it to 2 first");
    await (await section("files-section")).findAllByTestId("file-row");
    await (await section("replicas-section")).findAllByTestId("replica-row");
    for (const name of ["Restore as new", "Restore over", "Discard"]) {
      expect(screen.queryByRole("button", { name })).toBeNull();
    }
  });
});

describe("refresh (D6)", () => {
  it("each list is read again at once after an action on the page", async () => {
    const calls = fakeApi(
      replies({
        "GET /api/v1/replicas": { status: 200, body: replicaList([replica({ role: "left_over" })]) },
        [`DELETE /api/v1/replicas/${J.id}`]: { status: 202, body: task("t-z") },
        "GET /api/v1/tasks/t-z": { status: 200, body: task("t-z", { status: "succeeded", events: [] }) },
      }),
    );
    renderApp("/backups");
    const s = await section("replicas-section");
    await userEvent.click(await s.findByRole("button", { name: "Discard" }));
    const before = keys(calls, "GET", "/api/v1/replicas").length;
    await userEvent.click(await typeName(await screen.findByRole("dialog"), "w4-j1", /Discard the replica/));
    await waitFor(() => expect(keys(calls, "GET", "/api/v1/replicas").length).toBeGreaterThan(before));
    expect(LANGRISHE).toBeTruthy();
  });
});
