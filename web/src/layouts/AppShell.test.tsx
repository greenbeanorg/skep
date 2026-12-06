import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { request } from "@/api/client";
import { resetQuorum } from "@/app/quorum";
import { fakeApi, renderShell, type Reply } from "@/pages/cluster/testing";

const NONE = { "Skep-Quorum": "none" };

afterEach(() => {
  resetQuorum();
  vi.unstubAllGlobals();
});

describe("the banners (web run W1, D6, D7)", () => {
  it("shows neither with quorum and a normal session", async () => {
    fakeApi({});
    const { stop } = renderShell(<div data-testid="page" />);
    await screen.findByTestId("page");
    await waitFor(() => expect(screen.getByText("smith")).toBeInTheDocument());
    expect(screen.queryByTestId("degraded-banner")).not.toBeInTheDocument();
    expect(screen.queryByTestId("no-quorum-banner")).not.toBeInTheDocument();
    stop();
  });

  it("shows the degraded-session banner alone, with the session's end", async () => {
    fakeApi({}, { degraded: true, expiresAt: "2026-12-05T13:00:00Z" });
    const { stop } = renderShell(<div data-testid="page" />);
    const banner = await screen.findByTestId("degraded-banner");
    expect(banner).toHaveTextContent("You logged in while the cluster had no quorum");
    expect(banner).toHaveTextContent("may only read, run power actions and cancel tasks");
    expect(banner).toHaveTextContent("Log in again once the cluster has quorum");
    expect(banner).toHaveTextContent("2026");
    expect(screen.queryByTestId("no-quorum-banner")).not.toBeInTheDocument();
    stop();
  });

  it("shows the no-quorum banner alone while answers carry the header, and clears it with the first answer without", async () => {
    let none = true;
    const system = (): Reply => ({
      status: 200,
      body: { node_id: "n1", hostname: "smith", os: { name: "FreeBSD", release: "15.1" }, production_host: true },
      headers: none ? NONE : {},
    });
    fakeApi({ "GET /api/v1/system": system, "GET /api/v1/auth/session": () => ({ status: 200, body: sessionBody(), headers: none ? NONE : {} }) });
    const { stop } = renderShell(<div data-testid="page" />);
    const banner = await screen.findByTestId("no-quorum-banner");
    expect(banner).toHaveTextContent("This node has no quorum");
    expect(banner).toHaveTextContent("nothing is written");
    expect(screen.queryByTestId("degraded-banner")).not.toBeInTheDocument();
    none = false;
    // The next authenticated answer, without the header.
    await request("/auth/session");
    await waitFor(() => expect(screen.queryByTestId("no-quorum-banner")).not.toBeInTheDocument());
    stop();
  });

  it("shows both, the degraded one first", async () => {
    fakeApi(
      {
        "GET /api/v1/system": {
          status: 200,
          body: { node_id: "n1", hostname: "smith", os: { name: "FreeBSD", release: "15.1" }, production_host: true },
          headers: NONE,
        },
      },
      { degraded: true },
    );
    const { stop } = renderShell(<div data-testid="page" />);
    const quorum = await screen.findByTestId("no-quorum-banner");
    const degraded = screen.getByTestId("degraded-banner");
    expect(degraded.compareDocumentPosition(quorum) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    stop();
  });
});

function sessionBody() {
  return {
    user: { id: "u1", username: "admin", display_name: "", role: "admin", disabled: false, created_at: "", updated_at: "" },
    session: { kind: "cookie", created_at: "", expires_at: "2099-01-01T00:00:00Z", idle_timeout_seconds: 1800, degraded: false },
    permissions: ["*"],
  };
}
