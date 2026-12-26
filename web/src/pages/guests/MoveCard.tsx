// A guest's Move card and its dialog (ADR 0014 amendment 11, D7 to D10,
// D16): where the guest can move, what is known of its replica there, how
// the last move ended; with ha:manage, the move itself.

import { useEffect, useState, type FormEvent } from "react";

import { api, toApiError, type ApiError } from "@/api/client";
import { useQuery, type Query } from "@/api/hooks";
import { PERMISSIONS, type GuestKind, type LastMove, type MoveRequest, type MoveStarted, type ReplicationView } from "@/api/types";
import { NodeLink, useClusterNodes, useNodeById } from "@/app/node";
import { useSession } from "@/app/session";
import { InlineError } from "@/components/errors";
import { Fact, Facts } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogActions } from "@/components/ui/dialog";
import { Notice } from "@/components/ui/notice";
import { TypedName } from "@/pages/backups/shared";

import { LEVEL_TEXT, ReloadButton, useBelowLevel2, useChange, useGuestOwner } from "./common";
import { LeftReason, MOVING_TEXT, MovingReason, underWay, useGuestMove, useLeftSince } from "./move";
import { abortReason, lostSnapshots } from "./moveText";

/** What the card needs to know of its guest. */
export interface MovableGuest {
  kind: GuestKind;
  id: string;
  name: string;
  state: string;
  /** Install media attached to a VM: they are not copied. */
  media: string[];
}

/** How long a new target may take to report its replica before the card says to look there (D16). */
export const READY_AFTER_MS = 180_000;

/** The Move card. `replication` is the page's one read of the guest's replication. */
export function MoveCard({ guest, replication }: { guest: MovableGuest; replication: Query<ReplicationView> }) {
  const { can } = useSession();
  const below = useBelowLevel2();
  const owner = useGuestOwner();
  const move = useGuestMove();
  // What the open dialog says stays as it was when it was opened (D14).
  const [open, setOpen] = useState<{ target: { id: string; name: string }; ownerName: string } | undefined>();
  const reload = () => {
    move.query?.reload();
    replication.reload();
  };
  const change = useChange(reload);
  const v = move.query?.data;
  const r = replication.data;
  const setting = r?.setting ?? undefined;
  const manage = can(PERMISSIONS.haManage) && !below;

  return (
    <Card data-testid="move-card">
      <CardHeader className="flex flex-row items-center justify-between gap-2">
        <CardTitle>Move</CardTitle>
        <ReloadButton onClick={reload} />
      </CardHeader>
      <CardContent className="space-y-3">
        {below ? (
          <Notice tone="info" title="Not available yet" data-testid="level-note">
            {LEVEL_TEXT}
          </Notice>
        ) : !r ? (
          replication.error ? (
            <p className="text-sm" data-testid="move-unreadable">
              Where the guest can move cannot be read now: its replication setting has no answer.
            </p>
          ) : (
            <p className="text-sm text-muted-foreground">Reading…</p>
          )
        ) : !setting ? (
          <p className="text-sm text-muted-foreground" data-testid="move-needs-replication">
            Set up replication to the node you want to move it to first.
          </p>
        ) : (
          <>
            <Facts>
              <Fact label="Moves to">
                <span data-testid="move-target">{setting.target_name}</span>, its replication target
              </Fact>
              <Fact label="Its replica">
                <ReplicaState r={r} last={v?.last_move ?? undefined} />
              </Fact>
              {underWay(v) ? (
                <Fact label="Now">
                  <span data-testid="move-now">it moves: the top of this page shows how far it is</span>
                </Fact>
              ) : v?.last_move ? (
                <Fact label="Last move">
                  <LastMoveText last={v.last_move} state={guest.state} />
                </Fact>
              ) : null}
            </Facts>
            {!v && move.query?.error ? (
              <p className="text-sm text-muted-foreground" data-testid="last-move-unreadable">
                Whether it moves, and how its last move ended, cannot be read now.
              </p>
            ) : null}
            {change.error ? (
              <div data-testid="move-error">
                <InlineError error={change.error} />
              </div>
            ) : null}
            {manage ? (
              <div className="flex flex-wrap items-center gap-2" data-testid="move-actions">
                <Button size="sm" disabled={move.moving || change.busy} title={move.moving ? MOVING_TEXT : undefined} onClick={() =>
                    setOpen({ target: { id: setting.target, name: setting.target_name }, ownerName: owner.name ?? "this node" })
                  }
                >
                  Move to {setting.target_name}
                </Button>
                <MovingReason />
              </div>
            ) : null}
          </>
        )}
      </CardContent>
      {open ? (
        <MoveDialog
          guest={guest}
          {...open}
          busy={change.busy}
          onClose={() => setOpen(undefined)}
          onSubmit={async (req) => {
            // A has_snapshots refusal goes back to the dialog (D10);
            // anything else is the card's.
            const res = await change.run(async (): Promise<{ started: MoveStarted } | { snapshots: string[] }> => {
              try {
                return { started: await api.startMove(guest.kind, guest.id, req) };
              } catch (err) {
                const names = refusedSnapshots(toApiError(err));
                if (names) return { snapshots: names };
                throw err;
              }
            });
            if (res && "snapshots" in res) return res.snapshots;
            setOpen(undefined);
            if (res) move.started(res.started);
            return undefined;
          }}
        />
      ) : null}
    </Card>
  );
}

/** The ZFS names a has_snapshots refusal carries; undefined for any other error. */
export function refusedSnapshots(e: ApiError): string[] | undefined {
  if (e.code !== "move_refused" || e.details?.reason !== "has_snapshots") return undefined;
  const list = e.details.snapshots;
  return Array.isArray(list) ? list.filter((s): s is string => typeof s === "string") : [];
}

/** What is known of the replica on the target (D7, D16): never "ready" before the target has said so. */
function ReplicaState({ r, last }: { r: ReplicationView; last: LastMove | undefined }) {
  const target = r.setting;
  const ready = r.replica_ready ?? undefined;
  const isReady = ready?.ready === true;
  // The old node after a move: it turns its copy into the replica first.
  const after = !isReady && last?.result === "completed" && last.from === target?.target;
  const [late, setLate] = useState(false);
  useEffect(() => {
    setLate(false);
    if (!after) return;
    const t = window.setTimeout(() => setLate(true), READY_AFTER_MS);
    return () => window.clearTimeout(t);
  }, [after]);
  const at = useNodeById(target?.target);
  if (!target) return null;
  if (isReady) {
    return (
      <span data-testid="move-replica">
        <Badge tone="ok">ready</Badge>
        {ready.missing_bridges.length > 0 ? (
          <span className="block text-xs text-bad">
            {target.target_name} lacks the bridges {ready.missing_bridges.join(", ")}.
          </span>
        ) : null}
      </span>
    );
  }
  return (
    <span data-testid="move-replica">
      {after && late ? (
        <span className="text-warn">
          {target.target_name} has not reported its replica ready; look at{" "}
          <NodeLink to="/" at={{ linkNode: at.linkNode }} className="underline underline-offset-2" data-testid="target-dashboard">
            that node&apos;s health
          </NodeLink>
        </span>
      ) : after ? (
        `no ready replica yet: ${target.target_name} is turning its copy into the replica (about half a minute)`
      ) : (
        `no ready replica yet: ${target.target_name} reports it within about half a minute of a copy`
      )}
    </span>
  );
}

/** How the last move ended, in words (D7). The API records no time for it. */
function LastMoveText({ last, state }: { last: LastMove; state: string }) {
  const { nameOf } = useClusterNodes();
  const from = nameOf(last.from) ?? last.from;
  const to = nameOf(last.to) ?? last.to;
  const down = state === "stopped" || state === "failed";
  if (last.result === "completed") {
    if (last.detail === "start_failed" && down) {
      return (
        <Notice tone="warn" title={`It moved, but did not start on ${to}: start it`} data-testid="last-move">
          From {from} to {to}.
        </Notice>
      );
    }
    return (
      <span data-testid="last-move">
        completed, from {from} to {to}
        {last.detail === "start_failed" ? "; it did not start there by itself" : ""}
      </span>
    );
  }
  return (
    <span data-testid="last-move">
      aborted (from {from} to {to}): {abortReason(last.detail)}.{down ? " The guest is not running now." : ""}
    </span>
  );
}

/**
 * The dialog of a move (D9, D10). `onSubmit` answers with the ZFS names of
 * a has_snapshots refusal, or nothing when the move began or was refused
 * otherwise.
 */
export function MoveDialog({
  guest,
  target,
  ownerName,
  busy,
  onClose,
  onSubmit,
}: {
  guest: MovableGuest;
  target: { id: string; name: string };
  ownerName: string;
  busy: boolean;
  onClose: () => void;
  onSubmit: (req: MoveRequest) => Promise<string[] | undefined>;
}) {
  const { moving } = useGuestMove();
  const left = useLeftSince();
  // Each round reads the guest's snapshots anew, and takes a new name.
  const [round, setRound] = useState(0);
  const [refused, setRefused] = useState<string[]>([]);
  const [matches, setMatches] = useState(false);
  const { kind, id, name, state, media } = guest;
  const own = useQuery(`move-snapshots:${kind}:${id}:${round}`, (o) =>
    kind === "vm" ? api.snapshots(id, o) : api.containerSnapshots(id, o),
  );
  const again = () => {
    setMatches(false);
    setRound((n) => n + 1);
  };
  const read = own.data !== undefined && !own.error;
  const lost = read ? lostSnapshots(own.data?.items ?? [], refused) : [];
  const discards = lost.length > 0;
  const ok = read && !moving && !left && (!discards || matches);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!ok || busy) return;
    const names = await onSubmit({ to: target.id, discard_snapshots: discards });
    if (names) {
      setRefused(names);
      again();
    }
  };

  return (
    <Dialog
      open
      // Not while the request runs: its refusal may be for this dialog.
      onClose={() => {
        if (!busy) onClose();
      }}
      title={`Move ${name} to ${target.name}?`}
    >
      <form onSubmit={(e) => void submit(e)} className="space-y-4" noValidate aria-label="Move">
        <ul className="ml-4 list-disc space-y-1 text-sm" data-testid="move-facts">
          {state === "stopped" ? (
            <>
              <li>The guest is copied a last time and activated on {target.name}.</li>
              <li>It is stopped now, and stays stopped.</li>
            </>
          ) : (
            <>
              <li>
                The guest is copied while it runs, stopped, copied a last time and started on {target.name}.
              </li>
              <li>It is down for the time of its shutdown plus some seconds.</li>
            </>
          )}
          {state === "stopping" ? (
            <li data-testid="move-stopping">
              It is stopping now: the move waits for it{kind === "vm" ? " or forces it off" : ""}, and then starts it on {target.name}, although
              it was asked to stop.
            </li>
          ) : null}
          <li>Its replication then goes back to {ownerName}.</li>
          <li>Its backup files stay on {ownerName}.</li>
          {media.length > 0 ? (
            <li data-testid="move-media">
              Its install media stay on {ownerName}: <span className="font-mono text-xs">{media.join(", ")}</span>.
            </li>
          ) : null}
          <li>A move needs both nodes up; it is not high availability.</li>
        </ul>
        {own.error ? (
          <div className="space-y-2" data-testid="move-snapshots-unreadable">
            <Notice tone="warn" title="The guest's snapshots cannot be read">
              A move destroys them, so it is not started before they are known.
            </Notice>
            <InlineError error={own.error} />
            <Button type="button" size="sm" variant="outline" onClick={again}>
              Read them again
            </Button>
          </div>
        ) : !read ? (
          <p className="text-sm text-muted-foreground">Reading the guest&apos;s snapshots…</p>
        ) : discards ? (
          <div className="space-y-3">
            <Notice tone="warn" title="The move destroys these snapshots" data-testid="move-snapshots">
              <ul className="ml-4 list-disc">
                {lost.map((s) => (
                  <li key={s.key} className="break-all">
                    {s.label}
                  </li>
                ))}
              </ul>
            </Notice>
            <TypedName key={round} name={name} disabled={busy} onMatch={setMatches} />
          </div>
        ) : null}
        <DialogActions>
          {left && !moving ? <LeftReason className="self-center" /> : <MovingReason className="self-center" />}
          <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant={discards ? "destructive" : "default"} disabled={busy || !ok}>
            {discards ? `Destroy the snapshots and move ${name}` : `Move ${name}`}
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
}
