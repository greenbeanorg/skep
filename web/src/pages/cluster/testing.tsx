// A fake API, fixtures and render helpers for the cluster page, the
// banners and the badges (web run W1).

import { render } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter, Route, Routes } from "react-router";
import { vi } from "vitest";

import type { Cluster, ClusterGuest, ClusterMember } from "@/api/types";
import { connectQuorum } from "@/app/quorum";
import { SessionProvider, useSession } from "@/app/session";
import { SystemProvider } from "@/app/system";
import { ThemeProvider } from "@/app/theme";
import { AppShell } from "@/layouts/AppShell";

export type Reply = { status: number; body?: unknown; headers?: Record<string, string> };
export type Replier = Reply | ((call: Call) => Reply | Promise<Reply>);

export interface Call {
  key: string;
  headers: Record<string, string>;
  body: unknown;
}

export const SELF = "11111111-1111-4111-8111-111111111111";
export const LANGRISHE = "22222222-2222-4222-8222-222222222222";
export const STAR = "33333333-3333-4333-8333-333333333333";

export function member(over: Partial<ClusterMember> = {}): ClusterMember {
  return {
    id: SELF,
    name: "smith",
    state: "member",
    address: "10.79.20.81:8444",
    pin: "sha256:" + "a".repeat(64),
    api_pin: "sha256:" + "b".repeat(64),
    voter: true,
    maintenance: false,
    ...over,
  };
}

/** A healthy three-member cluster seen from smith, the leader. */
export function cluster(over: Partial<Cluster> = {}): Cluster {
  return {
    cluster_id: "8207b4ac-bd6e-4ce8-a771-489213b3efe0",
    node_id: SELF,
    node_name: "smith",
    leader_known: true,
    leader_id: SELF,
    leader_name: "smith",
    epoch: 1,
    members: [
      member(),
      member({ id: LANGRISHE, name: "langrishe", address: "10.79.20.82:8444" }),
      member({ id: STAR, name: "star", address: "10.79.20.83:8444" }),
    ],
    pending_admissions: [],
    clocks: [
      { node_id: LANGRISHE, name: "langrishe", known: true, offset_ms: 12, uncertainty_ms: 3 },
      { node_id: STAR, name: "star", known: true, offset_ms: -40, uncertainty_ms: 2 },
    ],
    health: { status: "ok", version: "0.3.0-dev", uptime_seconds: 60, checks: { raft: { status: "ok", critical: true } } },
    build: "0.3.0-dev+abc1234",
    feature_level: 1,
    max_feature_level: 1,
    ...over,
  };
}

export function guest(over: Partial<ClusterGuest> = {}): ClusterGuest {
  return {
    id: "44444444-4444-4444-8444-444444444444",
    name: "web1",
    kind: "container",
    owner: { node_id: SELF, node_name: "smith" },
    state: "present",
    flagged: false,
    time: "2026-12-05T12:00:00Z",
    ...over,
  };
}

export interface SessionOptions {
  permissions?: string[];
  degraded?: boolean;
  expiresAt?: string;
}

const NOT_FOUND: Reply = { status: 404, body: { error: { code: "not_found", message: "no" } } };

/**
 * Stubs fetch. The session answers with the options, GET /system with a
 * small document, everything else from `replies` by "METHOD path" (404
 * otherwise). Returns the calls made, with their headers.
 */
export function fakeApi(replies: Record<string, Replier>, session: SessionOptions = {}): Call[] {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const key = `${init.method ?? "GET"} ${url}`;
      const call: Call = {
        key,
        headers: { ...((init.headers as Record<string, string> | undefined) ?? {}) },
        body: typeof init.body === "string" ? JSON.parse(init.body) : undefined,
      };
      calls.push(call);
      let reply: Reply;
      if (key === "GET /api/v1/auth/session" && !replies[key]) {
        reply = {
          status: 200,
          body: {
            user: { id: "u1", username: "admin", display_name: "", role: "admin", disabled: false, created_at: "", updated_at: "" },
            session: {
              kind: "cookie",
              created_at: "2026-12-05T12:00:00Z",
              expires_at: session.expiresAt ?? "2099-01-01T00:00:00Z",
              idle_timeout_seconds: 1800,
              degraded: session.degraded ?? false,
            },
            permissions: session.permissions ?? ["*"],
          },
        };
      } else if (key === "GET /api/v1/system" && !replies[key]) {
        reply = { status: 200, body: { node_id: SELF, hostname: "smith", os: { name: "FreeBSD", release: "15.1" }, production_host: true } };
      } else {
        const r = replies[key];
        reply = typeof r === "function" ? await r(call) : (r ?? NOT_FOUND);
      }
      return new Response(reply.status === 204 ? null : JSON.stringify(reply.body ?? {}), {
        status: reply.status,
        headers: { "Content-Type": "application/json", ...reply.headers },
      });
    }),
  );
  return calls;
}

function WhenLoggedIn({ children }: { children: ReactNode }) {
  const { state } = useSession();
  return state.status === "authenticated" ? children : null;
}

/** Renders `ui` logged in, with the system query, at `path`. */
export function renderPage(ui: ReactNode, path = "/", route = "/") {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <SessionProvider>
        <WhenLoggedIn>
          <SystemProvider enabled>
            <Routes>
              <Route path={route} element={ui} />
              <Route path="*" element={<div data-testid="elsewhere" />} />
            </Routes>
          </SystemProvider>
        </WhenLoggedIn>
      </SessionProvider>
    </MemoryRouter>,
  );
}

/**
 * Renders the app shell around `ui`, logged in, with the quorum store
 * listening as the app does. Returns the function that stops it.
 */
export function renderShell(ui: ReactNode, path = "/") {
  const stop = connectQuorum();
  const result = render(
    <ThemeProvider>
      <MemoryRouter initialEntries={[path]}>
        <SessionProvider>
          <WhenLoggedIn>
            <SystemProvider enabled>
              <Routes>
                <Route element={<AppShell />}>
                  <Route path="*" element={ui} />
                </Route>
              </Routes>
            </SystemProvider>
          </WhenLoggedIn>
        </SessionProvider>
      </MemoryRouter>
    </ThemeProvider>,
  );
  return { ...result, stop };
}

/** The GET /cluster calls among `calls`. */
export function clusterReads(calls: Call[]): Call[] {
  return calls.filter((c) => c.key === "GET /api/v1/cluster");
}
