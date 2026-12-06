import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { BACKGROUND_HEADER } from "@/api/client";
import { CLUSTER_REFRESH_MS } from "@/api/hooks";

import { clockLevel } from "./cluster";
import { ClusterPage } from "./ClusterPage";
import { cluster, clusterReads, fakeApi, guest, LANGRISHE, member, renderPage, STAR, type Replier } from "./testing";

const VIEWER = ["system:read", "vm:read", "container:read"];

function view(over: Parameters<typeof cluster>[0] = {}): Record<string, Replier> {
  return {
    "GET /api/v1/cluster": { status: 200, body: cluster(over) },
    "GET /api/v1/cluster/guests": { status: 200, body: { cluster_id: "c", guests_index: 1, items: [] } },
  };
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("ClusterPage: the view (D2)", () => {
  it("shows the cluster, the members with the leader marked, and no state notice", async () => {
    fakeApi(view({ epoch: 4 }));
    renderPage(<ClusterPage />);
    expect(await screen.findByTestId("member-star")).toBeInTheDocument();
    expect(screen.getByTestId("epoch")).toHaveTextContent("4");
    expect(screen.getByTestId("feature-level")).toHaveTextContent("1");
    expect(screen.getByText(/this build supports up to 1/)).toBeInTheDocument();
    expect(screen.getByText("0.3.0-dev+abc1234")).toBeInTheDocument();
    expect(screen.getByTestId("leader")).toHaveTextContent("smith");
    // The health once, in the badge (F10).
    expect(screen.getByTestId("health-badge")).toHaveTextContent("healthy");
    expect(screen.queryByText("Health")).not.toBeInTheDocument();
    expect(screen.queryByTestId("health")).not.toBeInTheDocument();
    expect(within(screen.getByTestId("member-smith")).getByTestId("leader-mark")).toBeInTheDocument();
    expect(within(screen.getByTestId("member-star")).queryByTestId("leader-mark")).not.toBeInTheDocument();
    for (const id of ["state-no-leader", "state-joining", "state-removed", "state-stopped", "state-unreadable", "state-single", "failing-checks"]) {
      expect(screen.queryByTestId(id)).not.toBeInTheDocument();
    }
    // The commands for what the web does not do.
    expect(screen.getByTestId("commands")).toHaveTextContent("skepctl cluster admit");
    expect(screen.getByTestId("commands")).toHaveTextContent("skepctl cluster withdraw");
    expect(screen.getByTestId("commands")).toHaveTextContent("skepctl cluster remove");
    expect(screen.getByTestId("commands")).toHaveTextContent("skepctl cluster feature-level raise");
  });

  it("lists the members by name, case-insensitively, ties by node ID, whatever order the view gives (F11)", async () => {
    const TWIN = "44444444-4444-4444-8444-444444444444";
    fakeApi(
      view({
        members: [
          member({ id: STAR, name: "star", address: "10.79.20.83:8444" }),
          member({ id: TWIN, name: "Langrishe", address: "10.79.20.85:8444" }),
          member(),
          member({ id: LANGRISHE, name: "langrishe", address: "10.79.20.82:8444" }),
          member({ id: "55555555-5555-4555-8555-555555555555", name: "Blazanov", address: "10.79.20.84:8444" }),
        ],
      }),
    );
    renderPage(<ClusterPage />);
    await screen.findByTestId("member-star");
    const rows = screen.getAllByTestId(/^member-/).map((r) => r.getAttribute("data-testid"));
    expect(rows).toEqual(["member-Blazanov", "member-langrishe", "member-Langrishe", "member-smith", "member-star"]);
    // The leader mark and "(this node)" stay with smith.
    expect(within(screen.getByTestId("member-smith")).getByTestId("leader-mark")).toBeInTheDocument();
    expect(within(screen.getByTestId("member-smith")).getByText("(this node)")).toBeInTheDocument();
  });

  it("names a leader that is not in the membership by its ID", async () => {
    fakeApi(view({ leader_id: "99999999-9999-4999-8999-999999999999", leader_name: undefined }));
    renderPage(<ClusterPage />);
    expect(await screen.findByTestId("leader")).toHaveTextContent("99999999-9999-4999-8999-999999999999 (not in the membership");
    expect(screen.queryByTestId("leader-mark")).not.toBeInTheDocument();
  });

  it("names every failing health check", async () => {
    fakeApi(
      view({
        health: {
          status: "degraded",
          checks: {
            raft: { status: "ok", critical: true },
            clock: { status: "degraded", error: "star is 16 s off" },
            key_rotation: { status: "degraded", error: "waits for the leader" },
          },
        } as never,
      }),
    );
    renderPage(<ClusterPage />);
    const box = await screen.findByTestId("failing-checks");
    expect(box).toHaveTextContent("clock (degraded): star is 16 s off");
    expect(box).toHaveTextContent("key_rotation (degraded): waits for the leader");
    expect(box).not.toHaveTextContent("raft");
  });

  it("shows a member in maintenance with its since-time", async () => {
    fakeApi(view({ members: [member(), member({ id: STAR, name: "star", maintenance: true, maintenance_since: "2026-12-05T10:00:00Z" })] }));
    renderPage(<ClusterPage />);
    expect(await screen.findByTestId("maintenance-since-star")).toHaveTextContent("since");
    expect(within(screen.getByTestId("member-star")).getByRole("button", { name: "Maintenance off" })).toBeInTheDocument();
    expect(within(screen.getByTestId("member-smith")).getByRole("button", { name: "Maintenance on" })).toBeInTheDocument();
  });

  it("shows a pending admission with its expiry", async () => {
    fakeApi(
      view({
        pending_admissions: [{ node_id: "n9", name: "wu", address: "192.0.2.9:8444", pin: "sha256:" + "c".repeat(64), expires_at: "2026-12-05T13:00:00Z" }],
      }),
    );
    renderPage(<ClusterPage />);
    const row = await screen.findByTestId("pending-wu");
    expect(row).toHaveTextContent("192.0.2.9:8444");
    expect(row).toHaveTextContent("2026");
  });

  it("marks a clock above 5 s as a warning, above 15 s as critical, and says when it is unknown", async () => {
    fakeApi(
      view({
        clocks: [
          { node_id: LANGRISHE, name: "langrishe", known: true, offset_ms: 6_000 },
          { node_id: STAR, name: "star", known: true, offset_ms: -15_500 },
        ],
      }),
    );
    renderPage(<ClusterPage />);
    expect(await screen.findByTestId("clock-critical-star")).toBeInTheDocument();
    expect(screen.getByTestId("clock-warn-langrishe")).toBeInTheDocument();
    expect(screen.getByTestId("member-star")).toHaveTextContent("−15.500 s");
    expect(clockLevel(5_000)).toBe("ok");
    expect(clockLevel(15_000)).toBe("warn");
    expect(clockLevel(-15_001)).toBe("critical");
  });

  it("says when a member's clock is unknown, with the note", async () => {
    fakeApi(view({ clocks: [{ node_id: STAR, name: "star", known: false, note: "no answer yet" }] }));
    renderPage(<ClusterPage />);
    expect(await screen.findByTestId("clock-unknown-star")).toHaveTextContent("unknown: no answer yet");
  });

  it("shows the pins in an expandable row", async () => {
    fakeApi(view({ members: [member({ next_pin: "sha256:" + "d".repeat(64) })] }));
    renderPage(<ClusterPage />);
    await screen.findByTestId("member-smith");
    expect(screen.queryByTestId("pins-smith")).not.toBeInTheDocument();
    await userEvent.setup().click(screen.getByRole("button", { name: "Show pins" }));
    const pins = screen.getByTestId("pins-smith");
    expect(pins).toHaveTextContent("a".repeat(64));
    expect(pins).toHaveTextContent("b".repeat(64));
    expect(pins).toHaveTextContent("d".repeat(64));
  });

  it("shows what removals and rotations wait for, and who has not applied the last removal", async () => {
    fakeApi(view({ removals: ["wu: waits for star"], rotations: ["star: waits for the leader"], unapplied_removal: ["langrishe"] }));
    renderPage(<ClusterPage />);
    expect(await screen.findByText("wu: waits for star")).toBeInTheDocument();
    expect(screen.getByText("star: waits for the leader")).toBeInTheDocument();
    expect(screen.getByTestId("unapplied-removal")).toHaveTextContent("langrishe");
  });
});

describe("ClusterPage: every state has its text (D3)", () => {
  it("no leader known", async () => {
    fakeApi(view({ leader_known: false, leader_id: undefined, leader_name: undefined }));
    renderPage(<ClusterPage />);
    expect(await screen.findByTestId("state-no-leader")).toHaveTextContent("does not know a leader");
    expect(screen.getByTestId("leader")).toHaveTextContent("no leader known");
  });

  it("this node joining, with the phase and the message", async () => {
    fakeApi(
      view({
        leader_known: false,
        leader_id: undefined,
        leader_name: undefined,
        members: [],
        joining: { phase: "catching_up", cluster_id: "c0c0", message: "waiting for the leader" },
      }),
    );
    renderPage(<ClusterPage />);
    const n = await screen.findByTestId("state-joining");
    expect(n).toHaveTextContent("catching_up");
    expect(n).toHaveTextContent("waiting for the leader");
  });

  it("this node removed, when and how", async () => {
    fakeApi(view({ removed: { cluster_id: "c0c0", at: "2026-12-01T10:00:00Z", how: "removed by smith" } }));
    renderPage(<ClusterPage />);
    const n = await screen.findByTestId("state-removed");
    expect(n).toHaveTextContent("removed by smith");
    expect(n).toHaveTextContent("2026");
    expect(screen.queryByTestId("member-smith")).not.toBeInTheDocument();
  });

  it("the state machine stopped at an index", async () => {
    fakeApi(view({ state_machine_stopped_at: 4711 }));
    renderPage(<ClusterPage />);
    expect(await screen.findByTestId("state-stopped")).toHaveTextContent("log index 4711");
  });

  it("503 no_quorum because skep-cluster does not answer", async () => {
    fakeApi({
      "GET /api/v1/cluster": {
        status: 503,
        body: { error: { code: "no_quorum", message: "skep-cluster's status cannot be read", details: { outcome: "not_written" } } },
      },
    });
    renderPage(<ClusterPage />);
    const n = await screen.findByTestId("state-unreadable");
    expect(n).toHaveTextContent("skep-cluster does not answer on this node");
    // It is a read: nothing about writing (F5).
    expect(n).not.toHaveTextContent("Nothing was written");
  });

  it("a single host that is a cluster of one", async () => {
    fakeApi(view({ members: [member({ address: "" })], clocks: [] }));
    renderPage(<ClusterPage />);
    const n = await screen.findByTestId("state-single");
    expect(n).toHaveTextContent("cluster of one");
    // The guide's procedure by its title, not two commands that are not all of it (F4).
    expect(n).toHaveTextContent('"Joining hosts into a cluster, and removing them" in the cluster guide');
    expect(n).not.toHaveTextContent("join-request");
    expect(n).not.toHaveTextContent("cluster admit");
  });
});

describe("ClusterPage: maintenance (D4, D5)", () => {
  it("is not offered to a viewer", async () => {
    fakeApi(view(), { permissions: VIEWER });
    renderPage(<ClusterPage />);
    await screen.findByTestId("member-star");
    expect(screen.queryByRole("button", { name: /Maintenance/ })).not.toBeInTheDocument();
  });

  it("asks first, naming the node and what maintenance does, then sends one POST and reads the view again", async () => {
    const calls = fakeApi({
      ...view(),
      "POST /api/v1/cluster/members/star/maintenance": {
        status: 200,
        body: { node_id: STAR, name: "star", maintenance: true, cluster_id: "c", op_id: "op1", outcome: "applied" },
      },
    });
    renderPage(<ClusterPage />);
    await screen.findByTestId("member-star");
    const user = userEvent.setup();
    await user.click(within(screen.getByTestId("member-star")).getByRole("button", { name: "Maintenance on" }));
    const dialog = screen.getByRole("dialog", { name: "Put star into maintenance?" });
    expect(dialog).toHaveTextContent("refuses every new task except guest stops");
    expect(dialog).toHaveTextContent("Tasks that are already running go on");
    const before = clusterReads(calls).length;
    await user.click(within(dialog).getByRole("button", { name: "Put into maintenance" }));
    expect(await screen.findByTestId("maintenance-result")).toHaveTextContent("star is now in maintenance.");
    expect(calls.filter((c) => c.key.includes("/maintenance"))).toHaveLength(1);
    await waitFor(() => expect(clusterReads(calls).length).toBeGreaterThan(before));
    // The reload is the user's: not a background request.
    expect(clusterReads(calls).at(-1)?.headers[BACKGROUND_HEADER]).toBeUndefined();
  });

  it("sends nothing when cancelled", async () => {
    const calls = fakeApi(view());
    renderPage(<ClusterPage />);
    await screen.findByTestId("member-star");
    const user = userEvent.setup();
    await user.click(within(screen.getByTestId("member-star")).getByRole("button", { name: "Maintenance on" }));
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(calls.filter((c) => c.key.includes("/maintenance"))).toHaveLength(0);
  });

  it("sends one request for a double click", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => (release = r));
    const calls = fakeApi({
      ...view(),
      "POST /api/v1/cluster/members/star/maintenance": async () => {
        await gate;
        return { status: 200, body: { node_id: STAR, name: "star", maintenance: true, cluster_id: "c", op_id: "op1", outcome: "applied" } };
      },
    });
    renderPage(<ClusterPage />);
    await screen.findByTestId("member-star");
    const user = userEvent.setup();
    await user.click(within(screen.getByTestId("member-star")).getByRole("button", { name: "Maintenance on" }));
    await user.dblClick(within(screen.getByRole("dialog")).getByRole("button", { name: "Put into maintenance" }));
    act(() => release());
    await screen.findByTestId("maintenance-result");
    expect(calls.filter((c) => c.key.includes("/maintenance"))).toHaveLength(1);
  });

  it("after an unknown outcome says so, reads the view again, and does not repeat the call", async () => {
    const calls = fakeApi({
      ...view(),
      "POST /api/v1/cluster/members/star/maintenance": {
        status: 503,
        body: {
          error: {
            code: "no_quorum",
            message: "the request was sent to skep-cluster and no answer came; whether it was written is unknown",
            details: { outcome: "unknown" },
          },
        },
      },
    });
    renderPage(<ClusterPage />);
    await screen.findByTestId("member-star");
    const user = userEvent.setup();
    await user.click(within(screen.getByTestId("member-star")).getByRole("button", { name: "Maintenance on" }));
    const before = clusterReads(calls).length;
    await user.click(screen.getByRole("button", { name: "Put into maintenance" }));
    const err = await screen.findByTestId("maintenance-error");
    expect(err).toHaveTextContent("The outcome is unknown");
    expect(err).toHaveTextContent("It was not repeated");
    await waitFor(() => expect(clusterReads(calls).length).toBeGreaterThan(before));
    expect(calls.filter((c) => c.key.includes("/maintenance"))).toHaveLength(1);
  });

  it("shows the server's reason for 409 cluster_refused", async () => {
    fakeApi({
      ...view(),
      "POST /api/v1/cluster/members/star/maintenance": {
        status: 409,
        body: { error: { code: "cluster_refused", message: "the cluster refused (refused): star is being removed" } },
      },
    });
    renderPage(<ClusterPage />);
    await screen.findByTestId("member-star");
    const user = userEvent.setup();
    await user.click(within(screen.getByTestId("member-star")).getByRole("button", { name: "Maintenance on" }));
    await user.click(screen.getByRole("button", { name: "Put into maintenance" }));
    const err = await screen.findByTestId("maintenance-error");
    expect(err).toHaveTextContent("The cluster refused");
    expect(err).toHaveTextContent("star is being removed");
  });

  it("shows that nothing was written for 503 no_quorum", async () => {
    fakeApi({
      ...view({ leader_known: false, leader_id: undefined, leader_name: undefined }),
      "POST /api/v1/cluster/members/star/maintenance": {
        status: 503,
        body: { error: { code: "no_quorum", message: "this node has no quorum", details: { reason: "no_quorum", outcome: "not_written" } } },
        headers: { "Skep-Quorum": "none" },
      },
    });
    renderPage(<ClusterPage />);
    await screen.findByTestId("member-star");
    const user = userEvent.setup();
    // The button is enabled without quorum (D8).
    const button = within(screen.getByTestId("member-star")).getByRole("button", { name: "Maintenance on" });
    expect(button).toBeEnabled();
    await user.click(button);
    await user.click(screen.getByRole("button", { name: "Put into maintenance" }));
    const err = await screen.findByTestId("maintenance-error");
    expect(err).toHaveTextContent("Refused: this node has no quorum");
    expect(err).toHaveTextContent("Nothing was written");
  });
});

describe("ClusterPage: the guests (D9)", () => {
  it("lists them with the owner and the badge; every present guest is a link (web run W2, D6)", async () => {
    fakeApi({
      ...view(),
      "GET /api/v1/cluster/guests": {
        status: 200,
        body: {
          cluster_id: "c",
          guests_index: 3,
          items: [
            guest(),
            guest({ id: "55555555-5555-4555-8555-555555555555", name: "db", kind: "vm", owner: { node_id: STAR, node_name: "star" } }),
            guest({ id: "66666666-6666-4666-8666-666666666666", name: "web1", owner: { node_id: STAR, node_name: "star" }, flagged: true }),
            guest({ id: undefined, name: "new", kind: "vm", state: "creating" }),
          ],
        },
      },
    });
    renderPage(<ClusterPage />);
    await screen.findAllByRole("link", { name: "web1" });
    const web1 = screen.getAllByRole("link", { name: "web1" }).map((l) => l.getAttribute("href"));
    expect(web1).toEqual(["/containers/44444444-4444-4444-8444-444444444444", "/containers/66666666-6666-4666-8666-666666666666"]);
    // Another node's guest is a link too; its page goes to its owner.
    expect(screen.getByRole("link", { name: "db" })).toHaveAttribute("href", "/vms/55555555-5555-4555-8555-555555555555");
    expect(screen.getAllByTestId("duplicate-name")).toHaveLength(1);
    expect(screen.getByText("creating")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "new" })).not.toBeInTheDocument();
  });

  it("says when the cluster has none", async () => {
    fakeApi(view());
    renderPage(<ClusterPage />);
    expect(await screen.findByTestId("guests-empty")).toHaveTextContent("The cluster has no guests.");
  });

  it("names the permissions it needs and does not ask without them", async () => {
    const calls = fakeApi(view(), { permissions: ["system:read", "vm:read"] });
    renderPage(<ClusterPage />);
    expect(await screen.findByTestId("guests-need-permissions")).toHaveTextContent("vm:read and container:read");
    expect(calls.some((c) => c.key === "GET /api/v1/cluster/guests")).toBe(false);
  });
});

describe("ClusterPage: refresh (D11)", () => {
  it("refreshes every 10 s as background requests", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const calls = fakeApi(view());
    renderPage(<ClusterPage />);
    await screen.findByTestId("member-star");
    const first = clusterReads(calls).length;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(CLUSTER_REFRESH_MS + 50);
    });
    await waitFor(() => expect(clusterReads(calls).length).toBeGreaterThan(first));
    const timed = clusterReads(calls).slice(first);
    expect(timed.every((c) => c.headers[BACKGROUND_HEADER] === "1")).toBe(true);
    const guests = calls.filter((c) => c.key === "GET /api/v1/cluster/guests");
    expect(guests.length).toBeGreaterThan(1);
    expect(guests.slice(1).every((c) => c.headers[BACKGROUND_HEADER] === "1")).toBe(true);
  });
});
