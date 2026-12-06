import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { expect, test, type BrowserContext, type Page } from "@playwright/test";

// The lab check of the node selector (cases N1 to N5), against the
// three-node lab cluster, from merrick, logged in to smith; see README.md.
// Each case is a single pass, and the cases share one login (skep-api lets
// an address log in 10 times a minute). The administrator's password is
// read from SKEP_LAB_PASSWORD_FILE by the test itself: never printed,
// logged, written to a file or put on a command line; no cookie or storage
// state is saved.
//
// What it changes on the hosts: N3 creates, starts, stops and deletes ONE
// jail on star through the interface (star needs the template lab-tpl);
// N5 stops and starts the skep_api service on star. Run it only when that
// is approved. Everything else is read-only (`skep-cluster status`).
//
// SKEP_LAB_BUILD, when set, is the build every node must run (N2), as
// version+commit; otherwise the three must agree with smith's.

const HOSTS = { smith: "10.79.20.81", langrishe: "10.79.20.82", star: "10.79.20.83" } as const;
const OUT = process.env.SKEP_LAB_OUT ?? "";
const CREDS = process.env.SKEP_LAB_PASSWORD_FILE || path.join(os.homedir(), "skep-lab-creds", "smith-admin");
const USER = "admin";
const TEMPLATE = "lab-tpl";

function password(): string {
  return fs.readFileSync(CREDS, "utf8").replace(/\r?\n$/, "");
}

function ssh(ip: string, args: string[], timeoutMs = 120_000): string {
  return execFileSync("ssh", ["-o", "BatchMode=yes", "-o", "ConnectTimeout=10", `aba@${ip}`, ...args], {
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

interface Member {
  id: string;
  name: string;
}
interface System {
  node_id: string;
  hostname: string;
  skep: { version: string; commit: string };
  health?: { status: string };
}

let context: BrowserContext;
let page: Page;
let members: Member[] = [];
const idOf = (name: string) => members.find((m) => m.name === name)?.id ?? "";
// The member names as the cluster has them (on the lab: smith.greenbean.org,
// langrishe.greenbean.org and star), found by the host's short name.
const nameOf = (host: keyof typeof HOSTS) => members.find((m) => m.name === host || m.name.startsWith(`${host}.`))?.name ?? host;

// Set while skep_api is stopped on star by N5: if N5 fails before it
// starts it again, afterAll does (approved for N5).
let apiStopped = false;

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
  const c = (await (await page.request.get("/api/v1/cluster")).json()) as { members: Member[] };
  members = c.members;
});

test.afterAll(async () => {
  if (apiStopped) {
    note("afterAll: start skep_api on star after a failed N5", ssh(HOSTS.star, ["sudo", "service", "skep_api", "start"]));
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

/**
 * The selector's options against the room the closed selector gives its
 * text (web run W2 fix, F6): each option's text width, measured in the
 * selector's font, and the selector's inner width less a native arrow's
 * allowance. A text wider than the room would be cut.
 */
async function selectorFit(page: Page): Promise<{ text: string; width: number; room: number }[]> {
  return page.getByTestId("node-selector").evaluate((el) => {
    const s = el as HTMLSelectElement;
    const cs = getComputedStyle(s);
    const ctx = document.createElement("canvas").getContext("2d")!;
    ctx.font = `${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
    const arrow = cs.appearance === "none" ? 0 : 20;
    const room = s.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight) - arrow;
    return Array.from(s.options).map((o) => ({ text: o.text, width: Math.ceil(ctx.measureText(o.text).width), room }));
  });
}

/** The host name the dashboard shows, from its facts. */
function dashboardHostname(page: Page) {
  return page.locator("main dt", { hasText: /^Hostname$/ }).locator("xpath=following-sibling::dd[1]");
}

/**
 * The top bar's host name after the selector (web run W2 fix, F7): shown
 * only when it differs from the selected member's name, without case.
 */
async function expectTopHostname(page: Page, member: string, host: string) {
  if (host.toLowerCase() === member.toLowerCase()) await expect(page.getByTestId("top-hostname")).toHaveCount(0);
  else await expect(page.getByTestId("top-hostname")).toHaveText(host);
}

/** GET on smith with the node parameter; the status and the Skep-Node header. */
async function readOn(node: string, p: string): Promise<{ status: number; servedBy: string; body: unknown }> {
  const res = await page.request.get(`/api/v1${p}${p.includes("?") ? "&" : "?"}node=${encodeURIComponent(node)}`);
  return { status: res.status(), servedBy: res.headers()["skep-node"] ?? "", body: await res.json().catch(() => undefined) };
}

test("N1: the selector lists three members in name order; star in the address, the top bar and the dashboard; Skep-Node; reload; back", async () => {
  await page.goto("/");
  const select = page.getByTestId("node-selector");
  await expect(select).toBeVisible();
  const values = await select.locator("option").evaluateAll((os) => os.map((o) => (o as HTMLOptionElement).value));
  note("N1 selector options", JSON.stringify(await select.locator("option").allInnerTexts()));
  expect(values).toEqual([nameOf("langrishe"), nameOf("smith"), nameOf("star")]);
  await expect(select).toHaveValue(nameOf("smith"));

  // F6: the shown text is not cut, for each of the three names, at this
  // window's width; the title is the shown text.
  const viewport = page.viewportSize();
  const fit = await selectorFit(page);
  note("N1 selector fit (text width / room, px)", `window ${viewport?.width}x${viewport?.height}\n${fit.map((f) => `${f.text}: ${f.width} / ${f.room}`).join("\n")}`);
  for (const f of fit) expect(f.width, `"${f.text}" fits the closed selector`).toBeLessThanOrEqual(f.room);
  const smithLabel = await select.evaluate((el) => (el as HTMLSelectElement).selectedOptions[0]?.text ?? "");
  await expect(select).toHaveAttribute("title", smithLabel);

  // F7: the selected node read from the selector; smith's host name after
  // it only when it differs from the member name.
  const smithHost = ssh(HOSTS.smith, ["hostname"]).trim();
  await expectTopHostname(page, await select.inputValue(), smithHost);
  await expect(page.getByTestId("top-build")).toBeVisible();
  await page.locator("header").screenshot({ path: path.join(OUT, "N1-topbar-smith.png") });

  const starHost = ssh(HOSTS.star, ["hostname"]).trim();
  const forwarded: { url: string; node: string }[] = [];
  page.on("response", (r) => {
    if (new URL(r.url()).searchParams.get("node") === "star") forwarded.push({ url: r.url(), node: r.headers()["skep-node"] ?? "" });
  });
  await select.selectOption("star");
  await expect(page).toHaveURL((u) => u.pathname === "/" && u.searchParams.get("node") === "star");
  // F7: the selected node from the selector, star's host name from the
  // dashboard (star's name and host name are the same, so the top bar
  // says it once).
  await expect(select).toHaveValue("star");
  await expect(select).toHaveAttribute("title", "star");
  await expect(dashboardHostname(page)).toHaveText(starHost);
  await expectTopHostname(page, "star", starHost);
  const sys = (await readOn("star", "/system")).body as System;
  const build = `${sys.skep.version}+${sys.skep.commit}`;
  await expect(page.getByTestId("top-build")).toContainText(build);
  await page.locator("header").screenshot({ path: path.join(OUT, "N1-topbar-star.png") });
  await expect(page.locator("main").getByText(`(${sys.skep.commit})`).first()).toBeVisible();
  expect(forwarded.length, "forwarded answers seen").toBeGreaterThan(0);
  for (const f of forwarded) expect(f.node, f.url).toBe(idOf("star"));
  await shot(page, "N1-star");

  await page.reload();
  await expect(page).toHaveURL((u) => u.searchParams.get("node") === "star");
  await expect(page.getByTestId("node-selector")).toHaveValue("star");
  await expect(dashboardHostname(page)).toHaveText(starHost);
  await expectTopHostname(page, "star", starHost);

  await page.goBack();
  await expect(page).toHaveURL((u) => u.pathname === "/" && !u.searchParams.has("node"));
  await expect(page.getByTestId("node-selector")).toHaveValue(nameOf("smith"));
  note(
    "N1 seen",
    `options ${values.join(", ")}; none cut at ${viewport?.width} px; smith: host name ${smithHost} ${smithHost.toLowerCase() === nameOf("smith").toLowerCase() ? "not repeated" : "shown"}; star: address node=star, selector star, dashboard ${starHost}, top bar ${build}; ${forwarded.length} forwarded answers, all Skep-Node ${idOf("star")}; reload kept star; back returned to smith`,
  );
});

test("N2: the Nodes page shows three members, each with the build and health ok read from that node", async () => {
  await page.goto("/nodes");
  const smithSys = (await (await page.request.get("/api/v1/system")).json()) as System;
  const expected = process.env.SKEP_LAB_BUILD || `${smithSys.skep.version}+${smithSys.skep.commit}`;
  const seen: string[] = [];
  await expect(page.getByRole("table").locator("tbody tr")).toHaveCount(3);
  for (const name of [nameOf("langrishe"), nameOf("smith"), nameOf("star")]) {
    const row = page.getByTestId(`node-${name}`);
    await expect(row.getByTestId("node-build")).toHaveText(expected);
    await expect(row.getByTestId("node-health")).toHaveText("healthy");
    if (name !== nameOf("smith")) {
      const r = await readOn(name, "/system");
      expect(r.status).toBe(200);
      expect(r.servedBy, `GET /system?node=${name} answered by ${name}`).toBe(idOf(name));
    }
    seen.push(`${name} ${expected} healthy`);
  }
  await shot(page, "N2-nodes");
  note("N2 seen", `${seen.join("; ")}; the other two read with node=<name>, Skep-Node their IDs`);
});

test("N3: with star selected, one jail created, started, stopped and deleted from its page", async () => {
  test.setTimeout(20 * 60_000);
  const name = `w2lab-${new Date().toISOString().replace(/[-:]/g, "").replace(/\..*$/, "").toLowerCase()}`;
  await page.goto("/containers?node=star");
  await page.getByRole("button", { name: "Create container" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Create a container on star" })).toBeVisible();
  const option = dialog.getByLabel("Template").locator("option", { hasText: TEMPLATE });
  await expect(option).toHaveCount(1);
  await dialog.getByLabel("Template").selectOption((await option.getAttribute("value")) ?? "");
  await dialog.getByLabel("Name", { exact: true }).fill(name);
  const posted = page.waitForRequest((r) => r.method() === "POST" && new URL(r.url()).pathname === "/api/v1/containers");
  await dialog.getByRole("button", { name: "Create", exact: true }).click();
  const post = await posted;
  expect(new URL(post.url()).searchParams.get("node")).toBe("star");
  await expect(page).toHaveURL((u) => u.pathname.startsWith("/containers/") && u.searchParams.get("node") === "star");
  const id = new URL(page.url()).pathname.split("/").pop() ?? "";
  note("N3 create", `${name} id ${id}, POST ${post.url()}`);

  // The create task ends in success on star's task page.
  const line = page.getByTestId("task-line");
  const details = line.getByRole("link", { name: "task details" });
  await expect(details).toHaveAttribute("href", /\?node=star$/);
  await details.click();
  await expect(page).toHaveURL((u) => u.pathname.startsWith("/tasks/") && u.searchParams.get("node") === "star");
  await expect(page.getByRole("heading", { name: "container.create" })).toBeVisible();
  await expect(page.getByText("succeeded", { exact: true }).first()).toBeVisible({ timeout: 10 * 60_000 });
  await shot(page, "N3-create-task");

  // In star's list, not in smith's.
  await page.goto("/containers?node=star");
  await expect(page.getByRole("link", { name, exact: true })).toBeVisible();
  await page.goto("/containers");
  await expect(page.getByRole("heading", { name: "Containers" })).toBeVisible();
  await expect(page.getByRole("link", { name, exact: true })).toHaveCount(0);

  // The cluster's table: owner star, a link to its page with smith selected.
  await page.goto("/cluster");
  const guestLink = page.getByRole("link", { name, exact: true });
  await expect(guestLink).toBeVisible({ timeout: 60_000 });
  await expect(page.getByRole("row").filter({ has: guestLink })).toContainText("star");
  await guestLink.click();
  await expect(page).toHaveURL((u) => u.pathname === `/containers/${id}` && !u.searchParams.has("node"));
  await expect(page.getByTestId("node-selector")).toHaveValue(nameOf("smith"));
  await expect(page.getByTestId("guest-node")).toHaveText("on star");
  await shot(page, "N3-guest-page");

  // Start and stop from that page, each task followed to its end.
  const follow = async (action: string): Promise<string> => {
    await page.getByRole("button", { name: action, exact: true }).click();
    const t = page.getByTestId("task-line");
    // The line of this action's task, not the one before it.
    await expect(t).toContainText(`container.${action.toLowerCase()}`, { timeout: 60_000 });
    await expect(t.getByRole("link", { name: "task details" })).toHaveAttribute("href", /\?node=star$/);
    await expect(t).toContainText(/succeeded|failed|cancelled|interrupted/, { timeout: 5 * 60_000 });
    const text = await t.innerText();
    note(`N3 ${action}`, text);
    return text;
  };
  const started = await follow("Start");
  if (/succeeded/.test(started)) {
    await expect(page.getByRole("button", { name: "Stop", exact: true })).toBeVisible({ timeout: 60_000 });
    await follow("Stop");
  } else {
    note("N3 start did not succeed", "recorded the task's error above; going on to the delete");
  }
  await expect(page.getByRole("button", { name: "Delete", exact: true })).toBeEnabled({ timeout: 2 * 60_000 });

  // Delete from the page; then the delete task, star's list and the inventory.
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete jail and snapshots" }).click();
  await expect(page).toHaveURL((u) => u.pathname === "/containers" && u.searchParams.get("node") === "star");
  let deleteStatus = "";
  const deadline = Date.now() + 10 * 60_000;
  while (Date.now() < deadline) {
    const tasks = (await readOn("star", "/tasks?limit=20")).body as { items: { type: string; resource_id?: string; status: string; id: string }[] };
    const del = tasks.items.find((t) => t.type === "container.delete" && t.resource_id === id);
    if (del && ["succeeded", "failed", "cancelled", "interrupted"].includes(del.status)) {
      deleteStatus = `${del.id} ${del.status}`;
      break;
    }
    await page.waitForTimeout(3_000);
  }
  let inInventory = true;
  for (let i = 0; i < 20 && inInventory; i++) {
    const g = (await (await page.request.get("/api/v1/cluster/guests")).json()) as { items: { id?: string; name: string }[] };
    inInventory = g.items.some((x) => x.id === id || x.name === name);
    if (inInventory) await page.waitForTimeout(3_000);
  }
  const list = (await readOn("star", "/containers?limit=200")).body as { items: { id: string }[] };
  const inList = list.items.some((c) => c.id === id);
  note("N3 delete", `task ${deleteStatus || "not finished"}; in star's list: ${inList}; in the inventory: ${inInventory}`);
  if (!/succeeded$/.test(deleteStatus) || inInventory || inList) {
    note("N3 STOP: skep-cluster status on star", ssh(HOSTS.star, ["sudo", "skep-cluster", "status"]));
    throw new Error(`STOP: the delete of ${name} did not end in success or the jail is still listed (task ${deleteStatus || "unfinished"})`);
  }
  await shot(page, "N3-deleted");
});

test("N4: an address naming no member: the text and the button back, which works", async () => {
  await page.goto("/?node=nosuchnode");
  await expect(page.getByText("No node is named nosuchnode").first()).toBeVisible();
  await expect(page.getByTestId("node-selector")).toHaveValue("nosuchnode");
  await shot(page, "N4-unknown");
  await page.getByTestId("back-home").first().click();
  await expect(page).toHaveURL((u) => u.pathname === "/" && !u.searchParams.has("node"));
  await expect(page.getByRole("heading", { name: "Health checks" })).toBeVisible();
  await expect(page.getByTestId("node-selector")).toHaveValue(nameOf("smith"));
  note("N4 seen", "the unknown-node text, the selector showing nosuchnode (not a member), and the button back to smith");
});

test("N5: skep_api stopped on star: node_unreachable naming star, the button; the Nodes page; started again", async () => {
  test.setTimeout(10 * 60_000);
  apiStopped = true;
  note("N5 stop skep_api on star", ssh(HOSTS.star, ["sudo", "service", "skep_api", "stop"]));
  await page.goto("/?node=star");
  await expect(page.getByText("star cannot be reached").first()).toBeVisible({ timeout: 60_000 });
  await expect(page.getByTestId("back-home").first()).toBeVisible();
  const r = await readOn("star", "/system");
  note("N5 GET /system?node=star", `HTTP ${r.status} ${JSON.stringify(r.body)}`);
  expect(r.status).toBe(503);
  await shot(page, "N5-unreachable");

  await page.goto("/nodes");
  await expect(page.getByTestId("node-star").getByTestId("node-row-error")).toContainText("star cannot be reached");
  for (const name of [nameOf("langrishe"), nameOf("smith")]) {
    await expect(page.getByTestId(`node-${name}`).getByTestId("node-build")).not.toHaveText("");
  }
  await shot(page, "N5-nodes");

  note("N5 start skep_api on star", ssh(HOSTS.star, ["sudo", "service", "skep_api", "start"]));
  apiStopped = false;
  const startedAt = Date.now();
  let back = false;
  while (Date.now() - startedAt < 2 * 60_000) {
    if ((await readOn("star", "/system")).status === 200) {
      back = true;
      break;
    }
    await page.waitForTimeout(3_000);
  }
  if (!back) {
    note("N5 STOP: skep_api status on star", ssh(HOSTS.star, ["sudo", "service", "skep_api", "status"]));
    note("N5 STOP: the last 40 lines of skep-api's log on star", ssh(HOSTS.star, ["sh", "-c", "sudo grep skep-api /var/log/daemon.log | tail -40"]));
    throw new Error("STOP: star's skep-api does not answer within 2 minutes of the start");
  }
  const after = Math.round((Date.now() - startedAt) / 1000);
  await page.goto("/?node=star");
  // star's host name from the dashboard (the top bar does not repeat it, F7).
  await expect(dashboardHostname(page)).toHaveText(ssh(HOSTS.star, ["hostname"]).trim(), { timeout: 60_000 });
  await expect(page.getByText("star cannot be reached")).toHaveCount(0);
  await shot(page, "N5-back");
  note("N5 seen", `the unreachable text and the button; the Nodes page row with the reason, the other two with builds; star answered ${after} s after the start`);
});
