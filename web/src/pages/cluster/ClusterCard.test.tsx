import { screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ClusterCard } from "./ClusterCard";
import { cluster, fakeApi, member, renderPage, STAR } from "./testing";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("the dashboard's cluster card (D10)", () => {
  it("shows health, members, the leader, and links to the page", async () => {
    fakeApi({ "GET /api/v1/cluster": { status: 200, body: cluster() } });
    renderPage(<ClusterCard />);
    expect(await screen.findByTestId("card-members")).toHaveTextContent("3 members");
    expect(screen.getByTestId("card-leader")).toHaveTextContent("smith");
    expect(screen.getByText("healthy")).toBeInTheDocument();
    expect(screen.queryByTestId("card-maintenance")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open the cluster page" })).toHaveAttribute("href", "/cluster");
  });

  it("counts the members in maintenance, and says when no leader is known", async () => {
    fakeApi({
      "GET /api/v1/cluster": {
        status: 200,
        body: cluster({
          leader_known: false,
          leader_id: undefined,
          leader_name: undefined,
          members: [member(), member({ id: STAR, name: "star", maintenance: true })],
        }),
      },
    });
    renderPage(<ClusterCard />);
    expect(await screen.findByTestId("card-maintenance")).toHaveTextContent("1 in maintenance");
    expect(screen.getByTestId("card-leader")).toHaveTextContent("no leader known");
  });

  it("says when skep-cluster does not answer", async () => {
    fakeApi({
      "GET /api/v1/cluster": { status: 503, body: { error: { code: "no_quorum", message: "m", details: { outcome: "not_written" } } } },
    });
    renderPage(<ClusterCard />);
    expect(await screen.findByText("skep-cluster does not answer on this node.")).toBeInTheDocument();
  });
});
