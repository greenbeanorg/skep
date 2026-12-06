import { expect, test } from "@playwright/test";

import { ADMIN_STATE } from "./auth";

// The node selector (web run W2) against the local stack, a cluster of one
// (scripts/e2e-stack.sh): the top bar shows the node with nothing to
// choose, the Nodes page lists the one member read from itself, the create
// dialogs name it, and an address naming no member says so, with the
// button back. The three-node cases run in the lab (web/lab/node.lab.ts).

test.describe.configure({ mode: "serial" });
test.use({ storageState: ADMIN_STATE });
test.beforeEach(({}, testInfo) => {
  testInfo.skip(process.env.SKEP_E2E_EXTERNAL === "1", "needs the local stack");
});

interface System {
  node_id: string;
  hostname: string;
  skep: { version: string; commit: string };
}

test("a cluster of one: the node with nothing to choose, the Nodes page, the dialogs", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(String(err)));
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  const sys = (await (await page.request.get("/api/v1/system")).json()) as System;
  const c = (await (await page.request.get("/api/v1/cluster")).json()) as { node_name: string; members: unknown[] };
  expect(c.members).toHaveLength(1);
  await expect(page.getByTestId("top-node")).toContainText(sys.hostname);
  await expect(page.getByTestId("node-selector")).toHaveCount(0);

  // The Nodes page: the one member, its build and health read from it.
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Nodes" }).click();
  const row = page.getByTestId(`node-${c.node_name}`);
  await expect(row.getByTestId("node-build")).toHaveText(`${sys.skep.version}+${sys.skep.commit}`);
  await expect(row.getByTestId("node-health")).not.toBeEmpty();
  await row.getByRole("link", { name: c.node_name }).click();
  await expect(page).toHaveURL(new RegExp(`/nodes/${sys.node_id}$`));
  await expect(page.getByRole("heading", { name: "Processor" })).toBeVisible();

  // The create dialogs name the node they create on.
  await page.goto("/vms");
  await page.getByRole("button", { name: "Create VM" }).click();
  await expect(page.getByRole("dialog").getByRole("heading", { name: `Create a virtual machine on ${c.node_name}` })).toBeVisible();
  await page.keyboard.press("Escape");
  await page.goto("/containers");
  await page.getByRole("button", { name: "Create container" }).click();
  await expect(page.getByRole("dialog").getByRole("heading", { name: `Create a container on ${c.node_name}` })).toBeVisible();
  await page.keyboard.press("Escape");
  expect(errors).toEqual([]);
});

test("an address with a node no member has says so, and the button returns to this node", async ({ page }) => {
  const answers: number[] = [];
  page.on("response", (r) => {
    if (new URL(r.url()).pathname === "/api/v1/system" && new URL(r.url()).searchParams.get("node") === "nosuchnode") {
      answers.push(r.status());
    }
  });
  await page.goto("/?node=nosuchnode");
  await expect(page.getByText("No node is named nosuchnode").first()).toBeVisible();
  expect(answers[0]).toBe(404);
  await page.getByTestId("back-home").first().click();
  await expect(page).toHaveURL((u) => u.pathname === "/" && u.search === "");
  await expect(page.getByRole("heading", { name: "Health checks" })).toBeVisible();
  await expect(page.getByText("No node is named nosuchnode")).toHaveCount(0);
});
