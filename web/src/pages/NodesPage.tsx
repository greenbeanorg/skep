import { Link, useParams } from "react-router";

import { api, type ApiError } from "@/api/client";
import { useQuery } from "@/api/hooks";
import type { ClusterMember, Hardware } from "@/api/types";
import { useClusterNodes, useQueryAt } from "@/app/node";
import { useHomeSystem } from "@/app/system";
import { describeError } from "@/components/errors";
import { ChevronLeftIcon } from "@/components/icons";
import { ErrorNotice, Fact, Facts, LoadingCards, Meter, PageHeader, RefreshButton } from "@/components/page";
import { CapabilityBadge, HealthBadge, PoolHealthBadge } from "@/components/status";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { buildOf, formatBytes, formatDateTime, percent } from "@/lib/format";

function yesNo(v: boolean): string {
  return v ? "yes" : "no";
}

function HardwareView({ hw }: { hw: Hardware }) {
  const used = hw.memory.total_bytes - hw.memory.available_bytes;
  const usedPct = percent(used, hw.memory.total_bytes);
  const { bhyve, qemu } = hw.hypervisors;
  const zfs = hw.storage.zfs;
  const pools = zfs.pools ?? [];
  const binaries = qemu.binaries ?? [];
  const warnings = hw.warnings ?? [];

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      {warnings.length > 0 ? (
        <div className="rounded-lg border border-warn/40 bg-warn-soft px-4 py-3 text-sm lg:col-span-2">
          <div className="font-medium text-warn">Discovery warnings</div>
          <ul className="mt-1 list-disc pl-5 text-foreground/80">
            {warnings.map((w, i) => (
              <li key={i}>{w}</li>
            ))}
          </ul>
        </div>
      ) : null}

      <Card>
        <CardHeader>
          <div>
            <CardTitle>Processor</CardTitle>
            <CardDescription>{hw.host.architecture}</CardDescription>
          </div>
        </CardHeader>
        <CardContent>
          <Facts>
            <Fact label="Model">{hw.cpu.model || "unknown"}</Fact>
            <Fact label="Cores">{hw.cpu.cores}</Fact>
            <Fact label="Threads">{hw.cpu.threads}</Fact>
          </Facts>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <div>
            <CardTitle>Memory</CardTitle>
            <CardDescription>
              {formatBytes(used)} in use of {formatBytes(hw.memory.total_bytes)}
            </CardDescription>
          </div>
          <span className="text-sm font-medium tabular-nums">{usedPct === null ? "" : `${Math.round(usedPct)}%`}</span>
        </CardHeader>
        <CardContent>
          <Meter value={usedPct} label="Memory in use" />
          <Facts className="mt-4">
            <Fact label="Total">{formatBytes(hw.memory.total_bytes)}</Fact>
            <Fact label="Available">{formatBytes(hw.memory.available_bytes)}</Fact>
          </Facts>
          <p className="mt-3 text-xs text-muted-foreground">
            "Available" is the agent's estimate. On FreeBSD it does not count memory the ZFS ARC could give back.
          </p>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <div>
            <CardTitle>bhyve</CardTitle>
            <CardDescription>Primary hypervisor</CardDescription>
          </div>
          <CapabilityBadge capability={bhyve} />
        </CardHeader>
        <CardContent>
          <p className="mb-3 text-sm text-foreground/80">{bhyve.reason}</p>
          <Facts>
            <Fact label="vmm loaded">{yesNo(bhyve.vmm_loaded)}</Fact>
            <Fact label="vmm loadable">{yesNo(bhyve.vmm_loadable)}</Fact>
            <Fact label="Device" mono>
              {bhyve.vmm_device || "none"}
            </Fact>
            <Fact label="Binary" mono>
              {bhyve.binary_path || "not found"}
            </Fact>
          </Facts>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <div>
            <CardTitle>QEMU</CardTitle>
            <CardDescription>Optional secondary engine</CardDescription>
          </div>
          <CapabilityBadge capability={qemu} />
        </CardHeader>
        <CardContent>
          <p className="mb-3 text-sm text-foreground/80">{qemu.reason}</p>
          <Facts>
            <Fact label="Acceleration">{qemu.acceleration || "not reported"}</Fact>
            <Fact label="Binaries">
              {binaries.length === 0 ? (
                "none found"
              ) : (
                <ul className="space-y-1">
                  {binaries.map((b) => (
                    <li key={b.path}>
                      <span className="font-mono text-[0.8125rem]">{b.path}</span>
                      <span className="ml-2 text-xs text-muted-foreground">{b.version || b.error || ""}</span>
                    </li>
                  ))}
                </ul>
              )}
            </Fact>
          </Facts>
        </CardContent>
      </Card>

      <Card className="lg:col-span-2">
        <CardHeader>
          <div>
            <CardTitle>OpenZFS</CardTitle>
            <CardDescription>
              {zfs.module_loaded ? `Module loaded${zfs.module_version ? `, ${zfs.module_version}` : ""}` : "Module not loaded"}
            </CardDescription>
          </div>
          <CapabilityBadge capability={zfs} />
        </CardHeader>
        <CardContent>
          <p className="mb-3 text-sm text-foreground/80">{zfs.reason}</p>
          {zfs.pools_error ? <p className="mb-3 text-sm text-bad">{zfs.pools_error}</p> : null}
          {pools.length === 0 ? (
            <p className="text-sm text-muted-foreground">No pools are imported on the node.</p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Pool</TableHead>
                  <TableHead>Health</TableHead>
                  <TableHead className="w-1/4">Used</TableHead>
                  <TableHead className="text-right">Allocated</TableHead>
                  <TableHead className="text-right">Free</TableHead>
                  <TableHead className="text-right">Size</TableHead>
                  <TableHead className="text-right">Fragmentation</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {pools.map((p) => {
                  const pct = p.capacity_percent ?? percent(p.allocated_bytes, p.size_bytes);
                  return (
                    <TableRow key={p.name}>
                      <TableCell className="font-medium">{p.name}</TableCell>
                      <TableCell>
                        <PoolHealthBadge health={p.health} />
                      </TableCell>
                      <TableCell>
                        <div className="flex items-center gap-2">
                          <Meter value={pct} label={`Pool ${p.name} capacity used`} />
                          <span className="w-9 text-right text-xs tabular-nums text-muted-foreground">
                            {pct === null ? "" : `${Math.round(pct)}%`}
                          </span>
                        </div>
                      </TableCell>
                      <TableCell className="text-right tabular-nums">{formatBytes(p.allocated_bytes)}</TableCell>
                      <TableCell className="text-right tabular-nums">{formatBytes(p.free_bytes)}</TableCell>
                      <TableCell className="text-right tabular-nums">{formatBytes(p.size_bytes)}</TableCell>
                      <TableCell className="text-right tabular-nums">
                        {p.fragmentation_percent === null ? "n/a" : `${p.fragmentation_percent}%`}
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

/** A member's row: its build and health read from that node (web run W2, D9). */
function MemberRow({ member, home }: { member: ClusterMember; home: boolean }) {
  const homeSystem = useHomeSystem();
  // The node logged in to is read without the parameter, from the shell's
  // poll; every other member by its name, on its own: a member that cannot
  // be read holds back no other row.
  const other = useQueryAt(home ? undefined : member.name, home ? null : "system", (o) => api.system(o), {
    refreshMs: 30_000,
  });
  const system = home ? homeSystem : other;
  const sys = system.data;
  const error = system.error;
  // The hardware is asked by the agent's node ID. On an installed host the
  // member ID is that ID (skep-cluster init takes it from the agent); for
  // this node the agent's own is used, which the local development stack
  // (whose test cluster makes its own ID) needs too.
  const hardwareId = home ? (homeSystem.data?.node_id ?? member.id) : member.id;
  return (
    <TableRow data-testid={`node-${member.name}`}>
      <TableCell>
        <Link to={`/nodes/${encodeURIComponent(hardwareId)}`} className="font-medium hover:underline" title="Hardware and capabilities">
          {member.name}
        </Link>
        {home ? <span className="ml-1 text-xs text-muted-foreground">(this node)</span> : null}
        {sys ? <div className="text-xs text-muted-foreground">{sys.hostname}</div> : null}
      </TableCell>
      <TableCell>{member.state}</TableCell>
      <TableCell>{member.voter ? "yes" : "no"}</TableCell>
      <TableCell>{member.maintenance ? <Badge tone="warn">maintenance</Badge> : "no"}</TableCell>
      {error && !sys ? (
        <TableCell colSpan={2} data-testid="node-row-error">
          <NodeReadError error={error} />
        </TableCell>
      ) : (
        <>
          <TableCell className="font-mono text-xs" data-testid="node-build">
            {sys?.skep ? buildOf(sys.skep) : system.loading ? "…" : ""}
          </TableCell>
          <TableCell data-testid="node-health">
            {sys ? <HealthBadge status={sys.health?.status} /> : null}
            {error ? <NodeReadError error={error} stale /> : null}
          </TableCell>
        </>
      )}
    </TableRow>
  );
}

/** Why a member cannot be read, in its row. */
function NodeReadError({ error, stale }: { error: ApiError; stale?: boolean }) {
  const { title, text } = describeError(error);
  return (
    <span className="text-xs">
      <span className="font-medium text-bad">{title}</span>
      <span className="block text-muted-foreground">
        {text}
        {stale ? " Showing the last data received." : ""}
      </span>
    </span>
  );
}

/**
 * The Nodes page (web run W2, D9): every member of the cluster with its
 * state, vote and maintenance from GET /cluster, and its build and health
 * read from that node. Without the cluster (a role without system:read, or
 * skep-cluster not answering) it lists the node logged in to alone.
 */
export function NodesPage() {
  const { cluster, members, homeId, homeName } = useClusterNodes();
  const home = useHomeSystem();
  const rows: { member: ClusterMember; home: boolean }[] =
    members.length > 0
      ? members.map((m) => ({ member: m, home: m.id === homeId || m.name === homeName }))
      : home.data
        ? [
            {
              member: { id: home.data.node_id, name: home.data.hostname, state: "", address: "", pin: "", voter: false, maintenance: false },
              home: true,
            },
          ]
        : [];
  const reload = () => {
    cluster?.reload();
    home.reload();
  };
  return (
    <>
      <PageHeader
        title="Nodes"
        description="Every member of the cluster. The build and the health are read from each node; open one for its hardware."
        actions={<RefreshButton onClick={reload} updatedAt={cluster?.updatedAt ?? home.updatedAt} />}
      />
      {cluster?.error && members.length === 0 ? (
        <ErrorNotice error={cluster.error} onRetry={reload} className="mb-4" />
      ) : null}
      {rows.length === 0 && !cluster?.error ? <LoadingCards count={1} /> : null}
      {rows.length > 0 ? (
        <Card>
          <CardContent className="px-2 pt-2 pb-2">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Node</TableHead>
                  <TableHead>State</TableHead>
                  <TableHead>Voter</TableHead>
                  <TableHead>Maintenance</TableHead>
                  <TableHead>Build</TableHead>
                  <TableHead>Health</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((r) => (
                  <MemberRow key={r.member.id} member={r.member} home={r.home} />
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      ) : null}
    </>
  );
}

/** One node's hardware and capabilities, discovered read-only on that node. */
export function NodeHardwarePage() {
  const { id = "" } = useParams();
  const { nameOf } = useClusterNodes();
  const hardware = useQuery(id ? `hardware:${id}` : null, (o) => api.hardware(id, o), { refreshMs: 30_000 });
  const hw = hardware.data;
  const name = nameOf(id);
  return (
    <>
      <Link to="/nodes" className="mb-3 inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground">
        <ChevronLeftIcon className="size-3.5" />
        All nodes
      </Link>
      <PageHeader
        title={name ? `${name}: hardware` : "Hardware"}
        description={
          hw ? (
            <>
              <span className="font-medium text-foreground">{hw.host.hostname}</span> · {hw.host.os.name}{" "}
              {hw.host.os.release} · discovered {formatDateTime(hw.collected_at)}
            </>
          ) : (
            "Hardware and capabilities of the node, discovered read-only."
          )
        }
        actions={<RefreshButton onClick={hardware.reload} updatedAt={hardware.updatedAt} />}
      />
      {hardware.error ? <ErrorNotice error={hardware.error} onRetry={hardware.reload} stale={hw !== undefined} /> : null}
      {!hw && !hardware.error ? <LoadingCards count={4} /> : null}
      {hw ? <HardwareView hw={hw} /> : null}
    </>
  );
}
