import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

import { api } from "@/api/client";
import { SessionProvider, useSession } from "@/app/session";
import { SystemProvider, useSystem } from "@/app/system";

import { isNodePage, membersByName, nodePath, NodeLink, NodeSelectionProvider, selectedIn, selectionTarget, useClusterNodes, useNodeQuery } from "./node";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("the address parameter (web run W2, D2)", () => {
  it("the node pages are the dashboard, the lists, storage, tasks and their detail pages", () => {
    for (const p of ["/", "/vms", "/vms/abc", "/containers", "/containers/abc", "/storage", "/tasks", "/tasks/abc"]) {
      expect(isNodePage(p), p).toBe(true);
    }
    for (const p of ["/cluster", "/nodes", "/nodes/abc", "/users", "/users/roles", "/users/audit", "/settings", "/account", "/vmsx"]) {
      expect(isNodePage(p), p).toBe(false);
    }
  });

  it("reads the selection from the address", () => {
    expect(selectedIn("")).toBeUndefined();
    expect(selectedIn("?node=")).toBeUndefined();
    expect(selectedIn("?node=star")).toBe("star");
    expect(selectedIn("?limit=1&node=star")).toBe("star");
  });

  it("keeps the selection on links to node pages and drops it elsewhere", () => {
    expect(nodePath("/vms", "star")).toBe("/vms?node=star");
    expect(nodePath("/", "star")).toBe("/?node=star");
    expect(nodePath("/tasks/abc", "star")).toBe("/tasks/abc?node=star");
    expect(nodePath("/containers/abc#log", "star")).toBe("/containers/abc?node=star#log");
    expect(nodePath("/tasks?status=failed", "star")).toBe("/tasks?status=failed&node=star");
    for (const p of ["/cluster", "/nodes", "/users", "/users/audit", "/settings", "/account"]) {
      expect(nodePath(p, "star"), p).toBe(p);
    }
    expect(nodePath("/users?node=star", "star")).toBe("/users");
  });

  it("the node logged in to puts nothing in the address", () => {
    expect(nodePath("/vms", undefined)).toBe("/vms");
    expect(nodePath("/vms?node=star", undefined)).toBe("/vms");
  });

  it("choosing a node from a detail page goes to its list, from a page that ignores it to the dashboard", () => {
    expect(selectionTarget("/vms")).toBe("/vms");
    expect(selectionTarget("/")).toBe("/");
    expect(selectionTarget("/tasks/abc")).toBe("/tasks");
    expect(selectionTarget("/containers/abc")).toBe("/containers");
    expect(selectionTarget("/users")).toBe("/");
    expect(selectionTarget("/cluster")).toBe("/");
  });

  it("orders the members by name", () => {
    const m = (name: string) => ({ id: name, name, state: "member", address: "", pin: "", voter: true, maintenance: false });
    expect(membersByName([m("star"), m("langrishe"), m("smith")]).map((x) => x.name)).toEqual(["langrishe", "smith", "star"]);
  });
});

// A fake API for the provider: the session (system:read), this node's
// system document (smith), the cluster of three, and the node's VM list.
// Every request's path is recorded.
function fakeApi(): string[] {
  const calls: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      calls.push(url);
      const path = url.replace("/api/v1", "");
      if (path === "/auth/session") {
        return Response.json({
          user: { id: "u1", username: "andy", display_name: "", role: "admin", disabled: false, created_at: "", updated_at: "" },
          session: { kind: "cookie", created_at: "", expires_at: "2099-01-01T00:00:00Z", idle_timeout_seconds: 1800 },
          permissions: ["system:read", "vm:read"],
        });
      }
      if (path === "/system") return Response.json({ node_id: "id-smith", hostname: "smith.lab" });
      if (path === "/system?node=star") return Response.json({ node_id: "id-star", hostname: "star.lab" });
      if (path === "/cluster") {
        return Response.json({
          node_id: "id-smith",
          node_name: "smith",
          members: ["star", "smith", "langrishe"].map((n) => ({ id: `id-${n}`, name: n, state: "member", voter: true, maintenance: false })),
        });
      }
      if (path.startsWith("/vms")) return Response.json({ items: [] });
      return new Response(JSON.stringify({ error: { code: "not_found", message: "no" } }), { status: 404 });
    }),
  );
  return calls;
}

function Probe() {
  const location = useLocation();
  const { selected, homeName, members } = useClusterNodes();
  const system = useSystem();
  const vms = useNodeQuery("vms", (o) => api.vms(o));
  return (
    <div>
      <span data-testid="address">{location.pathname + location.search}</span>
      <span data-testid="selected">{selected ?? "none"}</span>
      <span data-testid="home">{homeName ?? ""}</span>
      <span data-testid="members">{members.map((m) => m.name).join(",")}</span>
      <span data-testid="host">{system.data?.hostname ?? ""}</span>
      <span data-testid="vms">{vms.data ? "loaded" : ""}</span>
      <NodeLink to="/tasks">tasks</NodeLink>
      <NodeLink to="/users">users</NodeLink>
    </div>
  );
}

function WhenLoggedIn({ children }: { children: React.ReactNode }) {
  const { state } = useSession();
  return state.status === "authenticated" ? children : null;
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <SessionProvider>
        <WhenLoggedIn>
          <SystemProvider enabled>
            <NodeSelectionProvider>
              <Routes>
                <Route path="*" element={<Probe />} />
              </Routes>
            </NodeSelectionProvider>
          </SystemProvider>
        </WhenLoggedIn>
      </SessionProvider>
    </MemoryRouter>,
  );
}

describe("the selection provider (web run W2, D1 to D4)", () => {
  it("without a selection, sends no node parameter and keeps the links plain", async () => {
    const calls = fakeApi();
    renderAt("/vms");
    await waitFor(() => expect(screen.getByTestId("vms")).toHaveTextContent("loaded"));
    await waitFor(() => expect(screen.getByTestId("members")).toHaveTextContent("langrishe,smith,star"));
    expect(screen.getByTestId("selected")).toHaveTextContent("none");
    expect(screen.getByTestId("host")).toHaveTextContent("smith.lab");
    expect(calls.filter((c) => c.includes("node="))).toEqual([]);
    expect(screen.getByRole("link", { name: "tasks" })).toHaveAttribute("href", "/tasks");
  });

  it("with node=star, the node's requests and the node pages' links carry it; other links do not", async () => {
    const calls = fakeApi();
    renderAt("/vms?node=star");
    await waitFor(() => expect(screen.getByTestId("vms")).toHaveTextContent("loaded"));
    await waitFor(() => expect(screen.getByTestId("host")).toHaveTextContent("star.lab"));
    expect(screen.getByTestId("selected")).toHaveTextContent("star");
    expect(calls).toContain("/api/v1/vms?limit=200&node=star");
    expect(calls).toContain("/api/v1/system?node=star");
    // The shell's own reads stay on the node logged in to.
    expect(calls).toContain("/api/v1/cluster");
    expect(calls).toContain("/api/v1/system");
    expect(screen.getByRole("link", { name: "tasks" })).toHaveAttribute("href", "/tasks?node=star");
    expect(screen.getByRole("link", { name: "users" })).toHaveAttribute("href", "/users");
  });

  it("a page that ignores the selection has none, whatever its address says", async () => {
    const calls = fakeApi();
    renderAt("/users?node=star");
    await waitFor(() => expect(screen.getByTestId("home")).toHaveTextContent("smith"));
    expect(screen.getByTestId("selected")).toHaveTextContent("none");
    expect(calls.filter((c) => c.includes("node="))).toEqual([]);
  });

  it("an address naming the node logged in to is no selection and is rewritten without it", async () => {
    const calls = fakeApi();
    renderAt("/vms?node=smith");
    await waitFor(() => expect(screen.getByTestId("address")).toHaveTextContent(/^\/vms$/));
    expect(screen.getByTestId("selected")).toHaveTextContent("none");
    await waitFor(() => expect(calls).toContain("/api/v1/vms?limit=200"));
  });
});

// V5: what this run polls on a timer (the members for the selector, the
// selected node's system document) is sent as a background request.
describe("the timers of the selection (web run W2, D11)", () => {
  it("the members and the selected node's system are refreshed as background requests", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const seen: { url: string; background: boolean }[] = [];
      fakeApi();
      const inner = globalThis.fetch as unknown as (url: string, init?: RequestInit) => Promise<Response>;
      vi.stubGlobal("fetch", (url: string, init: RequestInit = {}) => {
        const headers = (init.headers ?? {}) as Record<string, string>;
        seen.push({ url, background: headers["X-Skep-Background"] === "1" });
        return inner(url, init);
      });
      renderAt("/vms?node=star");
      await waitFor(() => expect(screen.getByTestId("host")).toHaveTextContent("star.lab"));
      const first = seen.length;
      await vi.advanceTimersByTimeAsync(31_000);
      const later = seen.slice(first);
      const polled = (path: string) => later.filter((c) => c.url === `/api/v1${path}`);
      expect(polled("/cluster").length).toBeGreaterThan(0);
      expect(polled("/system?node=star").length).toBeGreaterThan(0);
      for (const c of [...polled("/cluster"), ...polled("/system?node=star")]) expect(c.background, c.url).toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });
});
