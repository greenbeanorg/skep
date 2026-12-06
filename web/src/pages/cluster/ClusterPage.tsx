import { useRef, useState } from "react";

import { api, toApiError, type ApiError } from "@/api/client";
import { useCluster } from "@/api/hooks";
import { PERMISSIONS, type Cluster, type ClusterMaintenance, type ClusterMember } from "@/api/types";
import { useSession } from "@/app/session";
import { ErrorNotice } from "@/components/errors";
import { Fact, Facts, LoadingCards, PageHeader, RefreshButton } from "@/components/page";
import { HealthBadge } from "@/components/status";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Notice } from "@/components/ui/notice";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { formatDateTime } from "@/lib/format";

import { clusterUnreadable, failingChecks, isClusterOfOne, leaderLabel } from "./cluster";
import { GuestsSection } from "./GuestsSection";
import { MaintenanceDialog } from "./MaintenanceDialog";
import { MembersTable } from "./MembersTable";

type Result = { kind: "ok"; text: string } | { kind: "error"; error: ApiError };

function describeMaintenance(res: ClusterMaintenance): string {
  const what = res.maintenance ? "in maintenance" : "out of maintenance";
  switch (res.outcome) {
    case "unchanged":
      return `${res.name} already was ${what}; nothing changed.`;
    case "duplicate":
      return `The cluster had already applied this request: ${res.name} is ${what}.`;
    default:
      return `${res.name} is now ${what}.`;
  }
}

/** The states of the node that come before everything else (web run W1, D3). */
function StateNotices({ cluster }: { cluster: Cluster }) {
  return (
    <>
      {cluster.joining ? (
        <Notice tone="info" title="This node is joining a cluster" className="mb-4" data-testid="state-joining">
          <p>
            Joining cluster <span className="font-mono">{cluster.joining.cluster_id}</span>: {cluster.joining.phase}
            {cluster.joining.message ? ` — ${cluster.joining.message}` : ""}.
          </p>
        </Notice>
      ) : null}
      {cluster.state_machine_stopped_at ? (
        <Notice tone="bad" title="The state machine has stopped" className="mb-4" data-testid="state-stopped">
          <p>
            This node's replicated state machine stopped at log index {cluster.state_machine_stopped_at}: the entry there
            is one this build cannot apply. What this page shows is the state before that entry. Upgrade this node to the
            build the other members run; see the cluster guide.
          </p>
        </Notice>
      ) : null}
      {!cluster.leader_known && !cluster.joining ? (
        <Notice tone="warn" title="No leader known" className="mb-4" data-testid="state-no-leader">
          <p>
            This node does not know a leader of the cluster now. Until one is elected nothing can be written to the
            cluster: maintenance, users and guest creation wait. Reads still work.
          </p>
        </Notice>
      ) : null}
      {isClusterOfOne(cluster) ? (
        <Notice tone="info" title="A cluster of one" className="mb-4" data-testid="state-single">
          <p>
            This host is a cluster of one: no other host has joined it. To add one, run{" "}
            <code className="font-mono">skep-cluster join-request</code> on the new host and{" "}
            <code className="font-mono">skepctl cluster admit REQUEST</code> here.
          </p>
        </Notice>
      ) : null}
    </>
  );
}

function Summary({ cluster }: { cluster: Cluster }) {
  const failing = failingChecks(cluster);
  return (
    <Card>
      <CardHeader>
        <div>
          <CardTitle>Cluster</CardTitle>
          <CardDescription>As {cluster.node_name} sees it</CardDescription>
        </div>
        <HealthBadge status={cluster.health.status} />
      </CardHeader>
      <CardContent>
        <Facts>
          <Fact label="Cluster ID" mono>
            {cluster.cluster_id}
          </Fact>
          <Fact label="Leader">
            <span data-testid="leader">{leaderLabel(cluster)}</span>
          </Fact>
          <Fact label="Epoch">
            <span data-testid="epoch">{cluster.epoch}</span>
          </Fact>
          <Fact label="Feature level">
            <span data-testid="feature-level">{cluster.feature_level}</span>
            <span className="text-muted-foreground"> · this build supports up to {cluster.max_feature_level}</span>
          </Fact>
          <Fact label="Build" mono>
            {cluster.build}
          </Fact>
          <Fact label="Health">
            <span data-testid="health">{cluster.health.status}</span>
          </Fact>
        </Facts>
        {failing.length > 0 ? (
          <Notice
            tone={cluster.health.status === "unavailable" ? "bad" : "warn"}
            title="Failing checks"
            className="mt-4"
            data-testid="failing-checks"
          >
            {failing.map((c) => (
              <p key={c.name}>
                <span className="font-medium">{c.name}</span> ({c.status}){c.error ? `: ${c.error}` : ""}
              </p>
            ))}
          </Notice>
        ) : null}
      </CardContent>
    </Card>
  );
}

function Waiting({ cluster }: { cluster: Cluster }) {
  const removals = cluster.removals ?? [];
  const rotations = cluster.rotations ?? [];
  const unapplied = cluster.unapplied_removal ?? [];
  if (removals.length + rotations.length + unapplied.length === 0) return null;
  return (
    <Card>
      <CardHeader>
        <div>
          <CardTitle>Under way</CardTitle>
          <CardDescription>What removals and key rotations wait for</CardDescription>
        </div>
      </CardHeader>
      <CardContent className="space-y-2 text-sm">
        {removals.map((r) => (
          <p key={`r:${r}`}>
            <span className="font-medium">Removal:</span> {r}
          </p>
        ))}
        {rotations.map((r) => (
          <p key={`k:${r}`}>
            <span className="font-medium">Key rotation:</span> {r}
          </p>
        ))}
        {unapplied.length > 0 ? (
          <p data-testid="unapplied-removal">
            <span className="font-medium">Not yet applied the last removal:</span> {unapplied.join(", ")}
          </p>
        ) : null}
      </CardContent>
    </Card>
  );
}

function Pendings({ cluster }: { cluster: Cluster }) {
  if (cluster.pending_admissions.length === 0) return null;
  return (
    <Card>
      <CardHeader>
        <div>
          <CardTitle>Pending admissions</CardTitle>
          <CardDescription>Hosts admitted that have not joined yet</CardDescription>
        </div>
      </CardHeader>
      <CardContent>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Address</TableHead>
              <TableHead>Pin</TableHead>
              <TableHead>Expires</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {cluster.pending_admissions.map((p) => (
              <TableRow key={p.node_id} data-testid={`pending-${p.name}`}>
                <TableCell className="font-medium">{p.name}</TableCell>
                <TableCell className="font-mono text-[0.8125rem]">{p.address}</TableCell>
                <TableCell className="font-mono text-xs break-all">{p.pin}</TableCell>
                <TableCell>{formatDateTime(p.expires_at)}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </CardContent>
    </Card>
  );
}

function Commands() {
  return (
    <Card>
      <CardHeader>
        <div>
          <CardTitle>Other changes</CardTitle>
          <CardDescription>Not in the web interface: they are made with skepctl (or the API)</CardDescription>
        </div>
      </CardHeader>
      <CardContent>
        <ul className="space-y-1.5 text-sm" data-testid="commands">
          <li>
            Admit a host: <code className="font-mono">skepctl cluster admit REQUEST</code>
          </li>
          <li>
            Withdraw a pending admission: <code className="font-mono">skepctl cluster withdraw NAME</code>
          </li>
          <li>
            Remove a member: <code className="font-mono">skepctl cluster remove NAME</code>
          </li>
          <li>
            Raise the feature level (cannot be undone): <code className="font-mono">skepctl cluster feature-level raise N</code>
          </li>
        </ul>
      </CardContent>
    </Card>
  );
}

/**
 * The cluster page (web run W1, D2 to D5, D9, D11): the cluster as this node
 * sees it, refreshed every 10 s in the background, and maintenance on and
 * off for a role with cluster:manage.
 */
export function ClusterPage() {
  const { can } = useSession();
  const canManage = can(PERMISSIONS.clusterManage);
  const cluster = useCluster();
  const [asked, setAsked] = useState<{ member: ClusterMember; on: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<Result | null>(null);
  // Set while the one maintenance request is under way: a second click, or a
  // double click before React has re-rendered, sends nothing (D5, V4).
  const inFlight = useRef(false);

  const confirm = async () => {
    if (!asked || inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    const { member, on } = asked;
    try {
      const res = await api.setMaintenance(member.name, on);
      setResult({ kind: "ok", text: describeMaintenance(res) });
    } catch (err) {
      // Never repeated here, whatever the outcome: an unknown outcome is
      // shown as such and the view below is read again.
      setResult({ kind: "error", error: toApiError(err) });
    } finally {
      inFlight.current = false;
      setBusy(false);
      setAsked(null);
      cluster.reload();
    }
  };

  const data = cluster.data;
  return (
    <>
      <PageHeader
        title="Cluster"
        description={data ? `The cluster as ${data.node_name} sees it.` : "The cluster as this node sees it."}
        actions={<RefreshButton onClick={cluster.reload} updatedAt={cluster.updatedAt} />}
      />

      {result?.kind === "ok" ? (
        <Notice tone="ok" title="Done" className="mb-4" data-testid="maintenance-result">
          <p>{result.text}</p>
        </Notice>
      ) : null}
      {result?.kind === "error" ? (
        <div data-testid="maintenance-error">
          <ErrorNotice error={result.error} />
        </div>
      ) : null}

      {cluster.error && clusterUnreadable(cluster.error) ? (
        <Notice tone="bad" title="skep-cluster does not answer on this node" className="mb-4" data-testid="state-unreadable">
          <p>
            skep-api cannot read the cluster's status from skep-cluster on this node, so this page cannot show the
            cluster. Nothing was written. Check the skep_cluster service on the host.
            {data ? " Showing the last data received." : ""}
          </p>
          <p className="mt-1 font-mono text-xs text-muted-foreground">{cluster.error.message}</p>
        </Notice>
      ) : cluster.error ? (
        <ErrorNotice error={cluster.error} onRetry={cluster.reload} stale={data !== undefined} />
      ) : null}
      {cluster.loading ? <LoadingCards count={2} /> : null}

      {data?.removed ? (
        <Notice tone="bad" title="This node was removed from its cluster" data-testid="state-removed">
          <p>
            {data.node_name} was removed from cluster <span className="font-mono">{data.removed.cluster_id}</span> at{" "}
            {formatDateTime(data.removed.at)} ({data.removed.how}). It is no longer a member and takes no part in the
            cluster. See the cluster guide for what to do with a removed node.
          </p>
        </Notice>
      ) : data ? (
        <>
          <StateNotices cluster={data} />
          <div className="grid gap-4">
            <Summary cluster={data} />
            <Card>
              <CardHeader>
                <div>
                  <CardTitle>Members</CardTitle>
                  <CardDescription>
                    {data.members.length} member{data.members.length === 1 ? "" : "s"}
                  </CardDescription>
                </div>
              </CardHeader>
              <CardContent>
                <MembersTable
                  cluster={data}
                  canManage={canManage}
                  onMaintenance={(member, on) => {
                    setResult(null);
                    setAsked({ member, on });
                  }}
                />
              </CardContent>
            </Card>
            <Pendings cluster={data} />
            <Waiting cluster={data} />
            <GuestsSection nodeId={data.node_id} />
            <Commands />
          </div>
        </>
      ) : null}

      {asked ? (
        <MaintenanceDialog
          member={asked.member}
          on={asked.on}
          busy={busy}
          onConfirm={() => void confirm()}
          onClose={() => {
            if (!inFlight.current) setAsked(null);
          }}
        />
      ) : null}
    </>
  );
}
