import type { ClusterMember } from "@/api/types";

/**
 * The cluster's members in name order, the one rule for every list of them
 * (the members table, the node selector and the Nodes page): a plain,
 * case-insensitive comparison of the names, ties by node ID, so the order
 * does not change between refreshes. A sorted copy; the input is not
 * changed.
 */
export function membersByName<M extends Pick<ClusterMember, "id" | "name">>(members: readonly M[]): M[] {
  const key = (s: string) => s.toLowerCase();
  const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
  return [...members].sort((a, b) => cmp(key(a.name), key(b.name)) || cmp(a.id, b.id));
}
