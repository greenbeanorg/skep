// A guest's planned move as its page sees it (ADR 0014 amendment 11, D6,
// D13 to D15): one read of GET …/move for the whole page, whether what
// changes the guest is refused now, which node owns the guest, and what
// the page did about the move. One set for a VM and a jail.

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { api, type ApiError } from "@/api/client";
import { useQuery, type Query } from "@/api/hooks";
import type { GuestKind, MoveStarted, MoveView } from "@/api/types";
import { useClusterNodes } from "@/app/node";
import { isActivating } from "@/components/refusals";

/** The read of the guest's move in the background (D6). */
export const MOVE_REFRESH_MS = 10_000;
/** The same while the guest moves (D6). */
export const MOVE_ACTIVE_MS = 1_000;
/** How long a page says "being activated" before it shows the ordinary error (D13). */
export const ACTIVATING_MS = 60_000;

/** How long the page looks every second for a move it started and does not see. */
export const UNSEEN_MS = 30_000;

/** The words beside everything the agent refuses while the guest moves (D14). */
export const MOVING_TEXT = "The guest is moving";

export interface GuestMove {
  /** GET …/move, shared by the card and the notice; undefined outside a guest's page. */
  query: Query<MoveView> | undefined;
  /** What changes the guest is refused now (D14). */
  moving: boolean;
  /** The guest's owner by node ID; undefined while it is not known. */
  ownerId: string | undefined;
  /**
   * Counts the changes of the owner. In a query's key it drops what was
   * read of the guest on the node it left (D15).
   */
  generation: number;
  /** Whether the guest is known to have run when this move began (D11). */
  ran: boolean;
  /** The new owner activates the guest: reads of it are refused for a moment. */
  activating: boolean;
  /** The node the guest arrived on while the page was open, until dismissed. */
  arrivedOn: string | undefined;
  dismissArrival: () => void;
  /** A move this page started. */
  started: (m: MoveStarted) => void;
  /** The move this page asked to abort. */
  abortAsked: string | undefined;
  askedAbort: (moveId: string) => void;
}

const NO_MOVE: GuestMove = {
  query: undefined,
  moving: false,
  ownerId: undefined,
  generation: 0,
  ran: false,
  activating: false,
  arrivedOn: undefined,
  dismissArrival: () => undefined,
  started: () => undefined,
  abortAsked: undefined,
  askedAbort: () => undefined,
};

const GuestMoveContext = createContext<GuestMove>(NO_MOVE);

export function GuestMoveProvider({ value, children }: { value: GuestMove; children: ReactNode }) {
  return <GuestMoveContext.Provider value={value}>{children}</GuestMoveContext.Provider>;
}

/** The move of the guest whose page this is; outside one, no move. */
export function useGuestMove(): GuestMove {
  return useContext(GuestMoveContext);
}

/** Whether a move is under way, as GET …/move says it. */
export function underWay(v: MoveView | undefined): boolean {
  return Boolean(v?.moving || v?.activation_pending);
}

/** The guest's own read, as the two pages make it. */
interface Served<T> {
  body: T;
  servedBy: string | undefined;
}

/**
 * The state of a guest's page around its move. `served` is the guest's own
 * read with the node that answered it; `active` says whether a guest is
 * running, starting or stopping. The page is mounted once per guest.
 */
export function useGuestMoveState<T extends { moving?: unknown }>(
  kind: GuestKind,
  id: string,
  served: Query<Served<T>>,
  active: (guest: T) => boolean,
): { move: GuestMove; servedBy: string | undefined; error: ApiError | undefined } {
  const { homeId } = useClusterNodes();
  const [started, setStarted] = useState<MoveStarted | undefined>();
  const [abortAsked, setAbortAsked] = useState<string | undefined>();
  const [arrivedOn, setArrivedOn] = useState<string | undefined>();
  const [fast, setFast] = useState(false);

  const query = useQuery<MoveView>(`move:${kind}:${id}`, (o) => api.move(kind, id, o), {
    refreshMs: fast ? MOVE_ACTIVE_MS : MOVE_REFRESH_MS,
    patient: true,
  });
  const v = query.data;
  const own = started !== undefined && v?.last_move?.move_id !== started.move_id;
  const wantFast = underWay(v) || own;
  useEffect(() => setFast(wantFast), [wantFast]);
  useEffect(() => {
    if (started !== undefined && v?.last_move?.move_id === started.move_id) setStarted(undefined);
  }, [started, v]);

  // A started move that is not seen any more, for example because another
  // one ended while the page was hidden, is not waited for longer.
  const waits = started !== undefined && !underWay(v);
  useEffect(() => {
    if (!waits) return;
    const t = window.setTimeout(() => setStarted(undefined), UNSEEN_MS);
    return () => window.clearTimeout(t);
  }, [waits]);

  // While the new owner activates the guest it refuses to read it (R4):
  // the last data stays, for a minute at most.
  const refused = isActivating(served.error);
  const [since, setSince] = useState<number | undefined>();
  useEffect(() => setSince(refused ? Date.now() : undefined), [refused]);
  const activating = refused && (since === undefined || Date.now() - since <= ACTIVATING_MS);

  // Who owns the guest: the node that answered its last good read, or,
  // once its new owner has refused to read it, the move's target until the
  // next good read.
  const answeredBy = served.data ? (served.data.servedBy ?? homeId) : undefined;
  const [target, setTarget] = useState<{ id: string; at: number | undefined } | undefined>();
  const to = refused ? v?.to : undefined;
  const readAt = served.updatedAt;
  useEffect(() => {
    if (to) setTarget({ id: to, at: readAt });
  }, [to, readAt]);
  const newOwner = to ?? (target !== undefined && target.at === readAt ? target.id : undefined);
  const ownerId = newOwner ?? answeredBy;
  // Counted at the new owner's first good answer: until then it refuses to
  // read anything of the guest, and the cards keep their last data.
  const [owner, setOwner] = useState<{ id: string | undefined; generation: number }>({ id: undefined, generation: 0 });
  if (answeredBy !== undefined && owner.id !== answeredBy) {
    setOwner({ id: answeredBy, generation: owner.id === undefined ? 0 : owner.generation + 1 });
  }

  // The guest answered from another node than before: it has arrived.
  const answered = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (answeredBy === undefined) return;
    if (answered.current !== undefined && answered.current !== answeredBy) setArrivedOn(answeredBy);
    answered.current = answeredBy;
  }, [answeredBy]);

  // Whether the guest ran when the move began: said by the start's answer,
  // or seen (it is active, or is copied or started by the move).
  const moveId = v?.moving ? v.move_id : undefined;
  const [ranIn, setRanIn] = useState<string | undefined>();
  const isUp = served.data !== undefined && !refused && active(served.data.body);
  const seenRunning = isUp || v?.step === "copying" || v?.step === "starting";
  useEffect(() => {
    if (moveId !== undefined && seenRunning) setRanIn(moveId);
  }, [moveId, seenRunning]);
  const ran = started !== undefined && started.move_id === moveId ? started.was_running : moveId !== undefined && ranIn === moveId;

  const reread = query.reload;
  const onStarted = useCallback(
    (m: MoveStarted) => {
      setStarted(m);
      setArrivedOn(undefined);
      reread();
    },
    [reread],
  );
  const dismissArrival = useCallback(() => setArrivedOn(undefined), []);

  const moving = Boolean(served.data?.body.moving) || underWay(v) || activating;
  const generation = owner.generation;
  const move = useMemo<GuestMove>(
    () => ({
      query,
      moving,
      ownerId,
      generation,
      ran,
      activating,
      arrivedOn,
      dismissArrival,
      started: onStarted,
      abortAsked,
      askedAbort: setAbortAsked,
    }),
    [query, moving, ownerId, generation, ran, activating, arrivedOn, dismissArrival, onStarted, abortAsked],
  );
  return {
    move,
    servedBy: newOwner ?? served.data?.servedBy,
    error: activating ? undefined : served.error,
  };
}

/** A query key of something read of the guest: a new owner reads it anew (D15). */
export function useOwnerKey(key: string): string {
  const { generation } = useGuestMove();
  return generation === 0 ? key : `${key}#${generation}`;
}

/** Runs `refresh` in the background once the guest's move has ended here. */
export function useAfterMove(refresh: () => void): void {
  const { moving } = useGuestMove();
  const was = useRef(false);
  useEffect(() => {
    if (was.current && !moving) refresh();
    was.current = moving;
  }, [moving, refresh]);
}

/** Whether the guest has changed its node since this component appeared: an open dialog then names the wrong nodes (D15). */
export function useLeftSince(): boolean {
  const { generation } = useGuestMove();
  const [at] = useState(generation);
  return generation !== at;
}

/** Beside the button of a dialog the guest has moved away from. */
export function LeftReason({ className }: { className?: string }) {
  return (
    <span className={`text-xs text-muted-foreground ${className ?? ""}`} data-testid="left-reason">
      The guest is on another node now: close this and open it again.
    </span>
  );
}

/** The reason beside what is disabled while the guest moves (D14). */
export function MovingReason({ className }: { className?: string }) {
  const { moving } = useGuestMove();
  if (!moving) return null;
  return (
    <span className={`text-xs text-muted-foreground ${className ?? ""}`} data-testid="moving-reason">
      {MOVING_TEXT}.
    </span>
  );
}
