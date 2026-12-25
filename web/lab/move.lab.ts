import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { expect, test, type BrowserContext, type Locator, type Page } from "@playwright/test";

// A planned move in the web interface (ADR 0014 amendment 11), cases W1 to
// W6, against the three-node lab cluster, from merrick, logged in to smith
// once; see README.md. Each case is a single pass and stops at the first
// unexpected answer. What the page says is read on the page, and the same
// fact once more from the API. The password is read from
// SKEP_LAB_PASSWORD_FILE by the test itself: never printed, logged, written
// to a file or put on a command line; no cookie or storage state is saved.
//
// It moves guests, makes one snapshot that a move destroys, and creates one
// empty file inside the jail, at which the jail's own stop writes new data
// (README.md). Run it only when that is approved.

const HOSTS = { smith: "10.79.20.81", langrishe: "10.79.20.82", star: "10.79.20.83" } as const;
type Host = keyof typeof HOSTS;
const POOL: Record<Host, string> = { smith: "tank", langrishe: "zroot", star: "zroot" };
const OUT = process.env.SKEP_LAB_OUT ?? "";
const CREDS = process.env.SKEP_LAB_PASSWORD_FILE || path.join(os.homedir(), "skep-lab-creds", "smith-admin");
/** skepctl, already logged in to langrishe (W6). */
const SKEPCTL = process.env.SKEP_LAB_SKEPCTL ?? "";
const USER = "admin";
const JAIL = "mb-j1";
const VM = "mb-v1";
const REASON = "The guest is moving";

function password(): string {
  return fs.readFileSync(CREDS, "utf8").replace(/\r?\n$/, "");
}

function ssh(host: Host, command: string, timeoutMs = 120_000): string {
  return execFileSync("ssh", ["-o", "BatchMode=yes", "-o", "ConnectTimeout=10", `aba@${HOSTS[host]}`, command], {
    encoding: "utf8",
    timeout: timeoutMs,
  });
}

function note(name: string, text: string) {
  fs.appendFileSync(path.join(OUT, "lab-notes.txt"), `== ${new Date().toISOString()} ${name}\n${text.trimEnd()}\n\n`);
}

const shot = (name: string) => page.screenshot({ path: path.join(OUT, `${name}.png`), fullPage: true });

async function said(name: string, el: Locator) {
  note(`${name}: the page`, await el.innerText());
  await shot(name);
}

interface Member {
  id: string;
  name: string;
}
interface MoveView {
  moving: boolean;
  activation_pending: boolean;
  step?: string;
  last_move: { move_id: string; from: string; to: string; result: string; detail?: string } | null;
}

let context: BrowserContext;
let page: Page;
let members: Member[] = [];
/** Guest routes the browser asked with a node parameter: none is right. */
const withNode: string[] = [];
const nameOf = (host: Host) => members.find((m) => m.name === host || m.name.startsWith(`${host}.`))?.name ?? host;
const idOf = (host: Host) => members.find((m) => m.name === nameOf(host))?.id ?? "";

test.describe.configure({ mode: "serial" });
test.skip(OUT === "" || !fs.existsSync(CREDS), "the lab check needs SKEP_LAB_OUT and the lab password file");

test.beforeAll(async ({ browser }) => {
  context = await browser.newContext();
  page = await context.newPage();
  page.on("request", (r) => {
    const u = new URL(r.url());
    if (/^\/api\/v1\/(vms|containers)\/[^/]+/.test(u.pathname) && u.searchParams.has("node")) withNode.push(`${r.method()} ${u.pathname}${u.search}`);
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
  const c = (await get("/cluster")) as { members: Member[]; feature_level: number };
  members = c.members;
  expect(c.feature_level).toBe(2);
});

test.afterAll(async () => {
  note("guest routes asked with node", JSON.stringify(withNode));
  if (page) {
    await page.goto("/");
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Log out" }).click();
    await expect(page.getByText("You are logged out")).toBeVisible();
  }
  await context?.close();
});

async function get(p: string): Promise<unknown> {
  const res = await page.request.get(`/api/v1${p}`);
  expect(res.status(), `GET ${p}`).toBe(200);
  return res.json();
}

async function guest(name: string): Promise<{ id: string; owner: string; route: string; page: string }> {
  const g = (await get("/cluster/guests")) as { items: { id?: string; name: string; kind: string; owner: { node_name: string } }[] };
  const found = g.items.find((x) => x.name === name);
  if (!found?.id) throw new Error(`STOP: ${name} is not in the cluster's inventory`);
  const base = found.kind === "vm" ? "/vms" : "/containers";
  return { id: found.id, owner: found.owner.node_name, route: `${base}/${found.id}`, page: `${base}/${found.id}` };
}

const card = () => page.getByTestId("move-card");
const moveButton = (to: Host) => card().getByRole("button", { name: `Move to ${nameOf(to)}` });

async function open(name: string) {
  const g = await guest(name);
  await page.goto(g.page);
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
  await expect(card()).toBeVisible();
  return g;
}

/**
 * Records, inside the page, each step the notice marks and what the page
 * shows with it. It lives in the page's own window: that it is still there
 * after the move shows that the page was not reloaded.
 */
async function record() {
  await page.evaluate(() => {
    const w = window as unknown as { labSteps: string[]; labListed: string[]; labReplica: string[] };
    w.labReplica = [];
    w.labSteps = [];
    w.labListed = [];
    window.setInterval(() => {
      const ready = document.querySelector('[data-testid="move-replica"]')?.textContent;
      if (ready && w.labReplica.at(-1) !== ready) w.labReplica.push(ready);
      const n = document.querySelector('[data-testid="move-progress"]');
      if (!n) return;
      const at = n.querySelector('[aria-current="step"]')?.getAttribute("data-step") ?? (n.querySelector('[data-testid="move-aborting"]') ? "aborting" : "none");
      if (w.labSteps.at(-1) !== at) w.labSteps.push(at);
      if (w.labListed.length === 0) w.labListed = Array.from(n.querySelectorAll("[data-step]")).map((x) => x.getAttribute("data-step") ?? "");
    }, 100);
  });
}
async function recorded(): Promise<{ steps: string[]; listed: string[]; replica: string[] }> {
  const r = await page.evaluate(() => {
    const w = window as unknown as { labSteps?: string[]; labListed?: string[]; labReplica?: string[] };
    return { steps: w.labSteps, listed: w.labListed, replica: w.labReplica };
  });
  expect(r.steps, "the page was not reloaded").toBeDefined();
  return { steps: r.steps ?? [], listed: r.listed ?? [], replica: r.replica ?? [] };
}

/** The page's step, waited for. */
const atStep = (step: string, timeout: number) => expect(page.locator(`[data-testid="move-steps"] [data-step="${step}"][aria-current="step"]`)).toBeVisible({ timeout });

/** The guest has arrived on `to`, as the page and the API say. */
async function arrived(name: string, route: string, from: Host, to: Host, running: boolean, label: string) {
  await expect(page.getByTestId("arrived-notice")).toContainText(`${name} is on ${nameOf(to)} now`, { timeout: 300_000 });
  await expect(page.getByTestId("move-progress")).toHaveCount(0, { timeout: 120_000 });
  await expect(page.getByTestId("guest-node")).toContainText(nameOf(to));
  await expect(page.getByText(running ? "running" : "stopped", { exact: true }).first()).toBeVisible({ timeout: 60_000 });
  await expect(card().getByTestId("move-target")).toHaveText(nameOf(from), { timeout: 30_000 });
  await said(`${label}-arrived`, card());
  // The card says ready only once the old node has said so.
  await expect(card().getByTestId("move-replica")).toHaveText(/^ready/, { timeout: 60_000 });
  const v = (await get(`${route}/move`)) as MoveView;
  note(`${label}: the API`, JSON.stringify(v));
  expect(v.moving || v.activation_pending).toBe(false);
  expect(v.last_move).toMatchObject({ from: idOf(from), to: idOf(to), result: "completed" });
  expect((await guest(name)).owner).toBe(nameOf(to));
  const r = (await get(`${route}/replication`)) as { setting: { target: string }; replica_ready: { ready: boolean } };
  expect(r.setting.target).toBe(idOf(from));
  expect(r.replica_ready.ready).toBe(true);
}

/** Opens the dialog of a guest without snapshots and confirms it once. */
async function move(name: string, to: Host) {
  await expect(moveButton(to)).toBeEnabled({ timeout: 60_000 });
  await moveButton(to).click();
  const d = page.getByRole("dialog");
  const b = d.getByRole("button", { name: `Move ${name}`, exact: true });
  await expect(b).toBeEnabled({ timeout: 30_000 });
  return { dialog: d, button: b };
}

test("W1: not replicated: the card says so and offers no move; set up from the page, then Move to star", async () => {
  test.setTimeout(20 * 60_000);
  const g = await open(JAIL);
  expect(g.owner).toBe(nameOf("langrishe"));
  await expect(card().getByTestId("move-needs-replication")).toBeVisible();
  await expect(card().getByRole("button", { name: /^Move to/ })).toHaveCount(0);
  await said("W1-not-replicated", card());
  const none = (await get(`${g.route}/replication`)) as { setting: unknown };
  expect(none.setting ?? null).toBeNull();

  const repl = page.getByTestId("replication-card");
  await repl.getByRole("button", { name: "Set up replication" }).click();
  const d = page.getByRole("dialog");
  await d.getByRole("combobox").selectOption({ label: nameOf("star") });
  await shot("W1-dialog");
  await d.locator('button[type="submit"]').click();
  await expect(moveButton("star")).toBeVisible({ timeout: 60_000 });
  await expect(card().getByTestId("move-replica")).toHaveText(/^ready/, { timeout: 15 * 60_000 });
  await said("W1-ready", card());
  const r = (await get(`${g.route}/replication`)) as { setting: { target: string }; replica_ready: { ready: boolean } };
  note("W1: the API", JSON.stringify(r));
  expect(r.setting.target).toBe(idOf("star"));
  expect(r.replica_ready.ready).toBe(true);
});

test("W2: the move to star: the steps, what is off, and the page follows without a reload", async () => {
  test.setTimeout(15 * 60_000);
  // The jail's own stop writes 400 MiB to /f2 when it finds this file, so
  // that the last copy takes some seconds. Nothing is written from outside
  // during the move: such a write could outlast the jail's shutdown.
  const ds = `${POOL.langrishe}/skep/jail/${(await guest(JAIL)).id}`;
  note("W2: /stopdata made", ssh("langrishe", `mp=$(zfs get -H -o value mountpoint ${ds}) && sudo touch "$mp/stopdata" && sudo ls -l "$mp/stopdata"`));
  const g = await open(JAIL);
  await record();
  const { dialog, button } = await move(JAIL, "star");
  await said("W2-dialog", dialog);
  await button.click();
  await expect(page.getByTestId("move-progress")).toContainText(`Moving to ${nameOf("star")}`, { timeout: 30_000 });
  await atStep("stopping", 300_000);
  const off: string[] = [];
  for (const name of [/^Restart$/, /^Take snapshot$/, /^Replicate now$/, /^Turn off$/, /^Back up now$/, /^Move to/]) {
    const b = page.getByRole("button", { name }).first();
    await expect(b).toBeDisabled();
    off.push(await b.innerText());
  }
  expect(await page.getByTestId("moving-reason").allInnerTexts()).toContain(`${REASON}.`);
  await said("W2-moving", page.getByTestId("move-progress"));
  await arrived(JAIL, g.route, "langrishe", "star", true, "W2");
  const r = await recorded();
  note("W2 seen", `steps ${r.steps.join(", ")}; listed ${r.listed.join(", ")}; off: ${off.join(", ")}; replica: ${r.replica.join(" | ")}`);
  expect(r.steps).toEqual(expect.arrayContaining(["stopping", "last_copy"]));
  // After the move the card first said that no replica is ready yet.
  expect(r.replica.some((x) => x.startsWith("no ready replica yet"))).toBe(true);
  const f2 = ssh("star", `mp=$(zfs get -H -o value mountpoint ${POOL.star}/skep/jail/${g.id}) && sudo ls -l "$mp/f2" "$mp/slowstop.done" && if sudo test -e "$mp/stopdata"; then echo stopdata left; fi`);
  note("W2: on star", f2);
  expect(f2).toContain(String(400 * 1024 * 1024));
  expect(f2).not.toContain("stopdata left");
  expect(withNode).toEqual([]);
});

test("W3: a snapshot of its own: listed by its name, the guest's name typed, gone after the move back", async () => {
  test.setTimeout(15 * 60_000);
  const g = await open(JAIL);
  await page.getByRole("button", { name: "Take snapshot" }).click();
  const take = page.getByRole("dialog");
  await take.getByRole("textbox").first().fill("s1");
  await take.locator('button[type="submit"]').click();
  await expect(page.getByRole("cell", { name: "s1", exact: true }).first()).toBeVisible({ timeout: 60_000 });
  const before = (await get(`${g.route}/snapshots`)) as { items: { name: string }[] };
  expect(before.items.map((s) => s.name)).toEqual(["s1"]);

  await expect(moveButton("langrishe")).toBeEnabled({ timeout: 60_000 });
  await record();
  await moveButton("langrishe").click();
  const d = page.getByRole("dialog");
  await expect(d.getByTestId("move-snapshots").getByRole("listitem")).toHaveText(["s1"], { timeout: 30_000 });
  const b = d.getByRole("button", { name: `Destroy the snapshots and move ${JAIL}` });
  for (const wrong of ["", "mb-j", "MB-J1", `${JAIL} `]) {
    await d.getByTestId("typed-name").fill(wrong);
    await expect(b, JSON.stringify(wrong)).toBeDisabled();
  }
  await said("W3-dialog", d);
  await d.getByTestId("typed-name").fill(JAIL);
  await b.click();
  await arrived(JAIL, g.route, "star", "langrishe", true, "W3");
  const after = (await get(`${g.route}/snapshots`)) as { items: { name: string }[] };
  expect(after.items).toEqual([]);
  await expect(page.getByRole("cell", { name: "s1", exact: true })).toHaveCount(0);
  note("W3 seen", `steps ${(await recorded()).steps.join(", ")}; s1 is gone`);
});

test("W4: aborted at stopping: aborting, then aborted in words; it runs on langrishe", async () => {
  test.setTimeout(10 * 60_000);
  const g = await open(JAIL);
  await record();
  const { button } = await move(JAIL, "star");
  await button.click();
  await atStep("stopping", 300_000);
  await page.getByTestId("move-progress").getByRole("button", { name: "Abort the move" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Abort the move" }).click();
  await expect(page.getByTestId("move-aborting")).toBeVisible({ timeout: 10_000 });
  await said("W4-aborting", page.getByTestId("move-progress"));
  await expect(page.getByTestId("move-progress")).toHaveCount(0, { timeout: 180_000 });
  await expect(card().getByTestId("last-move")).toContainText("it was asked to abort", { timeout: 30_000 });
  await expect(page.getByText("running", { exact: true }).first()).toBeVisible({ timeout: 60_000 });
  await expect(page.getByTestId("arrived-notice")).toHaveCount(0);
  await said("W4-aborted", card());
  const v = (await get(`${g.route}/move`)) as MoveView;
  note("W4: the API", JSON.stringify(v));
  expect(v.last_move).toMatchObject({ result: "aborted", detail: "operator" });
  expect((await guest(JAIL)).owner).toBe(nameOf("langrishe"));
  expect(((await get(g.route)) as { state: string }).state).toBe("running");
});

test("W5: a stopped VM to langrishe and back: no stopping, no starting, never started", async () => {
  test.setTimeout(20 * 60_000);
  const g = await open(VM);
  expect(g.owner).toBe(nameOf("smith"));
  for (const [from, to] of [
    ["smith", "langrishe"],
    ["langrishe", "smith"],
  ] as [Host, Host][]) {
    await open(VM);
    await record();
    const { dialog, button } = await move(VM, to);
    await expect(dialog.getByTestId("move-facts")).toContainText("stays stopped");
    await button.click();
    await expect(page.getByTestId("move-progress")).toBeVisible({ timeout: 30_000 });
    await shot(`W5-moving-to-${to}`);
    await arrived(VM, g.route, from, to, false, `W5-${to}`);
    const r = await recorded();
    note(`W5 to ${to}`, `steps ${r.steps.join(", ")}; listed ${r.listed.join(", ")}`);
    for (const s of ["copying", "stopping", "starting"]) {
      expect(r.steps).not.toContain(s);
      expect(r.listed).not.toContain(s);
    }
  }
  const starts: string[] = [];
  for (const host of ["smith", "langrishe"] as Host[]) {
    const t = (await get(`/tasks?limit=200&node=${encodeURIComponent(nameOf(host))}`)) as { items: { type: string; resource_id?: string }[] };
    starts.push(...t.items.filter((x) => x.type === "vm.start" && x.resource_id === g.id).map(() => host));
  }
  expect(starts, "vm.start tasks of the VM").toEqual([]);
});

test("W6: a second move while one runs: moving, in plain words; then back to langrishe", async () => {
  test.setTimeout(20 * 60_000);
  test.skip(SKEPCTL === "", "needs SKEP_LAB_SKEPCTL");
  const g = await open(JAIL);
  // The dialog is open and ready before skepctl begins the first move.
  const { button } = await move(JAIL, "star");
  note("W6: skepctl jail move", execFileSync(SKEPCTL, ["jail", "move", JAIL, "--to", nameOf("star"), "--json", "--server", HOSTS.langrishe], { encoding: "utf8", timeout: 60_000 }));
  const clicked =
    (await button.isEnabled()) &&
    (await button.click({ timeout: 2_000 }).then(
      () => true,
      () => false, // the page saw the move between the two
    ));
  if (clicked) {
    await expect(card().getByTestId("move-error")).toContainText("The guest is moving already", { timeout: 30_000 });
    await said("W6-refused", card().getByTestId("move-error"));
  } else {
    // The page was faster: the same request, sent by the page's browser.
    const r = await page.evaluate(
      async ([route, to]) => {
        const res = await fetch(`/api/v1${route}/move`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ to, discard_snapshots: false }),
        });
        return { status: res.status, body: (await res.json()) as { error: { code: string; details: { reason: string } } } };
      },
      [g.route, idOf("star")] as const,
    );
    note("W6: the button was off already; the same request by fetch", JSON.stringify(r));
    expect(r.status).toBe(409);
    expect(r.body.error.details.reason).toBe("moving");
    await expect(page.getByRole("dialog").getByTestId("moving-reason")).toHaveText(`${REASON}.`);
    await shot("W6-off");
    await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
  }
  await arrived(JAIL, g.route, "langrishe", "star", true, "W6-star");
  const back = await move(JAIL, "langrishe");
  await back.button.click();
  await arrived(JAIL, g.route, "star", "langrishe", true, "W6-langrishe");
  expect(withNode).toEqual([]);
});
