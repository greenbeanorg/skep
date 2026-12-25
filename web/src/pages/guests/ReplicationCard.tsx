// A guest's Replication card (ADR 0014, step 9a-4, D8, D9, D12): the
// setting, what the target last said of its replica, the copy running
// now, the last and the last accepted copy, the next copy or why it waits,
// and the replica as the target answers now. With ha:manage: set or
// change, replicate now, turn off.

import { useCallback, useEffect, useState, type FormEvent } from "react";

import { api, type ApiError } from "@/api/client";
import type { Query } from "@/api/hooks";
import { PERMISSIONS, type GuestKind, type ReplicationSetResult, type ReplicationView, type Task } from "@/api/types";
import { NodeLink, useClusterNodes } from "@/app/node";
import { useSession } from "@/app/session";
import { InlineError } from "@/components/errors";
import { REFUSAL_TEXT } from "@/components/refusals";
import { Fact, Facts } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogActions } from "@/components/ui/dialog";
import { FieldText, Input, Label, Select } from "@/components/ui/input";
import { Notice } from "@/components/ui/notice";
import { formatBytes, formatDuration } from "@/lib/format";
import { TaskLine } from "@/pages/containers/TaskLine";

import {
  LEVEL_TEXT,
  ReloadButton,
  isUnknownOutcome,
  taskStub,
  useBelowLevel2,
  useChange,
  useGuestOwner,
  utcAndLocal,
} from "./common";
import { LeftReason, MOVING_TEXT, MovingReason, useGuestMove, useLeftSince } from "./move";

export const DEFAULT_INTERVAL_MIN = 15;
export const MIN_INTERVAL_MIN = 1;
export const MAX_INTERVAL_MIN = 10_080;

/** The interval in minutes as the dialog takes it, or why not. */
export function parseMinutes(text: string): { minutes?: number; problem?: string } {
  if (!/^\d+$/.test(text.trim())) return { problem: "A whole number of minutes, from 1 to 10080 (7 days)." };
  const n = Number(text.trim());
  if (n < MIN_INTERVAL_MIN || n > MAX_INTERVAL_MIN) return { problem: "From 1 to 10080 minutes (7 days)." };
  return { minutes: n };
}

/** An interval in seconds, in words: "15 minutes", "2 hours", "90 minutes". */
export function intervalText(seconds: number): string {
  const m = Math.round(seconds / 60);
  if (m % 1440 === 0) return m === 1440 ? "1 day" : `${m / 1440} days`;
  if (m % 60 === 0) return m === 60 ? "1 hour" : `${m / 60} hours`;
  return m === 1 ? "1 minute" : `${m} minutes`;
}

/** The API's mode words (`increment` is the code's word, facts R1), in words. */
const MODE: Record<string, string> = { full: "full copy", increment: "incremental copy" };
const NEXT_MODE: Record<string, string> = { full: "a full copy", increment: "an incremental copy" };

/**
 * The Replication card of a guest's page. `live` is the page's one read of
 * the setting; `onActive` is told while a copy runs, for a faster refresh.
 */
export function ReplicationCard({
  kind,
  id,
  name,
  live,
  onActive,
}: {
  kind: GuestKind;
  id: string;
  name: string;
  live: Query<ReplicationView>;
  onActive: (active: boolean) => void;
}) {
  const { moving } = useGuestMove();
  const { can } = useSession();
  const below = useBelowLevel2();
  const owner = useGuestOwner();
  const [task, setTask] = useState<Task | undefined>();
  const [taskEnded, setTaskEnded] = useState(false);
  const [result, setResult] = useState<ReplicationSetResult | undefined>();
  // The open dialog keeps what it was opened with, also while the guest moves.
  const [dialog, setDialog] = useState<{ mode: "set" | "off"; current: ReplicationView; ownerId: string | undefined } | undefined>();

  const running = Boolean(live.data?.run_task_id) || (task !== undefined && !taskEnded);
  useEffect(() => onActive(running), [running, onActive]);
  const reload = live.reload;
  const change = useChange(reload);

  const follow = useCallback(
    (t: Task) => {
      setTaskEnded(false);
      setTask(t);
      reload();
    },
    [reload],
  );
  const onTaskDone = useCallback(() => {
    setTaskEnded(true);
    reload();
  }, [reload]);

  const v = live.data;
  const manage = can(PERMISSIONS.haManage) && !below;

  return (
    <Card data-testid="replication-card">
      <CardHeader className="flex flex-row items-center justify-between gap-2">
        <CardTitle>Replication</CardTitle>
        <ReloadButton onClick={reload} />
      </CardHeader>
      <CardContent className="space-y-3">
        {below ? (
          <Notice tone="info" title="Not available yet" data-testid="level-note">
            {LEVEL_TEXT}
          </Notice>
        ) : null}
        {live.error && !v ? <Unreadable error={live.error} what="replication setting" /> : null}
        {live.error && v ? <InlineError error={live.error} /> : null}
        {v ? <ReplicationFacts v={v} /> : live.loading ? <p className="text-sm text-muted-foreground">Reading…</p> : null}

        {result ? <SetOutcome result={result} /> : null}
        {task ? <TaskLine key={task.id} task={task} onDone={onTaskDone} /> : null}
        {change.error ? <ChangeError error={change.error} /> : null}

        {manage && v ? (
          <div className="flex flex-wrap items-center gap-2" data-testid="replication-actions">
            <Button size="sm" variant={v.setting ? "outline" : "default"} disabled={change.busy || moving} onClick={() => setDialog({ mode: "set", current: v, ownerId: owner.id })}>
              {v.setting ? "Change" : "Set up replication"}
            </Button>
            {v.setting ? (
              <>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={change.busy || running || moving}
                  title={moving ? MOVING_TEXT : running ? "A copy is running." : undefined}
                  onClick={async () => {
                    setResult(undefined);
                    const t = await change.run(() => api.runReplication(kind, id));
                    if (t) follow(t);
                  }}
                >
                  Replicate now
                </Button>
                <Button size="sm" variant="ghost" className="text-bad" disabled={change.busy || moving} onClick={() => setDialog({ mode: "off", current: v, ownerId: owner.id })}>
                  Turn off
                </Button>
              </>
            ) : null}
            <MovingReason />
          </div>
        ) : null}
      </CardContent>
      {dialog ? (
        <ReplicationDialog
          {...dialog}
          name={name}
          busy={change.busy}
          onClose={() => setDialog(undefined)}
          onSubmit={async (req) => {
            setDialog(undefined);
            setResult(undefined);
            const res = await change.run(() => api.setReplication(kind, id, req));
            if (res) {
              setResult(res);
              if (res.task_id) follow(taskStub(res.task_id, owner.id));
              else reload();
            }
          }}
        />
      ) : null}
    </Card>
  );
}

/** Why a card's document cannot be read now (D12, facts R5), in words. */
export function Unreadable({ error, what }: { error: ApiError; what: "replication setting" | "daily backup job" }) {
  return (
    <div className="space-y-2" data-testid="card-unreadable">
      <p className="text-sm">The guest&apos;s {what} cannot be read now. The rest of the page is not affected.</p>
      <InlineError error={error} />
    </div>
  );
}

function ChangeError({ error }: { error: ApiError }) {
  return (
    <div className="space-y-1" data-testid="change-error">
      <InlineError error={error} />
      {isUnknownOutcome(error) ? (
        <p className="text-xs text-muted-foreground">The card was read again: what it shows now is the current state.</p>
      ) : null}
    </div>
  );
}

function ReplicationFacts({ v }: { v: ReplicationView }) {
  if (!v.setting) {
    return (
      <p className="text-sm text-muted-foreground" data-testid="not-replicated">
        Not replicated. No copy of this guest is kept on another node.
      </p>
    );
  }
  const sc = v.schedule ?? undefined;
  const ready = v.replica_ready ?? undefined;
  const last = sc?.last_run ?? undefined;
  return (
    <Facts>
      <Fact label="Copied to">
        <span data-testid="repl-target">{v.setting.target_name}</span>, every{" "}
        <span data-testid="repl-interval">{intervalText(v.setting.interval_s)}</span>
      </Fact>
      <Fact label="The target last said">
        {ready ? (
          <span data-testid="repl-ready">
            {ready.ready ? <Badge tone="ok">replica ready</Badge> : <Badge tone="warn">replica not ready</Badge>}
            {ready.missing_bridges.length > 0 ? (
              <span className="block text-xs text-bad">It lacks the bridges {ready.missing_bridges.join(", ")}.</span>
            ) : null}
          </span>
        ) : (
          <span className="text-muted-foreground">nothing yet (the target reports within about half a minute of a copy)</span>
        )}
      </Fact>
      {v.run_task_id ? (
        <Fact label="Copying now">
          <NodeLink to={`/tasks/${encodeURIComponent(v.run_task_id)}`} className="underline underline-offset-2" data-testid="repl-running">
            a copy is running
          </NodeLink>
        </Fact>
      ) : null}
      {last ? (
        <Fact label="Last copy">
          <span data-testid="repl-last">
            {utcAndLocal(last.started_at)}
            {last.mode ? `, ${MODE[last.mode] ?? last.mode}` : ""}, {last.status}
            {last.error_code || last.reason ? (
              <span className="block text-xs text-bad">
                {last.reason ? (REFUSAL_TEXT.replication_refused[last.reason] ?? last.reason) : ""}
                {last.error_code ? ` (${last.error_code}${last.reason ? `: ${last.reason}` : ""})` : ""}
              </span>
            ) : null}{" "}
            <NodeLink to={`/tasks/${encodeURIComponent(last.task_id)}`} className="text-xs text-muted-foreground hover:underline">
              task
            </NodeLink>
          </span>
        </Fact>
      ) : null}
      <Fact label="Last accepted copy">
        <span data-testid="repl-accepted">
          {sc?.last_accepted_at ? utcAndLocal(sc.last_accepted_at) : "none yet"}
          {typeof sc?.age_s === "number" ? <span className="text-muted-foreground"> ({formatDuration(sc.age_s)} old)</span> : null}
          {sc?.late ? (
            <Badge tone="warn" className="ml-2">
              late
            </Badge>
          ) : null}
        </span>
      </Fact>
      <Fact label="Next copy">
        <span data-testid="repl-next">
          {v.run_task_id ? (
            "after the copy that runs now"
          ) : sc?.waiting ? (
            <>
              waits ({sc.waiting}){sc.waiting_message ? `: ${sc.waiting_message}` : ""}
            </>
          ) : sc?.next_run_at ? (
            utcAndLocal(sc.next_run_at)
          ) : (
            "not known yet"
          )}
          {sc?.next_mode ? <span className="text-muted-foreground"> ({NEXT_MODE[sc.next_mode] ?? sc.next_mode})</span> : null}
        </span>
      </Fact>
      {sc && sc.failures_in_a_row > 0 ? (
        <Fact label="Failures in a row">
          <span data-testid="repl-failures" className="text-bad">
            {sc.failures_in_a_row}
          </span>
        </Fact>
      ) : null}
      <Fact label="The replica now">
        <span data-testid="repl-replica">
          {v.replica ? (
            <>
              {v.replica.state}
              {v.replica.base ? <span className="font-mono text-xs"> at {v.replica.base.snapshot}</span> : null}
              {v.replica.received_at ? <span className="text-muted-foreground">, received {utcAndLocal(v.replica.received_at)}</span> : null}
              {v.replica.bytes ? <span className="text-muted-foreground">, {formatBytes(v.replica.bytes)}</span> : null}
            </>
          ) : v.replica_error ? (
            <span className="text-warn">
              {v.setting.target_name} could not be asked: {v.replica_error.message} ({v.replica_error.code})
            </span>
          ) : (
            "none yet"
          )}
        </span>
      </Fact>
    </Facts>
  );
}

/** What PUT …/replication answered, in words (D9). */
function SetOutcome({ result }: { result: ReplicationSetResult }) {
  return (
    <div className="space-y-2" data-testid="set-outcome">
      {result.outcome === "unchanged" ? (
        <Notice tone="info" title="Nothing was written">
          The setting was already this.
        </Notice>
      ) : null}
      {result.first_run_refused ? (
        <Notice tone="warn" title="The setting is saved, but the first copy did not start" data-testid="first-run-refused">
          {result.first_run_refused.message} ({result.first_run_refused.code}). The next copy is tried on the schedule, or with
          Replicate now.
        </Notice>
      ) : null}
      {result.clear_refused ? (
        <Notice tone="warn" title="Replication is off; its snapshots here are not cleared yet" data-testid="clear-refused">
          {result.clear_refused.message} ({result.clear_refused.code}). Skep submits the clear again by itself.
        </Notice>
      ) : null}
      {result.replica_left ? (
        <Notice tone="warn" title={`The copy on ${result.replica_left.target_name} was left there`} data-testid="replica-left">
          {result.replica_left.message} ({result.replica_left.reason}). It stays on {result.replica_left.target_name} until it is
          discarded on the page{" "}
          <NodeLink
            to={`/backups?node=${encodeURIComponent(result.replica_left.target_name)}`}
            at={{ linkNode: result.replica_left.target_name }}
            className="font-medium underline underline-offset-2"
            data-testid="replica-left-link"
          >
            Backups and replicas of {result.replica_left.target_name}
          </NodeLink>
          .
        </Notice>
      ) : null}
    </div>
  );
}

/** The dialog to set, change or turn off replication (D9). */
export function ReplicationDialog({
  mode,
  name,
  current,
  ownerId,
  busy,
  onClose,
  onSubmit,
}: {
  mode: "set" | "off";
  name: string;
  current: ReplicationView;
  ownerId: string | undefined;
  busy: boolean;
  onClose: () => void;
  onSubmit: (req: { target: string | null; interval_s?: number }) => void;
}) {
  const { members } = useClusterNodes();
  const { moving } = useGuestMove();
  const left = useLeftSince();
  const choices = members.filter((m) => m.id !== ownerId);
  const old = current.setting ?? undefined;
  const [target, setTarget] = useState(mode === "set" ? (old?.target_name ?? "") : "");
  const [minutes, setMinutes] = useState(String(old ? Math.round(old.interval_s / 60) : DEFAULT_INTERVAL_MIN));
  const [ticked, setTicked] = useState(false);
  const parsed = parseMinutes(minutes);
  const discards = old !== undefined && (mode === "off" || (target !== "" && target !== old.target_name));
  const ok = mode === "off" ? ticked : target !== "" && parsed.minutes !== undefined && (!discards || ticked);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!ok || busy || moving || left) return;
    if (mode === "off") onSubmit({ target: null });
    else onSubmit({ target, interval_s: (parsed.minutes ?? DEFAULT_INTERVAL_MIN) * 60 });
  };

  return (
    <Dialog
      open
      onClose={onClose}
      title={mode === "off" ? `Turn off replication of ${name}?` : old ? `Change the replication of ${name}` : `Replicate ${name}`}
      description={
        mode === "off"
          ? "No more copies are made, and the replication snapshots on this guest's node are cleared."
          : "A copy of the guest is kept on the target and brought up to date on this interval. The first copy is a full one."
      }
    >
      <form onSubmit={submit} className="space-y-4" noValidate aria-label="Replication">
        {mode === "set" ? (
          <>
            <div className="space-y-1.5">
              <Label htmlFor="repl-target">Target</Label>
              <Select id="repl-target" value={target} onChange={(e) => setTarget(e.target.value)} disabled={busy}>
                <option value="">Choose a node…</option>
                {choices.map((m) => (
                  <option key={m.id} value={m.name}>
                    {m.name}
                    {m.maintenance ? " (in maintenance)" : ""}
                    {m.state === "joining" ? " (joining)" : ""}
                    {m.state === "removing" ? " (being removed)" : ""}
                  </option>
                ))}
              </Select>
              <FieldText>The guest&apos;s own node is not offered: a guest is never replicated to its owner.</FieldText>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="repl-interval">Interval, in minutes</Label>
              <Input id="repl-interval" inputMode="numeric" value={minutes} onChange={(e) => setMinutes(e.target.value)} disabled={busy} />
              <FieldText error={parsed.problem !== undefined}>{parsed.problem ?? "From 1 to 10080 (7 days); 15 by default."}</FieldText>
            </div>
          </>
        ) : null}
        {discards && old ? (
          <div className="space-y-2" data-testid="discard-warning">
            <Notice tone="warn" title={`The replica on ${old.target_name} is discarded`}>
              {old.target_name} is asked to destroy its copy of this guest. If it cannot be asked, the copy stays there until it is
              discarded on the page Backups and replicas.
            </Notice>
            <label className="flex items-center gap-2 text-sm">
              <input type="checkbox" checked={ticked} onChange={(e) => setTicked(e.target.checked)} disabled={busy} />
              Discard the replica on {old.target_name}
            </label>
          </div>
        ) : null}
        <DialogActions>
          {left && !moving ? <LeftReason className="self-center" /> : <MovingReason className="self-center" />}
          <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant={mode === "off" ? "destructive" : "default"} disabled={busy || !ok || moving || left}>
            {mode === "off" ? "Turn off" : "Save"}
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
}
