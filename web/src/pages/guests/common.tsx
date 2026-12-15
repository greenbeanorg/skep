// What the two cards of a guest's page (Replication, Backups) and the page
// "Backups and replicas" share (ADR 0014, step 9a-4): the refresh intervals
// (D6), the one-shot runner of a change (D7), the typed-name check (D16,
// D18, D19), the daily hour in UTC and local time (D10), and the feature
// level (D12).

import { useCallback, useRef, useState } from "react";

import { ApiError, toApiError } from "@/api/client";
import type { Task } from "@/api/types";
import { useClusterNodes } from "@/app/node";
import { useNodeScope } from "@/app/nodescope";
import { Button } from "@/components/ui/button";

/** A card's background refresh (D6). */
export const CARD_REFRESH_MS = 10_000;
/** A card's refresh while a task it started or names is unfinished (D6). */
export const CARD_ACTIVE_MS = 2_000;
/** The page's lists' background refresh (D6). */
export const LIST_REFRESH_MS = 30_000;

const DONE = new Set(["succeeded", "failed", "cancelled", "interrupted"]);

/** Whether a task status is final. */
export function isDone(status: string | undefined): boolean {
  return status !== undefined && DONE.has(status);
}

/**
 * Whether a typed name confirms a guest's name: exactly, character for
 * character. No trimming, no case folding: "web1 " and "Web1" do not
 * confirm "web1".
 */
export function nameMatches(typed: string, name: string): boolean {
  return name !== "" && typed === name;
}

/**
 * The error of a change whose outcome is unknown: the request may have
 * reached the server, and no answer came back (D7). The change is not
 * sent again.
 */
export const CODE_OUTCOME_UNKNOWN = "outcome_unknown";

/** A change's error as the card shows it: a lost connection is an unknown outcome. */
export function changeError(err: unknown): ApiError {
  const e = toApiError(err);
  if (e.isNetwork && e.method !== "GET") {
    return new ApiError(
      0,
      CODE_OUTCOME_UNKNOWN,
      "The request was sent and no answer came back, so whether it was carried out is unknown. It was not repeated: look at the current state (reloaded below) before you try again",
      { node: e.node, method: e.method },
    );
  }
  return e;
}

/** Whether an error leaves the outcome of a change unknown (a forward's or the client's). */
export function isUnknownOutcome(e: ApiError): boolean {
  return e.code === CODE_OUTCOME_UNKNOWN || e.details?.outcome === "unknown";
}

/**
 * Runs one change at a time and never repeats it (D7). After any error
 * the caller's reload runs once, so that an unknown outcome is followed by
 * the current state, never by a second request.
 */
export function useChange(reload: () => void): {
  busy: boolean;
  error: ApiError | undefined;
  setError: (e: ApiError | undefined) => void;
  run: <T>(fn: () => Promise<T>) => Promise<T | undefined>;
} {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<ApiError | undefined>();
  const inFlight = useRef(false);
  const run = useCallback(
    async <T,>(fn: () => Promise<T>): Promise<T | undefined> => {
      if (inFlight.current) return undefined;
      inFlight.current = true;
      setBusy(true);
      setError(undefined);
      try {
        return await fn();
      } catch (err) {
        setError(changeError(err));
        reload();
        return undefined;
      } finally {
        inFlight.current = false;
        setBusy(false);
      }
    },
    [reload],
  );
  return { busy, error, setError, run };
}

/** The guest's owner on its page: its ID and member name (from the guest's scope). */
export function useGuestOwner(): { id: string | undefined; name: string | undefined } {
  const scope = useNodeScope();
  const { homeId, homeName } = useClusterNodes();
  if (scope.node) return { id: scope.node, name: scope.linkNode ?? scope.label };
  return { id: homeId, name: homeName };
}

/**
 * Whether the cluster is below feature level 2, from GET /cluster (D12).
 * False while unknown: the server still refuses with `level`.
 */
export function useBelowLevel2(): boolean {
  const { cluster } = useClusterNodes();
  const level = cluster?.data?.feature_level;
  return typeof level === "number" && level < 2;
}

/** The text of the level refusal, said before any action is offered (D12). */
export const LEVEL_TEXT =
  "The cluster is at feature level 1: raise it to 2 first (skep-cluster feature-level, on any node). Nothing here can be changed until then.";

/** "HH:00 UTC (HH:MM local)" for a daily hour, the local time for the day of `now` (D10). */
export function dailyHourText(hour: number, now: Date = new Date()): string {
  const hh = String(hour).padStart(2, "0");
  const at = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate(), hour));
  const local = at.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  return `${hh}:00 UTC (${local} your time)`;
}

/** A UTC time and the browser's local time beside it. */
export function utcAndLocal(iso: string | null | undefined): string {
  if (!iso) return "";
  const t = Date.parse(iso);
  if (!Number.isFinite(t)) return iso;
  const d = new Date(t);
  const utc = `${d.toISOString().slice(0, 16).replace("T", " ")} UTC`;
  const local = d.toLocaleString(undefined, { month: "short", day: "2-digit", hour: "2-digit", minute: "2-digit" });
  return `${utc} (${local} your time)`;
}

/** A Task to follow from a task ID alone: TaskLine reads the rest on the node that runs it. */
export function taskStub(id: string, nodeId: string | undefined): Task {
  return {
    id,
    node_id: nodeId ?? "",
    type: "",
    status: "pending",
    actor: { id: "", name: "" },
    cancellable: false,
    created_at: new Date(0).toISOString(),
  } as Task;
}

/** The "Reload" control of a card or a list (D6). */
export function ReloadButton({ onClick, label = "Reload" }: { onClick: () => void; label?: string }) {
  return (
    <Button variant="outline" size="sm" onClick={onClick} data-testid="reload">
      {label}
    </Button>
  );
}
