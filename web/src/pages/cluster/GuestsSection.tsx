import { Link } from "react-router";

import { useClusterGuests } from "@/api/hooks";
import { PERMISSIONS, type ClusterGuest } from "@/api/types";
import { useSession } from "@/app/session";
import { ErrorNotice } from "@/components/errors";
import { DuplicateNameBadge } from "@/components/flagged";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

const KIND_LABEL: Record<string, string> = { vm: "VM", container: "container" };

function detailPath(g: ClusterGuest): string | undefined {
  if (!g.id || g.state !== "present") return undefined;
  if (g.kind === "vm") return `/vms/${encodeURIComponent(g.id)}`;
  if (g.kind === "container") return `/containers/${encodeURIComponent(g.id)}`;
  return undefined;
}

/**
 * The cluster's guests (web run W1, D9). Only the guests this node owns are
 * links to their pages; the others are plain text until the node switcher
 * (W2) lets the pages show another member's guests.
 */
export function GuestsSection({ nodeId }: { nodeId: string }) {
  const { can } = useSession();
  const allowed = can(PERMISSIONS.vmRead) && can(PERMISSIONS.containerRead);
  const guests = useClusterGuests(allowed, true);

  return (
    <Card>
      <CardHeader>
        <div>
          <CardTitle>Guests</CardTitle>
          <CardDescription>Every VM and jail of the cluster, with the node that owns it</CardDescription>
        </div>
      </CardHeader>
      <CardContent>
        {!allowed ? (
          <p className="text-sm text-muted-foreground" data-testid="guests-need-permissions">
            The guest list needs the permissions vm:read and container:read, which your role does not have both of.
          </p>
        ) : guests.error && !guests.data ? (
          <ErrorNotice error={guests.error} onRetry={guests.reload} />
        ) : guests.loading ? (
          <p className="text-sm text-muted-foreground">Loading…</p>
        ) : guests.data && guests.data.items.length === 0 ? (
          <p className="text-sm text-muted-foreground" data-testid="guests-empty">
            The cluster has no guests.
          </p>
        ) : guests.data ? (
          <>
            {guests.error ? <ErrorNotice error={guests.error} onRetry={guests.reload} stale /> : null}
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Kind</TableHead>
                  <TableHead>Name</TableHead>
                  <TableHead>Owner</TableHead>
                  <TableHead>State</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {guests.data.items.map((g) => {
                  const path = g.owner.node_id === nodeId ? detailPath(g) : undefined;
                  return (
                    <TableRow key={`${g.kind}:${g.id ?? ""}:${g.name}:${g.state}`}>
                      <TableCell>{KIND_LABEL[g.kind] ?? g.kind}</TableCell>
                      <TableCell>
                        <span className="inline-flex flex-wrap items-center gap-2">
                          {path ? (
                            <Link to={path} className="font-medium hover:underline">
                              {g.name}
                            </Link>
                          ) : (
                            <span className="font-medium">{g.name}</span>
                          )}
                          {g.flagged ? <DuplicateNameBadge /> : null}
                        </span>
                      </TableCell>
                      <TableCell>
                        {g.owner.node_name || g.owner.node_id}
                        {g.owner.node_id === nodeId ? <span className="ml-1 text-xs text-muted-foreground">(this node)</span> : null}
                      </TableCell>
                      <TableCell>
                        <Badge tone={g.state === "present" ? "ok" : "info"}>{g.state}</Badge>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </>
        ) : null}
      </CardContent>
    </Card>
  );
}
