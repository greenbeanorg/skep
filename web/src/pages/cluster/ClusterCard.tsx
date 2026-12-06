import { Link } from "react-router";

import { useCluster } from "@/api/hooks";
import { HealthBadge } from "@/components/status";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

import { clusterUnreadable, inMaintenance, leaderLabel } from "./cluster";

/**
 * The dashboard's cluster card (web run W1, D10): health, the number of
 * members, the leader, the members in maintenance when there are any; it
 * links to the cluster page and refreshes every 10 s in the background.
 */
export function ClusterCard() {
  const cluster = useCluster();
  const c = cluster.data;
  const maintenance = c ? inMaintenance(c).length : 0;
  return (
    <Card data-testid="cluster-card">
      <CardHeader>
        <div>
          <CardTitle>
            <Link to="/cluster" className="hover:underline">
              Cluster
            </Link>
          </CardTitle>
          <CardDescription>As this node sees it</CardDescription>
        </div>
        {c ? <HealthBadge status={c.health.status} /> : null}
      </CardHeader>
      <CardContent className="space-y-1.5 text-sm">
        {c?.removed ? (
          <p>This node was removed from its cluster.</p>
        ) : c ? (
          <>
            <p>
              <span data-testid="card-members">
                {c.members.length} member{c.members.length === 1 ? "" : "s"}
              </span>
              {" · leader: "}
              <span data-testid="card-leader">{leaderLabel(c)}</span>
            </p>
            {maintenance > 0 ? (
              <p className="text-warn" data-testid="card-maintenance">
                {maintenance} in maintenance
              </p>
            ) : null}
          </>
        ) : cluster.error ? (
          <p className="text-bad">
            {clusterUnreadable(cluster.error) ? "skep-cluster does not answer on this node." : cluster.error.message}
          </p>
        ) : (
          <p className="text-muted-foreground">Loading…</p>
        )}
        <Link to="/cluster" className="inline-block text-xs font-medium underline underline-offset-2">
          Open the cluster page
        </Link>
      </CardContent>
    </Card>
  );
}
