// The refusals of replication, backups, restores and set-aside copies in
// plain words (ADR 0014, step 9a-4, D17). REFUSAL_REASONS is every
// details.reason the Go code gives with each of the four codes, from the
// step's facts (docs/decisions/0014-evidence/9a4-facts-20261215.md, R7);
// refusals.test.ts fails when one has no text. A reason not in the table
// falls back to the server's words, never to a code alone.

import type { ApiError } from "@/api/client";

export const REFUSAL_CODES = ["replication_refused", "backup_refused", "restore_refused", "set_aside_refused"] as const;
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
};

export function isRefusalCode(code: string): code is RefusalCode {
  return (REFUSAL_CODES as readonly string[]).includes(code);
}

/**
 * A refusal of one of the four codes, or the gate's resource_busy, in
 * plain words: the table's text as the title, and the server's words,
 * which name what the reason is about (the clones, the bridges, the
 * owner). Undefined for any other error.
 */
export function describeRefusal(error: ApiError): { title: string; text: string } | undefined {
  if (error.code === "resource_busy") {
    return {
      title: "The guest is busy with another task",
      text: `${error.message}. Nothing was changed: try again when that task has ended.`,
    };
  }
  if (!isRefusalCode(error.code)) return undefined;
  const reason = typeof error.details?.reason === "string" ? error.details.reason : "";
  const known = REFUSAL_TEXT[error.code][reason];
  const nothing = error.code === "set_aside_refused" || error.code === "restore_refused" ? " Nothing was changed." : "";
  if (known) return { title: known, text: `${error.message}.${nothing}` };
  // A reason the table does not have: the server's words, never a code alone.
  return { title: "Refused", text: `${error.message}.${nothing}` };
}
