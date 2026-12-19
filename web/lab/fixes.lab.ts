import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { expect, test, type BrowserContext, type Locator, type Page } from "@playwright/test";

// The lab check of step 9a-4's review fixes (ADR 0014 amendment 8,
// "The review's fixes"), cases X1 to X3, against the three-node lab
// cluster, from merrick, logged in to smith once; see README.md. Each case
// is a single pass and stops at the first unexpected answer. The password
// is read from SKEP_LAB_PASSWORD_FILE by the test itself: never printed,
// logged, written to a file or put on a command line; no cookie or storage
// state is saved.
//
// It needs what backup.lab.ts leaves: the jail w4-j1 on langrishe
// (stopped, replicated to star every 15 minutes, a daily job keep 2, one
// set-aside copy) and the VM w4-v1 on smith (a daily job keep 1).
//
// What it changes: "Replicate now" on w4-j1's page, once (X1). Everything
// else is read. Run it only when that is approved. Over ssh it only reads.

const HOSTS = { smith: "10.79.20.81", langrishe: "10.79.20.82", star: "10.79.20.83" } as const;
type Host = keyof typeof HOSTS;
const OUT = process.env.SKEP_LAB_OUT ?? "";
const CREDS = process.env.SKEP_LAB_PASSWORD_FILE || path.join(os.homedir(), "skep-lab-creds", "smith-admin");
const USER = "admin";
const JAIL = "w4-j1";
const VM = "w4-v1";
const ENDED = ["succeeded", "failed", "cancelled", "interrupted"];

function password(): string {
  return fs.readFileSync(CREDS, "utf8").replace(/\r?\n$/, "");
}

/** One command line on `host`, read-only here; given as the one string its shell reads. */
function ssh(host: Host, command: string, timeoutMs = 120_000): string {
  return execFileSync("ssh", ["-o", "BatchMode=yes", "-o", "ConnectTimeout=10", `aba@${HOSTS[host]}`, command], {
    encoding: "utf8",
    timeout: timeoutMs,
  });
}

function note(name: string, text: string) {
  fs.appendFileSync(path.join(OUT, "lab-notes.txt"), `== ${new Date().toISOString()} ${name}\n${text.trimEnd()}\n\n`);
}

async function said(page: Page, name: string, el: Locator) {
  note(`${name}: the page`, await el.innerText());
  await page.screenshot({ path: path.join(OUT, `${name}.png`), fullPage: true });
}

interface Member {
  id: string;
  name: string;
}
interface Held {
  backups: string[];
  setAside: string[];
  replicas: string[];
}

let context: BrowserContext;
let page: Page;
let members: Member[] = [];
const nameOf = (host: Host) => members.find((m) => m.name === host || m.name.startsWith(`${host}.`))?.name ?? host;
// What the cluster holds before the cases: no case may lose any of it.
let before: Held | undefined;

const consoleLines: string[] = [];
const failedRequests: string[] = [];
const metricsAnswers: string[] = [];

test.describe.configure({ mode: "serial" });
test.skip(OUT === "" || !fs.existsSync(CREDS), "the lab check needs SKEP_LAB_OUT and the lab password file");

test.beforeAll(async ({ browser }) => {
  context = await browser.newContext();
  page = await context.newPage();
  page.on("console", (m) => consoleLines.push(`${m.type()}: ${m.text()}`));
  page.on("requestfailed", (r) => failedRequests.push(`${r.method()} ${r.url()}: ${r.failure()?.errorText ?? "?"}`));
  page.on("response", (r) => {
    if (r.url().includes("/api/v1/metrics")) {
      metricsAnswers.push(`${r.request().method()} ${r.url()}: ${r.status()} ${r.headers()["content-length"] ?? "-"} bytes`);
    }
  });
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
  before = await held();
  note("held before the cases", JSON.stringify(before));
});

test.afterAll(async () => {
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

/** Every backup file, set-aside copy and replica of the three nodes. */
async function held(): Promise<Held> {
  const h: Held = { backups: [], setAside: [], replicas: [] };
  for (const host of Object.keys(HOSTS) as Host[]) {
    const b = (await get("/backups", host)).body as { items: { backup_id?: string; path: string }[] };
    h.backups.push(...b.items.map((f) => `${host} ${f.backup_id ?? f.path}`));
    const s = (await get("/ha/set-aside", host)).body as { items: { id: string }[] };
    h.setAside.push(...s.items.map((x) => `${host} ${x.id}`));
    const r = (await get("/replicas", host)).body as { items: { guest_id: string }[] };
    h.replicas.push(...r.items.map((x) => `${host} ${x.guest_id}`));
  }
  return h;
}

/** The stop rule: nothing held before is gone, and no set-aside copy or replica was added. */
async function checkHeld(label: string) {
  const now = await held();
  const lost = [
    ...(before?.backups ?? []).filter((x) => !now.backups.includes(x)),
    ...(before?.setAside ?? []).filter((x) => !now.setAside.includes(x)),
    ...(before?.replicas ?? []).filter((x) => !now.replicas.includes(x)),
  ];
  const added = [...now.setAside.filter((x) => !before?.setAside.includes(x)), ...now.replicas.filter((x) => !before?.replicas.includes(x))];
  note(`${label} held`, JSON.stringify({ now, lost, added }));
  if (lost.length > 0 || added.length > 0) {
    for (const host of ["smith", "langrishe"] as Host[]) note(`STOP: ls -laR /var/skep-backup on ${host}`, ssh(host, "sudo ls -laR /var/skep-backup"));
    for (const host of Object.keys(HOSTS) as Host[]) note(`STOP: health of ${host}`, JSON.stringify((await get("/health", host)).body));
    throw new Error(`STOP: ${label}: lost ${JSON.stringify(lost)}, added ${JSON.stringify(added)}`);
  }
}

/** Waits for a task line inside `scope` to show `type` and to end; returns its text. */
async function followLine(scope: Locator, type: string, name: string, timeout: number): Promise<string> {
  const line = scope.getByTestId("task-line").last();
  await expect(line).toContainText(type, { timeout: 60_000 });
  await expect(line).toContainText(new RegExp(ENDED.join("|")), { timeout });
  const text = await line.innerText();
  note(`${name}: task line`, text);
  return text;
}

async function openBackups(host: Host) {
  await page.goto(host === "smith" ? "/backups" : `/backups?node=${encodeURIComponent(nameOf(host))}`);
  await expect(page.getByRole("heading", { level: 1, name: /^Backups and replicas/ })).toBeVisible();
  await expect(page.getByTestId("dir-state")).toBeVisible();
}

/** The text of a fact (a <dt> label and its <dd>) inside `scope`. */
function fact(scope: Locator, label: string): Locator {
  return scope.locator(`xpath=.//dt[normalize-space(.)="${label}"]/following-sibling::dd[1]`).first();
}

let jailId = "";
let vmId = "";

test.beforeEach(async () => {
  if (!jailId) jailId = await guestId(JAIL);
  if (!vmId) vmId = await guestId(VM);
});

test("X1: replicate now on w4-j1's page; the mode word; star's replica in use", async () => {
  test.setTimeout(12 * 60_000);
  note("X1 guests", `${JAIL} ${jailId}; ${VM} ${vmId}`);
  await page.goto(`/containers/${jailId}`);
  await expect(page.getByTestId("guest-node")).toContainText(nameOf("langrishe"));
  const card = page.getByTestId("replication-card");
  await expect(card.getByTestId("repl-target")).toContainText(nameOf("star"));
  await expect(card.getByTestId("repl-interval")).toContainText("15 minutes");
  await expect(card.getByTestId("repl-ready")).toContainText("replica ready");
  const now = card.getByRole("button", { name: "Replicate now" });
  // A scheduled copy that runs now disables the button: wait for it to end.
  await expect(now).toBeEnabled({ timeout: 3 * 60_000 });
  await expect(card.getByTestId("repl-next")).toContainText("(an incremental copy)");
  await said(page, "X1-before", card);
  const v0 = (await get(`/containers/${jailId}/replication`)).body as { schedule: { next_mode: string } };
  note("X1 GET replication before", JSON.stringify(v0));
  expect(v0.schedule.next_mode).toBe("increment");

  const at = Date.now();
  await now.click();
  expect(await followLine(card, "guest.replicate", "X1 replicate now", 3 * 60_000)).toContain("succeeded");
  const last = card.getByTestId("repl-last");
  await expect(last).toContainText("incremental copy", { timeout: 60_000 });
  await expect(last).toContainText("succeeded");
  const lastText = await last.innerText();
  expect(lastText).not.toContain(" ,");
  await said(page, "X1-after", card);
  const v1 = (await get(`/containers/${jailId}/replication`)).body as {
    schedule: { last_run: { task_id: string; mode: string; status: string; started_at: string } };
  };
  note("X1 GET replication after", JSON.stringify(v1));
  expect(v1.schedule.last_run).toMatchObject({ mode: "increment", status: "succeeded" });
  expect(Date.parse(v1.schedule.last_run.started_at)).toBeGreaterThanOrEqual(at - 5_000);

  await openBackups("star");
  const row = page.locator(`[data-testid="replica-row"][data-guest="${jailId}"]`);
  await expect(row).toHaveCount(1);
  await expect(row).toContainText(nameOf("langrishe"));
  await expect(row.getByTestId("replica-role")).toContainText("in use");
  await expect(row.getByRole("button", { name: "Discard" })).toHaveCount(0);
  await said(page, "X1-star-replicas", page.getByTestId("replicas-section"));
  const r = ((await get("/replicas", "star")).body as { items: { guest_id: string; role: string }[] }).items;
  note("X1 GET /replicas?node=star", JSON.stringify(r));
  expect(r.filter((x) => x.guest_id === jailId).map((x) => x.role)).toEqual(["target"]);
  await checkHeld("X1");
});

test("X2: the texts: keep 1 and 2, the directory line, the notice, one line per name, the empty list, the template", async () => {
  test.setTimeout(10 * 60_000);
  await page.goto(`/vms/${vmId}`);
  const vmJob = page.getByTestId("backups-card").getByTestId("job");
  await expect(vmJob).toContainText("newest 1 backup file");
  await expect(vmJob).not.toContainText("1 backup files");
  await said(page, "X2-vm-backups", page.getByTestId("backups-card"));
  note("X2 GET vm backup-job", JSON.stringify((await get(`/vms/${vmId}/backup-job`)).body));

  await page.goto(`/containers/${jailId}`);
  await expect(page.getByTestId("backups-card").getByTestId("job")).toContainText("newest 2 backup files");
  const template = fact(page.locator("main"), "Template");
  await expect(template).toContainText("none");
  await said(page, "X2-jail", page.locator("main"));
  const j = (await get(`/containers/${jailId}`)).body as { template_name: string };
  note("X2 GET container template_name", JSON.stringify(j.template_name));
  expect(j.template_name).toBe("");

  await openBackups("langrishe");
  const dir = page.getByTestId("dir-state");
  await expect(dir).toContainText("is in order");
  await expect(dir).toContainText("Checked");
  expect(await dir.innerText()).not.toContain("))");
  const notice = page.getByTestId("health-notice");
  await expect(notice).toContainText("Set-aside copies", { timeout: 2 * 60_000 });
  const words = await notice.innerText();
  expect(words).not.toContain("set_aside:");
  expect(words).toMatch(/\d{4}-\d\d-\d\d \d\d:\d\d UTC/);
  expect(words).not.toMatch(/\d{4}-\d\d-\d\dT\d\d:\d\d(:\d\d)?Z/);
  const sys = (await get("/system", "langrishe")).body as { health: { checks: Record<string, { status: string; error?: string }> } };
  note("X2 GET /system?node=langrishe set_aside", JSON.stringify(sys.health.checks.set_aside));
  expect(sys.health.checks.set_aside?.status).not.toBe("ok");
  await expect(notice).toContainText(`Set-aside copies: ${sys.health.checks.set_aside?.error ?? ""}`);
  const nameCell = page.getByTestId("setaside-row").first().getByTestId("guest-cell-name");
  const lines = await nameCell.evaluate((el) => {
    const lh = parseFloat(getComputedStyle(el).lineHeight) || 20;
    return { height: el.getBoundingClientRect().height, lineHeight: lh, rects: el.getClientRects().length };
  });
  note("X2 the set-aside row's name", JSON.stringify(lines));
  expect(lines.height).toBeLessThan(lines.lineHeight * 1.5);
  await said(page, "X2-langrishe", page.locator("main"));

  await openBackups("smith");
  await expect(page.getByTestId("health-notice")).toHaveCount(0);
  await said(page, "X2-smith", page.locator("main"));

  await page.goto("/containers");
  await expect(page.getByText(`No containers on ${nameOf("smith")}`)).toBeVisible();
  await said(page, "X2-containers-smith", page.locator("main"));
  await checkHeld("X2");
});

test("X3: the Usage card of w4-j1, opened on smith", async () => {
  consoleLines.length = 0;
  failedRequests.length = 0;
  metricsAnswers.length = 0;
  await page.goto(`/containers/${jailId}`);
  await expect(page.getByTestId("guest-node")).toContainText(nameOf("langrishe"));
  const usage = page.getByTestId("usage");
  // The card has read once: a value, a note or an error.
  await expect(usage).toContainText(/Disk referenced|no values|cannot be reached|could not be read|refused|not available/i, { timeout: 60_000 });
  await page.waitForTimeout(12_000); // one more read (every 10 s)
  const text = await usage.innerText();
  await said(page, "X3-usage", usage);
  note("X3 console", consoleLines.join("\n") || "(none)");
  note("X3 failed requests", failedRequests.join("\n") || "(none)");
  note("X3 metrics answers", metricsAnswers.join("\n") || "(none)");
  const m = await get("/metrics", "langrishe");
  const entry = (m.body as { containers?: { id: string }[] } | undefined)?.containers?.find((x) => x.id === jailId);
  note("X3 GET /metrics?node=langrishe from the test", `HTTP ${m.status} ${JSON.stringify(entry)}`);
  expect(text).not.toContain("cannot be reached");
  expect(text).toContain("Disk referenced");
  expect(metricsAnswers.some((a) => / 200 /.test(a))).toBe(true);
});
