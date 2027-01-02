# Replication between nodes

Skep can keep a copy of a guest (a VM or a jail) on another node of the
cluster: a **replica**. The guest stays on its node, its **owner**; the
replica lives on the **target**, under `<pool>/skep/replica/` in the
target's `replication.pool`, never mounted and never started. A planned
move turns the replica into the guest on its target and the guest into
the new replica: see [Moving a guest to another node](moving-guests.md).

Replication needs a cluster at feature level 2 (`skep-cluster
feature-level`), ZFS on both nodes, and `replication.pool` set in the
target's `agent.json`.

## What can be replicated

A jail or a VM whose datasets are all in one ZFS pool and not encrypted.
Skep refuses, before anything changes:

| Reason | Meaning |
|---|---|
| `directory_pool` | The guest, or one of a VM's disks, is in a directory pool. |
| `encrypted` | One of the guest's datasets is encrypted. |
| `several_pools` | A VM's disks are in more than one ZFS pool. |
| `no_zfs_disk` | A VM has no disk in a ZFS pool. |

Install media is not copied. The copy carries the guest's definition and
its MAC addresses; the target reports the guest's bridges it does not
have (`missing_bridges`).

## Setting it up

```
skepctl jail replication set web1 --target star --interval 15m
skepctl vm replication set db1 --target langrishe
```

The target is another member, by node ID or name; the interval is at
least one minute (default 15 minutes). Setting a new target starts the
first copy at once, a full copy; later copies are increments from the
last copy the target holds. If the first copy cannot start, the setting
stays and the answer says why (`first_run_refused`). When the owner is the
Raft leader the target may not have the new setting yet; the owner asks
it again for up to 10 seconds before it gives up.

The API: `PUT /api/v1/containers/{id}/replication` (or `/vms/{id}/…`)
with `{"target": "star", "interval_s": 900}`. It needs `ha:manage` and
quorum.

## The schedule

The owner's `skep-api` copies each guest it owns with a setting every
interval, as Skep's own actor `skep:replication`. A copy is due one
interval after the start of the last copy, whoever started it. When
there has been none and none is running, the first scheduled copy comes
15 seconds after this `skep-api` first saw the setting, so that the
request that set replication starts the first copy itself and answers
with its task. A copy that is still running when the next
is due is not doubled: the next starts when it is due after that one
ends. At most two scheduled copies run at once on one node, the one due
longest first. A copy can also be asked for at any time:

```
skepctl jail replication run web1 --wait
```

(`POST /api/v1/containers/{id}/replication/run`, `ha:manage`, quorum.)
One copy of a guest runs at a time; a second is refused `busy`. A copy
asked by hand counts as the last copy for the schedule. A node's
maintenance flag reaches the other nodes' peer lists within about a
second, so a copy asked within a second of `maintenance on` may still
start.

Nothing about the schedule is stored: after a restart, `skep-api` reads
the agent's own record of past copies, so no copy starts before it is
due, and a copy that was still running is waited for, never doubled or
cancelled. Restarting the owner's `skep-api` ends a copy in progress
(the agent's task fails `stream_ended`); the next copy comes at its time.
For a guest that has no accepted copy yet, "late" and the health check's
"no accepted copy" count again from the restart, since the time the
setting was first seen is not stored either.

**Waiting is not failing.** While the owner or the target is in
maintenance, while the owner has no quorum or its copy of the cluster
state is not current, while the cluster is below level 2, or while the
target cannot be used, no copy is started: the guest waits, and the
schedule looks again every 15 seconds. A target that cannot be reached,
or that answers that it has no quorum or that its copy of the cluster
state is not current, is a target that cannot be used now
(`target_unusable`): the guest waits, it is not a failure. When the owner's agent is draining
(`node_draining`), the target takes no more streams (`busy`), or the
owner's agent answers that another task holds the guest (`busy`, with that
task's words; for example a backup of it), it tries again after a minute. None of these counts as a failure. `skep-api` logs
one line per guest each time the reason changes, with the reason and why
in words (for a target, the target's own text). A target that refuses
for any other reason (for one, it is not the guest's target) is a
failure.

**After a failure** (the copy's task failed, or the target or the agent
refused it), the next copy comes one minute after the failed one ended,
then two, four, and so on, doubling with each failure in a row and never
later than the interval. A success ends the doubling. A cancelled copy is
not a failure.

**Unknown outcomes.** When the stream was sent but the target's answer
never came back, the owner cannot tell whether the target kept the copy.
The task fails with `replication_failed`, reason `outcome_unknown`, and
the owner's agent keeps that copy's replication snapshot as well as the
last one the target accepted, so the next copy can start from whichever
the target holds. The schedule sets no limit of its own on repeated
unknown outcomes; they count as failures like any other.

## Looking at it

```
skepctl jail replication show web1
```

prints the target and interval, the replica on the target (its state, the
replication snapshot it is at, when it was received), a copy in progress,
and the schedule:

```
web1 is copied to star (2d7a…) every 15m0s
replica: ready at skep-repl-41, received 3m12s ago
last accepted copy: 3m40s ago
next copy: in 11m20s
```

- `last accepted copy` is the age of the newest copy the target accepted,
  counted from its start; `(late)` follows it when it is older than the
  interval and a minute, or when there is no accepted copy and none
  running a minute after the setting was first seen.
- `next copy` is when the next copy is due, or `waiting (<reason>)` with
  one of the reasons above (`maintenance`, `no_quorum`, `not_current`,
  `level`, `target_unusable`, `node_draining`, `busy`), followed by why in
  words, for example
  `next copy: waiting (target_unusable): node star cannot be reached now: …`.
- `last run failed` names the newest copy's task and reason when it
  failed, and `failures in a row` how many have failed since the last
  success.

`GET …/replication` answers the same, with these in `schedule` (the
words in `waiting_message`, empty when the guest does not wait), and is
served without quorum while the node's copy of the cluster state is
current. When the target cannot be asked, `replica` is null and
`replica_error` says why.

**After a rollback or a restore over the original.** When the guest's node
no longer holds the snapshot the replica is at (after a rollback of the
guest to a user snapshot, for one, or after a restore of a backup over the
guest, which sets its snapshots aside), the next copy is a full copy, and
`show` says so:

```
the next copy will be a full copy: this node no longer holds the snapshot the replica is at (after a rollback of the guest, for one); until then the replica can hold newer data than the guest. A full copy needs room for two copies on the target.
```

The replica stays as it is until that copy is complete; then it is
replaced.

## The health check

`skep-api`'s `/api/v1/health` has a `replication` check on a cluster
member. It is `degraded`, never critical, when a guest this node owns:

- has a replica older than three intervals, or no accepted copy three
  intervals after its setting was first seen. The text names the cause
  when one is known: the owner or the target in maintenance, no quorum,
  the target cannot be used, or the last failure's reason;
- has had its last three copies fail in a row;
- has a target that lacks bridges the guest needs.

It names at most five guests, then "and N more". It reads only what the
schedule already knows: it asks no agent and no node.

## Turning it off

```
skepctl jail replication off web1
```

While [high availability](high-availability.md) is on for the guest, turning
its replication off or choosing another target is refused (`ha_on`), unless the
target is no longer a member. A new interval is allowed.

(`PUT …/replication` with `{"target": null}`.) The owner first asks the
target to discard its replica, then writes the change, then ends a copy
in progress and removes the guest's replication snapshots on its node
(`task_id` is that task; `clear_refused` says why it could not be
submitted). A clear that could not be submitted is tried again every
minute until it is, until the guest has a setting again, or until this
node no longer holds the guest; this is kept in memory only, so after a
restart of `skep-api` turn replication off again: for a guest with no
setting that still holds replication snapshots, `off` submits the clear
again (the answer stays `unchanged`, with the task ID), and does nothing
when there are none. Changing the target to another node asks the old target to
discard its replica the same way, before the new setting is written.
Deleting a VM or a jail that has a replication setting asks its target to
discard the replica once the delete task is accepted.

**A replica is discarded only when its owner asks for it, never because
something is missing.** If the target cannot be asked (it is down, or not
a usable peer) or refuses, the change or the delete goes on, and the
replica stays on that node: a *left-over replica*. `PUT`'s answer names it
in `replica_left` (the node's ID and name, the reason, and a text saying
its copy stays until it is discarded on that node), and `skepctl … off`
and `set` print it:

```
web1 is no longer replicated; task 7f3c… removes its replication snapshots
replica left on star (node_unreachable): the replica on star was not discarded (…): its copy stays until it is discarded on that node
```

A delete's access-audit entry carries the same `replica_left`. The target
keeps a left-over replica and logs it once each time its `skep-api`
starts. A guest whose owner was removed from the cluster (`skep-cluster
remove --forget-guests`) leaves its replicas on the other members the same
way: they may be the only copy left. Setting replication to that node
again takes a left-over replica up again: the next copy, a full one,
replaces it.

## Listing and discarding left-over replicas

```
skepctl replica list --node star
```

(`GET /api/v1/replicas?node=star`, `system:read`, served without quorum)
lists the replicas a node holds, each with its guest, name, state, base,
size, origin node and role:

| Role | Meaning |
|---|---|
| `target` | The node is the guest's replication target now. |
| `left_over` | It is not: the guest's replication was turned off or moved, or the guest is gone. |
| `unknown` | The node's copy of the cluster state is not current, so it cannot tell. |

A left-over replica is discarded only on an administrator's explicit
request:

```
skepctl replica discard 3f6e…-guest-id --node star
```

`skepctl` prints what the replica is, and that it may be the only copy of
a guest that is gone, and asks for the guest's ID to be typed back;
without a terminal, pass it with `--guest-id`. The API is `DELETE
/api/v1/replicas/{guest_id}?node=star`, `ha:manage`, quorum: it answers
202 with the discard task; 404 when the node holds no replica of the
guest; 409 `replication_refused` with reason `in_use` when the node is the
guest's replication target (turn the guest's replication off, or change
its target, on the guest's node instead), or `not_current` when the
node's copy of the cluster state is not current. The access audit
records `replication.replica_discard` with the user, the guest, its kind,
origin, base and size.

## When a copy is refused

A copy is refused before anything changes, with `replication_refused` and
`details.reason`:

| Reason | Meaning |
|---|---|
| `not_configured` | The guest has no replication target. |
| `level` | The cluster is below feature level 2. |
| `not_owner` | The node that answered does not own the guest. |
| `maintenance` | The owner or the target is in maintenance. |
| `target_unusable` | The target is not a usable peer now (not a member, no API key registered, its clock too far off, or no current peer list). |
| `busy` | A copy of this guest is running, or the target takes no more streams (2 per node, 4 in all). |
| `not_current`, `not_owner`, `not_target` | The target refused: its copy of the cluster state is not current, or it does not see the asking node as the owner or itself as the target. |

Without quorum the answer is `503 no_quorum`. A copy that fails while it
runs leaves the previous replica as it was; the next copy starts from it.

## How the copy travels

The owner's agent sends the guest's ZFS stream to its own `skep-api`,
which sends it over the node-to-node channel (port 8445, TLS 1.3 with
both nodes' API keys pinned, every request signed with the node's key) to
the target's `skep-api`, which hands it to the target's agent. Every 10
seconds both sides check the other node's key, quorum, and that the guest
is still the owner's and the target unchanged; a failed check ends the
copy. The receiving agent compares a SHA-256 of each dataset's stream
before it accepts the copy.

Neither `skep-api` runs as root, but both see the guest's data in
transit: a compromised `skep-api` could read or change a replica of a
guest its node owns or is the target of. See the security notes in
[ADR 0014](../decisions/0014-ha-and-backup.md) (amendment 3, section 4).

## In the web interface

A guest's page (VM or jail) has a **Replication** card: the target and
interval, whether the replica is ready, the copy running now, the last
and last accepted copies, "late", the next copy ("a full copy" or "an
incremental copy"; the API's mode is `full` or `increment`) or why it waits, the failures in a row, and the replica as the target
reports it. With `ha:manage` it offers **Set up replication** or
**Change** (the target chosen by name among the other members, the
interval in minutes from 1 to 10080, 15 by default), **Replicate now** and
**Turn off**. Turning off or changing the target needs a box ticked under
"The replica on <node> is discarded"; when the old target could not be
asked, the card links to that node's page where the left-over copy can be
discarded.

**Backups and replicas**, in the navigation, lists the replicas the node
chosen in the node selector holds, each marked in use, left over or not
known. Only a left-over replica can be discarded there (`ha:manage`), with
the guest's name typed exactly. See [the web interface](web-ui.md#replication-backups-and-set-aside-copies).

## Audit

The owner's access audit records `replication.set` and `replication.run`
with the user; the target's records a refused node request
(`node.refused`, with the asking node) and a discard the owner asked
(`replication.replica_discard`, with the asking node and the guest), or
an administrator asked (the same action, with the user); scheduled
copies are not in the access audit, which records requests: they are the
agent's `guest.replicate` tasks with the actor `skep:replication`; a
delete's entry on the owner carries `replica_left` when the target was
not asked or refused. The agents' audit records each receive
with the origin node and the bytes, and the `guest.replicate`,
`guest.replication.clear` and `guest.replica.discard` tasks.
