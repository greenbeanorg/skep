// A guest's Backups card (ADR 0014, step 9a-4, D10, D11, D12): the daily
// job (keep N), the owner's daily hour in UTC and local time, the last
// daily backup, the last refusal (D1), the next run or why it waits, and
// the guest's backup files in its owner's directory. With backup:manage:
// back up now, set the daily backup, turn it off.

import { useCallback, useEffect, useState, type FormEvent } from "react";

import { api } from "@/api/client";
import { useQuery } from "@/api/hooks";
import {
  PERMISSIONS,
  type BackupJobView,
  type BackupList,
  type BackupResult,
  type BackupStarted,
  type GuestKind,
  type Task,
} from "@/api/types";
import { NodeLink, useQueryAt, useTaskNode } from "@/app/node";
import { useNodeScope } from "@/app/nodescope";
import { useSession } from "@/app/session";
import { InlineError } from "@/components/errors";
import { Fact, Facts } from "@/components/page";
import { REFUSAL_TEXT } from "@/components/refusals";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogActions } from "@/components/ui/dialog";
import { FieldText, Input, Label } from "@/components/ui/input";
import { Notice } from "@/components/ui/notice";
import { formatBytes } from "@/lib/format";
import { TaskLine } from "@/pages/containers/TaskLine";

import {
  CARD_ACTIVE_MS,
  CARD_REFRESH_MS,
  LEVEL_TEXT,
  ReloadButton,
  dailyHourText,
  useBelowLevel2,
  useGuestOwner,
  useChange,
  utcAndLocal,
} from "./common";
import { MOVING_TEXT, MovingReason, useAfterMove, useGuestMove, useOwnerKey } from "./move";
import { Unreadable } from "./ReplicationCard";

export const DEFAULT_KEEP = 7;
export const MIN_KEEP = 1;
export const MAX_KEEP = 365;

/** The sentence of the daily backup dialog (D11). */
export const KEEP_SENTENCE =
  "After each successful backup of this guest, only its newest N backup files in its own folder of the backup directory stay; a file copied to the directory's top level or renamed is never removed.";

/** keep N as the dialog takes it, or why not. */
export function parseKeep(text: string): { keep?: number; problem?: string } {
  if (!/^\d+$/.test(text.trim())) return { problem: "A whole number from 1 to 365." };
  const n = Number(text.trim());
  if (n < MIN_KEEP || n > MAX_KEEP) return { problem: "From 1 to 365." };
  return { keep: n };
}

/** Whether a daily backup runs now, as the view shows it: a job, no wait, and no next run. */
export function dailyRunning(v: BackupJobView | undefined): boolean {
  const sc = v?.schedule;
  return Boolean(v?.job && sc && !sc.waiting && !sc.next_run_at);
}

/** "1 backup file", "2 backup files" (review fix F6). */
export function filesText(n: number): string {
  return `${n} backup file${n === 1 ? "" : "s"}`;
}

/** The guest's backup files in a list, newest first by creation. */
export function filesOf(list: BackupList | undefined, guestId: string) {
  const mine = (list?.items ?? []).filter((f) => f.guest_id === guestId && !f.error);
  return mine.sort((a, b) => Date.parse(b.created ?? "") - Date.parse(a.created ?? ""));
}

/** The Backups card of a guest's page. */
export function BackupsCard({ kind, id, name }: { kind: GuestKind; id: string; name: string }) {
  const { can } = useSession();
  const below = useBelowLevel2();
  const { moving } = useGuestMove();
  const [task, setTask] = useState<Task | undefined>();
  const [taskEnded, setTaskEnded] = useState(false);
  const [started, setStarted] = useState<BackupStarted | undefined>();
  const [keepDone, setKeepDone] = useState<BackupResult["keep"] | undefined>();
  const [unchanged, setUnchanged] = useState(false);
  // The open dialog keeps what it was opened with, also while the guest moves.
  const [dialog, setDialog] = useState<{ mode: "set" | "off"; current: BackupJobView } | undefined>();

  const [active, setActive] = useState(false);
  const job = useQuery<BackupJobView>(useOwnerKey(`backup-job:${kind}:${id}`), (o) => api.backupJob(kind, id, o), {
    refreshMs: active ? CARD_ACTIVE_MS : CARD_REFRESH_MS,
  });
  useAfterMove(job.refresh);
  const running = dailyRunning(job.data) || (task !== undefined && !taskEnded);
  useEffect(() => setActive(running), [running]);

  // The guest's files on its owner (D10): read once the guest has a job or
  // was backed up from here, so that a guest without either adds no read.
  const wantFiles = can(PERMISSIONS.systemRead) && (Boolean(job.data?.job) || task !== undefined);
  // The owner's scope: its ID, or nothing for the node logged in to (no
  // parameter); its member name for links.
  const scope = useNodeScope();
  const owner = useGuestOwner();
  const ownerNode = scope.node;
  const files = useQueryAt<BackupList>(ownerNode, wantFiles ? "backups" : null, (o) => api.backups(o), {
    refreshMs: CARD_REFRESH_MS,
  });

  const reloadAll = useCallback(() => {
    job.reload();
    if (wantFiles) files.reload();
  }, [job, files, wantFiles]);
  const change = useChange(job.reload);

  // The task stays on the node that ran it, wherever the guest is now.
  const taskNode = useTaskNode(task).node;
  const onTaskDone = useCallback(() => {
    setTaskEnded(true);
    reloadAll();
    if (task) {
      // What keep N removed, from the task's result (D11).
      api
        .task(task.id, { node: taskNode })
        .then((t) => setKeepDone((t.result as BackupResult | undefined)?.keep))
        .catch(() => undefined);
    }
  }, [reloadAll, task, taskNode]);

  const v = job.data;
  const manage = can(PERMISSIONS.backupManage) && !below;

  return (
    <Card data-testid="backups-card">
      <CardHeader className="flex flex-row items-center justify-between gap-2">
        <CardTitle>Backups</CardTitle>
        <ReloadButton onClick={reloadAll} />
      </CardHeader>
      <CardContent className="space-y-3">
        {below ? (
          <Notice tone="info" title="Not available yet" data-testid="level-note">
            {LEVEL_TEXT}
          </Notice>
        ) : null}
        {job.error && !v ? <Unreadable error={job.error} what="daily backup job" /> : null}
        {job.error && v ? <InlineError error={job.error} /> : null}
        {v ? <JobFacts v={v} /> : job.loading ? <p className="text-sm text-muted-foreground">Reading…</p> : null}
        {wantFiles ? <FilesLine id={id} list={files.data} error={files.error !== undefined} ownerName={scope.linkNode} /> : null}
        {!wantFiles && v && can(PERMISSIONS.systemRead) ? <FilesHint ownerLink={scope.linkNode} ownerName={owner.name} /> : null}

        {unchanged ? (
          <Notice tone="info" title="Nothing was written">
            The daily backup was already this.
          </Notice>
        ) : null}
        {started ? (
          <p className="text-sm" data-testid="keep-note">
            {started.keep
              ? `Keeps the newest ${filesText(started.keep)} of this guest after this backup.`
              : started.keep_not_applied
                ? `${started.keep_not_applied}.`
                : null}
          </p>
        ) : null}
        {task ? <TaskLine key={task.id} task={task} onDone={onTaskDone} /> : null}
        {keepDone ? <KeepDone keep={keepDone} /> : null}
        {change.error ? <InlineError error={change.error} /> : null}

        {manage && v ? (
          <div className="flex flex-wrap items-center gap-2" data-testid="backup-actions">
            <Button
              size="sm"
              disabled={change.busy || moving || (task !== undefined && !taskEnded)}
              title={moving ? MOVING_TEXT : undefined}
              onClick={async () => {
                setUnchanged(false);
                setKeepDone(undefined);
                const s = await change.run(() => api.backupGuest(kind, id));
                if (s) {
                  setStarted(s);
                  setTaskEnded(false);
                  setTask(s);
                  job.reload();
                }
              }}
            >
              Back up now
            </Button>
            <MovingReason />
            <Button size="sm" variant="outline" disabled={change.busy} onClick={() => setDialog({ mode: "set", current: v })}>
              {v.job ? "Change daily backup" : "Set daily backup"}
            </Button>
            {v.job ? (
              <Button size="sm" variant="ghost" className="text-bad" disabled={change.busy} onClick={() => setDialog({ mode: "off", current: v })}>
                Turn off
              </Button>
            ) : null}
          </div>
        ) : null}
      </CardContent>
      {dialog ? (
        <BackupJobDialog
          {...dialog}
          name={name}
          busy={change.busy}
          onClose={() => setDialog(undefined)}
          onSubmit={async (req) => {
            setDialog(undefined);
            setUnchanged(false);
            const res = await change.run(() => api.setBackupJob(kind, id, req));
            if (res) {
              setUnchanged(res.outcome === "unchanged");
              job.reload();
            }
          }}
        />
      ) : null}
    </Card>
  );
}

function JobFacts({ v }: { v: BackupJobView }) {
  const sc = v.schedule ?? undefined;
  const last = sc?.last_daily ?? undefined;
  const refusal = sc?.last_refusal ?? undefined;
  return (
    <Facts>
      <Fact label="Daily backup">
        <span data-testid="job">
          {v.job ? `Daily, keeping its newest ${filesText(v.job.keep)}` : "No daily backup"}
        </span>
      </Fact>
      <Fact label="This node's daily hour">
        <span data-testid="daily-hour">{dailyHourText(v.daily_hour)}</span>
      </Fact>
      {last ? (
        <Fact label="Last daily backup">
          <span data-testid="last-daily">
            {utcAndLocal(last.started_at)}, {last.status}
            {last.error_code || last.reason ? (
              <span className="block text-xs text-bad">
                {last.reason ? (REFUSAL_TEXT.backup_refused[last.reason] ?? last.reason) : ""}
                {last.error_code ? ` (${last.error_code}${last.reason ? `: ${last.reason}` : ""})` : ""}
              </span>
            ) : null}{" "}
            <NodeLink to={`/tasks/${encodeURIComponent(last.task_id)}`} className="text-xs text-muted-foreground hover:underline">
              task
            </NodeLink>
          </span>
        </Fact>
      ) : v.job ? (
        <Fact label="Last daily backup">none yet</Fact>
      ) : null}
      {refusal ? (
        <Fact label="Last refused">
          <span data-testid="last-refusal" className="text-bad">
            {utcAndLocal(refusal.at)}: {REFUSAL_TEXT.backup_refused[refusal.reason] ?? refusal.reason}
            <span className="block text-xs">
              {refusal.message} ({refusal.reason})
            </span>
          </span>
        </Fact>
      ) : null}
      {v.job ? (
        <Fact label="Next daily backup">
          <span data-testid="next-daily">
            {sc?.waiting ? (
              <>
                waits ({sc.waiting}){sc.waiting_message ? `: ${sc.waiting_message}` : ""}
              </>
            ) : sc?.next_run_at ? (
              utcAndLocal(sc.next_run_at)
            ) : sc ? (
              "after the backup that runs now"
            ) : (
              "not known now"
            )}
          </span>
        </Fact>
      ) : null}
      {sc && sc.failures_in_a_row > 0 ? (
        <Fact label="Failures in a row">
          <span data-testid="job-failures" className="text-bad">
            {sc.failures_in_a_row}
          </span>
        </Fact>
      ) : null}
    </Facts>
  );
}

function FilesLine({ id, list, error, ownerName }: { id: string; list: BackupList | undefined; error: boolean; ownerName: string | undefined }) {
  const link = (
    <NodeLink to="/backups" at={{ linkNode: ownerName }} className="underline underline-offset-2" data-testid="files-link">
      Backups and replicas
    </NodeLink>
  );
  if (error && !list) {
    return (
      <p className="text-sm text-muted-foreground" data-testid="files-line">
        The backup files of the guest&apos;s node cannot be read now ({link}).
      </p>
    );
  }
  if (!list) return null;
  if (!list.configured) {
    return (
      <p className="text-sm text-muted-foreground" data-testid="files-line">
        The guest&apos;s node has no backup directory ({link}).
      </p>
    );
  }
  const mine = filesOf(list, id);
  return (
    <p className="text-sm" data-testid="files-line">
      {mine.length === 0
        ? "No backup file of this guest in its node's directory"
        : `${filesText(mine.length)} of this guest in its node's directory, the newest ${utcAndLocal(mine[0]?.created)}`}{" "}
      ({link}).
    </p>
  );
}

/**
 * A guest with no job that was not backed up from the card (review fix
 * F12): where its files would be, with no request (D10).
 */
function FilesHint({ ownerLink, ownerName }: { ownerLink: string | undefined; ownerName: string | undefined }) {
  return (
    <p className="text-sm text-muted-foreground" data-testid="files-hint">
      Its backup files, if any, are on the page{" "}
      <NodeLink to="/backups" at={{ linkNode: ownerLink }} className="underline underline-offset-2">
        Backups and replicas
      </NodeLink>
      {ownerName ? ` of ${ownerName}` : ""}.
    </p>
  );
}

function KeepDone({ keep }: { keep: NonNullable<BackupResult["keep"]> }) {
  return (
    <div className="text-sm" data-testid="keep-done">
      {keep.removed.length === 0 ? (
        <p>Keep {keep.keep}: nothing was removed.</p>
      ) : (
        <>
          <p>
            Keep {keep.keep}: removed {keep.removed.length} older backup file{keep.removed.length === 1 ? "" : "s"}:
          </p>
          <ul className="ml-4 list-disc font-mono text-xs">
            {keep.removed.map((r) => (
              <li key={r.file}>
                {r.file} ({formatBytes(r.bytes)})
              </li>
            ))}
          </ul>
        </>
      )}
      {keep.not_removed?.length ? (
        <p className="text-bad">Not removed: {keep.not_removed.map((f) => `${f.file}: ${f.error}`).join("; ")}</p>
      ) : null}
      {keep.problem ? <p className="text-bad">{keep.problem}</p> : null}
    </div>
  );
}

/** The dialog to set, change or turn off the daily backup (D11). */
export function BackupJobDialog({
  mode,
  name,
  current,
  busy,
  onClose,
  onSubmit,
}: {
  mode: "set" | "off";
  name: string;
  current: BackupJobView;
  busy: boolean;
  onClose: () => void;
  onSubmit: (req: { enabled: boolean; keep?: number }) => void;
}) {
  const [keep, setKeep] = useState(String(current.job?.keep ?? DEFAULT_KEEP));
  const parsed = parseKeep(keep);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    if (mode === "off") onSubmit({ enabled: false });
    else if (parsed.keep !== undefined) onSubmit({ enabled: true, keep: parsed.keep });
  };
  return (
    <Dialog
      open
      onClose={onClose}
      title={mode === "off" ? `Turn off the daily backup of ${name}?` : `Daily backup of ${name}`}
      description={
        mode === "off"
          ? "No more daily backups are made. No backup file is removed."
          : `Backed up every day at ${dailyHourText(current.daily_hour)}, the hour of the guest's node.`
      }
    >
      <form onSubmit={submit} className="space-y-4" noValidate aria-label="Daily backup">
        {mode === "set" ? (
          <div className="space-y-1.5">
            <Label htmlFor="job-keep">Keep N</Label>
            <Input id="job-keep" inputMode="numeric" value={keep} onChange={(e) => setKeep(e.target.value)} disabled={busy} />
            <FieldText error={parsed.problem !== undefined}>{parsed.problem ?? "From 1 to 365; 7 by default."}</FieldText>
            <p className="text-xs text-muted-foreground" data-testid="keep-sentence">
              {KEEP_SENTENCE}
            </p>
          </div>
        ) : null}
        <DialogActions>
          <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant={mode === "off" ? "destructive" : "default"} disabled={busy || (mode === "set" && parsed.keep === undefined)}>
            {mode === "off" ? "Turn off" : "Save"}
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
}
