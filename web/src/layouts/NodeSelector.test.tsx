import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useLocation } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

import { resetQuorum } from "@/app/quorum";
import { ClusterPage } from "@/pages/cluster/ClusterPage";
import { cluster, fakeApi, LANGRISHE, member, renderShell, SELF, STAR } from "@/pages/cluster/testing";

afterEach(() => {
  resetQuorum();
  vi.unstubAllGlobals();
});

function Address() {
  const l = useLocation();
  return <div data-testid="address">{l.pathname + l.search}</div>;
}

const STAR_SYSTEM = {
  status: 200,
  body: {
    node_id: STAR,
    hostname: "star.lab",
    os: { name: "FreeBSD", release: "15.1-RELEASE-p7" },
    production_host: true,
    skep: { version: "0.3.0-dev", commit: "abc1234" },
  },
};

describe("the node selector (web run W2, D1)", () => {
  it("a cluster of one shows the host name, with nothing to choose", async () => {
    fakeApi({ "GET /api/v1/cluster": { status: 200, body: cluster({ members: [member()], clocks: [] }) } });
    const { stop } = renderShell(<div data-testid="page" />);
    await screen.findByTestId("page");
    await waitFor(() => expect(within(screen.getByTestId("top-node")).getByText("smith")).toBeInTheDocument());
    expect(screen.queryByTestId("node-selector")).not.toBeInTheDocument();
    stop();
  });

  it("without the cluster (no system:read), shows the host name as before", async () => {
    fakeApi({}, { permissions: ["vm:read"] });
    const { stop } = renderShell(<div data-testid="page" />);
    await screen.findByTestId("page");
    expect(screen.queryByTestId("node-selector")).not.toBeInTheDocument();
    stop();
  });

  it("lists the members by name, marks this node and the states, and defaults to this node", async () => {
    fakeApi({
      "GET /api/v1/cluster": {
        status: 200,
        body: cluster({
          members: [
            member({ id: STAR, name: "star", maintenance: true }),
            member(),
            member({ id: "55555555-5555-4555-8555-555555555555", name: "bullock", state: "joining" }),
            member({ id: "66666666-6666-4666-8666-666666666666", name: "langrishe", state: "removing" }),
          ],
        }),
      },
    });
    const { stop } = renderShell(<div data-testid="page" />);
    const select = (await screen.findByTestId("node-selector")) as HTMLSelectElement;
    const options = within(select)
      .getAllByRole("option")
      .map((o) => o.textContent);
    expect(options).toEqual(["bullock (joining)", "langrishe (being removed)", "smith (this node)", "star (maintenance)"]);
    expect(select.value).toBe("smith");
    stop();
  });

  it("choosing star puts it in the address and shows star's host name and build; this node clears it", async () => {
    const calls = fakeApi({
      "GET /api/v1/cluster": { status: 200, body: cluster() },
      "GET /api/v1/system?node=star": STAR_SYSTEM,
    });
    const { stop } = renderShell(<Address />, "/vms");
    const select = (await screen.findByTestId("node-selector")) as HTMLSelectElement;
    fireEvent.change(select, { target: { value: "star" } });
    await waitFor(() => expect(screen.getByTestId("address")).toHaveTextContent("/vms?node=star"));
    await waitFor(() => expect(screen.getByTestId("top-hostname")).toHaveTextContent("star.lab"));
    expect(screen.getByTestId("top-build")).toHaveTextContent("0.3.0-dev+abc1234");
    expect(calls.some((c) => c.key === "GET /api/v1/system?node=star" && c.headers["X-Skep-Background"] === undefined)).toBe(true);
    fireEvent.change(select, { target: { value: "smith" } });
    await waitFor(() => expect(screen.getByTestId("address")).toHaveTextContent(/^\/vms$/));
    stop();
  });

  it("from a task's page, choosing another node goes to that node's task list", async () => {
    fakeApi({ "GET /api/v1/cluster": { status: 200, body: cluster() } });
    const { stop } = renderShell(<Address />, "/tasks/0123456789abcdef0123456789abcdef");
    const select = await screen.findByTestId("node-selector");
    fireEvent.change(select, { target: { value: "star" } });
    await waitFor(() => expect(screen.getByTestId("address")).toHaveTextContent(/^\/tasks\?node=star$/));
    stop();
  });

  it("from a page that ignores the selection, goes to that node's dashboard", async () => {
    fakeApi({ "GET /api/v1/cluster": { status: 200, body: cluster() } });
    const { stop } = renderShell(<Address />, "/users");
    const select = await screen.findByTestId("node-selector");
    fireEvent.change(select, { target: { value: "star" } });
    await waitFor(() => expect(screen.getByTestId("address")).toHaveTextContent(/^\/\?node=star$/));
    stop();
  });

  it("an address with a node no member has shows it as not a member", async () => {
    fakeApi({ "GET /api/v1/cluster": { status: 200, body: cluster() } });
    const { stop } = renderShell(<Address />, "/?node=nosuchnode");
    const select = (await screen.findByTestId("node-selector")) as HTMLSelectElement;
    await waitFor(() => expect(select.value).toBe("nosuchnode"));
    expect(within(select).getByRole("option", { name: "nosuchnode (not a member)" })).toBeInTheDocument();
    stop();
  });

  it("the sections keep the selection on node pages only", async () => {
    fakeApi({ "GET /api/v1/cluster": { status: 200, body: cluster() }, "GET /api/v1/system?node=star": STAR_SYSTEM });
    const { stop } = renderShell(<div data-testid="page" />, "/vms?node=star");
    await screen.findByTestId("node-selector");
    const nav = screen.getAllByRole("navigation", { name: "Sections" })[0]!;
    expect(within(nav).getByRole("link", { name: "Containers" })).toHaveAttribute("href", "/containers?node=star");
    expect(within(nav).getByRole("link", { name: "Tasks" })).toHaveAttribute("href", "/tasks?node=star");
    expect(within(nav).getByRole("link", { name: "Storage" })).toHaveAttribute("href", "/storage?node=star");
    expect(within(nav).getByRole("link", { name: "Dashboard" })).toHaveAttribute("href", "/?node=star");
    for (const name of ["Cluster", "Nodes", "Users and permissions", "Settings"]) {
      expect(within(nav).getByRole("link", { name })).not.toHaveAttribute("href", expect.stringContaining("node="));
    }
    stop();
  });

  it("the node logged in to never adds the parameter", async () => {
    const calls = fakeApi({ "GET /api/v1/cluster": { status: 200, body: cluster({ node_id: SELF }) } });
    const { stop } = renderShell(<div data-testid="page" />, "/vms");
    await screen.findByTestId("node-selector");
    expect(calls.filter((c) => c.key.includes("node="))).toEqual([]);
    stop();
  });
});

describe("the node selector's order (web run W2 fix, F1)", () => {
  it("F1: the selector and the members table give the same order for names that differ only in case", async () => {
    const members = [
      member({ id: STAR, name: "star" }),
      member(),
      member({ id: LANGRISHE, name: "Star" }),
      member({ id: "55555555-5555-4555-8555-555555555555", name: "Langrishe" }),
      member({ id: "00000000-0000-4000-8000-000000000000", name: "bullock" }),
    ];
    fakeApi({
      "GET /api/v1/cluster": { status: 200, body: cluster({ members }) },
      "GET /api/v1/cluster/guests": { status: 200, body: { cluster_id: "c", guests_index: 1, items: [] } },
    });
    const { stop, container } = renderShell(<ClusterPage />, "/cluster");
    const select = (await screen.findByTestId("node-selector")) as HTMLSelectElement;
    await screen.findByTestId("member-Langrishe");
    const inSelector = Array.from(select.options).map((o) => o.value);
    const inTable = Array.from(container.querySelectorAll('tr[data-testid^="member-"]')).map((r) =>
      r.getAttribute("data-testid")!.slice("member-".length),
    );
    // Case-insensitive, ties by node ID: Star (2222…) before star (3333…).
    expect(inSelector).toEqual(["bullock", "Langrishe", "smith", "Star", "star"]);
    expect(inTable).toEqual(inSelector);
    stop();
  });
});
