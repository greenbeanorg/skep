import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { expect, request as pwRequest, test, type APIRequestContext, type Page } from "@playwright/test";

// The lab check of the cluster page (cases L1 to L5), against the
// three-node lab cluster, from merrick; see README.md. Each case is a
// single pass. The cluster's administrator logs in with the password file
// SKEP_LAB_PASSWORD_FILE (default ~/skep-lab-creds/smith-admin), which the
// test reads itself: the password is never printed, logged, written to a
// file or put on a command line, and a failed login is reported without
// it. No cookie or storage state is saved. Screenshots are taken only
// after a login.
//
// L5 stops and starts the skep_cluster service on langrishe and star; run
// it only when that is approved. Everything else on the hosts is
// read-only (`skep-cluster status`).

const HOSTS = { smith: "10.79.20.81", langrishe: "10.79.20.82", star: "10.79.20.83" } as const;
const OUT = process.env.SKEP_LAB_OUT ?? "";
const CREDS = process.env.SKEP_LAB_PASSWORD_FILE || path.join(os.homedir(), "skep-lab-creds", "smith-admin");
const USER = "admin";
const STAR = "star";

function password(): string {
  return fs.readFileSync(CREDS, "utf8").replace(/\r?\n$/, "");
}

function ssh(ip: string, args: string[], timeoutMs = 120_000): string {
  return execFileSync("ssh", ["-o", "BatchMode=yes", "-o", "ConnectTimeout=10", `aba@${ip}`, ...args], {
    encoding: "utf8",
    timeout: timeoutMs,
  });
}

function status(ip: string): string {
  return ssh(ip, ["sudo", "skep-cluster", "status"]);
}

function note(name: string, text: string) {
  fs.appendFileSync(path.join(OUT, "lab-notes.txt"), `== ${new Date().toISOString()} ${name}\n${text.trimEnd()}\n\n`);
}

function field(st: string, label: string): string {
  const m = new RegExp(`^${label}:\\s+(.*)$`, "m").exec(st);
  if (!m?.[1]) throw new Error(`no "${label}" in the status`);
  return m[1].trim();
}

/** The name of the node whose status says it is the leader. */
function leaderFromStatus(): { name: string; statuses: Record<string, string> } {
  const statuses: Record<string, string> = {};
  let name = "";
  for (const [host, ip] of Object.entries(HOSTS)) {
    statuses[host] = status(ip);
    if (/^Raft:\s+leader\b/m.test(statuses[host])) name = field(statuses[host], "Node name");
  }
  return { name, statuses };
}

async function shot(page: Page, name: string) {
  await page.screenshot({ path: path.join(OUT, `${name}.png`), fullPage: true });
}

async function login(page: Page) {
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
}

async function logout(page: Page) {
  await page.getByRole("button", { name: "Account menu" }).click();
  await page.getByRole("menuitem", { name: "Log out" }).click();
  await expect(page.getByText("You are logged out")).toBeVisible();
}

async function openCluster(page: Page) {
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Cluster" }).click();
  await expect(page.getByRole("heading", { name: "Cluster", level: 1 })).toBeVisible();
}

/** An API session on one node, for the reads and the one create of L3. */
async function apiSession(ip: string): Promise<{ ctx: APIRequestContext; origin: string }> {
  const origin = `https://${ip}:8443`;
  const ctx = await pwRequest.newContext({ baseURL: origin });
  let code = 0;
  try {
    const res = await ctx.post("/api/v1/auth/login", { data: { username: USER, password: password() }, headers: { Origin: origin } });
    code = res.status();
  } catch {
    throw new Error(`the login to ${ip} got no answer (the password is not shown)`);
  }
  if (code !== 200) throw new Error(`the login to ${ip} answered HTTP ${code}`);
  return { ctx, origin };
}

async function apiLogout(s: { ctx: APIRequestContext; origin: string }) {
  await s.ctx.post("/api/v1/auth/logout", { headers: { Origin: s.origin } });
  await s.ctx.dispose();
}

interface ClusterView {
  leader_known: boolean;
  leader_id?: string;
  leader_name?: string;
  epoch: number;
  feature_level: number;
  health: { status: string };
  members: { name: string; voter: boolean; maintenance: boolean; maintenance_since?: string }[];
}

// Set while skep_cluster is stopped on langrishe and star by L5: if L5
// fails before it starts them again, afterAll does (approved for L5).
let stopped = false;
test.afterAll(() => {
  if (!stopped) return;
  for (const host of ["langrishe", "star"] as const) {
    note(`afterAll: start skep_cluster on ${host} after a failed L5`, ssh(HOSTS[host], ["sudo", "service", "skep_cluster", "start"]));
  }
  stopped = false;
});

test.describe.configure({ mode: "serial" });
test.skip(OUT === "" || !fs.existsSync(CREDS), "the lab check needs SKEP_LAB_OUT and the lab password file");

test("L1: the page on smith: three members, the leader, epoch and feature level as status prints them, health ok and shown once, members in name order, no banner; the card agrees", async ({
  page,
}) => {
  const { name: leader, statuses } = leaderFromStatus();
  const smith = statuses.smith ?? "";
  note("L1 skep-cluster status on smith", smith);
  expect(leader, "a leader in skep-cluster status").not.toBe("");
  const epoch = field(smith, "Epoch");
  const level = /^(\d+)/.exec(field(smith, "Feature level"))?.[1] ?? "";
  await login(page);
  const card = page.getByTestId("cluster-card");
  await expect(card.getByTestId("card-members")).toHaveText("3 members");
  await expect(card.getByTestId("card-leader")).toHaveText(leader);
  await expect(card.getByTestId("card-maintenance")).toHaveCount(0);
  await shot(page, "L1-dashboard");
  await openCluster(page);
  await expect(page.locator('[data-testid^="member-"]')).toHaveCount(3);
  // The members in name order (case-insensitive, as the page sorts them).
  const names = (await page.locator('[data-testid^="member-"]').evaluateAll((rows) => rows.map((r) => r.getAttribute("data-testid") ?? ""))).map(
    (id) => id.slice("member-".length),
  );
  const sorted = [...names].sort((a, b) => (a.toLowerCase() < b.toLowerCase() ? -1 : a.toLowerCase() > b.toLowerCase() ? 1 : 0));
  expect(names, "members in name order").toEqual(sorted);
  await expect(page.getByTestId("leader-mark")).toHaveCount(1);
  await expect(page.getByTestId(`member-${leader}`).getByTestId("leader-mark")).toBeVisible();
  await expect(page.getByTestId("epoch")).toHaveText(epoch);
  await expect(page.getByTestId("feature-level")).toHaveText(level);
  // The health once: the badge, and no Health row.
  await expect(page.getByTestId("health-badge")).toHaveText("healthy");
  await expect(page.getByText("Health", { exact: true })).toHaveCount(0);
  await expect(page.getByTestId("health")).toHaveCount(0);
  await expect(page.getByTestId("no-quorum-banner")).toHaveCount(0);
  await expect(page.getByTestId("degraded-banner")).toHaveCount(0);
  await shot(page, "L1-cluster");
  note(
    "L1 seen",
    `leader ${leader}, epoch ${epoch}, feature level ${level}, 3 members in name order (${names.join(", ")}), health shown once (badge "healthy"), no banner; card 3 members, leader ${leader}`,
  );
  await logout(page);
});

test("L2: GET /api/v1/cluster on each node: the same leader_id, leader_name and epoch", async () => {
  const seen: Record<string, Pick<ClusterView, "leader_id" | "leader_name" | "epoch">> = {};
  for (const [host, ip] of Object.entries(HOSTS)) {
    const s = await apiSession(ip);
    const res = await s.ctx.get("/api/v1/cluster");
    expect(res.status()).toBe(200);
    const v = (await res.json()) as ClusterView;
    seen[host] = { leader_id: v.leader_id, leader_name: v.leader_name, epoch: v.epoch };
    await apiLogout(s);
  }
  note("L2 seen", JSON.stringify(seen, null, 2));
  const [first, ...rest] = Object.values(seen);
  expect(first?.leader_id).toBeTruthy();
  expect(first?.leader_name).toBeTruthy();
  for (const v of rest) expect(v).toEqual(first);
});

test("L3: maintenance on for star from the page, status agrees, a jail create on star is refused, maintenance off", async ({ page }) => {
  await login(page);
  await openCluster(page);
  const row = page.getByTestId(`member-${STAR}`);
  await row.getByRole("button", { name: "Maintenance on" }).click();
  const dialog = page.getByRole("dialog", { name: `Put ${STAR} into maintenance?` });
  await expect(dialog).toContainText("refuses every new task except guest stops");
  await dialog.getByRole("button", { name: "Put into maintenance" }).click();
  await expect(page.getByTestId("maintenance-result")).toContainText(`${STAR} is now in maintenance.`);
  await expect(page.getByTestId(`maintenance-since-${STAR}`)).toBeVisible();
  const since = await page.getByTestId(`maintenance-since-${STAR}`).innerText();
  await shot(page, "L3-maintenance-on");

  const st = status(HOSTS.star);
  note("L3 skep-cluster status on star, maintenance on", st);
  expect(st).toMatch(/in maintenance since \S+/);

  // The one create on star, once star's agent is in maintenance (skep-api
  // passes the flag on within a minute; its health check says so).
  const s = await apiSession(HOSTS.star);
  try {
    await expect
      .poll(
        async () => {
          const sys = (await (await s.ctx.get("/api/v1/system")).json()) as { health?: { checks?: Record<string, { status: string }> } };
          return sys.health?.checks?.maintenance?.status ?? "none";
        },
        { timeout: 120_000, intervals: [3_000] },
      )
      .toBe("degraded");
    const templates = (await (await s.ctx.get("/api/v1/storage/templates?limit=200")).json()) as { items: { id: string; name: string }[] };
    expect(templates.items.length, "a template on star").toBeGreaterThan(0);
    const res = await s.ctx.post("/api/v1/containers", {
      data: { name: "w1-l3-probe", template_id: templates.items[0]?.id },
      headers: { Origin: s.origin },
    });
    const body = (await res.json()) as { error?: { code: string; message: string; details?: { reason?: string } } };
    note("L3 jail create on star", `HTTP ${res.status()} ${JSON.stringify(body)}`);
    expect(res.status()).toBe(503);
    expect(body.error?.code).toBe("node_draining");
    expect(body.error?.details?.reason).toBe("maintenance");
  } finally {
    await apiLogout(s);
  }

  await row.getByRole("button", { name: "Maintenance off" }).click();
  await page.getByRole("dialog", { name: `Take ${STAR} out of maintenance?` }).getByRole("button", { name: "Take out of maintenance" }).click();
  await expect(page.getByTestId("maintenance-result")).toContainText(`${STAR} is now out of maintenance.`);
  await expect(row.getByRole("button", { name: "Maintenance on" })).toBeVisible();
  await expect(page.getByTestId(`maintenance-since-${STAR}`)).toHaveCount(0);
  await shot(page, "L3-maintenance-off");
  const after = status(HOSTS.star);
  note("L3 skep-cluster status on star, maintenance off", after);
  expect(after).not.toMatch(/in maintenance since/);
  note("L3 seen", `page: ${since}; status on star agreed on and off`);
  await logout(page);
});

test("L4: the guests section, without creating a guest", async ({ page }) => {
  await login(page);
  const guests = await page.request.get("/api/v1/cluster/guests");
  expect(guests.status()).toBe(200);
  const items = ((await guests.json()) as { items: unknown[] }).items;
  await openCluster(page);
  if (items.length === 0) {
    await expect(page.getByTestId("guests-empty")).toHaveText("The cluster has no guests.");
  } else {
    await expect(page.getByRole("heading", { name: "Guests" })).toBeVisible();
  }
  await shot(page, "L4-guests");
  note("L4 seen", `${items.length} guest(s) in the inventory; ${items.length === 0 ? "the empty text shown" : "the table shown"}`);
  await logout(page);
});

test("L5: no quorum: the banner, no leader, reads work, a refused click; the degraded session; quorum back", async ({ page }) => {
  await login(page);
  await openCluster(page);
  await expect(page.getByTestId("no-quorum-banner")).toHaveCount(0);

  stopped = true;
  for (const host of ["langrishe", "star"] as const) {
    note(`L5 stop skep_cluster on ${host}`, ssh(HOSTS[host], ["sudo", "service", "skep_cluster", "stop"]));
  }
  const stoppedAt = Date.now();
  // Within the page's refresh (10 s; more for the leader to step down).
  await expect(page.getByTestId("no-quorum-banner")).toBeVisible({ timeout: 90_000 });
  await expect(page.getByTestId("state-no-leader")).toBeVisible({ timeout: 60_000 });
  const seenAfter = Math.round((Date.now() - stoppedAt) / 1000);
  const read = await page.request.get("/api/v1/system");
  expect(read.status()).toBe(200);
  expect(read.headers()["skep-quorum"]).toBe("none");
  await shot(page, "L5-no-quorum");

  // A maintenance click is refused as no_quorum; nothing is written.
  await page.getByTestId(`member-${STAR}`).getByRole("button", { name: "Maintenance on" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Put into maintenance" }).click();
  const refusal = page.getByTestId("maintenance-error");
  await expect(refusal).toContainText("Refused: this node has no quorum");
  await expect(refusal).toContainText("Nothing was written");
  await expect(refusal).toContainText("no_quorum");
  await shot(page, "L5-refused");
  note("L5 no quorum seen", `banner and no-leader state within ${seenAfter} s; GET /system 200 with Skep-Quorum: none; maintenance click refused as no_quorum`);

  // A new login without quorum is degraded.
  await logout(page);
  await login(page);
  const degraded = page.getByTestId("degraded-banner");
  await expect(degraded).toBeVisible();
  await expect(degraded).toContainText(/It ends at .+\. Log in again once the cluster has quorum/);
  await expect(page.getByTestId("no-quorum-banner")).toBeVisible();
  await shot(page, "L5-degraded");
  note("L5 degraded banner", await degraded.innerText());

  for (const host of ["langrishe", "star"] as const) {
    note(`L5 start skep_cluster on ${host}`, ssh(HOSTS[host], ["sudo", "service", "skep_cluster", "start"]));
  }
  stopped = false;
  const startedAt = Date.now();
  let back = false;
  while (Date.now() - startedAt < 5 * 60_000) {
    const res = await page.request.get("/api/v1/cluster");
    if (res.status() === 200) {
      const v = (await res.json()) as ClusterView;
      if (v.leader_known && v.health.status === "ok" && v.members.filter((m) => m.voter).length === 3) {
        back = true;
        break;
      }
    }
    await page.waitForTimeout(5_000);
  }
  if (!back) {
    for (const [host, ip] of Object.entries(HOSTS)) note(`L5 STOP: status on ${host}`, status(ip));
    throw new Error("STOP: the cluster did not come back to three voters and health ok within 5 minutes");
  }
  note("L5 quorum back", `three voters and health ok ${Math.round((Date.now() - startedAt) / 1000)} s after the starts`);
  await expect(page.getByTestId("no-quorum-banner")).toHaveCount(0, { timeout: 60_000 });
  await expect(degraded).toBeVisible();
  await shot(page, "L5-quorum-back-degraded");

  // Nothing was written by the refused click.
  const v = (await (await page.request.get("/api/v1/cluster")).json()) as ClusterView;
  expect(v.members.find((m) => m.name === STAR)?.maintenance).toBe(false);

  await logout(page);
  await login(page);
  await openCluster(page);
  await expect(page.getByTestId("health-badge")).toHaveText("healthy");
  await expect(page.getByTestId("degraded-banner")).toHaveCount(0);
  await expect(page.getByTestId("no-quorum-banner")).toHaveCount(0);
  await shot(page, "L5-new-session");
  note("L5 new session", "no banner after a new login with quorum");
  await logout(page);
});
