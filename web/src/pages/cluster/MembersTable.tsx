import { Fragment, useState } from "react";

import type { Cluster, ClusterMember } from "@/api/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { formatDateTime } from "@/lib/format";

import { clockLevel, clockOf, formatOffset } from "./cluster";

function ClockCell({ cluster, member }: { cluster: Cluster; member: ClusterMember }) {
  if (member.id === cluster.node_id) {
    return <span className="text-muted-foreground">this node's clock</span>;
  }
  const clock = clockOf(cluster, member);
  if (!clock) return <span className="text-muted-foreground">not measured yet</span>;
  if (!clock.known) {
    return (
      <span className="text-muted-foreground" data-testid={`clock-unknown-${member.name}`}>
        unknown{clock.note ? `: ${clock.note}` : ""}
      </span>
    );
  }
  const offset = clock.offset_ms ?? 0;
  const level = clockLevel(offset);
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <span className="font-mono text-[0.8125rem]">{formatOffset(offset)}</span>
      {clock.uncertainty_ms !== undefined ? (
        <span className="text-xs text-muted-foreground">±{(clock.uncertainty_ms / 1000).toFixed(3)} s</span>
      ) : null}
      {level === "critical" ? (
        <Badge tone="bad" data-testid={`clock-critical-${member.name}`} title="More than 15 s from this node's clock">
          critical
        </Badge>
      ) : level === "warn" ? (
        <Badge tone="warn" data-testid={`clock-warn-${member.name}`} title="More than 5 s from this node's clock">
          warning
        </Badge>
      ) : null}
    </span>
  );
}

/**
 * The members in name order: a plain, case-insensitive comparison, ties by
 * node ID, so the order does not change between refreshes. A sorted copy;
 * the view is not changed.
 */
export function byName(members: readonly ClusterMember[]): ClusterMember[] {
  const key = (s: string) => s.toLowerCase();
  const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
  return [...members].sort((a, b) => cmp(key(a.name), key(b.name)) || cmp(a.id, b.id));
}

/**
 * The members (web run W1, D2): name with the leader mark, state, voter,
 * maintenance and since when, address, clock offset, and the key pins in an
 * expandable row (they are not secret). The maintenance buttons are shown
 * only to a role with cluster:manage (D4), and never disabled for a banner
 * (D8).
 */
export function MembersTable({
  cluster,
  canManage,
  onMaintenance,
}: {
  cluster: Cluster;
  canManage: boolean;
  onMaintenance: (member: ClusterMember, on: boolean) => void;
}) {
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const toggle = (id: string) =>
    setOpen((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  const columns = canManage ? 8 : 7;

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Name</TableHead>
          <TableHead>State</TableHead>
          <TableHead>Voter</TableHead>
          <TableHead>Maintenance</TableHead>
          <TableHead>Address</TableHead>
          <TableHead>Clock offset</TableHead>
          <TableHead>Keys</TableHead>
          {canManage ? <TableHead className="text-right">Actions</TableHead> : null}
        </TableRow>
      </TableHeader>
      <TableBody>
        {byName(cluster.members).map((m) => {
          const isLeader = cluster.leader_id !== undefined && cluster.leader_id === m.id;
          const expanded = open.has(m.id);
          return (
            <Fragment key={m.id}>
              <TableRow data-testid={`member-${m.name}`}>
                <TableCell>
                  <span className="inline-flex flex-wrap items-center gap-1.5">
                    <span className="font-medium">{m.name}</span>
                    {isLeader ? (
                      <Badge tone="brand" data-testid="leader-mark">
                        leader
                      </Badge>
                    ) : null}
                    {m.id === cluster.node_id ? <span className="text-xs text-muted-foreground">(this node)</span> : null}
                  </span>
                </TableCell>
                <TableCell>{m.state}</TableCell>
                <TableCell>{m.voter ? "voter" : "non-voter"}</TableCell>
                <TableCell>
                  {m.maintenance ? (
                    <span className="inline-flex flex-wrap items-center gap-1.5">
                      <Badge tone="warn">maintenance</Badge>
                      <span className="text-xs text-muted-foreground" data-testid={`maintenance-since-${m.name}`}>
                        since {m.maintenance_since ? formatDateTime(m.maintenance_since) : "an unknown time"}
                      </span>
                    </span>
                  ) : (
                    <span className="text-muted-foreground">off</span>
                  )}
                </TableCell>
                <TableCell className="font-mono text-[0.8125rem]">{m.address || "—"}</TableCell>
                <TableCell>
                  <ClockCell cluster={cluster} member={m} />
                </TableCell>
                <TableCell>
                  <button
                    type="button"
                    className="text-xs underline underline-offset-2"
                    aria-expanded={expanded}
                    onClick={() => toggle(m.id)}
                  >
                    {expanded ? "Hide pins" : "Show pins"}
                  </button>
                </TableCell>
                {canManage ? (
                  <TableCell className="text-right">
                    <Button variant="outline" size="sm" onClick={() => onMaintenance(m, !m.maintenance)}>
                      {m.maintenance ? "Maintenance off" : "Maintenance on"}
                    </Button>
                  </TableCell>
                ) : null}
              </TableRow>
              {expanded ? (
                <TableRow>
                  <TableCell colSpan={columns}>
                    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-xs" data-testid={`pins-${m.name}`}>
                      <dt className="text-muted-foreground">Node ID</dt>
                      <dd className="font-mono break-all">{m.id}</dd>
                      <dt className="text-muted-foreground">Node key pin</dt>
                      <dd className="font-mono break-all">{m.pin}</dd>
                      {m.next_pin ? (
                        <>
                          <dt className="text-muted-foreground">Next pin (rotating)</dt>
                          <dd className="font-mono break-all">{m.next_pin}</dd>
                        </>
                      ) : null}
                      <dt className="text-muted-foreground">API pin</dt>
                      <dd className="font-mono break-all">{m.api_pin ?? "not registered yet"}</dd>
                    </dl>
                  </TableCell>
                </TableRow>
              ) : null}
            </Fragment>
          );
        })}
      </TableBody>
    </Table>
  );
}
