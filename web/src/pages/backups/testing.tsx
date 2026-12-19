// Fixtures and a render helper for the tests of step 9a-4 (ADR 0014): the
// documents as the API gives them (api/openapi.yaml), and refusals copied
// from the Go code (docs/decisions/0014-evidence/9a4-facts-20261215.md,
// R7). Rendered in the app shell, as the app does, so that the node
// selector and the cluster's feature level are there.

import { render } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";

import type {
  BackupFile,
  BackupJobView,
  BackupList,
  NodeReplica,
  NodeReplicaList,
  ReplicationView,
  SetAsideCopy,
  SetAsideList,
} from "@/api/types";
import { connectQuorum } from "@/app/quorum";
import { SessionProvider, useSession } from "@/app/session";
import { SystemProvider } from "@/app/system";
import { ThemeProvider } from "@/app/theme";
import { AppShell } from "@/layouts/AppShell";
import { cluster, LANGRISHE, SELF, STAR, type Reply } from "@/pages/cluster/testing";
import { BackupsPage } from "@/pages/backups/BackupsPage";
import { ContainerDetailPage } from "@/pages/containers/ContainerDetailPage";
import { ContainersPage } from "@/pages/containers/ContainersPage";
import { jail } from "@/pages/containers/fixtures";
import { VMDetailPage } from "@/pages/vms/VMDetailPage";
import { VMsPage } from "@/pages/vms/VMsPage";

export { LANGRISHE, SELF, STAR };

/** The jail of the tests, owned by smith (the node logged in to). */
export const J = jail({ id: "6c1f3c43-6a51-4bc0-9f6e-1a7f0c1d2e3f", name: "w4-j1" });
export const JP = `/api/v1/containers/${J.id}`;

/** Permissions of the three roles as the tests use them. */
export const VIEWER = ["system:read", "node:read", "task:read", "vm:read", "container:read", "storage:read"];
export const OPERATOR = [...VIEWER, "vm:power", "container:power", "vm:write", "container:write", "task:cancel", "vm:snapshot", "container:snapshot"];
export const ADMIN = ["*"];

/** GET /cluster at level 2 (step 9a-4 needs it). */
export const CLUSTER2 = cluster({ feature_level: 2, max_feature_level: 2 });

export function replicationView(over: Partial<ReplicationView> = {}): ReplicationView {
  return { guest_id: J.id, setting: null, replica_ready: null, replica: null, ...over } as ReplicationView;
}

/** A guest replicated to star every 15 minutes, its replica ready. */
export function replicated(over: Partial<ReplicationView> = {}): ReplicationView {
  return replicationView({
    setting: { target: STAR, target_name: "star", interval_s: 900 },
    replica_ready: { ready: true, base: "skep-repl-20261215T100000Z", missing_bridges: [] },
    replica: {
      guest_id: J.id,
      state: "ready",
      base: { snapshot: "skep-repl-20261215T100000Z", guids: ["1"] },
      received_at: "2026-12-15T10:00:05Z",
      bytes: 31_457_280,
      missing_bridges: [],
    },
    schedule: {
      last_run: { task_id: "t-r1", status: "succeeded", started_at: "2026-12-15T10:00:00Z", finished_at: "2026-12-15T10:00:06Z", mode: "increment" },
      last_accepted_at: "2026-12-15T10:00:00Z",
      age_s: 120,
      late: false,
      next_run_at: "2026-12-15T10:15:00Z",
      waiting: "",
      waiting_message: "",
      failures_in_a_row: 0,
      next_mode: "increment",
    },
    ...over,
  } as Partial<ReplicationView>);
}

export function jobView(over: Partial<BackupJobView> = {}): BackupJobView {
  return {
    guest_id: J.id,
    job: null,
    daily_hour: 2,
    schedule: { last_daily: null, next_run_at: null, waiting: "", waiting_message: "", failures_in_a_row: 0, last_refusal: null },
    ...over,
  } as BackupJobView;
}

export function backupFile(over: Partial<BackupFile> = {}): BackupFile {
  return {
    path: `${J.id}/w4-j1-20261215T100000Z-0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22.skepbak`,
    size_bytes: 33_554_432,
    modified: "2026-12-15T10:00:10Z",
    backup_id: "0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22",
    guest_id: J.id,
    kind: "container",
    name: "w4-j1",
    created: "2026-12-15T10:00:00Z",
    node_id: SELF,
    node_name: "smith",
    version: "0.3.0-dev",
    snapshot: "skep-backup-20261215T100000Z",
    datasets: [{ role: "root", type: "filesystem", pool: "zroot", bytes: 33_554_432 }],
    ...over,
  } as BackupFile;
}

export function backupList(items: BackupFile[] = [], over: Partial<BackupList> = {}): BackupList {
  return {
    node_id: SELF,
    node_name: "smith",
    configured: true,
    directory: { directory: "/var/skep-backup", ok: true, at: "2026-12-15T10:00:00Z" },
    items,
    unfinished: [],
    ...over,
  } as BackupList;
}

export function setAsideCopy(over: Partial<SetAsideCopy> = {}): SetAsideCopy {
  return {
    id: "aaaaaaaa-0000-4000-8000-000000000001",
    guest_id: J.id,
    guest_name: "w4-j1",
    kind: "container",
    reason: "restore",
    backup_id: "0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22",
    task_id: "aaaaaaaa-0000-4000-8000-000000000001",
    set_aside_at: "2026-12-15T11:00:00Z",
    pool: "zroot",
    dataset: "zroot/skep/setaside/aaaaaaaa-0000-4000-8000-000000000001",
    used_bytes: 31_457_280,
    guest_exists: true,
    ...over,
  } as SetAsideCopy;
}

export function setAsideList(items: SetAsideCopy[] = [], unfinished: SetAsideCopy[] = []): SetAsideList {
  return { node_id: SELF, node_name: "smith", items, unfinished } as SetAsideList;
}

export function replica(over: Partial<NodeReplica> = {}): NodeReplica {
  return {
    guest_id: J.id,
    kind: "container",
    name: "w4-j1",
    state: "ready",
    base: "skep-repl-20261215T100000Z",
    received_at: "2026-12-15T10:00:05Z",
    bytes: 31_457_280,
    missing_bridges: [],
    origin_node: LANGRISHE,
    origin_name: "langrishe",
    role: "target",
    ...over,
  } as NodeReplica;
}

export function replicaList(items: NodeReplica[] = []): NodeReplicaList {
  return { node_id: SELF, items } as NodeReplicaList;
}

export function task(id: string, over: Record<string, unknown> = {}) {
  return {
    id,
    node_id: SELF,
    type: "guest.backup",
    status: "pending",
    actor: { id: "u1", name: "admin" },
    cancellable: false,
    created_at: "2026-12-15T10:00:00Z",
    ...over,
  };
}

/** A refusal as the API answers it: 409 with details.reason. */
export function refusal(code: string, reason: string, message: string, details: Record<string, unknown> = {}): Reply {
  return { status: 409, body: { error: { code, message, request_id: "r-1", details: { reason, ...details } } } };
}

function WhenLoggedIn({ children }: { children: ReactNode }) {
  const { state } = useSession();
  return state.status === "authenticated" ? children : null;
}

function Address() {
  const l = useLocation();
  return <div data-testid="address">{l.pathname + l.search}</div>;
}

/** Renders the app shell at `path` with the guest pages and "Backups and replicas". */
export function renderApp(path: string) {
  const stop = connectQuorum();
  const result = render(
    <ThemeProvider>
      <MemoryRouter initialEntries={[path]}>
        <SessionProvider>
          <WhenLoggedIn>
            <SystemProvider enabled>
              <Address />
              <Routes>
                <Route element={<AppShell />}>
                  <Route path="containers/:id" element={<ContainerDetailPage />} />
                  <Route path="vms/:id" element={<VMDetailPage />} />
                  <Route path="backups" element={<BackupsPage />} />
                  <Route path="containers" element={<ContainersPage />} />
                  <Route path="vms" element={<VMsPage />} />
                  <Route path="*" element={<div data-testid="elsewhere" />} />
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
