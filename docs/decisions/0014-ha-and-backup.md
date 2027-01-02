# ADR 0014: HA and backup (Milestone 9)

- Status: **Accepted** (Andy, 2026-12-07, by sending the prompt of the
  run that recorded his answers). Andy decided the direction on
  2026-12-06 (19 decisions, "yes to all"), recorded in Part A. Part B is
  the design, written from the review chat's design brief after its
  statements were checked against the code and the Raft library
  ([0014-evidence/m9-design-facts-20261207.md](0014-evidence/m9-design-facts-20261207.md));
  where the brief was wrong, Part B says what is true and designs from
  that. The review chat reviewed it (fixes F1 to F5, worked in and marked
  "(review fix F<n>)"); Andy answered the fourteen points of Part C on
  2026-12-07 ("yes to all" to the review chat's recommendations): C1 the
  relay through `skep-api`; C2 Skep's own round, `lease-confirm`; C3 user
  snapshots never travel; C4 the A10 exception for 9c-1, then `ichwd`,
  falling back to a Proxmox watchdog device, with the gate on L5 and L6
  before 9c-3 merges; C5 the upgrade refuses and the shutdown stops HA
  guests gracefully; C6 `stand-down` with the epoch on the wire for that
  one message; C7 R 5 s, L 35 s, M 25 s; C8 one target per guest; C9 a
  stop without quorum can be overridden by a failover; C10 the target's
  MAC checks; C11 media dropped at activation; C12 lab approvals per
  step, the lab bridge Andy's to add; C13 the frozen host accepted; C14
  A17's refinement confirmed. Passages changed by an answer are marked
  "(answered, C<n>)". Nothing in this ADR is built.
- **Amendment 1 (2026-12-07)** is **Accepted** (Andy, 2026-12-07, by
  sending the prompt of the step 9a-1 merge run): step 9a-1 as built
  (feature level 2 with its first two entry types, snapshot format 10,
  `join-levels`, the refused snapshot in health, `up_to_date`, the two
  permissions, Skep's own actors), with the review chat's fixes F1 to F3
  worked in. The passages it changes are marked "Amended (amendment 1)".
- **Amendment 2 (2026-12-07)** is **Accepted** (Andy, 2026-12-08, by
  sending the prompt of the step 9a-2a fix and merge run): step 9a-2a as
  built, replication's agent half (the owner's `guest.replicate`, the
  receiver, the `replicas` table, `guest.replica.discard`,
  `replication.pool`), from Andy's six decisions of 2026-12-07 and the
  step's fixed decisions, with the lab's answers to L10 to L14 and the
  review chat's fixes F1 to F5 worked in (marked "review fix F<n>"). The
  passages it changes are marked "Amended (amendment 2)".
- **Amendment 3 (2026-12-08)** is **Accepted** (Andy, 2026-12-09, by
  sending the prompt of the step 9a-2b review fix and merge run): step
  9a-2b as built, replication between nodes, by hand (`ha-read` and
  `ha-write`, the node envelope and its three node routes, the relay
  through `skep-api`, one run on the owner, the target's upkeep, the
  public routes and `skepctl`), from the step's fixed decisions D1 to
  D26, with the review's fixes G1 to G4 worked in (marked "review fix
  G<n>"; G1: a replica is destroyed only on an explicit request, never
  because something is absent). The passages it changes are marked
  "Amended (amendment 3)".
- **Amendment 4 (2026-12-09)** is **Accepted** (Andy, 2026-12-09, by
  sending the prompt of the step 9a-2c review fix and merge run): step
  9a-2c as built, replication on a schedule (the agent's status read, the
  scheduler in the owner's `skep-api`, `schedule` in `GET
  …/replication`, the `replication` health check, the refused clear tried
  again, `GET /replicas` and `DELETE /replicas/{guest_id}`, `skepctl
  replica`), from the step's fixed decisions D1 to D23, with the review's
  fixes H1 to H3 worked in (marked "review fix H<n>"). The passages it
  changes are marked "Amended (amendment 4)".
- **Amendment 5 (2026-12-09)** is **Accepted** (Andy, 2026-12-09, by
  sending the prompt of the step 9a-3a review fix and merge run): step
  9a-3a as built, backups by hand (the file, the directory,
  `guest.backup`, the list, restore as a new guest, `skepctl`, the
  replication scheduler's re-read after a run), from the step's fixed
  decisions D1 to D27, with the review's fixes J1 and J2 worked in
  (marked "review fix J<n>"; the health check `backup` is registered at
  the degraded level, and an upgrade completes on a health degraded by
  it); step 9a-3 is split into 9a-3a and 9a-3b. The passages it changes
  are marked "Amended (amendment 5)".
- **Amendment 6 (2026-12-10)** is **Accepted** (Andy, 2026-12-11, by
  sending the prompt of the step's merge run): step 9a-3b as built,
  restore over the original with its set-aside copy (`mode` `over`, the
  table `set_aside`, the start sweep's crash rules, `GET /ha/set-aside`,
  `POST /ha/set-aside/{id}/discard`, the health check `set_aside`, the
  upgrade's acceptance of it, `skepctl`), from the step's fixed decisions
  D1 to D26, with the review's fixes F1 and G1 to G4 worked in (marked
  "review fix F1" and "review fix G<n>"); step 9a-3 is now three steps,
  the third (9a-3c) the daily job. The passages it changes are marked
  "Amended (amendment 6)".
- **Amendment 7 (2026-12-11)** is **Accepted** (Andy, 2026-12-15, by
  sending the prompt of the step's merge run, with the review's fixes of
  section 7 and the finish run's F1): step 9a-3c as built, the
  daily backup job (`guest.backup_job`, the scheduler in the owner's
  `skep-api`, `GET` and `PUT …/backup-job`, the health check
  `backup_jobs`), keep N, the daily copy of Skep's own state
  (`node.state_backup`) and its part of the health check `backup`, from
  the step's fixed decisions D1 to D34. The passages it changes are
  marked "Amended (amendment 7)".
- **Amendment 8 (2026-12-15)** is **Accepted** (Andy, 2026-12-19, by
  sending the prompt of the step's merge run, with the review's fixes of
  section 4): step 9a-4 as built, the
  web pages of 9a (replication and backups on a guest's page, the page
  "Backups and replicas") and one field of `GET …/backup-job`,
  `schedule.last_refusal`, from the step's fixed decisions D1 to D24.
- **Amendment 9 (2026-12-19)** is **Accepted** (Andy, 2026-12-24, by
  sending the prompt of the step's merge run, with the review's fixes of
  section 9): step 9b-1a as built, a
  planned move of a guest to its replication target (B11): the entries
  `guest.moving`, `guest.owner` and `guest.activated`, the agent's tasks
  `guest.leave`, `guest.leave.cancel`, `guest.activate` and
  `guest.to_replica`, the mover in `skep-api`, the move routes and
  `skepctl vm|jail move`, from the step's fixed decisions D1 to D40. It
  is merged only once Andy has accepted it.
- **Amendment 10 (2026-12-24)** is **Accepted** (Andy, 2026-12-25, by
  sending the prompt of its merge run): a guest counts as stopped for a move
  only in state `stopped`, the agent refuses the last copy of an active
  guest, a start owed after an abort waits for a stop that is still going on,
  and a VM's stop that the agent's restart interrupted is asked again.
- **Amendment 11 (2026-12-25)** is **Accepted** (Andy, 2026-12-25, by
  sending the prompt of its merge run): step 9b-1b, a planned move in the
  web interface, five small faults of the mover, and what the kill
  loop and the moves without quorum showed on the lab.
- **Amendment 12 (2026-12-26)** is **Accepted** (Andy, 2026-12-28, by
  sending the prompt of its merge run): step 9c-1 is split; step
  9c-1a, the lease between the nodes, the agent's deadline, which nothing
  acts on yet, and the agent's own look at the cluster's state before it
  activates, gives back or converts a moving guest; Andy's four decisions
  of 2026-12-26; and what the lab measured, which corrects B4, B5 and C13.
  The passages it changes are marked "Amended (amendment 12)".
- **Amendment 13 (2026-12-30)** is **Accepted** (Andy, 2027-01-01, by
  sending the prompt of its merge run): step 9c-1b1, HA on and off
  for a guest, the rule under which the agent starts an HA guest, and the
  guest that the cluster gives to another node; with Andy's eight decisions
  of 2026-12-29. The passages it changes are marked "Amended (amendment 13)".
- The facts it rests on:
  [m9-probe-facts-20261206.md](0014-evidence/m9-probe-facts-20261206.md)
  (code, documents, library; cited "probe facts X.n"),
  [m9-lab-facts-20261206.md](0014-evidence/m9-lab-facts-20261206.md)
  (read-only lab answers; cited "lab facts X") and
  [m9-design-facts-20261207.md](0014-evidence/m9-design-facts-20261207.md)
  (the brief's checks; cited "design facts n").
- Form: as ADR 0013. Part A (decisions in direction), Part B (the
  design), Part C (Andy's answers to the design's open points, and what
  0.3 will not have).
- Names: a Go identifier, file and line is written only where it exists
  today. Every new name (entry type, operation, route, error code,
  configuration key, health check, task type, table, column) is a
  **proposed** name, marked "(proposed)" where it first appears or in the
  tables of section B17.
- "To be confirmed on the lab" marks every statement about FreeBSD's
  watchdog, shutdown or ZFS behaviour that neither the repository nor
  the facts files support. Section B18 lists them with their lab tests.

## Summary

Skep 0.3 adds three things, built and lab-checked in this order:

1. **9a, replication and backup.** A guest on a ZFS pool can be
   replicated to one named member at an interval (default 15 minutes).
   The copy on the target is complete and independent. A guest can also
   be backed up to a file in a directory the operator names per node, by
   hand or daily with "keep N", and restored onto any member.
2. **9b, planned move.** A stopped or running replicated guest is moved
   to its replica's member: stopped, a final copy sent, ownership moved in
   one cluster entry, started there if it ran before. The old copy
   becomes the replica.
3. **9c, fencing and automatic restart.** A guest under HA whose node is
   lost is started on the replica's member from the latest copy. A node
   fences itself: it holds a short **lease** while it has quorum, and when
   the lease ends it hard-stops its HA guests, with a **watchdog** behind
   the agent so that a stuck agent resets the host. The others start a
   guest only after the lease's end plus a margin. Data written since
   the last copy is lost, and Skep says so.

There is no live migration, no shared storage, no power fencing, no
two-node HA and no witness in 0.3. All of it is feature level 2: every
member runs 0.3 and the level is raised by hand.

The one finding that changes the brief's design: the Raft library's
`VerifyLeader` does not prove what the brief needed (design facts 2). A
leader therefore confirms its leadership for lease grants with a round of
its own (B2); Andy chose it (answered, C2).

## Context: what exists today

Checked against main `bb85bef` (probe facts, design facts):

- **No guest is started without a request.** No code acts on
  `desired_state`; after a host boot every guest is stopped (probe facts
  A.1, A.2). Guests outlive the agent: a VM runs under its own runner, a
  jail is kernel state (probe facts A.2).
- **Ownership never changes.** No entry type moves a guest; an owner
  changes only by removal and a new `guest.add` (probe facts B.1). The
  agent knows nothing of the cluster but the maintenance flag (probe facts
  B.2, D.4).
- **The process that knows quorum cannot stop guests, and the one that
  can does not know quorum.** `skep-cluster` (unprivileged) has no channel
  to the agent (root); `skep-api` sits between them (probe facts D.3, D.4,
  R10).
- **No ZFS send, receive or rename; no guest backup.** Backups exist only
  of Skep's own databases and cluster state, written to the same host
  (probe facts F, G).
- **A node without quorum may start and stop guests** (ADR 0013 A5, with
  its note that the start rule tightens in Milestone 9; probe facts C.3).
- **Watchdogs:** none attached on the lab VMs; `/dev/fido` exists; star
  and blazanov are Proxmox q35 machines without a watchdog device (lab
  facts W, P). **No bridge** on any lab host (lab facts N). ZFS 2.4.2 with
  bookmarks on all three pools, nothing encrypted, no `zfs allow` (lab
  facts Z). `ntpd` on all three, offsets of milliseconds (lab facts T).
- **Raft timings:** heartbeat and election 1 s (randomised 1–2 s),
  leader lease 500 ms, pre-vote on; failover measured at 1.7–2.5 s (probe
  facts C.2; ADR 0013 B11).

---

## Part A — Decided in direction by Andy, 2026-12-06

These 19 decisions are fixed. Part B carries them out; where it could
not carry one out as written, Part C said so, and Andy's answers there
change none of them. A17's refinement from the brief is confirmed
(answered, C14).

### A1. What HA means in 0.3

After a node is lost, its HA guests are started on another member from
the latest replicated copy. No live migration, no shared storage. Data
written since the last replication is lost, and Skep says so.

Reason: without shared storage the only copy elsewhere is a replica, and
a restart from it is the most that can be made safe with the fencing 0.3
has. Saying plainly what is lost keeps operators from assuming more.

### A2. Three parts, in order

**9a** replication and backup; **9b** planned move of a stopped guest;
**9c** fencing and automatic restart. Each is built, lab-checked and
merged before the next. Each part has its API, `skepctl` commands and a
plain web page (the `/ha` and `/backups` placeholders get content).

Reason: each part rests on the one before (a move needs a replica; a
failover needs a move's ownership change), and each is useful alone.
Building the safety-critical part last lets it rest on parts already
proven on the lab.

### A3. Copies travel over Skep's own node-to-node channel

A copy travels between nodes over Skep's node-to-node channel with the
pinned keys. Never ssh, no root login from node to node.

Reason: Skep already has mutually pinned TLS between nodes (ADR 0013 B1,
B8); an ssh path would be a second trust system with root keys on every
host.

### A4. Per guest: one target and an interval; the copy is complete

Per guest: a named target member and an interval, default 15 minutes,
minimum 1 minute. A copy on the target is a full, independent copy: a
jail's copy does not need its template there, a cloned VM's copy does not
need its source.

Reason: a copy that depends on an origin on the target fails exactly
when the origin is missing, which is the case HA is for.

### A5. Only guests on ZFS pools

Refused with a plain reason: VMs with disks in a directory pool, and
guests under an encrypted dataset.

Reason: replication and backup are built on ZFS snapshots and streams; a
directory pool has neither. Encrypted datasets need key handling on the
target that 0.3 does not design.

### A6. Backups are files

A guest backup is a file (the snapshot stream plus the definition) under
a backup directory the operator names per node; by hand or daily with
"keep N"; restore onto any member, as a new guest or over the stopped
original. Skep's own database and cluster-store backups are also copied
there. Not in 0.3: a backup server, incremental backups, encryption by
Skep.

Reason: a file in an operator's directory (local disk, NFS, removable
media) is the simplest backup an operator can move off the host and
check; the rest can come later.

### A7. Planned move

The guest is stopped, a final copy sent, ownership moves in one cluster
entry, it is started on the target if it ran before; the old node's copy
becomes the replica. Refused without quorum.

Reason: one entry is the only point at which ownership changes, so the
guest is never owned by two nodes; the old copy is kept as the new
replica so that nothing has to be sent again in full.

### A8. HA is opt-in, with three conditions

HA is opt-in per guest, VMs and jails. Refused unless: three or more
voters; a replica on at least one other member; every bridge the guest
uses exists by the same name on that member (Skep checks the name, not
the wiring). No two-node HA, no witness.

Reason: two voters cannot tell a lost node from a cut one (ADR 0013 A4);
a guest without a replica has nothing to restart from; a guest whose
bridge is missing on the target cannot start there.

### A9. Self-fencing with a lease

A node renews a short lease while it has quorum; a node that cannot renew
hard-stops its HA guests when the lease ends; the others start a guest
only after the lease's end plus a margin. No power fencing in 0.3.

Reason: Skep has no power control over hosts (probe facts D.1); a node
that stops its own guests in time is the fencing that needs nothing
outside the host.

### A10. A watchdog is required

A working watchdog is required for a node to hold HA guests (the agent
pats it; a stuck agent means a host reset). One exception, off by
default: a per-node setting that allows HA without a watchdog, named as
unsafe, with degraded health for as long as it is on.

Reason: self-fencing is done by the agent; guests outlive a stuck or dead
agent (probe facts A.2); only a reset from outside the agent makes the
fence certain. The exception exists for hosts without a watchdog device,
and says what it costs.

Note (answered, C4 and C5): "working" means armed successfully, no
`watchdogd`, and the reset tested once per host model by the operator
(B5). An agent **stopped** for an upgrade or a host shutdown is handled
by C5's rules (the upgrade refuses while HA guests run; the shutdown
stops them gracefully, then disarms), not by a reset.

### A11. Timing is fixed in 0.3

A node counts as lost about a minute after its last renewal; its guests
are starting elsewhere within about two minutes.

Reason: fixed numbers can be argued and tested once; settings would
multiply the cases. A minute is long against Raft's seconds (no
failover on a slow moment) and short against an operator's reaction.

### A12. A node without quorum

A node without quorum may stop anything and may start guests not under
HA. It may not start an HA guest, and its running HA guests are stopped
when the lease ends. Accepted: when the cluster itself loses quorum, HA
guests on the remaining node stop too.

Reason: this is ADR 0013 A5's announced tightening. An HA guest may have
been started elsewhere by the majority; only a node with quorum can know
it has not.

Note (answered, C9): a stop without quorum can be overridden by a
failover if the node is fenced before the stop is replicated; accepted
and documented (B4).

### A13. No automatic move back

A returning node's old copy is set aside, not deleted, and named by
health until the operator discards it; then the node becomes the replica
target.

Reason: the old copy may hold data written after the last replication;
only the operator can decide it is worthless. Moving back automatically
would be a second failover nobody asked for.

### A14. Start at host boot

An HA guest that is meant to run is started by Skep on its owner once the
node has quorum and its lease. Guests not under HA stay stopped as today;
a plain "start at boot" flag is backlog.

Reason: HA promises that a guest meant to run runs; a host reboot is a
short loss. The start waits for quorum and the lease because without them
the guest may already run elsewhere.

### A15. Recover pauses HA

`recover` pauses HA for the whole cluster until the operator resumes it,
and resuming asks for a confirmation that every dropped host is off or
wiped. A dropped host that hears from a kept member stops its cluster
service and its HA guests. The procedure step (power off or disable
dropped hosts first) stays.

Reason: after a recover the kept side cannot know that a dropped host is
gone (probe facts C.4); starting its guests before the operator says so
could run them twice.

### A16. Feature level 2

Replication, moves and HA are feature level 2: every member on 0.3,
raised by hand. A host must run 0.3 to join a level-2 cluster; the join
tells the cluster which levels the host's build knows.

Reason: these features add entry types an older build cannot apply (ADR
0013 B5); the join check is the backlog item that must be designed before
any level 2 exists (backlog line 38).

### A17. `skep-api` is not in the fencing path

There is one direct channel between `skep-cluster` and its own node's
agent, for the lease only. Accepted risk: a compromised `skep-cluster`
service can stop that node's HA guests or keep them running when they
should stop. Starts and copies still go through `skep-api` to the agent.

Reason: `skep-api` is stopped during upgrades (ADR 0013 A3) and parses
browser traffic; the fence must not depend on it.

**Refinement from the brief, confirmed by Andy on 2026-12-07 (answered,
C14):** the agent asks and nobody tells it; nothing calls the agent for
the lease. The channel is the agent calling `skep-cluster`'s
existing Unix socket, which already admits root by the kernel's peer
credentials (design facts 1); the agent's own socket gets no new caller.
The answer is a duration and a list, never a command. The accepted risk
is the same as A17's; B1 describes it.

### A18. Two new permissions

`ha:manage` and `backup:manage`, administrator only. Everyone who can
read guests sees HA and backup status.

Reason: these operations decide where guests run and which copies exist;
they are administration. Status is part of seeing a guest.

### A19. Lab

9c's cases will need a power-off of star through garrett, a watchdog
armed on star, and test guests, each asked prompt by prompt; a watchdog
device for smith or langrishe is Andy's to add; blazanov stays untouched.

Reason: these are outside today's standing approvals (probe facts L).

---

## Part B — The design

Sections B1 to B15 carry the brief's numbers, so that each can be traced
to the brief; they are ordered by the part that builds them. Sections B16
to B20 are the safety arguments, the state tables, the inventories, the
lab confirmations, what older builds do, and the steps.

| Part | Sections |
|---|---|
| Common (level 2, the join, the status fix) | B9, B10, B14 |
| 9a replication and backup | B7, B8, B12 |
| 9b planned move | B11 |
| 9c fencing and restart | B1, B2, B3, B4, B5, B6, B13 |
| All | B15 (trust), B16 (safety), B17 (states and inventories), B18 (lab confirmations), B19 (older builds), B20 (the steps) |

### Terms used throughout

- **Guest:** a VM or a jail in the replicated inventory.
- **Owner:** the member the inventory names for a guest (ADR 0013 A7).
  The only node whose agent may hold the guest as a guest.
- **Replica:** a complete copy of a guest's datasets and definition on
  its **target** member, held under the replica subtree, not as a guest.
- **Replication snapshot:** a snapshot Skep makes for replication, named
  `@skep-repl-<sequence>` (proposed), never shown as a user snapshot.
- **Base:** the newest replication snapshot both the owner and the
  target hold; the next increment is sent from it.
- **Lease:** a node's permission, from the leader, to run its HA guests
  until a deadline. Counted on monotonic clocks only.
- **Fence time:** the moment after which the leader treats a node as
  having stopped its HA guests (its last grant's receipt + L + M).
- **HA guest:** a guest with HA on. **Meant to run:** an HA guest's
  replicated wish to be running (set by a start, cleared by a stop).

---

## Common to all three parts

### B9. What is replicated in the cluster state

Everything here is **feature level 2**: no build writes it before the
level is raised, and at apply an entry the level does not allow is
refused (ADR 0013 amendment 13, section 1). Each entry has a type and
version 1, an operation ID, and the actor and request ID of its writer
as every Skep entry does (ADR 0013 B5, B10).

**Amended (amendment 13):** `guest.ha` has `guest_id` and `on` only;
`meant_to_run` comes with 9c-3 (Q1). The leader counts the voters before it
proposes, not the apply rule (Q6). `guest.replication` off or to another
target is refused while HA is on, unless the target is no `member` (Q5).

**Replicated** (one entry per change, never per tick):

| What | Entry type (proposed) | Data | Written by | Apply rule |
|---|---|---|---|---|
| A guest's replication setting | `guest.replication` | `guest_id`, `target` (node ID) or empty for off, `interval_s` | The owner's `skep-api` (socket operation `guests-write`'s HA sibling, B17.3), for a caller with `ha:manage` | Refused unless: the guest exists; the writer's node owns it; the target is a member in state `member` other than the owner; `interval_s` ≥ 60; the guest is not moving. Changing the target clears `replica_ready` for the old target |
| Replica ready, per guest and target | `guest.replica_ready` | `guest_id`, `target`, `ready` (bool), `base` (the snapshot name), `missing_bridges` (the guest's bridges the target's `network.bridges` does not list, B7.6) | The **target's** `skep-api`, after its agent has received a first full copy (ready) or has lost or discarded its replica (not ready), and again when `missing_bridges` changes | Refused unless the writer's node is the guest's current target. Written on a change of state only, never per increment (freshness is not replicated) |
| A guest's HA setting | `guest.ha` | `guest_id`, `on` (bool), `meant_to_run` (bool) | The owner's `skep-api` (`ha:manage` for `on`; any start or stop through Skep for `meant_to_run`) | `on: true` refused unless A8 holds at apply: three or more voters; `replica_ready` true for the guest's target; that `replica_ready`'s `missing_bridges` is empty (B7.6). `meant_to_run` changes are refused while the guest is moving |
| A guest's daily backup job | `guest.backup_job` | `guest_id`, `enabled`, `keep` (1–365) | The owner's `skep-api`, for a caller with `backup:manage` | Refused unless the guest exists and the writer's node owns it. The setting follows the guest across moves and failovers |
| A move under way | `guest.moving` | `guest_id`, `move_id`, `from`, `to`, `was_running`, `phase` (`started` or `ended`), and for `ended` a `reason`: `completed`, `aborted` or `owner_lost` (review fix F1) | `started` and `aborted`: the owner's `skep-api` (A's, B11); `completed`: the new owner's `skep-api` (B's, M9); `owner_lost`: the leader's `skep-cluster` (B6 step 1) | `started` refused unless: quorum (implied by the commit); the writer owns the guest; `to` is its target with `replica_ready`; no move under way; HA not failing it over. **(review fix F1)** `ended` with `aborted` or `owner_lost` refused unless the guest's owner is still `from` **and** the move under way has that `move_id`; `ended` with `completed` refused unless the guest's owner is `to`, its activation is no longer pending, and the move under way has that `move_id`. `ended` clears the mark |
| The owner change | `guest.owner` | `guest_id`, `from`, `to`, `reason` (`move` or `failover`), `move_id` or the fence's `granted_at_index` | The owner's `skep-api` (a move, B11) or the leader's `skep-cluster` (a failover, B6, actor `ha`) | Refused unless: the guest's owner is `from`; `to` is a member in state `member` with `replica_ready` for the guest; for `move`, the move under way has that `move_id`; for `failover`, HA is on for the guest and HA is not paused. Sets owner to `to`, sets **activation pending**, sets the replication target to `from` with `replica_ready` false (the old copy becomes the replica after a move, or after the set-aside copy is discarded after a failover, A13). The state keeps the reason and the entry's index with the owner (B4, B6). **(review fix F1)** The `move_id` condition is what makes a move's owner change and its abort exclusive: `guest.owner` (`move`) and `guest.moving` `ended` (`aborted` or `owner_lost`) of one move each require the move under way with that `move_id` and the owner still `from`, and each, applied, ends one of the two conditions; so whichever Raft applies first makes the other refused, on every node alike |
| The activation done | `guest.activated` | `guest_id`, `node` | The new owner's `skep-api` after its agent's activation task succeeded | Refused unless the writer's node owns the guest and activation is pending; clears it |
| HA paused | (no entry: set by `recover`'s transform, B13) | – | – | – |
| HA resumed | `ha.resume` | `confirmed` (the dropped node IDs the operator confirmed off or wiped), `typed` (the cluster ID as typed) | `skep-api`, for a caller with `ha:manage` | Refused unless HA is paused and `confirmed` lists every member dropped by the recover that paused it; clears the pause |

**Not replicated:** how fresh a replica is (the target's agent knows its
base; status asks it live, through forwarding), every lease renewal and
grant (B2), task progress (ADR 0013 A7), the watchdog's state, and the
set-aside copies (the agent of the node that holds them knows them; B6).

**Snapshot format:** a new format 10 (proposed), written only at level 2
or above, adds per guest the fields above (`replication`, `replica_ready`
per target, `ha`, `backup_job`, `moving`, `activation_pending`) and the
cluster's `ha_paused` with the dropped list. Formats 7 to 9 are still read
and written as today below level 2 (`clusterstate/machine.go:936-948`). **Amended (amendment 1):** within 0.3's development format 10
gains fields step by step (step 9a-1 writes the per-guest `replication` and
`replica_ready`, under `guest_settings`); a development build reads a
format-10 snapshot of any earlier development build of this milestone, not
the reverse. A 0.3 build writes no format 9 (format 9 was written only above
level 1, which is now level 2).

**ADR 0013 B5 respected:** every type is new (no type changes meaning);
the level table gains level 2 = level 1 plus the types above; the raise is
accepted only when every member answers `features` with 2 or more
(`service/featurelevel.go:95-110`); an entry a build cannot apply stops
it, never skipped.

### B10. The join at level 2 (A16; backlog line 38)

The facts (design facts 8.3): the join call's body and answer are decoded
strictly on both sides; the admission is decoded strictly by the joining
host; the first join call is made while the joining host's service is
stopped, so it cannot be asked anything; an operation a build does not
know is refused by the transport as `forbidden`.

**Design: a new peer operation, `join-levels` (proposed), carrying the
joiner's highest feature level.** The existing `join` operation and its
body are unchanged.

| Joiner | Cluster's leader | What happens |
|---|---|---|
| 0.3 | 0.3, level 1 | The joiner calls `join-levels` with `max_feature_level: 2`; the leader accepts (level 1 needs nothing) and writes `member.join` as today |
| 0.3 | 0.3, level 2 | The same call; the leader refuses if `max_feature_level` is below the cluster's level, with "this host's build knows feature levels up to N; the cluster is at M: upgrade it"; otherwise accepts |
| 0.3 | 0.2 (level 1 necessarily) | The 0.2 leader's transport refuses the unknown operation as `forbidden`; the joiner then makes the old `join` call with the old body, which is correct because a 0.2 leader means level 1. The fallback is taken only on `forbidden`, never on another refusal |
| 0.2 | 0.3, level 1 | The old `join` call; accepted as today |
| 0.2 | 0.3, level 2 | The old `join` call; refused with "this cluster is at feature level 2; a host must run 0.3 or later to join it: upgrade it; nothing was written" (replacing today's text at `service/peer.go:229-237`) |

What each strict decoder sees: the 0.2 builds never see a field they do
not know (the new field travels only in the new operation, which they
refuse by name); the admission and the request line do not change. The
`member.join` entry does not change (its versions 1 and 2 stay), so
nothing new is replicated for the join. Backlog line 39 (a node that
refuses a snapshot above its level is not named in health) is done with
it: the refusal raises the health check `stalled` as a stalled apply does.
**Amended (amendment 1):** the check is `state_machine` (a stopped apply's
check, `service/service.go:556-559`): the refusal stops the state machine
at the snapshot's index with both levels in its reason.

### B14. `up_to_date` and the Raft timings

- **`state_machine.up_to_date`** (backlog line 16; probe facts R1):
  false after a start until the node has seen a commit index above 0 from
  a leader, or is itself leader after its barrier. Computed where it is
  today (`upToDate`, `internal/cluster/service/forwarding.go:158-161`),
  with one more condition. The first change to the status in 9a carries
  it. **Why M9 needs it:** B6's target and B11's move read "current"
  through the peers answer (`forwarding.go:203`); a restarted node must
  not take an empty state machine for current.
- **The Raft timings stay** (heartbeat and election 1 s, lease 500 ms,
  pre-vote on). They are measured under guest load in 9c's lab run (probe
  facts N11). B3's numbers assume a leader change takes at most 10 s; if
  the measurement says otherwise, B3 is revisited before 9c-3 merges
  (answered, C7).

---

## 9a: replication and backup

### B7. Replication

#### B7.1 What may be replicated (A4, A5)

A guest whose datasets are all on a ZFS pool of `storage.pools`, none of
them under a dataset with encryption (`zfs get encryption` not `off`).
Refused, each with a plain reason (error code `replication_refused`,
proposed, with `details.reason`):

| Reason (proposed `details.reason`) | Text |
|---|---|
| `directory_pool` | "the VM has disks in the directory pool P; only guests on ZFS pools can be replicated" |
| `encrypted` | "the dataset D is encrypted; encrypted guests cannot be replicated in this version" |
| `target_not_member` | "the target N is not a member of this cluster" |
| `target_is_owner` | "the target must be another member" |
| `no_replica_pool` | "the target N has no pool for replicas (`replication.pool` in its agent.json)" |
| `moving` | "the guest is being moved" |
| `level` | "the cluster is at feature level 1; raise it to 2 first" |

**Amended (amendment 2):** the agent refuses, before any change,
`directory_pool` and `encrypted` (texts as above, naming the pool or the
dataset), an unknown guest (`not_found`), a VM whose disks are in more
than one ZFS pool (`several_pools`: "the VM's disks are in more than one
ZFS pool (P1, P2); only a VM whose disks are all in one pool can be
replicated in this version") or that has none (`no_zfs_disk`: "the VM has
no disk in a ZFS pool") (review fix F5), and a third replication on one
agent (`busy`). `target_not_member`, `target_is_owner`, `moving` and
`level` are `skep-api`'s and the cluster's checks (step 9a-2b). The
receiver's own refusals are in amendment 2, section 3.

#### B7.2 Where a replica lives

- On the target, under a new subtree **`<pool>/<root>/replica/<guest-id>`**
  (proposed), where `<pool>` is the target's `replication.pool` (proposed,
  agent.json; default: the first of `storage.pools`) and `<root>` its
  `storage.dataset_root`. A VM's replica holds `disk<slot>` zvols under it,
  as `vm/<id>` does today; a jail's replica is the root dataset.
- **Never into `vm/` or `jail/`.** The receive operation's confinement
  (as `internal/hostops/confinement.go` does for every name today) builds
  the target name itself from the guest ID and refuses anything else. A
  receive is refused if the target agent holds a guest row with that ID
  (it is the owner: B16.2).
- The owner and the target may use **different pool names** (the lab:
  `tank` on smith, `zroot` on langrishe and star). The pool is a
  node-particular part of the definition (B7.6).

#### B7.3 Received properties are not trusted

Every receive sets, on every dataset it creates, the properties that
matter, whatever the stream carries: `canmount=off`, `readonly=on`,
`mountpoint` excluded (inherited, never mounted), `exec=off`,
`setuid=off`, `devices=off`, `sharenfs` and `sharesmb` excluded,
`volmode=none` for zvols (no device node for a replica; it becomes `dev`
at activation), and `skep:replica_of=<guest-id>` (proposed). Receives use
`-u` (not mounted). The exact `zfs receive -o`/`-x` forms ZFS 2.4.2
accepts for each property, and which properties a plain `zfs send`
carries: **to be confirmed on the lab** (design facts 5). A receive never
uses `-F` (no rollback or destroy on the target): an increment that does
not apply to the replica fails, and the replica is sent again in full
(B7.5).

**Amended (amendment 2):** the lab answered (L11, L14; lab facts Z2, Z4,
Z6). A filesystem is received with `-u -o canmount=off -o readonly=on -o
exec=off -o setuid=off -o devices=off -o skep:replica_of=<id> -x
mountpoint -x sharenfs -x sharesmb`; a volume with `-u -o readonly=on -o
volmode=none -o skep:replica_of=<id>` (the filesystem properties are
refused on a volume; the three `-x` only print warnings). A plain send
carries no property. Before an increment, a replica dataset whose newest
snapshot is not the base is rolled back to it (`zfs rollback -r`, the only
rollback a replica gets): ZFS 2.4.2 accepted an increment onto a later
empty snapshot and skips a snapshot it already has with exit 0, so the
receiver checks each received snapshot's GUID against the header.

#### B7.4 Snapshots, first copy and increments

1. **First copy:** the owner's agent makes `@skep-repl-1` (recursive, as
   `snapshot -r` does today, `internal/hostops/snapshot.go:206`), and sends
   each dataset's snapshot as a **full** stream, one stream per dataset.
   A clone's full stream does not need its origin (a jail's template, a
   cloned VM's source): A4. **To be confirmed on the lab** (design facts
   5: the lab's dry run was of a template, not of a clone).
2. **Increments:** at each interval, `@skep-repl-<n+1>`, then `zfs send -i
   @skep-repl-<n> @skep-repl-<n+1>` per dataset. The target receives into
   the same replica datasets.
3. **Pruning:** after a successful increment, both sides destroy their
   replication snapshots older than the new base, keeping exactly one
   (the base). A replication snapshot is never shown as a user snapshot and
   never offered for rollback or clone.
   **Amended (amendment 2):** a rollback of a replicated guest is allowed
   (Andy's decision 3): it destroys the replication snapshots newer than
   its target, without `destroy_newer`, names them in its result and audit,
   and the next run is a full copy. A delete releases the holds first.
4. **The base is held** with `zfs hold skep-repl` (proposed) on both sides
   while it is the base, released when a newer base exists, so that a
   destroy by hand fails instead of breaking the chain. **To be confirmed
   on the lab:** hold and release on ZFS 2.4.2 (no pool feature is needed;
   lab facts Z show no `feature@hold`, as expected).
5. **User snapshots do not travel** (`-i`, not `-I`; no `-R`) (answered,
   C3). After a failover the guest has none on its new node; they stay in
   the set-aside copy until it is discarded (A13).
6. **Compression:** streams are sent without `-c` in 0.3 (the lab's dry
   runs show an uncompressed stream, design facts 5); `-c` is a later
   optimisation, not a decision.

#### B7.5 When the chain breaks

If an increment fails because the target's replica does not match (the
base is missing on either side, or the receive refuses), the owner's
`skep-api` marks the replica stale in status, and the next run sends a
new full copy into a **new** replica dataset name
(`replica/<guest-id>.next`, proposed) and only after it is complete
renames the old one away and the new one into place (B11's crash rules
apply to the two renames). Until then `replica_ready` stays as it was:
an old complete replica is better than none for HA, and status says how
old it is.

**Amended (amendment 2):** "stale" is not built (status is 9a-2b). The
owner does not decide that a chain is broken: each run is told the
target's base, and sends an increment only when that base equals one of
its replication snapshots in name, dataset list and every GUID; otherwise
a full copy. A full copy over a ready replica needs room for two copies on
the target (Andy's decision 5).

**Amended (amendment 4):** what B7.5 called "stale" is shown as the
schedule's `next_mode`: `full` while the replica is ready means the next
copy replaces it (amendment 4, section 1, D1 and D14).

#### B7.6 The definition travels with each copy

With every copy (full or increment) the owner's agent sends the guest's
**definition** as it is at the replication snapshot: the
`virtual_machines` or `containers` row, its disks and NICs, and for a VM
the `uefi-vars.fd` file of its state directory (probe facts E.3). The
target's agent keeps it as a **replica record** (a new table,
`replicas`, proposed, in `agent.db`), never as a guest row, until
activation.

Each node-particular part has its rule (probe facts E.4; design facts
8.2):

| Item | At the target | Rule |
|---|---|---|
| Pool | The target's `replication.pool` | Replaced at activation; the disk rows name the target's pool row |
| Bridge names | Must exist in the target's `network.bridges` | The target's agent reports, with each received copy, which of the guest's bridges its configuration lists; HA (A8) and a move are refused while one is missing. Skep checks the name, not the wiring (A8) |
| VLAN | Not used (VLAN tags are refused today) | – |
| MAC addresses | Kept | At activation the target's agent checks MAC uniqueness in its own `agent.db` (`internal/database/vmstore.go:187-235`); a clash refuses the activation (`activation_refused`, reason `mac_in_use`) and the guest stays stranded, named by health. **Cluster-wide MAC uniqueness** is not checked today (the inventory has no MAC, probe facts E.4); 9a adds each guest's MACs to the replica record and the target refuses to accept a replica whose MAC clashes with one of its own guests at the first copy, so the clash is found before it matters, and the activation checks again (answered, C10; a cluster-wide registry is in the backlog) |
| Tap, epair, nmdm names | Made at start | Nothing travels |
| ISO media | Not carried | A VM with media attached is replicated; at activation the media reference is dropped and recorded in the activation's audit ("media M was attached on N and is not on this node") (answered, C11) |
| Template | Not needed (A4) | `containers.template_id` is set to NULL at activation (a foreign key to a local row, design facts 8.2); the original template ID is kept in the replica record for the audit |
| Clone source | Not needed (A4) | `cloned_from_snapshot_id` set to NULL at activation (a foreign key, design facts 8.2) |
| User snapshots | Not carried (answered, C3) | Their rows are not created on the target |
| Firmware | From the target's package | The firmware name travels; the target's `FirmwareDir` must have it, else the activation is refused (`activation_refused`, reason `firmware_missing`) |
| UEFI variables | Carried | Written into the target's state directory at activation |
| Guest ID, name | Kept | The ID is cluster-wide; the name is the inventory's (no reservation is made: the guest keeps its entry) |

#### B7.7 Who drives replication

The owner's `skep-api` holds a scheduler (proposed `internal/replication`)
that, for each guest it owns with replication on, submits the agent task
`guest.replicate` (proposed) at the interval, actor `replication`
(**Amended (amendment 1):** written `skep:replication`, a name no username
can have, so no username is reserved for it; review fix F2),
never two at a time for one guest. A run that is still going when the
next is due is not doubled; status shows it late. Without quorum the
scheduler does not run (the target check needs the current state). The
stream goes as B8 describes. The target's `skep-api` writes
`guest.replica_ready` after the first complete copy.

**Amended (amendment 4):** the scheduler lives in `internal/replrelay`,
beside the relay, not in `internal/replication` (the agent's package):
it is a loop of the owner's `skep-api` that submits each run through the
same check and submission as `POST …/replication/run`. See amendment 4,
section 1.

### B8. The stream's path

**The path:** owner's agent → owner's `skep-api` → the node-to-node
channel on 8445 (TLS 1.3, both API keys pinned, a signed envelope at the
opening) → target's `skep-api` → target's agent. It is the forwarded
serial console's shape (design facts 6): a WebSocket over each agent's
Unix socket, with the agent's per-request deadlines cleared for the
stream (`internal/internalapi/console.go:58-63`), relayed message by
message with back-pressure (a message is written before the next is
read) and a cancel (a context per stream and close codes).

**What differs from the console** (each proposed):

- Its own route on each agent (`/internal/v1/replicas/{id}/receive`, open
  to the API account only) and on the node listener; never on the
  user-facing listener.
- Its own checks at the opening, on the target's `skep-api`: the
  envelope's origin node is the guest's owner in the target's current
  replicated state (needs `up_to_date`, B14); this node is the guest's
  replication target; the target's quorum gate. On the target's agent: no
  guest row with that ID; the replica record's base matches the
  increment's `from` (or no replica for a full copy).
- Its own checks at every tick (10 s): the pins as the console's; quorum
  on both sides; the guest's target unchanged. A check that fails closes
  the stream; the target's agent then discards the partial receive (an
  interrupted `zfs receive` leaves nothing, or a resumable state Skep
  does not use in 0.3 and removes: **to be confirmed on the lab**).
- Messages of up to 1 MiB (the console's are 64 KiB), each write bounded
  by 30 s.
- Limits: at most 2 replication streams per origin and 4 in all per
  receiver, separate from the console's 8 and 64.
- An integrity check end to end: the sending agent sends the SHA-256 of
  each dataset's stream after it; the receiving agent compares before it
  accepts the copy. (This protects against corruption in transit and in
  the relay's code, not against a compromised `skep-api`, which could
  change both; B15.)

**What this path means for privilege, stated plainly:** an unprivileged
`skep-api` handles guest disk contents in transit, which it cannot read
today (it can read and change guest data only through the agent's
ordinary operations, ADR 0013 B2), and **a compromised `skep-api` can
corrupt a replica unseen**. **Andy chose this relay (answered, C1)**;
encryption of the streams between the agents (C1's option (c)) is in the
backlog. The reason: a compromised `skep-api`
already reaches every guest's data through ordinary operations as any
user (ADR 0013 B2 and amendments 8–10), so the relay adds tampering with
replicas in transit to what it can already do, and nothing to what root
on a host can do; and it keeps ADR 0004's rule that the agent listens on
a Unix socket only.

**Amended (amendment 3):** as built. The opening is a node request, not a
user's: the owner's `skep-api` signs a **node envelope** (header
`Skep-Node-Envelope`, its own signing prefix, twelve fields, no user) and
opens `GET /node/v1/replicas/{guest_id}/receive`; the target's checks are
D7's (one fresh `ha-read`: current, the guest's owner is the envelope's
origin, this node its target) and then its quorum gate. The target's
`skep-api` reads the header first and refuses it unless it names the
path's guest, before its agent is asked. The 10 s checks are as above,
plus D7 again on the target and "still the owner, same target" on the
owner. What a compromised `skep-api` gains is in amendment 3, section 4.

### B12. Backup

#### B12.1 The file

One file per guest backup (A6), named
`<guest-name>-<UTC time>-<backup-id>.skepbak` (proposed), format 1:

1. A fixed header: the magic line `skep-backup 1\n`, then a length and a
   JSON document: `format` (1), `backup_id`, `guest_id`, `kind` (`vm` or
   `container`), `name`, `created` (the writing node's clock, RFC 3339),
   `node_id` and node name of the writer, Skep's version, the snapshot
   name, the list of datasets in order with their role (`root`,
   `disk<slot>`), and the **definition** (as B7.6's replica record,
   including a VM's `uefi-vars.fd`, base64).
2. One part per dataset, in the header's order: a part header (the
   dataset's role) and the `zfs send` stream of that dataset's backup
   snapshot (`@skep-backup-<backup-id>`, proposed, full, without `-c`, no
   `-R`, no `-p`), framed in chunks (length, bytes), ended by a zero
   length and the part's SHA-256.
3. A trailer: the SHA-256 of every part and of the header, and the
   SHA-256 of everything before the trailer.

**Amended (amendment 5):** the bytes of this framing are amendment 5,
section 3; the name is `<guest-name>-<UTC time>-<backup-id>.skepbak` in
`<directory>/<guest-id>/`.

The file is written as `<name>.partial` and renamed when complete; a
`.partial` is never read by a restore and is removed by the next backup
run of that guest. The backup snapshot is destroyed when the file is
complete (a backup is a file, not a snapshot). Not in 0.3: incremental
backups, encryption, a backup server (A6).

#### B12.2 The directory: "root never follows what an unprivileged account controls"

The operator names one directory per node in agent.json,
`backup.directory` (proposed; root-owned file, not editable through the
API, as every allow-list is, ADR 0004 rule 4). The root agent:

- at start and before each use, checks that the directory and every
  parent up to `/` is owned by root and not writable by group or others,
  is a directory, and is not a symbolic link (each component opened with
  `O_DIRECTORY|O_NOFOLLOW` from the one before, by descriptor); refuses
  with health `backup` critical and a plain text otherwise
  (**Amended (amendment 5):** the check also runs every 10 minutes and
  the probe reads its last outcome only; the probe is not registered in
  9a-3a, amendment 5 section 6);
- creates a per-guest subdirectory (`<guest-id>`, mode 0700) and files
  with `O_CREAT|O_EXCL|O_NOFOLLOW`, mode 0600, relative to the directory's
  descriptor; renames only within that descriptor (`renameat`);
- reads for a restore only regular files (`O_NOFOLLOW|O_NONBLOCK`, as
  `skep-cluster db restore` does, ADR 0013 amendment 14, section 3),
  checks every checksum before it starts a receive, and parses the
  header strictly with size limits;
- never deletes a file it did not write: "keep N" removes only files of
  that guest's subdirectory whose header it parses and whose `created`
  is among the oldest beyond N (by the header's time, not the name's;
  backlog line 169's lesson). **Amended (amendment 7):** a candidate is
  also a regular file named `*.skepbak` whose header names the guest and
  whose name is exactly the one `FileName` gives its header (a renamed
  file is kept for good); the file just written always stays.

**NFS:** a directory on NFS is allowed. With root squashing (the NFS
default), the root agent's writes fail and the check says so; without it,
the NFS server's administrators control the files the agent reads at
restore, which the checksums and the strict parse bound but do not make
trustworthy. The documentation says: a backup is as trustworthy as the
directory it is in.

#### B12.3 By hand, daily, keep N

- **By hand:** `POST` a backup of a guest (B17.4), `backup:manage`; a task
  on the owner's agent, `guest.backup` (proposed). A running guest is
  backed up from its snapshot (crash-consistent, said in the docs).
- **Daily:** the guest's `guest.backup_job` (replicated, so it follows
  the guest). The owner's `skep-api` submits the task once a day at the
  hour `backup.daily_hour` (proposed, agent.json, UTC; the agent reports
  it to `skep-api` in `GET /internal/v1/ha`, B17.7), actor `backup`
  (**Amended (amendment 1):** written `skep:backup`; review fix F2), then "keep N" for that guest. Without quorum
  the daily job still runs (a backup changes no shared state), and it is
  logged. **Amended (amendment 7):** the hour reaches `skep-api` through
  the agent's status read, not `GET /internal/v1/ha`; keep N is applied
  only while the owner's answer is current and it has quorum (otherwise
  the backup runs without it); a failure is retried the same UTC day;
  keep N also follows every backup by hand of a guest with a job.
- **Skep's own state:** the daily run also writes `skep-agent db
  backup`, `skep-api db backup` and `skep-cluster db backup -keep 50` into
  `/var/db/skep/backup` as today, then **copies** the newest set into
  `<backup.directory>/skep-state/<UTC time>/` (proposed), with "keep 14".
  The copy carries every password hash (the cluster store, ADR 0013 B6):
  the documentation says so, and the directory check above is the
  protection. **Amended (amendment 7):** the copy is the agent's own task
  `node.state_backup`, on every node with a directory, at its own
  `backup.daily_hour`, whether or not it owns a guest with a job; it needs
  no cluster, quorum or `skep-api`.

#### B12.4 Restore

- **Onto any member:** the file must be readable in that member's
  `backup.directory` (the operator copies it there, or the directory is
  shared). The API lists the backups each node's directory holds.
- **As a new guest:** a creating task, as a create is today: the API
  reserves the name in the cluster first (`guest.reserve`, as
  `internal/api/guests.go:39` does), the agent makes a new guest ID,
  receives each part into the new guest's datasets (`vm/<new-id>`,
  `jail/<new-id>`), with B7.3's property rules then the guest's own
  (`canmount`, `volmode=dev`), writes the rows with B7.6's
  node-particular rules (new MACs, so that the copy can run beside the
  original), and the inventory entry follows as for any create.
- **Over the stopped original** (**Amended (amendment 5):** in step
  9a-3b; restore as new also takes a `pool`): on the original's owner only, refused
  unless the guest is stopped and not moving and HA does not hold it
  meant-to-run; the parts are received into temporary datasets, then the
  original's datasets are renamed to `<…>.before-restore-<UTC>` (kept,
  named by health until discarded, as a set-aside copy) and the restored
  ones into place; the definition is replaced except the guest ID, name
  and MACs. Replication of that guest restarts with a full copy.
  **Amended (amendment 6):** the original's datasets are renamed to
  `<pool>/<root>/setaside/<guest-id>-<UTC>`, the name B6 gives a returning
  node's copy, recorded in the table `set_aside` and discarded the same
  way; "not moving" and "HA does not hold it meant-to-run" are checked
  from 9b-1 and 9c on (nothing in 0.3's 9a can move a guest or hold it
  under HA); amendment 6, section 2, gives the order and section 4 the
  crash rules.
- Restore of a guest whose backup has a directory-pool disk or an
  encrypted dataset cannot arise (they were never backed up, A5).

---

## 9b: planned move

### B11. Planned move (A7)

A move takes a replicated guest from its owner A to its replication
target B. It is refused without quorum (A7), without `ha:manage`, when B
is not the guest's target or its replica is not ready, while a bridge of
the guest is missing on B (B7.6), while the guest is already moving, and
when HA is paused and the guest is under HA (error code `move_refused`,
proposed, with `details.reason`). A move to a member that is not the
target is two operations: change the target, wait for the first full
copy, then move.

#### B11.1 The steps

| # | Step | Where | What is true after it |
|---|---|---|---|
| M1 | Entry `guest.moving` (`started`, `move_id`, `was_running`). A goes on to M2 only once it has seen the entry applied (review fix F1) | A's `skep-api` → leader | The guest is marked moving: no failover of it (B6), no `meant_to_run` change, no replication run, no second move |
| M2 | Stop the guest if it runs: graceful with its stop timeout, then force (the existing stop and force-stop tasks) | A's agent | The guest is stopped on A |
| M3 | Agent task `guest.leave` (proposed): the guest's row is marked `leaving`; the agent refuses every start of it from now | A's agent | The guest is not startable on A |
| M4 | The final increment: `@skep-repl-<n+1>`, sent as B7.4 and B8; B's agent records it as the replica's base, with the definition at that snapshot | A's agent → B's agent | B's replica equals A's stopped guest |
| M5 | A's `skep-api` reads B's base through forwarding and compares it with the final snapshot's name and GUID | A's `skep-api` | The copy is confirmed |
| M6 | Entry `guest.owner` (`from` A, `to` B, `reason` `move`, `move_id`) | A's `skep-api` → leader | **One entry moves ownership** (A7). Owner B, activation pending, replication target A with `replica_ready` false |
| M7 | Agent task `guest.activate` (proposed): (a) the guest's rows written from the replica record with state `activating` (not startable), B7.6's rules applied; (b) `zfs rename` of `replica/<id>` to `vm/<id>` or `jail/<id>`; (c) the guest's own properties set (`volmode=dev`, `canmount`, `readonly=off`, `skep:vm_id`/`skep:container_id`, `skep:replica_of` removed); (d) in one SQLite transaction: rows marked provisioned, state cleared, replica record deleted. Then entry `guest.activated` | B's agent; B's `skep-api` | The guest is B's, startable on B |
| M8 | Start on B if `was_running` (the move's actor; an HA guest needs B's lease to list it, B4) | B's agent | Running on B if it ran before |
| M9 | Entry `guest.moving` (`ended`, reason `completed`) | B's `skep-api` | The move is over |
| M10 | Agent task `guest.to_replica` (proposed), driven by state, not by the move: A's `skep-api` sees its agent holding a guest whose owner is B by `guest.owner` (`move`) from A, **whether or not B's activation is done** (review fix F1's walk, B11.2 row M6–M7: waiting for the activation would strand an HA guest whose new owner is lost before M7); (a) `zfs rename` of `vm/<id>` or `jail/<id>` to `replica/<id>`; (b) B7.3's replica properties set; (c) in one transaction: the replica record written from the row, the guest's rows deleted. Then A's `skep-api` writes `guest.replica_ready` (A, ready, base = the final snapshot) | A's agent; A's `skep-api` | A holds the replica (A7: "the old node's copy becomes the replica") |

Steps M7 and M10 each consist of a dataset rename and database rows; each
sub-step is idempotent and checked at the agent's start: a row in state
`activating` or `leaving` is finished from what the datasets show (the
dataset's `skep:replica_of` and `skep:vm_id`/`skep:container_id`
properties say which side of the rename it is on).

**The abort (review fix F1).** A move that has not reached M6 is aborted
in one order only, whoever starts the abort (A's `skep-api` after its
timeout, A's `skep-api` at its start, or the leader for a lost owner,
B6 step 1):

1. The entry `guest.moving` (`ended`, reason `aborted`, or `owner_lost`
   from the leader) with the move's `move_id`. Its apply refuses unless
   the owner is still A and the move under way has that `move_id` (B9).
2. A's `skep-api` waits until it has **seen that entry applied** in its
   node's state. If the outcome is unknown, it repeats the entry with the
   same operation ID (a no-op if it was applied, ADR 0013 B11) until it
   sees one of two states: the move ended with A still the owner (go on to
   3), or the owner B (the abort was refused because M6 applied first: go
   on as after M6, M10).
3. Only then does A's `skep-api` submit `guest.leave.cancel` (proposed),
   which makes the guest startable on A again. The task is a no-op on a
   row that is not `leaving`; while an earlier `guest.leave` still holds
   the guest the agent answers `resource_busy` and A repeats.

A's `skep-api` never submits `guest.leave.cancel` while M6's outcome or
the abort's outcome is unknown to it. If, at its start, A's `skep-api`
finds its agent's row `leaving`, the owner A and **no** move under way
(the leader wrote `owner_lost` while A was down, and no failover
followed: the guest is not under HA, or HA is paused), step 2 is already
true and it goes to step 3. If the owner is another node after a failover,
the copy is set aside instead (B6).

#### B11.2 What is true if a node dies between two steps

"Startable" means an agent would start the guest if asked. **(review fix
F1)** The last column answers, for each step, "what if the entry or task
sent at this step has an outcome the sender does not know (a lost
answer, a restart of the sender)". The rule throughout: the sender
repeats an entry with the same operation ID (a no-op if it was applied,
ADR 0013 B11) or asks its agent for a task's result, and goes on only
from a state it has seen; no step that makes a copy startable is taken
on an unknown outcome.

| Between | A dies | B dies | Startable on | Recovery | An entry or task sent, outcome unknown |
|---|---|---|---|---|---|
| before M1 | nothing changed | nothing changed | A | – | M1 (`started`): A repeats it until it sees it applied or refused, and does nothing else meanwhile; an M1 that applies late only marks the guest moving, and A's `skep-api` then goes on or aborts it (B11.1's abort) |
| M1–M2 | The guest stops with A. If A is lost and the guest is HA, B6 ends the move first (`ended`, reason `owner_lost`, applied only while the owner is A and that `move_id` is under way), then fails it over from B's replica at the old base | The move cannot reach M4; A's `skep-api` aborts after its timeout by B11.1's abort; the guest stays on A | A | A's `skep-api` at its start aborts, by B11.1's abort, a move of its own whose owner is still A | M2 (the stop task): A asks its agent for the guest's state and repeats the stop (a stop of a stopped guest changes nothing) |
| M2–M3 | as above | as above | A (stopped) | Abort: the guest stays stopped on A; the audit says the move stopped it | M3 (`guest.leave`): A asks its agent whether the row is `leaving`, and repeats the task (it is idempotent). Whatever the answer, an abort from here on takes B11.1's order, whose cancel is a no-op on a row that is not `leaving` |
| M3–M4 (during the stream) | as above; B's agent discards the partial receive | The stream ends; A aborts by B11.1's abort: `ended` (`aborted`) first, `guest.leave.cancel` only after A has seen it applied | none during the step; A after the cancel | A's `skep-api`, at its start or after its timeout, aborts in B11.1's order; never the cancel first | M4 (the stream): a stream whose end A did not see counts as failed; M5 decides from B's base, and A sends again or aborts |
| M4–M5 | as above | as above | none (A `leaving`) until the cancel | as above | none (M5 is a read through forwarding, repeated) |
| M5–M6 | as above | as above | none until the cancel | as above | – (M6 is the next row) |
| **M6 sent, outcome unknown** (review fix F1) | When A's `skep-api` starts again it reads the state before anything else: owner B → go on as after M6 (M10); owner A and the move still under way → abort by B11.1's order (if M6 is still in a log, it is refused at apply once `ended` has applied, B9); owner A and no move under way (the leader wrote `owner_lost`) → the cancel (B11.1's abort, last paragraph); owner another node after a failover → set aside (B6) | A's `skep-api` keeps reading the state, with no timeout that cancels: owner B → as row M6–M7, B dies; owner A and the move still under way after its timeout → abort by B11.1's order | none until A has seen the outcome | A never submits `guest.leave.cancel` until it has seen either `ended` applied with the owner A, or the owner B | M6 itself: A repeats it with the same operation ID, or aborts; B9's `move_id` rule makes exactly one of the two apply |
| M6 (the commit) | Atomic: owner A or owner B, never both | | – | – | – |
| M6–M7 | A's copy is `leaving` and is converted when A returns (M10) | B's activation is pending. If B is lost and the guest is HA, the failover's target is A: A's `skep-api` does M10 as soon as it sees owner B (review fix F1's walk: M10 no longer waits for the activation), which writes `replica_ready` for A from the final copy; then, after B's fence time, B6 fails the guest over to A from that copy, which loses nothing. Until M10 is done on A, the guest is **stranded** (health) | none | B's `skep-api` at its start finishes every pending activation of its own (M7) | – (no entry or task is sent between the two) |
| inside M7 | as above | Sub-steps finished at B's agent's start | none | – | `guest.activate`: B asks its agent; every sub-step is idempotent and finished from the datasets (B11.1) |
| M7–M8 | as above | Activated, not started; at B's start the move (still `started`, `was_running`) is finished by B's `skep-api` | B | – | `guest.activated`: B repeats it with the same operation ID; its apply refuses unless activation is pending, so a late or repeated one changes nothing |
| M8–M9 | as above | Running on B; `ended` written at B's next start | B | – | The start: B asks its agent whether the guest runs before it starts it again (B4's start rule applies to an HA guest either way) |
| M9–M10 | M10 runs when A returns | – | B | – | `ended` (`completed`): B repeats it with the same operation ID; a refusal because no move with that `move_id` is under way means it was applied |
| inside M10 | Sub-steps finished at A's agent's start | – | B | – | `guest.to_replica`: A asks its agent; idempotent. `guest.replica_ready`: repeated with the same operation ID |
| the abort's `ended` sent, outcome unknown (review fix F1) | A's `skep-api` at its start: as row "M6 sent, outcome unknown" | as above | none until A has seen the outcome | A repeats `ended` until it sees it applied (then the cancel) or the owner B (the abort was refused because M6 applied first: M10) | – |

**Never startable on two nodes:** before M6 only A's copy can be a guest
(B's is a replica record, which no task starts); from M3 A's copy is not
startable, and becomes startable again only by `guest.leave.cancel`,
which A's `skep-api` submits only after it has seen, in the applied
state, the move ended with A still the owner; from that state on, no
`guest.owner` (`move`) of that move can apply (B9), so B's replica never
becomes the guest. After M6 only B owns it, and A's copy is `leaving`
until M10 makes it a replica. **Never startable on none for longer than
the move:** the window is M3 to M7 (or to the cancel), and every crash in
it is finished or aborted at the next start of the node that holds the
step. The arguments are in B16 (B16.1's last paragraph, B16.4).

**User snapshots (answered, C3):** a move is refused while the guest has
user snapshots, unless the operator asks for them to be discarded with
the old copy at M10 (`discard_snapshots: true`); the text says so.

---

## 9c: fencing and automatic restart

### B1. The lease's direction: the agent asks (refines A17; answered, C14)

**Amended (amendment 12):** built in step 9c-1a, without the guest lists
and `paused` in the answer, which come with 9c-1b. The agent also reads
`ha-read`.

**Nobody tells the agent anything.** The agent asks its own node's
`skep-cluster` how long the node's lease is still good, and acts on its
own clock.

- **The channel:** a new operation on `skep-cluster`'s existing Unix
  socket, `lease` (proposed), open to **root only** (`Root: true, API:
  false` in the operation table, `internal/cluster/localapi/handler.go:83-129`;
  admission by the kernel's peer UID, `handler.go:508`). The root agent is
  the only root process that calls it. The agent's own socket gets no new
  caller, and `skep-cluster` gets no client of the agent's socket (design
  facts 1). `skep-api` is not on this path (A17).
- **The agent checks who answers:** before it believes an answer, the
  agent reads the peer credentials of the socket's server
  (`LOCAL_PEERCRED` on the client side) and requires the `skep-cluster`
  account's UID. That this works on a connected client socket is **to be
  confirmed on the lab** (design facts 1). The answer is parsed strictly;
  a duration above L (B3) is refused as malformed.
- **The answer** (proposed fields): `remaining_ms` (how long this node's
  lease is still good, computed when the answer is made), `owned_ha` (the
  HA guests this node owns, each with `meant_to_run`, as of the grant),
  `owned_other` (the guests this node owns with HA off, IDs only; review
  fix F2, B4), `paused` (HA paused), `cluster_id`, `node_id`, `index`
  (the leader's applied index the lists were taken at). No command, no path, no name the
  agent would act on except guest IDs it already holds.
- **The rule on the agent:** it notes its monotonic time t0 **before** it
  sends the question, receives X = `remaining_ms`, and sets its deadline
  to **t0 + X**. Because X is computed after t0, the true deadline held
  by `skep-cluster` (t_answer + X) is never earlier than t0 + X: a stall
  anywhere between the two processes (scheduling, a slow socket, a
  paused `skep-cluster`) can only make the agent's deadline **earlier**
  than the truth, never later. Both processes read the same kernel's
  monotonic clock.
- **The same rule between the node and the leader:** the node's
  `skep-cluster` notes its monotonic time t0, sends the peer operation
  `lease-renew` (proposed) to the leader, and on a grant of length L holds
  a lease until **t0 + L**. The leader counts the node's lease from the
  moment it **received** the request, t_r ≥ t0 in real time: the
  leader's view of the deadline (t_r + L, on its clock) is never earlier
  than the node's (t0 + L, on the node's clock), up to the two clocks'
  rate difference over L (B3).
- **Leases are durations and monotonic readings only.** No wall-clock
  time crosses a process or a node in the lease path.
- **What the agent does with it:** B4. **If `skep-cluster` cannot be
  reached,** the agent keeps the deadline it has, which then passes.
- **The accepted risk (A17), unchanged:** a compromised `skep-cluster`
  service can answer "no lease" (the node's HA guests are stopped) or a
  long lease (they keep running when they should stop, and the others may
  start them too). The agent bounds the lie to one lease length per
  answer: a compromised service that keeps answering keeps the guests
  running. B15.

### B2. Who may grant, and what a new leader assumes (corrected)

**Amended (amendment 12):** built in step 9c-1a as steps 1 to 5 say, without
the guest list. A round ends as soon as a majority has answered; the grant
carries the leader's commit index.

**Amended (amendment 13, X1):** the lease never carries guest lists. The
agent reads a confirmed `ha-read` instead.

**What the brief proposed:** only a leader that has confirmed quorum
after receiving a request grants; grants live in the leader's memory, not
in the log; a new leader knows no grants and treats every node as
holding a full lease from the moment it became leader. That is sound only
if a deposed leader cannot grant after the new one is elected.

**What the library shows (design facts 2):** `raft.VerifyLeader` counts
the answers to heartbeats and appends that were **already in flight**
when the verification began. A deposed leader can therefore pass it
after a newer leader was elected, for as long as one replication RPC can
stay in flight: at least 10 s with Skep's transport, and not bounded by
one timeout with pipelining (design facts 2.3, 2.5). With `VerifyLeader`,
a new leader that waits only L is **not safe**.

**The design (answered, C2: Skep's own round):** the leader confirms
its leadership for grants with **a round of its own**, a peer operation
`lease-confirm` (proposed) on 8444:

1. A node's `skep-cluster` sends `lease-renew` every R (B3), and at once
   after it applies an entry that changes which HA guests it owns.
   Members only; a follower answers "not leader" with the leader's ID.
2. The leader notes the receipt time t_r (monotonic) and queues the
   request.
3. The leader runs confirmation rounds, one at a time, at most every
   250 ms while requests are queued. A round **started after t_r** sends
   every voter of its latest configuration a new `lease-confirm` request
   carrying the leader's term T. A voter answers with its current term
   (`Raft.CurrentTerm()`, as `store.Node.Stats().Term` reads it,
   `internal/cluster/store/store.go:408-418`) and whether it knows the
   sender as leader. Each answer is bounded by 2 s.
4. When answers of a quorum (the leader counting itself) say "term T,
   leader is you", the leader grants every request received before the
   round started: L and the `owned_ha` list from its applied state
   (after its term's barrier, as every leader operation, ADR 0013
   amendment 3 section 9). It records, per node, t_r of the newest
   request it granted.
5. Any answer with a term above T: the leader grants nothing from that
   round (and the library will depose it).

**Why it is sound** (design facts 2.6): a voter of any newer leader has
a term above T from the moment it voted, and two quorums of one
configuration intersect. A quorum answering "term T" to requests **sent
after t_r** proves that, at a moment after t_r, no newer leader had been
elected. So a newer leader's election e is later than t_r ≥ t0, and the
node's lease (until t0 + L) ends before e + L. **A new leader therefore
treats every member as holding a lease until (the moment it became leader,
after its barrier) + L**, and its fence times start from there. No answer
to a request sent before t_r is counted, so no bound on in-flight time is
needed.

**Grants are not in the log.** A renewal every R per node is not a log
entry. A grant is lost with the leader that made it; the new leader's
assumption above covers it.

**The cost:** one `lease-confirm` RPC per voter per round, rounds
coalescing every renewal received before them; in a three-node cluster
with R = 5 s about one or two rounds of two RPCs per 5 s. Comparable to the
status round that already runs every 10 s between every pair of nodes
(probe facts C.5).

### B3. The numbers, and what each safety property rests on

A11 fixes only "about a minute" and "about two minutes". Fixed in 0.3
(no setting); Andy accepted these numbers, to be revisited after L19 in
9c-3 (answered, C7):

| Name | Value | What it is |
|---|---|---|
| R | **5 s** (the brief: 10 s) | A node's renewal interval. Changed from the brief so that a leader change of up to 10 s never stops a healthy node's HA guests (below) |
| L | **35 s** (the brief: 30 s) | The length of a grant. Changed from the brief for K5 below |
| Q | 1 s | How often the agent asks `skep-cluster` (`lease`) |
| S | 10 s | The agent begins the hard stop of its HA guests S before its deadline |
| P | 1 s | How often the agent pats the watchdog while it is armed |
| W | the attached driver's timeout nearest 16 s, at least 12 s and at most 20 s; 2^34 ns ≈ 17.2 s if the timeout is a power of two (design facts 4, WD1: **to be confirmed on the lab**) | The watchdog's timeout |
| M | **25 s** (the brief: 30 s) | The leader's margin after a lease's end before the node counts as fenced. L + M stays 60 s |
| C | ≤ 3 s | A renewal's round trip with its confirmation round (2 s RPC limit, 250 ms round pacing) |
| E | ≤ 10 s (assumed; measured 1.7–2.5 s, ADR 0013 B11) | From a leader's loss to a new leader that has passed its barrier |

**The watchdog rule:** armed while at least one HA guest runs or is
starting on the node; patted every P **only while** no HA guest runs, or
the agent's deadline is more than S away. So with an HA guest running and
no renewal, the last pat is at most at deadline − S, and the host resets
at most at **deadline − S + W**.

**Constraints, and which property each rests on:**

| # | Constraint | With the values | Rests on it |
|---|---|---|---|
| K1 | The hard stop finishes within S: VMs ≤ 5 s (force power-off, then `SIGKILL`, design facts 3.1) plus a direct kill of bhyve if the runner does not answer within 6 s (new, B4); jails `jail -R` (new direct path, B4) | 10 s | Guests are down at the deadline in the normal case (availability of the clean path) |
| K2 | W − S + ε < M, where ε covers the two machines' clock-rate difference over L + M (≤ 1000 ppm, design facts 8.4, **to be confirmed on the lab**: ≤ 0.06 s) and scheduling slack | 20 − 10 + 0.06 = 10.06 < 25 | **A guest never runs on two nodes** (B16.1) even when the agent is stuck or the hard stop hangs |
| K3 | W > S | 12 > 10 at the least | The hard stop has the chance to finish before the reset |
| K4 | P ≪ W | 1 ≪ 12 | A healthy agent never lets the watchdog fire |
| K5 | L − R − 2C − Q − S > E: a healthy node's last grant may be from a renewal sent R + C before the leader is lost; the new leader needs E, then one renewal with its round (C), and the agent sees it within Q; all before deadline − S | 35 − 5 − 6 − 1 − 10 = 13 > 10 | A leader change does not stop a healthy node's HA guests (availability). With the brief's R = 10 s and L = 30 s this would be 3 s, less than E's assumed 10 s and close to the measured 1.7–2.5 s |
| K6 | L + M ≈ a minute | 60 s | A11's "about a minute after its last renewal" |
| K7 | L ≤ the agent's bound on an answer | 35 s | B1's lie bound |

**The timeline, worst case for a lost non-leader node N** (times in
seconds; X = the moment N is lost, for example powered off; t_r = the
leader's receipt of N's last granted renewal):

| Time | Event |
|---|---|
| t_r ≥ X − R − C = X − 8 | N's last renewal is received and granted (N renews every 5 s; the next one is lost with N) |
| ≤ t_r + 35 | N's lease ends on N (if N is alive but cut off, its agent began the hard stop at ≤ t_r + 25) |
| ≤ t_r + 35 − 10 + 20 = t_r + 45 | If N is alive and its agent or hard stop is stuck: the watchdog resets N (W at most 20) |
| t_r + 60 | **Fence time:** t_r + L + M. N counts as lost (A11: "about a minute after its last renewal"); from X that is between X + 52 and X + 60 |
| ≤ t_r + 61 | The leader's once-a-second check writes `guest.owner` (`failover`) for each HA guest of N whose target is eligible (B6) |
| ≤ t_r + 66 | The target's `skep-api` sees the change (its HA read waits at most 5 s for a change, as the users read does, probe facts C.1) |
| ≤ t_r + 69 | The target's `skep-cluster` has renewed at once and its lease lists the guest |
| ≤ t_r + 96 | Activation (renames and rows, budget 30 s) |
| ≤ t_r + 99 | **The start begins** on the target (A11: "starting elsewhere within about two minutes"); from X: ≤ X + 99 |

**When N was the leader:** a new leader exists and has passed its
barrier at most E = 10 s after X; it treats N's lease as running until
its own start + L, so N's fence time is ≤ X + 10 + 60 = X + 70, and the
start begins ≤ X + 109. Still "within about two minutes".

**The worst case of the margin**, the case K2 exists for: N is alive,
cut off, its agent stuck right after its last pat at deadline − S. N's
guests run until the reset at deadline − S + W ≤ t_r + 45 (on N's clock;
≤ t_r + 45.06 on the leader's). The leader writes the failover at t_r +
60 at the earliest. **15 s of slack**, of which the clock-rate term is
0.06 s.

**A whole cluster without quorum** (A12, accepted): no grants anywhere;
every node's lease ends at most L after its last grant; every HA guest
stops within L of the loss of quorum.

### B4. What the agent does

**Amended (amendment 12, section 5):** `jail -R` is not a direct kill, a
forced VM stop has no bound of 5 s, and the clock-jump rule does not see a
paused host. Nothing of B4 but the deadline is built.

**Amended (amendment 13):** the flag is a table of the agent's, `pending` or
`on`, without `ha_index` (X2, X3); the agent raises it by itself (X4); the
start rule and the finding rest on a confirmed `ha-read`, not on lists (X1),
and are built, as are the sequences on and off (amendment 13, section 4). A
running HA guest without a lease will be degraded, not critical (Q3).

- **It knows which of its guests are under HA from its own database:** a
  column `ha` (proposed) on `virtual_machines` and `containers`, with the
  values `off`, `pending` and `on`, and with `on` the index `ha_index`
  (proposed) from which the cluster's lists are known to include the
  entry that made the guest HA here; set and cleared by the task
  `guest.ha.set` (proposed), submitted by the owner's `skep-api`, never
  from a header or the lease answer. A guest whose flag is `pending` or
  `on` is an **HA guest for the agent**: it is fenced at the deadline,
  counts for the watchdog (B3, B5) and is under the start rule below.
- **Turning HA on and off (review fix F2).** The sequences, with what
  the flag, the watchdog and the lists are after each step, are in the
  table below. They make four things hold:
  (i) from the moment the entry `guest.ha` (`on`) can be applied
  anywhere, the owner's agent fences the guest at its deadline: the flag
  is `pending` before the entry is sent;
  (ii) turning HA on never stops a guest: neither the flag nor the entry
  stops anything, and the at-once stop below applies to a guest only from
  an answer at or after `ha_index`, and never to a guest its node still
  owns;
  (iii) before the flag is set, the node holds a valid lease (deadline
  more than S + 5 s away) and, for a running guest, the watchdog is armed
  (or the A10 exception is on); for a stopped guest the watchdog is
  `ready` (B5) and is armed before the guest can run (B5: a start arms it
  first, or is refused). The agent checks this inside `guest.ha.set`
  itself, against its own lease and watchdog, so that no answer can
  change between the check and the flag; otherwise the change is refused
  (`ha_refused`, reasons `no_lease` "this node does not hold its HA lease
  now; HA can be turned on only while it does" and `no_watchdog` "this
  node's watchdog cannot be armed; see the health check ha_watchdog");
  (iv) the at-once stop of a guest "not in `owned_ha`" applies only from
  an answer whose `index` is at or after the guest's `ha_index`.
  **Why the index (iv):** the indices of one Raft log are totally ordered
  across leaders, and the leader's applied state at index k holds every
  entry up to k; so an answer at or after the index at which `guest.ha`
  (`on`) applied reflects that entry or something later (a failover, a
  move). The index of the applied entry is in the answer of the write
  (`ha-write`'s answer carries it, proposed; the library's apply future
  gives it). The alternatives are worse: a timer rests on timing; "the
  first answer that lists the guest" never comes for an entry that was
  refused or overtaken, and cannot tell a stale answer from a new one.
  If a recover makes the kept log's indices lower than a recorded
  `ha_index`, the stop stays off for that guest until the owner's
  `skep-api` records a new index (it does so at its start and after an
  epoch change, for every guest it owns with HA on); the fence at the
  deadline is not affected.

  | Sequence | Step | Flag after | Watchdog after | Lists after |
  |---|---|---|---|---|
  | **On, running guest** | 0. The owner's `skep-api`: `ha:manage`, quorum, level 2, A8's checks against its current state (refused early with `ha_refused`) | `off` | as before | `owned_other` |
  | | 1. `guest.ha.set` (`pending`, the operation ID of step 2): the agent checks its lease (more than S + 5 s left) and arms the watchdog (or the exception is on); either fails: refused, the flag stays `off` | `pending` | armed (or the exception) | `owned_other` (no stop: the flag is not `on`) |
  | | 2. Entry `guest.ha` (`on`), applied at index I. From here the cluster may fail the guest over after this node's fence time, and the agent fences it at its deadline since step 1 (i) | `pending` | armed | answers before I: `owned_other`; at or after I: `owned_ha` |
  | | 3. `guest.ha.set` (`on`, `ha_index` I) | `on`, I | armed | `owned_ha` from I on |
  | **On, stopped guest** | 0., 1. as above, except that step 1 requires the watchdog `ready` (B5) and does not arm it | `pending` | ready (armed at the guest's start, B5) | `owned_other` |
  | | 2., 3. as above | `on`, I | ready | `owned_ha` from I on |
  | **Off** | 1. Entry `guest.ha` (`off`), applied at index J | `on` (the agent still fences the guest at its deadline: safe, never needed) | as before | at or after J: `owned_other` (no stop: the guest is still owned here) |
  | | 2. `guest.ha.set` (`off`) | `off` | disarmed if no other HA guest runs | `owned_other` |
  | **A refused on** | 2. The entry is refused at apply (A8 no longer holds) | `pending` | armed (running guest) | `owned_other` |
  | | 3. `guest.ha.set` (`off`) | `off` | disarmed if no other HA guest runs | `owned_other` |

  An **unknown outcome** of step 2 (on or off): the owner's `skep-api`
  repeats the entry with the same operation ID until it sees it applied
  or refused (ADR 0013 B11); the flag stays where it is meanwhile, which
  is the safe side for both. The agent keeps the operation ID with a
  `pending` flag; the owner's `skep-api`, at its start, finishes every
  `pending` flag of its agent from it (applied: step 3 with the index of
  the state that shows HA on, which is at or after I; refused: `off`), and
  clears an `on` flag whose guest has HA off in the state (the off
  sequence's step 2). A refused off leaves the flag `on`: the guest is
  still under HA. A flag that is `on` or `pending` for a guest the
  cluster has with HA off costs at most a fence at the deadline; it never
  lets a guest run where it should not.
- **A guest just activated** (a move's M7 or a failover's activation,
  B6): `guest.activate` writes the flag `on` if the guest has HA on, with
  `ha_index` the index of the `guest.owner` entry that made this node its
  owner (the HA read gives it with the owner, B9). The guest is not
  running (`activating`, then stopped), so (ii) has nothing to stop; the
  start that follows needs the node's lease and the guest in `owned_ha`
  or `owned_other` of the last answer (the start rule below), which the
  node's `skep-cluster` renews for at once after the owner change (B2
  step 1); answers taken before the owner change list the guest in
  neither, and the at-once stop ignores them by (iv). The rules hold.
- **At deadline − S, with an HA guest running and no newer deadline:**
  the agent hard-stops **every** running HA guest, all at once:
  - VMs: the existing force stop (`SIGUSR1` to the runner,
    `internal/hostops/vmm.go:159-169`; `bhyvectl --force-poweroff`, then
    `SIGKILL` of bhyve after 5 s, `internal/hypervisor/bhyve/runner.go:248-259`);
    if the runner has not exited 6 s after the signal, the agent kills
    bhyve itself by the PID in the run state (new, proposed host
    operation `KillBhyve`).
  - Jails: `jail -R` **directly** (new, proposed host operation
    `HardRemoveJail`), not `StopJail`, whose `jail -r` may take the jail's
    stop timeout plus 30 s before `forceRemove` runs (design facts 3.2).
  - Audited as `ha.fence.stop` with the deadline, each guest, and the
    reason (no lease, `skep-cluster` unreachable, or a clock jump).
  - `desired_state` is **not** changed: the guest is meant to run, and
    the cluster may start it elsewhere (B6) or here again when the lease
    returns (only through `skep-api`, A14's rule for boots, B6 for
    returns).
- **The start rule (A12, enforced on the agent):** every start of a
  guest whose `ha` flag is set (`vm.start`, `vm.restart`,
  `container.start`, `container.restart`, from any caller, root on the
  socket included) is refused unless the agent's deadline is more than S
  + 5 s away **and** the guest is in the last answer's `owned_ha` or
  `owned_other` (that is, this node owns it; review fix F2: a guest whose
  HA is being turned on or off is in one of the two); refused
  with `ha_no_lease` (proposed, `503`) "this node does not hold its HA
  lease (no quorum, or skep-cluster cannot be reached); an HA guest is
  started only with it", or `ha_not_owner` (proposed, `409`) "this guest
  is under HA and this node does not own it". Starts of guests without HA
  are not affected (A12).
- **A running HA guest not owned here** (review fix F2): a running guest
  whose flag is `on` and which a valid answer with `index` at or after
  the guest's `ha_index` lists in neither `owned_ha` nor `owned_other`
  (another node owns it, or it is gone; it can only arise from a bug or
  root's hands): hard-stopped at once, audited `ha.fence.not_owner`. A
  guest in `owned_other` is never stopped by this rule; a `pending` guest
  never.
- **The watchdog:** B5.
- **A clock jump:** every Q the agent compares how far the wall clock
  and the monotonic clock moved; if they differ by more than 2 s, it
  treats its deadline as passed (hard stop of HA guests) and waits for a
  fresh answer. A false alarm (for example an `ntpd` step after a long
  outage) costs a stop, never safety.
- **`skep_cluster` stopped or crashed on a node with HA guests running
  (review fix F3).** The agent then gets no answer and keeps the deadline
  it has (B1). So within L − S = 25 s of `skep-cluster`'s last answer
  (sooner if its last grant was older) the agent hard-stops every running
  HA guest, and once the node's fence time has passed (L + M after the
  leader's last grant) the leader fails them over: they are started on
  their targets from the **last replicated copy**, and what they wrote
  since is lost on the new owner (the old copy is set aside when the node
  returns, A13). **`service skep_cluster stop` on a node with running HA
  guests is a failover with data loss, not a pause.** What tells the
  operator:
  - the documentation's HA page and the `skep_cluster` rc.d script's
    comment say it in those words, and say to move the HA guests away
    (9b) or stop them first;
  - the agent's health check `ha_lease` (B17.10) is critical from the
    first missed answer while HA guests run, with the text "skep-cluster
    does not answer: this node's HA guests will be hard-stopped by T and
    started on their targets from the last copy (data since then is
    lost)";
  - `skep-setup upgrade` restarts `skep_cluster` with the other services,
    and under C5 refuses while HA guests run on the node ("move or stop
    the HA guests first: an upgrade would fence them"), so an upgrade
    never causes it (answered, C5). The rc.d script's `stop` itself is not
    changed: a stop must stay possible. A node-level "HA suspended for an
    upgrade" is in the backlog (C5; review fix F4).
- **Stops without quorum are allowed** (A12). The stop writes the
  agent's `desired_state` first, as today (`internal/vm/actions.go:199-203`);
  the owner's `skep-api` writes `meant_to_run` false from it when it has
  quorum again. **Known limit, a consequence of A12:** if the node is
  fenced before that, the majority starts the guest elsewhere from the
  last replicated `meant_to_run` (true), and the operator's stop is
  overridden. The documentation says so (answered, C9: accepted and
  documented).

### B5. The watchdog (A10)

**Amended (amendment 12, section 5):** the known limit "about 6 s" for a
host frozen and thawed is wrong.

**Amended (amendment 13, Q4):** at a host's shutdown a script of its own will
stop the HA guests; a restart of `skep_agent` leaves guests alone.

- **Through `watchdog(4)`, `/dev/fido`** (lab facts W: present on all
  three lab hosts). The ioctl, the timeout's form, which drivers attach on
  the lab's machines, whether an unpatted watchdog resets a Proxmox VM,
  and whether the timer keeps running when the process that armed it
  dies are **not in the repository: every one is to be confirmed on the
  lab** (design facts 4, WD1–WD7). The design assumes: arming sets a
  timeout; a pat restarts it; the timer keeps running after the arming
  process exits or is killed (WD5); an expiry resets the host (WD4).
- **Who:** the agent, a root process, opens `/dev/fido` (path
  `ha.watchdog_device`, proposed, agent.json, default `/dev/fido`). No
  other process pats it: `watchdogd(8)` must not run on an HA node (it
  would pat for a stuck agent); the agent refuses to arm while
  `watchdogd` runs (`pgrep -x watchdogd`, by absolute path) and health
  says why.
- **When:** armed before the first HA guest starts on the node (a start
  is refused with `ha_no_watchdog`, proposed, `503`, if arming fails), and
  before HA is turned on for a running guest (B4, review fix F2: the
  change is refused if arming fails); disarmed when no HA guest runs any
  more. The pat rule is B3's.
- **What it is for:** the agent stuck or dead while runners keep their
  guests alive (guests outlive the agent, probe facts A.2), and a hard
  stop that hangs. Both end in a host reset at most W − S after the
  deadline (B3, K2).
- **Eligibility (A10):** a node may own HA guests, be the target of an
  HA guest, or be chosen in a failover only if its agent reports
  `ha_watchdog` `ok`: the device opened, a test arm and disarm at agent
  start succeeded, and no `watchdogd`. **Skep cannot prove that the
  watchdog resets the host** without resetting it; `ok` means the
  driver accepted the arm. The documentation says to test the reset once
  per host model (lab: WD4). A10's "working watchdog" means exactly this:
  armed successfully, no `watchdogd`, the reset tested once per host model
  by the operator (answered, C4).
- **The exception (A10):** `ha.allow_without_watchdog` (proposed,
  agent.json, default `false`). When `true`, the node is eligible without
  a watchdog, and health `ha_watchdog` is **degraded** for as long as it
  is on, with the text "HA without a watchdog is unsafe: if skep-agent is
  stuck, this node's HA guests may keep running after other nodes have
  started them". The setting is in agent.json (root-owned, not through the
  API) because it weakens a safety property of the node.
- **Known limits, stated plainly:**
  - A whole host frozen and thawed (a paused host VM, a hypervisor
    stall): its guests are frozen with it; at the thaw they run again at
    once, until the agent's first check (at most Q = 1 s) sees a passed
    deadline or a clock jump and hard-stops them (≤ 5 s more). If the
    others started those guests meanwhile, **both copies run for up to
    about 6 s.** Accepted and documented (answered, C13). Whether the host's monotonic clock advances during a
    Proxmox pause, and whether a virtual watchdog counts during it: **to
    be confirmed on the lab** (design facts 1 and 4).
  - The agent's planned restarts and a host shutdown with HA guests
    running (answered, C5): `skep-setup upgrade` refuses while HA guests
    run on the node ("move or stop the HA guests first"); at a host
    shutdown the agent, at its stop, stops its HA guests gracefully
    without changing `meant_to_run` (so A14 starts them after the boot),
    then disarms the watchdog. What FreeBSD's shutdown does to runners,
    bhyve and jails with Skep's rc order is to be confirmed on the lab
    (L18). A node-level "HA suspended for an upgrade" is in the backlog.
    A stopped or crashed `skep_cluster` is not covered by these rules: it
    is a failover (B4, review fix F3).

### B6. Failover is a replicated decision

**On the leader, once a second,** for each member N whose **fence time**
has passed (the newest granted renewal's t_r + L + M; for a leader that
has granted N nothing, its own start after the barrier + L + M), with HA
not paused:

1. For each guest G owned by N with HA on: if G is moving and the move
   has not reached its owner change (M6), the leader writes `guest.moving`
   `ended` (reason `owner_lost`) first, and goes on with G only once it
   has seen that entry applied. If it is refused because A's M6 applied
   first, G's owner is now the move's target and this step does not
   apply to G (review fix F1: the two exclude each other, B9).
2. G's **target** T (one per guest, A4; the brief's "order of eligible
   members" becomes "the guest's target", since A4 names one; answered,
   C8: several targets are in the backlog) is
   eligible when: T is a member in state `member`, T ≠ N, the leader
   granted T a lease within the last L, `replica_ready` is true for G on
   T, and T reported `ha_watchdog` `ok` or the exception (B5).
3. If T is eligible: the entry `guest.owner` (`from` N, `to` T, `reason`
   `failover`, the fence's `granted_at_index`), actor `ha` (**Amended
   (amendment 1):** written `skep:ha`; review fix F2), operation ID `failover:<guest-id>:<from>:<granted_at_index>`
   (idempotent across leaders). Every HA guest of N moves, whether it was
   meant to run or not, so that it is manageable; only those meant to run
   are started.
4. If not: nothing is written; health `ha_stranded` (critical, proposed)
   names G, N and why T is not eligible, and the check repeats each
   second.
5. While writing failovers for N, the leader grants N nothing until those
   entries are applied; a later grant to N lists none of the moved
   guests.

**On the target T,** its `skep-api` sees (through the HA read, B17.3)
that it owns G with activation pending, and submits, as actor `ha`:
`guest.activate` (B11's M7, with the replica record's definition and
B7.6's rules), then the entry `guest.activated`, then, if G is meant to
run, the start (its own `skep-cluster` has renewed at once, so its lease
lists G). Each step is audited on T's agent and in the access log with
the actor `ha` and the fence's index.

**Reconciliation (design facts 8.1):** T's reconciliation never removes
an entry owned by T whose activation is pending; N's reconciliation never
adds or removes an entry for a guest its agent holds whose owner is
another node with reason `failover` — it submits the set-aside instead.

**The returning node (A13):** N's `skep-api`, once it has quorum, finds
its agent holding G while the owner is T after a failover, and submits
`guest.set_aside` (proposed): G is already stopped (fenced) — if it is
not, the agent hard-stops it first and audits `ha.fence.late`; G's
datasets are renamed to `<pool>/<root>/setaside/<guest-id>-<UTC time>`
(proposed) with B7.3's replica properties, and its rows move to a table
`set_aside` (proposed) with the definition. Health `set_aside`
(warning, proposed) names every set-aside copy, with its node, guest and
time, until the operator discards it (`POST
/api/v1/ha/set-aside/{id}/discard`, `ha:manage`), which destroys it.
Only then does N's agent accept a replica of G again: T's scheduler sends
a full copy to N (the failover made N the target, B9), and N becomes the
replica target (A13). No automatic move back.

**Boot (A14):** after a host boot, a node's `skep-api`, once it has
quorum and its agent reports a valid lease, starts (actor `ha`) each HA
guest the lease lists as owned and meant to run that has not been
started since this boot (the agent reports `kern.boottime`). Not while
HA is paused. Guests without HA stay stopped (A14).

**A guest that stops by itself** (a power-off from inside the guest): its
owner's `skep-api` writes `meant_to_run` false, as for a user's stop. A
guest that fails (the runner's `failed` state) is not restarted by Skep
in 0.3 (backlog).

### B13. `recover` and HA (A15)

- **The pause is set by the recover itself:** `Machine.Recovered`
  (`internal/cluster/clusterstate/recover.go:20-34`) sets `ha_paused` true
  and records the dropped node IDs, deterministically at apply on every
  kept host, at level 2 only. No entry is written for it (as the epoch
  change itself, ADR 0013 amendment 14, section 1). `db restore`
  (`Machine.Restored`, `recover.go:36-63`) sets it too, with every member
  other than the restoring host listed as dropped.
- **While paused:** no failover, no boot start, no move of an HA guest;
  leases are still granted, so HA guests running on kept nodes keep
  running; health `ha_paused` (warning, proposed) on every node names the
  dropped hosts and the resume command.
- **The resume:** `skepctl ha resume` or `POST /api/v1/ha/resume`
  (`ha:manage`), which lists each dropped host and asks the operator to
  confirm that every one is powered off or wiped, and to type the cluster
  ID; the entry `ha.resume` carries the confirmed node IDs and what was
  typed, and its apply refuses unless every dropped node is confirmed.
  Audited with the actor.
- **A dropped host that hears from a kept member stands down.** A new
  peer operation, `stand-down` (proposed), carries the cluster ID, the
  sender's **epoch**, and the kept members. A kept member sends it (at
  most once a minute per host) to a dropped host from which it receives a
  connection or an RPC (its old Raft configuration still names the kept
  members, so a running dropped host dials them: the lab's C6 case, probe
  facts C.4). The dropped host's transport has already checked that the
  sender's key is a member key it accepts (it still pins the kept
  members' keys, design facts 7). It stands down if the cluster ID is its
  own, the epoch is **higher** than its own, and the kept list does not
  include it: it writes a marker, shuts its Raft instance and listener as
  removed mode does (`enterRemoved`, `internal/cluster/service/removal.go:174-199`),
  and refuses to start again until `leave --wipe`. Its agent can no
  longer renew, so its HA guests are hard-stopped at its deadline (≤ L).
  The procedure step (power off or disable dropped hosts before a kept
  host starts, ADR 0013 amendment 14, section 6, A1) stays.
- **What this changes in Andy's decision 3 of 2026-12-03** ("the epoch
  is not checked on the wire", `0013-clustering.md:4356-4360`): the epoch
  **is** checked on the wire for **one message, `stand-down`, in one
  direction (kept to dropped), and only to stop** — never to accept a
  member, an entry or a vote. Raft RPCs, the existing removed notice and
  every other peer operation stay as they are. Andy changed decision 3
  for this one message (answered, C6); ADR 0013 says so at decision 3.
- **Not closed by it:** dropped hosts that never reach a kept member (a
  real cut between the two sides) keep running their old cluster; the
  kept side's pause protects against running a guest twice until the
  operator confirms.

---

## All parts

### B15. The trust domain, with what M9 adds

ADR 0013 B2 stands: the cluster is one trust domain for Skep-managed
resources and the data inside them. M9 adds:

- **Root on one member** can send any stream to any member's replica
  subtree as that member's owner of a guest (it controls its own
  `skep-api` and agent), so it can plant a replica on another member,
  which becomes a running guest there if that guest is failed over or
  moved. It can also write any level-2 entry a member may write: turn HA
  off or on for guests it owns, mark a replica ready, move its own
  guests, and, as leader, write failovers (bounded by the apply rules:
  only to the guest's target, only with `replica_ready`), resume HA
  after a recover, or send `stand-down` to a healthy member of its own
  cluster with an invented higher epoch, which takes that member out of
  the cluster until it is wiped (B13). Nothing here reaches beyond
  Skep-managed resources: no root shell on another node, no dataset
  outside another node's allow-lists, no change to another node's
  `agent.json`.
- **A compromised `skep-api`** (B8): reads and can change guest disk
  contents in transit, for every stream to or from its node (relay), and
  can corrupt a replica so that a later failover starts a damaged guest
  (the risk Andy accepted with the relay, answered, C1);
  submits tasks as `ha`, `replication` or `backup` on its own agent
  (activations, set-asides, starts within the agent's lease rule, backups
  into the backup directory); writes every level-2 entry its node's
  socket offers. It cannot start an HA guest the agent's lease rule
  refuses (B4), cannot stop the agent from fencing (A17), and cannot reach
  another node's agent except through that node's `skep-api`, which
  re-checks. What it gains beyond ADR 0013 B2 is tampering in transit;
  reading guest data it already had through ordinary operations.
- **A compromised `skep-cluster` service** (A17, accepted): can make its
  own node's agent hard-stop its HA guests (answer "no lease"), or keep
  them running past a real fence (answer a long lease, again and again),
  which with the others' failover runs a guest twice. As leader it can
  grant leases it should not, and write failovers. It cannot run
  anything on the agent but the fence's stops, cannot start a guest, and
  cannot read guest data.
- **A backup file** contains every byte of the guest's datasets and its
  definition (with MAC addresses and, for a VM, its UEFI variables), in
  clear; the copies of Skep's own state contain every user's password
  hash and every member's pins. Whoever can read the backup directory has
  all of it. Skep does not encrypt in 0.3 (A6).
- **The watchdog** gives root on the node (and only root) a way to reset
  the host; it is opened only by the root agent.

### B16. The safety properties

#### B16.1 A guest never runs on two nodes

**Claim:** after a failover of guest G from N to T, G does not run on N
at any moment after T starts it (within the limit stated in B5 for a
frozen host). Steps:

1. T starts G only after the entry `guest.owner` (`failover`) is applied
   on T and T's own lease lists G (B4's start rule, on T's agent).
2. The leader wrote that entry at or after N's fence time F = t_r + L +
   M on its monotonic clock, where t_r is the receipt time of the newest
   renewal it granted to N, or its own start after its barrier if it
   granted N nothing (B6).
3. Every grant N holds came from this leader (then N's send time t0 ≤
   t_r, B1) or from an earlier leader (then t0 is before this leader's
   election, B2's confirmation round, and so before its start). Either
   way N's own lease ends by t_r + L in real time, plus the rate
   difference ε (B3).
4. N's agent's deadline is never later than N's `skep-cluster`'s lease
   (B1's rule on one host).
5. Since `guest.ha` (`on`) applied, N's agent has the `ha` flag
   `pending` or `on` for G (B4's sequences, review fix F2: the flag is
   `pending` before the entry is sent, and a `pending` or `on` flag is
   cleared only after an off was applied or the on refused), so G is
   among the guests it fences.
6. After t_r, N received no grant that lists G: the leader grants N
   nothing while it fails N's guests over, and a later grant (from it or
   from a newer leader after its barrier) is computed from a state in
   which N does not own G; N's agent refuses to start G without it and
   hard-stops G if it runs while a valid answer at or after its
   `ha_index` lists it as owned by nobody here (B4). (Step 7 alone already
   suffices for the claim; this is the second guard.)
7. At its deadline − S, N's agent hard-stops G (B4); if the agent or the
   stop is stuck, the watchdog is not patted after deadline − S and
   resets the host at most at deadline − S + W (B3, B5).
8. So G is down on N by t_r + L + (W − S) + ε, which is before F = t_r +
   L + M by K2, and so before step 1. ∎

**It rests on:** Raft's safety and intersecting quorums under
single-server configuration changes (design facts 2.6); monotonic clocks
that do not stop while the host runs and whose rates differ by at most
1000 ppm (**to be confirmed on the lab**, design facts 8.4); a watchdog
that resets the host when not patted and stays armed when the agent dies
(**to be confirmed on the lab**, WD4, WD5; answered, C4: 9c-3 is not
merged until L5 and L6 have passed on a lab host), or, with the A10
exception, an agent that is not stuck; the agent's start rule being the only way a
guest starts (root starting bhyve or a jail by hand is outside Skep);
K1–K3. A **planned move** (B11) never has two startable copies: B11.2
and B16.4.

#### B16.2 A replica never overwrites a live guest

1. Every receive goes into a name the target's agent builds itself under
   `<pool>/<root>/replica/<guest-id>` (or `.next`, B7.5); the confinement
   refuses any other name, so never `vm/` or `jail/`.
2. A receive is refused when the agent holds a guest row with that ID
   (it is the owner) or a set-aside copy of it.
3. No receive uses `-F`, so a receive never rolls back or destroys a
   dataset; an increment that does not fit fails.
4. An activation renames a replica into `vm/<id>` or `jail/<id>` only
   when no dataset has that name and the only row with that ID is the
   activation's own (`activating`); B11.1, M7.
5. A restore over an original runs only on a stopped guest, receives
   into temporary datasets and renames the original away (kept), never
   over it (B12.4).
6. The target's `skep-api` also refuses a stream whose origin is not the
   guest's owner in its current state (B8); step 2 holds even if that
   state is stale. ∎

**It rests on:** the agent's database matching its datasets (the start
sweeps of B11.1); the confinement code; `zfs receive` without `-F` not
touching existing datasets other than the one received into (**to be
confirmed on the lab**).

#### B16.3 A move never loses the guest

1. Before M6, A's datasets are the guest; the move never destroys or
   renames them before M10, and M10 runs only after M6 has applied (owner
   B by `guest.owner` (`move`) from A). From then B's replica, confirmed
   equal at M5, is the guest or becomes it at M7 (review fix F1's walk:
   M10 no longer waits for the activation; it renames, it does not
   destroy).
2. At M5, B's replica is confirmed equal to A's stopped guest (the final
   snapshot's name and GUID).
3. M6 is one entry; after it, B's replica becomes the guest by M7, whose
   steps are renames and row writes, each finished at B's next start.
4. M10 renames A's copy into the replica subtree; it destroys nothing.
5. The only destroys in replication are of replication snapshots older
   than a held base (B7.4), never the base and never a guest's own
   dataset. A failover sets the old copy aside (A13), never destroys it.
6. So at every moment one complete copy is the guest, or becomes it at
   the next start of the node that holds the step. ∎

**It rests on:** `zfs rename` within a pool being atomic (**to be
confirmed on the lab**); SQLite transactions; the start sweeps.

#### B16.4 A move's abort never makes two startable copies (review fix F1)

**Claim:** at no moment are A's copy and B's copy of a moving guest both
startable, whatever is lost, restarted or unknown.

1. B's copy is startable only after M7, which B's agent runs only for a
   guest B owns with activation pending: only after `guest.owner`
   (`move`, the move's `move_id`) has applied (B11.1, M7; B6 for a
   failover, which B16.1 covers).
2. A's copy, once `leaving` (M3), is startable again only after
   `guest.leave.cancel`, which A's `skep-api` submits only after it has
   seen, in its node's applied state, the owner A and no move with that
   `move_id` under way (B11.1's abort, steps 2 and 3).
3. That state is reached only by an applied `guest.moving` `ended`
   (`aborted` or `owner_lost`) of that `move_id`, whose apply requires the
   owner A and the move under way (B9). After it, `guest.owner` (`move`)
   of that `move_id` is refused at apply (B9: no move under way with that
   `move_id`), and `move_id`s are not reused.
4. Raft applies entries in one order on every node, so on every node
   either M6 applied (then `ended` is refused, A's `skep-api` sees the
   owner B and never cancels) or `ended` applied (then M6 is refused and
   B's copy never becomes the guest of that move). An unknown outcome
   leaves A waiting in step 2, with A's copy not startable.
5. A later move is a new `move_id`, started by A only from a state in
   which A owns the guest, its row is not `leaving`, and no move is under
   way. ∎

**It rests on:** Raft's single order of applied entries; A's `skep-api`
acting only on its node's applied state, never on a timeout's guess; the
agent refusing every start of a `leaving` row (M3).

### B17. States and inventories

**Amended (amendment 13):** no lease lists and no `ha_index`; `ha_lease` will
be degraded, not critical (B17.10, Q3); two tables in `agent.db` instead of a
column (B17.12, X3); new are the checks `guest_elsewhere`, `ha_flag` and
`ha_unprotected`, the error `guest_elsewhere`, and `skep-agent ha`.

#### B17.1 The states

**A guest under HA** (cluster view):

| State | Meaning | Leaves by |
|---|---|---|
| HA off | No failover, no boot start | `guest.ha` on (A8's checks) |
| HA on, owner healthy | Its owner holds a lease; started or stopped as asked; `meant_to_run` follows | The owner's fence time passing; a move; HA off |
| Moving | `guest.moving` started; no failover (until the owner is lost before M6, B6 step 1) | `ended` |
| Owner lost, not yet fenced | The owner has not renewed; its fence time has not passed | A renewal (back to healthy) or the fence time |
| Failing over | `guest.owner` (`failover`) applied, activation pending on the target | `guest.activated` |
| Stranded | Owner fenced, target not eligible | The target becoming eligible, or the owner returning (then it owns it still) |
| Paused (cluster-wide) | After a recover or restore; no failover, no boot start, no move | `ha.resume` |

**A replica** (on the target):

| State | Meaning |
|---|---|
| None | No replica record, no dataset |
| Receiving (full) | The first copy's stream is open; nothing is kept if it fails |
| Ready | Complete at base `@skep-repl-<n>`; `replica_ready` true |
| Receiving (increment) | Ready at the old base while the next is received |
| Stale | An increment failed; the next run sends a full copy into `.next` (B7.5); still ready at the old base |
| Replacing | `.next` complete; the two renames (B7.5) |
| Activating | Rows `activating`, renames under way (M7) |
| Discarded | The target changed or the guest was deleted; the replica is destroyed by the target's agent and `replica_ready` false |

**A lease:**

| Where | State | Meaning |
|---|---|---|
| Node (`skep-cluster`) | None | No grant since start |
| | Held | t0 + L in the future |
| | Expired | t0 + L passed |
| Agent | Held | Deadline more than S away: HA starts allowed, watchdog patted |
| | Ending | Deadline within S: hard stop under way, watchdog not patted while an HA guest runs |
| | Expired | No HA guest runs (stopped or the host reset) |
| Leader | Granted | Per node: t_r of the newest granted renewal |
| | Assumed | A new leader's start + L, for every member |
| | Fenced | t_r + L + M passed (per node) |

**A move:** the steps M1 to M10 and the crash table, B11.

**The watchdog (per node):** absent (no device) — not eligible; unsafe
exception — eligible, health degraded; ready (tested, disarmed) —
eligible; armed and patted; armed and not patted (the last S of a lease
with HA guests running).

**A set-aside copy:** present (named by health) → discarded.

#### B17.2 New entry types (all level 2, version 1)

`guest.replication`, `guest.replica_ready`, `guest.ha`,
`guest.backup_job`, `guest.moving`, `guest.owner`, `guest.activated`,
`ha.resume` (each with data, writer and apply rule in B9). The level
table's level 2 is level 1 plus these. `ha_paused` is set by the recover
and restore transforms (B13). Snapshot format 10 (B9).

#### B17.3 New operations between processes

| Operation (proposed) | Where | Open to | Purpose |
|---|---|---|---|
| `lease` | `skep-cluster` socket | root | B1: the agent's question |
| `ha-read` | `skep-cluster` socket | API account | The level-2 state of this node's guests (owned, with the index of the entry that made this node the owner, B4; targets, pending activations, moves, pause), long poll up to 5 s on a change, as `users-read`. **Amended (amendment 3):** as built it answers the guests this node owns or is the replication target of, with their replication setting and `replica_ready`, only while `current`; its index is the settings index (amendment 3, section 1) |
| `ha-write` | `skep-cluster` socket | API account | Writes the level-2 entries a node's `skep-api` writes (B9); `callerActor`'s rules as other writes; the answer carries the applied entry's index (B4, review fix F2). **Amended (amendment 3):** as built it writes only `guest.replication` (actor `user:NAME`) and `guest.replica_ready` (actor `skep:replication`), and a peer operation `ha-write` carries a member's write to the leader |
| `lease-renew` | peer, 8444 | member keys | B2 step 1 |
| `lease-confirm` | peer, 8444 | member keys | B2 step 3 |
| `join-levels` | peer, 8444 | pending keys | B10 |
| `stand-down` | peer, 8444 | member keys | B13 |
| Replication stream | node listener, 8445 | API node keys | B8 |

#### B17.4 New public API routes (under `/api/v1`)

| Route (proposed) | Permission | Quorum | Purpose |
|---|---|---|---|
| `GET /vms/{id}/replication`, `GET /containers/{id}/replication` | `vm:read` / `container:read` | no | Target, interval, base, age, state |
| `PUT /vms/{id}/replication`, `PUT /containers/{id}/replication` | `ha:manage` | yes | Set target and interval, or off |
| `GET /vms/{id}/ha`, `GET /containers/{id}/ha` | read | no | HA on, meant to run, state (B17.1) |
| `PUT /vms/{id}/ha`, `PUT /containers/{id}/ha` | `ha:manage` | yes | On or off (A8's checks) |
| `POST /vms/{id}/move`, `POST /containers/{id}/move` | `ha:manage` | yes | B11; a task ID |
| `GET /ha` | read of guests | no | Cluster HA status: pause, leases per node (as seen by the leader), stranded guests, set-aside copies |
| `POST /ha/resume` | `ha:manage` | yes | B13 |
| `GET /ha/set-aside`, `POST /ha/set-aside/{id}/discard` | read / `ha:manage` | no / yes | A13. **Amended (amendment 6):** built in 9a-3b, node scope with `?node=`; the list takes `system:read`; the discard's body is `guest_id`, typed back |
| `GET /replicas?node=` | read (**Amended (amendment 4):** `system:read`) | no | The replicas a node holds, with their role; **Amended (amendment 4):** with `DELETE /replicas/{guest_id}?node=`, `ha:manage`, quorum, to discard a left-over replica |
| `GET /backups?node=` | read (**Amended (amendment 5):** `system:read`) | no | The backup files in a node's directory (headers only) |
| `POST /vms/{id}/backups`, `POST /containers/{id}/backups` | `backup:manage` | no | A backup by hand; a task ID |
| `PUT /vms/{id}/backup-job`, `PUT /containers/{id}/backup-job` | `backup:manage` | yes | Daily job and keep N |
| `POST /backups/restore` | `backup:manage` (+ `vm:write`/`container:write` for a new guest) | yes | B12.4: file, node, new or over the original; a task ID |

Every route takes `?node=` as every guest route does (ADR 0013 amendment
9). Each is forwarded by owner as the guest routes are.

#### B17.5 Permissions

`ha:manage` and `backup:manage` (proposed constants beside
`PermClusterManage`, `internal/auth/permissions.go:44`), held by the
`admin` role through `*` only; no migration gives them to `operator`
(A18). Status routes need the guest's read permission (A18).

#### B17.6 Error codes (proposed)

| Code | HTTP | When |
|---|---|---|
| `replication_refused` | 409 | B7.1 |
| `ha_refused` | 409 | A8's checks fail, or HA is paused for the change asked; `no_lease` and `no_watchdog` when the agent's checks before the flag fail (B4, review fix F2) |
| `move_refused` | 409 | B11 |
| `backup_refused` | 409 | A5's refusals, a directory that fails B12.2's check |
| `restore_refused` | 409 | B12.4's refusals; a file whose checksums fail |
| `set_aside_refused` | 409 | **Amended (amendment 6):** a discard refused: `busy`, `has_clones`, `held` |
| `activation_refused` | 409 | B7.6 (MAC, firmware) |
| `ha_no_lease` | 503 | B4: an HA start without the lease |
| `ha_not_owner` | 409 | B4: an HA start of a guest the lease does not list |
| `ha_no_watchdog` | 503 | B5 |

Each carries `details.reason` with the reasons named in its section.

**Amended (amendment 2):** also `replication_failed` (no HTTP status: a
task's error only), reasons `not_attached`, `stream_ended` and
`outcome_unknown`; `replication_refused` also carries the receiver's
reasons.

#### B17.7 Agent tasks and internal routes (proposed)

| Task / route | Caller | What |
|---|---|---|
| `guest.replicate` | API account | Snapshot, send (as the stream's source), prune |
| `/internal/v1/replicas/{id}/receive` | API account | The receive end of B8 (a stream, not a task, with an audit entry) |
| `guest.replica.discard` | API account | Destroy a replica |
| `guest.leave`, `guest.leave.cancel` | API account | B11 M3; the cancel only in B11.1's abort order (review fix F1) |
| `guest.activate` | API account | B11 M7, B6 |
| `guest.to_replica` | API account | B11 M10 |
| `guest.set_aside`, `guest.set_aside.discard` | API account | A13. **Amended (amendment 6):** `guest.set_aside.discard` built in 9a-3b, through the agent's operation `set-aside-discard`, open to root and the API account as the backup operations are; the set-aside of a restore over is `guest.restore`'s own step |
| `guest.ha.set` | API account | B4: `pending` (with the lease and watchdog checks), `on` with its index, `off` (review fix F2) |
| `guest.backup`, `guest.restore` | API account | B12 |
| `GET /internal/v1/ha` | API account, root | Lease deadline, watchdog state, boot time, set-aside copies, replicas with their base |

Root keeps the access it has today; none of these is open to root only.

**Amended (amendment 2):** as built, the routes are `POST
/internal/v1/replications` (submits `guest.replicate`), `GET
/internal/v1/replications/{task_id}/send` (the source's stream, attached
once), `GET /internal/v1/replicas`, `GET` and `DELETE
/internal/v1/replicas/{id}` (the record; the discard) and `GET
/internal/v1/replicas/{id}/receive`, each open to root and the API account;
the actor is the caller's.

#### B17.8 Host operations and commands (new, all by absolute path, no shell, every dataset name through the confinement)

| Command | Use |
|---|---|
| `zfs send` (full; `-i`; `-n -P` for a size) | B7.4, B12.1 |
| `zfs receive -u` with `-o`/`-x` (B7.3) | B7, B12.4 |
| `zfs rename` (within a pool) | B7.5, B11 M7 and M10, B6 set-aside, B12.4 |
| `zfs hold`, `zfs release` (tag `skep-repl`) | B7.4 |
| `zfs snapshot -r` with the prefixes `skep-repl-`, `skep-backup-` | B7.4, B12.1 |
| `zfs destroy` of replication snapshots, replicas, set-aside copies | B7.4, B7.5, A13 |
| `zfs set` of `volmode`, `canmount`, `readonly` on activation | B11 M7 |
| `jail -R <name>` directly (`HardRemoveJail`) | B4 |
| `kill(2)` of a bhyve process by PID (`KillBhyve`) | B4 |
| `ioctl(2)` on `/dev/fido` | B5 |
| `pgrep -x watchdogd` | B5 |

#### B17.9 Configuration keys (proposed)

| Key | File | Default | Section |
|---|---|---|---|
| `replication.pool` | agent.json | the first of `storage.pools` | B7.2 |
| `backup.directory` | agent.json | empty (backups refused) | B12.2 |
| `backup.daily_hour` | agent.json (reported to `skep-api` in the agent's backup status read; **Amended (amendment 7)**) | 2 (UTC) | B12.3 |
| `ha.watchdog_device` | agent.json | `/dev/fido` | B5 |
| `ha.allow_without_watchdog` | agent.json | `false` | B5 (A10's exception) |

The lease's numbers (B3) are constants, not settings (A11).

#### B17.10 Health checks (proposed)

| Check | Process | Status |
|---|---|---|
| `ha_watchdog` | agent | ok; degraded with the A10 exception; critical when HA guests are owned and the watchdog cannot be armed |
| `ha_lease` | agent | ok; warning while no lease is held and HA guests are owned; critical while ending, and from the first missed answer while HA guests run, with B4's text that they will be fenced and failed over (review fix F3) |
| `set_aside` | agent | warning, naming each set-aside or before-restore copy. **Amended (amendment 6):** not critical (the node's health is degraded, never unavailable); it reads the table only; at most five copies named, and any restore over the original left unsettled; `skep-setup upgrade` completes on a health degraded by it |
| `replication` | agent of the owner (**Amended (amendment 4):** `skep-api` of the owner) | warning for a guest whose replica is older than three intervals; **Amended (amendment 4):** also for three failed runs in a row and for missing bridges, with a cause |
| `backup` | agent | **Amended (amendment 5):** degraded, not critical, when `backup.directory` fails its check (and, from step 9a-3b, when the last daily backup failed); reads the last check only (review fix J1, amendment 5 section 6). Was: critical when `backup.directory` fails its check; warning when a daily job failed |
| `ha_paused` | `skep-cluster` | warning, naming the dropped hosts |
| `ha_stranded` | `skep-cluster` (leader) | critical, naming each stranded guest |
| `stalled` (extended) | `skep-cluster` | also raised by a snapshot refused for its level (backlog line 39) |

`skep-api`'s `/health` shows the agent's and `skep-cluster`'s checks as
it does today.

#### B17.11 `skepctl` and the web interface

- `skepctl vm|container replication show|set --target N --interval D|off`,
  `ha show|on|off`, `move --to N`, `backup create|job set --keep N|job off`;
  `skepctl backup list [--node N]`, `backup restore FILE --node N
  [--over ID|--name NAME]`; `skepctl ha status|resume|set-aside
  list|discard ID`. All through the public API (CLAUDE.md, 4b).
- Web: the guest pages show replication, HA and backup state with their
  actions; `/backups` lists backup files per node, the daily jobs and
  restore; `/ha` shows the cluster's HA status, leases, stranded guests,
  set-aside copies, the pause and resume (A2). Each part ships its page
  with its step (B20).

#### B17.12 `agent.db` (one migration per step that needs it, proposed)

`ha` (`off`, `pending` or `on`), `ha_index`, `ha_operation_id` (review
fix F2, B4) and `ha_state` (`activating`, `leaving` or NULL) on
`virtual_machines` and `containers`; tables `replicas` (guest ID, kind,
dataset, base snapshot and GUID, definition JSON, received at) and
`set_aside` (guest ID, dataset, definition JSON, set aside at, reason;
**Amended (amendment 6):** as built by `agent/0008_set_aside`, also the
copy's ID, kind, guest name, pool, the rows a restore writes, the backup's
and task's IDs and a state, `pending` or `kept`).
No change to existing columns.

**Amended (amendment 2):** `replicas` as built (migration 0007): guest ID,
kind, state (`receiving`, `ready`, `replacing`), base (the snapshot's name
and a GUID per dataset), definition, MAC addresses, pending (the copy a
replacement installs), origin node, received at, bytes. The dataset is
derived from the guest ID and not stored.

### B18. What is to be confirmed on the lab

Every statement of this ADR about FreeBSD's watchdog, shutdown, clocks or
ZFS that neither the repository nor the facts files support. Each is
marked "to be confirmed on the lab" where it is used, and each has a
lab case in the step named.

| # | Statement | Used in | Lab test | Step |
|---|---|---|---|---|
| L1 | `LOCAL_PEERCRED` on a connected client socket returns the listening process's credentials | B1 | A throwaway client on a lab VM printing the server's UID of `cluster.sock` (read-only) | 9c-1 |
| L2 | Which clock Go's monotonic time uses on FreeBSD, and whether it advances while Proxmox pauses the VM | B1, B5 | `qm suspend`/`qm resume` of star on garrett for 20 s, a throwaway program printing wall and monotonic time each second | 9c-2 |
| L3 | The `watchdog(4)` ioctl and the timeout's form (powers of two of nanoseconds; 2^34 ns ≈ 17.2 s) | B3 (W), B5 | Read `/usr/include/sys/watchdog.h` (read-only); arm and disarm once | 9c-2 |
| L4 | `ichwd(4)` attaches to q35's built-in TCO timer; or which Proxmox watchdog device has a FreeBSD driver | B5, C4 | `kldload ichwd` on star, `dmesg`, `/dev/fido`; else a Proxmox `watchdog:` device on star | 9c-2 |
| L5 | An unpatted watchdog resets the Proxmox VM | B3 (K2), B5, B16.1 | Arm on star, stop patting, observe the reset | 9c-2 |
| L6 | The timer stays armed when the process that armed it exits or is killed | B5, B16.1 | Arm from a throwaway program, `kill -9` it, observe the reset | 9c-2 |
| L7 | The attached driver's timeout range (W between 12 and 20 s) | B3 | The driver's sysctls and manual page after L4 | 9c-2 |
| L8 | Whether a virtual watchdog counts while the VM is paused | B5 (frozen host) | With L2's pause, armed | 9c-2 |
| L9 | Two lab hosts' monotonic clock rates differ by at most 1000 ppm under `ntpd` | B3 (ε), B16.1 | Two throwaway programs exchanging monotonic readings for an hour | 9c-1 |
| L10 | A full `zfs send` of a clone's snapshot is receivable on a host without the origin, as a dataset without an origin | A4, B7.4 | A jail on langrishe (a clone of its template) sent into star's replica subtree; `zfs get origin` | 9a-2 |
| L11 | The `zfs receive -o`/`-x` forms ZFS 2.4.2 accepts for B7.3's properties, and which properties a plain send carries | B7.3 | `zfs get -s received all` on a received replica | 9a-2 |
| L12 | An interrupted `zfs receive` (without `-s`) leaves no partial dataset | B8 | Kill a send mid-stream; `zfs list` on the target | 9a-2 |
| L13 | `zfs hold` and `release` on the lab pools; a held snapshot refuses `destroy` | B7.4 | On a replication snapshot | 9a-2 |
| L14 | `zfs receive` without `-F` changes no dataset but the one it receives into, and fails on a diverged replica | B7.3, B16.2 | Change a replica by hand, send an increment | 9a-2 |
| L15 | `zfs rename` within a pool is atomic across a crash | B11, B16.3 | Power off a lab VM during a rename loop (needs the power-off approval) or accept from ZFS's design | 9b-1 (or 9c-3 with the power-off) |
| L16 | How long `jail -R` takes, including a jail with a process in an uninterruptible wait | B4, K1 | A test jail with a process blocked on a FIFO or a stopped NFS mount | 9c-1 |
| L17 | Throughput of the relay path (agent → API → 8445 → API → agent) for a stream of gigabytes | B8 | A replication of a test VM's disk, timed | 9a-2 |
| L18 | What a host shutdown does to runners, bhyve and jails with Skep's rc order, and the effect of an armed watchdog during it (probe facts N4, N5) | B5, C5 | A reboot of a lab VM with an HA test guest running | 9c-3 |
| L19 | Raft's leader change under guest load stays within E = 10 s (probe facts N11) | B3 (K5), B14 | Leader kills under a time-bounded guest load | 9c-3 |

### B19. What an older build does with each new thing

"0.2" means any build before 9a-1; "level 1" means a cluster that has not
been raised.

| New thing | A 0.2 build | A 0.3 build in a level-1 cluster |
|---|---|---|
| Level-2 entry types | Never sees one: the raise to 2 is refused while it is a member (`features` answers 1 or is unknown, `service/featurelevel.go:95-110`); if its log somehow holds one, its state machine stops (ADR 0013 B5's backstop) | Writes none: `MayWrite` refuses (409 "raise it first"); every level-2 route answers `409` with the code of its section and reason `level` |
| Snapshot format 10 | Refuses to restore it (a snapshot above its level, ADR 0013 amendment 13 section 2) | Writes format 9 or below |
| `join-levels` | Its transport refuses it as `forbidden`; a 0.3 joiner falls back to `join` (B10) | Answers it |
| A 0.2 host joining | – | Accepted at level 1; refused at level 2 with B10's text |
| `lease-renew`, `lease-confirm`, `stand-down` | `forbidden` (unknown operation) | Not sent below level 2 |
| `lease` socket operation | Not present; a 0.3 agent with a 0.2 `skep-cluster` (a half-done upgrade) holds no lease, so no HA guest starts on that node, and HA guests there stop at the deadline | Answers "no lease, level 1": no HA anywhere |
| Replication stream route | `skep-api` 0.2 does not serve it: the forwarding version table (ADR 0013 B5) answers `503 node_version_mismatch` | Not used below level 2 |
| New public routes | 404 from a 0.2 node; forwarding to a 0.2 owner answers `node_version_mismatch` | 409 with reason `level` |
| New permissions | A 0.2 `skep-api` does not know them; the admin's `*` covers them on 0.3 | Present, unused |
| `agent.db` migrations | Going back to a 0.2 package after the 0.3 migrations: the 0.2 agent refuses to run against the newer schema (`internal/database/migrate.go:90-92`); going back needs the `agent.db` backup the upgrade made, as today (`docs/installation/upgrading.md`, "Going back") | Applied at upgrade; no data until used |
| `agent.json` keys | A 0.2 agent **refuses to start** with a key it does not know (the config file is decoded with `DisallowUnknownFields`, `internal/config/config.go:387-391`): the new keys must be removed before going back to a 0.2 package; the upgrade never writes them, the operator does | Read |
| Cluster backups (`skep-cluster db backup`) | A 0.2 restore of a level-2 backup refuses it (its level is above the build's) | – |
| Guest backup files | – (0.2 has none) | Format 1; a later format is refused by a 0.3 restore with "this backup's format N is newer than this build reads (1)" |

**Mixed builds during the 0.3 upgrade:** every member upgraded to 0.3 at
level 1 first (nothing new is written), then the level raised by hand
(A16). Within 9a–9c's development, each step adds its types to level 2,
and the lab cluster's members are upgraded together before a raise; the
level-2 table is fixed at the 0.3 release.

### B20. The steps

**Amended (amendments 12 and 13):** 9c-1 is three steps: 9c-1a (the lease),
9c-1b1 (HA on and off, the start rule, the finding) and 9c-1b2 (the hard
stops and the fence, `ha_lease`, the upgrade's refusal, the host's shutdown).

Each step is one PR, CI green, lab-checked, merged before the next (A2),
of the size of M8's steps. "Leaves refused" says what a step's build
still refuses. "Approvals" names what today's rules (CLAUDE.md) do not
give and the step's lab prompt must ask for.

| Step | Adds | Leaves refused | Lab cases (one line) | Approvals beyond today's rules |
|---|---|---|---|---|
| **9a-1** Level 2 groundwork | Feature level 2 in the level table (with `guest.replication` and `guest.replica_ready`), snapshot format 10, `join-levels` and the level-2 join refusal (B10), backlog line 39's health, `up_to_date` (B14), the two permissions, the reserved actors `ha`, `replication`, `backup` (**Amended (amendment 1):** Skep's own actors `skep:ha`, `skep:replication`, `skep:backup`; no username is reserved) | Every level-2 route (409 `level` or not served) | Raise the lab cluster to 2; a member left and joined again at level 2; a 0.2 host refused at level 2, a 0.3 host into a 0.2-led cluster through the fallback; `up_to_date` false after a restart until the first commit. **Amended (amendment 1):** the branch's lab check raises nothing (a rolling upgrade, `up_to_date` after restarts, a leave and join at level 1); the raise, the join at level 2 and both 0.2 cases run on the merged build | **The raise of the lab cluster to level 2** (irreversible on that cluster); **a 0.2 package on one lab VM** for the refusal case (a package install); blazanov untouched |
| **9a-2** Replication | The agent's send, receive, rename, hold and prune with the replica subtree's confinement and B7.3's properties; replica records and migration; `guest.replicate`; the receive route and the B8 relay on 8445; the scheduler; `GET/PUT …/replication`, `GET /replicas`; `skepctl … replication`; health `replication`; B7.6's MAC check at first copy | Moves, HA, backups, activation (a replica cannot become a guest yet) | A jail langrishe → star; a jail star → smith (`zroot` → `tank`); a test VM smith → langrishe; increments; a broken chain re-seeded; a killed stream leaves nothing; L10–L14, L17 | **Test guests** (jails from the existing templates, a test VM) on smith, langrishe and star |
| **9a-3** Backup | The file format, writer and reader; B12.2's directory checks; by hand; restore as new and over the original; daily job with keep N (`guest.backup_job`); Skep's state copied; routes and `skepctl backup`; health `backup` | NFS is not lab-tested | A backup of a jail and a VM by hand; restore of each as new on another member and over the original; keep 2 over three days compressed into three runs; a directory owned by another user refused; a corrupted file refused | **A backup directory on each lab VM** (root-owned, under `/var`); test guests |
| **9a-4** Web for 9a | `/backups`; replication and backup on the guest pages | – | `web/lab/run.sh` cases for the two pages | Test guests (as 9a-2) |
| **9b-1** Planned move | `guest.moving`, `guest.owner` (`move`), `guest.activated`; `guest.leave`, `guest.activate`, `guest.to_replica`; the start sweeps; reconciliation's rules; `POST …/move`; `skepctl … move`; the move on the guest pages | HA (`PUT …/ha` 409); failover; set-aside | A jail and a VM moved both ways, running and stopped; the agent or `skep-api` killed between each pair of steps of B11.2 (a time-bounded kill loop); a move refused without quorum (pf) | Test guests; **pf** (the partition-test rule, the prompt says so) |
| **9c-1** Leases and the start rule | `lease-renew`, `lease-confirm` (B2), the `lease` socket operation and the agent's client with the peer check; the `ha` flag, `guest.ha` with A8's checks; the agent's start rule (A12), hard stop (`KillBhyve`, `HardRemoveJail`), clock-jump rule; `ha_lease`; `GET/PUT …/ha` | Failover (nobody starts a fenced node's guests); HA only with `ha.allow_without_watchdog` until 9c-2 | Each node cut off in turn (pf): its HA test guests stop by the deadline, non-HA ones keep running; the leader's `skep_cluster` killed: no healthy node stops its guests (K5); a stuck agent (`SIGSTOP`) without watchdog: guests keep running (the exception's cost, shown); L1, L9, L16 | Test guests; pf; **the A10 exception set in agent.json on the lab VMs** (a temporary edit, restored; answered, C4 (c)) |
| **9c-2** Watchdog | `/dev/fido` arm, pat, disarm; the `watchdogd` refusal; `ha_watchdog`; eligibility (A10) | Failover | L2–L8; a stuck agent with an HA guest running resets star within W − S after the deadline | **A watchdog driver on star**: first `kldload ichwd`, falling back to a Proxmox `watchdog:` device on star through garrett, each with its own approval in the step's prompt (answered, C4 (a) then (b)); **an armed watchdog on star**; **resets of star** (each a reboot); smith and langrishe only if Andy adds a device (A19). If neither (a) nor (b) works, that goes back to Andy before 9c-3 is built (C4) |
| **9c-3** Failover, return, boot (**not merged until L5 and L6 have passed** on a lab host, answered, C4) | Fence times on the leader, `guest.owner` (`failover`), activation and start as `ha` on the target, `ha_stranded`, set-aside and discard (A13), boot start (A14), the returning node's rules; `/ha` page | Recover's pause (9c-4) | star powered off with an HA test guest: started on its target within about two minutes; star back: copy set aside, named, discarded, then replica target; a leader's loss during a failover; a stranded guest (target down); a host reboot: HA guest started after quorum and lease; L15, L18, L19 (Raft timings under load) | **A power-off of star through garrett**; **a reboot of a lab VM** (A14, L18); a time-bounded guest load; the watchdog on star (as 9c-2); pf |
| **9c-4** Recover and HA | `ha_paused` in the recover and restore transforms, `ha.resume` with its confirmation, `stand-down` (B13); `ha_paused` health; resume on `/ha` and in `skepctl` | – | 8g-2's C6 with HA test guests: recover smith alone, langrishe and star started on their old state reach smith and stand down, their HA guests stop; no failover until the resume; resume refused without every confirmation | pf; service stops and starts on the lab VMs as in 8g-2; test guests |

Every lab prompt also keeps CLAUDE.md's standing rules (the VMs' state
checked first, `virtual_interrupt_delivery` 0 at the start and the end,
no `hearst`, blazanov untouched by A19).

**Approvals (answered, C12):** the approvals in the last column are
given per step in that step's prompt, never once for all. A bridge on
the lab hosts is Andy's to add; until then the lab's HA guests have no
NIC, and A8's bridge-name check is covered by unit tests.

---

## Part C — Answers (Andy, 2026-12-07)

These were the design's open points. Each keeps its options, what each
costs, and the review chat's recommendation as they were put to Andy; he
answered all fourteen on 2026-12-07 with "yes to all" to the review
chat's recommendations, and accepted the ADR by sending the prompt of the
run that recorded them. Points 2, 4, 5 and 6 touched Part A's decisions
or rested on facts the design could not settle; no answer changes a
decision of Part A. Each answer names the sections it changed, which are
marked "(answered, C<n>)" there.

**C1. The stream's path (B8).**
- (a) **Relay through `skep-api`** on 8445, as the console. Cost: an
  unprivileged `skep-api` handles guest disk contents in transit, and a
  compromised one can corrupt a replica unseen (B15). Keeps ADR 0004's
  rule (the agent listens on a Unix socket only) and A3.
- (b) **Root to root between agents**, a new agent listener with its own
  pinned keys. Cost: breaks ADR 0004's rule; a network listener in a root
  process; a third key per node and its pin distribution.
- (c) **Relay with end-to-end encryption between the agents** (a key per
  agent, its pin published in the replicated state by root at init).
  Cost: a new key and pin type, rotation, and the code; protects contents
  from `skep-api` in transit (not from root on either end).
- Recommendation: (a) for 0.3: a compromised `skep-api` already reads
  and changes guest data through ordinary operations as any user (ADR
  0013 B2, amendments 8–10). (c) as hardening in the backlog.
- **Answer (Andy, 2026-12-07): (a)**, the relay through `skep-api` on
  8445, with the risk stated: an unprivileged `skep-api` handles guest
  disk contents in transit, and a compromised one can corrupt a replica
  unseen. (c) goes to the backlog (`docs/backlog.md`). Changed: B8, B15.

**C2. How a leader confirms its leadership for a grant (B2; the brief
corrected).** The brief assumed `raft.VerifyLeader`; the library's
source shows a deposed leader can pass it after a newer leader's
election (design facts 2.5).
- (a) **Skep's confirmation round** (`lease-confirm`, B2). Cost: a new
  peer operation and about one or two rounds of one RPC per voter per 5 s;
  safety argued from the library's term rules without timing.
- (b) **`VerifyLeader` and a longer wait:** a new leader assumes L + D.
  D is not bounded with pipelining (design facts 2.3), so Skep's transport
  would have to refuse pipelining (D = 10 s, the RPC timeout). Cost:
  replication without pipelining; a fence 10 s later after every leader
  change (failover after a leader's loss ≤ X + 119 s); safety resting on
  a library timeout.
- (c) **Grants in the log.** Cost: with R = 5 s, about 52000 entries a
  day in a three-node cluster, each in every node's cluster audit (ADR
  0013 B10); or a low rate with a long lease, which misses A11's minute.
- Recommendation: (a). No decision of Part A changes.
- **Answer (Andy, 2026-12-07): (a)**, Skep's own round, `lease-confirm`.
  Changed: Summary, B2.

**C3. Whether user snapshots travel (B7.4, B11).**
- (a) **Never:** replication sends only replication snapshots (`-i`);
  after a failover the guest has no snapshots on its new node; a move is
  refused while the guest has user snapshots unless the operator asks for
  them to be discarded with the old copy. Cost: snapshots do not survive a
  move or failover. Simple and plain.
- (b) **Those taken since the last copy** (`-I`): snapshots newer than
  the replica's base travel; older ones never. Cost: a partial set that
  is hard to explain; snapshot rows in the replica record; clones of
  snapshots on the target.
- (c) **All:** a full re-seed whenever the set changes. Cost: full
  streams of every guest with snapshots.
- Recommendation: (a) for 0.3. (The brief proposed "no" for replication
  and "yes" for a move; a move can carry only the snapshots newer than the
  replica's base without a full send, which is (b)'s partial set.)
- **Answer (Andy, 2026-12-07): (a)**, they never travel. A move is
  refused while the guest has user snapshots unless the operator asks for
  them to be discarded; after a failover the guest has none on its new
  node (they are in the set-aside copy until it is discarded). Changed:
  B7.4, B7.6, B11.2, "What 0.3 will not have".

**C4. The watchdog facts still to be confirmed, and the device on star
(A10, A19).** Nothing about `watchdog(4)` is in the repository (design
facts 4): the ioctl, the timeout's form, whether `ichwd` attaches on a
q35 machine, whether an unpatted watchdog resets a Proxmox VM, whether
the timer survives the arming process (L3–L8).
- (a) **`kldload ichwd` on star** (q35's built-in TCO timer), if it
  attaches. Cost: a module load (approval); for real use a `loader.conf`
  line (Andy).
- (b) **A Proxmox `watchdog:` device on star** through garrett. Cost: a
  Proxmox change (approval) and a FreeBSD driver for that device, not
  confirmed.
- (c) **A10's exception on the lab** for 9c-1 only, until (a) or (b)
  works. Cost: 9c-1's lab shows the unsafe case only.
- Recommendation: (c) for 9c-1, then (a), falling back to (b), in 9c-2.
  Also put to Andy: A10 says "a working watchdog"; Skep can check only
  that the driver accepts an arm, not that it resets the host without
  resetting it. The design takes "working" to mean "armed successfully,
  no `watchdogd`, and the operator has tested the reset once per host
  model" (B5). If the reset (L5) or the survival of the timer (L6) fails
  on the lab, B16.1 does not hold with the watchdog alone, and 9c-3 must
  not merge until it does.
- **Answer (Andy, 2026-12-07): (c)**, the A10 exception for step 9c-1,
  **then (a)** `kldload ichwd` on star, **falling back to (b)** a Proxmox
  watchdog device, in step 9c-2, each with its own approval in that
  step's prompt. "Working" means what B5 says (armed successfully, no
  `watchdogd`, the reset tested once per host model by the operator).
  **The gate stands: step 9c-3 is not merged until an unpatted watchdog
  has reset a lab host (L5) and the timer has survived the arming process
  (L6). If neither (a) nor (b) can be made to work on the lab, that goes
  back to Andy before 9c-3 is built.** Changed: A10 (a note), B5, B16.1,
  B18, B20.

**C5. Agent restarts and host shutdown with HA guests running (B5).** An
armed watchdog is not patted while the agent is down.
- **Upgrade** (`skep-setup upgrade` restarts the agent): (a) the upgrade
  refuses while HA guests run on the node ("move or stop them first");
  cost: an HA node's upgrade needs its HA guests moved first, which 9b
  provides. (b) Allow it, relying on the agent being back within W; cost:
  a slow restart resets the host (safe, abrupt).
- **Host shutdown:** (a) the agent, at its stop, stops its HA guests
  gracefully (without changing `meant_to_run`, so A14 starts them after
  the boot), then disarms; cost: the shutdown waits for the guests'
  graceful stop within its timeouts (`rcshutdown_timeout` 90 s,
  `kern.init_shutdown_timeout` 120 s, lab facts S). (b) The agent leaves
  the watchdog armed; cost: a reset during a slow shutdown. What FreeBSD's
  shutdown does to bhyve and jails with Skep's rc order is to be confirmed
  on the lab (L18).
- Recommendation: (a) and (a). This touches A10 ("a stuck agent means a
  host reset"): a **stopped** agent is treated by these rules, not by a
  reset.
- **Answer (Andy, 2026-12-07): (a) and (a).** `skep-setup upgrade`
  refuses while HA guests run on the node; at a host shutdown the agent
  stops its HA guests gracefully without changing `meant_to_run`, then
  disarms. **And a backlog row (review fix F4):** a node-level "HA
  suspended for an upgrade", so that an HA node can be upgraded without
  stopping or moving its guests. Changed: A10 (a note), B4 (review fix
  F3's bullet), B5, B18 (L18), Consequences.

**C6. `stand-down` and Andy's decision 3 of 2026-12-03 (B13).** A15
requires that "a dropped host that hears from a kept member stops its
cluster service and its HA guests". The existing removed notice cannot
do it in the dropped-majority case: it carries no epoch and is believed
only when no node accepts the key (design facts 7).
- (a) **`stand-down`** with the sender's epoch, acted on when the epoch
  is higher and the receiver is not kept. Cost: **decision 3 changes**
  for this one message (the epoch is checked on the wire, kept to
  dropped, only to stop); a compromised member can stand a healthy member
  down with an invented epoch (within B2's trust domain).
- (b) **Keep decision 3:** no epoch on the wire. Cost: A15's sentence
  cannot be carried out; dropped hosts that reach the kept side keep
  their old cluster running, and only the pause and the procedure protect.
- Recommendation: (a). Put to Andy because it changes his decision 3.
- **Answer (Andy, 2026-12-07): (a).** Andy's decision 3 of 2026-12-03 is
  changed for this one message: the epoch is checked on the wire, kept to
  dropped, only to stop. ADR 0013 records it with one sentence at
  decision 3 (review fix F5). Changed: B13, Consequences;
  `0013-clustering.md` (one sentence).

**C7. The numbers (B3).** The brief's R = 10 s, L = 30 s, M = 30 s become
R = 5 s, L = 35 s, M = 25 s, so that a leader change of up to 10 s does
not stop a healthy node's HA guests (K5) while L + M stays a minute (A11).
Options: (a) as proposed; (b) the brief's numbers, accepting that a leader
change longer than about 3 s stops HA guests on healthy nodes; (c) longer
L and M, beyond "about a minute". Recommendation: (a); revisit after L19
(Raft timings under load) in 9c-3.
- **Answer (Andy, 2026-12-07): (a)**, R 5 s, L 35 s, M 25 s; revisit
  after L19. Changed: B3, B14.

**C8. One target per guest (A4, B6).** The brief's "first eligible in the
guest's order" assumed several eligible members; A4 names one target, so
the failover goes to it or the guest is stranded. Options: (a) one target
in 0.3, as A4; (b) several targets (several replicas per guest). Cost of
(b): streams and storage multiplied, an order to choose from.
Recommendation: (a); several targets in the backlog.
- **Answer (Andy, 2026-12-07): (a)**, one target per guest in 0.3;
  several targets in the backlog. Changed: B6.

**C9. A stop without quorum and `meant_to_run` (B4).** A12 lets a node
without quorum stop an HA guest, but the stop cannot be replicated until
quorum returns; if the node is fenced first, the guest is started
elsewhere. Options: (a) accept and document, recommended; (b) refuse
stops of HA guests without quorum, which contradicts A12. No change to
A12 proposed.
- **Answer (Andy, 2026-12-07): (a)**, a stop without quorum can be
  overridden by a failover; accepted and documented. Changed: A12 (a
  note), B4, Consequences.

**C10. MAC addresses across the cluster (B7.6).** Options: (a) the
target refuses a replica whose MAC clashes with one of its guests at the
first copy, and an activation re-checks (recommended for 0.3); (b) a
cluster-wide MAC registry in the replicated state (a new field per
guest). Cost of (b): a new entry version for every guest create.
- **Answer (Andy, 2026-12-07): (a)**, the target checks MAC clashes at
  the first copy and at activation; a cluster-wide registry is backlog.
  Changed: B7.6.

**C11. Media attached to a replicated VM (B7.6).** Options: (a) dropped at
activation and audited (recommended); (b) replication refused while media
is attached. Cost of (b): an install medium blocks HA until detached.
- **Answer (Andy, 2026-12-07): (a)**, media attached to a replicated VM
  is dropped at activation and audited. Changed: B7.6.

**C12. Lab approvals.** B20 lists, per step, the approvals today's rules
do not give: the raise of the lab cluster to level 2, a 0.2 package on a
lab VM, test guests, backup directories, the A10 exception in agent.json,
pf, a watchdog driver or device on star, an armed watchdog and resets of
star, a power-off of star through garrett, a reboot of a lab VM, a guest
load. **A bridge on the lab hosts** is needed for A8's bridge-name check
with guests that have NICs; until then the lab's HA guests have no NIC and
the check is covered by unit tests. Recommendation: one approval list per
step's prompt, as A19 says.
- **Answer (Andy, 2026-12-07):** lab approvals are given per step in
  that step's prompt. A bridge on the lab hosts is Andy's to add; until
  then the lab's HA guests have no NIC. Changed: B20.

**C13. The frozen host (B5).** A host frozen and thawed runs its HA guests
again for up to about Q + 5 s ≈ 6 s before the agent stops them, and if
the others started them meanwhile both run. Options: (a) accept and
document (recommended for 0.3; the case needs a hypervisor pause of the
host); (b) shorten Q and the stop (milliseconds are not reachable with a
force power-off of 5 s). L2 and L8 measure it.
- **Answer (Andy, 2026-12-07): (a)**, accepted and documented. Changed:
  B5, Consequences.

**C14. The refinement of A17 (B1).** The brief refined A17's "one direct
channel between `skep-cluster` and its own node's agent" to: the agent
asks `skep-cluster` (its existing Unix socket, root admitted by peer
credentials), and nothing calls the agent for the lease. It was put to
Andy in A17 as a refinement to confirm, not with options; the accepted
risk is A17's, unchanged.
- **Answer (Andy, 2026-12-07):** the refinement is confirmed: the
  agent asks `skep-cluster`; nothing calls the agent for the lease.
  Changed: Part A's introduction, A17, B1.

### What 0.3 will not have

- Live migration; shared storage.
- Power fencing (IPMI, Proxmox's API, PDUs); a witness; two-node HA.
- More than one replication target per guest; replication of guests in a
  directory pool or under an encrypted dataset; replication of a VM whose
  disks are in more than one ZFS pool (a replica lives in one pool on the
  target, B7.2; amendment 2, review fix F5).
- User snapshots carried by replication or a move (answered, C3).
- Automatic move back after a failover; automatic discard of a set-aside
  copy.
- A plain "start at boot" flag for guests not under HA; restart of a
  guest that failed or crashed.
- A backup server, incremental backups, encryption of backups by Skep,
  deletion of backups through the API, resumable streams.
- Settings for the lease, margin, watchdog or renewal times.
- Cluster-wide MAC uniqueness beyond the target's check.
- Protection of replica streams from a compromised `skep-api`.
- Fencing of dropped hosts that never reach a kept member.

## Consequences

- Skep can restart a lost node's guests elsewhere, losing at most one
  replication interval's writes, and says so in its interface and
  documentation.
- For the first time a Skep process starts guests without a user's
  request (actor `ha`), and the agent stops guests on its own (the fence).
  Both are audited.
- The agent learns one thing from the cluster besides maintenance: its
  lease, from `skep-cluster` directly (A17), never from `skep-api`.
- A host with HA guests depends on a watchdog that Skep cannot test
  without resetting the host.
- A node whose `skep_cluster` is stopped, or has crashed, for longer than
  L − S (25 s) hard-stops its running HA guests, and after its fence time
  they are started on their targets from the last copy: stopping
  `skep_cluster` on such a node is a failover with data loss, not a
  pause. The documentation and the health check `ha_lease` say so;
  `skep-setup upgrade` refuses while HA guests run on the node (C5)
  (review fix F3).
- Operators must keep bridge names consistent across members for HA
  guests with NICs, and must copy backup files to the member where they
  restore.
- Andy's decision 3 of 2026-12-03 changes for one message, `stand-down`,
  kept to dropped, only to stop (answered, C6); ADR 0013 says so.
- A compromised `skep-api` can read and corrupt replica streams in
  transit (answered, C1); stream encryption between the agents is in the
  backlog.
- Accepted and documented limits: an operator's stop without quorum can
  be overridden by a failover (C9); a frozen and thawed host can run its
  HA guests beside their new copies for about 6 s (C13); one target per
  guest (C8); user snapshots do not survive a move or a failover (C3).
- An HA node is upgraded only after its HA guests are moved or stopped
  (C5); a node-level suspension is in the backlog.

## Amendment 1 (2026-12-07, Accepted)

Written with the build of step 9a-1, from the step's sixteen fixed
decisions (Andy, 2026-12-07, by sending its prompt). The review chat read
the build; its fixes F1 (a removal clears the replication settings that
target the removed node), F2 (Skep's own actors take a form no username can
have, so no username is reserved) and F3 (the join fallback's text) are
worked in below and marked "review fix F<n>". Andy accepted the amendment
on 2026-12-07 by sending the prompt of the merge run. The facts it rests on
are in [0014-evidence/9a1-facts-20261207.md](0014-evidence/9a1-facts-20261207.md).
The passages it changes are marked "Amended (amendment 1)".

### 1. What step 9a-1 builds

- **Feature level 2** = level 1 plus `guest.replication` version 1 and
  `guest.replica_ready` version 1, each with B9's data and apply rule; level
  1's table does not change; this build's highest level is 2. The writer's
  node in B9's rules is the entry's origin (as for a passed guest entry).
  Refusals: a guest that does not exist, a target that is the owner or not a
  member in state `member`, an interval below 60 s, an interval with
  replication off (`invalid`); a writer that does not own the guest
  (`not_owner`); a `replica_ready` not written by the guest's current
  target, a ready replica without a base, a `missing_bridges` that is not a
  list of at most 64 distinct interface names (`invalid`). "Not moving"
  holds by construction until moves exist (9b). A change of target, off
  included, drops the old target's `replica_ready`. A guest that leaves the
  inventory takes its settings with it (by `guest.remove`, and with its
  owner's `member.removed`). **The removal of a member clears every
  replication setting whose target it is (review fix F1):** where
  `member.removed` is applied, each such guest's `replication` is cleared
  with the removed node's `replica_ready`; the guest stays, and so does a
  setting that points at another member. B9's rule that the target is a
  member therefore holds after a removal too. At level 1 no setting exists,
  so a level-1 log applies byte for byte as before (the scripted level-1
  session and the recorded logs still compare identical).
- **Nothing writes the two entries** in this step: no socket operation,
  route or command produces them; they exist in the table, in apply, in the
  state, in the snapshot and in tests. Every later level-2 route is not
  served yet.
- **Snapshot format 10**, written only at level 2 or above, with
  `guest_settings` (per guest, `replication` and `replica_ready` per target,
  each only when set). Below level 2 every snapshot is written as before
  (formats up to 8 at level 1). The development rule is B9's amended
  paragraph.
- **`join-levels`**, B10's table as designed: the join call's body plus
  `max_feature_level`, the join's answer, open to pending and joining keys.
  The joining host falls back to `join` only on `forbidden`; since
  `forbidden` is also the answer to a key that may not call the operation,
  the attempt line and the log line say "join-levels was refused as
  forbidden (a build before feature level 2 does not know it, or this key
  may not call it): the join call is tried" (review fix F3; behaviour
  unchanged). At level 2 the
  leader refuses the old `join` ("this cluster is at feature level 2; a host
  must run 0.3 or later to join it: upgrade it; nothing was written") and a
  `join-levels` below the cluster's level ("this host's build knows feature
  levels up to N; the cluster is at M: upgrade it; nothing was written").
  This replaces ADR 0013 amendment 13's stopgap (no join above level 1).
  The leader logs one line per join it accepts or refuses, naming the
  operation and, for `join-levels`, the level; `member.join` does not change.
- **A refused snapshot is visible:** above the build's levels the restore
  stops the state machine, shown by the `state_machine` check and by
  `skep-cluster status`, with both levels (B10, amended).
- **`up_to_date`** (B14) needs a commit index above 0: on a follower one a
  leader sent, on a leader one of its own term (which commits every earlier
  entry, the barrier's guarantee). The status prints "waiting for the
  leader's commit index" in that span.
- **Permissions** `ha:manage` and `backup:manage` (B17.5), held by `admin`
  through `*`; nothing checks them yet.
- **Skep's own actors** `skep:ha`, `skep:replication`, `skep:backup`
  (review fix F2): constants beside `system` in the agent's audit package
  (and `skep:ha` in the cluster's, so HA has one name in all three audits).
  In the agent's audit and in `skep-api`'s access log a user and Skep itself
  are read by `actor_name` (the web audit page, `skepctl`, a task's
  `actor`), so an actor named as a user could be mistaken for Skep. A
  username never holds `:` (`^[a-z][a-z0-9._-]{0,31}$`), and every place
  that carries an actor name accepts it (the agent's headers, the tasks'
  and both audits' columns, the cluster entry, the readers; facts section
  11). So **no username is reserved for them**: users named `ha`,
  `replication` or `backup` are created as any other, and only `system`
  stays reserved, as before. Where Part B writes the actor `ha`,
  `replication` or `backup`, it means these names. Nothing writes them yet.

### 2. What an operator sees

A level 2 exists. It can be raised once every member runs this build (the
raise asks every member, as for any level); raising it changes nothing an
operator can use yet; it cannot be undone. A host must run this build or a
later one to join a level-2 cluster. At level 1 nothing changes: a 0.2 host
joins as before (the old `join`), this build joins a 0.2-led cluster through
the fallback, and every member can go back to 0.2 by package while no raise
was written.

### 3. Not built

The writers of the two entries (9a-2), every other level-2 type (B17.2),
every level-2 route, the replication itself, the lab raise of a cluster to
level 2, and the two 0.2 cases on the lab (a 0.2 host refused at level 2, a
0.3 host into a 0.2-led cluster): these wait for the merge of this step.
A node whose **only** snapshots on disk are above its level does not start
(the library cannot restore any); that shows in the service's start error,
not in health.

## Amendment 2 (2026-12-07, Accepted)

**Status: Accepted** (Andy, 2026-12-08, by sending the prompt of the step
9a-2a fix and merge run). Written with the build of step 9a-2a,
replication's agent half, from Andy's six decisions of 2026-12-07 and the
step's fixed decisions (Andy, 2026-12-07, by sending its prompt), then
reviewed: the review chat's fixes F1 to F5 are worked in (section 6) and
marked "review fix F<n>" where they change a passage; fix G1, from the
review of the fix round (Andy, 2026-12-08, by sending the prompt of the
finish run), is worked in the same way and marked "review fix G1". The build run's
eleven decisions for review are accepted as built, the first as changed
by F5, and so are its deviations, the size (3,180 non-test Go lines
against 2,200) included (review decision F6). The facts it rests on are in
[0014-evidence/9a2a-facts-20261207.md](0014-evidence/9a2a-facts-20261207.md)
(part 1, the code; part 2, the lab's ZFS answers; part 3, the review's
facts R1 to R7; part 4, what a `zfs send -R` stream does to a receive;
part 5, facts T1 to T4 and an increment onto a dataset changed since its
newest snapshot).
The passages it changes are marked "Amended (amendment 2)".

### 1. Andy's decisions of 2026-12-07

1. 9a-2 is built in two steps: 9a-2a (the agents' half, this amendment)
   and 9a-2b (`skep-api` and the cluster).
2. L10 to L14 are confirmed on the lab before any product code (done:
   section 4).
3. A rollback of a replicated guest is allowed; it destroys the newer
   replication snapshots, and the next run is a full copy.
4. A "replicate now" action exists (9a-2b).
5. A stopped guest is replicated like a running one; there is no bandwidth
   limit; a full copy after a broken chain needs room for two copies on the
   target.
6. The lab uses its own test guests (`repl-j1`, `repl-j2` from `lab-tpl`).

### 2. What step 9a-2a builds

- **The piped runner** (`hostops.StreamRunner`): one command whose
  standard output is copied to a writer, or whose standard input is read
  from a reader; an absolute path, no shell, the same environment as every
  command, the first line of standard error in the failure, no time limit
  of its own, killed and waited for on cancel. `Run` and its callers do not
  change.
- **Names:** `ReplicaParent` (`<pool>/<root>/replica`, created with
  `canmount=off` and `mountpoint=none`, review fix F1) and `ReplicaDataset` (`<id>`, `<id>.next`, `<id>.old`),
  built from a valid guest ID only; `skep-repl-<n>` and its parser;
  `IsReplicationSnapshot` (the name form, `skep:replication` naming the
  guest, and no `skep:snapshot_id`). The dataset listing gained `guid`,
  `userrefs`, `skep:replication` and `skep:replica_of`.
- **`guest.replicate`** (resource `replication/<guest-id>`, so a start or
  a stop of the guest is never held up): B7.1's refusals, the replication
  snapshot (`n` = the largest of the owner's numbers and the named base's,
  plus one), an increment only from a base equal to an owner snapshot,
  the definition read after the snapshot and compared with the datasets
  (a disk added or removed in between fails the run with
  `replication_failed`, reason `guest_changed`, before it waits for a
  stream; review fix F3), `zfs send -nP` sizes, a 60 s wait for the
  stream, then B8's message
  order (section 3) and one of three outcomes: (a) accepted with the new
  base, the new snapshot held and every other replication snapshot
  released and destroyed; (b) a refusal, or an end before the sender's
  last message, the new snapshot destroyed and the old base kept with its
  hold; (c) an end after the last message without a verdict, both kept and
  held, `outcome_unknown` (the sender waits up to 5 minutes for the
  verdict after its last message, review fix F2; the next run's named base decides, and its
  outcome (a) removes the rest). An agent restart is (c) or (b) by where it
  fell; no run leaves a snapshot that the next accepted run does not
  remove. Cancellable everywhere; a cancel is (b) before the last message
  and (c) after it.
- **The receiver** (`GET /internal/v1/replicas/{id}/receive`): the header
  checks, its refusals, "go"; each dataset checked against its byte count
  and SHA-256 (the last chunk is held back until the check, so a mismatch
  cuts the stream short and ZFS keeps nothing, lab facts Z5) and its new
  snapshot's GUID against the header; after each dataset, and again
  before a copy is accepted, the slot must hold exactly the header's
  datasets (review fix F1, section 6). A full copy goes into `<id>.next`
  and is installed in steps R1 to R5 (record `replacing`; `<id>` →
  `<id>.old`; `.next` → `<id>`; hold and `ready`, then the verdict;
  destroy `.old`; a failure of that destroy is logged and left to the
  sweep, and the receive is audited as accepted, review fix F4), each
  durable before the next, with a sweep at the
  agent's start and before every receive and a crash table in
  `internal/replication/sweep.go` with one test per row. An increment
  goes into `<id>` without `-F` (section 4, L14). A refusal after "go"
  (`checksum`, a wrong GUID, messages out of order) stops the zfs receive
  at once, but is sent only after the sender's messages up to "last" were
  read and dropped: the sender reads nothing while it sends, and a refusal
  sent at once reached it as a stream that ended (found by the race test
  runs; `TestReceiveChecksumMidStream`).
- **`guest.replica.discard`**: ends an open receive, releases the holds,
  destroys `.next`, `.old` and `<id>` (each only when its top's
  `skep:replica_of` names the guest, set locally, and whatever the slot
  holds under it, review fix F1), deletes the record; refused while the
  node holds the guest itself.
- **`replication.pool`** in agent.json (B17.9): default the first pool
  of `storage.pools`; a value not there, or a directory pool, is a start
  error in plain words; without a ZFS pool the agent starts and refuses
  every receive. Skep never writes the key.
- **The guard** (D10): start, stop, restart, force-stop and the console
  never wait for a replication; a delete, a rollback and a disk removal
  end a running one first, as a cancel by their own actor.
- **Replication snapshots hidden** (B7.4 point 3): the inventory lists
  them with their guest as owner (never "a snapshot Skep did not take"),
  and replicas as Skep's; the snapshot lists, the rollback and clone
  choices, the snapshot limit and a removed disk's snapshot check leave
  them out; a rollback destroys the newer ones and names them
  (`replication_snapshots_destroyed`); a delete of a VM, a jail or a disk
  releases their holds first.

### 3. Differences from Part B, and why

| Part B | As built | Why |
|---|---|---|
| B8: the stream goes owner's agent → `skep-api` → 8445 → `skep-api` → target's agent | Each agent serves its end on its socket; in this step the lab driver joins them | The relay is 9a-2b (decision 1); the agents' half does not depend on it |
| B17.7: callers the API account | Root and the API account, the actor the caller's | The lab driver runs as root on the hosts; skep-api will call as the API account |
| B17.7 names only the receive route | Six routes (B17.7, amended) | The task needs a submission route, the source needs its stream, and the records need reading and a discard |
| B7.1's reasons | The agent's: `directory_pool`, `encrypted`, `several_pools` and `no_zfs_disk` (review fix F5), `busy`; the receiver's: `is_owner`, `no_replica_pool`, `base_mismatch`, `mac_in_use` (a full copy), `busy` (one open receive per guest, four per node), `checksum`, `receive_failed`, `invalid` | The other B7.1 reasons are the cluster's (9a-2b); the receiver's come from D12 |
| B17.6: one code | Also `replication_failed` (`not_attached`, `stream_ended`, `outcome_unknown`, `guest_changed`) | A failure after the run started is not a refusal |
| B7.3: forms to be confirmed | Two forms (section 4) | The filesystem properties are refused on a volume (Z6) |
| B7.3: an increment that does not apply fails | A replica dataset with a snapshot after the base is rolled back to it first; GUIDs are checked after each dataset | Z4: ZFS 2.4.2 accepts an increment onto a later empty snapshot and skips a snapshot it has with exit 0 |
| B7.4 point 3: never offered for rollback | A rollback of the guest destroys the newer ones | Andy's decision 3 |
| B7.5: "stale" in status | Not built; each run is told the target's base | Status is 9a-2b |
| B17.12: `replicas` columns | Section 2 and B17.12 (amended) | The steps of a replacement and the three outcomes need the state and the pending copy; the dataset follows from the ID |
| B7.6: the target checks MACs at the first copy | Done for a full copy, against this node's guests only | A cluster-wide registry is in the backlog (C10) |

### 4. The lab's answers (L10 to L14)

From [9a2a-facts part 2](0014-evidence/9a2a-facts-20261207.md), ZFS
2.4.2 on FreeBSD 15.1-p7, smith, langrishe and star:

- **L10 (Z1):** a jail's dataset (a clone of its template) sent in full is
  received without an origin (`origin -`), on another pool name too.
  Confirmed.
- **L11 (Z2, Z6):** a plain send carries no property. A filesystem:
  `zfs receive -u -o canmount=off -o readonly=on -o exec=off -o setuid=off
  -o devices=off -o skep:replica_of=<id> -x mountpoint -x sharenfs -x
  sharesmb <target>`, every property `local`, not mounted. A volume:
  `zfs receive -u -o readonly=on -o volmode=none -o skep:replica_of=<id>
  <target>`, no device node; `volmode=dev` makes it (activation, later).
- **L12 (Z5):** a full or incremental stream cut short leaves nothing and
  no resume token; the whole stream then succeeds.
- **L13 (Z3, Z7):** `zfs hold` makes `destroy` and `destroy -r` fail
  ("it's being held"); `release` lets them; a rename carries holds and
  children; received snapshots keep the sender's GUID.
- **L14 (Z4):** an increment without `-F` into the read-only, never
  mounted copy succeeds and changes no other dataset. **Not as expected:**
  it was also accepted with a later snapshot taken by hand on the copy
  (with no change in it), and a stream of a snapshot the copy has is
  skipped with exit 0. Neither contradicts D14; whether a replica whose
  data differs refuses an increment was not shown (no allowed step makes a
  copy writable). Backlog.
- **A stream the caller chose (fix round, part 4 of the facts, star,
  2026-12-08):** ZFS does not refuse a `zfs send -R` stream given to a
  receive with B7.3's options. It makes the descendants the stream
  carries; `-x mountpoint` and the `-o` values reach them (their own
  `mountpoint`, `exec`, `setuid` are not applied; they inherit from the
  top), but `canmount` does not inherit, so a descendant keeps its
  received `canmount=on`. Below a parent with `mountpoint=none`, every
  dataset has `mountpoint none`. An `-R -i` increment without `-F` is
  accepted and adds a new descendant. So F1's checks, not ZFS, keep such
  datasets out of a replica, and the parent's `mountpoint=none` keeps
  any of them from having a mount point while it exists.

### 5. Not built

`skep-api`'s scheduler and relay; the writers of `guest.replication` and
`guest.replica_ready`; the "replicate now" action; the `replication`
health check; the public routes, `skepctl` and the web pages; activation
(`volmode=dev`, the definition into guest rows, the MAC, firmware and
media rules of B7.6); moves, HA and backups. VM replication with zvols,
the MAC refusal and the directory-pool and encryption refusals are unit
tested only (the lab's guests are jails on unencrypted ZFS); so are the
F3 and F5 refusals (VMs).

### 6. The review's fixes (2026-12-08)

The review chat read the whole non-test diff; its facts R1 to R7 were
checked on the branch (facts part 3) and Andy approved five fixes:

- **F1. A slot holds exactly what the header names, and Skep can always
  destroy a slot.** The rule and why: the bytes of a stream are chosen by
  the caller of the receive route (an unprivileged program, `skep-api`,
  from step 9a-2b), and ZFS receives whatever datasets a stream carries
  (section 4); so root checks what arrived before it accepts or keeps it.
  (a) After each dataset is received, and again before a copy is
  accepted (before R1 for a full copy; before the record's base changes
  for an increment), the slot's datasets must be exactly the header's so
  far (for an increment, all of them): the top a filesystem, each
  `disk<slot>` a volume, nothing else; anything else refuses the copy
  with `receive_failed` and a text that names the dataset. A refused
  full copy's `.next` is destroyed as before; a refused increment's
  datasets go back to the base at once (a dataset it brought is
  destroyed, and a dataset that holds anything newer than the base is
  rolled back to the base, review fix G1), and the replica stays ready.
  (b) Destroying a slot does not depend on what is inside it:
  `DestroyReplica` checks only the slot's top (its name from the
  confinement; its `skep:replica_of` naming the guest, set locally), then
  releases Skep's holds under it and destroys it with `-r`, whatever
  descendants it has; never `-R`, never `-f`. A top whose
  `skep:replica_of` does not name the guest is still refused.
  (c) A dataset under the ready replica `<G>` that its base does not name
  is destroyed by its own name, taken from the listing of `<G>` and
  checked to be under it, by the sweep and by the receive that found it;
  `<G>` and its base stay, and the replica stays ready.
  (d) `<pool>/<root>/replica` has `mountpoint=none`: set when it is
  created, and set by the sweep at the agent's start when it exists with
  another value.
- **F2.** The sender waits up to 5 minutes for the verdict after its last
  message (`VerdictTimeout`); every other read keeps 60 s.
- **F3.** The definition is read after the snapshot is taken; if its ZFS
  disks differ from the tree's datasets, or from those that carry the new
  snapshot, the snapshot is destroyed and the task fails with
  `replication_failed`, reason `guest_changed`, before it waits for a
  stream.
- **F4.** After the verdict "accepted" is sent, a failure of R5 is logged
  and left to the sweep; the receive's end entry says success with the
  bytes.
- **F5.** `several_pools` and `no_zfs_disk` replace `invalid` for a VM
  that cannot be replicated (B7.1, amended); "What 0.3 will not have"
  lists a VM with disks in more than one ZFS pool (a replica lives in one
  pool on the target, B7.2).
- **G1 (review fix G1). A replica dataset that holds anything newer than
  its base is brought back by a rollback to the base, never by destroying
  the newer snapshot.** Why: destroying a received snapshot leaves its
  contents in the dataset, and ZFS refuses every increment onto a dataset
  changed since its newest snapshot (facts part 5, job 1L P2 on star,
  ZFS 2.4.2: "cannot receive incremental stream: destination … has been
  modified since most recent snapshot"; after `zfs rollback -r` to the
  older snapshot the same increment was accepted, P3 and P4). A VM's
  increment cut after its first dataset therefore left a replica that no
  later increment could advance until it was discarded. Where the sweep
  runs (the agent's start, before every receive, and after a failed
  increment), for each dataset of a ready replica that has a snapshot
  newer than the base's, Skep's hold on those newer snapshots is released
  and the dataset is rolled back with `zfs rollback -r <dataset>@<base>`
  (never `-R`), which destroys its newer snapshots and puts its contents
  back. Replication snapshots older than the base are released and
  destroyed as before. The receive's own check before an increment stays.
  This is still the one rollback a replica ever gets: to its recorded
  base, only under `replica/<G>`. A dataset already changed without a
  newer snapshot (the state the build before the fixes could leave after
  an agent restart) is not detected by this rule; no lab replica is in
  that state, and the backlog has a row for it.

## Amendment 3 (2026-12-08, Accepted)

**Status: Accepted** (Andy, 2026-12-09, by sending the prompt of the step
9a-2b review fix and merge run). Written with the build of step 9a-2b,
replication between nodes by hand, from the step's fixed decisions D1 to
D26 (Andy, 2026-12-08, by sending its prompt), then reviewed: the review
chat's fixes G1 to G4 (Andy, 2026-12-08: G1 "yes"; the others by sending
the prompt) are worked in (section 7) and marked "review fix G<n>" where
they change a passage. Section 6 is answered by review decision G5. The
facts it rests on are in
[0014-evidence/9a2b-facts-20261208.md](0014-evidence/9a2b-facts-20261208.md)
(part 4: the review's facts R1 to R6).
The passages it changes are marked "Amended (amendment 3)".

### 1. What step 9a-2b builds

- **`ha-read` and `ha-write` (D1 to D3).** Two socket operations open to
  the API account only. `ha-read` answers the cluster ID, this node's ID,
  the feature level, a settings index and `current` (peers-read's rule);
  only while current, the guests this node owns or is the replication
  target of, each with its ID, kind, name, owner, replication setting and
  `replica_ready`. It is a long poll of up to 5 s on `after`. `ha-write`
  writes `guest.replication` (actor `user:NAME`) and
  `guest.replica_ready` (actor `skep:replication`), version 1, nothing
  else; the body names no origin and no time and is decoded strictly; the
  feature level is checked first (below 2: 409, reason `level`); the
  origin is this node on the leader, or the calling key's node through
  the new peer operation `ha-write`; the operation ID is prefixed
  `ha:<calling node>:`. The answer carries the index and the outcome
  (`applied`, `duplicate`, `unchanged`); an unknown outcome is said as
  `guests-write` says it.
- **The settings index.** The state machine keeps, outside the replicated
  state, the index of the last entry that changed any guest's settings;
  after a restore it is above every index read before. So the snapshot
  format does not change, and a long poll never misses a change.
- **The node envelope (D4, D5).** Header `Skep-Node-Envelope`, form
  `v1.<payload>.<signature>`, signed with the origin's API node key over
  `"skep-node-v1." + payload`; exactly twelve fields (`v`, `cluster_id`,
  `origin`, `origin_key`, `target`, `request_id`, `method`, `path`,
  `body_sha256`, `issued_at`, `expires_at`, `nonce`); a lifetime of 30 s;
  a path under `/node/v1/`. The receiver checks (a) to (e) as for the
  user envelope, then time and replay in the same per-origin cache under
  the same start rule, with no user step. A request with both headers, or
  with the wrong header for its route, is refused `bad_envelope` before
  any handler. The user envelope and its checks are unchanged byte for
  byte; the two signing prefixes differ, so neither signature verifies as
  the other.
- **The node routes (D6, D7).** Only three, on the node listener only, in
  their own table: `GET /node/v1/replicas/{guest_id}` (the replica's
  state, base, received-at, bytes and missing bridges, or `none`),
  `GET /node/v1/replicas/{guest_id}/receive` (the stream) and, review fix
  G1, `POST /node/v1/replicas/{guest_id}/discard` (the owner asks the
  target to discard its replica: the target submits
  `guest.replica.discard` as `skep:replication` with the envelope's
  origin and answers 202 with the task, or 200 state `none` when its
  agent holds no replica; an access-audit entry
  `replication.replica_discard` names the origin and the guest). Who may use
  them is decided from one fresh `ha-read` with no wait: current, the
  guest in it, its owner the envelope's origin, its target this node;
  otherwise 403 with reason `not_current`, `not_owner` or `not_target`
  and an access-audit entry naming the origin; then the quorum gate.
- **The relay (D9, D10).** The owner's `skep-api` attaches to its agent's
  send route and opens the target's receive route; the target's
  `skep-api` opens its agent's receive route as `skep:replication`, with
  the envelope's origin and the raw envelope as the caller's. Every
  message is copied unchanged, one written before the next is read (at
  most one message held each way); binary messages up to 1 MiB, text up
  to 2 MiB; every write bounded by 30 s. Limits: 2 streams per origin and
  4 in all, separate from the console's. Every 10 s both sides check the
  pin and quorum; the target checks D7 again; the owner checks that it
  still owns the guest and the target is unchanged; then a ping. An ended
  stream is ended on both connections. The agent records the caller's
  origin, not the header's (the header's only when root calls).
- **One run (D11, D12).** On the owner, refused before anything changes
  unless: level 2, a setting, this node the owner, quorum, a current peer
  list, neither node in maintenance, a usable target, no run of the guest
  going here. Then the target's base (`GET /node/v1/replicas/{id}`), the
  agent's `guest.replicate` with it, as the requesting user, and the relay
  until the task ends. **Review fix G2:** while the target answers
  `not_target` or `not_current` (its copy of the cluster state may not
  have the setting yet when the owner leads), the owner asks again every
  500 ms for at most 10 s, then refuses the run with the target's reason;
  no other answer is asked again (a refusal changes nothing). **Review
  fix G3:** a run is added to the service's wait group under the lock
  that `Stop` takes to mark the service stopped; after that mark no run
  starts. Refusals are 409 `replication_refused` with
  `details.reason` (`not_configured`, `level`, `not_owner`,
  `maintenance`, `target_unusable`, `busy`, and the agent's and the
  target's); no quorum is 503 `no_quorum`.
- **The target's upkeep (D13, D14).** A loop in `skep-api`, started and
  stopped like the others: a pass every 30 s and after each `ha-read`
  change, only on a current answer with quorum. It writes
  `guest.replica_ready` only when the cluster state differs from what its
  agent holds (never per increment). **Amended (review fix G1), in place
  of D14 (b):** it discards nothing. A replica its agent holds for a
  guest the state does not give this node as target is a *left-over
  replica*: left alone, and logged once per guest per start of
  `skep-api`. The table of every state pair is in the code
  (`internal/replrelay/upkeep.go`).
- **Asking the target to discard (review fix G1).** The owner's
  `skep-api` asks the target with `POST /node/v1/replicas/{id}/discard`
  **before** it writes the change: at `PUT …/replication` off (then the
  off entry, then the clear of D15) and at a change of target, the old
  target (then the new setting, then the first copy); and at a delete of
  a VM or a jail that has a replication setting, **after** its agent has
  accepted the delete task and before the route answers (the setting is
  read from `ha-read` before the delete is submitted). When the target
  cannot be asked or refuses, the change or the delete goes on: `PUT`'s
  answer carries `replica_left` (the target's ID and name, the reason, a
  text saying its copy stays until it is discarded on that node), the
  delete's access-audit entry carries the same, and `skepctl … off` and
  `set` print it.
- **Turning off (D15) and the check (D16).** After an off entry is
  applied, the owner submits the agent task `guest.replication.clear`:
  it ends a running replication, releases the holds, destroys the guest's
  replication snapshots and names them. The agent's read
  `POST /internal/v1/replications/check` answers whether a guest can be
  replicated (`directory_pool`, `encrypted`, `several_pools`,
  `no_zfs_disk`, `not_found`) from `guest.replicate`'s own code; a `PUT`
  with a target asks it first. **Review fix G4:** a clear that could not
  be submitted is `PUT`'s `clear_refused`, its own field;
  `first_run_refused` is only about a first copy.
- **The public routes (D17) and `skepctl` (D18).** `GET`, `PUT
  …/replication` and `POST …/replication/run` for VMs and containers,
  guest scope, forwarded to the owner, no `node` parameter; `skepctl vm`
  and `skepctl jail replication show|set|off|run` (the command for
  containers is `jail`, as everywhere in `skepctl`).
- **Fixes (D19 to D21).** The join waits for `up_to_date` before it reads
  this node's member entry; the join's fallback is printed as its own
  line and logged on an accepted join too; the sender sends a part-full
  chunk 10 s after its last message.

### 2. What does not change (D22)

The user envelope and `Check`, every existing route's permissions,
`guests-write`, the apply rules, the snapshot format, `internal/setup`,
the web (only `schema.d.ts` is regenerated), `go.mod`. There is no
scheduler, no health check and no `GET /replicas` in this step.

### 3. Root-run code changed (V11)

The agent: the receive records the caller's origin
(`internal/replication/receive.go`); `guest.replication.clear` and the
check (`internal/replication/clear.go`, and `send.go`'s refusal code,
now shared); the timed flush of the sender
(`internal/replication/proto.go`); the two routes
(`internal/internalapi/replication.go`, `operations.go`).
`skep-cluster join`'s root part: `waitJoined` and the printed fallback
(`cmd/skep-cluster/join.go`).

### 4. What a compromised `skep-api` gains (D23)

Stated plainly, beyond what B8 already says:

- With its API node key it can sign node envelopes, so it can call any
  member's node routes as its node. D7 limits that to guests its node
  owns and whose target is the node it asks: it can read the target's
  replica state of those guests and send streams into their replicas,
  which it could already do through its own relay. It cannot reach a
  guest its node does not own, nor any user route, with a node envelope.
- On its own node it can call `ha-write` as the API account: it can set,
  change or turn off the replication of the guests its node owns, and
  write `replica_ready` for the guests its node is the target of, saying
  a replica is ready when it is not. It cannot name another origin, write
  any other entry type, or write for guests of other nodes (apply checks
  the origin). A false `replica_ready` matters only once activation reads
  it (9a-2c and later), which must check the replica on its own node.
- On the target it can ask its agent to discard any replica it holds, and
  to receive into the replicas of guests that target it, as before.
- **Corrected (review fix G1):** as an owner, it can ask the target of a
  guest its node owns to discard that replica (`POST
  /node/v1/replicas/{id}/discard`; D7 limits it to guests its node owns
  and whose target is the node asked). No node's upkeep discards
  anything, so a `skep-api` cannot make another node discard a replica
  by changing or hiding the cluster state.
- It gains nothing over root on any host, nothing over another node's
  agent beyond the receive of a guest that targets that node, and no
  user credentials.

### 5. Not built

The scheduler (no copy runs by itself; a copy runs at a `PUT` that sets a
new target and at `…/run`); the `replication` health check;
`GET /replicas`, and listing and discarding left-over replicas through the
API (9a-2c); a clear that could not be submitted is not tried again;
activation; the web pages; moves, HA and backups. A copy
in progress is known only to the owner's `skep-api`, not persisted: after
a restart of the owner's `skep-api` the agent's task ends at its next
silence (60 s), and `run_task_id` is empty.

### 6. Decisions for review

1. The settings index lives in the state machine, outside the replicated
   state (so no snapshot format change); after a restore it is
   `max(previous + 1, the snapshot's applied index)`.
2. `ha-write`'s operation IDs are prefixed `ha:<node>:`; the level
   refusal is the code `level` with B7.1's text.
3. D7's 403 uses the code `forbidden` with `details.reason`; the owner
   passes a receiver's refusal on as 409 `replication_refused` with the
   receiver's reason.
4. The clear task has its own resource type (`replication.clear`), so
   that it can start while `guest.replicate` holds `replication`, and end
   it.
5. The check and the clear are `POST /internal/v1/replications/check` and
   `/clear`, with a body naming the kind and the guest.
6. `GET …/replication` answers 503 `no_quorum` (outcome `not_written`)
   while this node's copy of the cluster state is not current, since
   `ha-read` lists no guest then.
7. A first copy started by `PUT` waits up to four `ha-read` polls for the
   new setting to reach this node's copy, then gives `first_run_refused`
   if it has not.
8. The access-audit actions `replication.set`, `replication.run`,
   `node.refused` and `replication.replica_discarded`. **Amended (review
   fix G1):** `replication.replica_discarded` is not written any more (the
   upkeep discards nothing); a discard asked by the owner is
   `replication.replica_discard`.

**Answered (review decision G5, Andy, 2026-12-09):** the build run's
decisions for review are accepted as built. Its deviations are accepted:
`skepctl jail replication` (not `container`), the size (3,021 non-test Go
lines against 2,600), lab case C run twice, the driver's `-replicas`
mode. Its findings 2 and 3 are accepted as stated behaviour: a copy asked
within about a second of `maintenance on` may still start (the peer list
follows within seconds; written into
`docs/administration/replication.md`), and a node request refused before
its signature is verified is logged, not audited, as the user envelope's
always was (backlog).

### 7. The review's fixes (2026-12-09)

The review chat read the non-test diff of `e874368`; its facts R1 to R6
were checked on the branch (facts part 4; R2 is narrower than written)
and Andy approved four fixes.

- **G1. A replica is destroyed only on an explicit request, never because
  something is absent.** The rule and why: as built, the target's upkeep
  discarded every replica whose guest the cluster state did not give it
  as target, and `ha-read` lists only the guests a node owns or is the
  target of, so "the guest is not in the inventory at all" read the same
  as "replication is off". A node dies; it is removed with `skep-cluster
  remove --forget-guests`, as the guide says, which removes its guests
  from the inventory; within 30 s each target destroyed its replica of
  those guests, the only copy left. A `db restore` of an older backup did
  the same to replicas whose setting was made after the backup. So: (a)
  the upkeep discards nothing and only logs a left-over replica, once
  per guest per start of `skep-api`; (b) a third node route, `POST
  /node/v1/replicas/{guest_id}/discard`, with D7 and the quorum gate, is
  the only way `skep-api` asks a discard; (c) the owner asks it before
  turning replication off or changing the target, and after the agent
  accepted a delete; (d) when the target cannot be asked or refuses, the
  change or delete goes on and `replica_left` names it. **A left-over
  replica is taken up again when replication is set to that node again:**
  the next copy, a full one (the owner's base is gone), replaces it. In
  this development build a left-over replica is discarded by root on its
  node (the agent's own `guest.replica.discard`) until a later step lists
  and discards them through the API.
- **G2. The owner asks again for the target's base** on `not_target` or
  `not_current`, every 500 ms for at most 10 s (lab case E of the build
  run: the owner leads, the target had not applied the setting).
- **G3. Shutdown.** A run is added to the wait group under the lock that
  `Stop` takes to mark the service stopped.
- **G4. `clear_refused`** is its own field of `PUT`'s answer.

## Amendment 4 (2026-12-09, Accepted)

**Status: Accepted** (Andy, 2026-12-09, by sending the prompt of the step
9a-2c review fix and merge run). Written with the build of step 9a-2c,
replication on a schedule, from the step's fixed decisions D1 to D23,
then reviewed: the review chat's fixes H1 to H3 are worked in (section 7)
and marked "review fix H<n>" where they change a passage; H4 is a test,
H5 answers section 6. The facts it rests on are in
[9a2c-facts-20261209.md](0014-evidence/9a2c-facts-20261209.md) (section
12: the review's findings R1 to R5).

### 1. What step 9a-2c builds

- **D1. The agent's status read** of a guest, `POST
  /internal/v1/replications/status` (open as the check is; it changes
  nothing): the guest's replication snapshots, `next_mode` (computed by
  the same function `guest.replicate` uses), the run going
  (`running_task_id`), the newest run (`last`), the newest accepted run
  (`last_accepted`) and `failures_in_a_row` (cancelled is not a failure;
  at most 10 are counted). It reads the agent's own tasks through the
  `tasks_resource` index, newest first; no migration. `not_found` for a
  guest the agent does not hold.
- **D2 to D9. The scheduler**, a loop in the owner's `skep-api`
  (`internal/replrelay`), started and stopped with the upkeep loop and
  stopped before the relay. It makes a pass at each change of `ha-read`
  and at least every 5 s; a pass does nothing at all unless the answer is
  current, the level is 2 and this node has quorum. Nothing is
  persisted: the agent's tasks are the record, read when a guest is first
  seen, after each run ends, and before a run when the last read is older
  than the interval. A run is due `interval_s` after the start of the
  last run, whoever started it; a run still going is not doubled. With no
  finished run and none going, the first scheduled copy is due 15 s after
  this `skep-api` first saw the setting (**review fix H1**; as built, at
  once), so that the request that set replication starts the first copy
  and answers with its task. After a failure (the task failed, or the target
  or the agent refused) the next run is 60 s after its end, doubling with
  each failure in a row, never later than the interval; a success ends
  the doubling. Each run goes through `Run`'s own reservation, check and
  submission, actor `skep:replication`, with no access-audit entry per
  run. Never two runs of one guest; at most two scheduled runs at once in
  one `skep-api`, the one due longest first; a user's run is not held
  back. Waiting is not failing: a refusal by the check (maintenance, no
  quorum, not current, the target not usable, the level) submits nothing
  and is looked at again every 15 s; so is a target that cannot be asked,
  or that refuses `no_quorum` or `not_current`, which waits
  `target_unusable` (**review fix H3**; as built, the target's two
  refusals counted as failed runs); `not_target` and every other refusal
  of the target stay failures. The agent's `node_draining` and the
  target's `busy` are tried again after 60 s. One log line per guest per
  change of reason, with the error's message (**review fix H2**). After a restart the schedule is rebuilt from D1: no
  copy before it is due, and a task this process did not start is shown
  as the run going, waited for, never cancelled or doubled. A guest gone
  from `ha-read`, or a run refused `not_owner` or `not_found`, is dropped.
- **D10. A refused clear is tried again**, every 60 s, in memory only,
  until it is accepted, the guest has a setting again, or this node no
  longer holds it. `PUT …/replication` off for a guest with no setting
  asks D1: with replication snapshots held it submits a clear (the answer
  stays `unchanged`, with the task ID); with none, nothing.
- **D11.** No limit of the scheduler's own on repeated unknown outcomes:
  the agent's own rules hold the snapshots of an unknown outcome.
- **D12. `GET …/replication` gains `schedule`** (null without a
  setting): `last_run`, `last_accepted_at`, `age_s`, `late` (older than
  the interval and 60 s, or no accepted copy and none going 60 s after
  the setting was first seen), `next_run_at` (null while one runs or
  while it waits), `waiting`, `waiting_message` (why it waits in words:
  the message of the error that made it wait, for a target its own text;
  empty when it does not wait; **review fix H2**), `failures_in_a_row`,
  `next_mode`.
  `run_task_id` also names a run found after a restart.
- **D13. The health check `replication`** of `skep-api`, not critical,
  reading the scheduler's memory only (no agent, socket or node call):
  degraded for a guest whose replica is older than three intervals (or
  that has no accepted copy three intervals after its setting was first
  seen), with the cause when one is known (maintenance, no quorum, the
  target cannot be used, the last failure's reason); for three failed
  runs in a row; for missing bridges. At most five guests by name, then
  "and N more".
- **D14.** `skepctl vm|jail replication show` prints the age, late, the
  next copy or why it waits (the reason, then its message: review fix
  H2), the last failed run, a run in progress, and
  the full-copy note when the replica is ready and `next_mode` is `full`.
- **D15. `GET /replicas`**, `system:read`, node scope, forwardable,
  `?node=`, served without quorum: each replica the node holds with its
  role `target`, `left_over` or `unknown` (from one fresh `ha-read` with
  no wait), never its definition.
- **D16. `DELETE /replicas/{guest_id}`**, `ha:manage`, node scope,
  forwardable, `?node=`, quorum: from one fresh `ha-read` with no wait,
  not current is 409 `not_current`; a replica of a guest this node is the
  target of is 409 `in_use`; no replica is 404; otherwise the agent's
  `guest.replica.discard` is submitted with the user as actor (202).
  Access audit `replication.replica_discard`, naming the guest, kind,
  origin, base and bytes. This route and the node route are the only two
  places `skep-api` asks its agent to discard.
- **D17.** `skepctl replica list [--node N]` and `skepctl replica discard
  GUEST_ID [--node N]`; discard prints what the replica is, that it may be
  the only copy, and asks for the guest's ID typed back, or `--guest-id`
  without a terminal.

### 2. Differences from Part B

- **B7.7:** the scheduler lives in `internal/replrelay`, not in
  `internal/replication`.
- **B17.10:** the `replication` check is `skep-api`'s, not the agent's:
  the agent does not know the interval. It has three causes, not one
  (late, three failures, missing bridges).
- **B17.4:** `GET /replicas` takes `system:read`, and gains `DELETE
  /replicas/{guest_id}`.
- **B7.5:** "stale" is `next_mode`.

### 3. What does not change (D18)

`internal/cluster`, `internal/forward`, the node routes, the envelopes,
the `replica_ready` rule, the agent's send, receive, sweep, clear and
discard, `internal/setup`, `cmd/skep-cluster`, `go.mod`. Under `web` only
the regenerated `schema.d.ts`. Root-run code changed: D1 (the status
read, a read of the agent's own tasks and snapshots) and `plan`
(`internal/replication/send.go`): `runReplicate`'s computation of the
run's numbers and mode moved into a function that the status read uses
too, as a move only (the base's number is appended to the list after the
membership test instead of before, with the same result; review finding
R5).

### 4. What a compromised `skep-api` gains

Against amendment 3, section 4: nothing over another node. The
scheduler uses only what a `skep-api` already had: `Run`'s path, as
`skep:replication` instead of a user. The status read is open as the
check is and changes nothing. `DELETE /replicas/{guest_id}` lets a
`skep-api` ask its own agent to discard a replica it holds, which
amendment 3 section 4 already said it could ("on the target it can ask
its agent to discard any replica it holds"); the route adds the
administrator's request, the `in_use` and `not_current` refusals and the
audit, which a compromised `skep-api` can skip on its own node, as
before. No other node discards anything because of what a `skep-api`
writes or hides.

### 5. Not built

Activation (a replica cannot become a guest yet, nor its check of
`replica_ready`); the web pages for replication and replicas; moves, HA
and backups. A
`skep-api` restart while a copy runs ends that copy (the agent's task
fails `stream_ended`); the next scheduled copy is a new one, at its
time.

### 6. Decisions for review

The build run's eight decisions for review were written in its stop
report, not in this document.

**Answered (review decision H5, Andy, 2026-12-09):** the build run's
eight decisions for review are accepted as built, with decision 2
written into `docs/administration/replication.md` as stated behaviour:
after a restart of `skep-api`, "late" for a guest that has no accepted
copy, and the health check's "no accepted copy", count again from the
restart (nothing about the schedule is stored). Its deviations are
accepted: the bug found by lab case B (the scheduler's calls carried no
request ID) and fixed in `40be99b` with both gates run again; case C's
data in two copies; the lab driver's three stops; `--guest-id`; the test
race fixed in `ee1cbe2`; the gofmt commit.

### 7. The review's fixes (2026-12-09)

The review chat read the non-test diff of `9d22b67`; its findings R1 to
R5 were checked on the branch (facts section 12; all confirmed) and Andy
approved the fixes by sending the prompt of the review fix and merge run.

- **H1. A guest's first scheduled copy waits 15 s.** As built, a guest
  with no finished run was due at once, and the scheduler's long poll
  woke on the same change as `PUT …/replication`'s wait for the setting:
  when the scheduler reserved the guest's slot first, the request
  answered `first_run_refused` `busy` while a copy was in fact running,
  and that copy's actor was `skep:replication`, not the user. Now such a
  guest is due 15 s after this `skep-api` first saw its setting. A guest
  that had a finished run before a restart is due by D4, as before.
- **H2. A waiting guest says why, in words.** The loop keeps the error's
  message with the waiting reason: in the log line written when the
  reason changes, in `schedule.waiting_message`, and after the reason in
  `skepctl … replication show`. The health check's text is unchanged
  (the reason only). (As built, the build run's own bug, a request
  refused before anything was sent, showed only as `waiting:
  target_unusable`, with no text anywhere.)
- **H3. A target that refuses `no_quorum` or `not_current` is waiting,
  not failing:** `target_unusable` with the target's own text, looked at
  again every 15 s, no failure counted (Andy's decision 5: a node without
  quorum waits, with the health warning after three intervals).
  `not_target` and every other refusal of the target stay failures.
- **H4.** The unit fakes of the agent refuse a caller the agent refuses,
  and a test shows that a scheduled run's request to the target and a
  scheduled clear each carry a well-formed request ID and the
  `skep:replication` caller.
- Left for later (backlog): after a change of target the age is counted
  from the last copy to the old target until the new one has a copy
  (R4); the asking side's errors are nearly all `node_unreachable`, so a
  refusal made before anything is sent reads as an unreachable node
  (H2 makes its text visible).


## Amendment 5 (2026-12-09, Accepted)

**Status: Accepted** (Andy, 2026-12-09, by sending the prompt of the step
9a-3a review fix and merge run). Written with the build of step 9a-3a,
backups by hand, from the step's fixed decisions D1 to D27 (the review
chat's choices, which Andy approved by sending the step's prompt), then
reviewed: the review's fixes J1 and J2 are worked in (section 9) and
marked "review fix J<n>" where they change a passage; J3 answers section
8. The fixes K1 and K2 of the lab's finding after the merge are in
section 9 too, marked "review fix K<n>". The facts it rests on are in
[9a3a-facts-20261209.md](0014-evidence/9a3a-facts-20261209.md) (section
13: the review's facts R1 to R4); where a fact contradicted a decision,
section 6 says so and what was built instead.

### 1. Step 9a-3 in two steps

- **9a-3a** (this amendment): the file (format 1), the directory and its
  checks, a backup by hand (`guest.backup`), the list of a node's backup
  files, restore **as a new guest** (`guest.restore`), the health check
  `backup` (section 6: degraded, not critical; review fix J1), `skepctl`, and the fix of
  the replication scheduler's open finding (a user's short copy no pass
  sees).
- **9a-3b**: restore over the original with its set-aside copy, the
  set-aside list and discard, the daily job `guest.backup_job` with keep
  N, Skep's own state copied, `PUT …/backup-job`, the daily part of
  health `backup`.

### 2. What step 9a-3a builds

- **D1. The replication fix.** When a run's slot is given back
  (`release`, whoever started the run), the guest is marked for a re-read
  and the scheduler is woken; the next pass reads the guest's status
  before it decides anything about it, so a user's copy that starts and
  ends between two passes moves the schedule (the next copy one interval
  after that copy's start). Nothing else in `internal/replrelay` changes.
- **D2. `backup.directory`** in agent.json (default empty: backups and
  restores refused `not_configured`): absolute, clean, not `/`, not under
  the agent's data directory, the dataset root's path or a directory
  pool's path, validated at load. At start the agent also refuses a
  directory inside a mounted dataset under `storage.dataset_root` (read
  from the host). A build before this one refuses an agent.json with the
  key (the upgrade documentation says so).
- **D3. The directory check** exactly as B12.2 (every component from `/`
  opened `O_DIRECTORY|O_NOFOLLOW` from the one before, root-owned, not
  writable by group or others), at start, before every backup, restore
  and list, and every 10 minutes; the last outcome is kept.
- **D4. Files and subdirectories** as B12.2: `<guest-id>/` mode 0700
  relative to the directory's descriptor; files `O_CREAT|O_EXCL|
  O_NOFOLLOW` mode 0600; `renameat` within the descriptor. The only files
  the agent deletes are its own `.partial` files.
- **D5 to D7. The file** (section 3) with a strict reader shared by the
  list and the restore; a `definition` parsed by replication's code.
- **D8 to D11. `guest.backup`** (API account and root, the caller the
  actor): refusals `not_configured`, `directory_unsafe`,
  `directory_pool`, `encrypted`, `no_zfs_disk`, `several_pools`, `busy`
  and `no_space`; `@skep-backup-<backup-id>` taken recursively (one
  atomic snapshot: crash-consistent), full sends written part by part
  into `<name>.partial`, fsynced, renamed, the snapshot destroyed; on any
  failure the `.partial` and the snapshot removed. The agent's start
  destroys `@skep-backup-` snapshots and `.restoring-` datasets whose task
  is not running (temporaries, never a guest's only copy); a snapshot it
  cannot destroy is logged and the others still go (review fix K2). At most two
  backups and one restore unfinished per agent. A delete, rollback or
  disk change of the guest ends a running backup first, as it ends a
  running replication (R10). User snapshot listings never show
  `skep-backup-` snapshots (they come from the snapshot rows); the
  storage inventory names them the guest's.
- **D12, D13. The list**: `GET /backups` (`system:read`, node scope,
  forwardable, `?node=`, without quorum) with the agent's list: each
  `*.skepbak` at the top level or one subdirectory down, header only;
  unparseable files with the reader's error; `.partial` files apart as
  unfinished; two files with one backup ID both marked `duplicate`; the
  directory check's last outcome.
- **D14 to D18. Restore as a new guest**: `POST /backups/restore`
  (`backup:manage` plus `vm:write` or `container:write` by the file's
  kind, node scope, forwardable, needs quorum), `mode` `new`, optional
  `name` and `pool`; the name reserved as a create's is and settled by the
  task's outcome. `guest.restore` reads the whole file and checks every
  checksum before anything is received, then receives each part into
  `<dataset>.restoring-<task-id>` with B7.3's property rules as the
  replication receiver applies them and the guest's own, destroys the
  `@skep-backup-<backup ID>` snapshot each receive made (review fix K1),
  renames them into place, and writes the rows from the definition with B7.6's rules
  (new ID, new name, the chosen pool, new MACs, media dropped, template
  and clone source empty, UEFI variables written as a create writes
  them), stopped. The rows are made by `vm.FromDefinition` and
  `containers.FromDefinition`, documented as the step that 9b-1's
  activation will use.
- **D19. The health check `backup`**: section 6.
- **D20. `POST /vms/{id}/backups`, `POST /containers/{id}/backups`**
  (`backup:manage`, guest scope, forwarded by owner, without quorum),
  audited `backup.create` with the guest's ID and name.
- **D21. `skepctl vm|jail backup create`, `skepctl backup list`,
  `skepctl backup restore`**, through the public API; `--over` is parsed
  and refused by the API (`not_built`).

### 3. Differences from Part B, and why

- **The framing** (D5; B12.1 gives the order, D5 the bytes):
  `skep-backup 1\n`; the header's length (8 bytes big-endian) and JSON (at
  most 4 MiB); per part a 4-byte length and JSON part header (`role`,
  `type`; at most 64 KiB), chunks of a 4-byte length and at most 1 MiB,
  a zero length and the part's SHA-256; the trailer `skep-backup-end\n`,
  the header's SHA-256, each part's, and the SHA-256 of every byte before
  the trailer. **Amended (amendment 5)** at B12.1.
- **`several_pools`**: a VM with disks in more than one ZFS pool is
  refused, as replication refuses it (B7.1), not backed up.
- **Restore as new takes a pool** (`pool`, default the backup's when the
  node has it, else refused `no_pool` naming the node's pools): B12.4
  did not say where the new guest's datasets go on a node with other
  pools.
- **`GET /backups` takes `system:read`** (B17.4 said "read"), as
  `GET /replicas` does. **Amended (amendment 5)** at B17.4.
- **B12.4's "over the stopped original" moved to 9a-3b.** **Amended
  (amendment 5)** at B12.4.
- **The health probe reads the last outcome only** and never touches the
  file system, so a stalled NFS mount cannot hang `/health` (B12.2 said
  the check runs "before each use" and reports health; it still does,
  and the probe reports the last result). **Amended (amendment 5)** at
  B12.2 and B17.10.

### 4. What a compromised `skep-api` gains (D23)

Amendment 3, section 4, as the facts file quotes it (section 11), still
holds. Beyond it:

- On its own node it can ask its agent, as the API account, to back up
  any guest its node owns into the backup directory, as often as two at
  a time allow, **filling the directory** (and the file system it is on;
  `no_space` is checked against the streams' size before writing, but
  repeated backups can still fill it).
- It can ask its agent to **restore any file the directory holds as a new
  guest**, on that node, in a pool the node has, with a name the cluster
  reservation accepts: a new guest with copies of that backup's disk
  contents, stopped.
- It **cannot** name a path outside the directory (the agent takes a
  backup ID and finds the file itself; the list and the restore open only
  regular files under the directory, without following links), change
  the directory (agent.json is root's, not editable through the API), or
  make the agent delete a file (the only files the agent deletes are its
  own `.partial` files, and a backup or restore names no file).
- The backup files carry the guests' disk contents in full, unencrypted.
  They are as safe as the directory: B12.2's NFS paragraph holds (with
  root squashing the check fails; without it, the NFS server's
  administrators control what the agent reads at a restore, bounded by
  the checksums and the strict reader, not made trustworthy).
- It gains nothing over root on any host, nothing on another node's
  agent through these routes (they go to the agent of the node asked, by
  the forwarding the other node routes use), and no user credentials.

### 5. Root-run code changed (V11)

The agent runs as root. New root-run code: `internal/backup` (the
directory, the format, the backup, the list, the restore),
`internal/hostops/backup.go` (snapshots, sends, receives, renames and
destroys, every dataset name through the confinement, `@skep-backup-`
snapshots destroyed only after `zfs get skep:backup` names the guest, or,
on a restore's temporary tree, each by its full name under that tree:
review fix K1),
`vm.FromDefinition`, `containers.FromDefinition`, the internal API's
three operations. Changed: `internal/hostops/replication.go` (the receive
arguments and the send size parsing moved into shared functions, with
replication's tests unchanged), `internal/storage` (backup snapshots
named the guest's), `internal/database/containerstore.go` (a jail without
a template stores `template_id` NULL).

### 6. Facts that changed what was built

- **D19, health `backup`.** As built, a failing agent check made
  `skep-setup upgrade` end with exit 4 whatever its level, and a critical
  one makes `/api/v1/health` answer 503 (facts section 7), so the probe
  was written and tested (it reads the last outcome only) and not
  registered. **Review fix J1 (Andy's decision of 2026-12-09):** it is
  registered among the agent's checks as `backup`, **not critical**: a
  directory that fails its check makes the node's health **degraded**,
  never unavailable. Why: Skep's health has three levels, `ok`,
  `degraded` and `unavailable` (facts section 7); `unavailable` means the
  service cannot serve requests, which a broken backup directory does
  not cause; a degraded node keeps its 200 on `/api/v1/health`, so a load
  balancer or a supervisor does not take a working node away; and a
  broken backup directory is not an incomplete upgrade (review fix J2,
  section 9). The same level applies to step 9a-3b's "the last daily
  backup failed". The directory check's outcome is also in `GET
  /backups`, `skepctl backup list` and the agent's log.
- **D14 with D16's order.** The restore's rows are inserted unprovisioned
  in the task's submitting transaction, as a create inserts them (facts
  section 9), and are deleted when the task fails before the rename; the
  receive fills them in. After the rename a failure leaves the guest
  unprovisioned, as a failed create does.
- **`no_space`** is measured with `zfs send -nP` on the backup snapshot,
  so it is checked after the snapshot is taken (the snapshot is then
  destroyed and the task fails `no_space` with both figures), not before
  the task is submitted.
- **A restore's space** is checked against the file's size (the streams'
  bytes), not a per-dataset figure.

### 7. Not built

Restore over the original, set-aside copies, the daily job and keep N,
Skep's own state copied, `PUT …/backup-job`, the daily part of health
`backup` (all 9a-3b); the web pages (9a-4); incremental or encrypted
backups and a backup server (A6). Changing a restored jail's SSH key
fails, because the jail has no template.

### 8. Decisions for review

- The backup ID is the `guest.backup` task's ID: one ID names the task,
  the snapshot and the file.
- The `guest.restore` task's stored payload carries the new guest's ID
  and each new disk's ID by role, made by the agent at submission when
  it inserts the rows, so that the receive and the start sweep name the
  same datasets the rows do.

**Answered (review decision J3, Andy, 2026-12-09):** the decisions for
review are accepted as built: the backup ID is the `guest.backup` task's
ID; the restore task's payload carries the new disk IDs; the name is
reserved before the agent checks the pool (a refused pool releases it;
nothing is received); a list of an unsafe directory answers 200 with
`directory.ok: false` and the check's text. The build run's deviations
are accepted: the restore's rows inserted unprovisioned at submission
(the create's form, facts section 9); `no_space` measured after the
backup snapshot (sizing needs it; the snapshot is dropped); the
restore's space checked against the file's size; the reading of D11 as
replication does it (a delete, rollback or disk change cancels the
backup and goes on); 3,738 non-test Go lines against 2,300 (the review
chat's estimate was low); the lab's resumed passes D2, E2 and H2.

### 9. The review's fixes (2026-12-09)

The review chat read the facts file, the lab results and the non-test
diff of `dc3434e`; its facts R1 to R4 were checked on the branch (facts
section 13; all confirmed) and Andy approved the fixes by sending the
prompt of the review fix and merge run.

- **J1. The health check `backup` is registered**, not critical (as
  every agent check but `database`), named by the constant
  `models.CheckBackup`. Its probe is unchanged: ok when
  `backup.directory` is empty or its last check passed; the check's text
  when it is set and its last check failed; it never touches the file
  system. A failing check makes the node's health `degraded`, and
  `/api/v1/health` still answers 200 (section 6).
- **J2. `skep-setup upgrade` accepts a degraded agent health whose
  failing checks are all among `maintenance` and `backup`**, none
  critical, and prints one line for each: for maintenance the line it
  printed before; for backup "agent health: degraded by the backup
  directory check: accepted; the node's backups and restores are refused
  until it is fixed (skepctl backup list --node <this node> says why)",
  with the node's host name. It ends with exit 0. Any other failing
  check, or a critical one, is still exit 4. Setup still reads no
  check's text, only names and the critical flag.
- **J3** answers section 8.
- Left for later (backlog): a restore whose agent stopped mid-way leaves
  its rows unprovisioned, a guest to delete, as a create's crash does
  (R4); a backup-name clash answers before a missing pool, so `restore`
  without `--name` onto a node without the backup's pool shows only the
  name.

**After the lab (2026-12-10).** On the lab, a restored jail kept the
snapshot `@skep-backup-<backup ID>` that the full stream brought, and the
agent's start sweep does not remove it, because a stream carries no
`skep:backup` property and the sweep refuses a snapshot without it (facts
section 14, R1 to R4). The review chat's fixes, approved by Andy with the
prompt of the finish run:

- **K1. A restore leaves no backup snapshot** (review fix K1). After every
  dataset of the file is received and before the rename, the restore
  destroys, on each dataset under its `.restoring-<task ID>` tree, the one
  snapshot `@skep-backup-<the header's backup ID>`: children first, each by
  its own full name, never `-r`, `-R` or `-f`, and only a name under this
  task's tree (`DropRestoringSnapshots`). A snapshot that is gone is
  success; any other snapshot in the tree, or any other failure, fails the
  restore, and the restore's undo destroys what was received. A stop
  between this and the rename leaves a `.restoring-` tree, which the start
  sweep destroys.
- **K2. One refused snapshot does not end the sweep** (review fix K2).
  `SweepBackupSnapshots` goes on to the other guests and the other parent
  when a drop is refused or fails, and returns what it destroyed with the
  errors joined, each naming its snapshot; the agent logs them in its one
  line "backup: could not sweep backup snapshots". The property check is
  unchanged: a `skep-backup-` snapshot whose `skep:backup` does not name
  its guest is never destroyed by a sweep.
- **K3.** Nothing removes the snapshots that restores of earlier builds
  left (none was released); they go with the guest. Until then each agent
  start logs them, and a disk of such a VM cannot be removed (facts
  section 14, R5).
- **K4.** The upgrade's backup line names the node by its host name, as
  built (J2); a member's name can differ (R6): a backlog row.

## Amendment 6 (2026-12-10, Accepted)

**Status: Accepted** (Andy, 2026-12-11, by sending the prompt of the
step's merge run, with the review's fixes of section 8). Written with the
build of step 9a-3b, restore over
the original and set-aside copies, from the step's fixed decisions D1 to
D26 (the review chat's choices, which Andy approved by sending the step's
prompt). The facts it rests on are in
[9a3b-facts-20261210.md](0014-evidence/9a3b-facts-20261210.md) (R1 to R10
and the lab facts for the crash rules). Nothing here is lab-checked until
the step's lab results are recorded; FreeBSD behaviour is pending
validation until then.

### 1. Step 9a-3 in three steps

- **9a-3a** (amendment 5): backups by hand and restore as a new guest.
- **9a-3b** (this amendment): restore over the original with its
  set-aside copy, the set-aside list and discard, the health check
  `set_aside`.
- **9a-3c**: the daily job `guest.backup_job` with keep N, Skep's own
  state copied, `PUT …/backup-job`, the daily part of health `backup`.

### 2. What step 9a-3b builds

- **D1. `mode` `over`** on `POST /backups/restore`: the same route,
  permissions (`backup:manage` and `vm:write` or `container:write`), node
  scope, `?node=`, needs quorum. `name` and `pool` with `over` are 400
  `invalid`. The guest is the backup header's `guest_id`. No name is
  reserved and the cluster's inventory is not written. 202 with the task;
  the access audit carries the backup's ID, the guest's ID and name,
  `over`, the node and the set-aside copy's ID.
- **D2.** `skep-api` refuses, before asking the agent, 409
  `restore_refused` with `details.reason` `not_found` ("the guest this
  backup was made from no longer exists; restore it as a new guest"),
  `not_owner` (with `owner` and `owner_name`: "restore over the original
  runs on the node that owns the guest; ask with --node <owner>") and
  `kind`, from the cluster's inventory.
- **D3.** The agent refuses before any change: every refusal restore as
  new has that applies (`not_configured`, `directory_unsafe`,
  `duplicate`, `checksum`, `truncated`, `format`, `missing_bridges`,
  `no_space` against the file's bytes), `running`, the guest as it is now
  could not be backed up (`directory_pool`, `encrypted`, `several_pools`,
  `no_zfs_disk`), `has_clones` (naming the clones, from the rows and from
  ZFS: "delete them first") and `busy` (a backup, restore or replication
  copy of the guest unfinished, or a set-aside copy of it made in the same
  second), and an unsettled restore of the guest (`resource_busy`, review
  fix G2). **"Moving" and "HA holds it meant to run" come with 9b-1 and
  9c; nothing checks them today**, because nothing in 9a can move a guest
  or put it under HA.
- **D4.** The pool is the guest's present pool.
- **D5.** The restore holds the guest the way a delete does: its task is
  on the guest's own resource (`vm` or `container`, its ID), so the task
  store refuses every other task on the guest (start, stop, delete,
  snapshot, rollback, a disk change) `resource_busy` while it runs, and
  it takes the agent's guard of the guest for its whole run (the guard a
  delete takes, `guestGuards.EndReplication`: a running replication copy
  or backup of the guest is ended first, new ones are refused `busy`).
- **D6. The order**, with nothing between the steps but what is written:
  1. D3's checks; the whole file verified.
  2. Each part received into `<top>.restoring-<task>` with new disk IDs;
     the backup snapshots the streams brought destroyed
     (`DropRestoringSnapshots`).
  3. The intent row in `set_aside`, state `pending`, in one transaction:
     the task's ID as the copy's ID, the guest's ID, kind and name, the
     pool, the set-aside dataset, the present definition, the new rows,
     the backup's ID, the time.
  4. A jail's root unmounted (a leftover devfs first, as the jail's
     delete does); the top dataset renamed to
     `<pool>/<root>/setaside/<guest-id>-<UTC as 20261210T160000Z>`; a
     replica's protection set on each dataset (`canmount=off`,
     `readonly=on`, `exec=off`, `setuid=off`, `devices=off`; a volume
     `readonly=on`, `volmode=none`); the owner properties stay and
     `skep:replica_of` is not set. The container `<pool>/<root>/setaside`
     is made the first time (`canmount=off`, `mountpoint=none`).
  5. `FinishRestore` as restore as new does it (the guest's own
     properties, the rename into place, a jail mounted).
  6. The UEFI variables written first; then one transaction: the guest's
     rows replaced by the new ones (the triggers delete its snapshot
     rows), the intent row set to `kept`.

  The result carries the guest's ID and name, the copy's ID and dataset,
  the names of the user snapshots that went with the copy, the media
  dropped, the datasets and bytes, and the seconds.
- **D7. The crash rules** (section 4), applied by the agent's start
  before it accepts a task, first in the backups' sweep; the task's own
  failure paths use the same functions.
- **D8.** The new rows come from the backup's definition through
  `vm.FromDefinition` and `containers.FromDefinition`, which gained the
  guest's ID and the MACs to keep: the guest keeps its ID, its name and
  its MAC addresses by NIC position; a NIC beyond the ones it has today
  gets a new MAC; media are dropped; the template and clone-source fields
  are empty; the disks get new IDs.
- **D9.** The guest's user-snapshot rows are deleted; the snapshots stay
  in the set-aside copy.
- **D10.** No cluster write. The next replication copy is full, because
  the guest's datasets no longer hold the base snapshot
  (`internal/replication` unchanged: its plan already gives `full` when
  the base is not among the tree's snapshots, facts R7).
- **D11.** A copy of a clone keeps its origin. A snapshot delete that
  decides from rows also reads `set_aside` (the snapshot's clones list the
  copy, `set_aside: true`) and names the copy, its guest and
  `skepctl ha set-aside discard`; one that decides from ZFS (and the
  template's delete) says in plain words that a set-aside copy depends on
  it.
- **D12.** Migration `agent/0008_set_aside`: `id`, `guest_id`, `kind`,
  `guest_name`, `pool`, `dataset` (unique), `definition`, `new_rows`,
  `reason` (`restore`), `backup_id`, `task_id`, `state` (`pending` or
  `kept`), `set_aside_at`.
- **D13.** The agent's operation `set-aside-list` (`GET
  /internal/v1/set-aside`) lists the copies, the unsettled ones apart,
  with `used_bytes` when ZFS answers within five seconds.
- **D14.** `GET /ha/set-aside`: `system:read`, node scope, `?node=`,
  served without quorum.
- **D15.** The health check `set_aside`, not critical: "N set-aside
  copies wait to be discarded", at most five named, and any unsettled
  restore; it reads the table only.
- **D16.** `skep-setup upgrade` accepts a health degraded by `set_aside`
  (alone, or with `backup` and maintenance), printing "agent health:
  degraded by the set-aside check: accepted; set-aside copies wait to be
  discarded (skepctl ha set-aside list --node <this node>)", and ends 0.
- **D17.** `POST /ha/set-aside/{id}/discard`: `ha:manage`, node scope,
  `?node=`, needs quorum, body `guest_id`. The agent's task
  `guest.set_aside.discard` refuses an unsettled copy (`busy`), an unknown
  ID (404), a guest ID that is not the copy's (400), `has_clones`; it
  releases Skep's `skep-repl` holds and refuses any other tag (`held`);
  it runs `zfs destroy -r` of the one dataset the row names, checked to
  be under `<root>/setaside`, its name parsed and its owner property the
  guest's, never `-R` or `-f`; then it deletes the row. A failure part
  way leaves the row, and a second discard finishes. Its audit names the
  copy's ID, the guest's ID and name, the dataset and the reason.
- **D18.** Nothing else destroys a copy: not the guest's delete, not a
  sweep, not a restore, not `skep-setup`. A second restore over the same
  guest makes a second copy.
- **D19.** `skepctl backup restore BACKUP_ID --node N --over` prints what
  will happen and asks "Type the guest's name to confirm: " (or takes
  `--guest-name`); `--over` with `--name` or `--pool` is refused before
  anything is sent. `skepctl ha set-aside list [--node N]`;
  `skepctl ha set-aside discard ID --node N` asks "Type the guest ID to
  confirm: " (or takes `--guest-id`).

### 3. Differences from Part B, and why

- **The copy's name** is B6's `<pool>/<root>/setaside/<guest-id>-<UTC>`,
  not B12.4's `<…>.before-restore-<UTC>`: one place, one table, one
  discard for both kinds of copy, and a name the confinement can parse
  and check before it destroys anything. **Amended (amendment 6)** at
  B12.4.
- **The set-aside of a restore is a step of `guest.restore`**, not the
  task `guest.set_aside` (B17.7): the restore's crash rules need its
  intent row and its rename in one task. `guest.set_aside` stays for B6's
  returning node.
- **"Not moving" and "HA does not hold it"** (B12.4) are not checked:
  nothing can move a guest or hold it under HA before 9b-1 and 9c, which
  add the checks.
- **The health check is not critical** and reads the table only (B17.10
  said "warning"); an upgrade completes on it. **Amended (amendment 6)**
  at B17.10.
- **The discard takes the guest's ID** typed back in its body, so a
  discard needs both IDs; and a copy whose restore has not settled cannot
  be discarded.
- **`GET /ha/set-aside` takes `system:read`** (B17.4 said "read"), as
  `GET /replicas` and `GET /backups` do. **Amended (amendment 6)** at
  B17.4.

### 4. What is true if the agent stops between two steps

In B11.2's form. "The guest" is its datasets in its place
(`<pool>/<root>/vm/<id>` or `jail/<id>`); "the copy" is the set-aside
dataset the intent row names. The agent's start decides from what is on
disk, row by row, for each `pending` row whose task is not running; every
rule is idempotent (each was run twice in the tests) and none destroys a
dataset in the guest's place or under `setaside`: the only destroy is of
the temporary `.restoring-` tree.
The backup service's timer applies the same rules once a minute to the
same rows (review fix F1, section 8).

| Between | On disk | Rows | Recovery at the agent's start | A step whose outcome is unknown |
|---|---|---|---|---|
| before step 3 (the intent row) | the guest unchanged; a `.restoring-` tree | no `set_aside` row; the guest's rows unchanged | the backups' sweep destroys the `.restoring-` tree (amendment 5) | the receive: its tree is destroyed and the task failed |
| steps 3–4 (before the rename) | the guest in place, perhaps unmounted; no copy | `pending` | **drop**: the `.restoring-` tree destroyed, a jail's root mounted, the row deleted | the unmount: the mount is checked and made again |
| steps 4–5 (between the renames) | no guest in place; the copy | `pending` | **undo**: the guest's own properties on the copy, the copy renamed back, a jail mounted, the `.restoring-` tree destroyed, the row deleted | the rename: whether it happened is read from the datasets (facts section 3: a rename happens whole or not at all, B18 L15) |
| steps 5–6 (after the rename into place) | the restored guest in place; the copy | `pending`, the guest's old rows | **finish**: the copy's protection set again, a jail mounted, the UEFI variables written, the step 6 transaction | the transaction: the row's state says whether it committed |
| after step 6 | the restored guest; the copy | `kept`, the new rows | – | – |
| a row no rule fits (neither the guest nor the copy is there) | – | `pending` | none: logged as an error and left; the health check names it | – |
| steps 5–6, the guest running (review fix G3) | the restored guest in place; the copy | `pending`, the guest's old rows | none while the guest is active (the restore's own `Active` check): logged once, the health check names it; the next pass looks again, and finishes once the guest has stopped | – |
| the copy there, the guest's rows gone (review fix G4) | the copy, with or without a guest in place | `pending`, no rows of the guest | none: neither undo nor finish; logged once and left; the health check names it as a row no rule fits | – |

### 5. What a compromised `skep-api` gains

Amendment 5, section 4, as the facts file quotes it (section 4), still
holds:

> Amendment 3, section 4, as the facts file quotes it (section 11), still
> holds. Beyond it:
>
> - On its own node it can ask its agent, as the API account, to back up
>   any guest its node owns into the backup directory, as often as two at
>   a time allow, **filling the directory** …
> - It can ask its agent to **restore any file the directory holds as a new
>   guest**, on that node, in a pool the node has, with a name the cluster
>   reservation accepts: a new guest with copies of that backup's disk
>   contents, stopped.
> - It **cannot** name a path outside the directory …, change the directory
>   …, or make the agent delete a file …

Beyond it:

- It can ask its agent to **restore any file the directory holds over the
  guest the file names, when that guest is stopped**, on that node: the
  guest's disks are replaced by the backup's, and its present disks and
  snapshots are **set aside, not destroyed** (they stay until an
  administrator discards them, and health names them).
- It can **discard a set-aside copy whose ID and guest ID it knows**: a
  destruction it can ask for, as a guest's delete is today. Both IDs are
  in the list it can read.
- It cannot make the agent destroy anything else through these routes:
  the discard destroys only the one dataset a row of the agent's own
  table names, after the agent checks the name, the place and the owner
  property; the restore destroys only its own temporary tree.

### 6. Root-run code changed

New: `internal/backup/setaside.go` (the restore over, the crash rules,
the list, the probe, the discard), `internal/hostops/setaside.go` (the
set-aside rename, the protection, the undo, the mount, the discard, every
name through the confinement), `internal/database/setasidestore.go`, the
agent's two operations. Changed: `internal/hostops/backup.go` (the receive
over an existing guest; `FinishRestore`'s property set and mount moved
into shared functions, its behaviour unchanged), `internal/hostops/snapshot.go`
(the plain set-aside text), `vm.FromDefinition` and
`containers.FromDefinition` (the ID and MACs to keep), the stores'
`ReplaceTx`, `SnapshotStore.ClonesOf` (it reads `set_aside`).

### 7. Not built

The daily job and keep N, Skep's own state copied, `PUT …/backup-job` and
the daily part of health `backup` (9a-3c); B6's returning node and its
`guest.set_aside` (9c); the checks for "moving" and "HA holds it" (9b-1,
9c); the web pages (9a-4). A jail restored over the original, as one
restored as new, gets no `refquota` (backlog). The storage inventory lists
`<root>/setaside` as unowned (backlog).

### 8. The review's fixes (2026-12-11)

The review chat read the facts file and the non-test diff of `78c6d5b`;
its facts R1 to R5 were checked on the branch (facts section 6: R1 to R3
confirmed, R4 and R5 answered) and Andy approved the fixes by sending the
prompt of the review fix run.

- **Review fix F1. A `pending` row is settled again without a restart.**
  When `finish` fails in the running task after both renames (a database
  error, or the UEFI variables cannot be written) and the task's own settle
  fails too, the row stayed `pending` until the agent's next start, with
  the restored datasets under the guest's old rows. Now the backup
  service's background loop (`CheckLoop`, the one that runs the directory
  check) runs the start sweep's settle once a minute for every `pending`
  row whose task is not running: under the guest's guard, never while a
  restore of that guest runs (a pass marks the guest; a restore over that
  starts meanwhile is refused `busy`), with the row read again under the
  guard. Each row's outcome is logged once per change, not once a minute.
  The rules of section 4, what they may destroy (only the `.restoring-`
  tree) and the health text are unchanged. The loop runs whether or not a
  backup directory is configured.
- **Accepted as built** (the build run's decisions for review): the error
  code `set_aside_refused`; a discard whose `guest_id` does not match
  answers `400 invalid`; the discard task's resource `set_aside`;
  `skep:replica_of` not set on copies; the finish rule protects the copy
  again; the before-rename rule mounts the jail again; the `set_aside`
  flag on a snapshot's clone entry; the guest's `CreatedAt` kept; the
  refusals' verb "restored over"; no `refquota` re-applied (backlog); the
  storage inventory showing copies as unowned (backlog); the reason in
  every backup access-audit entry; the discard's access-audit entry
  without the guest's name and dataset (the task's audit has them);
  `skepctl` comparing the typed guest ID before it sends; `GET
  /ha/set-aside` under the backups tag in OpenAPI; and facts R1
  (`ReceiveRestoring` gained a parameter for a guest whose dataset
  exists).
- **Backlog, no code (F2):** a start of a guest whose `pending` row's
  restore is not running is not refused (facts section 6, R4; review fix
  G2 below refuses it); and R5's two bookkeeping columns (`updated_at`,
  `started_once`).

**The merge run's fixes (2026-12-11).** The lab check of `e8f77dc` found
that a UEFI VM could not be restored over the original: the task's payload
carried the new rows with the 540,672-byte variable store, and the engine
refused the payload as larger than 256 KiB, before anything changed. The
review chat's facts R1 to R6 were checked on `29fab06` (facts section 7:
R1 to R3 and R6 confirmed, R4 and R5 answered) and Andy approved the fixes
by sending the prompt of the merge run.

- **Review fix G1. The UEFI variables never travel in a task's payload.**
  The restore over's payload carries the new rows without them; the task
  takes them from the definition in the backup file it has just verified,
  as a restore as new does, and puts them into the intent row's
  `new_rows` when it writes the row, so the finish rule (section 4) still
  needs nothing but the row. The set-aside list and the API's answers
  leave the definitions and rows out, as before.
- **Review fix G2. A guest with an unsettled restore is left alone.** The
  task engine asks a gate before it accepts any task; the agent's gate is
  the backup service's. While a guest has a `pending` row, every task that
  changes it is refused before it exists, `resource_busy` (409) naming the
  restore's task (`details.task_id`): "a restore over the original of this
  guest has not been settled; the agent settles it within a minute, and the
  health check set_aside names it until then". That covers a start and
  restart, a delete, a settings, disk or NIC change, a snapshot create,
  rollback or delete, a clone from it, a backup, a replication copy and a
  restore over (facts section 7, R5: every one is a task on the guest's
  ID). A stop, a force stop and the reads are not refused.
- **Review fix G3. The finish rule waits for a stopped guest** (section 4's
  table): the other two rules are unchanged.
- **Review fix G4.** With G2 a delete of such a guest is refused, so the
  undo rule cannot meet a guest without rows; the settle checks it too:
  the undo and finish rules do nothing when the guest's rows are gone
  (section 4's table).
- `skepctl.md`'s sentence on a discard's wrong guest ID is corrected (G5;
  facts R6): only an ID typed on a terminal is compared before sending.
  Review fix F1 is accepted as built (G6), with the last run's deviations
  (cases F to I run after E's refusal, the driver's corrections).

## Amendment 7 (2026-12-11, Accepted)

**Status: Accepted** (Andy, 2026-12-15, by sending the prompt of the
step's merge run, with the review's fixes of section 7 and the finish
run's F1). Written with the build of step 9a-3c, the daily
backup job, keep N and the daily copy of Skep's own state, from the step's
fixed decisions D1 to D34 (the review chat's choices, which Andy approved
by sending the step's prompt). The facts it rests on are in
[9a3c-facts-20261211.md](0014-evidence/9a3c-facts-20261211.md) (R1 to R11
and the lab facts; R6 corrected). Nothing here is lab-checked until the
step's lab results are recorded; FreeBSD behaviour is pending validation
until then.

### 1. What step 9a-3c builds

- **D1 to D5. `guest.backup_job`** version 1, feature level 2
  (`clusterstate.TypeGuestBackupJob`): `guest_id`, `enabled`, `keep`.
  Refused unless the guest exists and the entry's origin is its owner;
  `enabled` true needs `keep` 1 to 365, `enabled` false needs `keep` 0 and
  removes the job; an equal value is `unchanged`. It is kept in
  `GuestSettings.BackupJob` (`{"keep": N}`, JSON `backup_job`, omitted
  when nil), counted by `empty()`, taken with the guest by
  `forgetSettings`, untouched by `forgetTarget` and by a replication
  change, carried in snapshot format 10, and it advances the settings
  index. The level-2 table gains the type (ADR 0013 B5: the level-1 golden
  tests are unchanged; the one test that pins level 2's size changes by a
  line). `ha-write` accepts it locally and through the peer operation
  (actor `user:NAME`, data decoded strictly), with no new operation and
  no new field between nodes; `ha-read` gives each guest's `backup_job`.
- **D6.** `backup.daily_hour` in `agent.json`: 0 to 23, UTC, default 2;
  any other value is refused at load with the key's name; not editable
  through the API.
- **D7, D8. Keep N** inside `guest.backup`, asked by the request's `keep`
  (0 or absent: none; 1 to 365; anything else `invalid`), after the new
  file is renamed into place and the directory synced. Candidates: regular
  files directly in `<dir>/<guest ID>/` (no link followed), named
  `*.skepbak`, whose header parses, names this guest, and whose name
  equals `FileName(h.Name, h.Created, h.BackupID)`; headers only are read.
  Newest first by the header's `created`, ties by backup ID; the newest
  `keep` stay, and the file just written always stays. The others are
  removed by `Dir.RemoveBackup` (the name's form, `fstatat` without
  following, a regular file, `unlinkat` relative to the subdirectory's
  descriptor), then the subdirectory is synced. Nothing else is counted or
  removed; a subdirectory that cannot be listed removes nothing; a file
  that cannot be removed is named and the rest go on; the task always
  succeeds. The result's `keep` gives N, each removal (name, backup ID,
  bytes), the count left alone and any not removed; the task's audit entry
  names each removal.
- **D9, D10. The status read** `POST /internal/v1/backups/status`
  (operation `backup-status`, root and the API account): `daily_hour`,
  `configured` and the directory's last check (no file-system read),
  `can_back_up` with reason and words (the backup's own checks without a
  snapshot), `running_task_id`, `last_daily` (the newest finished
  `guest.backup` by `skep:backup` that was neither cancelled nor interrupted: such a
  daily backup is ignored, so the next pass may start another; *corrected
  by the review's F6, section 7: as built, an interrupted one counted*)
  and
  `daily_failures_in_a_row` (failed daily tasks since the newest succeeded
  one, at most 10; interrupted ones are not failures). A guest the agent does not hold is 404.
  The gate is unchanged.
- **D11 to D13. `node.state_backup`**, the agent's own task (actor
  `skep:backup`), submitted by a loop that looks once a minute, *the first
  time one minute after the agent's start (F1)*: with a backup directory,
  at or after the hour, none started this UTC day (*a failed one tried
  again 1, 2, 4 and 8 hours after it ended, an interrupted one at the next
  look: F4, F5*), not while draining or in maintenance. It runs the three
  programs' `db backup -dir /var/db/skep/backup/daily-<UTC> -keep 50`
  (absolute paths, no shell, the fixed environment, 1 MiB and 2 minutes
  each; "no cluster" from `skep-cluster init -check`, as the upgrade tells
  it, is not a failure), *`skep-cluster`'s first, waited for up to 5
  minutes while it exits 3 or 4 (F2)*, copies that directory's regular
  files into `<dir>/skep-state/<UTC>/` through `<UTC>.partial` with a
  marker, keeps 14 marked copies by name, and fails after the copy,
  naming the part, when a program failed; *a set with a part missing is
  `<UTC>.incomplete` without the marker, and only the newest is kept
  (F3)*. The agent's health check `backup` also fails, not critical, with
  "the last copy of Skep's own state failed: <part>" while the newest
  finished copy failed (memory only, rebuilt at start from the tasks,
  *an interrupted copy skipped: F5*). *(Corrected in place by the review's
  fixes, section 7; as built, the copy started at once, took the cluster
  store last without waiting, marked an incomplete set as a copy, and
  retried every hour.)*
- **D14.** `skep-setup upgrade`'s line for an accepted `backup` check
  names both causes; exit 0.
- **D15 to D22. The scheduler** `internal/dailybackup` in the owner's
  `skep-api`: it follows `ha-read`, persists nothing, calls as
  `skep:backup` with a request ID of its own per call. From the newest
  current answer read with quorum it takes the owned guests with a job;
  otherwise it keeps the last such answer's jobs (logged once per change);
  a process with no such answer since its start, or a level below 2, runs
  none. Due: the UTC hour at or after the agent's `daily_hour`, no daily
  backup started this UTC day, none running; a job set after the hour is
  due at once; a missed day is not made up. Waits, not failures: the
  gate's `resource_busy`, the agent's `busy`, a drain or maintenance (60
  s), the agent not answering (15 s). A failure is retried the same UTC day
  10 minutes after it ended, doubling, at most 2 hours. One daily backup at
  a time, the longest due first, ties by guest ID. Health `backup_jobs`
  (not critical, memory only) names the guests whose daily backups failed,
  at most five, then "and N more".
- **D21, D23 to D26.** Keep N is sent only with a current answer and
  quorum at that moment; a backup by hand reads a fresh `ha-read` and
  sends N, or answers why not ("keep N is not applied: …"). `GET
  /vms|containers/{id}/backup-job` (`vm:read`/`container:read`, without
  quorum, guest scope, forwarded) and `PUT` (`backup:manage`, quorum,
  guest scope, forwarded; refused before anything is written below level
  2, and with `enabled` true when the agent says `configured` false or
  `can_back_up` false; one write, repeated with the same operation ID on
  `outcome_unknown` for 10 s as `usercopy` does: facts R6); turning it off
  deletes no file; the access audit carries the guest's ID and name,
  `enabled`, `keep` and the node. `skepctl vm|jail backup job
  show|set|off`; `backup create --wait` prints keep N's removals. The
  OpenAPI document and the generated web types.
- **D30.** The replication scheduler treats the agent's `resource_busy` as
  a 60 s wait with reason `busy` and the gate's words, not a failure.

### 2. What differs from Part B, and why

- **The hour reaches `skep-api` through the status read,** not `GET
  /internal/v1/ha` (B12.3, B17.7): the scheduler reads each guest's status
  anyway, and the agent's backup state belongs with the agent's backup
  operations.
- **The guests' jobs are `skep-api`'s health check `backup_jobs`,** not a
  part of the agent's `backup`: the schedule's memory is `skep-api`'s, and
  the agent's check reads only the agent's own state.
- **Skep's state is the agent's own task,** on every node with a
  directory, not a step of a guest's daily run: it needs no guest, no
  cluster, no quorum and no `skep-api`.
- **Keep N's candidates are chosen by name and header,** not by header
  alone: a renamed or copied file is never removed, which gives the
  documented way to keep a file for good.
- **Keep N is withheld without a current state** (no quorum, or an answer
  that is not current): the backup runs, nothing is removed.
- **A failure is retried the same day,** not left until the next.
- **`GET …/backup-job`** is added, to show the job and its schedule.

### 3. What an older build does (B19's form)

| New thing | A build before this step |
|---|---|
| A `guest.backup_job` entry | Not in its level-2 table: its state machine stops at the entry ("entry type \"guest.backup_job\" is unknown to this build"), ADR 0013 B5's backstop (facts R7). The lab's members are upgraded together before a job is set |
| A format-10 snapshot holding `backup_job` | Refused at restore ("unknown field \"backup_job\""; the snapshot is decoded strictly), so a node on the older build cannot install the leader's snapshot (facts R7) |
| `backup.daily_hour` in `agent.json` | Its agent refuses to start (unknown key): remove it before going back |
| `node.state_backup` tasks in `agent.db` | Listed as tasks of an unknown type; nothing runs them |
| `skep-state/` in the backup directory | Not a guest ID: not listed, never touched |
| The new routes | 404 from an older node; forwarding answers `node_version_mismatch` |

### 4. What a compromised `skep-api` gains

Amendment 5, section 4, and amendment 6, section 5, as the facts file
quotes them, hold, except one sentence of amendment 5:

> It **cannot** name a path outside the directory …, change the directory
> …, or make the agent delete a file (the only files the agent deletes are
> its own `.partial` files, and a backup or restore names no file).

**That no longer holds as written.** Beyond those sections:

- It can ask its agent for a backup with `keep` 1 of any guest its node
  owns, which removes that guest's other keep-N candidates (section 1,
  D8) and nothing else: no file at the top level, in another guest's
  subdirectory, renamed, unreadable, a link or a directory, and no file
  outside the directory. The request names no file.
- It can write a job for any guest its node owns under any user's name
  (the actor of `ha-write` is the body's `user:NAME`), and so make its
  node back such a guest up daily with keep N.
- It **cannot** start, stop or steer the copy of Skep's own state: no
  route or operation names it; the agent alone starts it from its own
  configuration.
- The `skep-state` copies hold every password hash, the cluster's state
  and both audit logs; they are as safe as the directory (B12.2).
- The agent still removes files in exactly three places: its own
  `.partial` files, keep N's candidates, and its own `skep-state`
  directories of the three name forms (`<UTC>`, `<UTC>.partial`,
  `<UTC>.incomplete`: review fix F3); each by a name it has checked,
  relative to a descriptor, never following a link. Nothing removes a file because a guest or a job
  is absent.

### 5. Root-run code changed

New: `internal/backup/keep.go` (`applyKeep`, `keepCandidate`),
`internal/backup/status.go` (`Service.Status`), `internal/backup/state.go`
(`StateCopier`: `Pass`, `due`, `run`, `copyState`, `clusterBackup`,
`copyInto`, `copyFile`, `pruneCopies`, `pruneIncomplete`, `removeStale`,
`Dir.stateTop`, `Dir.marked`, `Dir.removeStateDir`; `Daily`), `internal/hostops/statedb.go` (`StateDB`:
`ClusterInitialised`, `DBBackup`, `StateDir`), the internal API's
operation `backup-status`. Changed: `internal/backup/dir.go`
(`Dir.RemoveBackup`, `fileRE`), `internal/backup/run.go` (`runBackup`
calls keep N), `internal/backup/service.go` (`checkBackup` takes `keep`;
`Probe` adds the copy's failure; options `DailyHour`, `StateProblem`),
`internal/hostops/hostops.go` and `sys_freebsd.go` (`Ops.State`),
`internal/config/confinement.go` (`backup.daily_hour`),
`cmd/skep-agent/main.go` (the copier's registration and loop).

### 6. Not built

The web pages (9a-4); making up a day's backup that never started
(backlog); the gate's answer to an idempotent replay (backlog); refusing
`replication off` while a restore over the original is unsettled
(backlog); a second UTC day in the lab (backlog); the two rows of the
review's F7 (backlog).

### 7. The review's fixes (2026-12-11)

The build's lab check stopped in case A on smith
([9a3c-bd1dfb6-20261211.md](../../tests/integration/backup/results/9a3c-bd1dfb6-20261211.md)):
`skep-setup upgrade` started the new agent at 13:16:50Z; its copier's
first pass ran 10 ms later, while `skep_cluster` was still stopped (the
upgrade restarts it after the agent answers on its socket);
`skep-cluster db backup` exited 4, the task failed, and the agent's
`backup` check stayed degraded until the retry an hour later (14:17:50Z,
succeeded). The review read the code (its R1 to R6, confirmed or corrected
in the facts file's section "The review's facts") and fixed:

- **F1. The first look waits.** `Loop` makes its first pass one interval
  (a minute) after its start, never at once. Why: at boot and on an
  upgrade the agent's start says nothing about `skep_cluster`'s (the rc
  scripts give no order between them; facts R1).
- **F2. The cluster store first, and `skep_cluster` waited for.**
  `node.state_backup` runs the directory check, `skep-cluster init
  -check`, then (on a host with a cluster) `skep-cluster db backup`
  **first**; while it exits 3 ("not now") or 4 ("not running") it runs
  again every 15 s for up to 5 minutes (a cancelled task ends the wait at
  once; the task's progress says "waiting for skep_cluster"); then the
  agent's and the API's `db backup`. After the 5 minutes the cluster part
  is missing with the last exit code and line. Exit 3 and 4 write nothing
  (facts R5). Exit 1 is not waited for: joining, removed, and a service
  that has applied nothing since its start (facts R5). Accepted (Andy, by
  sending the finish run's prompt): a `skep_cluster` that has started but
  applied nothing yet makes the cluster part fail without a wait, but the
  first look's one-minute delay covers an upgrade (which restarts
  `skep_cluster` and waits for it), and the case left, a boot where the two
  services have no order, is a backlog row.
- **F3. Only a complete set is a copy.** The marker `.skep-state` and the
  name `skep-state/<UTC>` are for a set with every part (or a host with no
  cluster). A set with a part missing is copied to
  `skep-state/<UTC>.incomplete/` without the marker; only the newest
  `.incomplete` is kept, older ones removed by the same function and rule
  as the other two forms. Keep 14 counts and removes complete copies only.
  The task still fails; its error details name the incomplete set
  (`copy`, `incomplete: true`; the result model gains `incomplete`). Why
  (R2): a marked incomplete set counted in the 14, so a host whose
  `skep_cluster` was down for a day, retried hourly, would push every
  complete copy out.
- **F4. Retry 1, 2, 4, 8 hours.** A failed (or cancelled) copy is tried
  again 1 hour after it ended, then 2, 4 and 8 hours, doubled by the
  failed and cancelled `node.state_backup` tasks of the UTC day (read from
  the agent's tasks, at most 8 hours), and the next UTC day at the hour
  whatever the count. Why: with F3 a stopped service no longer displaces
  copies, but each failed run still adds a `daily-<UTC>` set under
  `/var/db/skep/backup`, which the three commands prune to 50 together
  with the upgrades' sets (R2).
- **F5. An interrupted copy is not a failure.** It is due at the next
  look, and neither sets nor clears the health text (`Rebuild` skips it).
  A cancelled one waits as a failed one does and sets no text, as built.
- **F6. An interrupted daily backup of a guest is not `last_daily`,** as a
  cancelled one is not: it is not the day's and not a failure, so the
  scheduler's next pass starts another (R4: as built the scheduler took
  the day as done, with no backup and no word in health).
- **F7. Backlog, no code:** the status read lists ZFS for each guest with
  a job once a minute; a daily backup found running after a restart of
  `skep-api` does not hold that `skep-api`'s one-at-a-time slot (R6).
- **The finish run's fix (2026-12-15): a finished daily backup is not
  shown running.** `GET …/backup-job` drops, from its own copy of the
  scheduler's plan only, the daily backup the scheduler started when the
  status read of that same request names that task as `last_daily`, so in
  the seconds before the scheduler's next pass `next_run_at` is already
  tomorrow at the hour (or the retry time after a failure), while a task
  not so named (running, queued, cancelled, interrupted) still gives
  null, and the scheduler's plan, `observe` and one-at-a-time slot are
  unchanged (lab finish run of 2026-12-14, case E).

Accepted with these fixes, as built (Andy, by sending the review-fix
prompt): the build run's decisions for review (items 2 to 4 of its
report); the comment-only edits in `internal/cluster/raftnet/operations.go`
and `internal/cluster/localapi/handler.go` (the new entry type named
beside `guest.replication` and `guest.replica_ready`); `POST …/backups`
answering a document (`BackupStarted`) that holds the task and what keep N
will do (`keep`, or `keep_not_applied` with the reason); and the build's
facts R6: the replication setting's write does not repeat on
`outcome_unknown`, while the job's write (D24) repeats as the user copy
does.

## Amendment 8 (2026-12-15, Accepted)

**Status: Accepted** (Andy, 2026-12-19, by sending the prompt of the
step's merge run, with the review's fixes of section 4 and the build
run's three decisions for review as section 4 gives them). Written with
the build of step 9a-4, the web pages
of 9a, from the step's fixed decisions D1 to D24 (the review chat's
choices, which Andy approved by sending the step's prompt). The facts it
rests on are in [9a4-facts-20261215.md](0014-evidence/9a4-facts-20261215.md)
(R1 to R11 and R7's table of refusal reasons).

### 1. What step 9a-4 builds

- **The web pages (D5 to D23).** A guest's page (VM and jail alike) gets
  two cards. **Replication**: the setting, what the target last said of
  its replica, the copy running now, the last and the last accepted
  copy, the next copy or why it waits, the replica as the target answers
  now; with `ha:manage` the actions set or change (a target chosen by
  name among the other members, the interval in minutes), replicate now,
  and turn off, the last two of which, and a change of target, are
  confirmed with a tick box under "The replica on <node> is discarded".
  **Backups**: the daily job (keep N), the node's daily hour in UTC with
  the browser's local time, the last daily backup, the last refusal
  (below), the next run or why it waits, and the guest's backup files in
  its owner's directory; with `backup:manage` the actions back up now,
  set the daily backup (keep 1 to 365) and turn it off. The menu entry
  "Backups" becomes **"Backups and replicas"**, a page at `/backups` that
  follows the node selector: the node's backup files (with restore as a
  new guest and restore over the original), its set-aside copies (with
  their discard), the replicas it holds (with the discard of a left-over
  one), and a notice of the four health checks `backup`, `backup_jobs`,
  `set_aside` and `replication` when one fails. Restore over the
  original, the discard of a set-aside copy and the discard of a
  left-over replica each need the guest's **name** typed exactly. A
  button a role may not use is not shown; the server stays the
  authority. Every refusal reason of R7's table has a text in the web;
  an unknown one falls back to the server's words. No change request is
  repeated by the client.
- **D1. `schedule.last_refusal`** in `BackupJobView`: null, or `{at,
  reason, message}`, the newest daily backup of the guest refused
  **before a task existed** since this `skep-api` started (the reason is
  `details.reason`, or the error's code when it has none; the words as
  the agent gave them, at most 300 characters); null again once a daily
  backup of the guest has finished after it, the rule the health check
  `backup_jobs` already uses. Why: on the lab (step 9a-3c, case G) such a
  refusal showed only as a count in `failures_in_a_row` and as a reason
  in the node's health, so neither `skepctl` nor a page could say why.
  It is kept in `skep-api`'s memory only (`internal/dailybackup`): a
  restart of `skep_api` forgets it until the next try. A wait is not a
  refusal. `skepctl vm|jail backup job show` prints it as "last refused:
  <time> <reason>: <words>"; `--json` carries it.

### 2. What does not change

Nothing replicated, no entry type, no apply rule, no message between
nodes, no agent operation and no other route. `internal/cluster`,
`internal/forward` and `internal/setup` are unchanged. **Corrected by the
review's fixes (section 4):** `internal/dailybackup` also classifies an
agent that does not answer as a wait (F2); `internal/replrelay` changes one
answer, `503 no_quorum` for `GET` and `PUT …/replication` when skep-cluster
does not answer (F3); and the agent changes the words of one health text,
the time in `set_aside`'s (F9). A client of an earlier build reads the new
field as an unknown one and ignores it (facts R11).

### 3. What is still not built

- The daily hour is not editable in the web (it is the node's
  `agent.json`); restore is on the page "Backups and replicas" only, not
  on a guest's page; the lists show one node at a time.
- Replication has the same gap D1 closes for backups: a copy refused
  before a task shows in `GET …/replication` only as a count (facts,
  "Counts and other facts"). Backlog.
- `POST …/replication/run` still answers `500 internal_error` when
  skep-cluster does not answer: it reads through `check` in
  `internal/replrelay/run.go`, not `ownGuest` (the review's facts, R3),
  and the review's file gate did not take in `run.go`. Backlog.
  (**Corrected by the review's fixes:** `GET` and `PUT …/replication`
  are built, F3; the daily scheduler's wait for `agent_unavailable` is
  built, F2.)
- Moves (9b-1), HA and the page "High availability" (9c).

### 4. The review's fixes (2026-12-19)

The build's lab check stopped in case W2 at one word
([9a4-ecd1839-20261215.md](../../tests/integration/web/results/9a4-ecd1839-20261215.md)):
the API sends the replication mode as `increment`, while
`api/openapi.yaml` and the web's own table said `incremental`, so the
card printed the raw word and "Replicate now" was never run from the page.
Andy then looked at the pages on the lab on 2026-12-19 and found seven
things in the texts: "Last copy" with a space before its comma and the
raw mode word; an empty "Template" on `w4-j1`; "1 backup files"; two
brackets closing at once ("))") after the directory's and the unfinished
files' times; "No containers yet." on smith while langrishe had one; the
notice naming `set_aside` and a time in RFC 3339; the guest's name
wrapping in the page's tables. And one card, `w4-j1`'s Usage, said
"skep-api cannot be reached" while the rest of the page loaded. The review
read the code (its R1 to R12, confirmed or corrected in the facts file's
section "The review's facts") and fixed:

- **F1. The mode word stays the code's `increment`.** The agent,
  `skepctl` and the earlier lab results use it, and it travels between
  nodes. `api/openapi.yaml` documents `[full, increment]` for
  `ReplicationRun.mode` and `ReplicationSchedule.next_mode`; the card says
  "<time>, incremental copy, succeeded" and "(an incremental copy)"; a
  word the table does not have is shown as the server gives it. Every fake
  in `web/` and `cmd/skepctl/replicas_test.go` uses `increment`.
- **F2. An agent that does not answer is a wait** in the daily
  scheduler: `agent_unavailable` is the 15 s `agent` wait, as step 9a-3c
  decided for an unreachable agent; it counts no failure and sets no
  `last_refusal`. Why: the agent client's own error is a `*models.Error`
  and fell through `classify` as a refusal (facts R2).
- **F3. `skep-cluster` not answering is `503 no_quorum`, `not_written`**
  for `GET` and `PUT …/replication`, as the backup job answers it (facts
  R3; nothing is written before the read). `POST …/replication/run` reads
  elsewhere (`run.go`) and stays a backlog row (section 3).
- **F4. An answer that could not be read has its own text.** The client
  gives anything thrown that is not an answer the code `client_error`
  with status 0, which the pages said as "skep-api cannot be reached";
  it now reads "The answer could not be read: skep-api answered, but the
  answer was cut short or was not what this page expects. Reload; if it
  stays, look at the browser's console." On the lab, `GET /metrics` for
  langrishe answered 200 with complete JSON and `w4-j1`'s entry from
  smith and from langrishe (facts R4(a)); the Usage card and its route are
  as on main (R4(c)). What the lab browser saw is in the results of the
  step's merge run (case X3).
- **F5. A jail without a template** says "none": a restore (as new or
  over the original) and a clone of a restored jail leave the template
  empty (facts R5).
- **F6. One backup file** in the singular, on the card and in the keep
  note.
- **F7. No bracket inside a bracket:** "The backup directory … is in
  order. Checked <time>."; the unfinished files as "<path>: <size>,
  <time>".
- **F8. An empty list names its node** in a cluster of more than one
  member: "No containers on <node>." and "No virtual machines on
  <node>."; a single host keeps "… yet.".
- **F9. The notice names its checks in words** ("Backup directory",
  "Daily backups", "Set-aside copies", "Replication"), the server's words
  after each; the agent's `set_aside` text gives a copy's time as
  `2006-01-02 15:04 UTC`.
- **F10.** The guest's name and kind stay on one line in the page's
  three tables.
- **F11. The last copy's error in words** (`REFUSAL_TEXT`, then the code
  and reason in brackets); "nothing yet (the target reports within about
  half a minute of a copy)": the target's upkeep pass runs every 30 s
  (`UpkeepInterval`, facts R10).
- **F12. A guest with no job that was not backed up from the card**
  shows "Its backup files, if any, are on the page Backups and replicas
  of <owner>", a link with the owner selected, and sends no request.
- **F13. Restore over the original asks the backup's name**, as built: a
  guest's name cannot change (facts R12), so it is the guest's present
  name.

The build run's three decisions for review, as accepted: (1) the mode
word stays `increment` (F1); (2) `GET …/backup-job` answering `409
backup_refused` on a host with no backup operation (the Linux
development stack) stays, with its backlog row; (3) the `skep-repl` hold
inside a set-aside copy is expected: a discard releases Skep's holds.
Also accepted as built: the page shows the feature-level note and hides
its actions below level 2; the README row as reworded.

## Amendment 9 (2026-12-19, Accepted 2026-12-24)

**Status: Accepted.** Andy, 2026-12-24, by sending the prompt of the step's
merge run. Written with the build of step 9b-1a, a planned
move of a guest to its replication target (B11), from the step's fixed
decisions D1 to D40 (the review chat's choices, which Andy approved by
sending the step's prompt). The facts it rests on are in
[9b1a-facts-20261219.md](0014-evidence/9b1a-facts-20261219.md).

The lab has shown, on 2026-12-19 with the build before the review's fixes:
moves of a running and of a stopped jail, and of a VM as far as its
firmware, there and back between three nodes; the refusals; an abort while
copying; a restart of the new owner's `skep-api` during the activation;
the next copy an increment each time; and never two nodes that could start
the guest
([results](../../tests/integration/replication/results/), `9b1a-…`).
Section 9 is the review's fixes. The lab showed on 2026-12-24, with their
build (`9b1a-fixes-e2173c6-20261224.md`): a move to a node without the
parent dataset (F1); an abort and a restart of `skep-api` while a jail's
8-second stop ran, the jail running again 1 s after the stop's end (F6);
a copy that outlived its aborted move and succeeded (F10); and `starting`
never shown for a stopped guest (F11). F2, F3, F4, F5's look at start-up,
F7, F8 and F9 have unit tests only.

### 1. What step 9b-1a builds

**Cluster state (D1 to D7).** Three entry types at level 2, in format 10,
named by the cluster audit:

- `guest.moving` v1, `{guest_id, move_id, phase}`. `started` adds `to`
  and `was_running`; it is refused unless the writer (the entry's origin)
  owns the guest, `to` is its replication target, a member in state
  `member`, with `replica_ready` ready and no bridge missing, and no move
  or activation is pending; it sets the guest's `moving`. `ended` adds
  `result` (`completed` or `aborted`) and `detail` (`[a-z0-9_]`, at most
  64): `aborted` only while the owner and the origin are `from` and the
  move under way has that `move_id`; `completed` only while the owner and
  the origin are `to`, no activation is pending, and the `move_id`
  matches. `ended` clears `moving` and sets `last_move`.
- `guest.owner` v1, `{guest_id, from, to, reason: "move", move_id, base}`:
  refused unless the origin is the owner `from`, `to` is another member
  with its replica ready, and the move `from`→`to` with that `move_id` is
  under way. It sets the owner to `to`, the `activation` `{move_id, base,
  index}`, the replication target to `from` with the interval kept, and
  empties `replica_ready`. The guests map is copied and the guests index
  advances; the backup job stays with the guest.
- `guest.activated` v1, `{guest_id, move_id}`: refused unless the origin
  owns the guest and that activation is pending; it clears it.

`GuestSettings` gains `moving`, `activation` and `last_move`; each rule
copies what it does not own, and a reflection test proves it for every
field. `guest.replication` and `guest.remove` are refused `moving` while
the guest moves or its activation is pending; `member.removed` of the
target clears replication and leaves `moving` alone. `ha-write` takes the
three types with fixed actors: `started` a user; `aborted` a user or
`skep:move`; `completed`, `guest.owner` and `guest.activated` only
`skep:move`. `ha-read` gives `moving`, `activation` and `last_move`. No
level-1 entry applies differently: the level-1 golden tests are
unchanged.

**Reconciliation (D8).** The inventory round reads `ha-read`; it skips a
busy guest, removes nothing when the answer is not current, and adds no
guest that has a move row.

**The agent (D9 to D21).** Migration `agent/0009` adds `guest_moves`, one
row per guest: an intent row written before any dataset changes, the
datasets changed, then one transaction that writes the outcome and
deletes the row (D21); the agent's sweep finishes a row from what the
datasets show. Four tasks:

- `guest.leave` writes a `leaving` row only (D13): the guest keeps
  running, and from now on the gate refuses every task on it except the
  move's own, a stop or force-stop, and a `guest.replicate` carrying the
  move's `move_id` (D10). Its check (D12) refuses a guest outside
  `replication.pool`, quarantined, failed or unprovisioned, with own
  snapshots (unless `discard_snapshots`), clones or foreign holds, or a
  replica of itself on the node.
- `guest.leave.cancel` deletes a `leaving` row (D14).
- `guest.activate` (D16) turns the node's own ready replica record whose
  base is the request's into the guest: the row `activating`, the rename
  from `replica/`, the guest's properties, then one transaction that
  writes the guest's rows and deletes the record and the row. Its checks
  (D17) refuse a name, ID, MAC or jail interface in use, a missing bridge,
  missing firmware or bhyve, and a dataset in the guest's place.
- `guest.to_replica` (D19) turns the stopped, left guest into a replica
  at the last copy's base: the row `converting`, the guest's own
  snapshots destroyed only when the move asked, the rename to `replica/`,
  the replica properties, the rollback to the base, then one transaction
  that writes the replica record and deletes the guest's rows and the
  row.

The replicate payload takes `move_id` (D15), and a copy carrying it
records its base in the row. Maintenance allows `leave.cancel`,
`activate` and `to_replica`. The node route
`POST /node/v1/replicas/{guest_id}/activation-check` asks the target's
agent for D17's checks (D18). The agent's replica read answers
`converting` while the guest still holds the place (D28).

**The mover in `skep-api` (D22 to D28).** No disk state; one loop on
`ha-read`; at most one move per `skep-api`; it acts only on a current
answer. A's steps: the checks (the target's activation check and an
increment as the next copy included), `guest.moving started` and the
wait to see it, `guest.leave`, a copy while running, the stop (a VM's
force-stop after the stop's timeout), the last copy (an increment), the
check that the target's base is the last copy's and D18 again,
`guest.owner` (repeated with one operation ID until its outcome is seen),
then `guest.to_replica`. B, from the state: `guest.activate`,
`guest.activated`, the start if `was_running`, `guest.moving ended
completed` (detail `start_failed` when the start failed), retried every
30 s, never given up. The abort (D25): `ended aborted`, the wait for the
state to show owner A and no move, `guest.leave.cancel`, the start; while
an outcome is unknown the same operation ID is repeated and the state
read; owner B means the abort lost, and A converts. A move aborts on a
failure before `guest.owner`, on the operator's request, after ten minutes
without progress, and when `skep-api` starts with a move of its own under
way; never for lack of quorum (D26). A leaving row without a move (D27):
owner self and no move → cancel and start; owner another node or no
guest → `to_replica`; another cluster ID → nothing, and health names it.
The scheduler waits on a moving guest without counting a failure; nothing
copies onto a converting replica; `PUT …/replication` and `…/run` answer
`replication_refused`, reason `moving` (D28).

**Public API and `skepctl` (D29 to D33).** `POST`, `GET` and
`POST …/abort` under `/vms/{id}/move` and `/containers/{id}/move`;
`move_refused` and `activation_refused` are 409; a read on B during the
activation is 409 `resource_busy`, reason `activating`; `replrelay`'s
check answers 503 `no_quorum` when `skep-cluster` is silent;
`skepctl vm|jail move`, `move show`, `move abort`; the health check
`moves`, not critical, from memory.

### 2. Differences from Part B, and why

| Part B | Built | Why |
|---|---|---|
| M2 stop, M3 leave, M4 one final increment | `guest.leave` first (a row only), then a copy while the guest runs, then the stop, then the last copy | The guest is down only for the last increment, which is small after a copy while running. The gate keeps it safe: while `leaving`, only the stop and the move's own copy are allowed |
| `ended` reasons `completed`, `aborted`, `owner_lost` | `result` `completed` or `aborted`, with a `detail` | `owner_lost` is HA's (9c); `detail` carries why an abort happened and `start_failed` |
| M1 and the abort written by A's `skep-api` | `started` and an operator's `aborted` carry the user as actor; the rest `skep:move` | The audit names who asked |
| M5 compares B's base | The base compared, then the target's activation check (D18) again before `guest.owner` | A clash that appeared during the move (a name, a MAC, a bridge) ends the move while A still owns the guest, instead of an activation that retries forever |
| M7: the guest's rows written in state `activating` | An intent row in `guest_moves`; the guest's rows only in the final transaction | One table holds every move's intent; a half-written guest row never exists |
| M10 ends with A's `replica_ready` | A's replication upkeep writes it, as for any replica | One writer of `replica_ready` |
| B11.1's abort: cancel only | D27: cancel, then start if it ran | The guest returns to its state before the move |
| The move refused when HA is paused and the guest is under HA | Not built | HA is 9c |

### 3. The crash tables, with their tests

| Moment | What is true | Test |
|---|---|---|
| A's `skep-api` stops after `started` | At its start it finds its own move under way, not run: it aborts (`restarted`) and the guest runs on A | `TestMoveUnknownAndRestart/started_answer_lost`; `TestMoveModel` |
| A leave row, the state not current | Nothing is cancelled, converted or started until the state is current | `TestMoveUnknownAndRestart/no_cancel_from_a_state_not_current` (fails when `Follow`'s check is removed) |
| `guest.owner` applied, its answer lost, A's `skep-api` restarts | A finds owner B and converts; B activates and starts | `TestMoveUnknownAndRestart/owner_answer_lost`; `TestMoveModel` |
| A's read right after `guest.owner` answers the state from before the move (two reads in flight came back out of order) | The answer is older than one A has seen: not current; A converts, B activates | `TestMoveOlderAnswer` (fails without the check: two startable) |
| A's `skep-api` restarts after B's activation, before converting, and first reads the move still under way | It takes the move up; its abort loses to the owner change; it converts with the base of its agent's leave row | `TestMoveTakenUpAfterTheActivation` (without the row's base it asks `to_replica` with none, for ever) |
| A clash on B before `started` | Refused, nothing written, the guest runs | `TestMoveActivationClash/before` |
| A clash on B after `started` | The second check refuses; the move aborts (`activation_refused`); the guest runs on A | `TestMoveActivationClash/after_started` |
| The agent crashes inside `guest.to_replica`, after each of drop, protect, rename, owner, rollback, the run directory, the interfaces, and with the row only | The sweep or the repeated task finishes from the datasets; never two startable, nothing destroyed | `TestToReplicaCrashTable` (15 cases) |
| The agent crashes inside `guest.activate`, after each of its steps | The same | `TestActivateCrashTable` (16 cases) |
| A `leaving` row while the guest runs | The sweep leaves it alone | `TestSweepLeavesLeavingAndRunning` |
| A's `skep-api` stops between the cancel and the start of an abort | At its start it reads the agent's tasks: the newest on the guest is that move's cancel with `start_due`, so it starts the guest; after any other task it leaves the guest alone (section 9, F5) | `TestFixStartOwed`; `TestMoveModel` |
| An abort arrives after the target's last check, before `guest.owner` is written | Accepted, and kept: `guest.owner` is not written, the move aborts (section 9, F7) | `TestFixAcceptedAbortIsKept` |
| Any of the above at random, with entries, answers and tasks lost or delayed, lagging reads, restarts of either side and an operator's abort or delete | After every change at most one agent would start the guest, a complete copy exists and no dataset was destroyed; at the end the guest is on exactly one node, startable, with its settings and its replica ready, and runs if it ran before (section 9) | `TestMoveModel` (D39), 2,000 seeds in CI, 100,000 once |

### 4. What an older build does

| New thing | A build before this step |
|---|---|
| A `guest.moving`, `guest.owner` or `guest.activated` entry | Not in its level-2 table: its state machine stops at the entry (ADR 0013 B5's backstop). Upgrade every member before the first move |
| A format-10 snapshot holding `moving`, `activation` or `last_move` | Refused at restore (strict decoding) |
| `agent.db` at migration 9 | The older agent refuses to run against a newer schema |
| The new routes | 404 from an older node; forwarding answers `node_version_mismatch` |
| The node route `activation-check` on an older target | Not 200: the move is refused before anything is written |

### 5. What a compromised `skep-api` gains

Beyond amendments 5 to 7:

- It can move any guest its node owns to the guest's replication target,
  under any user's name (the actor of `started` is the body's user), as
  an operator with `ha:manage` could.
- It can write `guest.owner` for its node's guest without a last copy;
  the target then activates its replica at the base the entry names,
  which must be the target's own record's base (D16): the guest's changes
  since that copy are lost, the old copy is not destroyed (it stays a
  `leaving` guest until its own `skep-api` converts it).
- **It can ask its own agent to activate a ready replica that its node
  holds, with no move under way**: the agent checks its own record and
  datasets, not the cluster state, so the replica becomes a startable
  guest while its owner still runs it. Two copies are then startable, on
  two nodes. Before this step no replica could be started. The model
  test's break (c) shows that the mover never asks this without a
  pending activation; nothing in the agent prevents it. Closing it needs
  the agent to read the cluster state itself (a root-only read on
  `skep-cluster`'s socket, as B1 plans for the lease). **Andy accepted
  this until step 9c-1** (**closed by amendment 12**) (2026-12-24, by sending the prompt of the step's
  merge run): 9c-1 gives the agent that read, and `guest.activate` and
  `guest.leave.cancel` must use it **before 0.3 is released**
  (`docs/backlog.md`). The build run's report said that the agent checks
  the pending activation itself; that was wrong, and this section right.
- It can ask its own agent to cancel a leave or convert a left guest:
  `to_replica` needs the guest stopped and the base of the move's last
  copy; it destroys only Skep's replication snapshots and, when the
  leave asked, the guest's own; no dataset.
- It **cannot** write `guest.owner`, `guest.activated` or `completed` for
  a guest its node does not own, or an `aborted` once the owner changed:
  the entry's origin is the calling node's key.

### 6. Root-run code changed

New: `migrations/sqlite/agent/0009_guest_moves.sql`,
`internal/database/movestore.go`, `internal/hostops/move.go`
(`MovePlaces`, `MoveSnapshots`, `GuestToReplica`, `ReplicaToGuest`), the
package `internal/guestmove` (`service.go`, `gate.go`, `check.go`,
`leave.go`, `activate.go`, `sweep.go`, `rows.go`),
`internal/internalapi/moves.go`. Changed: `internal/database`
(`replicastore.go`, `vmstore.go`, `containerstore.go`: helpers inside a
transaction), `internal/hostops/hostops.go` and `sys_freebsd.go`
(`Ops.Moves`), `internal/replication` (`receive.go`, `sweep.go`: refuse a
moving guest; `send.go`: the move's base; `service.go`: the converting
read), `internal/backup/setaside.go` (the move's busy refusal),
`internal/tasks/maintenance.go` (the allow-list),
`internal/internalapi` (`handler.go`, `operations.go`, `vms.go`,
`containers.go`), `cmd/skep-agent/main.go`.

### 7. Not built

The web pages, the time-bounded kill loop, and the no-quorum refusal on
the lab (9b-1b); HA (9c); the backlog rows of D37. Step 9b-1b is in
amendment 11.

### 8. Faults the model test found, and their fixes

The first 100,000-seed run of the model (D39) on the mover as first
committed found two faults; both are fixed, each with a fixed scenario
that fails without its fix:

1. **Two startable copies.** Right after `guest.owner` applied, A's read
   answered an older state (owner A, no move): A took it for an abort that
   had won, cancelled its leave and started the guest, while B activated
   its copy. On a node, two reads in flight at once (the follow loop's
   long poll and a step's read) can come back in either order. Every
   read of the mover now marks an answer older than one it has seen as not
   current, so no step is taken from it.
2. **A conversion that never ended.** A move taken up after a restart,
   whose abort lost to the owner change once the activation was no longer
   pending, asked `guest.to_replica` with no base. It now takes the base
   from the agent's leave row of the move.

### 9. The review's fixes (2026-12-24)

The review of the step's code found faults that the tests and the lab
could not show, because the fakes and the lab's hosts were kinder than a
real host. Each fix has a test that fails on the code before it
(`internal/guestmove/fixes_test.go` unless named otherwise). No entry, no
apply rule, no table, no gate rule and no order of an abort changed.

- **F1. The parent dataset.** `zfs rename` makes no parent, so on a node
  that never held a VM (or a jail) the activation failed after the owner
  had changed, for ever: the guest could start nowhere. The activation now
  makes `<root>/vm` or `<root>/jail` as a restore does (`PrepareRestore`),
  after the intent row and before the rename, safe to repeat. D17's check
  refuses beforehand a parent that exists and cannot be used
  (`parent_unusable`): its key is not loaded; it is encrypted and the
  replica is not, which ZFS refuses to rename; or `CheckJailsParent`
  refuses it.
- **F2. The disk quota.** ZFS refuses a `refquota` below what the dataset
  references, and a received copy can reference more than the original. The
  check refuses `quota_below_usage` before the owner changes; the
  activation itself never fails for it, but goes on without the quota
  (`quota_not_set` in the result, the audit and the log): a guest without
  its quota is better than a guest nowhere.
- **F3. The firmware.** The check existed and was not connected. It is,
  and it is asked before bhyve's, which is unavailable without the files
  and would hide the reason. `guestmove.New` refuses a missing check.
- **F4. A start waits for what passes by itself,** on both nodes: the agent
  not answering (or of another version, during an upgrade), a drain, a full
  queue, an agent shutting down, another task on the guest, an interrupted
  start. It asks every 5 s, at once after a task it waited for, for ten
  minutes at most. Maintenance is not waited for. On the old node a guest
  that stays down is named by the health check `moves`.
- **F5. A start that is owed survives a restart of `skep-api`.**
  `guest.leave.cancel` answers `start_due`: the guest ran before the move
  and does not when the row goes. The agent's tasks are the record (see
  the crash table); the cancel's result is read by its ID, because the
  agent's task list carries no results (found on the lab: the first
  build of this fix read the list). A cancel that found no row changed nothing and is
  passed over. An interrupted cancel is not taken as owing a start at that
  look; a mover that is still running, and knows that the guest ran, takes
  it as one.
- **F6. A cancel refused because the stop is under way** waits for that
  task's end and is asked again at once, not after 30 s. Whether the guest
  runs is read only after the cancel succeeded, by the agent itself.
- **F7. An accepted abort is kept:** the check of the abort and the mark
  "the owner entry is being sent" are one step under one lock.
- **F8. The index guard belongs to a cluster.** Section 8's first fix
  compared indexes across clusters: after a wipe and a join, or a restore,
  with `skep-api` not restarted, every answer looked old and the mover
  stood still. An answer of another cluster ID starts the guard again.
- **F9. "Not listed" is an answer.** Once B has completed the move and
  replicated the guest elsewhere, or deleted it, A's state no longer lists
  it: the owner change then goes on to `to_replica`, and an abort ends and
  leaves the row to D27. Both looped for ever before.
- **F10. A copy the target accepted succeeds** although its move ended
  meanwhile (`internal/replication/move_test.go`). It was counted as a
  failure of the guest's replication.
- **F11. `starting` is shown only for a guest that ran.**

The model test (D39) gained stops that take time, starts that are refused
or dropped for a while, B's operator changing the target or deleting the
guest right after the move, and a node without the parent datasets; and
the end condition that a guest that ran before runs after, on whichever
node owns it. Two exceptions remain and are counted: the operator deleted
it, or `skep-api` stopped when a later task than the cancel was the
guest's newest (F5 leaves such a guest alone; an interrupted start is such
a task).

## Amendment 10 (2026-12-24, Accepted)

**Status: Accepted** (Andy, 2026-12-25, by sending the prompt of its merge
run). It corrects a fault of amendment 9 as built. No
decision of Part A, C1 to C14 or amendments 1 to 9 changes, and no entry
type, apply rule, migration, gate rule or order of an abort does.

### 1. The fault

A planned move could leave the guest running on both nodes. The mover asked
whether the guest was in state `running` and took every other state for
stopped. A guest that is `stopping` or `starting`, a VM in `failed` with a
live instance, or one in state `unknown` can still run and write. The mover
then made no stop, took the last copy of a live guest, and changed the
owner; the target started its copy. Nothing after that looked at the guest
until `guest.to_replica`, which refused it when it was too late.

An operator reached it with ordinary commands:

- **a VM whose stop had timed out,** then moved. Such a VM stays `stopping`
  with its bhyve alive. Both copies ran, without end, and the API could no
  longer stop the old one: a guest's actions go to its owner;
- **a stop asked while the move copied the guest,** which the agent accepts.
  Both copies ran for as long as the shutdown outlasted the last copy, and
  what the guest wrote in that time was lost.

It was found by reading and shown in the model test, not seen on a host.
The model had missed it because its agent knew only "runs" and "stopped".

### 2. The fix

- **The mover** reads the guest's state. Before the last copy only `stopped`
  counts as stopped; every other state, one it does not know included, is
  active. It waits for a stop already under way (ten minutes at most), then
  stops the guest, then forces a VM off. If the guest is still not stopped,
  the move aborts before `guest.owner` (`stop_failed`, or `stalled` when the
  ten minutes ran out). This is about a stop begun once the guest is marked
  as leaving. While a stop task still runs when the move begins,
  `guest.leave` is refused as before and the move aborts (`leave_refused`);
  the guest is left stopped, as the operator asked.
- **The agent** refuses the last copy by itself. The request for it carries
  `last_copy`, from `skep-api` to its own agent only; no message between
  nodes changes. Before the snapshot the agent looks at the host, as
  `guest.to_replica` does, and answers `move_refused`, reason `running`, if
  the guest is active; the move aborts (`copy_failed`). A guest with a
  `leaving` row cannot be started, so it stays stopped from there. The copy
  made while the guest runs is not affected.
- **A start owed after an abort** waits for a stop that is still going on.
  An abort during a VM's shutdown, with the agent stopped in between, found
  the VM still active, owed it no start, and left it down when it powered
  off. `guest.leave.cancel` now answers `start_due` also for a guest that
  ran before, is active, and whose `desired_state` is `stopped`, and says
  `stopping` with it. The mover
  waits until it has stopped, ten minutes at most, and only while that
  cancel is the newest task on the guest; then it starts it. A guest that
  still runs after that is left running, and this is logged. A jail did not
  have this fault: the agent finishes an interrupted stop before it answers.

### 3. What this does not cover

A compromised `skep-api` can leave `last_copy` out: the agent's refusal
guards against a mover that is wrong, not one that lies. What such a
`skep-api` can do is in amendment 9, section 5.

### 4. Tests

The fake agents now report the real agent's states: a VM's shutdown goes on
after its task has timed out or the agent has died, and a VM can ignore the
request. The model test (D39) gained those states, an operator's stop at any
moment of a move, and the condition that the guest is never active on two
nodes, nor on the old one once the owner has changed.
`TestMoveModelWithoutTheFix` takes the fix out again: without either half
the model finds the fault, and each half alone keeps it away.

**On FreeBSD (2026-12-25, build 2bb6841, three lab hosts).** The hosts
themselves were read about four times a second. In no case was the guest
active on two nodes, or on the old one once the owner had changed. A jail
whose operator's stop outlasted the copy by 12 s was waited for, and only
then copied a last time. A VM frozen with SIGSTOP, left `stopping` by a stop
that had timed out, got the move's 90 s and was then forced off in 5 s. It
was gone from the old node 1.0 s before the owner changed. A move begun while
a stop ran aborted `leave_refused`, and the jail stayed stopped. The agent
killed with `kill -9` during a VM's shutdown was back after about 5 s; the
guest was asked again and shut down by itself, with no force-stop (section
5). The faults themselves were not reproduced on a build without the fix.
Each case ran once:
[9b1b-active-2bb6841-20261225.md](../../tests/integration/replication/results/9b1b-active-2bb6841-20261225.md).

### 5. The agent restarts while a VM shuts down

A VM's shutdown outlives the agent, but the stop task that waits for it
does not: it ends `interrupted`. The mover took that for a stop that had
failed and forced the VM off at once, although the guest had had only part
of its time. Its disk was then copied as after a power cut. No second copy
ran. The fault is older than this amendment.

- **The same graceful stop is submitted again, with its full time,** when
  the guest is not stopped yet. It makes no difference whether the agent
  died or was restarted in order.
- This happens at most three times in one move, and not once the step's ten
  minutes are over. After that the VM is forced off as before.
- Every other failed stop goes on as before, and so does a jail's: the agent
  finishes an interrupted jail stop before it answers.
- The guest gets one power-button request in all: a VM's runner does not
  pass on a second one. The new stop gives the shutdown time.

The model test has the condition that the move forces no VM off before a
graceful stop had its full time (or was interrupted four times). It found
the fault in 11 of 2,000 seeds before the fix.

## Amendment 11 (2026-12-25, Accepted)

**Status: Accepted** (Andy, 2026-12-25, by sending the prompt of its merge
run). It adds the second half of step 9b-1. No decision of Part A, C1 to C14 or amendments 1 to 10 changes. No entry type, apply rule,
migration, gate rule, route, message between nodes or order of an abort
does either.

### 1. What this step builds

- **The Move card** on a guest's page: the replication target, whether its
  replica is ready, how the last move ended, and the move itself
  (`ha:manage`). A guest with snapshots of its own is moved only once its
  name is typed: `discard_snapshots` is never sent otherwise.
- **The notice** at the top of the page while a guest moves: the steps, the
  present one with its message and how long it has lasted, and the abort
  while the owner has not changed.
- **The page follows the guest** to its new node without a reload, and sends
  nothing more to the old one. While the new owner activates the guest and
  refuses to read it, the page keeps its last data, for 60 s at most.
- **After a move** the page does not call the guest protected until the old
  node has reported its replica ready.
- What the agent refuses while a guest moves is disabled, with the reason.
  Stop and Force stop stay.
- `api/openapi.yaml` documents `moving` on a VM and a container. The agent
  has given it since amendment 9.

### 2. Five faults of the mover

- **A stop the agent did not take now** (no answer, another build, a full
  queue, draining) counted as a stop that had failed. A VM was then forced
  off although it had never been asked to shut down, and a jail's move
  aborted. The same graceful stop is now asked again, for the step's ten
  minutes. That holds for an agent that is down too: the mover reads the
  guest's state before each request, and a read without an answer is
  repeated in the same way. A force-stop follows only a graceful stop that
  the agent accepted.
- **A start of a guest that was already `starting`** was refused, and the
  move ended with `start_failed` although the guest came up. The mover waits
  for it now.
- **An abort was seen microseconds late** by the step that stops the guest,
  because the step's context is ended in another goroutine. When the agent
  restarted in that window, the guest was asked for one more graceful stop,
  and the abort waited for it. The step now looks at the run's own context
  after each stop request. The abort still says `operator`.
- **A second request for the same guest was refused with the wrong reason**,
  `busy` ("another move") instead of `moving`, while the node's own copy of
  the cluster state did not have the move yet. The check that a node runs one
  move at a time now looks whose move it is: the guest's own, or the end of
  its last move that is still being finished, is `moving`; another guest's
  is `busy`.
- **A move asked for just after quorum was lost hung** for as long as the
  client waited, and would have begun had quorum come back meanwhile. The
  first entry is now repeated for at most 10 s, with pauses of at most
  500 ms, and no longer once this node's own quorum check says no. Then the
  answer is `503 no_quorum`. Its outcome is `not_written` only when every
  attempt was answered with a code that proves it (`no_leader`,
  `not_leader`, `not_committed`), else `unknown`: the entry may still apply.
  If it does, no run here knows the move, and the mover's loop aborts it
  (`restarted`) as it does after a restart of `skep-api`; the guest is never
  stopped. The later entries of a move are repeated as before.

None of them could leave two running copies. The model test refuses stops at
random now, lets a first entry go without an answer, and lets one apply after
the mover gave up; its conditions are unchanged. A new test shows that a leave row
of another cluster is left alone and named by the health check.

### 3. What the lab showed

Build `8e39702` on smith, langrishe and star, 2026-12-25
([results](../../tests/integration/replication/results/9b1b-8e39702-20261225.md)).
No guest ran on two nodes, was startable on two, or lost data. The guests
had no NIC, and the VM no operating system.

- **The pages** did what section 1 says: the card, the notice, the abort, a
  guest with a snapshot, a stopped VM, and the page following the guest.
- **The kill loop:** `skep-api` or the agent was killed 48 times, on the old
  or the new owner, at every step of a jail's move. Each move ended by itself
  as designed, completed or aborted, with the jail running on one node.
- **Without quorum:** with the old owner cut off after the jail had stopped,
  the move waited, the jail ran nowhere, and the move completed once quorum
  was back. With the target cut off, it aborted and the jail ran again.
- **A jail's shutdown when the agent dies:** the first `jail -r` goes on, and
  the new agent starts a second one beside it. The jail's shutdown scripts
  run twice; none was cut short.

That check also showed the last two faults of section 2. Both were then
fixed and checked on build `925db66` the same evening
([results](../../tests/integration/replication/results/9b1b-fixes-925db66-20261225.md)):

- **A second request for the same guest** was refused with `moving` each time,
  on the page in plain words and six times without it. Four of the seven
  requests were refused by the check of the move slot, before the node's own
  copy of the cluster state had the move.
- **A move asked for just after quorum was lost** was answered `503 no_quorum`,
  `not_written`, after 2.7 s, and at once when `skep-api` had noticed the
  loss. The guest ran on, and no move began when quorum was back.

Not seen on the lab: the outcome `unknown`, and an entry that applies after the
mover gave up. Both are tested on the real state machine only.

### 4. Not built

High availability and its page (9c). The API gives no time for the last
move, so the card does not say when it was ([backlog](../backlog.md)).

## Amendment 12 (2026-12-26, Accepted 2026-12-28)

**Status: Accepted** (Andy, 2026-12-28, by sending the prompt of its merge
run).

Step 9c-1a: every member holds a lease that only a leader with a proven
majority can grant; the root agent asks its own node's `skep-cluster` for it
every second and keeps a deadline that is shown and that **nothing acts on
yet**; and the agent sees for itself, in the cluster's state, that it may
activate a replica, give a leaving guest back, or turn a guest into a
replica. The facts it rests on:
[9c1-facts-20261224.md](0014-evidence/9c1-facts-20261224.md) (F1 to F6, C1
to C8) and [9c1a-facts-20261226.md](0014-evidence/9c1a-facts-20261226.md).

### 1. Andy's decisions of 2026-12-26

- **A1. The paused host.** The corrected numbers (section 5) are accepted
  and documented plainly. HA on a host that is itself a VM is
  **unsupported outside a lab**. The HA page and `skepctl` will say so when
  they come; it is not `degraded` health. This changes his answer C13 of
  2026-12-07.
- **A2. Step 9c-1 is split** into 9c-1a, this one, and 9c-1b: `guest.ha`,
  the start rule, the hard stops, the clock-jump rule, `ha_lease` in health
  and the upgrade's refusal.
- **A3. At a fence, jails are killed at once**, as VMs are (9c-1b).
- **A4. While the agent gets no answer from `skep-cluster`** (stopped, older,
  no current state), the activation, the cancel of a leave and the sweep's
  finishing do nothing and are tried again: a guest in the middle of a move
  stays down longer rather than starting on a guess.

### 2. The lease between the nodes

The package `internal/cluster/lease` holds the logic; `skep-cluster`
connects it. B3's R (5 s), L (35 s), C (a renewal at most 3 s, one
confirmation 2 s) and Q (1 s) are built, without a setting. S, W, M and the
fence times are not.

- **`lease-renew`** has an empty body; the node is the calling key's. The
  leader reads its clock first, refuses at once what it cannot grant (it
  does not lead or has not passed its barrier, its state machine is stopped,
  the caller is no `member`, the cluster is below level 2), and else queues
  the request for the next round. **`lease-confirm`** is answered from
  memory, also by a node whose state machine is stopped.
- **A round** asks the other voters of the latest configuration with new
  requests. It ends when a majority has said "term T, and you lead", the
  leader counting itself if it is a voter, or when that cannot be reached
  any more: a dead voter costs a healthy cluster no time. The leader then
  looks again whether it leads in T. An answer with a higher term ends the
  round without a grant. Requests received during a round wait for the next.
- **The holder** counts from its own clock before it sent, asks again 5 s
  after the start of the last granted renewal, 1 s after a failure, and at
  once when it learns of another leader. The lease is in memory only.
- **No wall-clock time** is in a message or a comparison: the clock is a type
  of its own, made from the monotonic reading.
- **A grant carries no guest list and no pause.** They come with 9c-1b,
  whose build every node then gets together.
- **During an upgrade** an older leader answers `lease-renew` as an operation
  it does not know, and older voters confirm nothing: no lease, reason
  `refused` or `no_majority`, until enough nodes run this build. The older
  node logs a refused operation about once a second for each upgraded one.

### 3. Why `current` is not enough, and what `confirmed` says

`ha-read`'s `current` says that the node has applied what it knows to be
committed. That can be little: a node that is cut off says it for as long as
it is cut off, and a node that has just started again can say it for a state
older than one it has already shown, because a new leader may know a lower
commit index than another node did (facts, section 1). For the cancel of a
leave the state before a move looks like the state after an abort.

**`confirmed`** is true when the node holds a lease now, its library's
commit and applied indexes are at or above the commit index in that lease,
and the state read after that is `current`. A confirmed state holds at least
everything that was committed when the round that granted the lease began.
"When the grant was written" cannot be proved: a newer leader can be elected
in between. `current` keeps its meaning, and `skep-api` goes on using it.

So **an answer in A4's sense is a confirmed one**. When quorum is lost right
after a move was aborted, the guest stays down until quorum is back.

`ha-read` is open to root now, and the new operation `lease` to root alone.

### 4. What the agent looks at

| What | Goes on only when a confirmed answer shows |
|---|---|
| `guest.activate`, before its row is written and again before a row it finds is finished; the sweep's `activating` row | this node owns the guest, and the activation of this move is pending (in the task, at this base) |
| `guest.leave.cancel`, when there is a leaving row | this node owns the guest, no activation is pending, and the row's move is not under way |
| `guest.to_replica`, before the row becomes `converting` and before a `converting` row is finished; the sweep's `converting` row | another node owns the guest, or it is not in the answer |

A leaving or converting row must be of the answer's cluster. Without such an
answer a task asks every second for at most 10 s and then fails with
`cluster_state_unknown` (503); the mover asks again after 5 s, and its step
says "waiting for the cluster's state". A mover whose own `skep-api` has no
current state waits there and never asks the agent, as when the node's
`skep-cluster` is stopped: the step says those words only in the other cases,
where the state is current and not confirmed. A confirmed answer that says
otherwise is a refusal, and nothing is changed: `activation_refused` with
reason `not_pending`, `move_refused` with `move_open` or `still_owner`. The
start sweep asks once, for 3 s at most, before the socket is served; a row
that only waits is looked at again every 5 s.

**Why a state that is confirmed but up to 35 s old is enough.** In one
process the state never goes back, and a process that starts again has no
lease until a new one, whose index covers what was committed before.

- *The activation:* only `guest.activated`, written by this node after the
  task succeeded, ends a pending activation. An older state can miss one,
  and refuses then; it cannot show one that is over, because the guest can
  come back here only through a conversion, before which this agent saw a
  state without it.
- *The cancel:* the leaving row was written after `started` was committed,
  so a confirmed state holds `started`. If it shows the move over, `ended`
  is in it, and the state machine refuses every later owner entry of that
  move.
- *The conversion:* a guest that has left this node comes back only by an
  owner entry that needs a ready replica here, so after the conversion.
- *A recover that loses entries* can still mislead all three: a state that
  has lost the owner entry shows the old node as the owner while the new one
  has activated. That belongs to 9c-4 (B13), with `stand-down`.

**The mover's one change of judgement.** The model of a move found that a
`skep-api` that had taken an old state for an aborted move asked for the same
refused cancel for ever, and never for the conversion that was due. When the
agent answers `move_open` or `still_owner`, the mover now leaves the row to
its next look at the agent's rows. The order of an abort is as it was: the
entry, the state seen, the cancel, the start. For this, and for D12's
refusals to be readable, the API now shows the detail `reason` of a failed
task with the codes `move_refused`, `activation_refused` and
`cluster_state_unknown`; it is one of a few fixed words.

**A limit: a node that leaves the cluster in the middle of a step.** If the
agent stopped between the renames of an activation or a conversion, and the
node was then removed from the cluster or wiped into another one, no
confirmed state of the move's cluster ever comes, and the row is never
finished: its datasets stay where the step left them, neither guest nor
replica. Before this step the sweep finished such a row on its own records.
Nothing is destroyed, and the health check `moves` says that the state will
not come. No command of Skep's clears it (`docs/backlog.md`).

**What a compromised `skep-api` can still do.** It can no longer make its
node's replica startable beside a running guest, nor give a guest back in
the middle of its move: amendment 9, section 5's gap is closed. But the
state machine asks for no proof that the old owner's agent holds the guest
as leaving. **The owner's compromised `skep-api` can write `started` and
`guest.owner` without asking its agent for the leave; the target then
rightly activates its replica, and the guest stays startable, and running,
on its old node.** The look on the target cannot see that. Closing it needs
the old agent to stop a guest that a confirmed state gives to another node;
B4 has that rule for HA guests only (`docs/backlog.md`). **Amended (amendment
13):** the old agent names such a guest and refuses its start; it stops it
from 9c-1b2.

**What a compromised `skep-cluster` can do to the agent now:** B1's accepted
risk, with `ha-read` beside the lease. It can say that an activation is
pending, a move over or another node the owner, and with the help of its
node's `skep-api` get the agent to act on it; or say nothing, and moves
wait. It cannot make the agent do anything alone, except finish an
`activating` or `converting` row that is already there. The agent believes
only a socket whose server has the `skep-cluster` account's UID, checked on
every connection before a byte is sent, and refuses a lease above 35 s.

### 5. B4 and B5, corrected by the lab

- **The paused host (F5).** All clocks of a paused VM stand still alike, so
  neither the deadline nor the clock-jump rule sees the pause. "Both copies
  run for up to about 6 s" is wrong. The case needs a pause longer than about
  52 s (B3: the fence time is 52 to 60 s after the loss), or a node that is
  cut off and besides paused for longer than its slack, 15 s if only the
  watchdog ends its guests and 25 s otherwise. After the thaw the old copies
  run on **until the node hears from the cluster**: with the same leader at
  most 9 s (R + C + Q); with another one up to 10.24 s of Raft's back-off,
  then a renewal and the agent's question, about 14 s; then the hard stop.
  If it hears nothing, they run until its lease ends by its own clock: **up
  to 35 s, or 45 s if only the watchdog ends it.** No disk is shared, so
  nothing is corrupted: what the old copy still writes stays in the copy
  that is set aside. Two guests with one MAC and IP address answer
  meanwhile. Only hosts that are VMs themselves, or that suspend, are
  affected. A leader or a voter that is paused does no harm.
- **`jail -R` (F2)** sends SIGTERM and waits up to 10 s. A stubborn jail
  would end about 0.02 s after the deadline, and only about 2 s before the
  watchdog's earliest reset (12 s after the hard stop begins). K2 holds by
  far. For 9c-1b: the system call `jail_remove(2)`, to be measured.
- **A forced VM stop (F3, C1)** took 5.02 s at the most, but the code gives
  no bound: its 5 s begin when `bhyvectl` has returned. For 9c-1b: the timer
  starts with the request, and the agent's own kill at 6 s checks first what
  command the PID has.
- **bhyve outlives its runner (F4).** The fence goes by what exists on the
  host, never by the recorded state.
- **F1** confirms B1's peer check, and **F6** B3's clock rates by far.

### 6. C2 to C8 of the facts file

- **C2, C7:** an agent check can not be critical today; `ha_lease` needs that
  change (9c-1b). L2 is answered (F5).
- **C3. Proposal, to be decided in 9c-1b:** the index of the owner entry is
  kept beside the guest's HA setting.
- **C4:** a lease's index is the library's commit index, never `ha-read`'s,
  which counts settings changes.
- **C5. Proposal, to be decided in 9c-1b:** a guest's own reboot is no start
  and needs no lease; the hard stop must then end the runner too.
- **C6. Proposal, to be decided in 9c-1b:** the leader counts the voters
  before it proposes `guest.ha`, since the apply rule cannot see them.
- **C8** is stale line numbers; the names hold.

### 7. What the lab showed

The build `0.3.0-dev+578f266` ran on the three lab nodes on 2026-12-26
(`tests/integration/cluster/results/9c1a-578f266-20261226.md`).

- **The lease.** In ten minutes at rest every node held one throughout, with
  never less than 29.6 s left. With the leader stopped (three times) or cut
  off, the others never fell below 23.9 s; K5 allows 15 s. A node that was
  cut off lost its lease 31.4 s after the cut, and a cut-off leader granted
  nothing more, to itself neither; its last lease ended 28.3 s after the new
  leader's first grant was asked for. **Both cut-off nodes went on saying
  `current`** in every reading after that, and `confirmed` in none.
- **The hole is closed.** An activation that no move had ordered was refused,
  and so was a cancel in the middle of a move. With `skep_cluster` stopped,
  the activation gave up after 10 s. Nothing had changed after any of them.
- **When the new owner's `skep_cluster` is away** (three tries), the guest
  was down on both nodes until the service was started, and then ran on the
  new owner 8.3 to 10.9 s later by itself. The mover waited there: its own
  `skep-api` had no current state, so the agent was never asked.
- **After a restart of `skep_cluster`, the agent can show more time than it**
  for up to a second: the new process answers `starting`, and the agent still
  counts a lease that the process before it was granted. Seen in 3 readings.
  That lease was rightly granted and ends when it would have.
- **A fault, found there and fixed: the codes did not reach the mover.** The
  move's tasks failed with an error of a type that the task engine did not
  pass on (`models.Error`; it knew `tasks.Failure` only), so the API and the
  mover saw `task_failed`, "see the agent log", without code or reason, since
  step 9b-1a. The refusals themselves held. But the mover asked again only
  after 30 s instead of 5 s, never said that it waits for the cluster's
  state, and never judged a row again as section 4 says. The model did not
  see it because it handed the codes over by a rule of its own.
- **The fix.** The engine passes a `models.Error` on for every task type: its
  code, its message and its details, as a `tasks.Failure` with the same three
  (`FailureOf`, `internal/tasks/errordetails.go`). The API shows only the
  details listed for the code; the whole error goes to the agent's log. A
  cancel, a shutdown and a timeout still win. The model of a move uses the
  same function, and the four tasks are tested through the real engine and
  the agent's own HTTP API, read by the mover's client
  (`internal/guestmove/engine_test.go`).
- **The fix on the lab**, build `0.3.0-dev+ca2424e`, 2026-12-28
  (`tests/integration/cluster/results/9c1a-fix-ca2424e-20261228.md`): the task
  API said `activation_refused` with `not_pending`, `cluster_state_unknown`
  with `not_confirmed` after 10 s, and `move_refused` with `move_open`, each
  with its words, and nothing had changed after any of them. After an abort
  while the guest stopped it ran again 0.46 s later; with the new owner's
  `skep_cluster` away for 40 s it ran there 9.3 s after the start. The step's
  words and a row that is judged again did not occur: they are tested without
  a lab only.

### 8. Not built

HA for a guest, `guest.ha` and its lists in the grant, the start rule, the
hard stops, the clock-jump rule, the watchdog, `ha_lease` in health, the
upgrade's refusal, `stand-down`, and failover. No entry type, apply rule,
feature level, snapshot format, migration or public route changed.

## Amendment 13 (2026-12-30, Accepted 2027-01-01)

**Status: Accepted** (Andy, 2027-01-01, by sending the prompt of its merge
run). It records Andy's decisions of 2026-12-29 and what step
9c-1b1 builds: HA can be turned on and off for a guest, and the agent starts
an HA guest only on the node that owns it and holds a lease. **Nothing in
this step stops a guest.** The facts it rests on:
[9c1b-facts-20261226.md](0014-evidence/9c1b-facts-20261226.md) and
[9c1b1-facts-20261230.md](0014-evidence/9c1b1-facts-20261230.md).

### 1. Andy's decisions of 2026-12-29

- **Q1.** 9c-1b is split. 9c-1b1 is this step; 9c-1b2 has the hard stops and
  the fence, `ha_lease`, the upgrade's refusal and the host's shutdown.
  `meant_to_run` and its writer move to 9c-3: nothing reads it earlier.
- **Q2. The gap of amendment 12, section 4.** A guest that a confirmed state
  positively gives to another node is refused its start and named in health
  (this step), and stopped (9c-1b2). Never on "absent". Its data is neither
  deleted nor converted. After a cluster recovery it is only named.
- **Q3.** A node that runs HA guests without a lease is degraded, not
  critical (9c-1b2).
- **Q4.** At a host's shutdown a script of its own stops the HA guests;
  `service skep_agent restart` leaves guests alone (9c-1b2).
- **Q5.** While HA is on, replication off or another target is refused,
  except when the target is no longer a member. A lost replica, a missing
  bridge, a removed target or fewer than three voters leave HA on, and health
  says "not protected". HA is never turned off by itself.
- **Q6.** C5 (a guest's own reboot is no start) and C6 (the leader counts the
  voters) as proposed in amendment 12, section 6. C3: X2 below.
- **Q7.** The watchdog's report to the leader is 9c-3's. Until 9c-2 HA needs
  `ha.allow_without_watchdog`.
- **Q8.** A restore over the original is refused while HA is on.

Further, approved by sending the step's prompt:

- **X1. No guest lists in the lease** (B2 step 4, B4). The agent reads
  `ha-read` and accepts a confirmed answer only, as amendment 12's look does:
  one source, one rule, and the leader has nothing to compute.
- **X2. No `ha_index`; C3 is not built.** The index told an old list from a
  new one. A confirmed state does not go back in one process, and says itself
  who the owner is.
- **X3. The agent's flag has a table of its own**, not a column of the
  guests' rows: a restore over the original writes those rows anew.
- **X4. The agent raises the flag by itself** when a confirmed state shows HA
  on for a guest it owns. It never lowers it by itself.
- **X5. A guest with HA on cannot be deleted.** Otherwise a node lost between
  the delete and the inventory's entry would have its deleted guest started
  elsewhere, once 9c-3 exists.
- **X6. `skep-agent ha clear GUEST`**, for root on the host, lowers the flag
  of a guest whose cluster can no longer say anything (the node was removed
  or wiped, or a recovery lost its owner). Without it such a guest could be
  neither started nor deleted.
  **It is refused with `cluster_state_unknown` while the cluster says nothing
  now** (changed after the review, 2026-12-30). A node that is cut off, or whose
  `skep_cluster` is stopped, is where an administrator meets "it does not start"
  and tries it, and where other nodes may start the guest from 9c-3 on. The
  mark goes only when this node was removed; when it is in another cluster than
  the row's and not joining, confirmed or not; or when a confirmed answer of
  the row's cluster shows anything but this node as the owner with HA on (that
  is `ha_refused`). Joining, stalled, not confirmed or no answer: the mark
  stays. No switch passes over it.

### 2. The cluster's state

- **`guest.ha`**, version 1, feature level 2: `guest_id`, `on`. The owner's
  node writes it, actor `user:NAME`; `skep:ha` may write an off only.
- **On** is refused at apply unless the guest exists, the origin owns it, it
  is not moving and has no activation pending, its replication target is in
  state `member`, and that target's replica is ready with no bridge missing.
  **Off** needs the first three only. The same value is unchanged.
- **`guest.replication`** off, or to another target, is refused (`ha_on`)
  while HA is on, unless the target is no `member`. This changes the rule of
  an existing entry in place: level 2 is not released, no log holds a
  `guest.ha`, and a build without it stops at that entry.
- HA travels with the guest through `guest.owner` and stays on through a lost
  replica and a removed target.
- **The leader counts the voters** of its latest configuration before it
  proposes an on: fewer than three is refused, reason `voters`. The apply
  rule cannot see them. After an unknown outcome no refusal proves that the
  entry will not come (section 4).
- **`ha-read`** gains each guest's `ha`, the `epoch`, and `applied`, the last
  entry the copy holds. Its `index` counts settings changes only, so an entry
  that changed nothing cannot be waited for by it.

### 3. The agent

- **Migration `agent/0010`:** `guest_ha` (the flag, `pending` or `on`) and
  `guest_elsewhere` (the finding). A flag in either state makes the guest an
  HA guest for the agent. Both rows go in the transaction in which the
  guest's rows go; an activation writes the flag, when the answer it was
  judged by shows HA on, and removes the finding.
- **`guest.ha.set`** on the guest's own resource. `pending` needs a lease with
  more than 15 s left and the exception. `off` asks for at most 10 s until a
  confirmed state shows this node as the owner and HA off.
- **The start rule.** `vm.start`, `vm.restart`, `container.start` and
  `container.restart` of an HA guest go on only while the lease has more than
  15 s left **and** a confirmed state shows this node as the owner; the lease
  is looked at once more after that answer. Otherwise `ha_no_lease` (503),
  `cluster_state_unknown` (503) or `ha_not_owner` (409). A restart is judged
  before its stop, so that a refusal leaves the guest running, and again
  before its start. A guest's own reboot is no start. A guest without a flag
  starts as ever, and nothing is asked of the cluster.
- **The regular look**, every 10 s and once before the socket is served: the
  agent lists its guests first and reads the state then. HA on here: the flag
  is on. Owner here: a finding goes. **Owner another node, and no move row: a
  finding.** Absent: nothing.
- **Each write of the look checks again** in its transaction that the guest
  is here, has no move row, and has not changed since it was listed. The last
  part is stricter than decided: with the first two alone, a guest that left
  and came back between the list and the write would get a false finding. It
  is a count in memory, by guest, of its activations, conversions and changes
  of the flag.
- **The finding** refuses the four starts (`guest_elsewhere`, 409) for every
  guest, HA or not, also without quorum. A running guest is left running
  until 9c-1b2. It is ignored when this node is in another cluster than the
  row's. **With an epoch above 1 it is named and refuses nothing, for the
  rest of such a cluster's life, until 9c-4 settles it.** The epoch is the
  last answer's, in memory: an agent that has just started refuses until
  `skep-cluster` has answered. `ha_not_owner` still holds for an HA guest
  there; X6 is its way out.
- Restore over and delete are refused (`ha_on`) while a flag stands.

**Why a confirmed answer is enough for the start rule.** A guest leaves a node
in two ways. By a move, which that node's own agent holds with a row, and
which it saw begin. Or, from 9c-3 on, by a failover, whose entry is written
only after every lease of that node has ended; a lease the node gets later
comes from a round that began after that entry, and a confirmed state holds
everything committed before the round. This holds **provided that the leader
grants that node nothing from the fence time, rounds already running
included, until the last failover entry of its guests is committed: a duty of
9c-3.**

### 4. `skep-api`

- `GET` and `PUT /vms/{id}/ha` and `/containers/{id}/ha`, on the guest's
  owner. A read needs the guest's read permission and no quorum; a write
  needs `ha:manage` and quorum. HA and replication of one guest are changed
  one at a time.
- **On:** the conditions; the flag `pending`; the entry; the wait until this
  node's copy shows it. **Off:** the entry, the same wait, the flag's end.
  Every cut between two steps leaves either HA off, or a flag that is too
  much:

| Cut after | In the state | On the host | What settles it |
|---|---|---|---|
| on: the conditions | off | no flag | nothing to do |
| on: the flag | off | `pending` | an off entry of the round's own, then the flag's end |
| on: the entry was sent, no answer | off, or on later | `pending` | if the on is seen: nothing, HA stays on. Else the same, but not before the on can no longer come (below) |
| on: the entry | on | `pending`, then `on` | the agent's look |
| on refused | off | `pending` | the request ends the flag; if it cannot, or an attempt before it had no answer, the round |
| off: the entry | off | `on` | the round ends the flag |
| off: the entry was sent, no answer | on or off | `on` | if off: the round. If on: HA is still on, as the answer says that it may be |

- **The settling round** runs at the start and every 30 s. **An on is never
  repeated after a restart:** an off may have come in between. It needs a
  confirmed state (a cut-off node's copy stays current, and the agent's task
  would hold back the guest's stop for 10 s in every round).
- **An on may reach the leader after an off that was sent later.** A leader
  reads a request for up to 30 s after the connection, also when its sender
  has gone, and the operation ID of a refused entry is not remembered. So no
  flag goes, by a round, a refused on or a user's off, in the first 30 s of a
  `skep-api`, or within 30 s of an on of unknown outcome; a user's off waits
  for that. And
  a request whose caller has gone while the connection was made is not sent.
  This is stricter than decided (D16: the off entry alone; D5: a refusal at
  apply is final).
- **A replica is discarded only after the check:** the replication change
  asked the old target to discard its replica before its entry was judged. It
  is refused first now, also while only a flag stands, or while the agent
  cannot say whether one does.
- A move of an HA guest is refused (`no_watchdog`) when the target's agent has
  no exception. The mover waits out `ha_no_lease` and
  `cluster_state_unknown`, also as the code of a failed start, and still
  starts such a guest after a restart of `skep-api`.

### 5. Health

All degraded, none critical. The agent: `ha_watchdog` while the exception is
on; `guest_elsewhere`; `ha_flag`, a flag that has stood for 2 minutes against
a confirmed state, or on a node that was removed or is in another cluster.
`skep-cluster`: `ha_unprotected`, once HA without a possible failover has
lasted 2 minutes. `skep-setup upgrade` accepts the agent's three and prints
them.

### 6. One deadline for a peer dial

Connecting, the handshake and the accepted byte had the full time each, so a
renewal could take 9 s and not 3 (K5). They share one deadline now, in the
dial with the cluster's keys and in the one that probes them.

### 7. What the model test covers, and what it found

HA on and off, the flag, the look and the finding are in the model of a move,
over the real state machine, the agent's and `skep-api`'s real services.
Beside the old conditions: no honest guest ever has a finding; at the end the
flag and the state agree; an HA guest starts only on its owner; an HA that was
turned off does not come back; a flag goes only when the state shows HA off;
while the state shows HA on, the owner has the flag.

It found three faults of this step before the lab did: the agent refused the
operation IDs that `skep-api` makes, so HA could never have been turned on; an
entry that changed nothing left `skep-api` believing its copy was behind for
good; and a start owed after an aborted move was forgotten when it had failed
for want of a lease and `skep-api` then started again.

It had taken for granted that entries reach the leader in the order in which
they are sent. The second reviewer saw that they need not (section 4). Since
then one entry in ten may arrive late, or not at all, and one seed in four has
HA changed before the move while `skep-api` is killed; without the wait of
section 4, or with a refusal taken as final, the model fails.

### 8. Duties left to later steps

- **9c-1b2.** Without lists a renewed lease no longer says what a node owns.
  So it looks at once when a lapsed lease returns, and about every second
  while HA guests run; it takes the longer time after a pause into amendment
  12, section 5's numbers; and it decides what a lease without a confirmed
  answer means (a node whose state machine is stalled keeps its lease). Its
  fence covers a guest that is starting: up to 90 s lie between the start's
  check and the running guest.
- **9c-3.** The leader grants a fenced node nothing (section 3), and the
  set-aside of an old copy removes the rows of both tables.
- **9c-4.** Findings and the epoch.

### 9. What stays open

- **A compromised `skep-api` that turns HA on without the flag** is caught
  within 10 s by the look, and not if the node is cut off in those 10 s.
- **A finding is missed** when the agent or `skep-cluster` was down until the
  new owner changed its replication target: the guest is then absent from the
  old node's answer, and absence proves nothing.
- **No command resolves a finding** (`docs/backlog.md`, 9c-4).
- **A node that does not know that it is out keeps its marks.** One that was
  removed while it was down, or that `recover` dropped, still answers for its
  old cluster and is never confirmed: `ha clear` is refused there until
  `skep-cluster leave --wipe`, after which it is in another cluster. It must be
  wiped anyway before it returns (`docs/backlog.md`, 9c-4). There is no `leave`
  without a wipe.
- **Root on the target can still discard a replica** over the agent's own
  socket, HA or not; `ha_unprotected` then says so. The target's `leave` and
  its removal leave the replica where it is, and HA on.
- **Do not change an HA setting while the cluster's nodes run different
  builds.** A build without `guest.ha` stops at the entry.

### 10. Not built

Any stop of a guest because of a lease or an answer, `ha_lease`, the clock-jump
rule, the upgrade's refusal, the host's shutdown, the watchdog, failover,
`meant_to_run`, start at boot, the cluster's pause and `ha.resume`.

### 11. What the lab showed (2026-12-30)

On three FreeBSD 15.1 nodes, with a jail and a VM without an operating system
([results](../../tests/integration/cluster/results/9c1b1-1ff6f32-20261230.md)):

- HA on and off never touched the guest, running or stopped. Without the
  exception it is refused `no_watchdog`.
- Without a lease a restart was refused before the stop, and both guests ran
  on. After `skep_cluster` was started, a start went through 7.5 s later.
- `skep-api` was killed six times inside a change. State and mark agreed 0.2
  to 31.5 s after it was back; the long ones are section 4's quiet time.
- A move of the HA jail took as long as before (down 3.3 s and 2.8 s).
- **The gap.** With `skep-api` down on both nodes the old owner's agent had
  the finding 1.3 s after the entry, and refused the start as root with and
  without `skep-cluster`.

**The fixes after the review (2026-12-31,
[results](../../tests/integration/cluster/results/9c1b1-fixes-9bcc47c-20261231.md)):**
`ha clear` was refused with `cluster_state_unknown` with `skep_cluster`
stopped on the node, and with it stopped on the two others; the mark stayed
and the jail ran on. With everything up it was refused with `ha_refused`. The
`moves` check was `ok` in every reading during a move there and back.

**Unit-tested only:** `ha clear` on a node that left its cluster; an entry
that arrives after later ones; a VM's start that was allowed and is refused
after its wait; a target without the exception; a guest with an operating
system.
