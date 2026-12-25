// The node's backup files on "Backups and replicas" (ADR 0014, step 9a-4,
// D14 to D16): the directory's state, the files newest first with whether
// their guest exists and who owns it, the unfinished files apart; restore
// as a new guest and restore over the original.

import { useState, type FormEvent } from "react";

import { api, type ApiError } from "@/api/client";
import { PERMISSIONS, type BackupFile, type BackupList, type ClusterGuest, type RestoreStarted, type StoragePoolList, type TaskDetail } from "@/api/types";
import { NodeLink, useNodeQuery } from "@/app/node";
import { useSession } from "@/app/session";
import { InlineError } from "@/components/errors";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogActions } from "@/components/ui/dialog";
import { FieldText, Input, Label, Select } from "@/components/ui/input";
import { Notice } from "@/components/ui/notice";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { formatBytes } from "@/lib/format";
import { ReloadButton, useBelowLevel2, useChange, utcAndLocal } from "@/pages/guests/common";

import { FollowedTask, GuestName, TypedName, guestPage } from "./shared";

/** The backup files with a header, newest first by creation; unparsable ones last, by path. */
export function sortFiles(items: BackupFile[]): BackupFile[] {
  return [...items].sort((a, b) => {
    const ta = a.created ? Date.parse(a.created) : Number.NaN;
    const tb = b.created ? Date.parse(b.created) : Number.NaN;
    if (Number.isNaN(ta) !== Number.isNaN(tb)) return Number.isNaN(ta) ? 1 : -1;
    if (!Number.isNaN(ta) && ta !== tb) return tb - ta;
    return a.path.localeCompare(b.path);
  });
}

/** Why restore over the original is not offered for a file, or undefined when it is (D16). */
export function overBlocked(f: BackupFile, guest: ClusterGuest | undefined, nodeId: string | undefined): string | undefined {
  if (!guest || guest.state !== "present") return "The guest no longer exists: restore it as a new guest.";
  if (guest.kind !== f.kind) return "Another kind of guest has this ID.";
  if (nodeId === undefined || guest.owner.node_id !== nodeId) return `Owned by ${guest.owner.node_name}: restore it over the original there.`;
  return undefined;
}

/** The section of backup files. */
export function FilesSection({
  list,
  error,
  reload,
  guests,
  nodeId,
  nodeName,
  node,
  onChanged,
}: {
  list: BackupList | undefined;
  error: ApiError | undefined;
  reload: () => void;
  guests: Map<string, ClusterGuest>;
  nodeId: string | undefined;
  nodeName: string | undefined;
  node: string | undefined;
  onChanged: () => void;
}) {
  const { can } = useSession();
  const [restoring, setRestoring] = useState<{ file: BackupFile; mode: "new" | "over" } | undefined>();
  const [started, setStarted] = useState<{ r: RestoreStarted; done?: TaskDetail } | undefined>();
  // After a refusal every list is read again: the guest may have another
  // owner by now (amendment 11, D15).
  const change = useChange(onChanged);
  const below = useBelowLevel2();
  const mayRestore = (f: BackupFile) =>
    !below &&
    can(PERMISSIONS.backupManage) && can(f.kind === "vm" ? PERMISSIONS.vmWrite : PERMISSIONS.containerWrite);

  const files = list ? sortFiles(list.items) : [];
  return (
    <Card data-testid="files-section">
      <CardHeader className="flex flex-row items-center justify-between gap-2">
        <CardTitle>Backup files</CardTitle>
        <ReloadButton onClick={reload} />
      </CardHeader>
      <CardContent className="space-y-3">
        {error && !list ? <InlineError error={error} /> : null}
        {error && list ? <InlineError error={error} /> : null}
        {list ? <DirectoryState list={list} /> : null}
        {started ? (
          <div className="space-y-1" data-testid="restore-task">
            <FollowedTask
              key={started.r.task.id}
              task={started.r.task}
              onDone={(t) => {
                setStarted((s) => (s ? { ...s, done: t } : s));
                onChanged();
              }}
            />
            {started.done?.status === "succeeded" ? (
              <p className="text-sm" data-testid="restored-guest">
                Restored as{" "}
                <NodeLink to={guestPage(started.r.kind === "vm" ? "vm" : "container", started.r.guest_id)} className="font-medium underline underline-offset-2">
                  {started.r.name}
                </NodeLink>
                {started.r.mode === "over" ? ": its present data was set aside on this node (below)." : "."}
              </p>
            ) : null}
          </div>
        ) : null}
        {change.error ? <InlineError error={change.error} /> : null}

        {list && list.configured && files.length === 0 ? (
          <p className="text-sm text-muted-foreground" data-testid="no-files">
            No backup file in the directory.
          </p>
        ) : null}
        {files.length > 0 ? (
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Guest</TableHead>
                  <TableHead>Made</TableHead>
                  <TableHead>Size</TableHead>
                  <TableHead>On</TableHead>
                  <TableHead>The guest today</TableHead>
                  <TableHead>
                    <span className="sr-only">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {files.map((f) => (
                  <FileRow
                    key={f.path}
                    f={f}
                    guest={f.guest_id ? guests.get(f.guest_id) : undefined}
                    nodeId={nodeId}
                    mayRestore={mayRestore(f)}
                    busy={change.busy}
                    onRestore={(mode) => setRestoring({ file: f, mode })}
                  />
                ))}
              </TableBody>
            </Table>
          </div>
        ) : null}
        {list && list.unfinished.length > 0 ? (
          <div data-testid="unfinished-files">
            <p className="text-sm font-medium">Unfinished files</p>
            <p className="text-xs text-muted-foreground">A backup being written, or one that stopped part way. They cannot be restored.</p>
            <ul className="mt-1 space-y-0.5 font-mono text-xs">
              {list.unfinished.map((u) => (
                <li key={u.path}>
                  {u.path}: {formatBytes(u.size_bytes)}, {utcAndLocal(u.modified)}
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </CardContent>
      {restoring?.mode === "new" ? (
        <RestoreNewDialog
          file={restoring.file}
          nodeName={nodeName}
          busy={change.busy}
          onClose={() => setRestoring(undefined)}
          onSubmit={async (req) => {
            setRestoring(undefined);
            const r = await change.run(() => api.restoreBackup(req, node));
            if (r) {
              setStarted({ r });
              onChanged();
            }
          }}
        />
      ) : null}
      {restoring?.mode === "over" ? (
        <RestoreOverDialog
          file={restoring.file}
          nodeName={nodeName}
          busy={change.busy}
          onClose={() => setRestoring(undefined)}
          onSubmit={async () => {
            const f = restoring.file;
            setRestoring(undefined);
            const r = await change.run(() => api.restoreBackup({ backup_id: f.backup_id ?? "", mode: "over" }, node));
            if (r) {
              setStarted({ r });
              onChanged();
            }
          }}
        />
      ) : null}
    </Card>
  );
}

/** The directory's state, first (D14). */
function DirectoryState({ list }: { list: BackupList }) {
  if (!list.configured) {
    return (
      <Notice tone="info" title="This node has no backup directory" data-testid="dir-state">
        Name one in the node&apos;s agent.json as <span className="font-mono">backup.directory</span> (a directory owned by root, mode
        0700, on a file system that is not the pool&apos;s) and restart skep_agent.
      </Notice>
    );
  }
  const d = list.directory;
  if (d && !d.ok) {
    return (
      <Notice tone="bad" title={`The backup directory ${d.directory} has a problem`} data-testid="dir-state">
        {d.problem ?? "Its last check failed."}
        {d.at ? ` Checked ${utcAndLocal(d.at)}.` : ""} Backups and restores on this node are refused until it is fixed.
      </Notice>
    );
  }
  return (
    <p className="text-sm text-muted-foreground" data-testid="dir-state">
      The backup directory <span className="font-mono">{d?.directory ?? ""}</span> is in order.
      {d?.at ? ` Checked ${utcAndLocal(d.at)}.` : ""}
    </p>
  );
}

function FileRow({
  f,
  guest,
  nodeId,
  mayRestore,
  busy,
  onRestore,
}: {
  f: BackupFile;
  guest: ClusterGuest | undefined;
  nodeId: string | undefined;
  mayRestore: boolean;
  busy: boolean;
  onRestore: (mode: "new" | "over") => void;
}) {
  if (f.error) {
    return (
      <TableRow data-testid="file-row" data-state="unreadable">
        <TableCell colSpan={6} className="text-xs">
          <span className="font-mono break-all">{f.path}</span>
          <span className="block text-bad">{f.error}</span>
        </TableCell>
      </TableRow>
    );
  }
  const exists = guest !== undefined && guest.state === "present";
  const blocked = overBlocked(f, guest, nodeId);
  return (
    <TableRow data-testid="file-row" data-backup={f.backup_id}>
      <TableCell>
        <span className="whitespace-nowrap" data-testid="guest-cell-name">
          <GuestName id={f.guest_id ?? ""} name={f.name ?? ""} kind={f.kind} exists={exists} />
          <span className="ml-1 text-xs text-muted-foreground">{f.kind === "vm" ? "VM" : "jail"}</span>
        </span>
        {f.duplicate ? (
          <Badge tone="warn" className="ml-2">
            duplicate
          </Badge>
        ) : null}
        <span className="block font-mono text-[0.6875rem] break-all text-muted-foreground">{f.path}</span>
      </TableCell>
      <TableCell className="text-xs">{utcAndLocal(f.created)}</TableCell>
      <TableCell className="text-xs">{formatBytes(f.size_bytes)}</TableCell>
      <TableCell className="text-xs">{f.node_name}</TableCell>
      <TableCell className="text-xs" data-testid="guest-today">
        {exists ? `exists, owned by ${guest.owner.node_name}` : "no longer exists"}
      </TableCell>
      <TableCell className="text-right">
        {f.duplicate ? (
          <span className="text-xs text-muted-foreground">More than one file holds this backup: keep one.</span>
        ) : mayRestore ? (
          <div className="flex flex-col items-end gap-1">
            <div className="flex gap-1">
              <Button size="sm" variant="outline" disabled={busy} onClick={() => onRestore("new")}>
                Restore as new
              </Button>
              {blocked ? null : (
                <Button size="sm" variant="outline" className="text-bad" disabled={busy} onClick={() => onRestore("over")}>
                  Restore over
                </Button>
              )}
            </div>
            {blocked ? (
              <span className="text-xs text-muted-foreground" data-testid="over-blocked">
                {blocked}
              </span>
            ) : null}
          </div>
        ) : null}
      </TableCell>
    </TableRow>
  );
}

/** The backup's pool: its first dataset's. */
export function backupPool(f: BackupFile): string | undefined {
  return f.datasets?.[0]?.pool;
}

/** The dialog of restore as a new guest (D15). */
export function RestoreNewDialog({
  file,
  nodeName,
  busy,
  onClose,
  onSubmit,
}: {
  file: BackupFile;
  nodeName: string | undefined;
  busy: boolean;
  onClose: () => void;
  onSubmit: (req: { backup_id: string; mode: "new"; name: string; pool: string }) => void;
}) {
  const pools = useNodeQuery<StoragePoolList>("storage-pools", (o) => api.storagePools(o));
  const zfs = (pools.data?.items ?? []).filter((p) => p.type === "zfs").map((p) => p.name);
  const own = backupPool(file);
  const [name, setName] = useState(file.name ?? "");
  const [pool, setPool] = useState<string | undefined>();
  const chosen = pool ?? (own && zfs.includes(own) ? own : (zfs[0] ?? ""));
  const ok = name.trim() !== "" && chosen !== "";
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!ok || busy) return;
    onSubmit({ backup_id: file.backup_id ?? "", mode: "new", name, pool: chosen });
  };
  return (
    <Dialog open onClose={onClose} title={`Restore ${file.name ?? ""} as a new guest`} description={`On ${nodeName ?? "this node"}.`}>
      <form onSubmit={submit} className="space-y-4" noValidate aria-label="Restore as a new guest">
        <p className="text-sm" data-testid="restore-node">
          The new guest is made on <span className="font-medium">{nodeName ?? "this node"}</span>. It gets a new ID and new MAC
          addresses, and no install media.
        </p>
        <div className="space-y-1.5">
          <Label htmlFor="restore-name">Name</Label>
          <Input id="restore-name" value={name} onChange={(e) => setName(e.target.value)} disabled={busy} />
          <FieldText>A name already used by a guest of this kind in the cluster is refused.</FieldText>
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="restore-pool">Pool</Label>
          <Select id="restore-pool" value={chosen} onChange={(e) => setPool(e.target.value)} disabled={busy || zfs.length === 0}>
            {zfs.map((p) => (
              <option key={p} value={p}>
                {p}
                {p === own ? " (the backup's)" : ""}
              </option>
            ))}
          </Select>
          {pools.error ? <InlineError error={pools.error} /> : null}
          {own && pools.data && !zfs.includes(own) ? <FieldText>This node has no pool {own}, the backup&apos;s.</FieldText> : null}
        </div>
        <DialogActions>
          <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" disabled={busy || !ok}>
            Restore
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
}

/** The form of restore over the original (D16): the guest's name typed exactly. */
export function RestoreOverDialog({
  file,
  nodeName,
  busy,
  onClose,
  onSubmit,
}: {
  file: BackupFile;
  nodeName: string | undefined;
  busy: boolean;
  onClose: () => void;
  onSubmit: () => void;
}) {
  const name = file.name ?? "";
  const [matches, setMatches] = useState(false);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!matches || busy) return;
    onSubmit();
  };
  return (
    <Dialog open onClose={onClose} title={`Restore ${name} over the original?`} description={`From the backup made ${utcAndLocal(file.created)}.`}>
      <form onSubmit={submit} className="space-y-4" noValidate aria-label="Restore over the original">
        <ul className="ml-4 list-disc space-y-1 text-sm" data-testid="over-facts">
          <li>The guest must be stopped.</li>
          <li>It keeps its ID, its name and its MAC addresses, and gets everything else from the backup.</li>
          <li>
            Its present data is set aside on {nodeName ?? "this node"}, not destroyed, until an administrator discards it.
          </li>
          <li>The records of its snapshots are removed.</li>
          <li>The next replication copy is a full one.</li>
        </ul>
        <TypedName name={name} disabled={busy} onMatch={setMatches} />
        <DialogActions>
          <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="destructive" disabled={busy || !matches}>
            Restore over {name}
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
}
