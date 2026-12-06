import { screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { fakeApi, guest, renderPage } from "@/pages/cluster/testing";
import { ContainerDetailPage } from "@/pages/containers/ContainerDetailPage";
import { jail } from "@/pages/containers/fixtures";
import { ContainersPage } from "@/pages/containers/ContainersPage";

const J = jail();
const LIST = { "GET /api/v1/containers?limit=200": { status: 200, body: { items: [J] } } };
const GUESTS = (flagged: boolean) => ({
  "GET /api/v1/cluster/guests": { status: 200, body: { cluster_id: "c", guests_index: 1, items: [guest({ id: J.id, flagged })] } },
});
const READ = ["system:read", "vm:read", "container:read"];

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("the duplicate-name badge (D9)", () => {
  it("is on the list for a flagged guest", async () => {
    fakeApi({ ...LIST, ...GUESTS(true) }, { permissions: READ });
    renderPage(<ContainersPage />);
    await screen.findByRole("link", { name: J.name });
    expect(await screen.findByTestId("duplicate-name")).toHaveTextContent("duplicate name");
  });

  it("is not there for a guest that is not flagged", async () => {
    const calls = fakeApi({ ...LIST, ...GUESTS(false) }, { permissions: READ });
    renderPage(<ContainersPage />);
    await screen.findByRole("link", { name: J.name });
    await vi.waitFor(() => expect(calls.some((c) => c.key === "GET /api/v1/cluster/guests")).toBe(true));
    expect(screen.queryByTestId("duplicate-name")).not.toBeInTheDocument();
  });

  it("is on the detail page for a flagged guest", async () => {
    fakeApi({ [`GET /api/v1/containers/${J.id}`]: { status: 200, body: J }, ...GUESTS(true) }, { permissions: READ });
    renderPage(<ContainerDetailPage />, `/containers/${J.id}`, "/containers/:id");
    expect(await screen.findByTestId("duplicate-name")).toBeInTheDocument();
  });

  it("leaves the page as it was when the inventory cannot be read", async () => {
    fakeApi(
      {
        ...LIST,
        "GET /api/v1/cluster/guests": { status: 503, body: { error: { code: "no_quorum", message: "m", details: { outcome: "not_written" } } } },
      },
      { permissions: READ },
    );
    renderPage(<ContainersPage />);
    expect(await screen.findByRole("link", { name: J.name })).toBeInTheDocument();
    expect(screen.queryByTestId("duplicate-name")).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("is not asked for without vm:read", async () => {
    const calls = fakeApi({ ...LIST, ...GUESTS(true) }, { permissions: ["system:read", "container:read"] });
    renderPage(<ContainersPage />);
    await screen.findByRole("link", { name: J.name });
    expect(calls.some((c) => c.key === "GET /api/v1/cluster/guests")).toBe(false);
  });
});
