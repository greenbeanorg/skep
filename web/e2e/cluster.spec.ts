import { expect, test, type Page } from "@playwright/test";

// The cluster page (web run W1) against the local stack, which runs a real
// one-node skep-cluster (scripts/e2e-stack.sh): the cluster of one, its
// leader and epoch, the dashboard card, and maintenance on and off from the
// page through the confirmation dialog. Maintenance is cleared through the
// API at the end whatever happened, so the tests after this file are not
// refused. The three-node cases run in the lab (web/lab/cluster.lab.ts).

const ADMIN = { username: "andy", password: process.env.SKEP_E2E_PASSWORD ?? "correct horse battery staple" };

test.describe.configure({ mode: "serial" });
test.beforeEach(({}, testInfo) => {
  testInfo.skip(process.env.SKEP_E2E_EXTERNAL === "1", "needs the local stack");
});

// skep-api lets one address log in 10 times in any 60 s (the default the
// stack keeps). The files after this one already come close to that, so
// this file waits until its own login has left the window: they then see
// the count they saw before it existed. No limit is changed.
const LOGIN_WINDOW_MS = 61_000;
let loggedInAt = 0;
test.afterAll(async () => {
  test.setTimeout(LOGIN_WINDOW_MS + 30_000);
  const wait = loggedInAt + LOGIN_WINDOW_MS - Date.now();
  if (loggedInAt > 0 && wait > 0) await new Promise((r) => setTimeout(r, wait));
});

async function login(page: Page) {
  loggedInAt = Date.now();
  await page.goto("/");
  await expect(page.getByRole("form", { name: "Log in" })).toBeVisible();
  await page.getByLabel("Username").fill(ADMIN.username);
  await page.getByLabel("Password").fill(ADMIN.password);
  await page.getByRole("button", { name: "Log in" }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
}

test("the cluster page shows the cluster of one, and maintenance goes on and off", async ({ page }) => {
  const origin = new URL(test.info().project.use.baseURL ?? "https://127.0.0.1:8443").origin;
  await login(page);
  const view = await page.request.get("/api/v1/cluster");
  expect(view.status()).toBe(200);
  const c = (await view.json()) as { node_name: string; node_id: string; leader_id?: string; leader_name?: string; epoch: number };
  expect(c.leader_id).toBe(c.node_id);
  expect(c.leader_name).toBe(c.node_name);

  // The dashboard card.
  const card = page.getByTestId("cluster-card");
  await expect(card.getByTestId("card-members")).toHaveText("1 member");
  await expect(card.getByTestId("card-leader")).toHaveText(c.node_name);

  try {
    await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Cluster" }).click();
    await expect(page.getByRole("heading", { name: "Cluster", level: 1 })).toBeVisible();
    await expect(page.getByTestId("state-single")).toBeVisible();
    await expect(page.getByTestId("epoch")).toHaveText(String(c.epoch));
    const row = page.getByTestId(`member-${c.node_name}`);
    await expect(row.getByTestId("leader-mark")).toBeVisible();
    await expect(page.getByTestId("no-quorum-banner")).toHaveCount(0);
    await expect(page.getByTestId("degraded-banner")).toHaveCount(0);

    // Maintenance on, through the dialog: one request.
    const sent: string[] = [];
    page.on("request", (r) => {
      if (r.url().includes("/maintenance")) sent.push(r.method());
    });
    await row.getByRole("button", { name: "Maintenance on" }).click();
    const dialog = page.getByRole("dialog", { name: `Put ${c.node_name} into maintenance?` });
    await expect(dialog).toContainText("refuses every new task except guest stops");
    await dialog.getByRole("button", { name: "Put into maintenance" }).click();
    await expect(page.getByTestId("maintenance-result")).toContainText(`${c.node_name} is now in maintenance.`);
    await expect(page.getByTestId(`maintenance-since-${c.node_name}`)).toBeVisible();
    await expect(page.getByTestId("cluster-card")).toHaveCount(0);

    // And off.
    await row.getByRole("button", { name: "Maintenance off" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Take out of maintenance" }).click();
    await expect(page.getByTestId("maintenance-result")).toContainText(`${c.node_name} is now out of maintenance.`);
    await expect(row.getByRole("button", { name: "Maintenance on" })).toBeVisible();
    expect(sent).toEqual(["POST", "DELETE"]);
  } finally {
    const off = await page.request.delete(`/api/v1/cluster/members/${encodeURIComponent(c.node_name)}/maintenance`, {
      headers: { Origin: origin },
    });
    expect(off.status(), await off.text()).toBe(200);
  }
});
