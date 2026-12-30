# Moving a guest to another node

A **planned move** takes a replicated guest (a VM or a jail) from its
node, its **owner**, to its replication **target**, with one command.
The guest is copied once more while it runs, stopped, copied a last time,
and its owner changes in one cluster entry; the target turns its replica
into the guest and starts it if it ran. The old node's copy becomes the
new replica, so the next copy back is an increment, not a full copy.

At no moment can two nodes start the guest, and the owner changes only
once the guest has stopped on the old node. A move destroys no dataset:
the only snapshots it destroys are Skep's replication snapshots and, when
you ask for it, the guest's own snapshots on the old node.

A move is not [high availability](high-availability.md): it needs both nodes
up and the cluster's quorum. A guest with HA on keeps it through a move; its
start at the end waits until that node holds a lease ("waiting for this node's
lease"). A node that is down is never treated as dead, and its guests are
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
| `stopping` | old | The guest stops; a stop begun during the move is waited for. A VM is force-stopped if it does not stop in time; if the agent restarts while the VM shuts down, the VM is given its full time again. The move goes on only once the guest's state is `stopped`. |
| `last_copy` | old | The last copy, an increment. |
| `confirming` | old | The target checks again that it can start the copy. |
| `changing_owner` | old | One cluster entry makes the target the owner. From here, the move cannot be aborted. |
| `activating` | new | The replica becomes the guest. |
| `starting` | new | The guest starts, if it ran before the move. |
| `converting` | old | The old copy becomes the new replica. |
| `aborting` | old | The move ends without moving; see below. |

A guest that did not run before the move is never `starting`: the step
stays `activating`, with the message "ending the move", until the move
has ended.

The guest is down from `stopping` to `starting`. That time is mostly the
last copy: the smaller the change since the copy while running, the
shorter it is.

After the move, the guest's replication target is the old node, with the
same interval; the old node says its replica is ready once it has
converted it, and the schedule copies to it as before. A daily backup job
stays with the guest and runs on its new owner.

A jail's disk quota moves with it. A copy can use more space on the new
node than the original did (another compression or block layout), and ZFS
refuses a quota below what is in use. Before the owner changes, the
target refuses such a jail (`quota_below_usage`). If it is found only
while the guest is activated, the guest comes up **without its quota**
rather than not at all: the task `guest.activate` and its audit entry
carry `quota_not_set`, and the agent logs a warning. The jail's settings
still name the old quota; change it to a value above what is in use to
have one again ([jails.md](jails.md)).

## In the web interface

The guest's page has a **Move** card. Without replication it says to set
that up first. Otherwise it names the target and offers **Move to …** (it
needs the permission `ha:manage`). The dialog says what will happen, then:

- a guest without snapshots of its own needs one confirmation;
- a guest with snapshots: the dialog lists them by the names you gave them.
  The move destroys them, so you type the guest's name to confirm. A
  snapshot made with `zfs` by hand is listed by its ZFS name.

While the guest moves, a notice at the top of the page shows the steps, the
present one with its message, and **Abort the move** for as long as an abort
is possible. Buttons whose action would be refused are off. Stop and Force
stop stay, but a guest that ran when the move began is started again all the
same.

The page follows the guest: when it has arrived, the page shows its new
node, without a reload, and says "… is on … now". For a moment before that
the new node does not serve the guest yet, and the page says that it is
being activated there.

After a move the card says that there is no ready replica yet, until the old
node has turned its copy into the replica (about half a minute). If it takes
longer than three minutes, the card points to that node's health. The API
records no time for the last move, so the card does not say when it was.

## While a guest moves

- Starting, changing, snapshotting, backing up, restoring or deleting the
  guest is refused: 409 `resource_busy`, `details.reason` `moving`, with
  the `move_id`.
- **A stop or a force-stop is accepted on the old node** while the move is
  before the owner's change: it is the same stop the move makes itself. It
  does not end the move, and it does not keep the guest stopped: a guest
  that ran when the move began is started on the new node all the same (or
  on the old one, after an abort). To keep it stopped, stop it when the
  move has ended.
- This holds also for a VM that shows `stopping` when the move begins,
  because an earlier stop timed out: it still runs, so the move forces it
  off and the new node starts it. Force-stop it first if it is to stay
  stopped.
- A move begun while a stop task of the guest still runs aborts with
  `leave_refused`, and the guest stays stopped. Move it once the stop has
  ended.
- `PUT …/replication` and `POST …/replication/run` are refused
  `replication_refused`, reason `moving`; the schedule waits and does not
  count it as a failure.
- On the new node, a read of the guest during its activation answers 409
  `resource_busy`, reason `activating`.
- The health check `moves` (not critical) names a move that waits, an
  activation that keeps failing, an agent's move record that is older
  than ten minutes, and a guest that an aborted move left stopped ("the
  move of X was aborted and X did not start again: …"), until it runs, is
  gone or is moved again, and only until `skep-api` restarts: it keeps this
  in memory and does not name the guest afterwards.

## Aborting

```
skepctl jail move abort web1
```

Before the owner changes, a move aborts: the guest stays on the old node
and starts again if it ran. A move aborts by itself when a step fails,
when a step makes no progress for ten minutes, and when the old node's
skep-api starts again in the middle of a move. Without quorum nothing
aborts: the move waits.

An abort during `stopping` does not interrupt the stop: the guest finishes
stopping (a jail's own shutdown scripts run to their end), and is started
again right after. The start waits ten minutes at most for the stop, and
only until another task on the guest has run or was begun; a guest that
still runs then is left running.

An abort that was answered `202` is kept: the owner does not change
afterwards. A copy under way when the move aborts runs to its end and
counts as an ordinary copy.

Once the owner entry is written it is too late (`too_late`): the new node
activates and starts the guest, and tries again every 30 seconds until it
can. If the guest does not start there, the move still completes, with
detail `start_failed`; start it with `skepctl vm|jail start`.

### When a node does not know the cluster's state

The agents look at the cluster themselves before a copy becomes the guest,
before an aborted move gives a guest back, and before the old copy becomes
the replica. For that the node's `skep_cluster` must run and must have heard
lately from a leader that a majority follows (`skep-cluster status`, the
line `Lease`). Until then nothing is done on a guess: the move's step says
"waiting for the cluster's state", the guest may be **down on both nodes**
meanwhile, and the move goes on by itself, usually within some seconds, once
the node knows again. This is so

- while `skep_cluster` is stopped on the new node before it has activated the
  guest, or on the old node after an abort;
- while there is no quorum, also right after a move was aborted;
- while the cluster's nodes run different builds in an upgrade.

**Do not start an upgrade while a guest moves**, and do not stop
`skep_cluster` then. Do not remove a node from the cluster, or wipe it, while
the health check `moves` names a guest on it: if a step was cut short there,
the node can never finish it afterwards, and the guest's datasets stay
half-way until someone moves them by hand.

### What a start waits for

The start that ends a move, on the new node or after an abort on the old
one, waits for what passes by itself, for at most ten minutes, and `move
show` says why it waits:

- the agent does not answer, or runs another version, during an upgrade;
- the agent drains for an upgrade or a join, is shutting down, or its task
  queue is full;
- another task is under way on the guest;
- the agent stopped during the start (the task is `interrupted`).

It does not wait for maintenance, nor for a start that fails. The move
then ends `completed` with `start_failed` on the new node; on the old node
the guest stays stopped and the health check `moves` says so, until
`skep-api` restarts.

If `skep-api` stops between the abort and the start, it starts the guest
when it is back, unless another task on the guest has run or was begun
since (your own start or stop, or a start that was interrupted): then the
guest is left as it is, and you start it.

`move show` prints the last move: `completed`, or `aborted` with why:
`operator`, `restarted` (skep-api started again, or had given up the
request before the move appeared), `marking` (the
guest's node did not see the move begin), `stalled` (ten
minutes without progress), `leave_refused`, `copy_failed`,
`stop_failed`, `full_copy` (the last copy would have been a full copy),
`base_mismatch`, `confirm_failed`, `activation_refused` (the target can
no longer start the copy), `owner_refused`, or `failed`.

## When a move is refused

A second request for a guest that moves already is refused with `moving`,
also while the end of its last move is still being finished; `busy` means
that the node runs another guest's move.

A move asked for without quorum is answered `503 no_quorum` within about ten
seconds: with the outcome `not_written` nothing has begun, and with `unknown`
the move may still appear, and then aborts by itself with the guest left
running (`move show` says `aborted`, `restarted`).

Refusals come before anything changes, with `details.reason`: 409
`move_refused`, or 409 `activation_refused` when the target could not
start its copy. Both are asked again during the move, before the owner
changes; the move then aborts.

`move_refused`:

| Reason | Meaning |
|---|---|
| `level` | The cluster is not at feature level 2. |
| `not_current` | This node's copy of the cluster state is not current: ask again. |
| `not_owner` | The node does not own the guest. |
| `not_target` | The node is not the guest's replication target. |
| `target_unusable` | The target is not a member that can be reached, or does not answer. |
| `not_ready` | The target has not said its replica is ready (or it lacks a bridge). |
| `full_copy_needed` | The next copy would be a full copy: wait for the first copy to the target. |
| `has_snapshots` | The guest has snapshots of its own; see `--discard-snapshots`. |
| `has_clones`, `held` | A snapshot has a clone, or a hold that is not Skep's. |
| `replica_present` | The old node still holds a replica of this guest. |
| `replica_pool` | The guest is not in the nodes' `replication.pool`. |
| `directory_pool`, `no_zfs_disk`, `several_pools`, `encrypted` | The guest cannot be replicated as it is; see [replication.md](replication.md). |
| `quarantined`, `failed` | The guest is quarantined, or in state `failed`. |
| `moving` | The guest is moving, or its activation is pending. |
| `busy` | This node runs another move (one at a time per node), or a backup or restore of the guest has not ended. |
| `maintenance` | One of the two nodes is in maintenance. |
| `no_watchdog` | High availability is on for the guest, and the target's agent does not accept HA guests: see [High availability](high-availability.md). |
| `invalid` | The cluster refused the entry; the message says why. |

`activation_refused`:

| Reason | Meaning |
|---|---|
| `not_ready`, `wrong_base` | The target's replica is not ready, or is not at the copy the move made. |
| `name_in_use`, `mac_in_use`, `interface_in_use` | The target holds another guest with the guest's name, MAC address or jail interface. |
| `missing_bridges` | The target lacks a bridge the guest uses. |
| `firmware_missing` | The VM boots by UEFI and the target has no UEFI firmware files (`edk2-bhyve`). |
| `bhyve_unavailable` | bhyve is not available on the target; the message says why. |
| `place_taken` | The target holds a dataset where the guest would go. |
| `parent_unusable` | The dataset the guest would go under exists on the target and cannot be used: its key is not loaded, it is encrypted and the replica is not, or the jails' directory is not mounted or not private. A missing one is made by the move. |
| `quota_below_usage` | The jail's disk quota is below what its copy uses on the target: raise it first. |

From an abort: `no_move` (no move under way, or another one) and
`too_late` (the owner has changed or is changing). In the agents' tasks:
`running` (the guest still runs, so its last copy or its conversion to a
replica is refused), `converting` (the old copy is being
turned into a replica) and `wrong_base`; and, from the agent's own look at
the cluster's state, `move_open` (the move is still under way), `still_owner`
(this node still owns the guest), `not_pending` (`activation_refused`: no
activation of this move is pending on the node), and the code
`cluster_state_unknown` (503), which is asked again by itself.

## Audit

The start and the abort are in the API's access log (`move.start`,
`move.abort`). The cluster's audit records the entries `guest.moving`
(started, ended), `guest.owner` and `guest.activated`, and each agent
records its tasks `guest.leave`, `guest.leave.cancel`, `guest.activate`
and `guest.to_replica`.
