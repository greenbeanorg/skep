import { mkdirSync, writeFileSync } from "node:fs";
import { dirname } from "node:path";

import { expect, test as setup } from "@playwright/test";

import { ADMIN, ADMIN_STATE, ensureViewer, VIEWER, VIEWER_STATE } from "./auth";

// One login per role for the whole run (web run W2, D13): the
// administrator and the viewer, each through the API, kept as storage
// state. Against a real host (SKEP_E2E_EXTERNAL=1) the local stack's users
// do not exist: empty states are written and the tests that need them are
// skipped as before.
setup("one login per role", async ({ playwright, baseURL }) => {
  mkdirSync(dirname(ADMIN_STATE), { recursive: true });
  if (process.env.SKEP_E2E_EXTERNAL === "1") {
    const empty = JSON.stringify({ cookies: [], origins: [] });
    writeFileSync(ADMIN_STATE, empty);
    writeFileSync(VIEWER_STATE, empty);
    return;
  }
  const origin = new URL(baseURL ?? "https://127.0.0.1:8443").origin;
  const admin = await playwright.request.newContext({ baseURL });
  const res = await admin.post("/api/v1/auth/login", { data: ADMIN, headers: { Origin: origin } });
  expect(res.status(), await res.text()).toBe(200);
  await ensureViewer(admin, origin, VIEWER, "Vera Viewer");
  await admin.storageState({ path: ADMIN_STATE });
  await admin.dispose();

  const viewer = await playwright.request.newContext({ baseURL });
  const v = await viewer.post("/api/v1/auth/login", { data: VIEWER, headers: { Origin: origin } });
  expect(v.status(), await v.text()).toBe(200);
  await viewer.storageState({ path: VIEWER_STATE });
  await viewer.dispose();
});
