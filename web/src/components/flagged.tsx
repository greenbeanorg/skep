// The "duplicate name" badge of a guest the cluster's inventory flags (web
// run W1, D9): another guest of the same kind and name was added first.

import { useClusterGuests } from "@/api/hooks";
import { PERMISSIONS } from "@/api/types";
import { useSession } from "@/app/session";
import { Badge } from "@/components/ui/badge";

export const FLAGGED_TITLE =
  "Another guest of the same kind and name was added to the cluster first. Delete one of them: a guest cannot be renamed.";

export function DuplicateNameBadge() {
  return (
    <Badge tone="warn" title={FLAGGED_TITLE} data-testid="duplicate-name">
      duplicate name
    </Badge>
  );
}

/**
 * The IDs of the flagged guests of a kind, from GET /cluster/guests, read
 * once. Empty when the role cannot read the inventory or the read fails:
 * the pages then work as they did, without the badge.
 */
export function useFlaggedIds(kind: "vm" | "container"): ReadonlySet<string> {
  const { can } = useSession();
  const allowed = can(PERMISSIONS.systemRead) && can(PERMISSIONS.vmRead) && can(PERMISSIONS.containerRead);
  const guests = useClusterGuests(allowed);
  const ids = new Set<string>();
  for (const g of guests.data?.items ?? []) {
    if (g.flagged && g.kind === kind && g.id) ids.add(g.id);
  }
  return ids;
}
