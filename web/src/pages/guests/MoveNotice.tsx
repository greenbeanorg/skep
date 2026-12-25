// The top of a guest's page while it moves (ADR 0014 amendment 11, D11 to
// D13): the steps, the present one with its message and how long it has
// lasted, Abort; "being activated" in place of a read's error; and "is on
// X now" once the guest has arrived.

import { useCallback, useState } from "react";

import { api } from "@/api/client";
import { PERMISSIONS, type GuestKind } from "@/api/types";
import { useClusterNodes } from "@/app/node";
import { useSession } from "@/app/session";
import { InlineError } from "@/components/errors";
import { Button } from "@/components/ui/button";
import { Dialog, DialogActions } from "@/components/ui/dialog";
import { Notice } from "@/components/ui/notice";
import { formatDuration } from "@/lib/format";

import { useChange } from "./common";
import { underWay, useGuestMove } from "./move";
import { STEP_TEXT, STEP_UNKNOWN, abortOffered, stepsOf } from "./moveText";

/** Everything the page's top says about the guest's move. `name` is unknown on a page opened during the activation. */
export function MoveNotices({ kind, id, name }: { kind: GuestKind; id: string; name: string | undefined }) {
  const { query, activating, arrivedOn, dismissArrival } = useGuestMove();
  const { nameOf } = useClusterNodes();
  const to = query?.data?.to ? (nameOf(query.data.to) ?? query.data.to) : undefined;
  return (
    <>
      {arrivedOn ? (
        <Notice tone="ok" className="mb-4" data-testid="arrived-notice" title={`${name ?? "The guest"} is on ${nameOf(arrivedOn) ?? arrivedOn} now`}>
          <button type="button" className="text-xs underline underline-offset-2" onClick={dismissArrival}>
            Dismiss
          </button>
        </Notice>
      ) : null}
      <Progress kind={kind} id={id} name={name} to={to} />
      {activating ? (
        <Notice tone="info" className="mb-4" data-testid="activating-notice" title={`It is being activated on ${to ?? "its new node"}`}>
          For a moment the new node does not serve it. This page goes on reading.
        </Notice>
      ) : null}
    </>
  );
}

function Progress({ kind, id, name, to }: { kind: GuestKind; id: string; name: string | undefined; to: string | undefined }) {
  const { query, ran, ownerId, abortAsked, askedAbort } = useGuestMove();
  const { can } = useSession();
  const { nameOf } = useClusterNodes();
  // The move the open confirmation is about: never a later one.
  const [confirm, setConfirm] = useState<string | undefined>();
  const [refusedFor, setRefusedFor] = useState<string | undefined>();
  const reread = query?.reload;
  const change = useChange(useCallback(() => reread?.(), [reread]));
  const v = query?.data;
  const on = underWay(v);
  const moveId = v?.move_id;
  const target = to ?? "its new node";
  const from = v?.from ? (nameOf(v.from) ?? v.from) : "its node";
  const aborting = on && (v?.step === "aborting" || (abortAsked !== undefined && abortAsked === moveId));
  const offered = v !== undefined && !aborting && can(PERMISSIONS.haManage) && abortOffered(v, ownerId);
  const steps = stepsOf(ran);
  // A step this guest does not go through is not named: a stopped guest
  // passes "stopping" without being stopped.
  const step = v?.step && (steps.includes(v.step) || v.step === "converting") ? v.step : undefined;
  const lasted = v?.since ? Math.max(0, Math.round((Date.now() - Date.parse(v.since)) / 1000)) : undefined;
  const at = step ? steps.indexOf(step) : -1;

  return (
    <>
      {on && v ? (
        <Notice tone="info" className="mb-4" data-testid="move-progress" title={aborting ? `Aborting the move to ${target}` : `Moving to ${target}`}>
          <div className="space-y-2">
            {aborting ? (
              <p data-testid="move-aborting">
                The guest stays on {from} and is started again if it ran.
                {v.step === "aborting" && v.message ? ` Now: ${v.message}.` : ""}
              </p>
            ) : (
              <>
                <ol className="space-y-0.5" data-testid="move-steps">
                  {steps.map((s, i) => (
                    <li
                      key={s}
                      data-step={s}
                      aria-current={s === step ? "step" : undefined}
                      className={s === step ? "font-medium" : i < at ? "text-muted-foreground line-through" : "text-muted-foreground"}
                    >
                      {STEP_TEXT[s]}
                    </li>
                  ))}
                </ol>
                <p data-testid="move-step-now">
                  {v.step === undefined || (v.step as string) === "" ? (
                    STEP_UNKNOWN
                  ) : step ? (
                    <>
                      Now: {v.message || STEP_TEXT[step]}
                      {lasted !== undefined ? <span className="text-muted-foreground"> (for {formatDuration(lasted)})</span> : null}
                    </>
                  ) : null}
                </p>
              </>
            )}
            {offered ? (
              <Button size="sm" variant="outline" disabled={change.busy} onClick={() => setConfirm(moveId)}>
                Abort the move
              </Button>
            ) : null}
          </div>
        </Notice>
      ) : null}
      {change.error && refusedFor !== undefined && (moveId === undefined || moveId === refusedFor) ? (
        <div className="mb-4" data-testid="abort-error">
          <InlineError error={change.error} />
        </div>
      ) : null}
      {moveId && confirm === moveId && on ? (
        <Dialog
          open
          onClose={() => setConfirm(undefined)}
          title={`Abort the move of ${name ?? "the guest"}?`}
          description={`The guest stays on ${from} and is started again if it ran.`}
        >
          <DialogActions>
            <Button variant="outline" onClick={() => setConfirm(undefined)}>
              Let it move
            </Button>
            <Button
              variant="destructive"
              disabled={change.busy}
              onClick={async () => {
                setConfirm(undefined);
                setRefusedFor(moveId);
                const r = await change.run(() => api.abortMove(kind, id, moveId));
                if (r) {
                  askedAbort(moveId);
                  reread?.();
                }
              }}
            >
              Abort the move
            </Button>
          </DialogActions>
        </Dialog>
      ) : null}
    </>
  );
}
