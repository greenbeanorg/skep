# High availability

**High availability (HA) is not finished. You can turn it on for a guest, but
this version neither stops nor restarts a guest by itself.** When a node
fails, its guests stay down until it is back, with HA or without.

What HA does in this version, for the guest (a VM or a jail) it is on for:

- **The guest starts only on the node that owns it, and only while that node
  holds a lease from the cluster.** A node holds one while it can reach the
  leader and a majority of the voting members. So no start is possible on a
  node that is cut off, also not by root on the host.
- **What HA rests on is protected.** The guest's replication cannot be turned
  off or given another target, the guest cannot be deleted, and no backup can
  be restored over it. Turn HA off first.
- **Health says when the guest is not protected**, that is when no other node
  could take it over.

It does not, yet: stop a guest whose node has lost its lease, start a guest on
another node, start guests when a host boots, or use a watchdog.

A guest without HA is started as ever, whatever the cluster's state is.

## Before you turn it on

- The cluster is at feature level 2 and has at least three voting members.
  All members run the same build: **do not change an HA setting while the
  cluster's nodes run different builds.** A build that does not know the
  setting stops at it.
- The guest is replicated to another member, the replica there is ready, and
  that member has every bridge the guest uses
  ([Replication between nodes](replication.md)).
- The guest is not moving, and no restore over it is under way.
- `agent.json` on both nodes, the guest's and the target's, has

  ```json
  "ha": { "allow_without_watchdog": true }
  ```

  followed by a restart of `skep_agent` (guests keep running). **This is
  unsafe:** without a watchdog, a node whose agent is stuck may go on running
  its HA guests after other nodes have started them. Skep has no watchdog yet,
  so HA cannot be used without this setting for now. While it is on, the
  health check `ha_watchdog` says so.

HA on a host that is itself a virtual machine is not supported outside a lab:
such a host can be paused, and its clocks with it.

## On and off

```sh
skepctl vm ha on web1
skepctl vm ha show web1
skepctl vm ha off web1
```

`skepctl jail ha` is the same for jails. Turning HA on or off needs the
permission `ha:manage` and quorum. It does not touch the guest: a running one
runs on.

`show` prints the setting, why the guest is not protected if it is not, and
the **mark** on the host. The mark is the host's own note that the guest is
under HA. It is set before HA is turned on in the cluster and removed after it
is turned off, so for a moment the two can differ. If a change was interrupted,
Skep settles it by itself within about a minute: a change that was cut
off ends with HA off, unless the cluster had already taken it. For the same
reason `ha off` may take half a minute just after `skep-api` was started.

The API's routes are `GET` and `PUT /api/v1/vms/{id}/ha` and
`/api/v1/containers/{id}/ha`. A change that takes long is answered `503
no_quorum` with `details.outcome` `unknown` and goes on: ask for the state a
minute later.

A move takes HA along. The move of an HA guest is refused (`no_watchdog`)
when the target's agent does not have the setting above.

## When something is refused

Turning HA on: 409 `ha_refused` with `details.reason`.

| Reason | Meaning |
|---|---|
| `level` | The cluster is not at feature level 2. |
| `voters` | Fewer than three voting members. |
| `not_owner` | The node does not own the guest. |
| `moving`, `busy` | The guest is moving, or a restore over it has not ended. |
| `no_replication` | The guest is not replicated. |
| `target_not_member` | The replication target is not a member. |
| `replica_not_ready` | The target's replica is not ready. |
| `missing_bridges` | The target lacks a bridge the guest uses. |
| `no_lease` | The node holds no lease now. Look at `skep-cluster status`. |
| `no_watchdog` | One of the two agents does not have the setting above. |

Starting or restarting an HA guest. A refused restart leaves the guest
running.

| Code | Meaning |
|---|---|
| `ha_no_lease` (503) | The node holds no lease, or one that ends within 15 s. Try again when the node reaches the cluster. |
| `cluster_state_unknown` (503) | The node cannot confirm the cluster's state now. Try again. |
| `ha_not_owner` (409) | The cluster gives the guest to another node. |

`ha_on` (409): the change is not possible while HA is on.

## A guest that the cluster gives to another node

`guest_elsewhere` (409), and the health check of the same name: the cluster's
state names another node as the owner of a guest that is here, although no
move took it away. That should never happen; it can be a sign of a damaged or
compromised `skep-api`. The guest is not started here, HA or not. A copy that
runs is left running. **Find out which node runs the guest before you do
anything,** and keep both copies until you know which one is right. No command
settles this yet.

In a cluster that was recovered or restored from a backup, such a guest is
named and not refused, because the state itself may be the older one.

## Health

All of these are degraded, never critical.

| Check | Where | Meaning |
|---|---|---|
| `ha_watchdog` | agent | `ha.allow_without_watchdog` is on. |
| `ha_flag` | agent | A mark has stood for 2 minutes although HA is off in the cluster, or the node left the cluster it was set in. |
| `guest_elsewhere` | agent | See above. |
| `ha_unprotected` | `skep-cluster` | For 2 minutes, HA is on for a guest of this node and no other node could take it over. |

HA is never turned off by itself.

## The mark of a guest whose cluster is gone

When a node was removed from its cluster or wiped, or a recovery lost the
guest's owner, HA cannot be turned off any more, and the guest can be neither
started nor deleted. Then root on the host removes the mark:

```sh
skep-agent ha show
skep-agent ha clear GUEST-ID
```

**Do this only when no other node runs this guest or can start it.** The
command says so and asks for the guest's ID again (`-yes` leaves that out, for
scripts). It removes the mark and nothing else. It asks for the cluster's
state for at most 10 s, and what it does depends on the answer:

| The node | The mark |
|---|---|
| was removed from its cluster | goes |
| is in another cluster than the one HA was turned on in, for example after a wipe | goes |
| knows the cluster's state, and another node owns the guest, or none does, or HA is off | goes |
| knows the cluster's state, owns the guest, and HA is on | stays: `ha_refused`. Turn HA off instead |
| does not know the cluster's state **now**: it is cut off, `skep_cluster` is stopped, or it is joining | stays: `cluster_state_unknown` |

In the last case the other nodes may own the guest or start it. Start
`skep_cluster` if it does not run, or wait until the node reaches the cluster.
When the majority is lost for good, run `skep-cluster recover` first
([Clusters](cluster.md)). `-yes` does not pass over this, and no other switch
does.

A node that was removed while it was down, or that a recovery dropped, may not
know that it is out. It is then refused with `cluster_state_unknown` too. Wipe
it as root with `skep-cluster leave --wipe`, as it must be anyway before it
returns; after that the mark can be removed.
