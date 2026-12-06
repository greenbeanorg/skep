import { expect, type APIRequestContext } from "@playwright/test";

// The browser tests' users and their shared logins (web run W2, D13).
// e2e/auth.setup.ts logs in once per role at the start of a run and keeps
// each session's cookie as Playwright storage state; the tests reuse it
// instead of logging in again. The tests of the login, the logout and the
// expiry keep their own logins. skep-api's login limit (10 per address per
// 60 s) is not changed.

export const ADMIN = { username: "andy", password: process.env.SKEP_E2E_PASSWORD ?? "correct horse battery staple" };
export const VIEWER = { username: "vera", password: "viewer passphrase for tests" };
/** The viewer the expiry test disables: its own user, so that no shared session ends. */
export const EXPIRING = { username: "evan", password: "expiring viewer passphrase" };

/** Storage state of the shared logins, under the output directory (removed at the start of each run). */
export const ADMIN_STATE = "test-results/.auth/admin.json";
export const VIEWER_STATE = "test-results/.auth/viewer.json";

/** Ensures a viewer exists and is enabled (idempotent), using an administrator's request context. */
export async function ensureViewer(
  request: APIRequestContext,
  origin: string,
  who: { username: string; password: string },
  displayName: string,
): Promise<string> {
  const users = await request.get("/api/v1/users");
  expect(users.status()).toBe(200);
  const existing = ((await users.json()) as { items: { id: string; username: string; disabled: boolean }[] }).items.find(
    (u) => u.username === who.username,
  );
  if (existing) {
    if (existing.disabled) {
      const res = await request.put(`/api/v1/users/${existing.id}`, { data: { disabled: false }, headers: { Origin: origin } });
      expect(res.status()).toBe(200);
    }
    return existing.id;
  }
  const res = await request.post("/api/v1/users", {
    data: { username: who.username, display_name: displayName, password: who.password, role: "viewer" },
    headers: { Origin: origin },
  });
  expect(res.status(), await res.text()).toBe(201);
  return ((await res.json()) as { id: string }).id;
}
