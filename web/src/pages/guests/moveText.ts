// A planned move in words (ADR 0014 amendment 11, D7, D10, D11). No React
// state here.

import type { MoveStep, MoveView, Snapshot } from "@/api/types";

/** The steps of a guest that ran when the move began, in order (D11). */
const STEPS_RAN: readonly MoveStep[] = [
  "marking",
  "copying",
  "stopping",
  "last_copy",
  "confirming",
  "changing_owner",
  "activating",
  "starting",
];
/** Without what only a running guest needs. */
const STEPS_STOPPED = STEPS_RAN.filter((s) => s !== "copying" && s !== "stopping" && s !== "starting");

/** The steps the page can see of a move: the old copy's conversion runs after the owner changed, where the page no longer looks. */
export function stepsOf(ran: boolean): readonly MoveStep[] {
  return ran ? STEPS_RAN : STEPS_STOPPED;
}

export const STEP_TEXT: Record<MoveStep, string> = {
  marking: "Marking the guest as moving",
  copying: "Copying it while it runs",
  stopping: "Stopping it",
  last_copy: "Copying it a last time",
  confirming: "Asking the target to confirm its copy",
  changing_owner: "Changing its owner",
  activating: "Activating it on the target",
  starting: "Starting it on the target",
  converting: "Turning the old copy into the replica",
  aborting: "Aborting the move",
};

/** An empty step while the guest moves (D11): not an error. */
export const STEP_UNKNOWN = "The move goes on; its step is not known right now.";

/**
 * Whether an abort is still offered (D12): up to the target's
 * confirmation, and while the step is not known as long as the guest is
 * still the old node's.
 */
export function abortOffered(v: MoveView, ownerId: string | undefined): boolean {
  if (!v.moving || !v.move_id || v.activation_pending) return false;
  if (!v.step) return v.from !== undefined && v.from === ownerId;
  return ["marking", "copying", "stopping", "last_copy", "confirming"].includes(v.step);
}

/** Why a move was aborted, by the detail the cluster records (D7). */
export const ABORT_TEXT: Record<string, string> = {
  marking: "the guest's node did not see the move begin",
  leave_refused: "the guest's node could not mark it as moving (another task of it ran)",
  copy_failed: "a copy to the target failed",
  stop_failed: "the guest could not be stopped",
  full_copy: "the last copy would have been a full copy",
  base_mismatch: "the target's copy was not the last copy of the move",
  confirm_failed: "the target did not confirm its copy",
  activation_refused: "the target can no longer start the guest's copy",
  stalled: "a step made no progress for ten minutes",
  owner_refused: "the cluster refused the change of owner",
  failed: "a step failed",
  operator: "it was asked to abort",
  restarted: "skep-api on the guest's node started again in the middle of it",
};

export function abortReason(detail: string | undefined): string {
  if (!detail) return "no reason was recorded";
  return ABORT_TEXT[detail] ?? detail;
}

/** One snapshot a move would destroy, as the dialog lists it. */
export interface LostSnapshot {
  key: string;
  label: string;
}

/** Skep's own snapshot names in ZFS end in the snapshot's ID. */
const SKEP_SNAPSHOT = /@skep-([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$/;

/**
 * The snapshots a move would destroy (D10): the guest's own by the names
 * the operator gave them, each once however many disks it covers, then the
 * ZFS names of a refusal that belong to none of them.
 */
export function lostSnapshots(own: Snapshot[], zfs: readonly string[]): LostSnapshot[] {
  const out: LostSnapshot[] = own.map((s) => ({ key: s.id, label: s.name }));
  const seen = new Set(out.map((s) => s.key));
  for (const name of zfs) {
    const key = SKEP_SNAPSHOT.exec(name)?.[1] ?? name;
    if (own.some((s) => s.id === key) || seen.has(name)) continue;
    seen.add(name);
    out.push({ key: name, label: name });
  }
  return out;
}
