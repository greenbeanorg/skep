// "Backups and replicas" (ADR 0014, step 9a-4, D13 to D20): what the
// selected node holds of backups and replication, one node at a time. It
// follows the node selector: its address keeps node=, and its three lists
// are read with it. Each list refreshes every 30 s in the background, and
// at once after each action on the page.

import { useCallback, useMemo } from "react";

import { api } from "@/api/client";
import { useQuery } from "@/api/hooks";
import type { BackupList, ClusterGuestList, NodeReplicaList, SetAsideList, System } from "@/api/types";
import { useClusterNodes, useNodeQuery } from "@/app/node";
import { useNodeScope } from "@/app/nodescope";
import { useSystem } from "@/app/system";
import { PageHeader } from "@/components/page";
import { Notice } from "@/components/ui/notice";
import { LEVEL_TEXT, LIST_REFRESH_MS, useBelowLevel2 } from "@/pages/guests/common";

import { FilesSection } from "./FilesSection";
import { ReplicasSection, SetAsideSection } from "./HeldSections";
import { guestsById } from "./shared";

/** The health checks the page names when they fail (D20). */
export const PAGE_CHECKS = ["backup", "backup_jobs", "set_aside", "replication"] as const;

/** The four checks' names in words (review fix F9). */
export const CHECK_TEXT: Record<(typeof PAGE_CHECKS)[number], string> = {
  backup: "Backup directory",
  backup_jobs: "Daily backups",
  set_aside: "Set-aside copies",
  replication: "Replication",
};

/** The page's failing checks, each with its own words. */
export function failingChecks(sys: System | undefined): { name: string; words: string; status: string }[] {
  const checks = sys?.health?.checks ?? {};
  return PAGE_CHECKS.flatMap((name) => {
    const c = checks[name];
    return c && c.status !== "ok" ? [{ name, words: c.error ?? "", status: c.status }] : [];
  });
}

export function BackupsPage() {
  const scope = useNodeScope();
  const { homeId, members } = useClusterNodes();
  const system = useSystem();
  const node = scope.node;
  const nodeName = scope.label;
  const nodeId = node ? (members.find((m) => m.name === node || m.id === node)?.id ?? undefined) : homeId;

  const opts = { refreshMs: LIST_REFRESH_MS };
  const backups = useNodeQuery<BackupList>("backups", (o) => api.backups(o), opts);
  const setAside = useNodeQuery<SetAsideList>("set-aside", (o) => api.setAside(o), opts);
  const replicas = useNodeQuery<NodeReplicaList>("replicas", (o) => api.replicas(o), opts);
  const guests = useQuery<ClusterGuestList>("cluster-guests:backups", (o) => api.clusterGuests(o), opts);
  const byId = useMemo(() => guestsById(guests.data?.items), [guests.data]);

  const reloadAll = useCallback(() => {
    backups.reload();
    setAside.reload();
    replicas.reload();
    guests.reload();
  }, [backups, setAside, replicas, guests]);

  const failing = failingChecks(system.data);
  const below = useBelowLevel2();
  return (
    <>
      <PageHeader
        title={node ? `Backups and replicas on ${nodeName ?? node}` : "Backups and replicas"}
        description="The backup files of this node's backup directory, the set-aside copies it keeps, and the replicas it holds. One node at a time: choose another in the node selector."
      />
      {below ? (
        <Notice tone="info" title="Not available yet" className="mb-4" data-testid="level-note">
          {LEVEL_TEXT}
        </Notice>
      ) : null}
      {failing.length > 0 ? (
        <Notice tone="warn" title="Needs attention" className="mb-4" data-testid="health-notice">
          {failing.map((c) => (
            <p key={c.name} data-check={c.name}>
              <span className="font-medium">{CHECK_TEXT[c.name as (typeof PAGE_CHECKS)[number]] ?? c.name}</span>
              {c.words ? <>: {c.words}</> : ` is ${c.status}`}
            </p>
          ))}
        </Notice>
      ) : null}
      <div className="space-y-4">
        <FilesSection
          list={backups.data}
          error={backups.error}
          reload={backups.reload}
          guests={byId}
          nodeId={nodeId}
          nodeName={nodeName}
          node={node}
          onChanged={reloadAll}
        />
        <SetAsideSection
          list={setAside.data}
          error={setAside.error}
          reload={() => {
            setAside.reload();
            guests.reload();
          }}
          node={node}
          nodeName={nodeName}
        />
        <ReplicasSection list={replicas.data} error={replicas.error} reload={replicas.reload} node={node} nodeName={nodeName} />
      </div>
    </>
  );
}
