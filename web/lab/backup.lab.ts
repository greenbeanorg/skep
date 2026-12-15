import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { expect, test, type BrowserContext, type Locator, type Page } from "@playwright/test";

// The lab check of replication, backups, restore and set-aside copies in
// the web interface (cases W1 to W9), against the three-node lab cluster,
// from merrick, logged in to smith once; see README.md. Each case is a
// single pass and stops at the first unexpected answer. The password is
// read from SKEP_LAB_PASSWORD_FILE by the test itself: never printed,
// logged, written to a file or put on a command line; no cookie or storage
// state is saved.
//
// It needs, made beforehand through skepctl: the jail w4-j1 on langrishe
// (running, with a file in its root directory) and the VM w4-v1 on smith
// (never started), both at feature level 2, with nothing replicated or
// backed up yet.
//
// What it changes, only through the interface unless said: starts and
// stops w4-j1; sets, runs and turns off its replication to star and sets
// it again; backs both guests up and sets their daily jobs (keep 2 and
// keep 1); restores w4-j1 and w4-v1 as new guests w4-j1-new and w4-v1-new
// and deletes those two from their pages; restores w4-j1 over itself
// (refused while running, then twice); discards ONE set-aside copy on
// langrishe and the ONE left-over replica of w4-j1 on star; and over ssh
// stops and starts the skep_api service on star (W8). Run it only when
// that is approved. It leaves w4-j1 and w4-v1, their backup files, one
// replica and one set-aside copy in place.

const HOSTS = { smith: "10.79.20.81", langrishe: "10.79.20.82", star: "10.79.20.83" } as const;
type Host = keyof typeof HOSTS;
const OUT = process.env.SKEP_LAB_OUT ?? "";
const CREDS = process.env.SKEP_LAB_PASSWORD_FILE || path.join(os.homedir(), "skep-lab-creds", "smith-admin");
const USER = "admin";
const JAIL = "w4-j1";
const VM = "w4-v1";
const JAIL_NEW = "w4-j1-new";
const VM_NEW = "w4-v1-new";
const ENDED = ["succeeded", "failed", "cancelled", "interrupted"];

function password(): string {
  return fs.readFileSync(CREDS, "utf8").replace(/\r?\n$/, "");
}

/**
 * Runs one command line on `host` with its login shell. ssh joins its
 * arguments into one line for that shell, so the command is given as the
 * one string the shell is to read (quoting included), never as a list.
 */
function ssh(host: Host, command: string, timeoutMs = 120_000): string {
  return execFileSync("ssh", ["-o", "BatchMode=yes", "-o", "ConnectTimeout=10", `aba@${HOSTS[host]}`, command], {
    encoding: "utf8",
    timeout: timeoutMs,
  });
}

function note(name: string, text: string) {
  fs.appendFileSync(path.join(OUT, "lab-notes.txt"), `== ${new Date().toISOString()} ${name}\n${text.trimEnd()}\n\n`);
}

async function shot(page: Page, name: string) {
  await page.screenshot({ path: path.join(OUT, `${name}.png`), fullPage: true });
}

/** Records an element's text with its screenshot: what the page said. */
async function said(page: Page, name: string, el: Locator) {
  note(`${name}: the page`, await el.innerText());
  await shot(page, name);
}

interface Member {
  id: string;
  name: string;
}
interface BackupFile {
  path: string;
  backup_id?: string;
  guest_id?: string;
  name?: string;
  created?: string;
  datasets?: { pool: string }[];
}
interface SetAside {
  id: string;
  guest_id: string;
  set_aside_at: string;
  reason: string;
  backup_id?: string;
  dataset: string;
}
interface Replica {
  guest_id: string;
  role: string;
}
interface TaskRow {
  id: string;
  type: string;
  status: string;
  resource_id?: string;
  created_at: string;
}

let context: BrowserContext;
let page: Page;
let members: Member[] = [];
const nameOf = (host: Host) => members.find((m) => m.name === host || m.name.startsWith(`${host}.`))?.name ?? host;

// Set while skep_api is stopped on star by W8: if W8 fails before it starts
// it again, afterAll does (approved for W8).
let apiStopped = false;
// Every backup file seen, by backup ID, with its guest: a file the case did
// not expect to go must not go (the stop rule).
const seen = new Map<string, string>();

test.describe.configure({ mode: "serial" });
test.skip(OUT === "" || !fs.existsSync(CREDS), "the lab check needs SKEP_LAB_OUT and the lab password file");

test.beforeAll(async ({ browser }) => {
  context = await browser.newContext();
  page = await context.newPage();
  await page.goto("/");
  await expect(page.getByRole("form", { name: "Log in" })).toBeVisible();
  try {
    await page.getByLabel("Username").fill(USER);
    await page.getByLabel("Password").fill(password());
    await page.getByRole("button", { name: "Log in" }).click();
    await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  } catch {
    await page
      .getByLabel("Password")
      .fill("")
      .catch(() => undefined);
    throw new Error("the lab login did not reach the dashboard (the password is not shown)");
  }
  const c = (await (await page.request.get("/api/v1/cluster")).json()) as { members: Member[]; feature_level: number };
  members = c.members;
  expect(c.feature_level).toBe(2);
});

test.afterAll(async () => {
  if (apiStopped) {
    note("afterAll: start skep_api on star after a failed W8", ssh("star", "sudo timeout -f 120 service skep_api start"));
    apiStopped = false;
  }
  if (page) {
    await page.goto("/");
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Log out" }).click();
    await expect(page.getByText("You are logged out")).toBeVisible();
  }
  await context?.close();
});

/** A GET on smith, forwarded to `host` when given. */
async function get(p: string, host?: Host): Promise<{ status: number; body: unknown }> {
  const q = host ? `${p.includes("?") ? "&" : "?"}node=${encodeURIComponent(nameOf(host))}` : "";
  const res = await page.request.get(`/api/v1${p}${q}`);
  return { status: res.status(), body: await res.json().catch(() => undefined) };
}

async function guestId(name: string): Promise<string> {
  const g = (await get("/cluster/guests")).body as { items: { id?: string; name: string; state: string }[] };
  const found = g.items.find((x) => x.name === name && x.state === "present");
  if (!found?.id) throw new Error(`STOP: ${name} is not in the cluster's inventory`);
  return found.id;
}

async function files(host: Host): Promise<BackupFile[]> {
  return ((await get("/backups", host)).body as { items: BackupFile[] }).items;
}
async function setAside(host: Host): Promise<SetAside[]> {
  return ((await get("/ha/set-aside", host)).body as { items: SetAside[] }).items;
}
async function replicas(host: Host): Promise<Replica[]> {
  return ((await get("/replicas", host)).body as { items: Replica[] }).items;
}

/** The guest's Skep-named files in its own folder, newest first. */
async function guestFiles(host: Host, id: string): Promise<BackupFile[]> {
  return (await files(host))
    .filter((f) => f.guest_id === id && f.path.startsWith(`${id}/`))
    .sort((a, b) => (b.created ?? "").localeCompare(a.created ?? ""));
}

/** The stop rule's report: change nothing more, record, and stop. */
async function stop(host: Host, why: string): Promise<never> {
  note(`STOP (${host}): ${why}`, "");
  try {
    note(`STOP: ls -laR /var/skep-backup on ${host}`, ssh(host, "sudo ls -laR /var/skep-backup"));
  } catch (e) {
    note("STOP: ls failed", String(e));
  }
  for (const h of Object.keys(HOSTS) as Host[]) {
    for (const p of ["/backups", "/ha/set-aside", "/replicas", "/health"]) {
      const r = await get(p, h);
      note(`STOP: GET ${p} of ${h}`, `HTTP ${r.status} ${JSON.stringify(r.body)}`);
    }
  }
  const since = Date.now() - 30 * 60_000;
  const t = (await get("/tasks?limit=200", host)).body as { items: TaskRow[] };
  note(`STOP: tasks of ${host}, last 30 minutes`, JSON.stringify(t.items.filter((x) => Date.parse(x.created_at) >= since)));
  throw new Error(`STOP: ${why}`);
}

/**
 * The stop rule for files: every backup file seen before is still listed,
 * but for the guests whose keep N ran in this case (`pruned`).
 */
async function checkFiles(pruned: string[] = []) {
  for (const host of ["smith", "langrishe"] as Host[]) {
    for (const f of await files(host)) if (f.backup_id && f.guest_id) seen.set(f.backup_id, f.guest_id);
  }
  const now = new Set([...(await files("smith")), ...(await files("langrishe"))].map((f) => f.backup_id));
  const gone = [...seen].filter(([b, g]) => !now.has(b) && !pruned.includes(g));
  if (gone.length > 0) await stop("langrishe", `backup files the case did not expect to go are gone: ${JSON.stringify(gone)}`);
  for (const [b] of [...seen]) if (!now.has(b)) seen.delete(b);
}

/** Waits for a task line inside `scope` to show `type` and to end; returns its text. */
async function followLine(scope: Locator, type: string, name: string, timeout = 5 * 60_000): Promise<string> {
  const line = scope.getByTestId("task-line").last();
  await expect(line).toContainText(type, { timeout: 60_000 });
  await expect(line).toContainText(new RegExp(ENDED.join("|")), { timeout });
  const text = await line.innerText();
  note(`${name}: task line`, text);
  return text;
}

/** Polls `host`'s tasks for one of `type` on `resource` that has ended. */
async function endedTask(host: Host, type: string, resource: string, after: number, timeout = 10 * 60_000): Promise<TaskRow | undefined> {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    const t = (await get("/tasks?limit=50", host)).body as { items: TaskRow[] };
    const hit = t.items.find((x) => x.type === type && x.resource_id === resource && Date.parse(x.created_at) >= after - 5_000);
    if (hit && ENDED.includes(hit.status)) return hit;
    await page.waitForTimeout(3_000);
  }
  return undefined;
}

async function openBackups(host: Host) {
  await page.goto(host === "smith" ? "/backups" : `/backups?node=${encodeURIComponent(nameOf(host))}`);
  await expect(page.getByRole("heading", { level: 1, name: /^Backups and replicas/ })).toBeVisible();
  await expect(page.getByTestId("dir-state")).toBeVisible();
}

async function typeName(dialog: Locator, text: string) {
  const field = dialog.getByTestId("typed-name");
  await field.fill("");
  if (text) await field.fill(text);
}

/** Deletes a guest from its page; the delete task, the list and the inventory (the stop rule of W4). */
async function deleteFromPage(host: Host, kind: "vm" | "container", id: string, name: string, label: string) {
  await expect(page.getByRole("button", { name: "Delete", exact: true })).toBeEnabled({ timeout: 2 * 60_000 });
  const at = Date.now();
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: kind === "vm" ? "Delete VM and disks" : "Delete jail and snapshots" })
    .click();
  const t = await endedTask(host, kind === "vm" ? "vm.delete" : "container.delete", id, at);
  let inInventory = true;
  for (let i = 0; i < 40 && inInventory; i++) {
    const g = (await get("/cluster/guests")).body as { items: { id?: string; name: string; state: string }[] };
    inInventory = g.items.some((x) => x.id === id || (x.name === name && x.state === "present"));
    if (inInventory) await page.waitForTimeout(3_000);
  }
  const list = (await get(kind === "vm" ? "/vms?limit=200" : "/containers?limit=200", host)).body as { items: { id: string }[] };
  const inList = list.items.some((x) => x.id === id);
  note(`${label} delete`, `task ${t ? `${t.id} ${t.status}` : "not ended"}; in ${host}'s list: ${inList}; in the inventory: ${inInventory}`);
  if (t?.status !== "succeeded" || inInventory || inList) {
    note(`${label} STOP: skep-cluster status on ${host}`, ssh(host, "sudo skep-cluster status"));
    throw new Error(`STOP: the delete of ${name} did not end in success or it is still listed`);
  }
  // Nothing of it is left in ZFS (read-only).
  const left = ssh(host, `zfs list -H -t all -o name | grep -F ${id} || true`).trim();
  note(`${label} datasets left with ${id}`, left || "(none)");
  if (left) await stop(host, `datasets of the deleted ${name} are left: ${left}`);
}

/** The UTC date of today and tomorrow on `host`, and its UTC hour. */
function hostDay(host: Host): { today: string; tomorrow: string; hour: number } {
  const [d, h] = ssh(host, "date -u +%Y-%m-%dT%H").trim().split("T");
  const t = new Date(`${d}T00:00:00Z`);
  t.setUTCDate(t.getUTCDate() + 1);
  return { today: d ?? "", tomorrow: t.toISOString().slice(0, 10), hour: Number(h) };
}

/** The daily backup as W3 expects it for the hour on `host`. */
async function expectDaily(host: Host, card: Locator, kind: "containers" | "vms", id: string, label: string) {
  const view = (await get(`/${kind}/${id}/backup-job`)).body as { daily_hour: number };
  const hh = String(view.daily_hour).padStart(2, "0");
  const day = hostDay(host);
  if (day.hour >= view.daily_hour) {
    await expect(card.getByTestId("last-daily")).toContainText(day.today, { timeout: 3 * 60_000 });
    await expect(card.getByTestId("last-daily")).toContainText("succeeded", { timeout: 3 * 60_000 });
    await expect(card.getByTestId("next-daily")).toContainText(`${day.tomorrow} ${hh}:00 UTC`, { timeout: 60_000 });
    note(`${label} daily`, `the hour on ${host} is ${day.hour} UTC, the daily hour ${hh}: today's daily backup ran`);
  } else {
    await expect(card.getByTestId("next-daily")).toContainText(`${day.today} ${hh}:00 UTC`);
    await expect(card.getByTestId("last-daily")).toHaveCount(0);
    note(`${label} daily`, `the hour on ${host} is ${day.hour} UTC, before the daily hour ${hh}: the next run is today, no daily backup yet`);
  }
  await expect(card.getByTestId("next-daily")).toContainText("your time");
  await said(page, `${label}-daily`, card);
  const v = (await get(`/${kind}/${id}/backup-job`)).body as { schedule: unknown; job: unknown };
  note(`${label} GET backup-job`, JSON.stringify(v));
}

let jailId = "";
let vmId = "";

// The two guests' IDs, from the inventory, before any case (W1 records them).
test.beforeEach(async () => {
  if (!jailId) jailId = await guestId(JAIL);
  if (!vmId) vmId = await guestId(VM);
});

test("W1: the page from the menu; langrishe selected: the directory in order, no file, no copy, no replica", async () => {
  note("W1 guests", `${JAIL} ${jailId}; ${VM} ${vmId}`);
  await page.goto(`/?node=${encodeURIComponent(nameOf("langrishe"))}`);
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Backups and replicas" }).click();
  await expect(page).toHaveURL((u) => u.pathname === "/backups" && u.searchParams.get("node") === nameOf("langrishe"));
  await expect(page.getByRole("heading", { level: 1, name: `Backups and replicas on ${nameOf("langrishe")}` })).toBeVisible();
  await expect(page.getByTestId("dir-state")).toContainText("is in order");
  await expect(page.getByTestId("no-files")).toBeVisible();
  await expect(page.getByTestId("no-setaside")).toBeVisible();
  await expect(page.getByTestId("no-replicas")).toBeVisible();
  await said(page, "W1-langrishe", page.locator("main"));
  const b = (await get("/backups", "langrishe")).body as { configured: boolean; directory?: { ok: boolean }; items: BackupFile[] };
  note("W1 GET /backups?node=langrishe", JSON.stringify(b));
  expect(b.configured).toBe(true);
  expect(b.directory?.ok).toBe(true);
  expect(b.items.filter((f) => f.guest_id)).toHaveLength(0);
  expect(await setAside("langrishe")).toHaveLength(0);
  expect(await replicas("langrishe")).toHaveLength(0);
  await checkFiles();
});

test("W2: replication of w4-j1 to star from its page; the first copy; replicate now; star's replica in use", async () => {
  test.setTimeout(15 * 60_000);
  await page.goto(`/containers/${jailId}`);
  await expect(page.getByTestId("guest-node")).toContainText(nameOf("langrishe"));
  const card = page.getByTestId("replication-card");
  await expect(card.getByTestId("not-replicated")).toBeVisible();
  await card.getByRole("button", { name: "Set up replication" }).click();
  const dialog = page.getByRole("dialog");
  const offered = await dialog.getByLabel("Target").locator("option").allInnerTexts();
  note("W2 targets offered", JSON.stringify(offered));
  expect(offered.some((o) => o.startsWith(nameOf("smith")))).toBe(true);
  expect(offered.some((o) => o.startsWith(nameOf("star")))).toBe(true);
  expect(offered.some((o) => o.startsWith(nameOf("langrishe")))).toBe(false);
  await dialog.getByLabel("Target").selectOption(nameOf("star"));
  await expect(dialog.getByLabel("Interval, in minutes")).toHaveValue("15");
  await dialog.getByRole("button", { name: "Save" }).click();
  expect(await followLine(card, "guest.replicate", "W2 first copy", 3 * 60_000)).toContain("succeeded");
  await expect(card.getByTestId("repl-target")).toContainText(nameOf("star"), { timeout: 60_000 });
  await expect(card.getByTestId("repl-interval")).toContainText("15 minutes");
  await expect(card.getByTestId("repl-ready")).toContainText("replica ready", { timeout: 60_000 });
  await expect(card.getByTestId("repl-accepted")).toBeVisible();
  await expect(card.getByTestId("repl-next")).toContainText("UTC");
  // The API's word is "increment" (internal/replication/proto.go), though
  // api/openapi.yaml documents "incremental": the check looks for the code's word.
  await expect(card.getByTestId("repl-next")).toContainText("increment");
  await said(page, "W2-set", card);
  const v = (await get(`/containers/${jailId}/replication`)).body as {
    setting: { target_name: string; interval_s: number };
    replica_ready: { ready: boolean };
    schedule: { next_mode: string };
  };
  note("W2 GET replication", JSON.stringify(v));
  expect(v.setting.target_name).toBe(nameOf("star"));
  expect(v.setting.interval_s).toBe(900);
  expect(v.replica_ready.ready).toBe(true);
  expect(v.schedule.next_mode).toBe("increment");

  await card.getByRole("button", { name: "Replicate now" }).click();
  expect(await followLine(card, "guest.replicate", "W2 replicate now")).toContain("succeeded");
  await expect(card.getByTestId("repl-last")).toContainText("increment", { timeout: 60_000 });
  const after = (await get(`/containers/${jailId}/replication`)).body as { schedule: { last_run: { mode: string; status: string } } };
  note("W2 GET replication after replicate now", JSON.stringify(after.schedule.last_run));
  expect(after.schedule.last_run).toMatchObject({ mode: "increment", status: "succeeded" });
  await said(page, "W2-now", card);

  await openBackups("star");
  const row = page.locator(`[data-testid="replica-row"][data-guest="${jailId}"]`);
  await expect(row).toHaveCount(1);
  await expect(row).toContainText(nameOf("langrishe"));
  await expect(row.getByTestId("replica-role")).toContainText("in use");
  await expect(row.getByRole("button", { name: "Discard" })).toHaveCount(0);
  await said(page, "W2-star-replicas", page.getByTestId("replicas-section"));
  const r = await replicas("star");
  note("W2 GET /replicas?node=star", JSON.stringify(r));
  expect(r.filter((x) => x.guest_id === jailId).map((x) => x.role)).toEqual(["target"]);
  await checkFiles();
});

test("W3: back up now and the daily job of w4-j1, keep 2", async () => {
  test.setTimeout(20 * 60_000);
  await page.goto(`/containers/${jailId}`);
  const card = page.getByTestId("backups-card");
  if (process.env.SKEP_LAB_W3_RESUME === "1") {
    // A run that stopped after the job was set goes on from there: the
    // first backup and the job are not done twice.
    await expect(card.getByTestId("job")).toContainText("newest 2", { timeout: 60_000 });
    note("W3 resumed", "the first backup and the job (keep 2) were done by the run before");
  } else {
    await expect(card.getByText("No daily backup")).toBeVisible();
    await card.getByRole("button", { name: "Back up now" }).click();
    await expect(card.getByTestId("keep-note")).toContainText("keep", { timeout: 60_000 });
    expect(await followLine(card, "guest.backup", "W3 first backup", 10 * 60_000)).toContain("succeeded");
    await said(page, "W3-first", card);

    await card.getByRole("button", { name: "Set daily backup" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByTestId("keep-sentence")).toContainText("never removed");
    await dialog.getByLabel("Keep N").fill("2");
    await dialog.getByRole("button", { name: "Save" }).click();
    await expect(card.getByTestId("job")).toContainText("newest 2", { timeout: 60_000 });
  }
  await expectDaily("langrishe", card, "containers", jailId, "W3");

  for (const n of [2, 3]) {
    await expect(card.getByRole("button", { name: "Back up now" })).toBeEnabled({ timeout: 10 * 60_000 });
    await card.getByRole("button", { name: "Back up now" }).click();
    expect(await followLine(card, "guest.backup", `W3 backup ${n}`, 10 * 60_000)).toContain("succeeded");
  }
  await expect(card.getByTestId("keep-done")).toContainText("Keep 2: removed", { timeout: 60_000 });
  await said(page, "W3-keep", card);
  const mine = await guestFiles("langrishe", jailId);
  note("W3 the guest's files on langrishe", JSON.stringify(mine.map((f) => f.path)));
  expect(mine).toHaveLength(2);
  await checkFiles([jailId]);
});

test("W4: restore w4-j1 as w4-j1-new on langrishe, then delete it from its page", async () => {
  test.setTimeout(25 * 60_000);
  const newest = (await guestFiles("langrishe", jailId))[0];
  if (!newest?.backup_id) throw new Error("STOP: no backup of w4-j1 on langrishe");
  await openBackups("langrishe");
  const row = page.locator(`[data-testid="file-row"][data-backup="${newest.backup_id}"]`);
  await row.getByRole("button", { name: "Restore as new" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByTestId("restore-node")).toContainText(nameOf("langrishe"));
  await dialog.getByLabel("Name").fill(JAIL_NEW);
  await said(page, "W4-dialog", dialog);
  await dialog.getByRole("button", { name: "Restore", exact: true }).click();
  const task = page.getByTestId("restore-task");
  expect(await followLine(task, "guest.restore", "W4 restore", 15 * 60_000)).toContain("succeeded");
  const link = page.getByTestId("restored-guest").getByRole("link", { name: JAIL_NEW });
  await expect(link).toBeVisible({ timeout: 60_000 });
  await said(page, "W4-restored", task);
  await link.click();
  await expect(page.getByRole("heading", { name: JAIL_NEW })).toBeVisible();
  await expect(page.getByTestId("guest-node")).toContainText(nameOf("langrishe"));
  const newId = new URL(page.url()).pathname.split("/").pop() ?? "";
  const list = (await get("/containers?limit=200", "langrishe")).body as { items: { id: string; name: string }[] };
  note("W4 langrishe's containers", JSON.stringify(list.items.map((c) => c.name)));
  expect(list.items.map((c) => c.name)).toEqual(expect.arrayContaining([JAIL, JAIL_NEW]));
  await deleteFromPage("langrishe", "container", newId, JAIL_NEW, "W4");
  await checkFiles();
});

test("W5: restore over w4-j1: refused while running, then twice after a stop; the next copy full", async () => {
  test.setTimeout(30 * 60_000);
  // w4-j1 runs (case C started it); started from its page if not.
  await page.goto(`/containers/${jailId}`);
  const j = (await get(`/containers/${jailId}`)).body as { state: string };
  if (j.state !== "running") {
    await page.getByRole("button", { name: "Start", exact: true }).click();
    expect(await followLine(page.locator("main"), "container.start", "W5 start")).toContain("succeeded");
  }
  const newest = (await guestFiles("langrishe", jailId))[0];
  if (!newest?.backup_id) throw new Error("STOP: no backup of w4-j1 on langrishe");
  const overFrom = async (label: string) => {
    await openBackups("langrishe");
    const row = page.locator(`[data-testid="file-row"][data-backup="${newest.backup_id}"]`);
    await row.getByRole("button", { name: "Restore over" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByTestId("over-facts")).toContainText("must be stopped");
    await typeName(dialog, "w4-j2");
    await expect(dialog.getByRole("button", { name: /^Restore over/ })).toBeDisabled();
    await typeName(dialog, JAIL);
    await expect(dialog.getByRole("button", { name: /^Restore over/ })).toBeEnabled();
    await said(page, `${label}-dialog`, dialog);
    await dialog.getByRole("button", { name: /^Restore over/ }).click();
  };

  await overFrom("W5-running");
  const files = page.getByTestId("files-section");
  await expect(files).toContainText("must be stopped", { timeout: 60_000 });
  await said(page, "W5-refused", files);
  expect(await setAside("langrishe")).toHaveLength(0);
  await expect(page.getByTestId("no-setaside")).toBeVisible();

  await page.goto(`/containers/${jailId}`);
  await page.getByRole("button", { name: "Stop", exact: true }).click();
  expect(await followLine(page.locator("main"), "container.stop", "W5 stop")).toContain("succeeded");

  await overFrom("W5-over-1");
  expect(await followLine(page.getByTestId("restore-task"), "guest.restore", "W5 over 1", 15 * 60_000)).toContain("succeeded");
  await expect(page.locator('[data-testid="setaside-row"]')).toHaveCount(1, { timeout: 60_000 });
  const row1 = page.locator('[data-testid="setaside-row"]').first();
  await expect(row1).toContainText("restore over the original");
  await expect(row1).toContainText(newest.backup_id);
  await said(page, "W5-setaside-1", page.getByTestId("setaside-section"));
  const s1 = await setAside("langrishe");
  note("W5 GET /ha/set-aside?node=langrishe", JSON.stringify(s1));
  expect(s1).toHaveLength(1);
  expect(s1[0]).toMatchObject({ guest_id: jailId, reason: "restore", backup_id: newest.backup_id });

  await page.goto(`/containers/${jailId}`);
  const card = page.getByTestId("replication-card");
  await expect(card.getByTestId("repl-next")).toContainText("full", { timeout: 60_000 });
  await said(page, "W5-next-full", card);
  await card.getByRole("button", { name: "Replicate now" }).click();
  expect(await followLine(card, "guest.replicate", "W5 replicate now", 10 * 60_000)).toContain("succeeded");
  const r = (await get(`/containers/${jailId}/replication`)).body as { schedule: { last_run: { mode: string; status: string } } };
  note("W5 GET replication after the copy", JSON.stringify(r.schedule.last_run));
  expect(r.schedule.last_run).toMatchObject({ mode: "full", status: "succeeded" });

  await overFrom("W5-over-2");
  expect(await followLine(page.getByTestId("restore-task"), "guest.restore", "W5 over 2", 15 * 60_000)).toContain("succeeded");
  await expect(page.locator('[data-testid="setaside-row"]')).toHaveCount(2, { timeout: 60_000 });
  const s2 = await setAside("langrishe");
  note("W5 GET /ha/set-aside?node=langrishe", JSON.stringify(s2));
  expect(s2).toHaveLength(2);
  await said(page, "W5-setaside-2", page.getByTestId("setaside-section"));
  await checkFiles();
});

test("W6: discard the older set-aside copy on langrishe, only that one", async () => {
  test.setTimeout(10 * 60_000);
  const before = (await setAside("langrishe")).sort((a, b) => a.set_aside_at.localeCompare(b.set_aside_at));
  expect(before).toHaveLength(2);
  const [older, newer] = before as [SetAside, SetAside];
  note("W6 the copy discarded", JSON.stringify(older));
  await openBackups("langrishe");
  await page.locator(`[data-testid="setaside-row"][data-id="${older.id}"]`).getByRole("button", { name: "Discard" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByTestId("discard-facts")).toContainText(older.dataset);
  await typeName(dialog, "W4-J1");
  await expect(dialog.getByRole("button", { name: /Discard the copy/ })).toBeDisabled();
  await typeName(dialog, JAIL);
  await said(page, "W6-dialog", dialog);
  await dialog.getByRole("button", { name: /Discard the copy/ }).click();
  expect(await followLine(page.getByTestId("setaside-section"), "guest.set_aside.discard", "W6 discard")).toContain("succeeded");
  await expect(page.locator('[data-testid="setaside-row"]')).toHaveCount(1, { timeout: 60_000 });
  await said(page, "W6-left", page.getByTestId("setaside-section"));
  const after = await setAside("langrishe");
  note("W6 GET /ha/set-aside?node=langrishe", JSON.stringify(after));
  if (after.length !== 1 || after[0]?.id !== newer.id) await stop("langrishe", "a set-aside copy other than the one named was destroyed, or none was");
  await checkFiles();
});

test("W7: w4-v1's cards, a backup, the daily job keep 1, restore as w4-v1-new in tank and its delete", async () => {
  test.setTimeout(30 * 60_000);
  await page.goto(`/vms/${vmId}`);
  await expect(page.getByTestId("replication-card").getByTestId("not-replicated")).toBeVisible();
  const card = page.getByTestId("backups-card");
  await expect(card.getByText("No daily backup")).toBeVisible();
  await card.getByRole("button", { name: "Back up now" }).click();
  expect(await followLine(card, "guest.backup", "W7 backup", 10 * 60_000)).toContain("succeeded");
  await card.getByRole("button", { name: "Set daily backup" }).click();
  const jobDialog = page.getByRole("dialog");
  await jobDialog.getByLabel("Keep N").fill("1");
  await jobDialog.getByRole("button", { name: "Save" }).click();
  await expect(card.getByTestId("job")).toContainText("newest 1", { timeout: 60_000 });
  await expectDaily("smith", card, "vms", vmId, "W7");
  // The daily backup may have run (and keep 1 removed the older file).
  await page.waitForTimeout(5_000);

  const newest = (await guestFiles("smith", vmId))[0];
  if (!newest?.backup_id) throw new Error("STOP: no backup of w4-v1 on smith");
  await openBackups("smith");
  await page.locator(`[data-testid="file-row"][data-backup="${newest.backup_id}"]`).getByRole("button", { name: "Restore as new" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByTestId("restore-node")).toContainText(nameOf("smith"));
  await dialog.getByLabel("Name").fill(VM_NEW);
  await dialog.getByLabel("Pool").selectOption("tank");
  await said(page, "W7-dialog", dialog);
  await dialog.getByRole("button", { name: "Restore", exact: true }).click();
  const task = page.getByTestId("restore-task");
  expect(await followLine(task, "guest.restore", "W7 restore", 15 * 60_000)).toContain("succeeded");
  const link = page.getByTestId("restored-guest").getByRole("link", { name: VM_NEW });
  await expect(link).toBeVisible({ timeout: 60_000 });
  await said(page, "W7-restored", task);
  await link.click();
  await expect(page.getByRole("heading", { name: VM_NEW })).toBeVisible();
  const newId = new URL(page.url()).pathname.split("/").pop() ?? "";
  await deleteFromPage("smith", "vm", newId, VM_NEW, "W7");
  await checkFiles([vmId]);
});

test("W8: replication off with star's skep-api stopped leaves the replica; its discard on star; replication set again", async () => {
  test.setTimeout(20 * 60_000);
  apiStopped = true;
  note("W8 stop skep_api on star", ssh("star", "sudo timeout -f 120 service skep_api stop"));
  await page.goto(`/containers/${jailId}`);
  const card = page.getByTestId("replication-card");
  await card.getByRole("button", { name: "Turn off" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(`The replica on ${nameOf("star")} is discarded`);
  await dialog.getByRole("checkbox").check();
  await dialog.getByRole("button", { name: "Turn off" }).click();
  const left = card.getByTestId("replica-left");
  await expect(left).toContainText(`The copy on ${nameOf("star")} was left there`, { timeout: 2 * 60_000 });
  await expect(left.getByTestId("replica-left-link")).toHaveAttribute("href", `/backups?node=${encodeURIComponent(nameOf("star"))}`);
  await expect(card.getByTestId("not-replicated")).toBeVisible({ timeout: 60_000 });
  await said(page, "W8-left", card);
  const v = (await get(`/containers/${jailId}/replication`)).body as { setting: unknown };
  note("W8 GET replication", JSON.stringify(v));
  expect(v.setting).toBeNull();

  note("W8 start skep_api on star", ssh("star", "sudo timeout -f 120 service skep_api start"));
  apiStopped = false;
  const startedAt = Date.now();
  let back = false;
  while (Date.now() - startedAt < 2 * 60_000) {
    if ((await get("/system", "star")).status === 200) {
      back = true;
      break;
    }
    await page.waitForTimeout(3_000);
  }
  if (!back) {
    note("W8 STOP: skep_api status on star", ssh("star", "sudo service skep_api status"));
    note("W8 STOP: the last 40 lines of skep-api's log on star", ssh("star", "sudo grep skep-api /var/log/daemon.log | tail -40"));
    throw new Error("STOP: star's skep-api does not answer within 2 minutes of the start");
  }
  note("W8 star answered", `${Math.round((Date.now() - startedAt) / 1000)} s after the start`);

  await left.getByTestId("replica-left-link").click();
  await expect(page).toHaveURL((u) => u.pathname === "/backups" && u.searchParams.get("node") === nameOf("star"));
  const row = page.locator(`[data-testid="replica-row"][data-guest="${jailId}"]`);
  await expect(row.getByTestId("replica-role")).toContainText("left over", { timeout: 60_000 });
  const r0 = await replicas("star");
  note("W8 GET /replicas?node=star", JSON.stringify(r0));
  expect(r0.map((x) => `${x.guest_id} ${x.role}`)).toEqual([`${jailId} left_over`]);
  await row.getByRole("button", { name: "Discard" }).click();
  const d = page.getByRole("dialog");
  await expect(d.getByTestId("discard-facts")).toContainText("only copy of a guest that is gone");
  await typeName(d, `${JAIL} `);
  await expect(d.getByRole("button", { name: /Discard the replica/ })).toBeDisabled();
  await typeName(d, JAIL);
  await said(page, "W8-dialog", d);
  await d.getByRole("button", { name: /Discard the replica/ }).click();
  expect(await followLine(page.getByTestId("replicas-section"), "replica", "W8 discard")).toContain("succeeded");
  await expect(page.getByTestId("no-replicas")).toBeVisible({ timeout: 60_000 });
  await said(page, "W8-discarded", page.getByTestId("replicas-section"));
  expect(await replicas("star")).toHaveLength(0);

  await page.goto(`/containers/${jailId}`);
  await card.getByRole("button", { name: "Set up replication" }).click();
  const again = page.getByRole("dialog");
  await again.getByLabel("Target").selectOption(nameOf("star"));
  await again.getByRole("button", { name: "Save" }).click();
  expect(await followLine(card, "guest.replicate", "W8 first copy again", 10 * 60_000)).toContain("succeeded");
  const after = (await get(`/containers/${jailId}/replication`)).body as {
    setting: { interval_s: number };
    replica_ready: { ready: boolean };
    schedule: { last_run: { mode: string; status: string } };
  };
  note("W8 GET replication, set again", JSON.stringify(after));
  expect(after.setting.interval_s).toBe(900);
  expect(after.schedule.last_run).toMatchObject({ mode: "full", status: "succeeded" });
  await checkFiles();
});

test("W9: the health notice: set_aside on langrishe, none on smith", async () => {
  await openBackups("langrishe");
  const notice = page.getByTestId("health-notice");
  await expect(notice.locator('[data-check="set_aside"]')).toBeVisible({ timeout: 2 * 60_000 });
  await said(page, "W9-langrishe", notice);
  const sys = (await get("/system", "langrishe")).body as { health: { checks: Record<string, { status: string; error?: string }> } };
  note("W9 GET /system?node=langrishe set_aside", JSON.stringify(sys.health.checks.set_aside));
  expect(sys.health.checks.set_aside?.status).not.toBe("ok");
  await expect(notice).toContainText(sys.health.checks.set_aside?.error ?? "set_aside");
  await openBackups("smith");
  await expect(page.getByTestId("health-notice")).toHaveCount(0);
  await shot(page, "W9-smith");
});
