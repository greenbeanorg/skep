// The pages under the node selector (web run W2): a guest's page under
// another selection (D6), the create dialog on the selected node (D7), the
// error texts with the button back (D8), the Nodes page (D9), and the
// audit page's note (D10). Rendered in the app shell, as the app does.

import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

import { connectQuorum, resetQuorum } from "@/app/quorum";
import { SessionProvider, useSession } from "@/app/session";
import { SystemProvider } from "@/app/system";
import { ThemeProvider } from "@/app/theme";
import { AppShell } from "@/layouts/AppShell";
import { cluster, fakeApi, LANGRISHE, STAR, type Call, type Replier } from "@/pages/cluster/testing";
import { jail, template } from "@/pages/containers/fixtures";
import { ContainerDetailPage } from "@/pages/containers/ContainerDetailPage";
import { ContainersPage } from "@/pages/containers/ContainersPage";
import { DashboardPage } from "@/pages/DashboardPage";
import { NodesPage } from "@/pages/NodesPage";
import { AuditPage } from "@/pages/users/AuditPage";

afterEach(() => {
  resetQuorum();
  vi.unstubAllGlobals();
});

function Address() {
  const l = useLocation();
  return <div data-testid="address">{l.pathname + l.search}</div>;
}

function WhenLoggedIn({ children }: { children: ReactNode }) {
  const { state } = useSession();
  return state.status === "authenticated" ? children : null;
}

function renderApp(entry: string | { pathname: string; search?: string; state?: unknown }) {
  const stop = connectQuorum();
  render(
    <ThemeProvider>
      <MemoryRouter initialEntries={[entry]}>
        <SessionProvider>
          <WhenLoggedIn>
            <SystemProvider enabled>
              <Address />
              <Routes>
                <Route element={<AppShell />}>
                  <Route index element={<DashboardPage />} />
                  <Route path="containers" element={<ContainersPage />} />
                  <Route path="containers/:id" element={<ContainerDetailPage />} />
                  <Route path="nodes" element={<NodesPage />} />
                  <Route path="audit" element={<AuditPage />} />
                  <Route path="*" element={<div data-testid="elsewhere" />} />
                </Route>
              </Routes>
            </SystemProvider>
          </WhenLoggedIn>
        </SessionProvider>
      </MemoryRouter>
    </ThemeProvider>,
  );
  return stop;
}

const view: Record<string, Replier> = { "GET /api/v1/cluster": { status: 200, body: cluster() } };

function systemOf(id: string, hostname: string, commit: string, health = "ok") {
  return {
    status: 200,
    body: {
      node_id: id,
      hostname,
      os: { name: "FreeBSD", release: "15.1-RELEASE-p7" },
      production_host: true,
      skep: { version: "0.3.0-dev", commit },
      health: { status: health, checks: {} },
      capabilities: {},
    },
  };
}

function unreachable(outcome: "not_written" | "unknown" = "not_written") {
  return {
    status: 503,
    body: {
      error: {
        code: "node_unreachable",
        message: "node star cannot be reached",
        details: { node_id: STAR, node_name: "star", outcome },
      },
    },
  };
}

const paths = (calls: Call[]) => calls.map((c) => c.key);

describe("a guest's page under another selection (D6)", () => {
  it("its own requests carry no node; it names the owner; its links and its task are the owner's", async () => {
    const ct = jail();
    const task = { id: "t1", node_id: LANGRISHE, type: "container.start", status: "running", actor: { id: "u1", name: "admin" } };
    const calls = fakeApi({
      ...view,
      "GET /api/v1/system?node=star": systemOf(STAR, "star.lab", "abc1234"),
      [`GET /api/v1/containers/${ct.id}`]: { status: 200, body: ct, headers: { "Skep-Node": LANGRISHE } },
      [`GET /api/v1/system?node=${LANGRISHE}`]: systemOf(LANGRISHE, "langrishe.lab", "abc1234"),
      [`GET /api/v1/tasks/t1?node=${LANGRISHE}`]: { status: 200, body: { ...task, events: [] } },
    });
    const stop = renderApp({ pathname: `/containers/${ct.id}`, search: "?node=star", state: { task } });
    await waitFor(() => expect(screen.getByTestId("guest-node")).toHaveTextContent("on langrishe"));
    // The selection is still star: the top bar shows it.
    expect((screen.getByTestId("node-selector") as HTMLSelectElement).value).toBe("star");
    expect(screen.getByTestId("back-to-list")).toHaveAttribute("href", "/containers?node=langrishe");
    expect(screen.getByTestId("back-to-list")).toHaveTextContent("Containers on langrishe");
    const line = await screen.findByTestId("task-line");
    expect(within(line).getByRole("link", { name: "task details" })).toHaveAttribute("href", "/tasks/t1?node=langrishe");
    await waitFor(() => expect(paths(calls)).toContain(`GET /api/v1/tasks/t1?node=${LANGRISHE}`));
    expect(paths(calls)).toContain(`GET /api/v1/system?node=${LANGRISHE}`);
    // The guest's own routes never carry a node.
    const own = paths(calls).filter((k) => k.includes(`/containers/${ct.id}`));
    expect(own.length).toBeGreaterThan(0);
    expect(own.filter((k) => k.includes("node="))).toEqual([]);
    stop();
  });

  it("a guest of the node logged in to links back without a node, whatever is selected", async () => {
    const ct = jail();
    fakeApi({
      ...view,
      "GET /api/v1/system?node=star": systemOf(STAR, "star.lab", "abc1234"),
      [`GET /api/v1/containers/${ct.id}`]: { status: 200, body: ct },
    });
    const stop = renderApp(`/containers/${ct.id}?node=star`);
    await waitFor(() => expect(screen.getByTestId("guest-node")).toHaveTextContent("on smith"));
    expect(screen.getByTestId("back-to-list")).toHaveAttribute("href", "/containers");
    stop();
  });
});

describe("a create on the selected node (D7)", () => {
  it("names the node in the title, reads its templates and sends the create to it", async () => {
    const created = { container: jail({ id: "77777777-7777-4777-8777-777777777777" }), task: { id: "t9", node_id: STAR, type: "container.create", status: "pending" } };
    const calls = fakeApi({
      ...view,
      "GET /api/v1/system?node=star": systemOf(STAR, "star.lab", "abc1234"),
      "GET /api/v1/containers?limit=200&node=star": { status: 200, body: { items: [] } },
      "GET /api/v1/storage/templates?limit=200&node=star": { status: 200, body: { items: [template()] } },
      "POST /api/v1/containers?node=star": { status: 202, body: created },
    });
    const stop = renderApp("/containers?node=star");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Create container" }));
    expect(await screen.findByRole("heading", { name: "Create a container on star" })).toBeInTheDocument();
    await screen.findByText(/Packages:/);
    await user.type(screen.getByLabelText("Name"), "w2lab");
    await user.click(screen.getByRole("button", { name: "Create" }));
    await waitFor(() => expect(paths(calls)).toContain("POST /api/v1/containers?node=star"));
    expect(paths(calls).filter((k) => k.startsWith("POST"))).toEqual(["POST /api/v1/containers?node=star"]);
    await waitFor(() => expect(screen.getByTestId("address")).toHaveTextContent(`/containers/${created.container.id}?node=star`));
    stop();
  });

  it("without a selection, the title names the node logged in to and the create carries no node", async () => {
    const calls = fakeApi({
      ...view,
      "GET /api/v1/containers?limit=200": { status: 200, body: { items: [] } },
      "GET /api/v1/storage/templates?limit=200": { status: 200, body: { items: [template()] } },
    });
    const stop = renderApp("/containers");
    const user = userEvent.setup();
    await waitFor(() => expect(screen.getByTestId("node-selector")).toBeInTheDocument());
    await user.click(await screen.findByRole("button", { name: "Create container" }));
    expect(await screen.findByRole("heading", { name: "Create a container on smith" })).toBeInTheDocument();
    expect(paths(calls).filter((k) => k.includes("node="))).toEqual([]);
    stop();
  });
});

describe("a forward that cannot be made, with the button back (D8)", () => {
  it("node_unreachable names the node; the button returns to the node logged in to", async () => {
    fakeApi({
      ...view,
      "GET /api/v1/system?node=star": unreachable(),
      "GET /api/v1/containers?limit=200&node=star": unreachable(),
      "GET /api/v1/containers?limit=200": { status: 200, body: { items: [] } },
    });
    const stop = renderApp("/containers?node=star");
    expect(await screen.findByText("star cannot be reached")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByTestId("back-home"));
    await waitFor(() => expect(screen.getByTestId("address")).toHaveTextContent(/^\/containers$/));
    await waitFor(() => expect(screen.queryByText("star cannot be reached")).not.toBeInTheDocument());
    stop();
  });

  it("a change with an unknown outcome is shown as such and never sent again", async () => {
    const calls = fakeApi({
      ...view,
      "GET /api/v1/system?node=star": systemOf(STAR, "star.lab", "abc1234"),
      "GET /api/v1/containers?limit=200&node=star": { status: 200, body: { items: [] } },
      "GET /api/v1/storage/templates?limit=200&node=star": { status: 200, body: { items: [template()] } },
      "POST /api/v1/containers?node=star": unreachable("unknown"),
    });
    const stop = renderApp("/containers?node=star");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Create container" }));
    await screen.findByText(/Packages:/);
    await user.type(screen.getByLabelText("Name"), "w2lab");
    await user.click(screen.getByRole("button", { name: "Create" }));
    expect(await screen.findByText("The outcome on star is unknown")).toBeInTheDocument();
    // Some time passes: nothing sends it again.
    await new Promise((r) => setTimeout(r, 300));
    expect(paths(calls).filter((k) => k.startsWith("POST"))).toEqual(["POST /api/v1/containers?node=star"]);
    stop();
  });

  it("an address naming no member says so, with the button back", async () => {
    const unknown = {
      status: 404,
      body: {
        error: {
          code: "not_found",
          message: "no node is named nosuchnode in this cluster",
          details: { reason: "unknown_node", node: "nosuchnode" },
        },
      },
    };
    fakeApi({ ...view, "GET /api/v1/system?node=nosuchnode": unknown, "GET /api/v1/tasks?limit=5&node=nosuchnode": unknown });
    const stop = renderApp("/?node=nosuchnode");
    expect((await screen.findAllByText("No node is named nosuchnode")).length).toBeGreaterThan(0);
    const user = userEvent.setup();
    await user.click(screen.getAllByTestId("back-home")[0]!);
    await waitFor(() => expect(screen.getByTestId("address")).toHaveTextContent(/^\/$/));
    stop();
  });
});

describe("the Nodes page (D9)", () => {
  it("lists every member, each read from that node; one that cannot be read shows why and holds back no other", async () => {
    const calls = fakeApi({
      ...view,
      "GET /api/v1/system": systemOf("11111111-1111-4111-8111-111111111111", "smith.lab", "abc1234"),
      "GET /api/v1/system?node=langrishe": systemOf(LANGRISHE, "langrishe.lab", "abc1234"),
      "GET /api/v1/system?node=star": unreachable(),
    });
    const stop = renderApp("/nodes");
    const rows = () => screen.getAllByTestId(/^node-(langrishe|smith|star)$/).map((r) => r.getAttribute("data-testid"));
    await waitFor(() => expect(rows()).toEqual(["node-langrishe", "node-smith", "node-star"]));
    await waitFor(() => expect(within(screen.getByTestId("node-langrishe")).getByTestId("node-build")).toHaveTextContent("0.3.0-dev+abc1234"));
    await waitFor(() => expect(within(screen.getByTestId("node-smith")).getByTestId("node-build")).toHaveTextContent("0.3.0-dev+abc1234"));
    const star = screen.getByTestId("node-star");
    await waitFor(() => expect(within(star).getByTestId("node-row-error")).toHaveTextContent("star cannot be reached"));
    expect(within(screen.getByTestId("node-langrishe")).getByTestId("node-health")).toHaveTextContent("healthy");
    expect(within(star).getByRole("link", { name: "star" })).toHaveAttribute("href", `/nodes/${STAR}`);
    // This node's hardware is asked by its agent's node ID.
    expect(within(screen.getByTestId("node-smith")).getByRole("link", { name: "smith" })).toHaveAttribute(
      "href",
      "/nodes/11111111-1111-4111-8111-111111111111",
    );
    // This node is read without the parameter; the others by name.
    expect(paths(calls)).not.toContain("GET /api/v1/system?node=smith");
    stop();
  });
});

describe("the audit page (D10)", () => {
  it("says it shows the node logged in to, whatever is selected", async () => {
    const calls = fakeApi({ ...view, "GET /api/v1/audit?limit=50": { status: 200, body: { items: [] } } });
    const stop = renderApp("/audit?node=star");
    await waitFor(() => expect(screen.getByTestId("audit-node")).toHaveTextContent("on smith, the node you are logged in to"));
    expect(paths(calls).filter((k) => k.includes("node="))).toEqual([]);
    stop();
  });
});
