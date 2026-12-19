// What a node holds besides its backup files, on "Backups and replicas"
// (ADR 0014, step 9a-4): its set-aside copies with their discard (D18)
// and the replicas it keeps with the discard of a left-over one (D19).
// Both discards need the guest's name typed exactly, and send only the
// row whose form is open.

import { useState, type FormEvent } from "react";

import { api, type ApiError } from "@/api/client";
import { PERMISSIONS, type NodeReplica, type NodeReplicaList, type SetAsideCopy, type SetAsideList, type Task } from "@/api/types";
import { NodeLink } from "@/app/node";
import { useSession } from "@/app/session";
import { InlineError } from "@/components/errors";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogActions } from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { formatBytes } from "@/lib/format";
import { ReloadButton, useBelowLevel2, useChange, utcAndLocal } from "@/pages/guests/common";

import { FollowedTask, GuestName, TypedName, guestPage } from "./shared";

// --- set-aside copies (D18) -------------------------------------------

export function SetAsideSection({
  list,
  error,
  reload,
  node,
  nodeName,
}: {
  list: SetAsideList | undefined;
  error: ApiError | undefined;
  reload: () => void;
  node: string | undefined;
  nodeName: string | undefined;
}) {
  const { can } = useSession();
  const [discarding, setDiscarding] = useState<SetAsideCopy | undefined>();
  const [task, setTask] = useState<Task | undefined>();
  const change = useChange(reload);
  const below = useBelowLevel2();
  const mayDiscard = !below && can(PERMISSIONS.haManage);
  return (
    <Card data-testid="setaside-section">
      <CardHeader className="flex flex-row items-center justify-between gap-2">
        <CardTitle>Set-aside copies</CardTitle>
        <ReloadButton onClick={reload} />
      </CardHeader>
      <CardContent className="space-y-3">
        <p className="text-xs text-muted-foreground">
          A guest&apos;s data as it was before a restore over the original. It stays on this node until an administrator discards
          it.
        </p>
        {error ? <InlineError error={error} /> : null}
        {task ? <FollowedTask key={task.id} task={task} onDone={() => reload()} /> : null}
        {change.error ? <InlineError error={change.error} /> : null}
        {list && list.items.length === 0 && list.unfinished.length === 0 ? (
          <p className="text-sm text-muted-foreground" data-testid="no-setaside">
            No set-aside copy on {nodeName ?? "this node"}.
          </p>
        ) : null}
        {list && list.items.length > 0 ? (
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Guest</TableHead>
                  <TableHead>Why and when</TableHead>
                  <TableHead>Dataset</TableHead>
                  <TableHead>
                    <span className="sr-only">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {list.items.map((c) => (
                  <TableRow key={c.id} data-testid="setaside-row" data-id={c.id}>
                    <TableCell>
                      <span className="whitespace-nowrap" data-testid="guest-cell-name">
                        <GuestName id={c.guest_id} name={c.guest_name} kind={c.kind} exists={c.guest_exists} />
                        <span className="ml-1 text-xs text-muted-foreground">{c.kind === "vm" ? "VM" : "jail"}</span>
                      </span>
                      {!c.guest_exists ? <span className="block text-xs text-muted-foreground">the guest no longer exists</span> : null}
                    </TableCell>
                    <TableCell className="text-xs">
                      {c.reason === "restore" ? "set aside by a restore over the original" : c.reason}, {utcAndLocal(c.set_aside_at)}
                      {c.backup_id ? <span className="block font-mono text-muted-foreground">backup {c.backup_id}</span> : null}
                    </TableCell>
                    <TableCell className="text-xs">
                      <span className="font-mono break-all">{c.dataset}</span>
                      {typeof c.used_bytes === "number" ? <span className="block text-muted-foreground">{formatBytes(c.used_bytes)}</span> : null}
                    </TableCell>
                    <TableCell className="text-right">
                      {mayDiscard ? (
                        <Button size="sm" variant="ghost" className="text-bad" disabled={change.busy} onClick={() => setDiscarding(c)}>
                          Discard
                        </Button>
                      ) : null}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        ) : null}
        {list && list.unfinished.length > 0 ? (
          <div data-testid="setaside-unfinished">
            <p className="text-sm font-medium">Not settled</p>
            <ul className="mt-1 space-y-0.5 text-xs">
              {list.unfinished.map((c) => (
                <li key={c.id}>
                  {c.guest_name}: this restore has not settled yet <span className="font-mono text-muted-foreground">{c.dataset}</span>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </CardContent>
      {discarding ? (
        <DiscardDialog
          title={`Discard the set-aside copy of ${discarding.guest_name}?`}
          name={discarding.guest_name}
          busy={change.busy}
          confirmLabel="Discard the copy"
          onClose={() => setDiscarding(undefined)}
          onSubmit={async () => {
            const row = discarding;
            setDiscarding(undefined);
            const t = await change.run(() => api.discardSetAside(row.id, row.guest_id, node));
            if (t) {
              setTask(t);
              reload();
            }
          }}
        >
          <p className="text-sm" data-testid="discard-facts">
            The copy&apos;s dataset <span className="font-mono break-all">{discarding.dataset}</span> is destroyed with its snapshots.
            It cannot be brought back.
          </p>
        </DiscardDialog>
      ) : null}
    </Card>
  );
}

// --- replicas (D19) ----------------------------------------------------

/** A replica's role in words. */
export const ROLE_TEXT: Record<NodeReplica["role"], string> = {
  target: "in use",
  left_over: "left over",
  unknown: "not known",
};

export function ReplicasSection({
  list,
  error,
  reload,
  node,
  nodeName,
}: {
  list: NodeReplicaList | undefined;
  error: ApiError | undefined;
  reload: () => void;
  node: string | undefined;
  nodeName: string | undefined;
}) {
  const { can } = useSession();
  const [discarding, setDiscarding] = useState<NodeReplica | undefined>();
  const [task, setTask] = useState<Task | undefined>();
  const change = useChange(reload);
  const below = useBelowLevel2();
  const mayDiscard = !below && can(PERMISSIONS.haManage);
  return (
    <Card data-testid="replicas-section">
      <CardHeader className="flex flex-row items-center justify-between gap-2">
        <CardTitle>Replicas held here</CardTitle>
        <ReloadButton onClick={reload} />
      </CardHeader>
      <CardContent className="space-y-3">
        <p className="text-xs text-muted-foreground">Copies of guests of other nodes, kept by replication.</p>
        {error ? <InlineError error={error} /> : null}
        {task ? <FollowedTask key={task.id} task={task} onDone={() => reload()} /> : null}
        {change.error ? <InlineError error={change.error} /> : null}
        {list && list.items.length === 0 ? (
          <p className="text-sm text-muted-foreground" data-testid="no-replicas">
            {nodeName ?? "This node"} holds no replica.
          </p>
        ) : null}
        {list && list.items.length > 0 ? (
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Guest</TableHead>
                  <TableHead>From</TableHead>
                  <TableHead>State</TableHead>
                  <TableHead>Role</TableHead>
                  <TableHead>
                    <span className="sr-only">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {list.items.map((r) => (
                  <TableRow key={r.guest_id} data-testid="replica-row" data-guest={r.guest_id} data-role={r.role}>
                    <TableCell>
                      <span className="whitespace-nowrap" data-testid="guest-cell-name">
                        <span className="font-medium">{r.name}</span>
                        <span className="ml-1 text-xs text-muted-foreground">{r.kind === "vm" ? "VM" : "jail"}</span>
                      </span>
                    </TableCell>
                    <TableCell className="text-xs">{r.origin_name || r.origin_node || "unknown"}</TableCell>
                    <TableCell className="text-xs">
                      {r.state}
                      {r.received_at ? <span className="block text-muted-foreground">received {utcAndLocal(r.received_at)}</span> : null}
                      <span className="block text-muted-foreground">{formatBytes(r.bytes)}</span>
                      {r.missing_bridges.length > 0 ? (
                        <span className="block text-bad">lacks the bridges {r.missing_bridges.join(", ")}</span>
                      ) : null}
                    </TableCell>
                    <TableCell className="text-xs" data-testid="replica-role">
                      <Badge tone={r.role === "left_over" ? "warn" : r.role === "target" ? "ok" : "neutral"}>{ROLE_TEXT[r.role]}</Badge>
                      <RoleNote r={r} />
                    </TableCell>
                    <TableCell className="text-right">
                      {mayDiscard && r.role === "left_over" ? (
                        <Button size="sm" variant="ghost" className="text-bad" disabled={change.busy} onClick={() => setDiscarding(r)}>
                          Discard
                        </Button>
                      ) : null}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        ) : null}
      </CardContent>
      {discarding ? (
        <DiscardDialog
          title={`Discard the replica of ${discarding.name}?`}
          name={discarding.name}
          busy={change.busy}
          confirmLabel="Discard the replica"
          onClose={() => setDiscarding(undefined)}
          onSubmit={async () => {
            const row = discarding;
            setDiscarding(undefined);
            const t = await change.run(() => api.discardReplica(row.guest_id, node));
            if (t) {
              setTask(t);
              reload();
            }
          }}
        >
          <p className="text-sm font-medium text-bad" data-testid="discard-facts">
            This may be the only copy of a guest that is gone.
          </p>
          <p className="text-sm">Its datasets and its stored definition are destroyed. It cannot be brought back.</p>
        </DiscardDialog>
      ) : null}
    </Card>
  );
}

function RoleNote({ r }: { r: NodeReplica }) {
  if (r.role === "target") {
    return (
      <span className="block text-muted-foreground">
        This node is the guest&apos;s replication target. To end it, turn replication off on{" "}
        <NodeLink to={guestPage(r.kind, r.guest_id)} className="underline underline-offset-2">
          the guest&apos;s page
        </NodeLink>
        .
      </span>
    );
  }
  if (r.role === "unknown") {
    return <span className="block text-muted-foreground">This node&apos;s copy of the cluster state is not current: nothing can be decided now.</span>;
  }
  return <span className="block text-muted-foreground">No guest replicates to this node any more.</span>;
}

/** The form of a discard: what is destroyed, and the guest's name typed exactly. */
function DiscardDialog({
  title,
  name,
  busy,
  confirmLabel,
  onClose,
  onSubmit,
  children,
}: {
  title: string;
  name: string;
  busy: boolean;
  confirmLabel: string;
  onClose: () => void;
  onSubmit: () => void;
  children: React.ReactNode;
}) {
  const [matches, setMatches] = useState(false);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!matches || busy) return;
    onSubmit();
  };
  return (
    <Dialog open onClose={onClose} title={title}>
      <form onSubmit={submit} className="space-y-4" noValidate aria-label="Discard">
        {children}
        <TypedName name={name} disabled={busy} onMatch={setMatches} />
        <DialogActions>
          <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="destructive" disabled={busy || !matches}>
            {confirmLabel}
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
}
