// Pure helpers of the cluster page and the dashboard's cluster card (web
// run W1). No React here, so that they are tested on their own.

import type { ApiError } from "@/api/client";
import type { Cluster, ClusterClock, ClusterMember } from "@/api/types";

/** Above this offset (ms) a member's clock is a warning (D2). */
export const CLOCK_WARN_MS = 5_000;
/** Above this offset (ms) a member's clock is critical (D2). */
export const CLOCK_CRITICAL_MS = 15_000;

export type ClockLevel = "ok" | "warn" | "critical";

/** The level of a clock offset: above 5 s a warning, above 15 s critical. */
export function clockLevel(offsetMs: number): ClockLevel {
  const abs = Math.abs(offsetMs);
  if (abs > CLOCK_CRITICAL_MS) return "critical";
  if (abs > CLOCK_WARN_MS) return "warn";
  return "ok";
}

/** "+1.234 s" from milliseconds. */
export function formatOffset(ms: number): string {
  const s = ms / 1000;
  return `${s >= 0 ? "+" : "−"}${Math.abs(s).toFixed(3)} s`;
}

/** The clock measured for a member, by its node ID. */
export function clockOf(cluster: Cluster, member: ClusterMember): ClusterClock | undefined {
  return cluster.clocks?.find((c) => c.node_id === member.id);
}

/** How the leader is named: its name, its ID when it is not a known member, or none. */
export function leaderLabel(cluster: Cluster): string {
  if (cluster.leader_name) return cluster.leader_name;
  if (cluster.leader_id) return `${cluster.leader_id} (not in the membership this node knows)`;
  return cluster.leader_known ? "known, not named" : "no leader known";
}

/** The members in maintenance. */
export function inMaintenance(cluster: Cluster): ClusterMember[] {
  return cluster.members.filter((m) => m.maintenance);
}

/** The health checks that are not ok, by name. */
export function failingChecks(cluster: Cluster): { name: string; status: string; error?: string }[] {
  return Object.entries(cluster.health.checks ?? {})
    .filter(([, c]) => c.status !== "ok")
    .map(([name, c]) => ({ name, status: c.status, error: c.error }));
}

/**
 * A single host is a cluster of one: one member, nothing pending, not
 * joining or removed.
 */
export function isClusterOfOne(cluster: Cluster): boolean {
  return cluster.members.length === 1 && cluster.pending_admissions.length === 0 && !cluster.joining && !cluster.removed;
}

/**
 * GET /cluster answered 503 no_quorum because skep-cluster on this node does
 * not answer: skep-api could not read its status at all.
 */
export function clusterUnreadable(error: ApiError | undefined): boolean {
  return error !== undefined && error.status === 503 && error.code === "no_quorum";
}
