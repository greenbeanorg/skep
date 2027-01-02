// The refusals of replication, backups, restores and set-aside copies in
// plain words (ADR 0014, step 9a-4, D17), and those of a planned move
// (amendment 11, D18). REFUSAL_REASONS is every details.reason the Go code
// gives with each code, from the facts files
// (docs/decisions/0014-evidence/9a4-facts-20261215.md, R7, and
// 9b1b-facts-20261224.md, "Why a move is refused"; the agent's own look at the
// cluster's state, amendment 12, D12);
// refusals.test.ts fails when one has no text. A reason not in the table
// falls back to the server's words, never to a code alone.

import type { ApiError } from "@/api/client";

export const REFUSAL_CODES = [
  "replication_refused",
  "backup_refused",
  "restore_refused",
  "set_aside_refused",
  "move_refused",
  "activation_refused",
] as const;
export type RefusalCode = (typeof REFUSAL_CODES)[number];

/** Every details.reason of R7's table, by code. */
export const REFUSAL_REASONS: Record<RefusalCode, readonly string[]> = {
  replication_refused: [
    "directory_pool",
    "no_zfs_disk",
    "several_pools",
    "encrypted",
    "busy",
    "invalid",
    "is_owner",
    "no_replica_pool",
    "base_mismatch",
    "mac_in_use",
    "receive_failed",
    "checksum",
    "not_found",
    "level",
    "target_unusable",
    "not_owner",
    "not_configured",
    "maintenance",
    "target_not_member",
    "target_is_owner",
    "not_current",
    "in_use",
    "not_target",
    "moving",
  ],
  backup_refused: [
    "invalid",
    "directory_pool",
    "no_zfs_disk",
    "several_pools",
    "encrypted",
    "not_configured",
    "directory_unsafe",
    "busy",
    "no_space",
    "not_owner",
    "level",
  ],
  restore_refused: [
    "not_configured",
    "directory_unsafe",
    "kind",
    "not_owner",
    "not_found",
    "invalid",
    "duplicate",
    "format",
    "truncated",
    "checksum",
    "no_pool",
    "directory_pool",
    "no_zfs_disk",
    "several_pools",
    "encrypted",
    "missing_bridges",
    "no_space",
    "busy",
    "running",
    "has_clones",
  ],
  set_aside_refused: ["busy", "invalid", "has_clones", "held"],
  move_refused: [
    "level",
    "not_current",
    "not_owner",
    "moving",
    "not_target",
    "maintenance",
    "target_unusable",
    "not_ready",
    "busy",
    "full_copy_needed",
    "invalid",
    "invalid_request",
    "no_move",
    "too_late",
    "replica_pool",
    "directory_pool",
    "no_zfs_disk",
    "several_pools",
    "encrypted",
    "quarantined",
    "failed",
    "has_snapshots",
    "has_clones",
    "held",
    "replica_present",
    "converting",
    "running",
    "wrong_base",
    "move_open",
    "still_owner",
    "no_watchdog",
  ],
  activation_refused: [
    "not_ready",
    "wrong_base",
    "quota_below_usage",
    "name_in_use",
    "mac_in_use",
    "interface_in_use",
    "missing_bridges",
    "firmware_missing",
    "bhyve_unavailable",
    "place_taken",
    "parent_unusable",
    "converting",
    "not_pending",
  ],
};

/** Texts shared by more than one code. */
const SHARED: Record<string, string> = {
  directory_pool: "The guest is in a directory pool: only guests on ZFS pools can be copied",
  no_zfs_disk: "The VM has no disk in a ZFS pool",
  several_pools: "The VM's disks are in more than one ZFS pool",
  encrypted: "The guest's dataset is encrypted: this version does not copy encrypted guests",
  level: "The cluster's feature level must be raised to 2 first",
  not_owner: "This node does not own the guest",
  not_configured: "This node has no backup directory",
  directory_unsafe: "The backup directory is not safe",
  checksum: "The data does not match its checksum",
  invalid: "The request cannot be carried out on this node",
};

/** One text per code and reason: what was refused, in plain words. */
export const REFUSAL_TEXT: Record<RefusalCode, Record<string, string>> = {
  replication_refused: {
    ...SHARED,
    busy: "Replication is busy: another copy is going on",
    is_owner: "A guest is never replicated to the node that owns it",
    no_replica_pool: "The target has no ZFS pool for replicas",
    base_mismatch: "The replica is not at the base of this copy: a full copy is needed",
    mac_in_use: "A guest on the target holds one of this guest's MAC addresses",
    receive_failed: "The target could not store the copy",
    not_found: "This node does not hold the guest",
    target_unusable: "The target cannot be used now",
    not_configured: "The guest is not replicated",
    maintenance: "The guest's node or its target is in maintenance",
    target_not_member: "No member of this cluster has that name",
    target_is_owner: "The target must be another node than the guest's own",
    not_current: "This node's copy of the cluster state is not current: nothing was discarded",
    in_use: "This replica is in use: this node is the guest's replication target",
    not_target: "The target says it is not the guest's replication target",
    moving: "The guest is moving",
  },
  backup_refused: {
    ...SHARED,
    busy: "Backups are busy: try again when the running one has finished",
    no_space: "The backup directory has not enough free space",
  },
  restore_refused: {
    ...SHARED,
    directory_pool: "Guests are restored into ZFS pools only",
    kind: "The backup is of another kind of guest",
    not_owner: "Restore over the original runs on the node that owns the guest",
    not_found: "The guest no longer exists: restore it as a new guest",
    invalid: "The restore cannot be carried out as asked",
    duplicate: "More than one file holds this backup: keep one",
    format: "The backup file is of a newer format than this build reads",
    truncated: "The backup file ends too early",
    checksum: "The backup file does not match its checksum",
    no_pool: "This node has no such pool",
    missing_bridges: "This node lacks bridges the guest's network interfaces use",
    no_space: "The pool has not enough free space for the restore",
    busy: "A restore, a backup or a copy of the guest has not finished",
    running: "The guest must be stopped first",
    has_clones: "The guest's snapshots have clones: delete them first",
  },
  set_aside_refused: {
    busy: "The restore that set this copy aside has not settled yet",
    invalid: "This is not a set-aside copy",
    has_clones: "A clone depends on a snapshot of this copy: delete it first",
    held: "A snapshot of this copy has a hold Skep did not take: release it first",
  },
  move_refused: {
    ...SHARED,
    not_current: "This node's copy of the cluster state is not current: ask again",
    moving: "The guest is moving already",
    not_target: "A guest moves only to its replication target",
    maintenance: "The guest's node or its target is in maintenance",
    target_unusable: "The target cannot be used now",
    not_ready: "The target has not said yet that its replica is ready",
    busy: "The guest's node runs another move, or a backup or a restore of the guest has not finished",
    full_copy_needed: "The next copy to the target would be a full one: wait for the first copy",
    invalid: "The cluster refused the move",
    invalid_request: "The cluster refused the move",
    no_move: "There is no such move to abort: it is over, or another one is under way",
    too_late: "It is too late to abort: the guest's owner has changed, or the move has ended",
    replica_pool: "The guest is not in the nodes' replication pool",
    directory_pool: "The guest is in a directory pool: only guests on ZFS pools can be moved",
    encrypted: "The guest's dataset is encrypted: this version does not move encrypted guests",
    quarantined: "The jail is quarantined: delete or repair it first",
    failed: "The VM is in state failed: stop it or force-stop it first",
    has_snapshots: "The guest has snapshots that a move destroys",
    has_clones: "A clone depends on a snapshot of the guest: delete the clone first",
    held: "A snapshot of the guest has a hold Skep did not take: release it first",
    replica_present: "The guest's own node still holds a replica of it",
    converting: "The old copy is being turned into the replica",
    running: "The guest still runs: its last copy needs it stopped",
    wrong_base: "The guest's data is not at the move's last copy",
    move_open: "The cluster's state shows the move still under way: the guest cannot be given back yet",
    still_owner: "The cluster's state says that this node still owns the guest",
    no_watchdog: "HA is on for the guest, and the target's node does not accept HA without a watchdog",
  },
  activation_refused: {
    not_ready: "The target holds no ready replica of the guest",
    wrong_base: "The target's replica is not at the copy the move made",
    quota_below_usage: "The jail's disk quota is below what its copy uses: raise the quota first",
    name_in_use: "The target has another guest with this name",
    mac_in_use: "A guest on the target holds one of this guest's MAC addresses",
    interface_in_use: "A jail on the target has this jail's interface name",
    missing_bridges: "The target lacks bridges the guest's network interfaces use",
    firmware_missing: "The target lacks the UEFI firmware this VM boots with",
    bhyve_unavailable: "bhyve cannot run a VM on the target",
    place_taken: "A dataset is already where the guest would go on the target",
    parent_unusable: "The dataset the guest would go under on the target cannot take it",
    converting: "The target is still turning its own copy of the guest into the replica: try again shortly",
    not_pending: "The cluster's state shows no activation of this move pending on the node",
  },
};

export function isRefusalCode(code: string): code is RefusalCode {
  return (REFUSAL_CODES as readonly string[]).includes(code);
}

/** Whether the guest is read on its new node while it is being activated there. */
export function isActivating(error: ApiError | undefined): boolean {
  return error?.code === "resource_busy" && error.details?.reason === "activating";
}

/**
 * A refusal of one of the codes above, or the gate's resource_busy, in
 * plain words: the table's text as the title, and the server's words,
 * which name what the reason is about (the clones, the bridges, the
 * owner). Undefined for any other error.
 */
export function describeRefusal(error: ApiError): { title: string; text: string } | undefined {
  if (isActivating(error)) {
    return { title: "The guest is being activated on its new node", text: `${error.message}.` };
  }
  if (error.code === "resource_busy" && error.details?.reason === "moving") {
    return { title: "The guest is moving", text: `${error.message}. Nothing was changed.` };
  }
  if (error.code === "resource_busy") {
    return {
      title: "The guest is busy with another task",
      text: `${error.message}. Nothing was changed: try again when that task has ended.`,
    };
  }
  if (!isRefusalCode(error.code)) return undefined;
  const reason = typeof error.details?.reason === "string" ? error.details.reason : "";
  const known = REFUSAL_TEXT[error.code][reason];
  // Restore over a guest that has moved away meanwhile: who owns it now.
  if (error.code === "restore_refused" && reason === "not_owner" && error.details?.owner_name) {
    return { title: known ?? "Refused", text: `The guest is on ${String(error.details.owner_name)} now. Nothing was changed.` };
  }
  const nothing = error.code === "set_aside_refused" || error.code === "restore_refused" ? " Nothing was changed." : "";
  if (known) return { title: known, text: `${error.message}.${nothing}` };
  // A reason the table does not have: the server's words, never a code alone.
  return { title: "Refused", text: `${error.message}.${nothing}` };
}
