# Milestone 9 probe facts (2026-12-06, main ebc352b)

Read before any design of Milestone 9 (HA and backup). This file states
facts only: what the code, the repository's documents and the Raft
library's source say, each with file and line (or document and section).
It decides nothing and advises nothing. Where facts point two ways,
both are written down. Section O lists the questions the facts raise.

- **Skep:** main `ebc352b1392bfd82d58a1b984b544b4db13e9dea` (version
  `0.3.0-dev`). Line numbers are those of that commit.
- **Library:** `github.com/hashicorp/raft` v1.8.0 and
  `github.com/hashicorp/raft-boltdb/v2` v2.4.2 (`go.mod:11-12`), read in
  the Go module cache on merrick.
- **How it was read:** `grep -n`, `sed -n` and `go list -deps` on the
  tree; no test was run for this file, no throwaway program was written,
  and no lab host was contacted. FreeBSD manual pages are not on merrick;
  a statement about FreeBSD base that is not in the repository is marked
  "from memory, unchecked" or left for section N.
- **"Not found"** always names the search that was run (section V3 of the
  run's report repeats them).

---

## R. The review chat's readings R1 to R10

| # | Reading | Result |
|---|---|---|
| R1 | `state_machine.up_to_date` readers | **Confirmed**, with the details below. |
| R2 | A guest entry carries ID, kind, name, owner | **Confirmed, refined:** the stored `Guest` (`internal/cluster/clusterstate/guests.go:86-96`) also carries `key` (the reservation's idempotency key), `task_id`, `added_index`, `at` (the leader's clock, Unix seconds) and the computed `flagged`; nothing about HA, power state, wanted state, data location, pool or node resources. |
| R3 | No "start at boot" setting | **Confirmed.** `grep -rn -i 'autostart\|start_at_boot\|StartAtBoot\|onboot\|on_boot\|startOnBoot' --include=*.go .` (non-test) finds nothing; the same search in `web/src`, `api`, `migrations` finds nothing. The word appears only in ADR 0009 decision 2c option C ("Deferred to the HA and controller milestones as an explicit `autostart` flag", `docs/decisions/0009-first-vm-bhyve.md:224`). |
| R4 | No `zfs send`/`receive`; VM snapshots exist | **Confirmed, refined:** the full list of `zfs` subcommands the agent runs is in section F (create, clone, snapshot, rollback, destroy, set, get, list); none is `send`, `receive`, `bookmark`, `hold` or `release`. Snapshots exist for VMs (`internal/vm/snapshots.go`) **and for jails** (`internal/containers/snapshots.go`), with rollback, delete and clone for both. |
| R5 | `internal/ha`, `internal/backup`, `internal/scheduler` do not exist | **Confirmed** (`ls internal`). Backup code: `internal/dbbackup` (with `internal/dbbackup/backupdir`) and `internal/cluster/clusterbackup`; both copy Skep's own state, never a guest. `internal/auditarchive` seals audit segments (retention, ADR 0007), not a backup. |
| R6 | The quorum rule of the API | **Confirmed:** `quorumGate` `internal/api/api.go:488`, `quorumRefusal` `internal/api/api.go:515`, `quorumCheck` `internal/api/console.go:142`. |
| R7 | Recover; nothing on a dropped host checks by itself | **Confirmed, refined:** recover's code is where R7 says (`Machine.Recovered` `clusterstate/recover.go:20`, `Machine.Restored` `:41`, `Machine.Refusal` `:77`). A host learns it was removed only through a removed notice from another node, believed only when at least one node refuses its key and none accepts it (`internal/cluster/service/removal.go:240-296`), or through the warning `key_refused` (`service.go:640`); in the dropped-majority case the other dropped host accepts the key, so neither fires (section C.4). |
| R8 | `MaxFeatureLevel`; joins refused above level 1 | **Confirmed:** `MaxFeatureLevel` is `len(Levels)` at `clusterstate/featurelevel.go:62`; `Levels` holds level 1 only (`:47`); the refusal is in the leader's join handler, `internal/cluster/service/peer.go:229-237`. |
| R9 | ADR 0013's notes for Milestone 9 | **Confirmed:** "Revisit in Milestone 9 under guest load" at `docs/decisions/0013-clustering.md:1471` (B11), and the `/dev/fido`, `watchdogd(8)`, CARP note at `:1733-1735`. A5's tightening is at `:235-237`. |
| R10 | `skep-cluster` never talks to the agent | **Corrected:** the `skep-cluster` **service** never does (`go list -deps ./cmd/skep-cluster` lists no `internal/agentclient`; the service's packages under `internal/cluster/` import none). But **root-run `skep-cluster` commands** do, over the agent socket as UID 0: `init` reads `GET /internal/v1/system` (`cmd/skep-cluster/init.go:41`), `join` lists the guests, reads maintenance and sets, renews and clears the drain (`cmd/skep-cluster/joinguests.go:51-63`, `:92`, `:151`, `:166`, `:218-297`). `skep-setup upgrade` (root) does too (`internal/setup/upgrade.go:67`). R10's conclusion holds: no path lets the leader, or a node's running `skep-cluster`, make an agent stop or start a guest without `skep-api` in between; the one cluster-to-agent effect, the maintenance flag, goes through `skep-api` (section D.4). |

### R1 in detail: every reader of `up_to_date`, what it decides, and the restart span

The value is computed by `upToDate` (`internal/cluster/service/forwarding.go:158-161`):
`view.Stalled == nil && stats.AppliedIndex >= stats.CommitIndex && st.LibraryEntriesOnly(view.AppliedIndex, stats.AppliedIndex)`.
It is put into the status at `service.go:742` and `:752`, and into the
peers answer's `current` at `forwarding.go:203`. `stats` comes from
`store.Node.Stats` (`internal/cluster/store/store.go:408-418`), which reads
the library's `CommitIndex()` and `AppliedIndex()`.

**Why it reads true in the restart span (library source):**
`commitIndex` is an in-memory field (`raft@v1.8.0/state.go:56`), set by
`setCommitIndex` only on the leader (`raft.go:791`), by a follower's
`appendEntries` from the leader's `LeaderCommitIndex` (`raft.go:1558-1592`),
or at start from a `CommitTrackingLogStore` when `RestoreCommittedLogs` is
set (`api.go:725-753`). Skep does not set `RestoreCommittedLogs` (`grep -rn
RestoreCommittedLogs internal` finds nothing; `raftConfig` keeps
`raft.DefaultConfig()`, `store.go:167-172`), and `raft-boltdb/v2` has no
`GetCommitIndex` (searched in the module cache). After a restart
`restoreSnapshot` sets `lastApplied` to the newest Raft snapshot's index
(`api.go`, `restoreSnapshot`, `setLastApplied(snapshot.Index)`) or leaves it
0 without one. So until the leader's first `AppendEntries` with a commit
index arrives, `AppliedIndex >= CommitIndex` is `X >= 0`: true. A heartbeat
names the leader without a commit index (backlog line 16, cause; lab:
`tests/integration/setup/results/maint1-74ad1a8-20261206.md`, smith row).

What `accepted_by` reads in that span depends on whether a Raft snapshot
exists: `acceptedNow` answers "membership file" while the state machine's
applied index is below the membership file's index, else "state machine"
(`internal/cluster/service/trust.go:55-62`). With no Raft snapshot the
machine starts at 0, so "membership file"; with a snapshot at or above the
file's index it is "state machine" at once, with the snapshot's (possibly
old) state. Skep keeps the library's snapshot defaults (threshold 8192
entries, interval 120 s: `raft@v1.8.0/config.go:338-339`; `store.go:95`);
the lab cluster had no Raft snapshot (results file above, "Start").

| Reader | File:line | What it decides | In the span (`up_to_date` true, commit index not yet known) |
|---|---|---|---|
| `skep-cluster db backup`'s `warnBehind` | `cmd/skep-cluster/backup.go:131-142` (test at `:137`) | Prints a warning "the cluster may be ahead of this copy" unless a leader is known **and** `up_to_date` | With a leader known, no warning is printed, though the copy is the state machine's present state: empty (no snapshot) or the snapshot's state. The backup itself is not refused in any case (Andy, 2026-12-01, `backup.go:130`). |
| `skep-cluster status` | `cmd/skep-cluster/status.go:72-81` (`:74`, `:78`) | The "State machine:" line: "up to date, last Skep entry N" or "applied N, catching up" | Prints "up to date, last Skep entry 0" (no snapshot) or the snapshot's index. Backlog line 28 records the same line on a node without a leader. |
| `setup.ClusterView.NotAlone` | `internal/setup/cluster.go:125-155` (`:141`) | Whether a node is a cluster of one: used by `skep-setup remove` (`remove.go:191`), `Alone` (`cluster.go:111`) and the upgrade's import step (`upgrade.go:959`) | The `accepted_by` test comes first (`cluster.go:135-140`): without a snapshot the span answers "not current yet … try again" (settling). With a snapshot, `accepted_by` is "state machine" and the `up_to_date` test passes; the answer then rests on the snapshot's member list and the Raft configuration. |
| `setup.ClusterView.notSettled` | `internal/setup/cluster.go:162-185` (`:167`) | The upgrade's settled wait (`upgrade.go:911`, `:940`) | `up_to_date` adds nothing in the span; the cluster ID, `accepted_by` and "this node listed" tests catch it when there is no snapshot. With a snapshot that lists the node, the status reads settled. |
| `PeersRead` → `PeersAnswer.Current` | `internal/cluster/service/forwarding.go:203` | `skep-api`'s use of the peer list: forwarding (`internal/api/forward.go:57` `listUsable`), the node key registration (`internal/forward/node.go:286` `maySetPin`), the receiver's checks (`internal/forward/receiver.go:133`), the maintenance applier (`internal/maintenance/maintenance.go:77-78`), and the poll pacing (`internal/forward/peers.go:77`, `:104`) | `Current` also needs `accepted_by` "state machine": false without a snapshot (nothing forwarded, the maintenance flag not applied), true with one, on the snapshot's state. |

Nothing under `web/src` or in `api/openapi.yaml` reads `up_to_date`
(`grep -rn up_to_date web/src api/openapi.yaml`: no hit). `skep-api`'s
`GET /api/v1/cluster` does not carry it (`memberapi.View`,
`internal/cluster/memberapi/memberapi.go:241-271`, has `state_machine.stalled` only).

---

## A. Who starts and stops a guest today

### A.1 Paths that end in a guest being started, stopped or killed

| Path | Who triggers it | Where | Effect |
|---|---|---|---|
| `POST /api/v1/vms/{id}/actions` (`start`, `stop`, `force_stop`, `restart`) | A user with `vm:power` | `internal/api/vms.go:51`; agent task types `vm.start`, `vm.stop`, `vm.force_stop`, `vm.restart` (`pkg/models/vm.go:62-65`) | Task on the owner's agent; `desired_state` is written first (`internal/vm/actions.go:199-203`), then the runner is started or signalled. |
| `POST /api/v1/containers/{id}/actions` | A user with `container:power` | `internal/api/containers.go:47`; `container.start/stop/restart` (`pkg/models/containers.go:17-19`, registered `internal/containers/tasks.go:31-33`) | Task on the owner's agent; `jail -c` / `jail -r` (`internal/hostops/jails_host.go:513`, `:821`). |
| `DELETE /vms/{id}`, `DELETE /containers/{id}` | `vm:delete` / `container:delete` | `vms.go:50`, `containers.go:46` | A VM is deleted only when stopped (`docs/administration/virtual-machines.md:275`); a jail delete stops it as part of its task (timeout includes `maxStop`, `containers/tasks.go:30`). |
| Snapshot rollback | `vm:snapshot` / `container:write`+`container:snapshot` | `vms.go:57`, `containers.go:56` | Refused while running for VMs (ADR 0010); not a power path. |
| Root on the agent socket | UID 0 (`skep-setup`, `skep-cluster` commands, or an operator's tool) | `internal/internalapi/operations.go:72` (`vm-action`) and `:95` (`container-action`) are open to `Root: true` | The same tasks as through the API, with actor headers the caller supplies. |
| The VM runner's reboot limit | The runner itself | `internal/hypervisor/bhyve/runner.go:35` (`maxRebootsPerMinute = 10`) | A guest that reboots more than 10 times in a minute is stopped and marked `failed` (`docs/administration/virtual-machines.md:282`). |
| The agent's start-up sweeps of jails | The agent at start | `internal/containers/service.go:361` (`ObserveAll`), `:401`, `:509` (`sweepHalfStarted`), `:533` (`sweepQuarantined`) | A jail whose start the agent's death interrupted is **removed** without `/etc/rc.shutdown`; a quarantined one's removal is retried (`docs/administration/jails.md:281-286`). Audited as `container.sweep.*` (`service.go:75-78`). |
| Template build jails at start | The agent at start | `internal/templates/service.go:505` (`SweepBuildJails`), called `cmd/skep-agent/main.go:459` | Removes leftover build jails (not guests). |
| A force stop's kill | The runner | `runner.go:32` (`forceKillDelay = 5 s`), `:250-260` | `bhyvectl --force-poweroff`, then `SIGKILL` of bhyve after 5 s. |
| Port-filter check | The agent, every interval | `internal/portcheck/portcheck.go:129`, `:145`; actor `system` (`:324`) | Reinstalls a missing filter on a running guest's port; stops nothing. "New starts with a NIC are refused" while the modules are missing (`docs/installation/upgrading.md:327`). |

**Not found:** any code that starts a guest without a request. `grep -rn
'StartRunner(\|createJail(' --include=*.go internal cmd` (non-test) finds
only the start paths of the tasks (`internal/hypervisor/bhyve/lifecycle.go:121`,
`internal/hostops/jails_host.go:497`) and the interface (`hostops.go:282`).
No reconciliation acts on `desired_state`: it is shown as "drift"
(`internal/database/vmstore.go:284-291`; ADR 0009 decision 2c,
recommendation A, `docs/decisions/0009-first-vm-bhyve.md:222-234`;
containers: `internal/containers/service.go:292-294`).

### A.2 What happens to running guests when a service stops, and at a host reboot

| Event | VMs | Jails | Source |
|---|---|---|---|
| `skep_agent` stops or crashes | Keep running: each VM runs under its own runner (`skep-agent vm-runner`), started in a session of its own (`internal/hostops/vmm.go:51-53`, `:108`); tasks running are marked `interrupted` at the next start (`internal/tasks/engine.go:165-180`) | Keep running (kernel state) | `docs/installation/upgrading.md:44-51`; `docs/architecture/overview.md:403-406` |
| Agent restart | The agent observes every VM before it serves its socket (`cmd/skep-agent/main.go:471-476`); nothing is started | Observed before serving (`main.go:463-469`); half-started jails removed (A.1) | same |
| `skep_api` stops | Nothing happens to guests: `skep-api` is only the agent's caller | – | `docs/decisions/0013-clustering.md:203-209` (A3) |
| `skep_cluster` stops | Nothing happens to guests (the service never calls the agent, R10). `skep-api` reads "no quorum" (section C) and a node in maintenance keeps its saved flag (`docs/administration/cluster.md:1018-1020`) | – | – |
| Host reboot | `/var/run` is emptied; every VM is observed `stopped`; those with `desired_state` `running` show drift; nothing starts them | Every jail stopped; not started again; `state_detail` records the difference (`internal/containers/service.go:292-294`) | ADR 0009 `:672`; `docs/administration/virtual-machines.md:277-280`; `docs/administration/jails.md:280-283` |
| Host shutdown | rc.d scripts carry `KEYWORD: shutdown` (`packaging/rc.d/skep_agent:7`, `skep_api:7`, `skep_cluster:7`); the agent's stop ends its socket and task engine only (`cmd/skep-agent/main.go:514-520`, `:541-548`), not the runners. A runner treats `SIGTERM` as a graceful stop and passes it to bhyve, which bhyve delivers as the ACPI power button (`cmd/skep-agent/runner.go:59-73`; `internal/hypervisor/bhyve/runner.go:243-245`). What FreeBSD's shutdown does to the runners, bhyve and Skep's jails (created with `jail -f <conf> -c`, not from `rc.conf`) is not in the repository: section N. | | |

### A.3 "The agent is the authority for its guests", in code

- Every guest change is a task of the agent's engine (`internal/tasks`),
  submitted through the agent's internal API (`internal/internalapi/handler.go:93-140`),
  whose callers are admitted by the kernel's peer UID: root, or a UID in
  `socket.allowed_users` other than 0 (`internal/internalapi/operations.go:192-215`;
  `cmd/skep-agent/main.go:604-646`; default `["root","skep"]`,
  `packaging/etc/agent.json.sample:7`). No header takes part in the decision
  (`operations.go:189-191`).
- A task targets a resource by ID that must exist in `agent.db`: VM
  actions check the VM (`internal/vm/actions.go:86`, `:193-199`). The only
  task that makes a new guest row is `vm.create`/`container.create`/clone,
  through the task's `Companion` (`internal/tasks/task.go:124-130`). **Not
  found:** a task that adopts a guest made elsewhere (searched the task
  type constants `pkg/models/*.go` `Task[A-Za-z]* = "`).
- Outside tasks, these change a guest: the runner itself (reboot loop,
  `internal/hypervisor/bhyve/runner.go:35`), the start-up sweeps
  (`internal/containers/service.go:509`, `:533`), the port check (filters
  only, `internal/portcheck/portcheck.go:145`), and root
  on the host (signals to a runner, `jail -r`, `zfs`), which nothing in
  Skep prevents.

---

## B. Ownership

### B.1 Every way an inventory entry gets, changes or loses its owner

| Way | Entry | Owner rule | File:line |
|---|---|---|---|
| Create or clone through the API | `guest.reserve` then `guest.add` | Owner is the node ID `skep-cluster` sets, never the caller (`GuestReserve` comment, `guests.go:47-49`); `checkOwner` needs a member in state `member` (`guests.go:161-166`) | `guests.go:194-238` (reserve), `:240-271` (add); the API reserves first (`internal/api/guests.go:39`) |
| Reconciliation | `guest.add` for a guest on the agent the inventory lacks; `guest.remove` for an owned guest the agent answers "not found" for | Owner is this node; actor `reconciliation` (`internal/cluster/guestapi/guestapi.go:32`); runs in `skep-api` once at start, every 60 s, every 5 s while a task is watched; skipped without quorum | `internal/guestinv/reconcile.go:22-38`, `:221-330` |
| Join with guests | `member.join` version 2 carries the list; added with owner = the joining node | Refused if an ID is already in the inventory or a name is reserved/taken (`joinguests.go`, `checkJoinGuests`) | `internal/cluster/clusterstate/joinguests.go:43-110`; `service/peer.go:238-250` |
| Delete | `guest.remove` | Only the owner may remove (`CodeNotOwner`) | `guests.go:273-288` |
| `remove --forget-guests` | `member.removing` version 2 with counts, then `member.removed` | `member.removed` deletes every guest and reservation of the node (`forgetOwner`) | `machine.go:730-765`, `:794-815`; `joinguests.go:120-138` |
| Recover's dropped members | The leader's dropped-member step writes `member.removing` version 1 only for a dropped member that owns nothing; one that owns guests is left to `remove --forget-guests` (health `dropped` names it) | `service/leader.go:214-245`; `service.go:645-662` |
| Restore | `Machine.Restored` keeps guests, reservations and owners; new cluster ID, epoch + 1 | `clusterstate/recover.go:36-63` |

**No entry changes the owner of an existing guest.** `guest.add` with an
ID already held by another owner is refused `not_owner`
(`guests.go:252-257`); `guest.remove` by a non-owner is refused
(`:285-287`). An owner changes only by removal and a new `guest.add`,
which reconciliation on the other node would make only if that node's
agent holds a guest of that ID. **Not found:** an entry type that moves a
guest (`grep -n 'Type[A-Z][A-Za-z]* *= *"' internal/cluster/clusterstate/*.go`
lists 24 types, section H; none moves).

### B.2 What the agent knows of ownership and of the cluster

- `agent.db` has no cluster table: its migrations
  (`migrations/sqlite/agent/0001`–`0006`) define `system_config`, `nodes`,
  storage, VMs, jails, tasks, audit, snapshots, templates and
  `node_maintenance`; none names a cluster, an owner or a peer.
  `virtual_machines.node_id` and `containers.node_id` reference the local
  `nodes` row (`0001_initial_schema.sql:86-89`, `:137-139`).
- The cluster's node ID is the agent's node ID: `skep-cluster init` reads it
  from the agent's `/system` (`cmd/skep-cluster/init.go:33-41`, "Only the
  root-run init command calls it").
- The only cluster-derived value the agent stores is the maintenance flag,
  set by `skep-api` (`node_maintenance`, `migrations/sqlite/agent/0006_maintenance.sql`;
  `changed_by` "as asserted by the API (never verified)").

### B.3 Two nodes holding one guest ID or one name

- **IDs:** VM, jail, disk, NIC and snapshot IDs are version-4 UUIDs from
  `crypto/rand` (`internal/ids/ids.go:10-17`; used at `internal/vm/lifecycle.go:139-148`,
  `internal/database/vmstore.go:77`). Two nodes making the same ID is a
  2^122 collision. A copied `agent.db` (a restore onto another host) would
  carry the same guest IDs **and the same node ID**: the node's identity is
  the `nodes` row with `is_local = 1`, made once and returned on every
  later start "even when the hostname has changed"
  (`internal/database/identity.go:10-46`). **Not found:** a check at start
  that the node ID belongs to this host (read `identity.go` and
  `cmd/skep-agent/main.go`; `grep -rn EnsureLocalNode --include=*.go cmd
  internal`), beyond the inventory's `not_owner` and the join's "already in
  the inventory".
- **Names:** `agent.db` makes names unique per node (`virtual_machines.name
  UNIQUE`, `containers.name UNIQUE`, `0001_initial_schema.sql:89`, `:140`).
  The cluster reserves names before a create (`guest.reserve`), but
  `guest.add` is "never refused for its name" (`guests.go:269-270`): a
  second guest of a kind and name is **flagged** when read; the one added
  first is not (`guests.go:296-316`, `sortedGuests`). Sources of a second
  name: reconciliation of a guest made without a reservation (for example
  through the agent socket as root, or while a reservation was lost), and
  a join refused only by D3's name rule
  (`joinguests.go:78-87`). The web interface's duplicate-name badge reads
  `flagged` (backlog line 119: a conflict is resolved only by deleting one).

---

## C. A node without quorum, a cut-off node, a dropped node

### C.1 What `skep-api` calls "quorum"

`skep-api`'s quorum is the user copy's `Quorum()`
(`internal/usercopy/usercopy.go:193`), true when the last users-read answer
is at most 15 s old (`MaxAge`, `:29`), came without error, and says
`LeaderKnown` and not stalled, joining or removed (`:154-190`). `LeaderKnown`
is `stats.LeaderID != ""` on the local Raft node
(`internal/cluster/service/users.go:74`). The users-read long poll waits up
to 5 s for a **users index** change only (`users.go:50-67`;
`userapi.MaxUsersWait = 5 s`, `internal/cluster/userapi/userapi.go:32`): a
change of leader alone does not end the wait, so `skep-api` sees a lost
leader at the next answer, up to 5 s later. The same `Quorum` feeds the
API gate (`cmd/skep-api/main.go:278`, `:323`) and the reconciler.

### C.2 How and how fast a node learns it has no leader (library)

| Timing | Value in Skep | Where set |
|---|---|---|
| Heartbeat timeout | 1 s (randomised 1–2 s: `randomTimeout(min)` adds up to `min`, `raft@v1.8.0/util.go:29-35`) | `raft.DefaultConfig()` (`config.go:332`), kept by `raftConfig` (`internal/cluster/store/store.go:167-172`) |
| Election timeout | 1 s | `config.go:333` |
| Leader lease | 500 ms | `config.go:340` |
| Commit timeout | 50 ms | `config.go:334` |
| Pre-vote | on (`PreVoteDisabled` false) | `config.go:235-236`; ADR 0013 B11 `:1472-1475` |
| Tests only | 50 ms for heartbeat, election, lease (`FastTimers`) | `store.go:86-89`, `:248-250` |

- A **follower** with no contact for a heartbeat timeout clears its leader
  (`setLeader("", "")`) and becomes a candidate (`raft.go:214-246`).
- A **leader** that cannot reach a quorum of voters within the lease
  steps down (`checkLeaderLease`, `raft.go:1037-1080`) and clears its own
  leader field (`raft.go:536-545`). ADR 0013 measured stepping down within
  0.45–0.51 s and failover 1.7–2.5 s (`0013-clustering.md:1465-1468`).
- **Acting on it:** besides the `503` of the API gate (C.3), `skep-cluster`
  health `raft` turns critical ("the cluster has no leader",
  `service.go:550-554`), and the reconciler skips its rounds
  (`reconcile.go:226-229`). **Not found:** anything that stops, pauses or
  marks a guest on losing quorum (searched `quorum` in `internal/vm`,
  `internal/containers`, `internal/agent`, `cmd/skep-agent`: no hit).

### C.3 What a node still does without quorum

| Area | Without quorum | Source |
|---|---|---|
| Reads | Served (every `GET` route is `servedWithoutQuorum`, the serial console excepted); answers carry `Skep-Quorum: none` | `internal/api/api.go:212-215`, `:488-512`; route tables `api.go:230-252`, `vms.go:45-63`, `containers.go:41-60`, `cluster.go:61-71` |
| Login / logout | Served; a login without quorum gives a degraded session (one hour, `session.degraded`) | `api.go:232-234`; backlog line 154 |
| Guest power actions | **Served** (`/vms/{id}/actions`, `/containers/{id}/actions`), including start | `vms.go:51`, `containers.go:47`; ADR 0013 A5 `:221-237` |
| Serial console | Refused (`needsQuorum`), and an open one is checked periodically | `vms.go:52`; `console.go:142` |
| Creates, updates, deletes, snapshots, users, cluster operations | `503 no_quorum`, audited `request.no_quorum` | `api.go:481-512` |
| Task cancel | Served | `api.go:241` |
| Tasks on the agent | The agent knows nothing of quorum: any task that reaches it runs (root on the socket included) | B.2; `grep -rn -i quorum internal/tasks --include=*.go` (non-test): no hit |
| Forwarding | A node forwards when its peer answer is `current` (C.5 for what that needs), not on quorum; the **receiving** node applies its own quorum gate | `internal/api/node.go:118-127`; `internal/api/forward.go:57` |
| Audit | Local logs (agent `audit_log`, API access log, cluster audit) are written without quorum | `api.go:501-504` |
| Guest inventory | No write commits; reconciliation skipped | `reconcile.go:226-229` |

### C.4 The dropped-majority case (lab 8g-2 case C6)

- **What the lab saw:** after smith was recovered alone, langrishe and star
  (two of the three voters of the epoch-1 configuration) were started on
  their old state; star became leader of `ff712cb0` at epoch 1, langrishe
  its follower; two clusters had the same cluster ID until C8's wipes
  (`tests/integration/cluster/results/8g2-2088e85-20261204.md:15`, `:34`).
- **The code path:** a dropped host's store still holds the old Raft
  configuration (three voters) and term. On start, `NewRaft` restores it;
  with the old configuration it is a voter, so on a heartbeat timeout it
  stands for election (`raft.go:239-246`, `hasVote(...)`); the other
  dropped host votes for it (both have the same configuration); two of
  three is a majority of that configuration. Nothing in Skep runs before
  the Raft node starts that checks for a newer epoch: the epoch is not
  checked on the wire (Andy's decision 3 of 2026-12-03,
  `0013-clustering.md:4356-4360`).
- **The kept side refuses them** per RPC: "not a server in the Raft
  configuration", then "the client key is not pinned"
  (`8g2-2088e85-20261204.md:15`, `:34`).
- **What exists today against it:** the procedure (A1): stop and disable
  `skep_cluster` on every dropped host, or power it off, before any kept
  host starts; wipe before it runs again (`0013-clustering.md:4371-4378`;
  backlog line 26, "After 0.2").
- **Stored state on a dropped host that could tell it "you were
  dropped" if it could be reached:** none on the host itself; its store,
  membership file and state machine are those of the old epoch (recover
  changes only the hosts it runs on: `Machine.Recovered` sets the epoch,
  `recover.go:20-34`). On the kept side: the higher epoch, the Raft
  configuration without it, the member entry until the dropped-member step
  removes it, and the removal notice the kept side sends (star logged
  `node.notice.dropped` because langrishe still accepted its key,
  `8g2-2088e85-20261204.md:15`; `removal.go:286-296`).

### C.5 What the kept side knows about a silent or dropped member, and how fast

- **Status round:** every node (not only the leader) asks every member's
  status every `LeaderInterval` = 10 s (`service.go:57`, `:365`;
  `removal.go:337-363`), RPC timeout 5 s (`service.go:62`), then each
  member's clock (`clock.go:44-71`). Backlog line 132 records the n² cost.
- **What is kept:** per member, the highest applied index answered
  (`removal.go:437-445`) and the last clock sample or why there is none
  ("no answer", `clock.go:61-63`). **Not found:** a last-contact time per
  member in Skep's status (`grep -rn 'LastContact\|last_contact'
  --include=*.go internal/cluster` non-test: no hit); `memberapi.View`
  carries no reachability field (`memberapi.go:241-271`). The library
  keeps per-follower last contact on the leader only
  (`raft.go:1052`, `replState[...].LastContact()`).
- **Health:** `removal_applied`, `dropped`, `key_refused`, `clock` name
  members (`service.go:525-700`); none is "member unreachable" as such.
  `skep-api`'s `/health` does not show `dropped` and `removal_applied`
  (backlog line 27). `node_forwarding` stays ok while a peer's 8445 is
  unreachable (backlog line 22).

---

## D. Fencing building blocks that exist

### D.1 Watchdogs, power control, STONITH, self-stop, leases

| Searched | Found |
|---|---|
| `grep -rn -i 'watchdog\|stonith\|fenc\|/dev/fido\|ipmi\|poweroff\|power-off' --include=*.go internal cmd` (non-test) | The `ipmi` hits are inside the identifier `RoundTripMillis`; otherwise only VM power-off of a guest: `bhyvectl --force-poweroff` (`internal/hostops/vmm.go:38`) and the runner's ACPI and force paths (`runner.go:240-260`). No host watchdog, no host power control, no STONITH. |
| The same words in `docs/` | ADR 0013's evidence: `sbd` (watchdog-based fencing) not packaged (`0013-clustering.md:1724-1726`); `fence-agents` 4.12.1_1 is packaged (`:1721`); `/dev/fido`, `watchdogd(8)` exist on langrishe, whether a Proxmox VM's watchdog resets the machine is untested, CARP is in base (`:1733-1735`). Release notes and README: no fencing (`docs/release/0.2/known-issues.md:19-20`; `README.md:20-21`). |
| Leases with expiry in Skep | The agent's drain: 60 s, renewed by its setter, in memory, by the engine's clock (`internal/tasks/drain.go:9-24`, `:54-71`). Pending admissions: 30 min by the leader's clock (`service.go:59`; `pending.expire` "by the clock of the leader that proposed it", `entry.go:59-60`). Forwarding envelopes: 30 s lifetime, at most 15 s in the future (`internal/forward/envelope.go:38`; `receiver.go:62`, `:184`). None is a lease on a guest. |
| Raft's leader lease | 500 ms, in the library, used only to step a leader down (`raft@v1.8.0/raft.go:1037-1080`; C.2). |

### D.2 Which clocks the code uses

- **Monotonic (Go `time.Time` from `time.Now()`, compared with `Sub`/`Since`):**
  the library's heartbeat and lease checks (`raft.go:221`, `:1048-1053`);
  the user copy's 15 s age (`usercopy.go:186`); the drain's expiry
  (`drain.go:64`, `e.now()` defaults to `time.Now`); the status round's
  10 s pacing (`removal.go:338-346`); the clock sample's round trip
  (`clock.go:53-66`). From memory, unchecked against a FreeBSD build: Go's
  monotonic reading is lost when a time is serialised or built with
  `time.Unix`.
- **Wall clock, Unix seconds or milliseconds, crossing nodes:** guest
  `at` and reservation `at` (leader's clock, `guests.go:47-58`); pending
  `expires_at` (leader's clock); the clock operation's answer
  (`clock.go:23-26`); forwarding envelope `issued_at`/`expires_at`
  (`envelope.go:58`, `receiver.go:184`); backup directory names (backlog
  line 169: pruning goes by the time stamps).
- **The clock health check** compares each member's clock with the
  midpoint of the local send and receive; `excess` = |offset| − half the
  round trip; warning above 5 s, critical above 15 s, samples with a
  round trip over 2 s dropped (`clock.go:20-26`, `:44-71`, `:90-103`,
  `:152-161`). Forwarding refuses a peer whose excess is over 15 s
  (`node_clock_skew`, `internal/forward/client.go:43-45`, `:161-170`).
  Nothing else refuses on a clock.

### D.3 The privilege picture

| Process | Runs as | Knows quorum | Can stop guests |
|---|---|---|---|
| `skep-agent` | root (`docs/architecture/overview.md`, M4 row; ADR 0004) | No (B.2) | Yes: its tasks; its runners are root processes it signals |
| `skep-agent vm-runner` (one per VM) | root, own session | No | Its own VM (`runner.go`) |
| `skep-api` | `skep` (unprivileged) | Yes, as C.1 (`internal/usercopy/usercopy.go:193`) | Only by submitting agent tasks over the socket (`internal/agentclient/vms.go`, `containers.go`) |
| `skep-cluster` service | `skep-cluster`, UID/GID 410 (`docs/security/overview.md:404`) | Yes (its own Raft node) | No: no channel to the agent |
| `skep-cluster` / `skep-setup` commands | root | Read through the socket | Through the agent socket as UID 0 (R10: `cmd/skep-cluster/joinguests.go:51-63`, `internal/setup/upgrade.go:67`) |

### D.4 Every existing channel between these processes

| From → to | Transport | Who authenticates whom | Calls |
|---|---|---|---|
| `skep-api` → `skep-agent` | Unix socket (`socket.path`, mode 0660 group `skep`) | Agent checks the kernel peer UID against `allowed_users`, per operation (`operations.go:192-215`); actor headers are asserted by the caller, not verified (`agentproto.go:23-31`) | Every guest operation, tasks, drain read, maintenance set (`operations.go:65`, API only) |
| root commands → `skep-agent` | same socket | UID 0 | `system`, guest list, drain set/clear (root only, `operations.go:60-61`), maintenance read |
| `skep-api` → `skep-cluster` | Unix socket of `skep-cluster` | `skep-cluster` admits root and the API account only (`cmd/skep-cluster/serve.go:39`, `:60-66`) | users read/write, peers, guests write, guest owner, status, health, member operations |
| `skep-cluster` → `skep-api` | none | – | – (R10: `go list -deps ./cmd/skep-cluster`) |
| `skep-cluster` → `skep-agent` (service) | none | – | – (R10: `go list -deps ./cmd/skep-cluster`; `cmd/skep-cluster/init.go:33-41` "the service never") |
| node ↔ node, `skep-cluster` | TLS on 8444, both sides pin the other's node key | mutual pin (ADR 0013 B1, `docs/decisions/0013-clustering.md:265`) | Raft RPCs, Skep peer operations (`internal/cluster/raftnet/transport.go`, `operations.go`) |
| node ↔ node, `skep-api` | TLS on 8445 with signed envelopes | API node key pins from the replicated state (`member.api_key`) | Forwarded public requests (`internal/forward/envelope.go:38`, `receiver.go:120-190`) |

The cluster's maintenance flag reaches the agent as: `skep-cluster` state →
peers answer → `skep-api`'s `maintenance.Applier` (`internal/maintenance/maintenance.go:74-80`,
`:114`) → agent `PUT /maintenance` (API account only, `operations.go:65`).
It is the only replicated value applied to an agent today.

---

## E. Where a guest's data and definition live

### E.1 Tables in `agent.db`

| Guest | Tables and columns |
|---|---|
| VM | `virtual_machines` (`id`, `node_id`, `name` UNIQUE, `description`, `engine` bhyve/qemu, `cpu_count`, `memory_bytes`, `firmware`, `config` JSON: CPU topology and console, `pkg/models/vm.go:200-203`; `desired_state`, `observed_*`, `provisioned`, `observed_pid`, `cloned_from_snapshot_id`): `migrations/sqlite/agent/0001_initial_schema.sql:86-106`, `0004_virtual_machines.sql`, `0005_storage_and_jails.sql:75`. `vm_disks` (slot, bus, `storage_volume_id` or `media_name`, size, read-only, boot order: `0001:110-120`, `0004`). `vm_networks` (slot, model, `mac_address` UNIQUE, `bridge`, `vlan_tag` refused by trigger, `observed_tap`: `0001:125-134`, `0004`). `storage_volumes`, `storage_pools` (`0001:51-83`). `snapshots` (`0005:15-70`). |
| Jail | `containers` (`id`, `node_id`, `name` UNIQUE, `hostname`, `root_volume_id`, `vnet`, `config` JSON, `desired_state`, `observed_*`, `template_id`, `storage_pool_id`, `provisioned`, `started_once`, `cloned_from_snapshot_id`): `0001:137-157`, `0005:114-135`. `container_networks` (slot, `mac_address` UNIQUE, `bridge`, IPv4/IPv6 mode, address, gateway, `observed_epair`): `0005:139-161`. `container_templates` (`0005:85`). |

### E.2 ZFS datasets, zvols, properties, snapshots, clones

- **Names** (`internal/hostops/confinement.go:244-371`, `jails.go:212-230`,
  `templates.go:170-187`): VM `<pool>/<root>/vm/<vm-id>`; its disks
  `<vm dataset>/disk<slot>` (zvols); jail `<pool>/<root>/jail/<id>`;
  template `<pool>/<root>/templates/<id>`. `<pool>` must be in
  `storage.pools`, `<root>` is `storage.dataset_root` (e.g. `skep`).
- **Properties Skep sets:** `skep:vm_id`, `skep:disk_id`,
  `skep:container_id`, `skep:template_id`, `skep:snapshot_id`
  (`zfs.go:22-27`); zvols `volmode=dev`, `volblocksize`, `-s` for thin
  (`zfs.go:343-355`); container datasets `canmount=off`
  (`zfs.go:265-271`); jail roots `canmount=on readonly=off` and a
  `refquota` (`jails_host.go:146-149`, `jailrctl.go:231`); templates
  `readonly=on` after `@skep-base` (`templates.go:160`, `:484-487`).
- **Snapshots:** `<dataset>@skep-<snapshot-id>`, recursive (`snapshot.go:206`;
  `confinement.go:355-365`); the user's label is never in the name.
- **Clones:** a VM clone's datasets are `zfs clone`s of the source VM's
  snapshot (`snapshot.go:448-462`), recording `cloned_from_snapshot_id`;
  a jail's root is a `zfs clone` of its template's `@skep-base`
  (`jails_host.go:146-149`), or of another jail's snapshot
  (`jails_host.go:216`). So a jail always has an origin on the same pool;
  a cloned VM has its source's snapshot as origin. A `zfs send` of the
  guest's dataset alone would be missing that origin (from memory,
  unchecked: a non-incremental send of a clone sends its full content).
  Deleting an origin snapshot or source is refused `snapshot_has_clones`
  (ADR 0010 decision 3, `0010-storage-and-jails.md:200-210`).
- **Directory pools:** a pool may be an allow-listed directory holding VM
  disks as files (`confinement.go:13-49`, `:150-200`), not ZFS.
- **Encryption:** Skep sets none; it inherits what the operator set on
  `<pool>/<root>` and refuses a dataset whose key is not loaded (ADR 0010
  decision 5, `0010-storage-and-jails.md:246-252`; `zfs.go:256-271`).

### E.3 Files outside ZFS

`/var/db/skep/agent/vm/<id>/bhyve.conf`, `uefi-vars.fd` (copied from the
firmware's template), `bhyve.log`; `/var/run/skep/vm/<id>/state.json`,
`runner.log` (gone after a reboot); the nmdm pair `/dev/nmdm-skep-<id>.1A/.1B`
(`docs/administration/virtual-machines.md:334-341`; `confinement.go:296-318`;
`hostops/console.go:3-13`). Jails: a run directory with `jail.conf` and
`console.log` (`confinement.go:36-38`).

### E.4 What in a guest's definition is particular to its node

| Item | Where | Scope |
|---|---|---|
| Pool name | `VMDisk.Pool` (`pkg/models/vm.go:225`), `containers.storage_pool_id` | The node's `storage.pools` |
| Bridge name | `vm_networks.bridge`, `container_networks.bridge` | The node's `network.bridges` allow-list (`internal/config/confinement.go:147-154`) |
| VLAN | `vlan_tag` refused by triggers (`0004_virtual_machines.sql`, "belongs to the networking milestone"); the port filter reads a bridge's `vlanfilter` state (`hostops/portfilter.go:89-99`, `:297`) | The node's bridge configuration |
| Port filter (netgraph) | Installed per running port, named after the interface (`portfilter.go:196`) | Kernel state of the node |
| MAC address | Generated `02:xx:xx:xx:xx:xx` from `crypto/rand` (`internal/vm/validate.go:69-78`, `internal/containers/network.go:230-239`); unique within the node's `agent.db` across VMs and jails (`internal/database/vmstore.go:187-235`) | **Node only:** the replicated inventory has no MAC (R2); `grep -rln -i mac internal/cluster` finds only identifiers containing "mac" in other words (no MAC field in `clusterstate`) |
| Tap / epair names | Created at start (`hostops/net.go:33-42`, `jailnet.go:465`), recorded `observed_*` | Runtime |
| nmdm device | Named after the VM ID (`hostops/console.go:13`) | Runtime |
| ISO media | `media_name` in the node's media directory (`confinement.go:23-24`) | The node's files |
| Template | `containers.template_id`, the template dataset on the node's pool (`hostops/jails_host.go:146-149`) | The node's pool |
| Firmware files | `FirmwareDir` (`confinement.go:28-29`) | The node's package |
| Guest ID | UUID (`internal/ids/ids.go:10-17`) | Cluster-wide by construction |

---

## F. The ZFS and host commands Skep can run

The agent runs only fixed binaries, by absolute path, without a shell
(`internal/hostops/command.go:13-29`; `templates_jail.go:23-25`,
`templates_pkg.go:27-29`, `portfilter.go:23`, `jailrctl.go:30`,
`jailnet.go:29`, `usage.go:16`). Every dataset name passes the confinement
(`confinement.go`): allow-listed pool, under `<root>`, ID-derived.

| Binary | Subcommand / use | Function (file:line) |
|---|---|---|
| `zpool` | `list -H -p -o name,size,allocated,free,health` | `readPool` `zfs.go:106` |
| `zfs` | `get` available / mounted,mountpoint | `zfs.go:120`; `mountInfo` `templates.go:234` |
| `zfs` | `list` | `list` `zfs.go:182` |
| `zfs` | `create -o canmount=off` (containers) | `ensureUnlockedDataset` `zfs.go:270` |
| `zfs` | `create -V … volmode=dev` (zvol) | `CreateVolume` `zfs.go:356` |
| `zfs` | `create -o canmount=on` | `ensurePrivateParent` `templates.go:318`; `PrepareTemplate` `:399` |
| `zfs` | `set volsize=` | `ResizeVolume` `volume.go:56` |
| `zfs` | `set volmode=none` / `volmode=dev` (zvol device repair) | `toggleVolMode` `zvoldev.go:216-220` |
| `zfs` | `set refquota=` | `SetJailQuota` `jailrctl.go:231` |
| `zfs` | `set readonly=on` | `FinishTemplate` `templates.go:487` |
| `zfs` | `snapshot -r -o skep:snapshot_id=` | `Snapshot` `snapshot.go:206` |
| `zfs` | `snapshot -o skep:template_id=` `@skep-base` | `FinishTemplate` `templates.go:484` |
| `zfs` | `rollback` (with `-r` for newer) | `Rollback` `snapshot.go:295` |
| `zfs` | `clone` | `CloneVM` `snapshot.go:448`, `:459`; `CreateJailRoot` `jails_host.go:148`; `CloneJail` `:216` |
| `zfs` | `destroy` (`-r`, never `-R`) | `DestroyVM` `zfs.go:413`; `DestroyVolume` `volume.go:80`; `DestroySnapshot` `snapshot.go:358`, `:364`; `DestroyJailRoot` `jails_host.go:311`; `DestroyTemplate` `templates.go:536` |
| `bhyve` | `-k <conf> skep-<id>` (spawned by the runner) | `StartBhyve` `vmm.go:79` |
| `skep-agent vm-runner` | own executable, new session | `StartRunner` `vmm.go:108` |
| `bhyvectl` | `--destroy`, `--force-poweroff` | `DestroyInstance` `vmm.go:20`; `ForcePoweroff` `vmm.go:38` |
| `ifconfig` | `tap create`, `description`, `up`, `destroy`, `-g tap` | `net.go:33-140` |
| `ifconfig` | `<bridge> addm`, `deletem`, read bridge, `addr` | `AddBridgeMember` `net.go:63`; `DetachPort` `portfilter.go:290`; `Bridge` `inspect.go:62`; `bridgeMACs` `jailnet.go:306-330`; `BridgeVLAN` `portfilter.go:301` |
| `ifconfig` | `epair create …`, `destroy`, `-g epair`, `-j <jail> … name` | `jailnet.go:284`, `:446`, `:465-489`, `:523`, `:539`; `renameInJail` `jails_host.go:666` |
| `kldstat` | `-q -m nmdm / if_epair / netgraph modules` | `inspect.go:42`; `jailnet.go:230`; `portfilter.go:110` |
| `ngctl` | `show`, `msg … getprogram`, `-f -` script, `name`, `rmhook` | `portfilter.go:127-274` |
| `devfs` | `rule -s N …` | `jailnet.go:251`, `:269` |
| `jail` | `-f <conf> -c`, `-f <conf> -r`, `-R`, build jail `-c`/`-r` | `createJail` `jails_host.go:513`; `removeJail` `:821`; `forceRemove` `:909`; `templates_jail.go:143`, `:251` |
| `jexec` | `/etc/rc` in a jail; build commands | `finishStart` `jails_host.go:567`; `BuildJailExec` `templates_jail.go:234` |
| `jls` | `--libxo=json …` | `RunningJails` `jails_host.go:1065`; `templates_jail.go:150`, `:266`, `:278` |
| `rctl` | `jail:<name>`, `-r`, `-a`, `-u` | `jailrctl.go:123`, `:158`, `:178`, `:277` |
| `ps` | resource use of bhyve | `BhyveUsage` `usage.go:33` |
| `freebsd-version` | `-k` | `HostRelease` `templates_pkg.go:137` |
| `pkg`, `tar` | template builds | `templates_pkg.go:27-29`, `:367` |

**Not present** (searched the table above and `grep -rn '"send"\|"receive"\|"recv"\|bookmark\|"hold"' --include=*.go internal cmd`):
`zfs send`, `zfs receive`, `zfs bookmark`, `zfs hold`/`release`, resume
tokens (`receive_resume_token`), `zfs promote` (excluded by ADR 0010
decision 3), `zpool` writes of any kind.

---

## G. Backups that exist

| Backup | Contains | Written to | Who may read | Retention | Restore | Tested |
|---|---|---|---|---|---|---|
| `skep-agent db backup` | `agent.db` by `VACUUM INTO` from a read-only connection, integrity-checked, `.sha256`; the audit archive **listed** (names, sizes, SHA-256), not copied | `/var/db/skep/backup/<label>-<UTC>/agent.db` | file mode 0600 (`internal/dbbackup/dbbackup.go:96`, `:117`) | `-keep N` (default 3, `backupdir.go:12`); pruning by directory name time stamps | By hand: `install … agent.db` (`docs/installation/upgrading.md:229-236`); no restore command (`grep -n -i restore cmd/skep-agent/dbcmd.go`: no hit) | Going back to 0.1 run on blazanov 2026-11-26 (`upgrading.md:222`) |
| `skep-api db backup` | `api.db` the same way (users' hashes, sessions, access log) (`internal/dbbackup/dbbackup.go:1-5`, `:68`) | same directory, `api.db` | 0600 | same | By hand, same | same |
| `skep-cluster db backup` | Document format 1: the state machine's snapshot (users with hashes, members with pins and API pins, pendings, guests, reservations, operation IDs, indexes); no private key, no TLS key, no audit (`internal/cluster/clusterbackup/clusterbackup.go:1-48`) | `/var/db/skep/backup/<label>-<UTC>/cluster-store.json` (fixed parent, `cmd/skep-cluster/backup.go:22-24`) | written by root | deletes nothing unless `-keep N` (Andy A2, `0013-clustering.md:4379-4384`) | `skep-cluster db restore FILE [-cluster-id ID]`: new cluster ID, epoch + 1 (`recover.go:36-63`; ADR 0013 amendment 14) | `tests/integration/backupcheck`; lab 8g-2 (`8g2-2088e85-20261204.md`) |
| The upgrade's backups | All three above, one directory per upgrade, before the restart (`dbbackup.go:1-10`) | same | same | `skep-setup upgrade` passes `-keep 3` unless told otherwise | as above | maint1 logs (D7 section of the results file) |
| Audit archives | Sealed monthly segments of the agent's audit log and the API's access log (ADR 0007) | the archive directories, mode 0700 (`internal/auditarchive/archiver.go:50`, `:183`) | owner only | Skep never deletes archive segments (CLAUDE.md, milestone 4c) | `audit verify`, `audit export` | `tests/integration/retention` |

`docs/installation/upgrading.md:89` (at `ebc352b`; corrected in the same PR) still says "There is no restore of
the cluster store yet (step 8g)"; `skep-cluster db restore` exists since
step 8g-2 (`cmd/skep-cluster/restore.go`).

**A host that lost its disks** could get back, from copies the operator
moved off the host: `agent.db`, `api.db`, the cluster state (through a
restore, as a new cluster), the sealed audit segments. It could **not**
get back: any guest disk, jail root or template (no guest backup exists,
R4/R5); the VM state directory (`uefi-vars.fd`, `bhyve.conf`); the node
key and the API node key (`clusterbackup.go:7`, "no private key"); the
configuration files under `/usr/local/etc/skep`; the cluster audit. Every
backup is written to the same host's `/var/db/skep/backup`; **not found**:
any code that copies a backup off the host (searched `scp\|rsync\|http.*Post`
in `internal/dbbackup`, `cmd/skep-cluster/backup.go`).

---

## H. The replicated state M9 would extend

### H.1 Entry types and versions (level 1, `clusterstate/featurelevel.go:14-39`)

| Type | Versions | Apply rule (one line) | File:line |
|---|---|---|---|
| `cluster.init` | 1 | Creates the cluster ID and the first member | `entry.go:48` |
| `member.address` | 1 | Changes a member's address; only a one-node cluster changes its own | `entry.go:51` |
| `pending.create` | 1 | Admits a host (ID, name, address, pin, expiry) | `entry.go:54` |
| `pending.withdraw` | 1 | Removes a pending entry before use | `entry.go:57` |
| `pending.expire` | 1 | Removes a pending entry past its expiry (leader's clock) | `entry.go:60` |
| `member.join` | 1, 2 | Consumes the pending entry, member in state `joining`; v2 adds the host's guests | `entry.go:63`; `joinguests.go` |
| `member.promoted` | 1 | State `member` once a voter | `entry.go:66` |
| `member.removing` | 1, 2 | State `removing`; v1 refused while the node owns anything; v2 with the exact counts | `machine.go:730-792` |
| `member.removed` | 1 | Deletes the member, its pins, and (D6) its guests and reservations | `machine.go:794-815` |
| `member.key_add` / `member.key_done` | 1 | Next pin added / rotation ended | `entry.go:76-79` |
| `member.api_key` | 1 | Sets the member's API pin | `entry.go:83` |
| `member.maintenance` | 1 | Sets or clears the maintenance flag | `entry.go:86` |
| `cluster.feature_level` | 1 | Raises the level; lower refused; above this build's max stops the machine | `featurelevel.go:129-160` |
| `user.create/update/password/rehash/delete`, `users.import` | 1 | Users (roles are not replicated: three built-in role IDs) | `users.go:14-25` |
| `guest.reserve/release/add/remove` | 1 | B.1 | `guests.go:183-287` |

An entry a build cannot apply stops the state machine ("stalled"), never
skipped (ADR 0013 B5, `0013-clustering.md:998-1001`). Snapshot format:
**9** (`machine.go:948`), written only while the level is above 1; formats
7 and 8 only while a member has an API pin / is in maintenance
(`machine.go:936-948`, `:1025-1048`); all formats are still read.

### H.2 Where a level is checked

| Point | File:line |
|---|---|
| The writer, before `Apply` | `internal/cluster/store/store.go:310-311` (`WriteRefusal`); also `service/featurelevel.go:51-55` |
| Apply | `clusterstate/machine.go:406` (`levelRefusal`) |
| A refusal check without applying | `clusterstate/recover.go:77-80` |
| The raise | Accepted only when every member answers `features` with a high enough max (`service/featurelevel.go:95-110`, `:216`) |
| The join | Refused outright above level 1 (`service/peer.go:229-237`) |

### H.3 B5 as the ADR states it now

`0013-clustering.md:979-1048`: every entry has a type and version; writers
produce only entries at or below the stored feature level; the level is
raised by an explicit operation accepted when every member supports it; a
too-old node is refused at join; a too-new node writes at the cluster's
level; an entry a node cannot apply stops it; forwarding between builds is
per operation with `503 node_version_mismatch`. Amendment 6 and 13 notes
at `:1047-1048`: level 1 only; a join above level 1 is refused outright;
every member must run 8f-2 or later first.

### H.4 What adding one entry type cost

| PR | Entry added | Files | Lines | Areas touched (directories) |
|---|---|---|---|---|
| #124 (`010fa10`, step 8f-2) | `member.maintenance` + snapshot format 8 + agent migration 0006 | 93 | +5569 −141 | `cmd/skep-cluster` 8, `internal/setup` 7, `clusterstate` 7 (+5 golden testdata), `internal/tasks` 5, `internalapi` 4, `service` 4, `cmd/skep-setup` 4, `database` 3, `api` 3, `skepctl` 3, docs 6, `api/openapi.yaml`, `web/src/api/schema.d.ts`, `migrations/sqlite/agent/0006` (`git show --stat 010fa10`) |
| #135 (`2a92b33`, step 8g-1) | `cluster.feature_level` + level table + format 9 | 57 | +3373 −240 | `clusterstate/entry.go`, `featurelevel.go` (new), `machine.go`, golden tests, `api/openapi.yaml`, `web/src/api/schema.d.ts` (`git show --stat 2a92b33`) |

### H.5 D12: the join, step by step

From `cmd/skep-cluster/join.go` (`runJoinRequest` `:137`, `runJoin` `:376`)
and the 8g-1 facts F2 (`docs/decisions/0013-evidence/8g1-facts-20261204.md:40-68`):

| # | Step | Host | Joining host's `skep_cluster` |
|---|---|---|---|
| 1 | `join-request`: reads "alone" from the store as the service account | joining | **stopped** (`join.go:190-208`) |
| 2 | Starts the service, waits for the listener; prints the request line (node ID, name, address, pin) | joining | running (`join.go:211-235`) |
| 3 | `admit` on a member: `pending.create` (`service/peer.go:483`, `:619`) | member (leader writes) | running |
| 4 | `join`: refuses in maintenance; parses the admission; checks ports | joining | running (`join.go:405-420`) |
| 5 | Lists the guests (shown); sets the agent's drain (`join`); waits for unfinished tasks; lists again | joining | running (`join.go:439-478`) |
| 6 | Stops the service; the stage (as the service account) moves the one-node state aside and makes the **join call** to the leader | joining → leader | **stopped** (`join.go:505-508`; `service/stage.go:43`) |
| 7 | Leader's `handleJoin` (`service/peer.go:199-260`): pending check, level check (refused above 1), guest checks, writes `member.join` | leader | stopped |
| 8 | Starts the service with `join.json`; clears the drain | joining | running (`join.go:509-520`) |
| 9 | Leader adds the voter, writes `member.promoted`; `waitJoined` | both | running (`join.go:557-562`) |

| Message | Fields | Room for the joiner's highest level | An older build with an unknown field |
|---|---|---|---|
| Request line (`joincode.Request`) | `node_id`, `name`, `address`, `pin` (`joincode.go:40-62`) | No field | Refused: decoded with `DisallowUnknownFields` (`joincode.go:166`) |
| Admission (`joincode.Admission`) | `cluster_id`, `for`, `members`, `expires_at` (`:66-74`) | No field | Refused (same decoder) |
| Join call (`service.JoinRequest`) | `op_id`, `guests` (`service/peer.go:29-32`) | No field | Refused: requests decoded strictly (`peer.go:141`) |
| Join answer (`service.JoinAnswer`) | `cluster_id`, `members` (`peer.go:36-39`) | No field | Refused: peer RPC answers decoded with `DisallowUnknownFields` (`raftnet/peerrpc.go:276`) |
| `features` (`FeaturesAnswer`) | `max_feature_level` (`service/featurelevel.go:27-29`) | Is the field; asked only of running members | An operation a build does not know is refused by the transport (`forbidden`) (8g1 facts F3) |

---

## I. Tasks and actors

- A task records: `actor` (ID and name, asserted by the caller), the
  kernel-verified `peer_uid`, `request_id`, `source_ip`, and for a
  forwarded request `origin_node` and the `envelope`, stored in the
  "requested" audit entry, not verified by the agent
  (`internal/tasks/task.go:102-131`; `migrations/sqlite/agent/0002_task_engine.sql:12-16`).
  Tasks are not replicated (ADR 0013 A7, `0013-clustering.md:246-258`).
- **Tasks Skep submits itself (actor `system`):** `discovery.refresh` at
  agent start (`cmd/skep-agent/main.go:430-438`) and `maintenance.retention`
  daily (`main.go:441-455`), both with the agent's own UID; the drain's
  expiry is audited as `system` (`drain.go:123`); the port check's audit
  (`portcheck.go:324`). `system` is a reserved user name
  (`internal/auth/policy.go:51-53`). In maintenance these housekeeping
  types are accepted only from actor `system` (`internal/tasks/maintenance.go:47-65`).
  **Not found:** any guest task submitted by Skep itself (searched
  `audit.System` in `--include=*.go internal cmd`, non-test, listed above).
  Reconciliation writes the inventory as actor `reconciliation`, not agent
  tasks (`guestapi.go:32`).
- **Drain:** refuses every new task for 60 s unless renewed; running tasks
  go on; running guests untouched; in memory only (`drain.go:9-24`,
  `:54-71`). **Maintenance:** refuses every new task but `vm.stop`,
  `vm.force_stop`, `container.stop` (any actor) and the two housekeeping
  types (`system`); kept in `agent.db`; running tasks not touched;
  "Nothing is stopped by setting it" (`maintenance.go:1-77`;
  `docs/administration/cluster.md:1005-1012`).
- **A task for a guest the agent does not hold yet:** not possible; every
  guest task looks the guest up in `agent.db` (`vm/actions.go:193-199`;
  A.3). The only creating tasks build their own row.

---

## J. Guest networking across nodes

- A NIC needs: a bridge on the node's allow-list (`network.bridges`;
  Skep creates none, `internal/config/confinement.go:147-150`), never with
  a management interface as member (`:151-153`); a tap (VM) or epair
  (jail) made at start and added to the bridge (`hostops/net.go:33-63`,
  `jailnet.go:446-489`); the netgraph port filter (ADR 0011), refused at
  start when its modules are missing (`docs/installation/upgrading.md:327`).
- VLANs: `vlan_tag` must stay empty (triggers, `0004_virtual_machines.sql`);
  a VLAN reaches a guest only through the operator's bridge setup; the
  filter reads the bridge's `vlanfilter` and untagged VLANs
  (`portfilter.go:89-99`).
- **Nothing records that two nodes offer "the same" network:** `grep -rn
  -i bridge --include=*.go internal/cluster` (non-test) finds nothing; the
  inventory has no network field (R2); `network.bridges` is per node.
- For the same guest started on another member these would differ or need
  to exist there: the bridge name, the bridge's members and VLAN setup, the
  netgraph modules, the MAC uniqueness check (per node, E.4), the tap or
  epair names. A jail's addresses are in its own `rc.conf`
  (`containers/network.go:240-244`, `sameAddressing`).

---

## K. What the interfaces already have

| Place | HA, backup, replication, migration, fencing, witness |
|---|---|
| `api/openapi.yaml` | `grep -n -i -E '\bHA\b|high.availab|backup|replicat|migrat|fenc|witness|STONITH|watchdog'`: only "replicated" in descriptions of the users, the inventory and maintenance (`:52`, `:76`, `:2504`, `:2672`, `:4109`). No route, schema or error code for any of them. |
| Permissions (`internal/auth/permissions.go:8-48`) | `system:read`, `node:read`, `task:read`, `task:cancel`, `user:read`, `user:manage`, `role:read`, `audit:read`, `vm:read/write/delete/power/console/snapshot`, `storage:read`, `storage:write`, `container:read/write/delete/power/snapshot`, `cluster:manage` (admin only, through `*`), `*`. None named for HA or backup. |
| Roles | Three built-in roles in `api.db` (`migrations/sqlite/api/0002_authentication.sql:34-44`, updated `0004`, `0005`); users carry one of the three IDs (`clusterstate/users.go:14`, `:34`); roles are not replicated. |
| `skepctl` | No hit for the words (`grep -rn -i -E … cmd/skepctl`). |
| Web interface | Menu entries "High availability" (`/ha`, planned: "Fencing, ownership, and recovery policy.", Milestone 9) and "Backups" (`/backups`, planned: "Backup jobs, schedules, and restore.", Milestone 9) in `web/src/app/navigation.ts:69-80`, both placeholders (`PlannedPage.tsx`; ADR 0008 `:63`, `:99`); `BackupIcon` and `HaIcon` exist (`components/icons.tsx:119`). |
| User documents | No fencing, no HA, no live migration, no shared storage, no guest backup in 0.2 (`README.md:20-21`, `:70`; `docs/release/0.2/known-issues.md:19-20`, `:53`, `:124`; `docs/release/0.2/release-notes.md:169`); `docs/administration/cluster.md:668` (no fencing of dropped hosts). ADR 0010 defers full clones (`zfs send | zfs receive`), scheduled snapshots and pruning to "the backup milestone" (`0010-storage-and-jails.md:188-190`, `:202`, `:664`). |
| Reserved names | The paths `/ha` and `/backups` in the web interface (`web/src/app/navigation.ts:70`, `:76`); the user name `system` (`internal/auth/policy.go:51-53`). **Not found:** any reserved API path or error code for HA or backup (the `api/openapi.yaml` search in the first row). |

---

## L. What the tests and the lab can show

- **`internal/cluster/clustertest`:** one real one-node `skep-cluster` in
  the test's process, for `skep-api`'s tests (`clustertest.go:1-4`); start,
  stop, restart, backup, restore (`:54-246`).
- **Service tests (`internal/cluster/service/*_test.go`):** an in-process
  multi-node harness: real TLS on its own loopback address and port 8444,
  its own data directory, store and service per node (`cluster_test.go:44-63`);
  operations admit, join, remove, start, stop, rotate (`harness` methods);
  **injected clocks** through an offset on the service's `now`
  (`cluster_test.go:30-43`; `clock_test.go:12-41`); this does not move
  the library's timers. Step hooks for crash points (`tnode.hook`,
  `rhook`). **Not found:** a partition primitive (`grep -rln -i partition
  --include=*_test.go internal/cluster`: no hit), a slow-disk fault, a fake
  agent in the cluster tests (`grep -rln -i -E
  'slow.?disk|fsync.?delay|fakeAgent|agent fake|hostfake' internal/cluster
  --include=*_test.go`: no hit). `internal/hostops/hostfake` fakes pools,
  bridges, taps and guests for the agent (`docs/architecture/overview.md:407-411`).
- **Lab drivers** under `tests/integration/`: `cluster` (probe tool and the
  results' shell drivers, including pf scripts such as `8e1-pf.sh`),
  `backupcheck` (cluster backup check), `forwardprobe`, `consoleprobe`,
  `agentsock`, `peercred`, `apitls`, `adminprompt`, `rcd`, `retention`,
  `skepctl`, `setup`, `release`, `storage`, `jails`, `vm`, `pkgrepo`,
  `bare-metal` (runbook); the web lab `web/lab/run.sh` (L1–L5, N1–N5).
- **From CLAUDE.md's lab rules, as facts:**
  - pf partition rules only on smith, langrishe and star, only ports 8444
    and 8445 between lab addresses, in an anchor, with a disable timer set
    first, nothing persistent, only when a prompt says so; never on hearst
    (CLAUDE.md, "Development environment").
  - Reboots need Andy unless a prompt approves one ("Still requires Andy").
  - Proxmox commands only on `garrett`, only when a prompt says so and
    names the VM; never on `swearengen` or `wu`. star and blazanov run on
    garrett; smith, langrishe, merrick and hearst run on swearengen.
  - Persistent loader.conf / sysctl / kld changes need Andy; on the lab
    VMs kldload and sysctl.conf changes only when the prompt approves.
  - So today's standing approvals do not cover: a power-off or reset of a
    lab VM (a Proxmox command, and only on garrett: star, blazanov), a
    reboot, arming a watchdog (`watchdogd`, `kldload` of a watchdog
    driver), or any of these on smith or langrishe (their Proxmox host is
    swearengen, where no command is allowed).

---

## M. Backlog rows that touch M9

From `docs/backlog.md` at `ebc352b`; open rows only (struck-through rows
are closed). First sentence, then its "when".

| Line | First sentence (shortened where marked …) | When |
|---|---|---|
| 12 | What the cluster page cannot show, because `GET /cluster` does not carry it: each member's feature level …; the Raft term and commit index; … | When the view carries them |
| 16 | `state_machine.up_to_date` in `skep-cluster`'s status reads true on a restarted member before its commit index has arrived | With the next change to `skep-cluster`'s status |
| 19 | `skep-cluster` health is `ok` while a key rotation waits for the leader to add the next pin | A later step |
| 20 | Status shows three voters and health `ok` for about 4 s while a returning follower is still one entry behind | A later step |
| 21 | A member removed while it was cut off stays a candidate after the heal and logs two `requestVote` errors … until it is wiped | A later step |
| 22 | `skep-api`'s `node_forwarding` health check stays `ok` while a peer's port 8445 is unreachable | A later step |
| 26 | Fencing of a dropped half: dropped hosts that are a majority of the old Raft configuration … elect a leader of the old cluster again under the same cluster ID | After 0.2 |
| 27 | `skep-api`'s `/health` does not show `skep-cluster`'s checks `dropped` and `removal_applied` | A later step |
| 28 | `skep-cluster status` on a node without a leader prints an empty `Cluster ID:`, `Epoch: 0` and "up to date, last Skep entry 0" | A later step |
| 29 | After a restore, `skep-api`'s node-to-node pin is registered again by the node, but no test runs the API listener on a restored node | With the lab run of step 8g-2 |
| 30 | A restore leaves `replaced.<UTC time>/`, with every password hash, until the administrator deletes it | After step 8g-2 |
| 31 | `skep-cluster` hosts without NTP are only warned about by health (`clock`) | After step 8e-2b |
| 38 | Before any feature level 2 exists, design how a joining host's build is checked | Before any feature level 2 is added |
| 39 | A node that receives a snapshot at a feature level its build does not support refuses the restore, but nothing marks the node stalled | When feature level 2 exists |
| 40 | A per-origin limit in the forwarding replay cache | After 8e-2b |
| 41 | Forwarding: field-level differences between builds are not detected | A later step |
| 42 | skepctl gives up on a request after 30 s while a forwarded write may be answered after up to 50 s | With a later skepctl change |
| 43 | Forwarding: a path with its query over 2048 bytes is refused | Decide with the next change of the `node` rule |
| 44 | After `skep_cluster` restarts on a node, its `skep-api` accepts forwarded requests only once the leader has reached the node again and its log is applied: 7 s and 10 s … | Look at with step 8f |
| 45 | A create whose inventory writes and agent calls all run to their limits takes about 110 s | Before 1.0 |
| 115 | A member that was down while a node was removed still pins the removed node until it has caught up; a hostile removed node can reach it first … | After Milestone 8; needs its own design and Andy's approval |
| 119 | Renaming a guest: a name conflict … is resolved only by deleting one of the two guests | A later step |
| 121 | A host with more than 1000 guests (or 160 KiB of guest names) cannot join | Revisit if a host needs it |
| 132 | Every node asks every member's status every 10 s (n² status RPCs …) | After Milestone 8 |
| 144 | `skep-cluster remove` is refused while another member is joining | After Milestone 8 |
| 146 | The cluster audit has no external anchor | After 0.2 |
| 147 | A key rotation waits for every member to apply the new pin; a member that stays down blocks it | After Milestone 8 (HA design) |
| 150 | The multi-node tests of `internal/cluster/service` run past `go test`'s default 10-minute limit per package | After Milestone 8 |
| 168 | `store.ReadState` and `ReadServers` … open `raft.db` read-write and write to it although they only read | A later step |
| 169 | Backup pruning goes by the directory names' time stamps | Accept or revisit |
| 174 | Going back to an earlier package after maintenance was ever used … | Step 8g (feature level, restore) |

---

## N. Needs a lab probe

Nothing below was run. "Approval" says whether today's rules (CLAUDE.md)
already allow it in a lab prompt (read-only discovery is allowed when a
prompt names it), or what extra approval it needs.

| # | Question | Host | Exact read-only command | Approval beyond today's rules |
|---|---|---|---|---|
| N1 | Which watchdog devices and drivers the lab VMs have, and whether `watchdogd` is enabled | langrishe, star, smith | `ls -l /dev/fido /dev/watchdog* 2>&1; sysrc -n watchdogd_enable 2>&1; kldstat -v \| grep -i -E 'wd\|watchdog\|ichwd\|itco'; sysctl -a \| grep -i -E '^hw\.(wd\|watchdog)\|^debug\.watchdog'` | None (read-only) |
| N2 | Whether the Proxmox VM has a virtual watchdog device configured | garrett (for star, blazanov) | `qm config 943 \| grep -i watchdog; qm config 944 \| grep -i watchdog` | **Yes:** a Proxmox command, needs a prompt that names the VM; impossible for smith/langrishe (swearengen) |
| N3 | Whether an armed watchdog that is not patted resets the VM | star or blazanov | (not read-only: arming the watchdog, e.g. `watchdog -t 16` then stopping the patting) | **Yes:** arming a watchdog is not covered; a reset is a reboot |
| N4 | What FreeBSD's shutdown does to Skep's runners, bhyve and Skep's jails (order, signals, time allowed) | any lab VM | `grep -n -E 'rcshutdown_timeout\|kern_shutdown\|shutdown' /etc/rc.shutdown /etc/defaults/rc.conf; sysctl kern.init_shutdown_timeout; rcorder -k shutdown /etc/rc.d/* /usr/local/etc/rc.d/* \| tail -20; grep -n -E 'KEYWORD\|jail_list\|jail_reverse_stop' /etc/rc.d/jail` | None for the read; observing it on a running guest **needs a reboot** |
| N5 | Whether bhyve is in the guest's ACPI-shutdown path at host shutdown (i.e. whether a guest gets the power button before the host goes down) | a lab VM with a guest | (observation only during a reboot: `tail -f /var/db/skep/agent/vm/<id>/bhyve.log` over ssh while the host shuts down) | **Yes:** a reboot |
| N6 | The ZFS send/receive features of the pools (for a replication design) | langrishe, star (`zroot`), smith (`tank`) | `zpool get -H all zroot \| grep -E 'feature@(bookmarks\|bookmark_v2\|large_blocks\|embedded_data\|extensible_dataset\|encryption\|redaction_bookmarks\|block_cloning)'; zfs --version; zfs get -H receive_resume_token zroot/skep 2>&1` (with `tank` on smith) | None (read-only) |
| N7 | What `zfs send` of a clone (jail root, cloned VM) contains without `-R`/`-i`, and its size | a lab VM with a jail | `zfs list -o name,origin,used,refer -r zroot/skep/jail; zfs send -nvP zroot/skep/jail/<id>@skep-<sid>` (dry run, `-n`) | None if `-n` dry-run counts as read-only; else a prompt |
| N8 | Network reachability for a guest moved between nodes: which bridges and VLAN setups exist on each member | smith, langrishe, star | `ifconfig -g bridge; for b in $(ifconfig -g bridge); do ifconfig $b; done; grep -n bridges /usr/local/etc/skep/agent.json` | None (read-only) |
| N9 | CARP availability on the lab VMs | any | `kldstat -q -m carp && echo loaded; ls /boot/kernel/carp.ko; sysctl net.inet.carp 2>&1 \| head` | None (read-only) |
| N10 | How long a cut-off node keeps answering power actions and how long `skep-api` keeps quorum after the cut (C.1's up to 5 s plus 1–2 s) | smith, langrishe, star | With the partition rules of CLAUDE.md: `skep-cluster status -json` every 0.2 s and `curl` of `/api/v1/health`'s `Skep-Quorum` header on the cut node | **pf** under the existing partition-test rule (needs the prompt to say so) |
| N11 | Raft timings under guest load (ADR 0013 B11 "Revisit in Milestone 9 under guest load") | a lab VM with guests | `skep-cluster status -json` sampling during a guest CPU/disk load | Guest load on the lab VMs needs a prompt; time-bounded (CLAUDE.md) |
| N12 | Whether `hw.vmm` and the guest modules load at boot on each member (a guest restarted elsewhere needs them) | smith, langrishe, star | `kldstat -q -m vmm && echo vmm; kldstat -q -m nmdm && echo nmdm; kldstat -q -m netgraph && echo ng; grep -n -E 'vmm\|nmdm\|netgraph\|ng_' /boot/loader.conf` | None (read-only) |
| N13 | A power-off of a lab VM while it holds guests (the HA failure case) | star or blazanov | `qm stop 943` (not read-only) | **Yes:** Proxmox command on garrett with a prompt naming the VM; impossible for smith/langrishe |

---

## O. Questions the facts raise

1. (A, R3) Which guests may ever be started without a user request, and on which event: a host boot, a node loss elsewhere, both, or neither?
2. (A.2) What happens to running guests at a host shutdown today, and is that what an HA node needs before it is restarted elsewhere (N4, N5)?
3. (B.1) Does a guest change owner while it exists under HA, which would need an entry type that moves ownership (none exists), or does HA keep ownership and move only the running?
4. (B.2) Does the agent learn anything of the cluster (an owner, an epoch, a lease) for HA, given that today only the maintenance flag reaches it, through `skep-api`?
5. (B.3) What decides between two holders of one guest ID after a restore of `agent.db` onto another host, since IDs are random but copies carry them?
6. (C.1) Is `skep-api`'s quorum (a known leader, answer ≤ 15 s old, long poll ≤ 5 s on users only) the signal an HA rule rests on, or does it need a faster or different one?
7. (C.3, A5) Which power actions stay open without quorum once A5's Milestone 9 tightening applies: stops only, or also starts of guests not under HA?
8. (C.4) Is the dropped-majority case closed by code in M9 (backlog line 26, "After 0.2"), and with which stored state, since a dropped host holds nothing that says it was dropped?
9. (C.5) What tells the kept side that a member is down rather than slow, given that no per-member last-contact exists in Skep's status?
10. (D.1, N1–N3) Which fencing means exist on the target hardware and the lab VMs (watchdog, IPMI, Proxmox's API, none), and which may Skep rely on?
11. (D.2) Which clock would a guest lease rest on, given that cross-node times are wall-clock and only the clock health check bounds them (warning 5 s, critical 15 s)?
12. (D.3, D.4) Which process may stop guests for a self-fence, when the one that knows quorum (`skep-cluster`, unprivileged) has no channel to the one that can (`skep-agent`, root), and `skep-api` sits between them?
13. (E.2) Where would a restarted guest's disks come from on another node, given no shared storage and no `zfs send` today, and jails and cloned VMs whose datasets are clones of local origins?
14. (E.3, E.4) Which parts of a guest's definition (UEFI variables, `bhyve.conf`, pool and bridge names, MACs, template, media) travel with it, and which are re-derived on the target?
15. (E.4) Is a MAC unique per node enough once a guest can run on another node, since the inventory has no MAC?
16. (F) Which ZFS operations does replication need (send, receive, bookmarks, holds, resume tokens), and does the agent's confinement extend to receiving datasets it did not create?
17. (G) What does "backup" cover in 0.3: guests (disks, definitions), Skep's state, or both, and where may a backup be written off the host?
18. (G) Does a guest backup include a jail's template origin and a cloned VM's source snapshot, or only the guest's own data?
19. (H.1, H.4) Which new replicated entries does M9 need (HA flags, wanted state, placement, replication state), and does each need a feature level 2?
20. (H.5, backlog line 38) How is a joining host's build checked once level 2 exists, given that the first join call is made with its service stopped and no join message has room for a level?
21. (I) Which tasks would Skep submit by itself under HA (actor `system`), and how are they authorised and audited, given that today only housekeeping is?
22. (I) How does a guest arriving from another node get its first `agent.db` row, since no task adopts a guest?
23. (J) What makes two nodes' networks "the same" for a guest that moves, given that bridges are a per-node allow-list and nothing in the cluster records networks?
24. (K) Which permissions and roles HA and backup operations use (none exists; `cluster:manage` is admin only)?
25. (L) Which HA failure cases can the lab run under today's approvals (pf partitions on smith, langrishe, star), and which need a power-off, reboot or watchdog approval (N2, N3, N5, N13)?
26. (L) Does the in-process harness need a partition primitive, a fake agent or library-timer control for M9's tests, since it has none today?
27. (C.2, R9) Do the Raft timings (1 s heartbeat and election, 500 ms lease) stay for HA under guest load (N11)?
28. (R1, backlog line 16) Does M9 rely on `up_to_date` (or a successor) as "current", given that it reads true before the first commit index after a restart?
