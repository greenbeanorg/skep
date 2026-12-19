// The review's fixes of step 9a-4 (ADR 0014 amendment 8, "The review's
// fixes"): the words the pages say, each seen to fail on 9a70305 first.
// The fake answers as the API does: the replication mode is `increment`
// (internal/replication/proto.go, facts R1).

import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { resetQuorum } from "@/app/quorum";
import { cluster, fakeApi, guest, member, type Call, type Replier } from "@/pages/cluster/testing";

import {
  CLUSTER2,
  J,
  JP,
  LANGRISHE,
  SELF,
  backupFile,
  backupList,
  jobView,
  renderApp,
  replicated,
  replicationView,
  setAsideCopy,
  setAsideList,
  replica,
  replicaList,
  task,
} from "./testing";

afterEach(() => {
  resetQuorum();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const W4 = guest({ id: J.id, name: "w4-j1", kind: "container", owner: { node_id: SELF, node_name: "smith" } });

function replies(extra: Record<string, Replier> = {}): Record<string, Replier> {
  return {
    "GET /api/v1/cluster": { status: 200, body: CLUSTER2 },
    "GET /api/v1/cluster/guests": { status: 200, body: { cluster_id: "c", guests_index: 1, items: [W4] } },
    [`GET ${JP}`]: { status: 200, body: J },
    [`GET ${JP}/snapshots`]: { status: 200, body: { items: [] } },
    [`GET ${JP}/console-log`]: { status: 200, body: { text: "", truncated: false } },
    [`GET ${JP}/replication`]: { status: 200, body: replicationView() },
    [`GET ${JP}/backup-job`]: { status: 200, body: jobView() },
    "GET /api/v1/backups": { status: 200, body: backupList() },
    "GET /api/v1/ha/set-aside": { status: 200, body: setAsideList() },
    "GET /api/v1/replicas": { status: 200, body: replicaList() },
    "GET /api/v1/containers?limit=200": { status: 200, body: { items: [] } },
    "GET /api/v1/vms?limit=200": { status: 200, body: { items: [] } },
    ...extra,
  };
}

const card = async (id: "replication-card" | "backups-card") => within(await screen.findByTestId(id));
const keys = (calls: Call[], method: string, path: string) => calls.filter((c) => c.key === `${method} ${path}`);

describe("F1: the mode word as the API sends it", () => {
  it("increment is an incremental copy, in the last copy and the next one, with no space before a comma", async () => {
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: replicated() } }));
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    const last = await c.findByTestId("repl-last");
    expect(last).toHaveTextContent("incremental copy, succeeded");
    expect(last.textContent).not.toContain(" ,");
    expect(last.textContent).toMatch(/your time\), incremental copy, succeeded/);
    expect(c.getByTestId("repl-next")).toHaveTextContent("(an incremental copy)");
    expect(c.getByTestId("repl-next")).not.toHaveTextContent("increment)");
  });

  it("full is a full copy; a word the table does not have is shown as the server gives it", async () => {
    const base = replicated();
    const v = replicated({
      schedule: { ...base.schedule!, next_mode: "sideways" as never, last_run: { ...base.schedule!.last_run!, mode: "full" } },
    });
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: v } }));
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    expect(await c.findByTestId("repl-last")).toHaveTextContent("full copy, succeeded");
    expect(c.getByTestId("repl-next")).toHaveTextContent("(sideways)");
  });

  it("no test data under web/ holds incremental as the API's value", async () => {
    const files = import.meta.glob(["/src/**/*.{ts,tsx}", "/e2e/**/*.ts", "/lab/**/*.ts"], { query: "?raw", import: "default" });
    for (const [path, load] of Object.entries(files)) {
      if (path.endsWith("schema.d.ts") || path.endsWith("review-fixes.test.tsx")) continue;
      const text = (await load()) as string;
      expect(/mode: "incremental"|next_mode: "incremental"|"mode":\s*"incremental"/.test(text), path).toBe(false);
    }
  });
});

describe("F5: a jail without a template", () => {
  it("the Template fact says none", async () => {
    const restored = { ...J, template_id: "", template_name: "", release: "" };
    fakeApi(replies({ [`GET ${JP}`]: { status: 200, body: restored } }));
    renderApp(`/containers/${J.id}`);
    const dt = await screen.findByText("Template", { selector: "dt" });
    expect(dt.nextElementSibling).toHaveTextContent(/^none$/);
  });
});

describe("F6: one backup file", () => {
  it("keep 1 on the card and in the keep note after a backup", async () => {
    fakeApi(
      replies({
        [`GET ${JP}/backup-job`]: { status: 200, body: jobView({ job: { keep: 1 } }) },
        [`POST ${JP}/backups`]: { status: 202, body: { ...task("t-b"), keep: 1 } },
        "GET /api/v1/tasks/t-b": { status: 200, body: task("t-b", { status: "running", events: [] }) },
        "GET /api/v1/backups": { status: 200, body: backupList([backupFile()]) },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const c = await card("backups-card");
    expect(await c.findByTestId("job")).toHaveTextContent("Daily, keeping its newest 1 backup file");
    expect(c.getByTestId("job")).not.toHaveTextContent("1 backup files");
    await userEvent.click(await c.findByRole("button", { name: "Back up now" }));
    const note = await c.findByTestId("keep-note");
    expect(note).toHaveTextContent("Keeps the newest 1 backup file of this guest after this backup.");
  });

  it("keep 2 stays plural", async () => {
    fakeApi(replies({ [`GET ${JP}/backup-job`]: { status: 200, body: jobView({ job: { keep: 2 } }) } }));
    renderApp(`/containers/${J.id}`);
    expect(await (await card("backups-card")).findByTestId("job")).toHaveTextContent("Daily, keeping its newest 2 backup files");
  });
});

describe("F7: no bracket inside a bracket", () => {
  it("the directory line and the unfinished files", async () => {
    fakeApi(
      replies({
        "GET /api/v1/backups": {
          status: 200,
          body: backupList([], { unfinished: [{ path: "a/w.skepbak.partial", size_bytes: 9, modified: "2026-12-15T10:01:00Z" }] }),
        },
      }),
    );
    renderApp("/backups");
    const d = await screen.findByTestId("dir-state");
    expect(d).toHaveTextContent(/The backup directory \/var\/skep-backup is in order\. Checked 2026-12-15 10:00 UTC \(.+ your time\)\.$/);
    expect(d.textContent).not.toContain("))");
    const u = await screen.findByTestId("unfinished-files");
    expect(u).toHaveTextContent(/a\/w\.skepbak\.partial: 9 B, 2026-12-15 10:01 UTC \(.+ your time\)/);
    expect(u.textContent).not.toContain("))");
  });
});

describe("F8: an empty list names its node in a cluster", () => {
  it("three members: No containers on smith, No virtual machines on smith", async () => {
    fakeApi(replies());
    const { unmount } = renderApp("/containers");
    expect(await screen.findByText("No containers on smith.")).toBeInTheDocument();
    unmount();
    renderApp("/vms");
    expect(await screen.findByText("No virtual machines on smith.")).toBeInTheDocument();
  });

  it("one member: as before", async () => {
    fakeApi(replies({ "GET /api/v1/cluster": { status: 200, body: cluster({ feature_level: 2, max_feature_level: 2, members: [member()] }) } }));
    const { unmount } = renderApp("/containers");
    expect(await screen.findByText("No containers yet.")).toBeInTheDocument();
    unmount();
    renderApp("/vms");
    expect(await screen.findByText("No virtual machines yet.")).toBeInTheDocument();
  });
});

describe("F9: the notice names its checks in words", () => {
  it.each([
    ["backup", "Backup directory"],
    ["backup_jobs", "Daily backups"],
    ["set_aside", "Set-aside copies"],
    ["replication", "Replication"],
  ])("%s is %s, followed by the server's words", async (check, words) => {
    const sys = {
      node_id: SELF,
      hostname: "smith",
      os: { name: "FreeBSD", release: "15.1" },
      health: { status: "degraded", checks: { [check]: { status: "degraded", critical: false, error: "the server's own words" } } },
    };
    fakeApi(replies({ "GET /api/v1/system": { status: 200, body: sys } }));
    renderApp("/backups");
    const n = await screen.findByTestId("health-notice");
    expect(n).toHaveTextContent(`${words}: the server's own words`);
    expect(n).not.toHaveTextContent(`${check}:`);
  });
});

describe("F10: the guest's name does not wrap", () => {
  it("in the files, the set-aside copies and the replicas", async () => {
    fakeApi(
      replies({
        "GET /api/v1/backups": { status: 200, body: backupList([backupFile()]) },
        "GET /api/v1/ha/set-aside": { status: 200, body: setAsideList([setAsideCopy()]) },
        "GET /api/v1/replicas": { status: 200, body: replicaList([replica()]) },
      }),
    );
    renderApp("/backups");
    for (const row of ["file-row", "setaside-row", "replica-row"]) {
      const r = await screen.findByTestId(row);
      const name = within(r).getByTestId("guest-cell-name");
      expect(name).toHaveClass("whitespace-nowrap");
      expect(name).toHaveTextContent("w4-j1");
    }
  });
});

describe("F11: the last copy's error in words", () => {
  it("the reason's text, the code and reason after it", async () => {
    const base = replicated();
    const v = replicated({
      schedule: {
        ...base.schedule!,
        last_run: { task_id: "t-f", status: "failed", started_at: "2026-12-15T09:00:00Z", error_code: "replication_refused", reason: "mac_in_use" },
      },
    });
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: v } }));
    renderApp(`/containers/${J.id}`);
    const last = await (await card("replication-card")).findByTestId("repl-last");
    expect(last).toHaveTextContent("A guest on the target holds one of this guest's MAC addresses (replication_refused: mac_in_use)");
  });

  it("a reason without a text: the server's reason", async () => {
    const base = replicated();
    const v = replicated({
      schedule: {
        ...base.schedule!,
        last_run: { task_id: "t-f", status: "failed", started_at: "2026-12-15T09:00:00Z", error_code: "zfs_failed", reason: "" },
      },
    });
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: v } }));
    renderApp(`/containers/${J.id}`);
    expect(await (await card("replication-card")).findByTestId("repl-last")).toHaveTextContent("(zfs_failed)");
  });

  it("nothing from the target yet says when it reports", async () => {
    fakeApi(replies({ [`GET ${JP}/replication`]: { status: 200, body: replicated({ replica_ready: null }) } }));
    renderApp(`/containers/${J.id}`);
    const c = await card("replication-card");
    expect(await c.findByText(/nothing yet \(the target reports within about half a minute of a copy\)/)).toBeInTheDocument();
  });
});

describe("F12: a guest with no job and no backup from the card", () => {
  it("one line with a link to its owner's page, and no GET /backups", async () => {
    const calls = fakeApi(replies());
    renderApp(`/containers/${J.id}`);
    const c = await card("backups-card");
    const line = await c.findByTestId("files-hint");
    expect(line).toHaveTextContent("Its backup files, if any, are on the page Backups and replicas of smith");
    expect(within(line).getByRole("link", { name: "Backups and replicas" })).toHaveAttribute("href", "/backups");
    await waitFor(() => expect(keys(calls, "GET", `${JP}/backup-job`).length).toBeGreaterThan(0));
    expect(calls.some((c) => c.key.startsWith("GET /api/v1/backups"))).toBe(false);
  });

  it("on another owner (Skep-Node) the link selects it", async () => {
    const langrisheSystem = { node_id: LANGRISHE, hostname: "langrishe", os: { name: "FreeBSD", release: "15.1" } };
    const onLangrishe = guest({ id: J.id, name: "w4-j1", kind: "container", owner: { node_id: LANGRISHE, node_name: "langrishe" } });
    fakeApi(
      replies({
        "GET /api/v1/system?node=langrishe": { status: 200, body: langrisheSystem },
        "GET /api/v1/cluster/guests": { status: 200, body: { cluster_id: "c", guests_index: 1, items: [onLangrishe] } },
        [`GET ${JP}`]: { status: 200, body: J, headers: { "Skep-Node": LANGRISHE } },
      }),
    );
    renderApp(`/containers/${J.id}`);
    const line = await (await card("backups-card")).findByTestId("files-hint");
    expect(line).toHaveTextContent("Backups and replicas of langrishe");
    expect(within(line).getByRole("link", { name: "Backups and replicas" })).toHaveAttribute("href", "/backups?node=langrishe");
  });
});
