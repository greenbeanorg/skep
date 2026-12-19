# Moving a guest to another node

A **planned move** takes a replicated guest (a VM or a jail) from its
node, its **owner**, to its replication **target**, with one command.
The guest is copied once more while it runs, stopped, copied a last time,
and its owner changes in one cluster entry; the target turns its replica
into the guest and starts it if it ran. The old node's copy becomes the
new replica, so the next copy back is an increment, not a full copy.

At no moment can two nodes start the guest. A move destroys no dataset:
the only snapshots it destroys are Skep's replication snapshots and, when
you ask for it, the guest's own snapshots on the old node.

A move is not high availability: it needs both nodes up and the cluster's
quorum. A node that is down is never treated as dead, and its guests are
not started elsewhere.

## Before you move

The guest must be replicated to the node it moves to (see
[Replication between nodes](replication.md)), and:

- the cluster is at feature level 2, and the node you ask has quorum;
- the target has said its replica is ready, and has every bridge the
  guest uses (`skepctl vm|jail replication show X`);
- the next copy to the target is an increment: after a new target, wait
  for its first copy;
- the guest is in the `replication.pool` of both nodes, provisioned, not
  quarantined and not in state `failed`;
- neither node is in maintenance;
- the guest has no snapshots of its own, or you agree to destroy them on
  the old node (`--discard-snapshots`). A snapshot with a clone or a
  hold that is not Skep's is never destroyed: the move is refused.

A VM's install media (CD images) stay on the old node; the move lists them
in `media_dropped` and the VM starts without them.

Moving to a node that is not the target is refused with `not_target`:
change the target first, wait for its first copy, then move.

## Moving

```
skepctl jail move web1 --to star --wait
skepctl vm move db1 --to langrishe --discard-snapshots --wait
```

`--to` takes the node's ID or name. With `--discard-snapshots`, skepctl
lists the snapshots the move destroys and asks for the guest's name typed
back (`--yes` skips the question). Without `--wait`, the command ends once
the cluster state shows the move; `skepctl vm|jail move show X` prints its
step. With `--wait`, skepctl prints each step once, follows the guest to
its new node, and ends 0 only when the move completed and the guest
started (if it ran before).

The steps, as `move show` prints them:

| Step | Node | What happens |
|---|---|---|
| `marking` | old | The cluster records the move; the agent refuses every other task on the guest. |
| `copying` | old | A copy while the guest runs. |
| `stopping` | old | The guest stops (a VM is force-stopped if it does not stop in time). |
| `last_copy` | old | The last copy, an increment. |
| `confirming` | old | The target checks again that it can start the copy. |
| `changing_owner` | old | One cluster entry makes the target the owner. From here, the move cannot be aborted. |
| `activating` | new | The replica becomes the guest. |
| `starting` | new | The guest starts, if it ran before the move. |
| `converting` | old | The old copy becomes the new replica. |
| `aborting` | old | The move ends without moving; see below. |

The guest is down from `stopping` to `starting`. That time is mostly the
last copy: the smaller the change since the copy while running, the
shorter it is.

After the move, the guest's replication target is the old node, with the
same interval; the old node says its replica is ready once it has
converted it, and the schedule copies to it as before. A daily backup job
stays with the guest and runs on its new owner.

## While a guest moves

- Starting, stopping, changing, snapshotting, backing up, restoring or
  deleting the guest is refused: 409 `resource_busy`, `details.reason`
  `moving`, with the `move_id`.
- `PUT …/replication` and `POST …/replication/run` are refused
  `replication_refused`, reason `moving`; the schedule waits and does not
  count it as a failure.
- On the new node, a read of the guest during its activation answers 409
  `resource_busy`, reason `activating`.
- The health check `moves` (not critical) names a move that waits, an
  activation that keeps failing, and an agent's move record that is older
  than ten minutes.

## Aborting

```
skepctl jail move abort web1
```

Before the owner changes, a move aborts: the guest stays on the old node
and starts again if it ran. A move aborts by itself when a step fails,
when a step makes no progress for ten minutes, and when the old node's
skep-api starts again in the middle of a move. Without quorum nothing
aborts: the move waits.

Once the owner entry is written it is too late (`too_late`): the new node
activates and starts the guest, and tries again every 30 seconds until it
can. If the guest does not start there, the move still completes, with
detail `start_failed`; start it with `skepctl vm|jail start`.

`move show` prints the last move: `completed`, or `aborted` with why:
`operator`, `restarted` (skep-api started again), `stalled` (ten
minutes without progress), `leave_refused`, `copy_failed`,
`stop_failed`, `full_copy` (the last copy would have been a full copy),
`base_mismatch`, `confirm_failed`, `activation_refused` (the target can
no longer start the copy), `owner_refused`, or `failed`.

## When a move is refused

Refusals come before anything changes: 409 `move_refused` or
`activation_refused`, with `details.reason`.

| Reason | Meaning |
|---|---|
| `not_target` | The node is not the guest's replication target. |
| `not_ready` | The target has not said its replica is ready (or it lacks a bridge). |
| `full_copy_needed` | The next copy would be a full copy: wait for the first copy to the target. |
| `has_snapshots` | The guest has snapshots of its own; see `--discard-snapshots`. |
| `has_clones`, `held` | A snapshot has a clone, or a hold that is not Skep's. |
| `replica_pool` | The guest is not in the nodes' `replication.pool`. |
| `moving` | The guest is moving, or its activation is pending. |
| `busy` | This node runs another move: one at a time per node. |
| `maintenance` | One of the two nodes is in maintenance. |
| `name_in_use`, `mac_in_use`, `interface_in_use` | The target holds another guest with the guest's name, MAC address or jail interface. |
| `missing_bridges` | The target lacks a bridge the guest uses. |
| `bhyve_unavailable`, `firmware_missing` | The target cannot run the VM. |
| `place_taken` | The target holds a dataset where the guest would go. |

## Audit

The start and the abort are in the API's access log (`move.start`,
`move.abort`). The cluster's audit records the entries `guest.moving`
(started, ended), `guest.owner` and `guest.activated`, and each agent
records its tasks `guest.leave`, `guest.leave.cancel`, `guest.activate`
and `guest.to_replica`.
