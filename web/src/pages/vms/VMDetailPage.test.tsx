import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { VM } from "@/api/types";

import { fakeApi, renderAt } from "../containers/testing";
import { VMDetailPage } from "./VMDetailPage";

const ID = "0b0b6f4e-5d0c-4a52-9a43-0d2f8a1f3c11";
const BASE = `/api/v1/vms/${ID}`;
const ADMIN = ["system:read", "vm:read", "vm:write", "vm:power", "storage:read", "task:read"];

function vm(state: string): VM {
  return {
    id: ID,
    name: "web1",
    description: "",
    engine: "bhyve",
    firmware: "uefi",
    cpu_count: 1,
    memory_bytes: 1 << 30,
    provisioned: true,
    desired_state: "stopped",
    drift: false,
    observed: { state },
    node_id: "n1",
    config: {},
    disks: [
      { id: "d0", slot: 0, bus: "virtio-blk", read_only: false, pool: "skeptest", pool_type: "zfs", size_bytes: 8 << 30 },
      { id: "d1", slot: 1, bus: "ahci-cd", read_only: true, media: "install.iso" },
    ],
    nics: [],
    created_at: "2026-11-15T00:00:00Z",
    updated_at: "2026-11-15T00:00:00Z",
  } as unknown as VM;
}

function task(status: string) {
  return { id: "t1", type: "vm.stop", status, resource_type: "vm", resource_id: ID, created_at: "2026-11-15T00:00:00Z" };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("VMDetailPage media", () => {
  // The browser test's "Detach" failure: the VM reads stopped before its
  // stop task has ended, and the agent refuses a media change with
  // resource_busy until it has. Detach waits for the task.
  it("keeps Detach disabled until the stop task has ended", async () => {
    let state = "running";
    let taskStatus = "running";
    fakeApi(ADMIN, {
      [`GET ${BASE}`]: () => ({ status: 200, body: vm(state) }),
      [`GET ${BASE}/snapshots`]: { status: 200, body: { items: [] } },
      "GET /api/v1/storage/media": { status: 200, body: { items: [] } },
      [`POST ${BASE}/actions`]: () => {
        state = "stopped"; // observed before the task ends
        return { status: 202, body: task("pending") };
      },
      "GET /api/v1/tasks/t1": () => ({ status: 200, body: task(taskStatus) }),
    });
    renderAt(<VMDetailPage />, `/vms/${ID}`, "/vms/:id");
    await userEvent.click(await screen.findByRole("button", { name: "Stop", exact: true }));
    const detach = await screen.findByRole("button", { name: "Detach" });
    expect(detach).toBeDisabled();
    taskStatus = "succeeded";
    await waitFor(() => expect(screen.getByRole("button", { name: "Detach" })).toBeEnabled(), { timeout: 5_000 });
  });
});
