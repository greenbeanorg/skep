# Replication between nodes

Skep can keep a copy of a guest (a VM or a jail) on another node of the
cluster: a **replica**. The guest stays on its node, its **owner**; the
replica lives on the **target**, under `<pool>/skep/replica/` in the
target's `replication.pool`, never mounted and never started. A replica
cannot be started yet; turning a replica into a guest on its target comes
in a later release.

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
stays and the answer says why.

The API: `PUT /api/v1/containers/{id}/replication` (or `/vms/{id}/…`)
with `{"target": "star", "interval_s": 900}`. It needs `ha:manage` and
quorum.

**Copies do not run on a schedule yet.** In this release a copy runs when
a target is set and when it is asked for:

```
skepctl jail replication run web1 --wait
```

(`POST /api/v1/containers/{id}/replication/run`, `ha:manage`, quorum.)
One copy of a guest runs at a time; a second is refused `busy`.

## Looking at it

```
skepctl jail replication show web1
```

prints the target and interval, the replica on the target (its state, the
replication snapshot it is at, when it was received) and a copy in
progress. `GET …/replication` answers the same, and is served without
quorum while the node's copy of the cluster state is current. When the
target cannot be asked, `replica` is null and `replica_error` says why.

## Turning it off

```
skepctl jail replication off web1
```

(`PUT …/replication` with `{"target": null}`.) The owner ends a copy in
progress and removes the guest's replication snapshots on its node; the
target discards its replica within a minute. Changing the target to
another node discards the replica on the old target the same way.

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

## Audit

The owner's access audit records `replication.set` and `replication.run`
with the user; the target's records a refused node request
(`node.refused`, with the asking node) and a replica it discards
(`replication.replica_discarded`). The agents' audit records each receive
with the origin node and the bytes, and the `guest.replicate`,
`guest.replication.clear` and `guest.replica.discard` tasks.
