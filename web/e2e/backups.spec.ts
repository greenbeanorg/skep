import { expect, test } from "@playwright/test";

import { ADMIN_STATE } from "./auth";

// "Backups and replicas" against the local stack (scripts/e2e-stack.sh):
// one node, no backup directory and no ZFS, so the page says in words that
// the directory is not configured and that the node keeps no set-aside
// copy and holds no replica. It opens from the menu and follows the node
// selector. The cases with files, copies and replicas run in the lab
// (web/lab/backup.lab.ts). Reads only: nothing is changed.

test.use({ storageState: ADMIN_STATE });
test.beforeEach(({}, testInfo) => {
  testInfo.skip(process.env.SKEP_E2E_EXTERNAL === "1", "needs the local stack");
});

test("the page opens from the menu and says an empty, not configured node in words", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Backups and replicas" }).click();
  await expect(page).toHaveURL(/\/backups$/);
  await expect(page.getByRole("heading", { name: "Backups and replicas", level: 1 })).toBeVisible();

  const api = await page.request.get("/api/v1/backups");
  expect(api.status()).toBe(200);
  const list = (await api.json()) as { configured: boolean; items: unknown[] };
  expect(list.configured).toBe(false);
  await expect(page.getByTestId("dir-state")).toContainText("backup.directory");
  await expect(page.getByTestId("file-row")).toHaveCount(0);

  const copies = await page.request.get("/api/v1/ha/set-aside");
  expect(copies.status()).toBe(200);
  expect(((await copies.json()) as { items: unknown[] }).items).toHaveLength(0);
  await expect(page.getByTestId("no-setaside")).toBeVisible();

  const replicas = await page.request.get("/api/v1/replicas");
  expect(replicas.status()).toBe(200);
  expect(((await replicas.json()) as { items: unknown[] }).items).toHaveLength(0);
  await expect(page.getByTestId("no-replicas")).toBeVisible();
});

test("the page follows the node selector: a node no member has is said, and the button returns to this node", async ({ page }) => {
  // A cluster of one has no other node to choose: the lab check selects
  // the other members (web/lab/backup.lab.ts).
  const read: string[] = [];
  page.on("request", (r) => {
    const u = new URL(r.url());
    if (["/api/v1/backups", "/api/v1/ha/set-aside", "/api/v1/replicas"].includes(u.pathname)) read.push(u.pathname + u.search);
  });
  await page.goto("/backups?node=nosuchnode");
  await expect(page.getByText("No node is named nosuchnode").first()).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Backups and replicas" })).toHaveAttribute(
    "href",
    "/backups?node=nosuchnode",
  );
  await page.getByTestId("back-home").first().click();
  await expect(page).toHaveURL((u) => u.pathname === "/backups" && u.search === "");
  await expect(page.getByRole("heading", { name: "Backups and replicas", level: 1 })).toBeVisible();
  await expect(page.getByTestId("dir-state")).toContainText("backup.directory");
  await expect.poll(() => read).toEqual(expect.arrayContaining(["/api/v1/backups", "/api/v1/ha/set-aside", "/api/v1/replicas"]));
});
