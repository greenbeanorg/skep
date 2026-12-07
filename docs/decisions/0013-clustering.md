# ADR 0013: Clustering (Milestone 8)

- Status: **Accepted** (Andy, 2026-11-24). Rewritten on 2026-11-24 as the
  Milestone 8 design, after Andy chose the direction (Raft inside Skep)
  with the review chat on 2026-11-24. Part A records those decisions in
  direction. Part B is the design as proposed and then revised by his
  answers and the final review. Part C holds the answers and the final
  review; no question is open.
- **Amendment 1 (2026-11-24)** is **Accepted** (Andy, 2026-11-24). It is
  at the end of this document and is worked into B1, B2, B3, B4, B6 and
  B13, each changed passage marked "Amended (amendment 1)". Its open
  question (what "has applied" means after a restart) was answered with
  option a: the durable applied-membership file.
- **Amendment 2 (2026-11-25)** is **Accepted** (Andy, 2026-11-25, by
  approving the merge of the step 8b-2a PR, with the review's fixes
  F1–F10 worked into it). It is at the end of this
  document and records what the build of removal, `leave --wipe`, `join
  --abandon` and `listen -none` changed or added to the accepted text;
  the passages it changes are marked "Amended (amendment 2)".
- **Amendment 3 (2026-11-25)** is **Accepted** (Andy, 2026-11-25, by
  approving the merge of the step 8b-2b PR, with the review's fixes F1 to
  F9 and V2 worked into it). It records the build of
  step 8b-2b (key rotation, the cannot-say byte, the per-node connection
  limit, clock health, the cluster audit) and adds the entry-version rule
  to B5.
- **Amendment 4 (2026-11-25)** is **Accepted** (Andy, 2026-11-25, by
  approving the merge of the step 8c-1 PR, #115, with the review's fixes
  F1–F7 worked into it). It records what the
  build of step 8c-1 (users in the replicated log, `skep-api`'s read copy,
  degraded login, `skep-api admin` through the cluster, the import of a
  0.1 host's users) changes in the accepted text, and splits step 8c into
  8c-1 and 8c-2. It is at the end of this document; the passages it
  changes are marked "Amended (amendment 4)".
- **Amendment 5 (2026-11-25)** is **Accepted** (2026-11-26, PR #116): step
  8c-2.
- **Amendment 6 (2026-11-26)** is **Accepted** (2026-11-26, Andy, PR
  #117): step 8d-1. It records the build of
  step 8d-1 (the agent's drain and operation table, the replicated guest
  inventory, reconciliation, the limit on a node without quorum), splits
  8d into 8d-1 and 8d-2, and adds a fourth in-place change to B5. It is at
  the end of this document; the passages it changes are marked "Amended
  (amendment 6)".
- **Amendment 7 (2026-11-26)** is **Accepted** (2026-11-26, Andy, PR
  #118): step 8d-2. It records a join with guests as `member.join`
  version 2, `remove --forget-guests` as `member.removing` version 2 with
  counts, the fifth in-place change to B5, and the two limits of a join's
  guest list. It is at the end of this document; the passages it changes
  are marked "Amended (amendment 7)".
- **Amendment 8 (2026-11-26)** is **Accepted** (2026-11-27, Andy, PR
  #119): step 8e-1, skep-api's node-to-node key and its pin
  registered by the node itself (`member.api_key`, with a guard), the node
  listener on 8445, the signed envelope and the first forwarded routes.
  It is at the end of this document; the passages it changes are marked
  "Amended (amendment 8)".
- **Amendment 9 (2026-11-30)** is **Accepted** (2026-11-30, Andy, PR
  #120): every guest route but the serial console
  and every node route is forwarded, a guest can be created on another
  node, and step 8e-2 is split into 8e-2a and 8e-2b. It is at the end of
  this document; the passages it changes are marked "Amended (amendment
  9)".
- **Amendment 10 (2026-12-01)** is **Accepted** (2026-12-01, Andy, PR
  #122): the VM serial console through another
  node, `skep-cluster key rotate --api`, and `leave --wipe` removing the
  API node key. It is at the end of this document; the passages it
  changes are marked "Amended (amendment 10)".
- **Amendment 11 (2026-12-01)** is **Accepted** 2026-12-01 (Andy, with the
  merge of PR #123; step 8f-1). It records the upgrade's drain, the
  backup of the cluster store and the drain clear by reason, splits step
  8f into 8f-1 and 8f-2, and holds Andy's rules for maintenance mode
  (8f-2). The passages it changes are marked "Amended (amendment 11)".
- **Amendment 12 (2026-12-01)** is **Accepted** 2026-12-02 (Andy, with the
  merge of PR #124). It records maintenance mode: the replicated
  flag `member.maintenance`, `skep-api` applying it to its own agent, the
  agent's persisted mode and its refusal rule. It is at the end of this
  document; the passages it changes are marked "Amended (amendment 12)".
- **Amendment 13 (2026-12-04)** is **Accepted** 2026-12-04 (Andy, with the
  merge of PR #135; step 8g-1): feature
  levels, `cluster.feature_level`, the raise, and the removal of the
  guards of `member.api_key` and `member.maintenance`. It is at the end of
  this document; the passages it changes are marked "Amended (amendment
  13)".
- **Amendment 14 (2026-12-04)** is **Accepted** 2026-12-05 (Andy, with the
  merge of PR #136; step 8g-2): `skep-cluster
  recover`, `skep-cluster db restore` with a new cluster ID, the leader's
  removal of dropped members and the health check `dropped`. It is at the
  end of this document; the passages it changes are marked "Amended
  (amendment 14)".
- Date: 2026-11-23 (evaluation draft), 2026-11-24 (rewritten as the design)
- Depends on: [ADR 0004](0004-privilege-boundary.md) (privilege boundary),
  [ADR 0005](0005-agent-task-engine.md) (task engine),
  [ADR 0006](0006-api-split-authentication-tls.md) (API split,
  authentication, TLS), [ADR 0007](0007-retention.md) (audit sealing),
  [ADR 0010](0010-storage-and-jails.md) (allow-lists),
  [ADR 0012](0012-installer.md) (installer, upgrade, UID 409),
  [agent drain proposal](../proposals/agent-drain.md).
- Evidence:
  - [Raft prototype measurements, 2026-11-24](0013-evidence/raft-prototype-20261124.md)
    (`hashicorp/raft` on smith, langrishe and star; branch `probe/m8-raft`).
  - Package queries on langrishe for the rejected options, 2026-11-23
    ([0013-evidence/](0013-evidence/), [appendix](#appendix-evidence-for-the-rejected-options)).

## Summary

Skep 0.2 joins hosts into one cluster with one login and one view. Each
host keeps running its own guests; a request about a guest goes to the node
that owns it. There is no migration, shared storage or HA in 0.2.

A new unprivileged service, `skep-cluster`, runs on every node. It embeds a
Raft library, holds the cluster membership and a small replicated store
(users and roles, membership, the guest inventory with each guest's owner,
cluster-wide settings) and talks to other nodes' `skep-cluster` over mutual
TLS 1.3, on clustered nodes only. It never talks to the agent. `skep-api` reads and writes the
replicated store through `skep-cluster` on its own node, and forwards
requests to the API of the owning node. Each node's agent stays the
authority for its own guests and tasks.

The prototype measured `hashicorp/raft` v1.8.0 with pure-Go stores on
three FreeBSD 15.1 VMs: leader failover in 1.7–2.5 s with the library's
default timeouts, a median commit of 5.6–8.2 ms, recovery without help
after a full stop, correct refusals without quorum, and peer identity
checked per RPC. It also showed four things the design must handle: a
write that returns an error may still commit, a removed node is never told,
a witness voter can become leader, and the library's network transport
does not let the receiver check who sent an RPC.

## Context: what exists today

Checked against the code on 2026-11-24 (main at `4bd0c6a`):

- **Two processes, two databases** (ADR 0004). `skep-api` runs as `skep`
  (UID 409, ADR 0012), is the only network listener, and owns `api.db`
  (users, roles, sessions, access audit). `skep-agent` runs as root, listens
  only on `/var/run/skep/agent.sock`, and owns `agent.db` (node identity,
  VMs, storage, jails, tasks, operation audit).
- **The socket admits UIDs 0 and `skep`** (`internalapi.ListenOptions.AllowedUIDs`,
  set in `cmd/skep-agent`). No internal operation is restricted to root
  today; every route is open to both allowed UIDs.
- **Every agent request carries an actor** asserted by the API
  (`Skep-Actor-Id`, `Skep-Actor-Name`); the agent records it and the
  kernel-verified peer UID, and makes no authorization decision (ADR 0004
  decision 4: "multi-node operation is the trigger for moving to signed
  tokens that the agent verifies").
- **Task submission** (`tasks.Engine.Submit`) refuses under the engine's
  lock: `shutting_down` when the engine is not started, `queue_full` when
  the queue is full (an idempotent replay is still answered), and
  `resource_busy` / `idempotency_key_conflict` from the store. Every
  refusal is audited. Tasks are not replicated and are never resumed after
  a restart (ADR 0005). Each task row already stores its `node_id`.
- **Node identity** is a random UUID created in `agent.db` at first start
  (`database.EnsureLocalNode`), independent of the hostname.
- **Guests:** `virtual_machines` and `containers` rows have a `node_id`
  owner column. VM and jail names are each `UNIQUE` within one node's
  `agent.db`.
- **Sessions** are opaque tokens stored hashed in `api.db`; changing a
  password, disabling a user, changing a role, or deleting a user deletes
  that user's sessions in the same transaction (`apidb.UserStore`). Roles
  are one global role per user, built-in `admin`, `operator`, `viewer`
  (ADR 0006 decision 5).
- **TLS:** `skep-api` generates its own ECDSA P-256 key and self-signed
  certificate, renews with the same key, and clients pin the SHA-256 of the
  public key (ADR 0006 decision 6). There is no cluster CA, no node key and
  no node-to-node channel.
- **Confinement is local:** `agent.json` (root-owned, `0600`) allow-lists
  pools, directories, bridges and the management interface, and is not
  editable through the API (ADR 0004 rule 4, ADR 0010).
- **Upgrades** (`internal/setup/upgrade.go`): refuse if the agent has
  pending or running tasks; stop `skep_api`; wait up to `-wait` for tasks;
  back up both databases (`skep-agent db backup`, `skep-api db backup`);
  restart the agent, then the API, each verified.
- **Audit:** two logs, each sealed monthly into a hash-chained archive by
  the process that owns it (ADR 0007).

## Part A — Decided in direction by Andy, 2026-11-24

These are decisions of direction. Their details are in Part B.

### A1. Raft compiled into Skep

The cluster uses a Raft library compiled into a Skep binary. **Corosync,
Pacemaker and an external store (etcd, rqlite) are rejected.**

Reason: Corosync provides membership and messaging but does not replicate
application state, so Skep would still need its own replicated store on
top; it needs C libraries (libqb, kronosnet, nss) reached through cgo or a
helper, and a root daemon with its own keys outside Skep's identity; and
its two-node quorum device (`corosync-qdevice`/`corosync-qnetd`) is not
packaged on FreeBSD (appendix). Pacemaker would overlap Skep's own
controller and pulls Python, bash and glib. An external store is another
daemon to install, secure, upgrade and back up, whose failure is Skep's.

### A2. Pure Go stays a hard requirement

No cgo in any cluster component.

Reason: `GOOS=freebsd` cross-compilation from the Linux development and CI
machines must keep working, as it does for every Skep binary. The
prototype was built with `CGO_ENABLED=0`, including its stores.

### A3. A new unprivileged service, `skep-cluster`

`skep-cluster` holds the membership and the replicated log. It runs
unprivileged, and it **never talks to the agent**.

Reason: `skep-api` is stopped during upgrades (`skep-setup upgrade` stops
it first), and an API stop must not take the node out of the cluster; and
the node's cluster key must stay out of the process that parses browser
traffic. Keeping it away from the agent keeps the agent's single caller
(`skep-api`) and ADR 0004's boundary unchanged. **Amended (amendment
11):** an upgrade drains the agent and restarts `skep_api` last; it still
stops it for a moment, so the reason stands.

### A4. Two-node clusters: "no changes while one node is down"

A two-node cluster is supported. While either node is down, nothing that
needs the replicated store changes. A witness voter comes later.

Reason: with two voters Raft needs both for every commit (measured: three
runs, no write committed with one down). The alternative, letting one
survivor decide, is split brain without fencing.

### A5. What a node without quorum may do

A node that cannot reach a majority may:

- serve reads, marked as possibly stale (with the time it last heard from
  the leader);
- let an administrator log in;
- stop or start guests it already owns.

It may **not** create, delete or edit anything.

Reason: an unreachable node is not dead (CLAUDE.md), and its operator must
still be able to see and stop its guests; but anything that changes shared
state would diverge from the majority. **This start rule tightens in
Milestone 9:** a guest under HA management will not be started by a node
without quorum, because the majority may have started it elsewhere.

### A6. Scope of 0.2

One login, one view, many hosts, with each request forwarded to the node
that owns the resource. **No migration, no shared storage, no HA.**

Reason: the smallest step that gives operators one management plane, and
it needs none of the fencing that HA does.

### A7. What is replicated and what is not

Replicated through the log: **users and roles, the membership, the guest
inventory with its owner, and cluster-wide settings.**

Not replicated through the log: **task status** (each node's agent stays
the authority for its own tasks; other nodes ask it) **and sessions.**

Reason: tasks change state many times a second during work and are already
owned by the agent that runs them (ADR 0005); replicating them would put
the agent's hot path behind quorum. Sessions are per node: a login is a
local event, and a replicated session table would be a cluster-wide
credential store.

## Part B — Proposals for review

Each item was proposed for review. Andy's answers and the final review
(Part C) are worked into the text.

### B1. Join and trust (proposed; answered in Part C)

**Options for who vouches for a node:**

| Option | How | For | Against |
|---|---|---|---|
| a. Cluster CA held by one node | The founding node's `skep-cluster` holds a CA key and signs node certificates | Standard X.509 | A CA key on a node is a cluster-wide secret; revocation needs CRLs or short lifetimes; losing that node loses the CA |
| b. Cluster CA key replicated | Every node can sign | No single holder | Any one compromised node mints identities forever |
| c. Operator's offline CA | Skep never holds the CA key | Strongest custody | Every join and renewal needs the operator's CA; heavy for 0.2 |
| d. **Pinned node keys in the membership** | Each node generates its own key and self-signed certificate. The replicated membership stores, per node: ID, name, address, and the SHA-256 of its public key (SubjectPublicKeyInfo). A peer is accepted only if its key's hash is in the membership the receiver has applied | No CA key anywhere; removal takes effect as soon as a node applies it; same model as `skepctl`'s pinning (ADR 0006) | Custom verification code; a node that is behind does not yet know a newly added peer |

**Options for how a node joins:**

| Option | How | Outcome |
|---|---|---|
| i. Secret join token | A member issues a single-use secret; the new host presents it and is added as a non-voter | **Rejected.** A non-voter receives the whole replicated store, password hashes included, before anyone has confirmed which host it is; and every member must accept a connection from a key it does not know yet, to let the token be presented |
| ii. **Two-way fingerprint exchange** | Both sides learn each other's key pins out of band, before the first connection | **Recommended** (below) |

**Recommendation: d, with the fingerprint exchange ii.**

- **Key and certificate:** ECDSA P-256, generated by `skep-cluster` in its
  own directory (`/var/db/skep/cluster`, owned by the `skep-cluster`
  account, `0700`, key file `0600`) at `init`. `join-request` on a host
  that is already a one-node cluster **reuses that key** (Part C,
  follow-up answer 11) and creates one only on a host without. A wiped
  node (`leave --wipe`) gets a **new** key, so its old pin is never valid
  again. The certificate is renewed with the same key, so the pin does
  not change. Otherwise a new key only on `skep-cluster key rotate`
  (root, local): the new pin is added to the node's membership entry,
  then the old one removed, both through the log. **Amended (amendment
  1):** the old pin is removed only when **every member** in the Skep
  membership has applied the entry that added the new one (asked over
  Skep's own status RPC, as for a promotion, below). Until then both
  pins are accepted and health on every member names the member being
  waited for. With a member down, a key rotation cannot finish until
  that member returns or is removed.
- **Lifetime and renewal:** the certificate's validity does not carry the
  trust (the pin does), so a long validity (397 days, as `skep-api`) and
  automatic renewal with the same key. Go's verifier refuses an expired
  certificate even when the pin matches, so renewal is checked daily and
  its failure is a health warning.
- **The node ID:** one ID per node, the UUID the agent created in
  `agent.db` at first start (`database.EnsureLocalNode`), the same one
  guest and task rows carry as `node_id`. The service never talks to the
  agent (A3), so the root-run `skep-cluster init` reads it over the agent
  socket as root, as `skep-setup` reads the agent, and writes it to
  `cluster.json`. A wipe does not change it.
- **Two records, not one.** Skep's membership entries (ID, name, address,
  the two pins, a state) are ordinary Skep log entries applied by Skep's
  state machine. Raft's configuration (which servers exist and which
  vote) is a separate kind of log entry, written by the library's
  `AddNonvoter`, `AddVoter` and `RemoveServer`. The library accepts one
  configuration change at a time and no application data in it (checked
  in v1.8.0, `raft.go` `configurationChangeChIfStable` and
  `configuration.go`), so the two cannot be one entry. Their order and
  every crash point are below ("Order and crash points").
- **How a node joins, in three steps:**
  1. **On the new host, as root:** `skep-cluster join-request -address
     <addr>` prints a *request*: node ID, node name, address, the node
     key's pin, and the pin of `skep-api`'s node-to-node key (below).
     Nothing in it is secret. It refuses unless the local Raft
     configuration is this node alone, and it opens the listeners (below,
     "Where `skep-cluster` listens").
  2. **On a member** (root locally, or through the API with the
     `cluster:manage` permission; B2 says why the API keeps it):
     `skep-cluster admit <request>` commits a **pending** entry (ID,
     name, address, both pins, and an expiry time 30 minutes after the
     leader's clock at the proposal). It prints an *admission*: the
     cluster ID and the address and pin of every current member. Nothing
     in it is secret.
     - `admit` **refuses** an ID, name, address or pin that a member or
       another pending entry already has, and refuses on a node that has
       no listen address (the founding node must be given one first;
       below).
     - **Expiry is a log entry.** When the leader's clock passes a
       pending entry's expiry time it proposes an entry that removes it;
       the replicated state changes only by that entry, so every node's
       state stays the same. A listener may refuse a pending key
       **earlier**, by its own clock, once the expiry time has passed
       there; it never accepts one after the expiry entry is applied.
     - **Withdrawal:** an administrator can withdraw a pending entry
       before it is used (`skep-cluster admit --withdraw <name>`, root
       locally or `cluster:manage` through the API).
     - Creation, use, expiry and withdrawal are audited (B10).
  3. **On the new host, as root:** `skep-cluster join <admission>`. Both
     sides are now pinned before the first connection. In order:
     1. It refuses unless the local Raft configuration is this node
        alone.
     2. It prints the cluster ID and the member names and addresses from
        the admission, then the host's own users and guests (B3), and
        asks for confirmation on `/dev/tty` (follow-up answer 10).
     3. The **command** (root), not the service, takes a drain with the
        reason `join` on the local agent (B7) and reads the guest list
        (ID, name, kind) over the agent socket as root.
     4. Two Raft logs cannot be merged. The host's own one-node state
        (answer 10) is **moved aside, not deleted**
        (`/var/db/skep/cluster/standalone.<UTC time>/`, still owned by
        the `skep-cluster` account); the users and roles in it are also
        written to a root-only file (B3). **Amended (amendment 1):** the
        applied-membership file moves aside with it. **Amended
        (amendment 2):** the store, the snapshots and that file are in
        one directory, `/var/db/skep/cluster/state/`, and moving them
        aside is one rename of `state/` to `standalone.<UTC time>`
        (putting it back is one rename back). The service starts
        with an empty log, no applied-membership file and the
        admission's pins.
     5. The service calls the join operation on a member, **sending the
        guest list**; a member that is not the leader answers with the
        leader's address, from the admission's list. The leader checks
        the guest names against the inventory (B3) and refuses on a
        conflict before anything is written. Otherwise it follows "Order
        and crash points" below. **Amended (amendment 1):** the join
        call's answer carries the address and pins of **every current
        member entry** (`joining` ones included; public data, as in an
        admission), so a joiner whose admission is older than a newer
        member knows that member. The joiner accepts those pins with
        the admission's.
     6. When the node has applied a membership that lists it as a
        member, the admission's pins are dropped, every local session is
        deleted (B3), the moved-aside state is deleted, and the drain is
        released. The guests are already in the inventory, written with
        the member entry.
     7. **Amended (amendment 1): the join has a point of no return**,
        the moment the leader applies join step 1 (below).
        - **Before it**, a failed join puts the one-node state back,
          restarts the service on it and releases the drain. "Before"
          means the command **knows** step 1 was not applied: every
          handshake failed and nothing was sent, or the leader answered
          with a refusal.
        - **After it**, and whenever the outcome of the join call is
          unknown (B11), the `join` command **never puts the one-node
          state back by itself**. The node keeps retrying with its
          admission pins and its (possibly partial) log, and the
          command says so and how to give up.
        - **To give up**, an administrator first removes the node on a
          member (B13), then runs **`skep-cluster join --abandon`**
          (root) on the host. It restores the moved-aside state only
          if **at least one member of the admission answers and none
          that answers accepts this node's key**; otherwise it refuses
          and changes nothing. **Amended (amendment 2):** it asks the
          nodes of the stored join answer too, writes the phase
          `abandoning` to `join.json` before any file step, and a run
          after a crash finishes without asking again.
        - **Why:** a host that restored its one-node state while the
          cluster still counts it as a voter would never vote again. A
          cluster of two members and that voter would need two of
          three votes for every commit, including the one that removes
          it: one more member down and it is without quorum for good,
          and a one-member cluster that had promoted it is without
          quorum at once.
- **Order and crash points.** The leader does every step; a new leader
  finishes what the last one left. It checks when it gains leadership
  and every 10 s after.

  *Join:*

  | Step | Record | If the leader stops after it |
  |---|---|---|
  | 1 | **One Skep entry** that consumes the pending entry and creates the member entry in state `joining`, with the node's guests (B3). Applying it checks again that the pending entry exists and the names are free; if not it changes nothing and the join is refused | The joiner repeats the call with the same operation ID (B11): a no-op if it was applied. The new leader finds a `joining` member that is not in the Raft configuration and continues at step 2 |
  | 2 | `AddNonvoter` (Raft configuration). The leader now replicates to the joiner; this is the first replicated data it receives | The new leader finds a `joining` non-voter and continues at step 3 |
  | 3 | **Amended (amendment 1).** Catch-up and the promotion rule: the leader asks the non-voter for its applied index (the state machine's own, never the library's `AppliedIndex`; below, "Per-RPC identity") over Skep's own status RPC until it is within one snapshot threshold of the commit index (`hashicorp/raft` has no automatic promotion), **and** asks every member in the Skep membership (`joining` and `removing` ones included) the same way until each has applied the step 1 entry that created this member entry. Only then `AddVoter`. Until then the node is a working non-voter, and health on every member names the member being waited for | The new leader repeats both checks and the `AddVoter`; on a server that already votes it changes nothing |
  | 4 | A Skep entry that sets the member's state to `member` | The new leader finds a `joining` voter and proposes it |

  **Amended (amendment 1):** a new leader continues a join **only for a
  member in state `joining`**, never for one in state `removing`
  (below). Before, an interrupted removal of a joining member would
  have been taken for an unfinished join and the node added again.

  A joiner that stops part way starts again with the admission's pins
  and its (possibly partial) log; the leader keeps replicating to it.

  **Amended (amendment 1): no member ever meets a leader it does not
  know.** A non-voter never stands for election (checked in v1.8.0,
  `raft.go` `runFollower`: a node without a vote in its latest
  configuration does not become a candidate), so a node can lead only
  after step 3, and step 3 waits until every member has applied the
  entry that carries its pins. **The consequence: with a member down, a
  join cannot finish** (the node stays a working non-voter) **until
  that member returns or is removed.** "Has applied" is durable across
  a restart: it is the applied-membership file (amendment 1, "Applied
  membership on disk"), and the applied index the leader asks for is
  the state machine's own (below, "Per-RPC identity").

  *Removal:*

  | Step | Record | If the leader stops after it |
  |---|---|---|
  | 0 | **Amended (amendment 1).** **One Skep entry** that sets the member's state to `removing` and records, when `--forget-guests` was given, the guest entries named (B13). It does **not** change which keys are accepted: the node is a member like before until step 1. Applying it checks again that the member exists and, without `--forget-guests`, that it owns no guest entries; if not it changes nothing and the removal is refused | Before it committed: nothing has changed, the administrator's command reports "outcome unknown" (B11) and is run again with the same operation ID. After: the new leader finds a `removing` member and continues at step 1 |
  | 1 | `RemoveServer` (Raft configuration). From the moment a node has this entry it refuses the removed node's RPCs (below, "Per-RPC identity"). A leader that finds **itself** `removing` first hands leadership to another voter (the library's `LeadershipTransfer`) and the new leader does the removal | The new leader finds a `removing` member; `RemoveServer` for a server already absent changes nothing (checked in v1.8.0, `configuration.go` `nextConfiguration`). It continues at step 2 |
  | 2 | **One Skep entry** that removes the member entry and both pins and the guest entries that step 0 recorded (B13) | **Amended (amendment 1).** The new leader finds a `removing` member that is absent from the committed Raft configuration and proposes this entry itself, guests included: the administrator's choice is in the log since step 0. Nothing is run again and no health report asks for it |

  Between steps 1 and 2 the node's pins are still in the Skep
  membership, and it is refused all the same, because acceptance needs
  both records (next bullet). **Amended (amendment 1):** nodes dropped
  by `recover` (B4) are absent from the Raft configuration without a
  `removing` entry; B4 says how their removal is finished.
- **What the listener accepts:** TLS 1.3 only, with a client certificate
  whose key is pinned in a member entry (`joining`, `member` or, since
  amendment 1, `removing`) or in a pending entry. Every other key is refused in the handshake. A
  pending key may call the join operation **and nothing else**: no Raft
  RPC, no read. It receives no replicated data before step 2 above. A
  member that has not yet applied the pending entry refuses the joiner
  like any unknown key; the joiner tries the next member in its
  admission. **When a node applies a removal, a withdrawal or a pending
  entry's expiry, it closes that key's open connections.** **Amended
  (amendment 1):** "the membership the node has applied" is, after a
  restart, the applied-membership file until the state machine has
  caught up with it (below, "Per-RPC identity"). The file holds no
  pending entries, so **after a restart a pending key is refused until
  the node has caught up**; the joiner tries the next member in its
  admission, as for a member that has not yet applied the pending
  entry.
- **What a stolen request or admission gives an attacker:** nothing on its
  own. Both contain only public data. Using either needs the private key
  behind the pin, which never leaves the host that made it. The real risk
  is substitution: an attacker who gets an administrator to admit **their**
  request (their key, a plausible name) joins. The administrator must
  compare the pin in the request with `skep-cluster status` on the new
  host's console before admitting it.
- **What a wrong paste does:**
  - A request admitted with a typing error or for the wrong host: the
    pending entry names a key nobody presents; it expires after 30
    minutes and is audited as expired, or is withdrawn. Nothing joins.
  - A wrong or stale admission on the new host: the joiner pins keys the
    members do not hold (or members that do not know it), every handshake
    fails, and nothing is sent. `join` reports the first refusal, names
    the member, and puts the one-node state back.
  - An admission from another cluster (for example a test cluster): the
    host would join that cluster, and under B3 its users would be
    replaced by that cluster's. That is why `join` prints the cluster ID
    and the member names and addresses from the admission and asks for
    confirmation before it connects. (The cluster's users cannot be shown
    at that point: the admission does not carry them, and the joiner
    receives no data before it is added.)
- **A removed node:** removal is the steps above (three since amendment
  1); every node that has the `RemoveServer` entry refuses it from then
  on, and the final Skep entry then removes its pins. The removed node is not told by Raft
  (measured, evidence §11), so removal also sends it a best-effort
  notice; its `skep-cluster` stops when it sees itself absent from its
  applied configuration (amended, amendment 2: it writes that down
  durably, shuts its Raft instance and its listener, and keeps only its
  local socket for `status` and `health`), and it must be wiped (`skep-cluster leave
  --wipe`, root), which gives it a new key, before it can join again.
  Removing a node that still owns guests is B13.
- **Per-RPC identity: the pin is the identity.** Each RPC carries a
  header with the claimed sender's node ID. The receiver looks up the
  membership entry with that ID, and the entry's pin must equal the key
  that presented the connection. This is checked on **every RPC**,
  against the membership the receiver has applied at that moment, not
  once per connection. The TCP source address is **not** compared: a
  multi-homed host may connect from an address other than the one in
  its entry. A **Raft RPC** is accepted only if both hold:
  1. the key is pinned in a member entry of the applied Skep membership;
  2. that node is a server in the receiver's latest Raft configuration
     (the latest it has in its log, committed or not; this is what the
     library itself uses).

  A **joining node** has neither record yet: it accepts the pins in its
  admission until it has applied a membership that lists it, and the
  normal rule from then on. **Amended (amendment 2):** once a join answer
  has been accepted, the answer's nodes **replace** the admission's; in
  the phase `refused` the joining node accepts no inbound key.

  **Amended (amendment 1): the applied membership is durable.** The
  library does not store the commit index; at start a node restores
  its state machine from its latest snapshot and applies the entries
  after it only when a leader tells it the commit index (checked in
  v1.8.0, `api.go` `NewRaft`). So "the membership the receiver has
  applied" is kept on disk:
  - **The file:** `/var/db/skep/cluster/state/membership.json`
    (amended, amendment 2: inside `state/`), written by
    the service as the `skep-cluster` account, mode `0600`,
    atomically: a temporary file in the same directory, `fsync`,
    `rename`, `fsync` of the directory. Content: the cluster ID, the
    membership epoch (B4), the log index it reflects, and every member
    entry (ID, address, both pins, state). **Pending entries are not in
    it.**
  - **When:** whenever an applied entry changes the membership, the
    file is written **before** that index is reported as applied on the
    status RPC and **before** the listener uses the new membership. A
    write that fails stops the state machine at that entry (it is not
    reported as applied) and is a health error.
  - **At start** the node accepts keys by the file until its state
    machine's applied index has reached the file's index, and by the
    state machine from then on. The service never writes the file back
    to a lower (epoch, index); the only root commands that lower or
    remove it are a restore (B6) and `leave --wipe`, both with the
    service stopped.
  - **"Applied index"** on the status RPC, for catch-up and for the
    promotion rule (join step 3) and key rotation, is the **state
    machine's own** index, not the library's `AppliedIndex` (which can
    run ahead of the state machine).
  - **Who else writes it:** `recover` (B4) writes the file for the new
    membership; a restore (B6) replaces it with the one from the
    restored store; `leave --wipe` deletes it; `join` moves it aside
    with the one-node state (`standalone.<UTC time>/`), and putting the
    one-node state back (a failed join before the point of no return,
    or `join --abandon`) brings it back with that state.
  - This also closes the case of **a full stop of a young cluster**:
    before, a node that restarted before its first snapshot had applied
    no membership and accepted no peer; now it accepts the members in
    its file.

  `hashicorp/raft`'s `NetworkTransport` does not
  expose the connection to the RPC consumer, so Skep serves inbound RPCs
  itself, as the prototype did, adapting the library's MPL-2.0 handler.
  **The library version is pinned** in `go.mod`, and at every update of
  it the adapted handler is compared with upstream `net_transport.go`
  (wire format, RPC types, heartbeat fast path) before the update is
  merged. The comparison is a checklist item in the update's PR.
- **The service account:** `skep-cluster` runs as its own account, not as
  `skep`: the API runs as `skep`, and the same UID could read the node key,
  which A3 keeps out of the API. A fixed UID and GID, proposed by the 8a
  run with ADR 0012's method (checked against the ports `UIDs`/`GIDs`
  files) and recorded in the 8a PR (follow-up answer 9).
- **The API's node-to-node key in the membership:** each node's entry
  also pins a key that `skep-api` uses only for node-to-node forwarding
  (B8). It is a separate key from the user-facing certificate's, because
  an operator-supplied user-facing certificate (ADR 0006 decision 6, C)
  may change key at the operator's renewal, which would break the pin.
  `skep-api` creates it; the root-run `join-request` (or `listen`,
  below) reads its pin and puts it in the request, so it is admitted
  with the node. **Who may change it later:** only root on that node,
  with `skep-cluster key rotate --api` (the new pin added, then the old
  one removed, through the log, as for the node key). `skep-api` cannot
  change its own pin through `skep-cluster`'s socket, and no API
  operation changes any pin.
  **Amended (amendment 8):** `join-request` and `listen` do not read or
  carry the API pin. `skep-api` creates its key once its node has a
  listen address and registers the pin itself, once the node is a
  member, with the entry `member.api_key` (through the socket operation
  `api-key`; the node is always the socket's), which replaces an earlier
  one. A host creates its key, opens 8445 and registers the pin in its
  own one-node cluster as soon as it has a listen address (`listen`,
  `join-request`), before it joins, and registers again in the cluster
  it joins. **Amended (amendment 9):** `key rotate --api` is step 8e-2b;
  it replaces the key and its pin in one step, with no second pin and no
  abort, and `leave --wipe` replaces the API node key too. **Amended
  (amendment 10):** built. Root's command has `skep-api` (its installed
  program, run as the API account) write the new key; the running
  `skep-api` registers its pin and switches. `leave --wipe` deletes the
  API node key the same way; a new one is made when the host gets a
  listen address again.
- **Where `skep-cluster` listens, and when.** Only a clustered node
  listens on the network.
  - `skep-cluster init` without `-address` (the default for a single
    host) starts **no network listener**: the one-node cluster works
    over its Unix socket only, and `skep-api` opens no node-to-node
    listener.
  - The listeners open, on the node's management address, port **8444**
    for `skep-cluster` and port **8445** for `skep-api`'s node-to-node
    listener (B8), when the host is about to be clustered: on a joining
    host by `skep-cluster join-request -address <addr>`, and on the
    founding node, before its first `admit`, by the root-only local
    command **`skep-cluster listen -address <addr>`**. Both refuse
    unless the Raft configuration is this node alone; they write the
    address to `cluster.json` and `node_listen_address` to `api.json`
    and restart the two services. A one-node cluster that starts with a
    new address updates its own membership entry and its own server
    entry in the Raft configuration (`AddVoter` with an existing voter's
    ID replaces its address; checked in v1.8.0 `configuration.go`).
  - `admit` refuses on a node without a listen address.
  - There is no default address, and the address in the membership
    entry must equal the listen address. Both ports are unregistered
    with IANA, like 8443 (follow-up answer 1).
  - Configuration file `/usr/local/etc/skep/cluster.json`,
    `root:skep-cluster`, `0640`, as `api.json` is `root:skep` `0640`:
    the service can read it and not change it.
- **Clocks:** the signed envelopes of B8 carry an expiry, so clocks must
  agree. `skep-cluster` exchanges wall-clock time with each peer on its
  own status RPC and estimates the offset from the round trip. A peer
  more than **5 s** away is a health warning naming it; more than **15 s**
  is a health error, and forwarded requests to and from that peer are
  refused with `503 node_clock_skew` (B8) rather than risking expired or
  over-long envelopes (follow-up answer 3).

**Risks:** custom verification code is security-critical and must be
small and tested; the admission step depends on the administrator
comparing a pin; the adapted handler can drift from upstream if the
update checklist is skipped. **Amended (amendment 1):** the risk
recorded here before (a member that was down while a node joined
refuses that node when it leads) is replaced by the promotion rule of
join step 3: no member meets a leader it does not know. What it costs
instead: **with a member down, a join or a key rotation cannot finish
until that member returns or is removed.** What a member "has applied"
after it restarts is the applied-membership file (amendment 1).
**Amended (amendment 1): a member that was down during a removal still
pins the removed node** until it has caught up (B2 states the risk and
the operator's rule; Skep 0.2 does not prevent it).

**Tests:** repeat every identity test of the prototype (other key, valid
key of another node, non-member, header claiming another node, impostor
at a member's address) against pins; a member connecting from a second
address accepted; a pending key's Raft RPC and read
refused, its join accepted; an unadmitted key refused in the handshake;
TLS 1.2 refused; an expired pending entry refused and audited, with the
same state on every node; a listener whose clock is ahead refuses
before the expiry entry; `admit` refused for a duplicate ID, name,
address and pin, and on a node without a listen address; a withdrawn
entry refused and its connection closed; `join-request` and `join`
refused on a node whose Raft configuration has two servers; a wrong
admission sends nothing and the one-node state is back; the leader
stopped after each join step and each removal step (step 0 included),
and the new leader finishes it; **amended (amendment 1):** an
interrupted removal of a node with guests is finished by the new leader
itself, guests included, with nothing run again; an interrupted removal
of a `joining` member is finished as a removal and the node is not
added again; a `removing` member's key is still accepted until the
`RemoveServer` entry; promotion happens only after catch-up **and**
after every member has applied the member entry: with one member
stopped the joiner stays a working non-voter, health on every member
names the stopped one, and the promotion follows its return or its
removal; a joiner whose admission is older than a newer member accepts
that member from the join call's answer; a join that fails before the
leader applied step 1 puts the one-node state back; one that fails
after it, or with an unknown outcome, does not, keeps retrying and says
so; `join --abandon` refused while a member accepts the key and while
no member answers, and restoring the one-node state after the removal;
a
removed node refused by each member as soon as it has the
`RemoveServer` entry, before the Skep entry, and its open connection
closed; a single host after `init` has no listener on 8444 or 8445; key
rotation without a refused RPC, the old pin kept while one member is
stopped and removed after it has applied the new one (amended,
amendment 1); clock
offset of 6 s and 16 s gives the warning and the error (unit tests with a
fake clock; changing a lab VM's clock is not pre-approved). **Amended
(amendment 1):** the test "a member kept down across a join, with the
new node as leader" is replaced by the promotion tests above: the new
node cannot lead while that member is down. **Amended (amendment 1),
the applied-membership file:** a member restarted after reporting the
joiner's member entry as applied, before its next snapshot, accepts the
joiner by its file, and the joiner as leader brings it up to date; a
full stop of a three-node cluster before its first snapshot, then a
start, elects a leader; the file is `0600`, owned by `skep-cluster`,
holds no pending entry, and is written before the status RPC reports
the index (a fault injected between the write and the report leaves
the file ahead, never behind); a pending key is refused after a restart
until the node has caught up; the file never goes back to a lower
(epoch, index) across restarts; the status RPC reports the state
machine's index, not the library's; `recover` rewrites it, a restore
replaces it, `leave --wipe` deletes it, a join moves it aside and a
failed join brings it back. **Removal while a member is down (B2):**
health on every member names the members that have not yet applied a
removal, and stops naming each one once it has.

### B2. What one compromised node can do to the others (proposed; answered in Part C)

The plain statement, for review:

- **Root on one node** has that node's cluster key and a member's full copy
  of the replicated store (including password hashes). It can propose any
  entry, and as a voter it can become leader. So it can create an
  administrator, change roles, or edit the guest inventory, and through
  those control Skep-managed guests, volumes and jails on **every** node:
  create, stop, delete.
- That includes **the guests' data**. Through ordinary Skep operations on
  another node, run as an administrator it created, it can read and
  change the disks of every Skep-managed guest on every node: clone a
  guest's disk or snapshot into a guest of its own (ADR 0010 decision 3),
  attach install media and boot a guest into it, or use the serial
  console (ADR 0009). No root shell on that node is needed for any of
  this.
- It holds **every user's password hash** (the replicated store is on
  every member, voter or not, B6), so it can attack all passwords offline. Argon2id
  (64 MiB, 3 passes, ADR 0006 decision 2) slows that down; it does not
  prevent it for weak passwords.
- It **cannot** get a root shell or run commands on another node, touch
  anything outside another node's `agent.json` allow-lists (they are local
  and never replicated), cut another node's management interface, or erase
  another node's agent audit log or cluster audit (each node keeps its
  own, B10).
- **A compromised `skep-api` on one node** (not root) can act as any user
  on every node: it authenticates users, so anything it asks for in a
  user's name is believed, locally and when forwarded. It can also make
  **every replicated write that `skep-cluster`'s socket offers** to the
  API: create, change and delete users and roles, set maintenance mode,
  write its node's inventory entries, and admit a node (next bullet).
  And it holds **every user's password hash**, in its read copy in
  `api.db` (B9), for offline attack. It **cannot** vote, send Raft RPCs
  or write a log entry the socket does not offer (it has no cluster
  key), cannot change any pin (B1), and cannot reach any agent but its
  own except through another node's API, which re-authorizes.
- **`admit` stays available through the API**, with `cluster:manage`
  (built-in `admin` role only). Reason: a cluster is administered from
  the interface and `skepctl`, and an administrator should not need a
  root shell on a member to add a host. Making it root-only would not
  contain a compromised API, which can already create an administrator
  and change every role. What `admit` adds for such an attacker is a
  node of their own with a cluster key and a vote, which is the
  position of root on one node, described above. Every admission is
  audited on every node (B10), and a pending entry can be withdrawn
  (B1).

**Options:** (a) accept the cluster as one trust domain for Skep-managed
resources, state it, and keep the local confinement; (b) require
security-relevant entries (users, roles, membership) to carry a signature
from an administrator's own key, verified by every node; (c) per-node
administrators who cannot act on other nodes.

**Recommendation: (a) for 0.2**, with (b) recorded as possible hardening.
(b) needs client-side keys for administrators, which Skep does not have;
(c) defeats "one login". What the signed per-request envelopes (ADR 0004, as amended) buy in
this design: proof of which node a forwarded request came from, its
expiry, and its target, recorded at the receiver (B8). They do not contain
a compromised node or API, because the originating node is the one that
authenticated the user.

**Risks:** an operator may assume nodes are isolated from each other; the
security overview must say they are not, for Skep-managed resources and
the data inside them, and that a compromised node means every password
should be changed.

**Amended (amendment 1), a risk Skep 0.2 does not prevent: a removed
node and a member that was down.** A member that was down while another
node was removed still pins that node until it has caught up (its
applied membership, the file of B1, still lists it). A removed node that
is hostile can reach that member first, give it a forged log at a higher
term, and that member could then win an election among the real
members. Preventing this would need membership entries signed by a
quorum of members (a form of hardening option b, below; backlog). **The
rule for operators:** after removing a node because it is compromised,
**wipe every member that was down at that time** (`leave --wipe`) before
it returns, and join it again. To make that possible, **health on every
member names the members that have not yet applied a removal** (learned
over the status RPC, B1), until each has.

**Tests:** from one node's `skep-cluster`, an entry that widens another
node's confinement has no effect (the agent ignores it); a compromised
member removed by the majority is refused at once; **amended
(amendment 1):** with one member stopped, a node removed: health on
every running member names the stopped member as not having applied the
removal, and stops naming it once it has returned and caught up.

**Amended (amendment 6):** see amendment 6, section 7: through the guest inventory a compromised `skep-api` or member can reserve names up to the 10000 limit and add or remove entries of its own node only.

**Amended (amendment 7):** root on a member can make the cluster forget another member's guests by removing it (`--forget-guests`), which changes nothing on that member's host (amendment 7, section 8).

**Amended (amendment 8):** a compromised `skep-api` can ask every other
node to act as any user (it signs the forwarding envelope itself; the
receiver checks that the user exists, is enabled and has the permission,
not that the user asked), and can replace its own node's API pin, no
other node's (amendment 8, section 7).

**Amended (amendment 9):** with step 8e-2a that covers creating, changing
and deleting guests, snapshots and templates as any user with the
permission on the receiver (amendment 9, section 6).

**Amended (amendment 10):** a compromised `skep-api` can also open the
serial console of any VM on another node as any user who has
`vm:console` there (amendment 10, section 5).

**Amended (amendment 12):** a compromised `skep-api` can put every node
into maintenance, or take it out, under any administrator's name; it
cannot stop a guest that way. The `skep` account can set or clear its own
agent's maintenance directly (amendment 12, section 5).

### B3. Joining a host that already has guests and users (proposed; answered in Part C)

**Options:**

| Option | Guests | Users and roles |
|---|---|---|
| a. Only empty hosts join | Refused if any exist | Refused if any beyond the first administrator |
| b. **Import guests, replace users** | Imported into the inventory, owned by the joining node | The cluster's replace the host's, after listing them and a confirmation |
| c. Merge everything | Imported | Merged; name conflicts refused |

**Recommendation: b.**

- **Guests:** the root-run `skep-cluster join` command reads the host's
  VMs and jails (ID, name, kind) over the agent socket as root and lists
  them. Guest names become unique across the cluster (today
  `virtual_machines.name` and `containers.name` are unique per node
  only). **The check is atomic:** the joiner sends its guest list in the
  join call; the leader refuses on a conflict before adding the node,
  and otherwise writes the guests in the member entry itself (B1, join
  step 1), so no guest can take a name between the check and the write.
  A refusal names both guests so the operator can delete one of them (a
  guest cannot be renamed); it
  therefore **shows the pending key one cluster guest name** per
  attempt (the first conflict only), which is the only cluster data a
  pending key ever sees. IDs are UUIDs and do not collide. Guests keep
  running throughout; the join changes no host state.
- **Which process touches the agent.** The `skep-cluster` **service**
  never connects to the agent socket (A3). The `skep-cluster join`
  **command**, run by root, does: it takes the drain (reason `join`, B7)
  and reads the guest list, as peer UID 0, the way `skep-setup` already
  talks to the agent.
- **Only a one-node host joins.** `join-request` and `join` refuse
  unless the local Raft configuration is this node alone. The host's
  one-node state is moved aside, not deleted, until the node has joined
  and caught up. **Amended (amendment 1):** a join that fails before
  the leader has applied join step 1 puts it back; after that point the
  command never does so by itself, and giving up is `skep-cluster join
  --abandon` after a removal on a member (B1, step 3.7).
- **Users and roles:** the host's users and roles are exported
  to a root-only file, listed by `skep-cluster join`, and replaced by the
  cluster's after the operator confirms. Merging is not proposed: a weak
  local administrator password would silently become a cluster
  administrator. **Every local session is deleted at the join**; sessions
  are not exported.
- **Single-node 0.1 installs upgrading to 0.2:** every host is a
  one-node cluster (Part C answer 10); its users and roles move from
  `api.db` into the replicated store once, by migration (step 8c):
  - **Who and when:** `skep-setup upgrade` runs it, after the `api.db`
    backup it already takes and after `skep-cluster` is initialised and
    healthy, before the new `skep-api` starts.
  - **What moves:** every user and role, with user IDs, password hashes
    and their Argon2 parameters **unchanged**, so every password keeps
    working. Each user starts at the same credential epoch (B9).
  - **Sessions are kept:** they stay in `api.db`, refer to the unchanged
    user IDs, and are stamped with that starting epoch.
  - **Idempotent:** the whole set is one replicated write with one
    operation ID (B11), stored in `api.db` before the write. When it has
    committed, a marker in `api.db` records it. It refuses if the
    replicated store already holds users from anything but this
    operation.
  - **A crash part way** leaves one of two states. Before the write
    committed: no marker, nothing replicated; the next run writes it.
    After it committed, before the marker: the next run repeats the
    write with the same operation ID, which is a no-op, and sets the
    marker. Until the marker is set, `skep-api` does not start serving
    and `skep-setup` reports the upgrade as failed.
  - **Rollback** is the previous package plus the `api.db` backup taken
    before the migration. User and role changes made since the upgrade
    are lost, because 0.1 does not read the replicated store.

**Amended (amendment 7): guests as built** (step 8d-2): `member.join`
version 2 carries the list; at most 1000 guests and 160 KiB; a refusal
names the joining host's first conflicting guest and the holder's node;
the drain lasts while `skep-cluster join` runs, not until the join has
ended (amendment 7, sections 1 and 2).

**Risks:** an operator loses a local account they relied on (mitigated by
the listing, the confirmation and the export); a guest created on the
host during the join would miss the name check (the join command holds a
drain, B7, from before it reads the guest list until the join has ended
either way).

**Tests:** join langrishe (with guests and users) to a cluster of smith:
guests listed and owned by langrishe, users replaced after confirmation,
export file `0600 root`, no session left; a name conflict refuses the
join, names one cluster guest only, changes nothing and puts the
one-node state back; a guest created on a member between the pre-check
and the join call still refuses the join; a create on the joining host
during the join is refused with `node_draining`, reason `join`; guests
keep running (their PIDs unchanged); the `skep-cluster` service's UID
is refused by the agent socket; **amended (amendment 1):** a join
interrupted after the leader applied step 1 leaves the moved-aside
state in place, the drain is released only when the join has ended
either way (completed, or abandoned with `join --abandon`), and the
host's guests keep running meanwhile. Migration: a 0.1 host upgraded keeps
every password and session; the migration killed before and after the
write and run again gives one copy; rollback with the previous package
and the backup.

### B4. Permanent loss of quorum (proposed; answered in Part C)

When a majority is gone for good (hosts lost), the survivors cannot commit
anything, including the removal of the lost nodes.

**Options:** (a) none: rebuild the cluster by hand; (b) a root-only, local
`skep-cluster recover` that rewrites the membership on stopped survivors
(the library supports this: `raft.RecoverCluster`); (c) automatic
shrinking after a timeout.

**Recommendation: b.** `skep-cluster recover --keep <node>,... --drop
<node>,...`, run as root on each survivor while `skep-cluster` is stopped:

- every member is named, either kept or dropped; nothing is inferred;
- it asks for the cluster ID to be typed back;
- it writes an audit entry (cluster audit and syslog `daemon.notice`)
  before changing anything, naming the operator UID and both lists;
- it raises a **membership epoch**; nodes of an older epoch are refused,
  so a dropped node that comes back cannot rejoin with its old log and
  must be wiped and joined again;
- **Amended (amendment 1):** the dropped nodes' member entries are
  removed afterwards by the removal steps of B1. `recover` rewrites the
  Raft configuration while the service is stopped and writes no Skep
  entry, so after it a dropped node is a member in state `member` that
  is absent from the Raft configuration, the only way that combination
  arises. The first leader writes step 0 (`removing`) for each such
  node that owns no guest entries itself, actor `system`, and finishes
  the removal. For a dropped node that owns guest entries it writes
  nothing: health reports it on every member, and the administrator
  runs the removal with `--forget-guests` (B13), which writes step 0
  with the guests named; from there any leader finishes it. A leader
  still never forgets guests that no administrator named;
- **Amended (amendment 1):** it writes the applied-membership file
  (B1) for the new membership and the raised epoch, as the
  `skep-cluster` account, before the service starts again;
- **it leaves no root-owned file** in `/var/db/skep/cluster`: the part
  that opens the store runs as the `skep-cluster` account (B6);
- (c) is rejected: unreachable is not dead.

**Risks:** two operators recovering both halves of a partition create two
clusters (split brain). Skep cannot prevent this; the epoch makes the
halves refuse each other afterwards, and the documentation must say to
recover only when the dropped nodes are known to be gone.

**Tests:** on three nodes, stop two for good, recover the third alone, it
commits; restart a dropped node: refused (old epoch); wipe and rejoin it;
**amended (amendment 1):** after the recovery a dropped node without
guests is set to `removing` and removed by the leader itself; one with
guests stays, reported in health, until it is removed with
`--forget-guests`; the survivor's applied-membership file names the new
membership and epoch, owned by `skep-cluster`.

**Amended (amendment 14):** built in step 8g-2 as `skep-cluster recover
--keep … --drop … [-check] [-cluster-id ID]`, with the position and a
fingerprint every kept host must show alike, the marker `recover.json`
for a crash, and the leader's removal written as operation ID
`dropped:<node ID>:<epoch>` (amendment 14, sections 1 and 2).

### B5. Mixed versions during a rolling upgrade (proposed; answered in Part C)

**Proposal:**

- Every log entry has a type and a version. Each build declares, per
  type, the highest version it can apply. **The label is on every Skep
  entry from the first replicated one** (the node and pending-membership
  entries of 8a and 8b; Raft's own configuration entries are typed by the
  library): a log written before the label existed would have to be told
  apart by guessing. Only the feature-level operation below waits for
  step 8g; until then every build writes version 1 of each type.
- The cluster's **feature level** is stored in the log. Writers produce
  only entries at or below it. It is raised by an explicit operation
  (`skep-cluster feature-level raise`, or from the interface) that the
  leader accepts only when every member reports support for it.
- **A node that is too old** (it cannot apply the current feature level)
  is refused when it joins or rejoins, with an error naming both levels.
- **A node that is too new** works: it writes at the cluster's level.
- **A node that meets an entry it cannot apply** stops applying and
  serving cluster reads and reports unhealthy, rather than skipping the
  entry. Feature-level gating should make this impossible; this is the
  backstop.
- Upgrades go one node at a time. `skep-cluster` is upgraded and
  restarted on its own (A3), so a node leaves the quorum only for that
  restart. The Raft library's own wire protocol version is pinned and
  changed only with a release note.

**Forwarding between nodes on different builds.** During a rolling
upgrade, one node's API may forward a request (B8) to a node on an older
or newer build. The public API refuses unknown JSON fields
(`decodeBody` uses `DisallowUnknownFields`), so a new field forwarded to
an old build already fails, but as a confusing `400`.

| Option | How | For | Against |
|---|---|---|---|
| a. Refuse every forward between different builds | Each node's build is in its membership entry | Simplest | One upgraded node makes every other node's guests unmanageable from it until all are upgraded |
| b. **A versioned forwarding protocol** | The node-to-node endpoints (B8) have their own version, like `/internal/v1`. Each node publishes, in its membership entry, the range of forwarding versions it speaks and the set of public operations its build serves. The forwarding node uses the highest common version, and forwards an operation only if the target's build serves it | A mixed cluster keeps working for everything both builds know | A table of operations per build to maintain |
| c. Forward blindly | – | – | Errors from the old build look like user mistakes |

**Recommendation: b.** A forward that cannot be made (no common
forwarding version, or an operation the target's build does not
serve) is refused by the **forwarding** node, before anything is sent,
with `503 node_version_mismatch`, `details` naming the target node and
both builds. It is a 503 because it ends when the upgrade finishes, as
`agent_version_mismatch` does on one node today. The interface shows the
node as "upgrading" (follow-up answer 4). Detection is **per operation,
not per field**: a new field on an operation both builds serve is not
detected by the forwarding node; the older target refuses it with its
own `400`, which is passed back naming the target node. Field-level
detection is in the backlog.

**Options rejected:** upgrading all nodes at once (needs downtime of the
whole cluster), and best-effort skipping of unknown entries (silent
divergence).

**Risks:** the library's wire format changes in a dependency update;
feature-level raise forgotten (the interface shows when it can be raised);
the per-build operation table drifting from the code (it is generated
from the route table, not written by hand).

**Tests:** a cluster on build N, upgrade one node to N+1 (with a new
entry type): no new entry written until the level is raised; raise
refused while a node is on N; a node on N refused after the raise; every
entry in a fresh log carries a type and version; a request using an
operation only N+1 serves, sent to N+1's API for a guest on N, is
refused with `node_version_mismatch` and nothing reaches N.

**Amended (amendment 6):** `member.removing` version 1 is refused while the node owns a guest or a reservation: the fourth in-place change before the release (amendment 6, section 5). A build before step 8d-1 stops at the first guest entry; every node is upgraded while no node has a guest (amendment 6, section 10).

**Amended (amendment 13):** the feature level is built in step 8g-1: a level table in `clusterstate`, the entry `cluster.feature_level`, `MayWrite` checked on every write and at apply, the raise through `skep-cluster feature-level raise`, the socket, the peer operation `feature-level` and `POST /api/v1/cluster/feature-level`, accepted only when every member answers `features` with a high enough level. This build has level 1 only (everything it writes). "A node that is too old is refused when it joins" is built as: a join into a cluster above level 1 is refused outright (amendment 13, section 7); a node of an old build that restarts stops at the raise (the backstop). Every member must run 8f-2 or later first (amendment 13, section 6).

### B6. Backup and restore of the cluster store (proposed; answered in Part C)

**Proposal:**

- `skep-cluster db backup` writes a consistent copy (a Raft snapshot of
  the applied state plus the membership) next to the other two backups.
  `skep-setup upgrade` backs up three databases instead of two, in the
  same step.
- **How the copy is taken.** A second process cannot open the store
  while the service runs: bbolt takes an exclusive `flock` on the file
  for a read-write open, and a read-only open asks for a shared lock,
  which the exclusive one blocks (checked in `go.etcd.io/bbolt` v1.4.1,
  `bolt_unix.go` and `db.go`; `raft-boltdb/v2` v2.4.2 opens it
  read-write). So:
  - **while the service runs** (the normal case, and the one
    `skep-setup upgrade` uses): the service takes a snapshot (the
    library's `Raft.Snapshot`) and **streams it over its Unix socket**
    to the root command, which writes the file. This operation is
    allowed for **peer UID 0 only**; `skep` cannot call it.
  - **with the service stopped** (disaster recovery): the command opens
    the store itself, read-only, as the `skep-cluster` account.
  - **Amended (amendment 11):** the running service answers the state
    machine's own snapshot, not the library's `Raft.Snapshot`, which would
    write to `snapshots/` and compact the log. With the service stopped the
    command works only on a node alone in its cluster. In the first upgrade
    onto step 8f the copy is taken right after `skep_cluster` restarts.
- **The copy holds every user's password hash**, like `api.db`'s backup.
  It is written as the other two are today: by a root process, into
  `/var/db/skep/backup/<label>/` (`0700`), file `0600`, with its
  `.sha256` (`internal/dbbackup`). **Amended (amendment 11):** one JSON
  file, `cluster-store.json`; what it holds is in amendment 11, section 3.
- **The node key is not in the backup.** A backup holds pins, never a
  private key.
- **No root-owned files in the store's directory.** The root-run
  commands that open anything under `/var/db/skep/cluster` (`recover`,
  `db backup` with the service stopped, `audit verify`) do that part as
  the `skep-cluster` account (`internal/privdrop`), so a later start of
  the service never meets a file it cannot write.
- **Restoring onto a host with a different key** (a rebuilt host, a new
  key after a wipe) is supported only together with a one-node `recover`
  (B4) of that host, which writes that host's **current** pin into its
  member entry. Any other restore onto a different key is refused: the
  store would name a pin nobody holds.
- **Restore is disaster recovery, not an undo.** Restoring an old copy on
  one node of a running cluster is pointless: the leader overwrites it.
  A cluster restore is: stop every node, restore the copy on one, `recover`
  it alone (B4), wipe and rejoin the others. This is documented and
  audited like `recover`.
- **Amended (amendment 1):** a restore **replaces** the
  applied-membership file (B1) with one written from the restored
  store's membership, as the `skep-cluster` account, while the service
  is stopped; it is the one case where the file may go back to a lower
  index. The `recover` that follows writes it again.
- **Amended (amendment 14):** built in step 8g-2 as `skep-cluster db
  restore FILE`, which is the restore and the one-node recover in one
  command and gives the cluster a **new cluster ID**; the replaced store
  is kept in `replaced.<UTC time>/` (amendment 14, section 3).
- Each node's agent database stays the authority for its guests and
  tasks, so a restored cluster store that lists a guest the agent does not
  have (or misses one it has) is reconciled from the agents, never the
  other way round.

**Risks:** an operator expects a restore to roll back a user change; the
documentation must say it does not on a live cluster.

**Tests:** back up, change users, full restore on one node, rejoin the
others: the old users are back everywhere and the agents' guests are
reconciled into the inventory; a backup with the service running, asked
for as `skep`, refused; the backup contains no private key; after
`recover`, `db backup` and `audit verify` as root, no file under
`/var/db/skep/cluster` is owned by root; a restore on a host with a new
key works with a one-node `recover` and is refused without; **amended
(amendment 1):** after a restore the applied-membership file matches
the restored store's membership.

### B7. Drain (proposed; answered in Part C)

**One refusal rule in the agent, three sources, two scopes.** In
`tasks.Engine.Submit`, in the same locked step that refuses
`shutting_down` today, the engine refuses a new task when the node is
drained:

| Source | Refuses | Allows |
|---|---|---|
| Upgrade drain | **Every** new task | – |
| Join drain (B3) | **Every** new task | – |
| Maintenance mode | Every new task **except** guest stop and force-stop: `vm.stop`, `vm.force_stop`, `container.stop` (jails have no force-stop task today) | Those three types |

In both, **cancellation stays allowed**: it is `tasks.Engine.Cancel`, not
a submission, so the rule does not touch it. When maintenance and
another source are active, the wider scope (every new task) applies.
One error code with a reason:

`503 node_draining`, `details.reason` = `upgrade` | `maintenance` |
`join`, plus who set it and, for `upgrade` and `join`, when it expires.

- **Source 1, the local upgrade drain** ([agent drain proposal](../proposals/agent-drain.md),
  option B): an internal operation allowed **only for peer UID 0** (the
  first root-only operation on the socket), held **in memory**, with an
  **expiry** (60 s proposed) that `skep-setup` renews while it waits and
  backs up. An expired drain ends by itself and is audited; an agent
  restart ends it. It needs **no quorum** and does not involve
  `skep-cluster`. `skep-setup upgrade` drains instead of stopping
  `skep_api`, keeping today's API stop as the fallback for an agent
  without the operation.
- **Source 1b, the join drain:** the same root-only, in-memory, expiring
  operation, with the reason `join`. The root-run `skep-cluster join`
  **command** takes it and renews it for the length of the join (B3);
  the `skep-cluster` service never connects to the agent socket.
- **Source 2, node maintenance mode:** set and cleared through the
  cluster (a replicated per-node flag, persistent until an operator clears
  it). `skep-api` applies it to its own agent with a second internal
  operation (peer `skep`, actor required, audited); the agent persists it
  in `agent.db` so it survives restarts of either process. Setting or
  clearing it needs quorum, like every replicated change (A5).
- **What stays available while drained:** reads, running tasks to their
  end, cancellation, idempotent replays of existing tasks (as with
  `queue_full`). The agent's own scheduled work (retention) is skipped and
  logged while drained, so an upgrade wait can end.
- `docs/proposals/agent-drain.md` points here.

**Options considered:** two mechanisms with separate codes (rejected:
the proposal's review asked for one rule); maintenance in memory only
(rejected: a restart would silently end it).

**Risks:** the exception list must name task types, not actions, so a
new stop-like task type is refused in maintenance until it is added
deliberately; an old API in front of a
draining agent passes `node_draining` through unchanged, so the message
itself must say what is happening; the root-only check must be a test,
not a comment.

**Tests:** drain as root works, as `skep` is refused, with each of the
reasons `upgrade` and `join`; expiry ends a drain
when setup is killed (`timeout -f` on FreeBSD); a submission racing the
drain is either accepted before it or refused after it, never half; reads
and cancel work while drained; in maintenance `vm.stop`, `vm.force_stop`
and `container.stop` are accepted and `vm.start`, `vm.restart`,
`container.restart` and creates are refused; during an upgrade drain the
stops are refused too; maintenance survives an agent restart and an API
stop; the upgrade path on a lab VM with a running task.

**Amended (amendment 6):** built in step 8d-1 as the agent's operation table and the upgrade/join drain (amendment 6, section 9); maintenance mode is step 8f.
**Amended (amendment 11):** `skep-setup upgrade` drains since step 8f-1; the clear names the reason it clears; maintenance mode is step 8f-2. The refusal's details carry the reason and the expiry, not who set the drain (that is in the audit entry `node.drain.set`).
**Amended (amendment 12):** maintenance mode is built (step 8f-2). Beside the three stops it also allows the agent's own housekeeping, the discovery refresh and retention, with the actor `system` (so, unlike a drain, maintenance does not skip retention); the refusal's details carry `reason` and `since`; a drain that is active at the same time is the refusal given; the flag comes from the member entry, applied by `skep-api`, and there is no root override (amendment 12, sections 2 to 4).

### B8. How a request reaches another node, and who the caller is (proposed; answered in Part C)

**Path:** client → `skep-api` on any node → if the resource's owner (from
the replicated inventory) is another node, the API forwards the request
over **mutual TLS 1.3 to the owner's `skep-api`**, which talks to its own
agent over the socket as today. No agent gets a network listener (ADR
0004). Console streams are forwarded the same way.

**Two listeners in `skep-api`:**

| | User-facing listener (today's) | Node-to-node listener (new) |
|---|---|---|
| Address and port | `listen_address` in `api.json`, default `127.0.0.1:8443` (ADR 0006 decision 7) | `node_listen_address` in `api.json`, the management address and port **8445**; no default address, and **absent on a host that is not clustered**: written by `skep-cluster listen` or `join-request` (B1), which run as root. **Amended (amendment 8):** not built; the listener binds the cluster's listen address as `skep-cluster` reports it, port 8445 |
| Client certificate | **Never requested** (as today) | **Required**, and accepted only if its key's pin is the node-to-node API key of a node that is a member in the applied membership **and** a server in the Raft configuration (B1's rule; `skep-cluster` gives its API only such members) |
| Server key | Generated or operator-supplied (ADR 0006) | The node-to-node key, pinned in the membership; never operator-supplied |
| Serves | The public API and the web interface; **not** the forwarding endpoints (they are not registered on its mux) | **Only** the forwarding endpoints; no web interface, no login, no session |

Keeping them apart means a browser is never asked for a certificate, a
user-facing request can never reach a forwarding endpoint, and a
node's forwarding identity does not depend on the operator's certificate.

**Identity:** each API presents its node-to-node key, pinned in the
membership (B1). The forwarded request carries a **signed envelope**, signed with the
originating API's key: user ID, the user's credential epoch (B9), request
ID, idempotency key, target node, method, **path including the query
string**, a hash of the body, the time it was **issued**, and an expiry
30 s later, plus a nonce. The receiving API:

1. checks the signature against the origin's pinned API key, the target
   (itself), the expiry, and the nonce (a replay cache for the expiry
   window). The replay cache is in memory, so the receiver also
   **refuses any envelope issued before its own start**: after a
   restart it cannot know which nonces it had seen. Forwards in flight
   across a restart of the receiving API are refused and retried by the
   caller;
2. loads the user from its own copy of the replicated store, refuses a
   disabled user, and compares the envelope's credential epoch with its
   own for that user:
   - **equal:** accepted;
   - **the envelope's is higher:** the receiver is behind. It answers
     `503`, and the request can be retried once the receiver has caught
     up;
   - **the envelope's is lower:** the origin is behind (the user's
     password, role or state has changed since). Refused;
3. **authorizes again** with its own copy of the roles: permissions travel
   by reference (the user), not by value;
4. **applies its own quorum state** (A5): a receiver without quorum
   serves a forwarded read or a stop/start of a guest it owns and
   refuses everything else, whatever the origin's state;
5. sends the request to its agent with the actor, the origin node, and the
   envelope, which the agent stores in its audit entry (`audit_log.details`,
   which already exists as a JSON column; no schema change). The stored
   envelope has a size limit (ADR 0004 amendment).

**Console streams** are forwarded with the same envelope at the start.
They are long-lived, so **both nodes close a forwarded stream when the
user's credential epoch rises** in their own copy, as each closes its
local sessions (B9). **Amended (amendment 9):** step 8e-2b, not built
yet; a forwarded console follows the local console's one-minute rule on
both nodes, with close code 4003 for a connection between the nodes that
ended. **Amended (amendment 10):** built: each node checks at every tick
(one minute), so the streams end within a tick of the change reaching
that node's copy, not at the moment the epoch rises (amendment 10,
sections 2 to 4).

**Where the envelope is verified (Andy, 2026-11-24, Part C answer 5):** in
the receiving node's API, and recorded in its agent's audit, where it can
be checked later. Verifying in the agent too would need the agent to hold
the cluster's pins, from `skep-cluster` (which A3 keeps away from the
agent) or from its own API (which, compromised, controls the agent
anyway). This changes ADR 0004; its amendment of 2026-11-24 was
accepted with this ADR.

**What the inventory is for:** routing and cluster-wide name uniqueness.
The owning node's agent remains the truth about its guests (ADR 0004). A
create writes the inventory entry first (quorum; state `creating`, with the
request's idempotency key, which the API supplies when the client sent
none), then the request reaches the owner's API, which submits to its
agent and **itself writes the task ID** into the entry (the owner's API
does this also when the create was forwarded from another node).
**Amended (amendment 9):** a create on another node is handed over whole:
the receiver's `skep-api` reserves the name and owns the guest, and the
origin writes nothing to the inventory. A
delete goes the other way: **agent first, inventory second**. The entry
is removed when the delete task has succeeded, so an entry never
disappears while the guest exists.

**Reconciliation, by the owning node, automatically.** The owner's
`skep-api` compares the inventory entries it owns with its agent's guests:

- **when:** when a create's or delete's task reaches a terminal state;
  at every start of `skep-api`; and every 60 s (follow-up answer 6);
- **how:**
  - an entry whose guest exists in the agent becomes `present` (and
    takes the agent's ID);
  - an entry in `creating` whose task ended `failed`, `cancelled` or
    `interrupted` and whose guest the agent does not have is
    **removed**, and its name is free again;
  - an entry in `creating` **with no task ID** (the API stopped between
    the two steps) is resolved **by a read, never by submitting again**:
    the owner's API asks its agent for the task with that idempotency
    key (a new read-only internal operation). If there is one, its ID
    is written into the entry and the rules above apply. If there is no
    such task 5 minutes after the entry was written, and the agent has
    no such guest, the entry is removed;
  - an entry `present` whose guest the agent **no longer has**, with no
    running task for that guest, is **removed** (a delete that ended
    between its two steps, or a guest removed outside Skep);
  - a guest the agent has and the inventory lacks (written by an older
    build, or after a restore, B6) is added. **If its name is already
    taken** in the cluster, it is added all the same, **flagged as a
    name conflict**; reconciliation never refuses a guest that exists
    and never renames one. The flag shows in the interface and in
    health until an operator deletes one of them (a guest cannot be
    renamed);
- **only with quorum:** every change is a replicated write; without
  quorum the owner waits and retries; the agent is not touched;
- **audited:** each removal or addition is a cluster audit event (B10)
  with the actor `system` and the owner as origin.

No operator is needed, and no other node ever removes an entry it does
not own (except through B13, removing a node).

**Tasks:** a task lives on the node that runs it. Every task already
stores its `node_id`; the API looks a task up on that node, and a lookup
by ID alone asks each member.
**Amended (amendment 8):** the client names the node with the query
parameter `node` (its ID or name; skepctl sends the task's `node_id`); a
lookup by ID alone is served by the node the client talks to. Which
routes are forwarded, and how, is in amendment 8.
**Amended (amendment 9):** every route of scope node takes `node`, and
`GET /nodes/{id}/hardware` goes by the ID in its path.

**Unreachable owner:** `503 node_unreachable`, naming the node. No quorum
is needed to forward a read or a stop/start of a guest to a reachable
owner (A5).

**Clock skew:** forwards to or from a peer whose clock is more than 15 s
away are refused with `503 node_clock_skew` (B1, "Clocks").

**Risks:** the replay cache and clock skew between nodes (the expiry
allows for skew; clocks run NTP; B1's health warning shows drift before it
matters); forwarding loops if two nodes disagree
on the owner (the receiver refuses a request for a resource it does not
own, with the owner it knows); a receiver that refuses envelopes issued
before its start also refuses, for up to the tolerated clock offset,
some issued just after it by a node whose clock is behind (the caller
retries).

**Tests:** a request on smith for a VM on langrishe runs on langrishe with
the user recorded on both sides; a replayed or expired envelope refused; a
role removed on the majority refuses a forwarded request even when the
originating node is stale; the owner down gives `node_unreachable`; the
user-facing listener does not request a client certificate and answers
404 for a forwarding path; the node-to-node listener refuses a
connection without a member's pinned key and serves no public route; a
create whose task fails leaves no inventory entry after reconciliation; an
API killed between the inventory write and the submission leaves no entry
after 5 minutes, and one killed between the submission and writing the
task ID gets the task ID by the read, with exactly one task in the
agent; a delete interrupted after the agent finished leaves no entry;
a guest whose name is taken is added with the flag; an envelope with a
changed query string, one issued before the receiver's start, and one
with a lower epoch refused; a higher epoch gives 503 and works after
catch-up; a receiver without quorum refuses a forwarded create and
serves a forwarded stop; a forwarded console closes on both nodes when
the user's password changes.

### B9. Sessions and login without quorum (proposed; answered in Part C)

Sessions stay local (A7). Logins check the password against the node's
copy of the replicated users, which may be stale on a node without quorum.

**Proposal:**

- `skep-api` keeps a read copy of the replicated users and roles in
  `api.db`, with the log index it reflects, so a login works while
  `skep-cluster` restarts.
- **`skep-cluster` unreachable on its socket is treated by the API as no
  quorum**, on a single host too: the rules below apply until it
  answers again. A single host whose `skep-cluster` is stopped therefore
  serves reads, administrator logins and stop/start of its guests, and
  refuses every create, edit and delete.
- Every replicated user carries a **credential epoch**, raised by a
  password change, a disable, a role change or a delete. A session stores
  the epoch at login. When a node applies an entry that raises a user's
  epoch, it deletes that user's sessions (ADR 0006's rule, applied on
  catch-up as well as locally).
- **Without quorum** (no leader contact for longer than the election
  timeout): only users whose last applied role is `admin` may log in
  (A5). Such sessions are marked degraded, limited to reads and stop/start
  of owned guests, and expire after at most one hour. Existing sessions
  keep working within the same limits.
- **What a missed change means**, stated plainly: if a password was
  changed or an administrator removed on the majority while this node was
  cut off, the old password or the removed administrator still works **on
  this node only**, for reads and stop/start of its own guests, until the
  node catches up; then the sessions are deleted.
- **What root can do.** In 0.2 the local `skep-api admin` commands
  (create, disable, delete a user) write through the cluster like every
  other user change, so they **need quorum**. On an isolated node root
  cannot create or change a user until quorum returns. If it will not
  return, the way out is `skep-cluster recover` (B4), not a local
  account.

**Options rejected:** refuse all logins without quorum (an operator cannot
stop guests on an isolated node through Skep); replicate sessions (A7).

**Risks:** the window above; it is bounded by the reduced action set and
the one-hour limit, not closed.

**Tests:** on a node cut off from the other two: admin login works and is
degraded, operator login refused, create refused, stop/start of an owned
guest works; change the admin's password on the majority, heal: the
minority's sessions for that user are gone; with `skep-cluster` stopped
on a single host, a create is refused, an admin login is degraded and a
guest stop works; `skep-api admin create` without quorum is refused and
says why.

**Amended (amendment 6):** the limit on a node without quorum is built in `serve` as a declared rule per route (amendment 6, section 8).

### B10. Audit of cluster-level changes (proposed; answered in Part C)

**Options:** (a) the originating API's access log only; (b) the Raft log
itself (lost on compaction); (c) **each node's `skep-cluster` writes an
audit entry when it applies a change**, in its own database, sealed and
hash-chained like the other two logs (ADR 0007).

**Recommendation: c**, plus (a) at the originating node. Every replicated
entry carries the actor, the origin node and the request ID. Each node
records it on apply, so one node's compromise cannot erase the record on
the others. Membership changes, admissions (pending entry created, used, expired),
promotions, recovery, feature-level raises and maintenance mode are cluster
audit events. `skep-cluster audit verify` matches the other two.

- **Keyed by log index.** Each audit entry is keyed by the index of the
  log entry it records (with the membership epoch, which `recover`
  raises, so an index used again after a restore, B6, does not
  collide). After a restart the library replays the log from the last
  snapshot; an entry whose key is already in the audit is not written
  again.
- **A node's cluster audit starts at its join.** A joining node
  receives a snapshot of the state, not the entries that led to it, so
  its audit has nothing from before; the older members have that
  history.

**Risks:** a third log to read during an incident; the request ID links
them, as it links the two today.

**Tests:** a user created on smith appears in the cluster audit of all
three nodes with the same request ID; `audit verify` detects an altered
segment; a restart that replays the log adds no audit entry; a node
joined later has no entry older than its join.

### B11. Library, stores and timeouts (proposed; answered in Part C)

**Recommendation, from the measurements:**

- **Library: `github.com/hashicorp/raft` v1.8.0** (MPL-2.0). Pure Go, it met
  every requirement tested: elections, commits, snapshots, membership,
  recovery after a full stop, pre-vote. It brings MIT and MPL-2.0
  dependencies (evidence §1). MPL-2.0 is file-level: unmodified use in a
  BSD-licensed project is fine; Skep's adapted inbound handler is an
  MPL-2.0 file and must say so. `go.etcd.io/raft` was not prototyped.
- **Stores:** `raft-boltdb/v2` (bbolt) for the log and stable store, the
  library's file snapshot store. Both pure Go. Note: `raft-boltdb/v2`
  still links the archived `github.com/boltdb/bolt` v1 for its migration
  helper. Accepted for 0.2 (Part C answer 16), with a backlog row to
  follow it.
- **Timeouts: keep the library defaults for 0.2**: heartbeat and election
  timeout 1 s, leader lease 500 ms, commit timeout 50 ms. Measured with
  them: failover 1.7–2.5 s, a frozen or isolated leader stepping down
  within 0.45–0.51 s of losing contact, full-cluster restart 1.1–1.7 s.
  0.2 has no HA, so nothing needs faster failover, and round trips of
  0.3–0.65 ms leave a wide margin against spurious elections on loaded
  hosts. Revisit in Milestone 9 under guest load.
- **Pre-vote on** (the default). Measured with it off: a node returning
  from a 20 s cut had raised its term by 12–13 and deposed a healthy
  leader for 1.2–2.3 s, every time.
- **Writes are idempotent by key.** A write that returns an error may
  still have committed (evidence §7, three of three runs). Every
  replicated write carries an operation ID, applying the same ID twice is
  a no-op, and an error is reported as "outcome unknown", like ADR 0005's
  idempotency keys.
- **A returning node may take up to about 10 s to be served** (the
  leader's replication back-off, evidence §10). Acceptable for 0.2.

**Risks:** HashiCorp's licence for future versions (the library is MPL-2.0
today; a change would mean pinning or forking); the witness can become
leader, so a witness runs the full service (deferred to the witness
design, Part C answer 19).

**Tests:** the prototype's thirteen measurements repeated against the
product service, with real partitions where Andy allows them (B12).

### B12. Build order and lab plan (proposed; answered in Part C)

Sub-milestones small enough for one run each. Each ends with a PR, CI
green, and the lab test listed, on smith (UFS), langrishe (ZFS) and star
(ZFS, on another Proxmox host). Never on hearst.

| Step | Builds | Lab test |
|---|---|---|
| 8a | `skep-cluster` skeleton: the `skep-cluster` account (fixed UID/GID, proposed by the run with ADR 0012's method and recorded in the PR), rc.d service, `/var/db/skep/cluster`, `cluster.json` (`root:skep-cluster`, `0640`); node key; node ID read from the agent by the root-run `init`; `init` without `-address` (every host a one-node cluster, Part C answer 10, with **no network listener**); `skep-cluster listen -address` opening port 8444 (B1); the Raft store with the library version pinned; type-and-version labels on every Skep entry (B5); a Unix socket with peer-credential check (`skep` and root, each operation naming which; the `skep-cluster` commands root runs use it); health | smith: init, restart, health; the socket refuses other UIDs; after `init` nothing listens on 8444; after `listen -address` it does, on that address only; `skep_agent`/`skep_api` untouched |
| 8b | Join and trust (B1): `join-request`, `admit` (pending entries, expiry by log entry, withdrawal), `join` with the cluster confirmation, the one-node state moved aside and put back, the two records and their crash points, the listener's member-or-pending rule, the inbound handler with per-RPC identity and the upstream-comparison checklist, non-voter then automatic promotion once caught up and applied by every member, the applied-membership file and the state machine's applied index on the status RPC (amendment 1), remove with its `removing` step, `leave --wipe`, removal of a node that owns guests (B13), clock-offset health (B1), cluster audit (B10) | Three nodes; every identity test from the prototype; pending key limited to join; wrong and expired admissions; removal refused within one apply; removal with guests refused without `--forget-guests` |
| 8c | Replicated identity: users and roles in the store, the API's read copy, credential epochs, degraded login without quorum or without `skep-cluster` (B9); `skep-api admin` through the cluster; the 0.1 migration of users and roles by `skep-setup upgrade` (B3). **Amended (amendment 4):** users only (roles are not replicated), built in two steps: **8c-1** users in the log, the read copy, credential epochs, degraded login, `skep-api admin` through the cluster and the import of a 0.1 host's users as a command (`skep-api admin import-users`); **8c-2** `skep-setup` and `skep_cluster`, and admit, withdraw and remove in the public API | Login on any node; password change revokes sessions on all; a cut-off node's login rules |
| 8d | Guest inventory and owner (A7): the owner's API publishes its guests; cluster-wide names; the agent's root-only, expiring drain operation with the reason `join` (B7, moved here from 8f because the join needs it); join with guests, the atomic name check and user replacement (B3); the agent's read of a task by idempotency key; automatic reconciliation by the owner (B8); a new guest entry owned by a `removing` member refused (amendment 1) | langrishe joins with guests; names unique; guests keep running; a failed create leaves no entry |
| 8e | Forwarding (B8): the node-to-node listener on port 8445 with the pinned node-to-node keys, signed envelope verified in the receiving API and recorded in the agent's audit, re-authorization, `node_unreachable`, `node_clock_skew`, the versioned forwarding protocol and `node_version_mismatch` (B5); one view in the interface. **Amended (amendment 8):** built as 8e-1 (the key, its pin, the listener, the envelope, reads and power actions of one guest and the two task routes) and 8e-2 (the other guest routes, `?node=` everywhere, creates on another node, `key rotate --api`); no interface change in 8e-1. **Amended (amendment 9):** 8e-2 is built as 8e-2a (everything that is one request and one answer) and 8e-2b (the serial console stream, `key rotate --api`, `leave --wipe` replacing the API node key). **Amended (amendment 10):** 8e-2b is built | A VM on langrishe managed from smith's interface; replay refused; the user-facing listener requests no client certificate and serves no forwarding path |
| 8f | Drain (B7): the agent's refusal rule with both scopes, the upgrade drain (the root-only operation exists since 8d, here with the reason `upgrade` and the full refusal scopes), maintenance mode persisted in `agent.db`; `skep-setup upgrade` backs up the cluster store (root, `0600`) and drains. **Amended (amendment 11):** built as 8f-1 (the upgrade drain, the backup, the clear by reason) and 8f-2 (maintenance mode). **Amended (amendment 12):** 8f-2 is built | Upgrade a lab VM with a running task; kill setup mid-drain, drain expires; stops accepted in maintenance, refused in an upgrade drain |
| 8g | Recovery (B4), the feature-level operation (B5), backup and restore (B6), and the partition suite with pf | Recovery of one survivor; old-epoch node refused; full restore; the prototype's partition cases with real cuts |

**Partition testing with pf (Part C answer 21, follow-up answers 7 and
8).** Real cuts with pf on smith, langrishe and star only, under Andy's
conditions:

- rules match **only the cluster port (8444) and the node-to-node API
  port (8445)** between the three lab addresses (10.79.20.81–83), in
  both directions or one, either port or both, as the case needs. So
  forwarding between APIs during a partition (B8, A5) is tested with
  real cuts too;
- **never a default-deny rule**; everything else passes;
- a timer that disables pf again is started **before** the rules load
  (time-bounded and killed at the end of the step, as CLAUDE.md requires
  for background processes);
- pf may be loaded live (`kldload pf`) where it is not loaded, and the
  rules go in **an anchor**, not the main ruleset. The run first checks
  `pfctl -s info` and refuses if pf is already enabled with rules of
  its own;
- nothing persistent: no `rc.conf` change (`pf_enable` stays unset), no
  `loader.conf` change, no `/etc/pf.conf` written;
- never on hearst.

### B13. Removing a node that still owns guests (proposed; answered in Part C)

A node can be removed (B1) while the inventory still lists guests it
owns: an operator retires a host, or a host is lost for good (B4). There
is no migration in 0.2 (A6), so its guests cannot move.

| Option | How | For | Against |
|---|---|---|---|
| a. Refuse while it owns guests | The operator deletes the guests first (through the owner, while it is reachable) | Nothing is ever lost from the inventory | A lost host can never be removed; deleting guests to retire a host is often not wanted |
| b. Remove and drop its entries | The inventory forgets the guests | Simple | Silent: an operator may not know guests are still running on the removed host |
| c. **Refuse by default; an explicit `--forget-guests`** | Removal lists the guests it owns and refuses. With `--forget-guests` (and the list typed back as a count), the guest entries are named in the Skep entry that starts the removal and removed by the Skep entry that removes the node's pins, which follows the Raft `RemoveServer` (B1; amended, amendment 1), each audited | A lost host can be removed; nothing is dropped without being named | Two paths to test |
| d. Keep the entries as orphans | Entries stay, marked "owner removed", read-only, until deleted by hand | Visible | Names stay reserved by guests no node manages; reconciliation (B8) has no owner to ask |

**Recommendation: c.**

- What happens on the removed host: nothing. Its guests keep running
  (unreachable is not dead), its `agent.db` still has them, and its
  `skep-cluster` stops when it sees itself removed (B1). After `leave
  --wipe` it is a one-node cluster again (Part C answer 10), and its own
  reconciliation (B8) puts its guests back into its own inventory.
- **The order** is B1's. **Amended (amendment 1):** step 0, one Skep
  entry that sets the member to `removing` and records the guest
  entries named with `--forget-guests`; then `RemoveServer`; then one
  Skep entry that removes the pins and those guest entries. If the
  leader stops anywhere after step 0, the new leader finishes every
  remaining step itself, guests included: the administrator's choice is
  in the log, so forgetting them is not the leader's own decision. The
  administrator does not run the removal again, and health has nothing
  to report for it. A leader still never forgets guests that no
  administrator named (B4).
- **Amended (amendment 1): no new guests on a node being removed.**
  From step 0 on, the state machine refuses a new guest entry owned by a
  member in state `removing`, so the guest entries step 0 checked or
  named are all the node owns until it is gone. Built in step 8d, with
  the guest inventory.
- If that host later joins again, B3's name check applies: a name taken
  meanwhile by another guest refuses the join.
- `--forget-guests` needs quorum, like every membership change; on a
  cluster without quorum it comes after `recover` (B4), which then names
  the node as dropped.

**Risks:** an operator forgets guests that still run on a host they no
longer watch; the listing, the count typed back and the audit entry name
each one. A host removed while merely cut off (not lost) keeps running
its guests unmanaged until it is wiped or rejoined. **A removed host
that is not wiped keeps its last copy of the users:** `skep-cluster`
stops there, so its API is without quorum (B9), and the passwords as
they were at the removal, including any changed or revoked in the
cluster since, still open a degraded administrator session on that
host (reads, stop/start of its guests) until it is wiped.

**Tests:** remove langrishe while it owns a VM: refused, listing the VM;
with `--forget-guests` and the count: removed, entries gone, audited on
every node, the VM still running on langrishe; `leave --wipe` on
langrishe: its VM is back in its own inventory; rejoin with a meanwhile
taken name: refused; before the wipe, an administrator password changed
in the cluster after the removal still gives a degraded login on
langrishe, and none after the wipe; **amended (amendment 1):** the
leader stopped after step 0 and after `RemoveServer` of a removal with
`--forget-guests`: the new leader removes the node and exactly the
guest entries step 0 named, with no second command; a new guest entry
owned by a `removing` member is refused (step 8d).

**Amended (amendment 7): as built in step 8d-2** the removal's first
entry (`member.removing` version 2) carries the counts the operator
confirmed, not the guest entries' list, and `member.removed` removes
every guest and reservation the node owns; the count typed back is
guests plus reservations (amendment 7, sections 3 and 4).

## Part C — Answers (Andy, 2026-11-24)

Given with the review chat on 2026-11-24, to the 22 questions of the
previous draft (head `ff265b5`). Part B has been revised to match.

| # | Question (short) | Answer |
|---|---|---|
| 1 | Trust: pinned node keys or a cluster CA | **Pinned keys** (B1 d) |
| 2 | Joiner a non-voter until its fingerprint is confirmed | **Replaced by the two-way fingerprint exchange** (B1); **automatic promotion once caught up** |
| 3 | Join token lifetime and binding | **Replaced** by the fingerprint exchange; the token is a rejected option in B1 |
| 4 | Accept that root on one node controls Skep-managed resources on every node | **Yes**, with the fuller statement (B2: guests' disks, password hashes) |
| 5 | Where the forwarded request's envelope is verified | **In the receiving API; recorded in the agent's audit** (B8; ADR 0004 amendment, accepted with this ADR) |
| 6 | The node's key belongs to `skep-cluster`, not the agent | **Yes** (ADR 0004 amendment, accepted with this ADR) |
| 7 | `skep-cluster` as its own account with a fixed UID/GID | **Yes** |
| 8 | Joining a host with users | **Replace them after listing and confirmation** (B3) |
| 9 | Guest names unique across the cluster | **Yes** |
| 10 | Every 0.2 node runs `skep-cluster` | **Yes, every host is a one-node cluster** |
| 11 | Without quorum only admins log in, degraded sessions of one hour | **Yes** (B9) |
| 12 | One error code `node_draining` with a reason | **Yes** (B7) |
| 13 | Upgrade drain expiry 60 s, renewed by setup | **Yes** |
| 14 | Maintenance refuses guest stops too | **No: maintenance allows guest stops** (B7, two scopes) |
| 15 | Library default timeouts and pre-vote on | **Yes** (B11) |
| 16 | `raft-boltdb/v2` with the archived `boltdb/bolt` v1 | **Accept `raft-boltdb/v2`**; a backlog row follows the archived dependency |
| 17 | `skep-cluster recover` as proposed | **Yes** (B4) |
| 18 | Cluster audit in `skep-cluster`'s own database, sealed | **Yes** (B10) |
| 19 | A witness holding the full store and able to lead | **Deferred to the witness design; not in 0.2** |
| 20 | Feature level raised explicitly or automatically | **Explicitly** (B5) |
| 21 | Real partitions in the lab | **Yes, real cuts with pf** on smith, langrishe and star only: rules match only the cluster port between the three lab addresses; never a default-deny rule; a timer set before the rules load disables pf again; nothing persistent in `rc.conf`; never on hearst (B12) |
| 22 | Build order 8a–8g | **Yes** |

### Follow-up answers (Andy, 2026-11-24)

To the 11 questions the revision of `6071127` left open. Part B has been
revised to match.

| # | Question (short) | Answer |
|---|---|---|
| 1 | Ports: `skep-cluster` on 8444, the node-to-node API listener on 8445 | **Yes.** Open on clustered nodes only (B1, final review F7) |
| 2 | Error codes `node_unreachable`, `node_version_mismatch`, `node_clock_skew` (all 503); permission `cluster:manage` for the built-in `admin` role only | **Approved** |
| 3 | Clock offset: health warning above 5 s, error and forwarding refused above 15 s | **Yes** (B1, B8) |
| 4 | Versioned forwarding protocol, refused at the forwarding node with `node_version_mismatch` | **Yes** (B5 b) |
| 5 | Removing a node that owns guests: refuse by default, `--forget-guests` with the count typed back | **Yes** (B13 c) |
| 6 | Reconciliation every 60 s and at API start; a `creating` entry without a task ID removed after 5 minutes | **Yes**, as changed by the final review: resolved by a read, never by submitting again (B8) |
| 7 | pf rules on 8445 as well as 8444 | **Yes**, under the same conditions (B12) |
| 8 | A live `kldload pf` and an anchor | **Allowed** on smith, langrishe and star; no `loader.conf` or `rc.conf` change (B12) |
| 9 | The fixed UID/GID of the `skep-cluster` account | **The 8a run proposes it** with ADR 0012's method and records it in the 8a PR |
| 10 | The `join` confirmation: cluster ID and members from the admission, then the host's own users and guests | **Agreed** (B1, B3) |
| 11 | `join-request` on a one-node cluster reuses its node key | **Yes; a wiped node gets a new key** (B1) |

### Final review, 2026-11-24

Andy accepted the ADR and the ADR 0004 amendment with these changes, all
worked into the text. No question is open.

| # | Where | Change |
|---|---|---|
| F1 | B1, B13 | Skep's membership entries and Raft's configuration are two records; their order and every crash point; a Raft RPC needs both; removal is `RemoveServer` first, then the Skep entry |
| F2 | B1 | The pin is the identity, checked on every RPC against the applied membership; the source address is not compared; connections closed on removal and expiry; TLS 1.3 on 8444 |
| F3 | B1, B3 | Only a one-node host joins; its state is moved aside and put back if the join fails; local sessions deleted, not exported |
| F4 | B3, B7, ADR 0004 | The `skep-cluster` service never touches the agent; the root-run `join` command takes the drain and reads the guests; `node_draining` reason `join` |
| F5 | B3, B8 | The name check is atomic in the join call; a refusal shows one cluster guest name; reconciliation flags a name conflict and never refuses or renames |
| F6 | B1 | Pending entries expire by a log entry; `admit` refuses duplicates; withdrawal; the request carries the node ID and the API's pin; who may change the API pin |
| F7 | B1, B8, B12 | Listeners only on clustered nodes; `skep-cluster listen -address`; `admit` refused without a listen address |
| F8 | B2 | What a compromised API can do in a cluster; why `admit` stays in the API |
| F9 | B8 | Reconciliation by a read; a vanished guest's entry removed; delete is agent first; the owner's API writes the task ID; envelope issued-at, query, epoch rules, receiver's quorum state, console streams |
| F10 | B9 | `skep-cluster` unreachable is no quorum, on a single host too; `skep-api admin` needs quorum |
| F11 | B3, 8c | The 0.1 migration of users and roles |
| F12 | B4, B6 | The backup is streamed by the running service (bbolt holds an exclusive lock); no root-owned files in the store's directory; no key in the backup; restore onto another key only with a one-node `recover` |
| F13 | B10 | Audit keyed by log index; a node's audit starts at its join |
| F14 | ADR 0004 amendment, B2 | "Every member"; what stays of the databases and of the compromised-API statement; the stored envelope's size limit |
| F15 | B5, B13 | Forwarding detects operations, not fields; a removed host that is not wiped keeps its last user copy |

Written while applying them, for the record: the build order moves the
agent's root-only drain operation from 8f to 8d (the join needs it); a
new leader does not forget a removed node's guests on its own (the
removal is run again); the 4 KiB limit for the stored envelope; and one
risk found in B1 (a member that was down across a join can refuse a new
leader), which is in the backlog. (Amendment 1 changes two of these:
a new leader finishes a removal that step 0 recorded, guests included,
and the B1 risk is replaced by the promotion rule.)

## Consequences

- A third service and a third account on every node; three databases to
  back up on upgrade; two new listening ports (8444, 8445) **on
  clustered nodes** only. A single host opens neither.
- **A single host now depends on `skep-cluster`:** while that service is
  down, the API behaves as without quorum (B9), so nothing can be
  created, edited or deleted, and `skep-api admin` cannot change users.
- ADR 0004 changes, after answers 5 and 6: the node key's owner, and where
  forwarded identity is verified. The amendment in ADR 0004 was accepted
  with this ADR and its replacements are applied there. The agent gains its first
  root-only internal operation (B7).
- The security overview gains a cluster section: the trust model and the
  join exchange, the compromised-node statement (B2, guests' data and
  password hashes included), the staleness window without quorum (B9);
  its open item on signed per-request tokens is reworded per the ADR 0004
  amendment.
- New error codes (`node_draining`, with the reasons `upgrade`,
  `maintenance` and `join`; `node_unreachable`, `node_version_mismatch`,
  `node_clock_skew`; all approved) and a permission (`cluster:manage`,
  built-in `admin` role only, approved) change the API contract. The
  codes for a refusal without quorum (A5) and for a receiver that is
  behind (B8, the 503) are not named here; like every error code they
  are proposed in the PR that adds them (8c, 8e) and need Andy's
  approval there.
- `agent.db` gains the persisted maintenance flag (a migration, B7). The
  agent's internal API gains a read of a task by idempotency key (B8).
- Replicated writes need operation IDs and an "outcome unknown" answer.

## Appendix: evidence for the rejected options

Kept from the 2026-11-23 evaluation draft. Package queries on langrishe
(FreeBSD 15.1-RELEASE-p7, amd64, `quarterly` repository, 2026-11-23 UTC),
logs in [0013-evidence/](0013-evidence/). Nothing was installed.

| Package **[pkg]** | Version | Origin | Licence (port metadata) | Depends on |
|---|---|---|---|---|
| corosync3 | 3.1.10 | net/corosync3 | BSD3CLAUSE | kronosnet, libqb, nspr, nss |
| corosync2 | 2.4.6_2 | net/corosync2 | – | (older major) |
| kronosnet | 1.26_2 | devel/kronosnet | GPLv2 | gcc14 (runtime libs), liblz4, libqb, libxml2, lzo2, nspr, nss, zstd |
| libqb | 2.0.10 | devel/libqb | – | – |
| pacemaker2 | 2.1.11 | net/pacemaker2 | GPLv2 | bash, corosync3, glib, gnutls, libxml2, libxslt, python312, resource-agents, … |
| crmsh | 4.6.0_6 | net-mgmt/crmsh | – | – |
| fence-agents | 4.12.1_1 | net-mgmt/fence-agents | – | python312, py312-pexpect, py312-pycurl, py312-requests |
| resource-agents | 4.13.0_2 | net-mgmt/resource-agents | – | – |

**Not packaged [pkg]:** `pcs`, `sbd` (watchdog-based fencing),
`corosync-qdevice` / `corosync-qnetd` (the quorum device for two-node
clusters), `booth`, `sanlock`.

Packaged Raft-based systems **[pkg]**: `coreos-etcd36` 3.6.14_3
(APACHE20), `coreos-etcd35`, `coreos-etcd34`, `consul` 2.0.4_3 (MPL20),
`nomad` 1.9.6_15, `rqlite` 10.3.6_3 (MIT). They showed that Go Raft
implementations build on FreeBSD 15; none is used.

FreeBSD base facilities noted for Milestone 9 **[base]**: `/dev/fido` and
`watchdogd(8)` exist on langrishe (whether a Proxmox VM's watchdog resets
the machine is untested); CARP is in base.

## Amendment 1 (2026-11-24, Accepted)

From the review of the accepted text. **Accepted by Andy on
2026-11-24.** Points 1 to 4 were accepted first; checking point 1
against `hashicorp/raft` v1.8.0 found a condition it did not state,
which Andy answered with point 5 (option a, the applied membership on
disk). Point 6 and the additions to points 2 and 4 came with the
acceptance. They are worked into B1, B2, B3, B4, B6 and B13 and their
test lists, each changed passage marked "Amended (amendment 1)".
Everything here is built in step 8b (the guest-entry refusal of point
2 in step 8d); step 8a (one node, no join, no removal) does not depend
on it.

### 1. No member ever meets a leader it does not know

- The leader promotes a joining non-voter (`AddVoter`) only when it has
  caught up **and** every member in the Skep membership has applied the
  entry that created its member entry. The leader asks each member over
  Skep's own status RPC, as it does for catch-up.
- Until then the node is a working non-voter, and health on every
  member names the member being waited for.
- The same rule in key rotation: the old pin is removed only when every
  member has applied the entry that added the new one.
- The join call's answer carries the current members' addresses and
  pins (public data, as in an admission), so a joiner whose admission is
  older than a newer member knows that member.
- **The consequence:** with a member down, a join or a key rotation
  cannot finish until that member returns or is removed.
- This replaces the B1 risk paragraph ("A member that was down while a
  node joined...") and its test. The backlog row is closed as solved by
  design.

Checked in v1.8.0: a non-voter does not stand for election (`raft.go`
`runFollower`), so a node cannot lead before its promotion; `AddVoter`
on a non-voter promotes it (`configuration.go` `nextConfiguration`).

### 2. Removal starts with a Skep entry

- New step 0: one Skep entry sets the member's state to `removing` and
  records, when `--forget-guests` was given, the guest entries named. It
  does not change which keys are accepted.
- Then `RemoveServer`, then the final Skep entry, as before.
- A new leader that finds a `removing` member finishes every remaining
  step itself, guests included, because the administrator's choice is in
  the log. This replaces "the administrator runs the removal again" and
  its health report.
- A new leader continues a join only for a member in state `joining`,
  never for one in `removing`. (Before, an interrupted removal of a
  joining member would have been added again.)
- From step 0 on, the state machine **refuses a new guest entry owned by
  a member in state `removing`** (B13; built in step 8d, with the guest
  inventory).

Checked in v1.8.0: `RemoveServer` for a server that is already absent
leaves the configuration unchanged (`nextConfiguration`), so a new
leader may repeat step 1.

Two places where the accepted text had to be carried over to the new
steps, written the way the point implies and confirmed with the
amendment's acceptance:

- **A leader that is itself `removing`** hands leadership over first,
  as the accepted text already said for a leader asked to remove itself.
- **Nodes dropped by `recover`** (B4) have no `removing` entry, because
  `recover` writes no Skep entry. The leader writes step 0 itself for a
  dropped node without guest entries (the accepted text already let it
  remove those on its own); for one with guest entries the
  administrator's removal with `--forget-guests` writes step 0.

### 3. Join's point of no return

- Until the leader has applied join step 1, a failed join puts the
  one-node state back, as before.
- After it, the `join` command never puts it back by itself: the node
  keeps retrying with its admission pins and partial log, and the
  command says so.
- To give up, an administrator removes the node on a member, then runs
  `skep-cluster join --abandon` (root) on the host, which restores the
  moved-aside state only if at least one member of the admission answers
  and none accepts its key.
- **Why:** a restored host that the cluster counts as a voter leaves a
  two-node cluster without quorum for good.

Written with one reading made explicit: when the outcome of the join
call is **unknown** (sent, no answer; B11), the command cannot tell
whether step 1 was applied, so it behaves as after the point of no
return.

### 4. Wording

- ADR 0004 amendment, "What does not change": the root-run
  `skep-cluster` commands `init` (reads the node ID) and `join` talk to
  the agent socket as peer UID 0; the service never.
- CLAUDE.md: the statement that the cluster technology is not decided is
  replaced by a pointer to this ADR (Raft in an unprivileged
  `skep-cluster` service), and the Milestone 8 line no longer says to
  finish the Raft vs Corosync evaluation first.

### 5. Applied membership on disk (the open question, answered: option a)

Checking point 1 against `hashicorp/raft` v1.8.0 found that it did not
hold across a restart, and the amendment was left Proposed with one
open question. **Andy answered it on 2026-11-24 with option a.** The
decision is worked into B1 ("What the listener accepts", "Per-RPC
identity", join step 3 and the join command's step 4), B4 and B6.

**Why it was needed** (v1.8.0):

- The commit index is not stored. At start (`api.go` `NewRaft`) a node
  restores its state machine from its latest snapshot and reads the log
  entries after it **for Raft configuration changes only**. Skep entries
  after the snapshot are applied again only when a leader tells the node
  the commit index, or when the node itself wins an election.
- Snapshots are rare by default: after 8192 new entries, checked every
  120 s.
- The optional `RestoreCommittedLogs` does not close this: it needs a
  log store that implements `CommitTrackingLogStore`, which
  `raft-boltdb/v2` v2.4.2 does not, and the commit index it stores is
  written with the *next* log append, so it can be behind the index a
  member has already reported.

So, without a durable record: (1) member M reports that it has applied
the entry with joiner J's pins, J is promoted, M restarts before its
next snapshot, its applied membership is the snapshot's without J, and
if J leads, M refuses the only node that can tell it the commit index;
(2) a node that restarts before its first snapshot has applied **no**
membership and accepts no peer, so after a full stop of a young cluster
no node would accept another.

**The decision:**

- **The file.** The service writes the applied membership to
  `/var/db/skep/cluster/state/membership.json` (amended, amendment 2:
  inside `state/`), as the `skep-cluster` account, mode `0600`,
  atomically: a temporary file in the same
  directory, `fsync`, `rename`, `fsync` of the directory. Content: the
  cluster ID, the membership epoch (B4), the log index it reflects, and
  every member entry (ID, address, both pins, state). **Pending entries
  are not in it:** after a restart a pending key is refused until the
  node has caught up.
- **When.** Whenever an applied entry changes the membership, **before**
  that index is reported as applied on the status RPC and **before** the
  listener uses the new membership.
- **At start** the node accepts keys by the file until its state machine
  has reached the file's index, then by the state machine. The file
  never goes back to a lower (epoch, index).
- **"Applied index"** on the status RPC, for catch-up and for the
  promotion rule, is the **state machine's own** index, not the
  library's `AppliedIndex`.
- **Root commands:** `recover` writes the file for the new membership; a
  restore replaces it with the restored store's; `leave --wipe` deletes
  it; a join moves it aside with the one-node state (and putting that
  state back brings it back). Read together with the previous bullet: a
  restore and `leave --wipe` are the only ways the file goes back or
  goes away, both root-run with the service stopped; the service itself
  never lowers it.
- **It also closes consequence 2 above**, a full stop of a young
  cluster: each node accepts the members in its file.
- **What it costs:** a second copy of the pins on disk (public data, in
  the same directory and with the same owner as the log).

Options considered and not chosen: (b) a Raft snapshot after every
membership entry before reporting it (a snapshot of the whole store per
change on every member, slower joins); (c) reading membership entries
from the log at start, committed or not (could accept a pin from an
entry the cluster later discards); (d) keeping the risk for restarts
(point 1's headline would not be true, and consequence 2 would stay).

Step 8a is not affected: a one-node cluster elects itself at start and
applies its whole log before it serves. The file is built in step 8b.

### 6. A removed node and a member that was down (risk, not prevented)

Added with the acceptance (Andy, 2026-11-24) and worked into B1's risks
and B2: a member that was down while another node was removed still
pins that node until it has caught up. A removed node that is hostile
can reach it first, give it a forged log at a higher term, and that
member could then win an election among the real members. Skep 0.2 does
not prevent this; it would need membership entries signed by a quorum
(B2's hardening option b; backlog row). The rule for operators: after
removing a node because it is compromised, wipe every member that was
down at that time before it returns. Health on every member names the
members that have not yet applied a removal.

## Amendment 2 (2026-11-25, Accepted)

Written with the build of step 8b-2a (removal, `leave --wipe`, `join
--abandon`, a way back to no listener, crash-safe file steps), from the
fixed decisions D1–D14 the review chat gave that run, and the review's
fixes F1–F10 of the same step. **Status: Accepted** (Andy, 2026-11-25,
by approving the merge of the step 8b-2a PR). It changes the accepted
text only where it says so; the changed passages are marked "Amended
(amendment 2)".

### 1. One state directory, one rename (D1)

- The Raft store (`raft.db`), the snapshots and the applied-membership
  file are in **one directory, `/var/db/skep/cluster/state/`** (`0700`,
  the service account). The node key, its certificate and `join.json`
  stay in `/var/db/skep/cluster`.
- A join moves the one-node state aside with **one** `rename(state,
  standalone.<UTC time>)`; putting it back is one rename back. Every
  rename, create and delete in the data directory that a later start
  depends on is followed by an `fsync` of the parent directory.
- **No migration code.** A service that finds `raft.db` directly in the
  data directory refuses to start and names the three paths to move
  into `state/` (0.2 is unreleased; the lab was moved by hand).

### 2. The start rule (D2)

Before anything is opened: a wipe marker (point 5) → refuse; `raft.db` in
the data directory → refuse (point 1); `join.json` in phase `abandoning`
(point 6) → refuse; `state/` present → start; `state/` absent and
`join.json` present → the join decides; `state/` absent, no `join.json`,
exactly one `standalone.*` → rename it back with a warning; several →
refuse and name them. Wherever both a `standalone.*` and `join.json` are
deleted, the `standalone.*` goes first; a node whose own state is
`member`, that is not joining and that still finds a `standalone.*`
deletes it with a log line.

### 3. The leader's membership work is tied to the term (D5)

- The leader repeats its barrier whenever the Raft term differs from the
  term of its last successful barrier (not only when a "was leader" flag
  flips), and does nothing else until that barrier has succeeded.
- **One leader loop** makes every configuration change (`AddNonvoter`,
  `AddVoter`, `RemoveServer`, and a one-node cluster's own address) and
  proposes every membership entry of the leader's own, after a barrier
  in the current term, from a view read after it, **one step per
  round**.
- It never continues a join for a member in state `removing`. Removal
  step 1 runs whenever a `removing` member is still a server in the
  latest Raft configuration, voter or not; the final entry is proposed
  only when the configuration without it is committed.
- **Ghost sweep:** a server in the Raft configuration with no member
  entry is removed (`RemoveServer`) and logged.
- At apply: a promotion of a member that is not `joining`, a `removing`
  entry for the last member that is not `removing`, and a final entry
  for a member that is not `removing` are refused.
- Removal is `skep-cluster remove NAME`, root-only on the local socket in
  this step (the API gets it with `cluster:manage` in 8c). New entry
  types `member.removing` and `member.removed`, version 1. The
  `removing` entry carries the guest-list field of B13, always empty in
  version 1; step 8d writes guests in version 2.

### 4. Removal guards (D7)

- Removing a member is refused while **another** member is `joining`;
  removing the joining member itself is allowed (how a stuck join is
  cleared).
- Applying the `removing` entry **withdraws every pending admission** in
  the same apply: an admission issued before a removal is void.
- **No admission while a member is being removed** (F4): `pending.create`
  is refused at apply, and `admit` is refused by the leader before it
  proposes (`409 refused`, naming the member), while any member is in
  state `removing`. An admission printed during a removal would list the
  member being removed, and the joining node would accept that key.
- Removal is refused when, without the member, fewer than a majority of
  the remaining voters answer a status round made at the request (the
  cluster would then accept no changes until they return). The override
  is `-allow-unanswered` with the cluster ID typed back on `/dev/tty` or
  given as `-cluster-id`; there is no `-yes`.

### 5. `leave --wipe` (D8)

Root, local; it confirms the cluster ID and stops the service itself.
The cluster ID is read from the files (`wipe.json`, `state/removed.json`,
`state/membership.json`, `join.json`) with the service running, and the
confirmation is asked **before** the stop, so that a wrong or missing
confirmation stops nothing (F2); the service is stopped first only when
the store alone can tell the cluster ID, or for a resumed wipe. After
the stop the ID is read again and must be the one confirmed. The
result is a one-node cluster with a **new cluster ID and a new node
key**, the same node ID, **no listen address and no open port**. It
writes a marker (`wipe.json`) first and removes it last; while the
marker exists the service refuses to start, and running the command
again finishes the wipe without asking again. It deletes every
`standalone.*` and `join.json` before `state/`. It prints that the node
must also be removed on a member, with the command.

### 6. `join --abandon` (D9)

Only with a `join.json`, root, local, the service stopped by the command.
A first stage, as the service account with the service running, refuses
without any stop (F2) when there is no `join.json`, when `join.json`
names no `standalone.*` that exists (F3: the one-node state is gone,
nothing is changed, and `leave --wipe` is the way out), or when a node
accepts the key or none answers; only then is the service stopped and
the stage run that decides. It asks every node of the admission **and
of the stored join answer**.
In TLS 1.3 the listener's first byte after the handshake (the accepted
marker) is how "accepts this host's key" is known. It restores the
one-node state only if at least one node answers and none accepts the
key; before any file step it writes the phase **`abandoning`** to
`join.json`, with which the service refuses to start and a rerun
finishes without asking again. Otherwise it changes nothing and names
the node that still accepts the key and the command to run there.

### 7. What a joining node accepts (D10)

Once a join answer has been accepted, the answer's nodes **replace** the
admission's (before, they were added). In phase `refused` the joining
node accepts no inbound key. The answer's addresses get the same port
check as the admission's.

### 8. The removed node (D11)

- Members close its connections when the configuration change without it
  takes effect on them (its key stays accepted in the handshake until
  the final entry, as amendment 1 says), and refuse it in the handshake
  after the final entry. The heartbeat fast path's copy of the Raft
  configuration (at most 250 ms old) bounds how long a removed node's
  heartbeat can still be accepted after the change took effect; the
  in-process test measures it.
- A member sends the removed node a best-effort notice. A node learns it
  was removed from its own log (its entry `removing` and itself absent
  from its latest Raft configuration, or its entry gone), or from that
  notice **once checked** (F1): a notice from a key it accepts, naming it
  and its cluster, only starts a check, off the RPC's goroutine and one
  at a time. The node probes, with its own key, every other node it
  accepts now (the members of its view; on a joining node, its
  admission's or answer's nodes), the sender included, and believes the
  notice only if at least one answers and none that answers accepts its
  key; up to three rounds two seconds apart (the other members apply
  the final entry a moment after the leader), then the notice is
  dropped with a log line. One member key alone therefore cannot make a
  node stop its cluster service while the other members still accept
  it. The record says "notice from NAME, confirmed by N members refusing
  this key". The node writes that down durably (`state/removed.json`),
  shuts its Raft instance and its listener, keeps its local socket for
  `status` and `health` (critical, naming the cluster and saying to run
  `leave --wipe`, or `join --abandon` when it was joining, F7), and does
  the same after a restart.

### 9. Health after a removal (D12)

Every member's health names the members that have not yet applied the
last removal, until all have. A status round every node makes every 10 s
and at once after a membership change (in its own goroutine, one at a
time, so that it does not hold the once-a-second work, F6) asks each
member for its applied index, and each node remembers, in memory, the
highest index each member has ever answered with (F5). A member whose
highest is at or past the last removal's index is not named, whether or
not it answers now; a member this node has not heard from since it
started is named "no answer since this node started", and one below the
index "applied N, the removal is M". `skep-cluster remove` prints the
same list and, when it is not empty, the operator rule of B2.

### 10. Back to no listener (D13)

`skep-cluster listen -none` (root, local) asks the running service's
status first and refuses without a stop (F2) when it shows more than one
member, a pending admission, a join in progress or a removed node
(believing the socket for a refusal has no root effect). Otherwise, or
when the socket does not answer, it is refused unless the node is alone
in its cluster with nothing pending (read from the store with the
service stopped); afterwards no port is open and `admit` is refused as
on a fresh host.

### What this does not change

The order and crash points of B1, the promotion rule, the
applied-membership file's rules, the trust model of B2 and the risk of
amendment 1 point 6 (a member that was down during a removal still pins
the removed node until it catches up; Skep 0.2 does not prevent it).

## Amendment 3 (2026-11-25, Accepted)

Written with the build of step 8b-2b, from the fixed decisions D1–D6 the
review chat gave that run. **Status: Accepted** (Andy, 2026-11-25, by
approving the merge of the step 8b-2b PR, with the review's fixes F1 to
F9 and V2 worked into it). It changes the accepted text
only where it says so. The facts it rests on are in
[0013-evidence/8b2b-facts-20261125.md](0013-evidence/8b2b-facts-20261125.md).

### 1. Rotating the node key (D1)

- A member entry can hold a second pin, `next_pin`, with the index of the
  entry that added it (`key_add_index`). **Both pins are accepted as that
  node**: in the listener's handshake, in `ByPin` (and so in the per-RPC
  check, which is otherwise unchanged), and by every dialler, which
  accepts either pin of the node it dials and notes which one the node's
  key had.
- Two new entry types, version 1. `member.key_add {node_id, next_pin,
  at}` is refused at apply for an unknown node, a node not in state
  `member`, while any member has a next pin (one rotation in the cluster
  at a time), while an admission is pending or a member is joining, and
  for a next pin equal to any pin or next pin in the membership.
  `member.key_done {node_id, keep: new|old, add_index}` is only for a
  member with a next pin whose `key_add_index` is `add_index` (so an entry
  of an earlier rotation never ends a later one): keep new makes the next
  pin the pin, keep old drops the next pin. The leader writes it with the
  predictable operation ID `keydone:<node ID>:<add index>:<new|old>`; once
  one of the two is applied the other is refused (no next pin). The
  envelope's operation ID of `member.key_add` is the rotating node's, the
  same on every retry.
- `member.removed` takes both pins with the entry. A removal is allowed
  during a rotation (a rotation that waits for a member that is down must
  not block removing that member); a removing member cannot start one.
- **`pending.create` gains one refusal**: while any member has a next pin.
  The leader also refuses `admit` before proposing (`409
  rotation_in_progress`, naming the member). The admission and the join
  answer carry one pin per node, and their formats do not change.
- **Who proposes.** The rotating node's service asks the leader with the
  peer operations `key-add` and `key-abort` (member keys only; the leader
  takes the node from the key, so a member can only rotate or abort its
  own key). The leader proposes `member.key_done` keep new in its loop
  (one step after removals, before expiries) when every member's highest
  answered applied index (amendment 2, F5) is at or past the add entry's
  index, and the rotating node **has presented its new key since the
  rotation began**: on any accepted connection to or from the leader since
  the leader's service started (review fix F4: with "the latest connection
  wins", anyone holding the old key, the case a rotation is for, could keep
  the old pin alive by reconnecting). For the leader's own rotation,
  "presented" is its own key. Status still shows the pin each node was last
  seen using.
- **On the rotating node**, in this order: (1) the new key is made and
  written to `node.key.next` (0600, fsync, fsync of the directory); (2)
  `rotate.json` records `{format, old_pin, new_pin, op_id, started,
  phase: rotating}`; (3) the leader is asked (`key-add`; an unknown outcome
  is asked again every 10 s with the same operation ID); **a refused add
  ends as an abort** (review fix F2): `key-add` has no barrier, so after a
  change of leader a refusal can come from a view that lacks an earlier
  attempt's entry, which may still apply; phase `aborting` is written
  first and the abort below decides, and nothing is deleted on the
  refusal alone (the command still returns the refusal and its reason);
  (4) when this node's own memory shows every member (itself included) at
  or past the add entry's index, `node.key.next` is renamed to `node.key`
  and the directory is fsynced; **only once that fsync has succeeded**
  (review fix F3; otherwise the next round syncs again) a certificate is
  issued for it, the listener and the diallers use it from their next
  handshake, and the listener's open connections are closed; the old
  private key is gone from the disk at the rename, which is intended:
  every member has durably applied the new pin; (5) when this node applies
  `member.key_done` for itself, `rotate.json` is deleted. A rename that
  did not survive a crash (the accepted membership keeps only the new
  pin, `node.key` on disk has the old one, `node.key.next` exists) is done
  then, also while the state machine is still behind the
  applied-membership file; `node.key.next` is never deleted while it may
  be the only copy of a pinned key. **Abort**: phase `aborting` is written to
  `rotate.json` first (step 4 then never runs), the leader is asked
  (`key-abort`); after a barrier it proposes `member.key_done` keep old
  for a next pin that is present, or answers that the add was never
  applied (and never will be); then `node.key.next` and `rotate.json` are
  deleted. An abort is refused (`409 refused`) once `node.key` on disk
  has the new pin or `node.key.next` is gone (the node decides from the
  disk, not from the key in memory: F3), and by the leader for a
  key-abort sent over a connection made with the new key (the listener
  passes the pin the connection used to the handler: review fix F5).
  The start rule's refusal for phase rotating with the old pin and no
  `node.key.next` can, after F2, only come from outside interference.
- **Start rule additions** (after the existing rules): `wipe.json` still
  wins, and `wipe-finish` also deletes `node.key.next`, then
  `rotate.json`, before `state/`. `node.key.next` without `rotate.json`:
  deleted with a warning. `rotate.json` with `node.key.next`: go on.
  `rotate.json` without `node.key.next` and `node.key` with the new pin:
  switched, go on at step 5. Without `node.key.next` and with the old pin:
  phase aborting finishes the abort's deletes; phase rotating refuses to
  start and names the three files. `join-request`, `join` and `listen
  -none` refuse while `rotate.json` exists.
- **Durability**: `state/membership.json` holds `next_pin` before that
  index is reported as applied; it is written in **format 2 only while a
  next pin exists** (format 1 otherwise, so the file stays readable by an
  earlier build). A snapshot that holds a next pin has **format 4**,
  written only while one is present, as format 3 is for removals.
- Connections made with a pin that `member.key_done` dropped are closed at
  that apply, and the pin is refused in the handshake afterwards.
- A one-node cluster rotates at once.
- `skep-cluster key rotate [-wait D]` (exit 0 when the old pin is gone on
  this node's applied membership, 3 when the wait ended first, printing
  what it waits for), `skep-cluster key rotate --abort`, and `--api`
  refused ("arrives with forwarding, step 8e"). Root, local, through the
  socket (`POST /cluster/v1/key/rotate`, `POST /cluster/v1/key/abort`);
  no API operation changes a pin. Health `key_rotation` (warning) on every
  member says what a rotation waits for; status prints both pins and
  which one each node was last seen using.
- **Mixed builds**: an older build's state machine stops at the new
  entry types (B5: stop, never skip). Upgrade every node before the first
  rotation.

**B5 (amended, amendment 3): the entry-version rule.** After 0.2 is
released, a change to how an existing entry type is applied needs a new
version of that entry type; a build applies an entry only up to the
version it declares. The added refusal in `pending.create` changes how an
existing entry type is applied without a new version. It is acceptable
only because **no release contains it** (0.2 is unreleased) and **no
existing log can hold a `pending.create` applied while a next pin
existed** (before this step there was no next pin), so every node, on any
build, applies every existing log the same way. From the 0.2 release on,
such a change is a new version.

### 2. A third answer after the handshake (D2)

The listener sends one byte **0x02 ("cannot say")** and closes, in place
of a silent close, when it does not accept the key **and** its state
machine is stopped, or has not reached the index of
`state/membership.json`, or it is a joining node in phase `refused`, or
the key is over its connection limit (point 3). In every other case a
key that is not accepted gets the handshake refusal as before, which now
means "this node is up to date and refuses the key". `ProbeKey` returns
one of four: no answer, accepts, refuses, cannot say; every dialler treats
0x02 as a failed connection. The removed notice's check, `join --abandon`
(both stages) and `key_refused` (point 4) count "cannot say" exactly as
"no answer": a notice is believed, and an abandon restores, only with at
least one real refusal and no acceptance.

Mixed builds (facts, point 2): an old dialler treats 0x02 as a failed
connection, and an old probe reads it as "refuses", as it read the silent
close that 0x02 replaces; a new dialler reads an old listener's silent
close as "refuses", as today. No protocol version change. The cost: any
key that completes a TLS handshake, known or not, can learn that this
node is not up to date; nothing else is told.

### 3. The per-node connection limit (D5)

Accepted connections on 8444 are limited per node, not only in total: 16
per member node (both pins of a rotating node count as one node; joining
and removing keys count as their node), 4 per pending key. The total of
256 and the 64 handshakes stay. A connection over the limit gets 0x02 and
is closed; connections already open are not touched. Measured normal use
in-process (three nodes, status rounds every 300 ms, writes): at most 2
open connections of one node on another's listener.

### 4. `key_refused` (D6)

A health check `key_refused`, a warning and never more: after three
consecutive status rounds in which at least one node this node accepts
gave a real refusal of this node's key and none accepted it, health says
the node was probably removed while it was down and names `skep-cluster
leave --wipe` (or `join --abandon` when `join.json` exists). The node never
enters removed mode because of it. A node whose state machine has no
members yet asks the members of `state/membership.json`. Not reported on a
node that is alone.

### 5. Clock health (D3)

A new peer operation `clock`, open to every key that may call `status`,
answers the node's time in Unix milliseconds. It is its own operation so
that an older build answers `status` as before and its clock reads "not
known". Every status round asks each member that answered `status` for
its clock: offset = remote time minus the midpoint of the local send and
receive, uncertainty = half the round trip; a sample with a round trip
over 2 s is dropped (the last sample is kept and the reason shown).
Health `clock`: a warning when |offset| minus the uncertainty is over
5 s, critical over 15 s, naming each member and its offset from this
node's point of view; a member without a sample (none yet, an older build,
which answers `forbidden` for an operation it does not know, or no answer)
is "not known", and that alone is no warning. Nothing is refused because
of a clock in this step (`503 node_clock_skew` is step 8e).

### 6. The cluster audit (D4; B10 as built)

- Each node's `skep-cluster` writes its own audit in
  `/var/db/skep/cluster/audit/` (0700, the service account), outside
  `state/`, so a join's move-aside and a wipe keep it: the audit belongs
  to the node, and its chain goes on across joins, abandons and wipes.
  **B10 amended: the audit is JSON lines in segment files, not a
  database.**
- Format: `audit-<8-digit number>.jsonl`; each record has `seq` (strictly
  rising, never reused), `local_time`, `kind`, and for a log entry its
  epoch, index, entry type and version, the entry's own time where it has
  one, actor, op ID, origin, request ID, the node, name, address and pins
  it names, and the outcome (`applied`, `refused` with the reason, or
  `duplicate`); `prev_hash` and `hash` (SHA-256 over the record's
  canonical JSON encoding without `hash`). A segment's first record
  carries the last hash of the segment before it; a segment is sealed when
  its successor exists. A new segment starts when the UTC month changes or
  the file passes 16 MiB.
- The record of an entry is written and synced (file, and the directory
  for a new segment) before the index is reported as applied; a failed
  write stops the state machine at that entry, as a failed write of
  `membership.json` does.
- **Keyed by (epoch, index) within a cluster.** Raft log indices start
  again in another cluster, and `hashicorp/raft` sends a joining node the
  log's entries (not a snapshot) while the log is short, so the key starts
  again at the records that change the node's cluster: `audit.started`
  (an empty audit at start, at the last index of the local log),
  `node.init`, `node.wipe.finished` and `node.join.abandoned` carry the
  key to go on from (the last index of the node's log then);
  `node.join.started` (written by the join stage after the move-aside)
  sets it to zero and starts the **join's skip**: no entry is recorded
  until the node's own `member.join` is applied, or a snapshot that lists
  it is installed. So a node's audit of a cluster starts at its join (B10).
  A snapshot installed past the audited key is marked by one
  `snapshot.installed` record.
- Local events, without epoch and index: init, join started, join
  finished, join abandoned, removed (with the how text), wipe begun and
  finished (old and new cluster ID, old and new pin), listen address set
  and cleared (when the service changes its own records), each step of
  this node's key rotation, a removed notice dropped after its check, and
  a repaired tail (a cut-off last line removed at open). Stages that run
  with the service stopped write them through the same package after the
  step they record (a failed write is printed and changes nothing);
  `abandon-check` and `wipe-info-files` write nothing.
- **One writer**: the audit is opened with an exclusive, non-blocking
  `flock`; the running service holds it, and every writing stage runs only
  with the service stopped.
- **`audit.started` counts the whole local log**, an uncommitted tail
  included: its index is the last index of the local log at that start,
  so an entry in that tail that later commits is not audited on this node.
- **A failed append leaves the file as it was** (review fix F6): after a
  failed write or fsync to an existing segment the file is truncated back
  to its size before the append and synced; if that fails too, every later
  append fails until the next start, whose open repairs the tail.
- **A broken audit** stops `skep_cluster` from starting (nothing more is
  written to it), and the start error gives the way out (review fix F7):
  stop `skep_cluster`; run `skep-cluster audit verify` to see the break;
  move `/var/db/skep/cluster/audit` to
  `/var/db/skep/cluster/audit.broken.<UTC time>` and keep it (`audit
  verify -dir` still reads it); start `skep_cluster`, which begins a new
  audit with `audit.started`. No command does this; nothing (the start
  rule, the root-owned-file check, `leave --wipe`) trips over an
  `audit.broken.*` directory, and `leave --wipe` keeps it.
- `skep-cluster audit verify [-dir DIR]`: root, local, read-only (opens
  nothing for writing, creates nothing, takes no lock), with the service
  running or stopped. It checks every hash, that every line is exactly the
  record's canonical encoding, every link between records and between
  segments, that `seq` rises by one, and that (epoch, index) never goes
  down between reset marks; it prints the record count, the sealed
  segments, the first and last record, and for a break the file, line and
  reason. Exit codes as `skep-agent audit verify`: 0, 1, 2. It runs as
  root over a directory the service account owns, so it opens every
  segment with `O_NOFOLLOW` and `O_NONBLOCK` and checks the open file with
  `fstat`: a symbolic link, a FIFO or anything else that is not a regular
  file is a break, "not a regular file" (review fix F8).
- Limits: the audit is written by the unprivileged service that also
  parses peer traffic, so a compromised `skep-cluster` can rewrite its own
  node's audit from the start, and a cut-off tail cannot be detected; the
  other members' audits are the cross-check. No external anchor in 0.2
  (backlog).

### 7. Follow-ups of the 8b-2a review

The hand-over before a leader's own removal names its target (a voter in
state `member` that answered the status round, with the highest applied
index; `LeadershipTransferToServer`); with none, `503 handover_failed`
and nothing written. The remove operation has its own 60 s limit.
`removal_applied` says nothing until the first status round since the
start has ended. `leave --wipe` works with an unreadable `node.key` (the
marker records it and the key is always replaced).

### 8. A rejoining node and its old member entry (found on the lab)

**Amended (amendment 3): B1's "until it has applied a membership listing
itself" means a member entry for this join: one whose `join_op` is this
join's `member.join` operation ID (the one `join.json`'s operation ID
gives, the value the audit's join mark carries) and whose pin or next pin
is the current key** (review fix F1). A node that was a member of the
same cluster before (removed, abandoned or wiped, joined again with its
node ID) receives the log's history, which lists it in older member
entries; after `join --abandon`, which keeps the key, an older entry can
even carry the current pin. That membership is the cluster's past, and
its pins for other members may have been rotated or wiped since. The
joining node goes on accepting only its admission's or answer's nodes,
and does not take its join as finished (the delete of `standalone.*` and
`join.json`), until it applies this join's entry. While `join.json`
exists and the accepted membership comes from `state/membership.json`
(the machine is behind the file, which has no `join_op`), the node is not
listed. The file's format does not change. Before this, the lab saw a
rejoined node stop replicating at a historical membership whose leader
pin had been rotated away.

### 9. A new leader answers peer operations only after its barrier (V2)

**Amended (amendment 3): a leader answers the peer operations (join,
removal, key rotation and the other leader-only RPCs) with
`unavailable` until its barrier of the current term has succeeded**
(V2 of the 8b-2b review; `service/peer.go` `notLeader`). Before that
barrier its state machine may lack entries committed in earlier terms,
and an answer computed from that stale view could be a refusal that
sticks: a join refused with "no pending entry" or "expired" is recorded
by the joining node as phase `refused`, which is final. `unavailable` is
not final, and every caller asks again. The leader's local paths (its
own leader loop, which makes that barrier first, and its local socket)
are unchanged.

## Amendment 4 (2026-11-25, Accepted)

Written with the build of step 8c-1, from the fixed decisions D1–D23 the
review chat gave that run. **Status: Accepted** (Andy, 2026-11-25, by
approving the merge of the step 8c-1 PR, #115, with the review's fixes
F1–F7 worked into it). It changes the accepted
text only where it says so. The facts it rests on are in
[0013-evidence/8c1-facts-20261125.md](0013-evidence/8c1-facts-20261125.md).

### 1. Users are replicated; roles are not (D1)

**Amended (amendment 4): A7's and B12's "users and roles" become users.**
The three built-in roles (`admin`, `operator`, `viewer`) come from each
build's `api.db` migrations, as today; a replicated user carries a role
ID, one of those three. No role or permission row is replicated, and none
changes in step 8c-1. A permission a later build adds to a built-in role
reaches a node with that build's migration; a cluster of mixed builds
can therefore grant a role different permissions on different nodes
during an upgrade, which is the state of 0.1 between two hosts today.

Six entry types, all version 1: `user.create`, `user.update`,
`user.password`, `user.rehash` (applies only while the stored hash is
still the old one, and changes nothing else), `user.delete` and
`users.import`. The state machine checks every value and is the only
authority (the ID a lower-case UUID, the username rule of
`internal/auth`, kept equal by a test, a display name of at most 128
characters without control characters (below U+0020 and U+007F: the rule
of `internal/auth`, kept equal by the same test), one of the three role
IDs, a hash
that starts with `$argon2id$` and is at most 512 bytes, unique usernames).
A refusal carries a code as well as a text (`username_taken`,
`last_admin`, `unknown_role`, `not_found`, `users_exist`, `hash_changed`,
`too_many_users`, `invalid`). A refusal of `users.import` about one of
its users names that user (ID and username).

### 2. The last administrator (D4)

**Amended (amendment 4): ADR 0006's last-administrator rule is decided by
the state machine.** An entry that would leave no enabled user with the
role `admin` is refused (`last_admin`), the same on every node. It no
longer lives in `api.db` transactions, which can no longer change a user.

### 3. Credential epochs (D6)

**Amended (amendment 4): B9's epoch is raised by a password change, a role
change and a change of the disabled flag; a delete removes the user and
its epoch with it.** Each user's epoch starts at 1 and goes up by one
with each of those. A display-name change and `user.rehash` (a stronger
hash of the same password) do not raise it. A session stores the epoch
at login and is valid only while it equals the user's.

### 4. Limits (D7)

At most 2000 users (`too_many_users`). An encoded `users.import` entry is
at most 192 KiB; the command refuses a larger one before it sends
anything (the node-to-node message limit is 256 KiB). An import larger
than one entry is in the backlog.

### 5. Operation IDs are forgotten (D8): B5, the third in-place change

**Amended (amendment 4): an applied operation ID is forgotten once 100000
log indexes have passed since the entry that applied it.** The decision
is made from the entry's index alone, before that entry is checked for a
duplicate, so every node forgets the same IDs at the same entry; snapshots
carry what is still remembered. Without it the set of operation IDs grows
for ever with every user write.

This is the **third change to how existing entry types are applied that
is made in place, in version 1, before the release** (B5, amendment 3's
entry-version rule; the first two were the `pending.create` refusals of
amendments 2 and 3). It is acceptable for the same reasons: no release
contains it (0.2 is unreleased), and no existing log can hold an entry
100000 indexes after another (the lab's logs hold a few hundred), so
every node on any build applies every existing log the same way. From the
0.2 release on, such a change is a new version.

Snapshot format 5 is written only once the state holds a user or has
forgotten an operation ID; otherwise the format is chosen as before, so an
8b-2b build still reads a snapshot of a cluster without users. An 8b-2b
build stalls at the first user entry (B5: stop, never skip): **every node
is upgraded before the first user write**.

### 6. The import only fills an empty cluster (D14)

**Amended (amendment 4): B3's "0.1 migration of users" is the command
`skep-api admin import-users`, and the import fills only a cluster without
users.** Migration `api/0006` records whether a host had users
(`pending`) or not (`not_needed`). While it is `pending`, logins work
from the host's own rows and every user write is refused with `503
users_import_pending`. The import records its operation ID in `api.db`
before it sends the one `users.import` entry, and repeats it with the
same ID while the outcome is unknown, so a rerun after a crash finishes.
It is refused with `users_exist` once the cluster has a user: the
command then lists the host's usernames, says that the cluster's users
replace them, and with confirmation records `superseded`. In a cluster of
several upgraded 0.1 hosts, the first import wins and every other host
takes the cluster's users.

The answer of `users-write` carries the cluster ID (through a member's
peer answer too). The command records `done` in one statement with that
cluster ID and the users index of the import entry minus 1: the copy's
same-cluster rule (point 7) then drops every `users-read` answer taken
before the import was applied, which, with no users in it, would
otherwise take the adopt path and delete the host's users and sessions.
An answer without a cluster ID leaves the import pending, and the command
says so. The recorded operation ID is dropped only after one of the eight
refusal codes (point 1); after any other error it is kept for a rerun.

`skep-cluster join` refuses a host whose import is `pending` before it
changes anything (run `skep-api admin import-users` first): it reads the
state with `skep-api admin list --import-state`, read-only, as the API
account, the same way as the user list of its confirmation. When the
state cannot be read, the join goes on and says so.

### 7. The read copy never goes back (D15)

**Amended (amendment 4): B9's read copy is `api.db`'s `users` table, with
the cluster ID it belongs to and the index of the last entry that changed
users.** For one cluster ID the copy never goes back to a lower users
index (a restarted follower that has not caught up is not applied). A
copy of another cluster (after a join or a wipe) replaces the users and
deletes every session. The copy applies every `users-read` answer that has a
cluster ID and does not come from a joining or removed node, with or
without a leader and stalled or not: what the node's own state machine
holds is a committed prefix of the log, so a disable or a password change
it has applied takes effect on that node even after its leader is gone.
Whether there is quorum (point 8) is a separate question and is
unchanged. A user whose epoch changed, or who is gone, loses
every session in the same transaction, each one audited as
`session.revoke` with the actor `system` and the cause. The only code that
writes the replicated columns is the copy's apply function; the copy's
rule after a restore of the cluster store (step 8g) is in the backlog.

### 8. Three error codes

All three approved by Andy for this step:

- `503 no_quorum`: a user write that cannot be committed, with
  `details.outcome` `not_written`, `unknown` or `written_not_synced`; a
  login without quorum that is not an administrator's, and any login
  while the copy is empty and there is no quorum.
- `503 users_import_pending`: a user write on a host whose 0.1 users have
  not been imported; the message names `skep-api admin import-users`.
- `409 too_many_users`: a user create (or an import) that would take the
  cluster past 2000 users (point 4).

No quorum, for `skep-api`, is: the socket unreachable or answering an
error, the last answer older than 15 s, an answer that says no leader,
stalled, joining or removed, or an answer the copy fails to apply (logged
once per change of error and shown by the health check `cluster_users`).
A write answered `no_leader`, `unavailable`, `not_committed`, `removed`,
`joining` or `forbidden` (the leader refusing a member being removed) is
repeated with the same operation ID and then answers `503 no_quorum`,
never 403. A cluster health document that is unavailable because of a clock
is not read at all.

### 9. 8c is built in two steps

8c-1 (this amendment's build) and 8c-2 (`skep-setup` initialises,
enables, restarts and backs up `skep_cluster`; admit, withdraw and remove
in the public API with `cluster:manage`). Until 8c-2, a fresh install from
`main` has no running `skep_cluster`, so nobody can log in to it (the
release's known issues say so).

### 10. A new leader's barrier does not wait for the background step (D12)

A new leader makes the barrier of its term as soon as the Raft library
reports the leadership, in a goroutine of its own that waits on the
library's leader channel: it reads the term, makes the barrier, and
records the term as done only if the node is still the leader in that
same term. A new leader answers the peer operations only after that
barrier (amendment 3, point 9), and the background step can be held up
for seconds by synchronous status calls. The leader's work stays one loop
with one step per round; that loop keeps its own barrier check and skips
it once the term is recorded.

### 11. B9's limit on a node without quorum is built in 8d

B9's limit of a node without quorum to reads and to stopping and starting
its own guests is **not built in 8c-1**: a degraded session is limited in
time (one hour) and by the refusal of user writes only. The limit is
built in step 8d, with the guest inventory that tells which guests a node
owns.


## Amendment 5 (2026-11-25, Accepted)

Written with the build of step 8c-2, from the fixed decisions D1 to D29
the review chat gave that run. **Status: Accepted 2026-11-26 with PR
#116.** The facts it rests on are in
[0013-evidence/8c2-facts-20261125.md](0013-evidence/8c2-facts-20261125.md).
It changes no replicated entry type, no apply rule and no node-to-node
message (V8 of the run).

### 1. `skep-setup` and `skep_cluster` (D1–D18)

- **D1** `skep-setup` never links the cluster packages. It learns the
  cluster's state by running `/usr/local/sbin/skep-cluster` as root, by
  absolute path, with its fixed environment, reading at most 1 MiB, into
  its own small struct, which a test keeps in line with
  `localapi.Status`. A test keeps `github.com/hashicorp/raft` out of
  `skep-setup` and `skep-api` (V1).
- **D2** `skep-cluster init -check` (root, read-only): init's own checks
  without the agent; prints `initialised` or `not-initialised`; any
  error exits 1.
- **D3** The `skep-cluster` account (UID and GID 410) is checked like
  `skep`: missing or half there refuses, other numbers warn.
- **D4** `skep_api`'s rc.d script REQUIREs `skep_cluster`; a disabled or
  missing `skep_cluster` does not stop `skep_api` at boot (facts F7).
- **D5, D6** apply plans the account, `skep_cluster_enable="YES"` and the
  cluster (`cluster-init` when not initialised and the agent runs or
  `-start` is given; a manual item without them; refused in apply, "not
  checked" in check and plan when it cannot be asked; refused with "run
  skep-setup upgrade" when the running agent is another build). With
  `-start`: the agent, `cluster-init`, `skep_cluster`, `skep_api`, then
  the administrator.
- **D7** `cluster-init` waits up to 60 s for the agent's socket, then runs
  `skep-cluster init` without `-address`. A failure is always "may have
  changed"; rollback never undoes it (`remove -purge-data` deletes it).
- **D8** The administrator waits up to 30 s for a leader and a running
  state machine.
- **D9** check reports, as root on the real root, whether `skep_cluster`
  runs, one line of its status, and the import state (pending is a
  manual item with the command).
- **D10** New upgrade refusals, all before anything is stopped: another
  build of `skep-cluster`, no account, `skep_cluster_enable` set to
  anything but YES, an unset line that setup cannot add (the `sysrc` line
  to run is printed), an unfinished journal when the line must be added,
  a non-default `skep_cluster_data_dir`, `_config`, `_socket_dir` or
  `_run_dir`, a failing `init -check`, and a running service whose status
  shows the node joining, rotating its key or removed (each with the
  command that ends that state) or cannot be read. A stopped state machine
  and an initialised service that does not run do not refuse.
- **D11** Upgrade's order: stop `skep_api` and wait for tasks; back up
  both databases (the cluster store is not backed up by this version:
  step 8f); restart the agent; only where not initialised, wait for the
  agent's socket and run `init`; only where the line is unset, add it
  through the Applier with a journal of command `upgrade`; restart
  `skep_cluster` and verify it (pid file, installed file, build) and its
  status (new build, running state machine, a leader within 60 s); start
  `skep_api`; the agent's socket and health; the import. Every step is
  decided from the host's state, so running upgrade again is safe.
- **D12** Failures from the init on are incomplete (exit 4); each starts
  `skep_api` again and says who can log in meanwhile. The
  non-interruptible part's limit is the sum of its bounded waits (V6:
  18 min 50 s with the defaults; **amended (amendment 11):** 21 min 50 s,
  and the upgrade drains the agent instead of stopping `skep_api`). `revertHost` and rollback treat an
  `upgrade` journal like an `apply` one.
- **D13** The import, from the state `skep-api admin list
  --import-state` prints (waited for up to 30 s): not pending, printed;
  pending and alone (one member, itself; nothing pending; not joining),
  `skep-api admin import-users` without `--yes`, done only when the state
  then reads `done`, incomplete otherwise; pending and not alone, the
  documented steps are printed and nothing is sent.
- **D14** upgrade's question and messages name `skep_cluster`.
- **D15** remove asks the running service whether this node is alone (or
  removed) and refuses otherwise, naming `skep-cluster remove NAME` on a
  member and `skep-cluster leave --wipe` here, withdrawal of pending
  admissions, `join --abandon`, or "start skep_cluster". No override.
  This trusts the running service's answer.
- **D16** remove stops `skep_api`, `skep_cluster`, `skep_agent` and
  disables `skep_cluster_enable` too.
- **D17** `-purge-data` deletes `cluster.json` (a copy in the journal) and
  the `skep-cluster` account; the cluster directory goes with the rest of
  `/var/db/skep` (a symbolic link in it is unlinked, never followed:
  facts F8); `/var/run` is left.
- **D18** `skep-api admin list --import-state` answers `unmigrated` for an
  `api.db` older than the build; `skep-cluster join` refuses it like
  `pending`, with "run skep-setup upgrade first".

### 2. Admit, withdraw and remove in the public API (D19–D29)

- **D19** Permission `cluster:manage`; the admin role has it through `*`;
  no role migration.
- **D20, D26** `GET /api/v1/cluster` (`system:read`): the cluster ID,
  this node, whether a leader is known, the members with pins and voter
  flag, pending admissions, what removals and rotations wait for, members
  that have not applied the last removal, clocks, health, joining or
  removed. `POST /cluster/admissions` (`{request}`, at most 2 KiB), `DELETE
  /cluster/admissions/{name}`, `POST /cluster/members/{name}/remove`
  (`{cluster_id}`, required), all `cluster:manage`.
- **D21** The messages live in `internal/cluster/memberapi`, which imports
  only the standard library, `clusterstate` and `pkg/models`, as
  `userapi` does; `localapi` aliases them.
- **D22** The socket opens `admit`, `admit-withdraw` and `remove` to the
  API account, which must name the user (`user:NAME`, the users-write
  rule's form) and carry a request ID; the entry's actor is that user.
  Root names neither and stays `root`.
- **D23** `allow_unanswered` is refused at the socket for the API account.
- **D24** A removal's cluster ID, when given, is compared on the node that
  receives it and on the leader: `409 cluster_id_mismatch`, nothing
  written. The API account must give it. Root's command is unchanged but
  for that code.
- **D25** skep-api makes no retry. Public errors: `400 invalid_request`,
  `404 not_found`, `409 cluster_refused` (every refusal of the cluster;
  for no listen address the message names `skep-cluster listen -address
  ADDR`), `409 voters_unanswered` (no override offered), `409
  cluster_id_mismatch`, `503 no_quorum` with `details.outcome`
  `not_written` or `unknown`. The remove endpoint extends its write
  deadline beyond the server's 60 s.
- **D27** Access audit entries `cluster.admit`, `cluster.admit.withdraw`,
  `cluster.member.remove`.
- **D28** `pkg/client` methods; `skepctl cluster show | admit | withdraw |
  remove` (remove asks for the cluster ID on the terminal or takes
  `--cluster-id`).
- **D29** OpenAPI; no web page in this step.

### 3. B12, step 8c as built

**Amended (amendment 5): B12's row 8c.** 8c-2 is built as above: a fresh
install from `main` initialises and starts `skep_cluster` with `skep-setup
apply -start`, and `skep-setup upgrade` takes a 0.1 host to a one-node
cluster with its users imported. The lab test of 8c (login on any node, a
password change revoking sessions on all, a cut-off node's login rules)
ran in 8c-1; 8c-2 adds the single-host install and upgrade (blazanov) and
admit, withdraw and remove through the API on the three lab nodes.

### 4. Found on the lab, fixed in the same PR (decisions for review)

- **Removing the leader passes the removal on again after the hand-over.**
  The new leader answers peer operations only after its term's barrier
  (amendment 3, point 9); the first attempt could get `unavailable` and
  fail with nothing written (through the API, and as a race behind root's
  command). The old leader now repeats it, with the same operation ID,
  for up to 10 s while the answer says nothing was written
  (`unavailable`, `not_leader`, `no_leader`). A leader-side change only.
- **Upgrade waits out `unmigrated`.** Right after `skep_api` starts, the
  import state can read `unmigrated` until the service has migrated; D13
  treats it as "not ready yet" within its 30 s wait.
- **remove's hint names `onestart`** for a host whose `skep_cluster_enable`
  is not YES.

### 5. From the review (fixes F1–F7, approved by Andy)

- **F1 "alone"** (`remove`, `upgrade`'s import) reads `servers`,
  `accepted_by` and `state_machine.up_to_date` too. A node is alone only
  when the member list comes from the state machine, which is up to date
  and not stopped, the Raft configuration and the members are exactly
  this node, nothing is pending and it is not joining. `remove` says what
  it saw instead of "one of N members"; `upgrade` waits up to 30 s while
  the member list is only not current yet.
- **F2 `init` and `init -check`** refuse a data directory that a join, a
  wipe or a key rotation left (`wipe.json`; `join.json` without `state/`;
  a `standalone.*` directory without `state/`
  and `join.json`; `rotate.json` without `state/`), naming the state and
  what ends it, and change nothing. `not-initialised` is only a host with
  none of them and no store. A store with `rotate.json` or `join.json` is
  `initialised` (a rotation or a join under way), whatever `join.json`
  holds: init runs as root and opens no file in the account's directory
  (only `lstat` on names), and the service's start rule, run as the
  account, refuses a join in phase `abandoning`.
- **F3** A degraded session is refused on `POST /cluster/admissions`,
  `DELETE /cluster/admissions/{name}` and `POST
  /cluster/members/{name}/remove` before anything is sent (`503
  no_quorum`, `not_written`, audited as a failure); `GET /cluster` stays
  open to it.
- **F4** `apply -start` refuses in the plan to start a service whose
  `_enable` line is not YES, and a start that exits 0 must be followed by
  a successful `service X status` within 10 s.
- **F5** `skep-setup` puts a node name from skep-cluster's status into a
  printed command only when it has the node-name shape (a copy of
  `clusterstate.ValidName`'s rule, kept equal by a test); otherwise
  `NAME`.
- **F6** In-process tests: the leader's removal while the new leader's
  barrier is held (first pass-on `unavailable`, the repeat succeeds, one
  entry), and a pass-on ending in `outcome_unknown` (no repeat). The
  test hook for the barrier now runs before every barrier of a term,
  `watchLeadership`'s included.
- **F7** Output of `skep-api`'s and `skep-cluster`'s commands is cleaned
  line by line, keeping its line breaks; a removal's cluster ID compared
  on a node that does not know its cluster ID yet answers `503
  unavailable` ("not ready"), not `cluster_id_mismatch`; the API's
  `voters_unanswered` message keeps the names of the voters that did not
  answer (only name-shaped ones) and still offers no override.

None of them changes a replicated entry type, an apply rule or a
node-to-node message.


## Amendment 6 (2026-11-26, Accepted)

Written with the build of step 8d-1, from the fixed decisions D1 to D38
the review chat gave that run. **Status: Accepted 2026-11-26 (Andy) with
PR #117,** by approving the merge of the step 8d-1 PR. The facts it rests
on are in
[0013-evidence/8d1-facts-20261126.md](0013-evidence/8d1-facts-20261126.md).
The passages it changes are marked "Amended (amendment 6)".

### 1. Step 8d is built as 8d-1 and 8d-2

8d-1 (this step): the agent's drain and its operation table, the task
read by idempotency key, the replicated guest inventory, the API's create
and clone paths through it, reconciliation by the owning node, and the
limit on a node without quorum. 8d-2: a join with guests (`member.join`
version 2 with the joining host's guest list, B3) and `remove
--forget-guests` (`member.removing` version 2, B13).

**What main cannot do between them**, stated plainly:

- **A host that has guests cannot join** a cluster: `member.join` is
  unchanged (version 1 means "no guests"), and nothing yet carries a
  joining host's guests into the inventory.
- **A member that owns guests or name reservations cannot be removed**
  (section 5): `member.removing` is refused at apply until
  `--forget-guests` exists. Its guests have to be deleted first, or the
  removal waits for 8d-2.
- **Nothing lets an operator release a reservation.** A reservation is
  released by its own node's reconciliation after 5 minutes when that
  node has no guest of the name; the reservations of a node whose
  `skep-api` does not run, or is compromised, stay. Because a member that
  owns a reservation cannot be removed (section 5), such a member can only
  be removed from step 8d-2 on, whose `--forget-guests` must cover
  reservations as well as guests.

### 2. Reservations and the four entry types

Four entry types, all version 1: `guest.reserve {kind, name, key, owner,
at}`, `guest.release {kind, name, key, owner}`, `guest.add {id, kind,
name, task_id, owner, at}`, `guest.remove {id, owner}`. `kind` is `vm` or
`container`; `owner` is a node ID; `at` is the proposing leader's clock.
The state holds guests by ID (ID, kind, name, owner, key, task ID, the
index that added it, time), reservations by kind and name, and a guests
index. **A guest entry holds no configuration**: the agent stays the only
place a guest's configuration lives.

A create or a clone **reserves the name before the agent is asked**
(`guest.reserve`): a name another guest or reservation of the same kind
holds is refused (`name_taken`, naming the holder's node), and the agent
is not called. The same owner with the same key as the existing
reservation, or as an existing guest of that kind and name, is a success
that changes nothing (a retried request). `guest.add` consumes this
owner's reservation of the same kind and name, whatever its key, and
takes its key; **it is never refused for its name** (section 4).
Guests and reservations together stop at 10000 (`too_many_guests`). The
refusal codes are `name_taken`, `too_many_guests`, `owner_not_member`,
`not_owner` and `invalid`. Apply reads no clock, no file, no map order and
no Unicode tables: the name rule (valid UTF-8 of 1 to 255 bytes, no byte
below 0x20 and no 0x7f) is bytes only.

A snapshot is written in format 6 only once a guest or a reservation
exists or the guests index is above 0; otherwise exactly as before, and
every earlier format is still read. The cluster audit records the four
types with the guest's ID, kind, name and owner, each field omitted when
empty, so every existing record still verifies.

### 3. Reconciliation resolves a reservation by the guest's name, not by the task

`skep-api` runs one reconciliation goroutine: once at start, every 60
seconds, and every 5 seconds while an accepted create, clone or delete is
unfinished (at most 15 minutes). With quorum and an inventory that is the
cluster's (not joining, removed or stalled), it **reads the inventory
first and only then** lists every VM and jail on its agent; any error
from the agent ends the round with nothing written. A guest on the agent
the inventory lacks is added (with the task of this node's reservation of
that kind and name, read by the reservation's key, if there is one); a
guest of this node the lists lack is read by its ID, and **only the
agent's "not found"** removes it; a reservation of this node with no
guest of its kind and name on the agent, older than 5 minutes by this
node's clock, is released. At most 200 writes per round; the actor is
`reconciliation`. It never submits, repeats or cancels anything on the
agent.

**Why by name and not by the task's key** (facts F1, F2): every create
and clone inserts its guest's row in the transaction that creates its
task, so a guest exists from the moment its task is accepted; but the
task's outcome does not say whether the guest still exists — a failed jail
create always leaves its row, a failed VM create or clone leaves it only
when the host's cleanup failed, a task cancelled before it started leaves
it. So the guest on the agent decides, by its name on the owning node, and
the task only supplies the task ID. And because the agent's lists are
pages read one after the other (F7), a guest missing from a list is never
removed on that evidence alone.

### 4. The flag is computed

Two guests of one kind and name can exist — a guest created on an agent
directly, or reconciliation adding what an agent has. They are not
refused (the guests exist; refusing would hide one). **The flag is
computed when the inventory is read, never stored**: among guests of the
same kind and name, every one but the one with the lowest added index is
flagged. Deleting one removes the flag.

### 5. B5: `member.removing` and guests — the fourth in-place change

**Amended (amendment 6): `member.removing` version 1 is refused at apply
when the node owns a guest or a reservation.** This is the **fourth change
to how an existing entry type is applied that is made in place, in
version 1, before the release** (B5, amendment 3's entry-version rule;
the third was amendment 4's forgotten operation IDs). It is acceptable for
the same reasons: no release contains the guest entry types, so no
existing log can hold a guest entry, and every node on any build applies
every existing log the same way. `member.join` is not changed.

### 6. The owner comes from the caller's key

The `guests-write` request has **no owner field**; strict decoding refuses
one. On its own socket skep-cluster sets the owner to its node's ID; when
a member passes the write to the leader (the peer operation
`guests-write`, member keys only), the leader sets the owner from the node
of the key that called, never from the body. The leader's handler decodes,
checks its term's barrier, and only then computes anything, as
`users-write` does. A removed or joining node refuses `guests-write` as it
refuses `users-write`.

### 7. B2 extended

**Amended (amendment 6).** A compromised `skep-api` (the API account on a
node) or a compromised member's skep-cluster can, through the inventory,
**reserve names up to the 10000 limit** (a denial of creates in the whole
cluster) and **add or remove entries of
its own node only**: every guest entry's owner is the caller's node, and
`guest.remove` of another node's guest is refused (`not_owner`). It cannot
change another node's guests in the inventory, and the inventory holds no
configuration, so it cannot change a guest anywhere. Root on a node, as B2
already says, can propose any entry as a voter; the inventory adds nothing
to that.

Nothing lets an operator release a reservation. A reservation is released
by its own node's reconciliation after 5 minutes when that node has no
guest of the name; the reservations of a node whose `skep-api` does not
run, or is compromised, stay. Because a member that owns a reservation
cannot be removed (section 5), such a member can only be removed from
step 8d-2 on, whose `--forget-guests` must cover reservations as well as
guests.

### 8. B9's limit, as built

**Amended (amendment 6): the limit is in `serve`, the one place access is
decided.** Every route in the table declares whether it is served without
quorum; a route that declares nothing is refused for everyone, and a test
fails if the table has one. While the node has no quorum (the user copy's
quorum, the login's), or for a degraded session even after quorum is
back, only the declared routes are served: every GET except the serial
console, the login and logout, the power actions of VMs and jails, and
task cancellation. Every other route answers `503 no_quorum` with
`details.outcome` `not_written` and `details.reason` `no_quorum` or
`degraded_session`, before its handler runs, audited under its user
(`request.no_quorum`). While the node has no quorum every answer to an
authenticated request carries `Skep-Quorum: none`. The member operations'
own degraded-session refusal of step 8c-2 is gone: the gate does it.
Power actions are open to every guest of the node: the agent has only its
own node's guests.

### 9. B7, the drain as built

**Amended (amendment 6).** The agent's internal API has one operation
table (`internalapi.Operations`), as skep-cluster's socket has; every
route is registered from it and one function checks the caller by the
kernel's peer UID before the handler runs. Every operation before 8d-1 is
open to root and the API account. The drain is three operations: `POST
/internal/v1/drain` (`{"reason":"upgrade"|"join"}`, **root only**) sets a
drain for 60 seconds or renews one of the same reason; another reason
while one is active is `409 drain_active`; `DELETE` (root only) clears it;
`GET` is open to both. The decision is the kernel's peer UID alone; no
header takes part. While a drain is active the engine refuses every new
task with `503 node_draining` (reason and expiry), answers an idempotent
replay as it does with a full queue, and leaves cancellation and reads
alone. It lives in the engine's memory, expires by its clock, and an
agent restart clears it. Setting, clearing and the first notice of an
expiry are each one agent audit entry; the health document has a
non-critical `drain` check. Maintenance mode (B7 source 2) is step 8f;
`skep-setup upgrade` and `skep-cluster join` start using the drain in
later steps. The agent's own scheduled tasks (discovery at start,
retention) are refused like any other while drained, and logged.

`GET /internal/v1/tasks/by-key/{key}` reads the task created with an
idempotency key; reconciliation uses it. It is not in the public API.

### 10. Mixed builds: upgrade every node while no node has a guest

A build before this step **stops at the first guest entry** (B5: stop,
never skip). **Reconciliation writes guest entries by itself**: the first
`skep-api` of this build on a node that has a guest adds it within a
minute, with no user action. So **every node of a cluster is upgraded to
this build while no node of the cluster has a guest**, and nothing is
created during the upgrade window. A single host upgraded from 0.1 with
guests is not affected (it is its own cluster: its reconciliation adds its
guests, and there is no older build to stall).

### 11. Fixes of the review

- F1: a reconciliation write that skep-cluster could not commit
  (`Uncommitted`) ends the round; a refusal is logged and the round goes on.
- F2: after a skipped round (no quorum yet, the inventory not readable, the
  node ID not known) the next comes after 5 seconds, until one round has
  run without being skipped; then the periods of section 3.
- F3: `guest.add` after a create or clone carries the name the agent reports
  for the guest it has just read; if it differs from the reserved name, the
  reservation of the requested name is released (best effort, logged).
- F4: an answer of skep-cluster to a guest write with an HTTP status of 500
  or above that is not a repeated code is `Uncommitted` with outcome
  `unknown`; only an answer below 500 is a refusal that wrote nothing.
- F5: an open serial console is closed at its periodic session check when
  the quorum gate would refuse to open it now (no quorum, or a degraded
  session): close code 4002 with a reason, one `request.no_quorum` entry.
  The gate and the console use one rule (`quorumRefusal`).
- F6: the drain's number of unfinished tasks is the set of tasks the engine
  accepted and has not brought to a terminal state, so a task between the
  queue and `running` is counted.
- F7: the API checks a new guest's name with the agents' rule
  (`models.ValidGuestName`) before it reserves it: `400 invalid_request`,
  nothing written or sent.

## Amendment 7 (2026-11-26, Accepted)

Written with the build of step 8d-2, from the fixed decisions D1 to D27
the review chat gave that run. **Status: Accepted 2026-11-26 (Andy) with
PR #118,** by approving the merge of the step 8d-2 PR. The facts it rests on are in
[0013-evidence/8d2-facts-20261126.md](0013-evidence/8d2-facts-20261126.md).
The passages it changes are marked "Amended (amendment 7)".

It closes two of the three limits amendment 6 section 1 left: **a host
that has guests can join**, and **a member that owns guests or name
reservations can be removed** with `--forget-guests`, which covers its
reservations as well as its guests. The third stays: **nothing lets an
operator release a reservation of a live member** (backlog).

### 1. B3 as built: a join with guests

- `skep-cluster join-request` no longer asks the agent about guests.
- `skep-cluster join`, in order: its checks of the admission and the
  host, unchanged; it reads the host's VMs and jails from the agent's list
  operations as root (every page of 200, by the agent's cursor; at most
  1000 guests), without a drain, to show them; the pending-import
  refusal; it prints the admission, the guests (counts and the first 20
  names of each kind) and the host's users, and confirms as before. Then
  it **sets the agent's drain** (reason `join`, actor
  `skep-cluster-join`), renews it every 20 seconds, waits for the agent's
  unfinished tasks to reach 0 (`-task-wait`, default 60 s), and **reads
  the list again: that list joins**. It stops the service, runs the stage
  with the list on its standard input (one JSON object, read strictly and
  bounded at 256 KiB; no guest name is ever on a command line), starts the
  service whatever the outcome, and **clears the drain as soon as the
  service has been started again**, before it prints the outcome and
  before it waits for the member entry (`-wait`); every earlier path that
  set it clears it too. A failed renewal before the service is stopped clears the
  drain and refuses; after that it is printed and the join goes on (no
  guest can be created through the API while the service is stopped, and
  reconciliation settles the rest once the node is a member). A command
  that is killed leaves a drain that expires by itself after 60 seconds.
  **Amended (amendment 7): B3's "the drain is released only when the join
  has ended either way" is not built:** the drain lasts from the
  confirmation until the service has been started again after the join
  call, because it is needed only until the call is made: from then on the
  service, back with `join.json`, refuses guest writes (`this node is
  joining`), a guest deleted on the host leaves the inventory by its
  reconciliation once it is a member, and a join that failed before step 1
  leaves the host its own one-node cluster. (Held until the command returns,
  the drain would last through `-wait`, which holds while this node has
  not yet applied its member entry, for example after a join call whose
  outcome is unknown while the members cannot be reached; for that long
  the agent would refuse every task, the start and stop of its guests
  included.)
- The stage checks the list again and records it in `join.json` with the
  file's first write, so every repeat of the join call (by the stage, or
  by the service in phase `unknown`) sends the same list with the same
  operation ID.
- The join call's body is `{op_id, guests}`, `guests` omitted when empty.
  The leader, after its barrier and the checks it made before, checks the
  two limits (section 2) and the apply rules b to f below against its own
  state machine, with the apply rule's text, then proposes **`member.join`
  version 2** with the list. Without guests it writes version 1, exactly
  as before: a cluster without guests writes the same log as before this
  step (a test compares main's log byte for byte).
- **Applying `member.join` version 2** (`{node_id, pin, at, guests:
  [{id, kind, name}]}`): every check of version 1, in the same order,
  then, each a refusal that is the same on every node: (a) 1 to 1000
  guests (`invalid`); (b) each a lower-case UUID, kind `vm` or
  `container`, a valid name (`invalid`); (c) no ID and no kind and name
  twice in the list (`invalid`); (d) no ID the inventory already has
  (`invalid`, naming the ID); (e) no kind and name a guest or reservation
  of the cluster holds (`name_taken`, naming the first such guest of the
  list and the holder's node, in `guest.reserve`'s words); (f) guests,
  reservations and the list stay within 10000 (`too_many_guests`). Then,
  with the member entry (state `joining`), every guest is added: owner
  the joining node, no key, no task ID, added at the entry's index and
  time. A version 1 entry with a `guests` field is malformed (the machine
  stops); a version 2 entry without guests is refused (a). **Amended
  (amendment 7): a refusal names the first conflicting guest of the
  joining host and the holder's node name, not the cluster's guest.** The
  pending key learns which node holds one of its names; nothing else of
  the inventory. An admitted host can repeat the join call for as long as
  its admission is valid, so with guessed names it can learn, one name per
  refused call, which of them are taken in the cluster and on which node;
  a call without a conflict joins it. This is the cost B3 accepted ("the
  only cluster data a pending key ever sees"), and its bound is the
  admission (30 minutes, withdrawn by any removal) and the operator's
  check of the host's pin.
- A name conflict refuses the join and puts the host's one-node state
  back (the join failed before step 1). The operator deletes one of the
  two guests (a guest cannot be renamed) and joins again with the same
  admission while it is valid.

### 2. The two limits of a join's guest list

At most **1000 guests**, and the JSON encoding of the guests array at
most **160 KiB**. Both are checked by the root command before anything
changes, by the stage, and by the leader before it proposes; the count is
checked again at apply. Why: the list travels in **one entry** and in
**one Skep RPC**. With 160 KiB of guests the `member.join` entry is at
most about 164 KB, within the 192 KiB users.import already uses for one
entry, and the join call, envelope included, about 164 KB, within the RPC
limit of 256 KiB (F6; a test builds the largest list and checks both).
1000 guests with the agents' names (at most 63 bytes) are about 137 KB;
the byte limit matters only for names the agents never make. A host with
more than 1000 guests cannot join in 0.2.

### 3. B13 as built: `remove --forget-guests`, with counts

- `skep-cluster remove --forget-guests [-forget-count N] NAME` (root, on
  a member) reads the status and the inventory (`guests-read`, open to
  root from this step), counts and shows what the member owns (at most 50
  guests and 20 reservations), says that the cluster forgets these
  entries, that the guests themselves are not touched and keep running on
  that host, and that after `leave --wipe` there the host lists them in
  its own inventory again; then the operator types the number of entries
  (guests plus reservations), or gives `-forget-count`. A wrong number
  changes nothing. A member that owns nothing is removed as a plain
  removal.
- The request carries `forget_guests` and the confirmed counts. **Only
  root's request**: on the socket the API account's `forget_guests` is
  `403 forbidden`, and the public API is not changed (a member that owns
  guests is `409 cluster_refused`, whose text names the root command).
- The leader, where it refused such a member before (before the status
  round and any hand-over), counts what the member owns in its own state
  machine. Without the flag and owning something: refused, naming the
  counts and the command. With counts that are not exactly the member's:
  refused, naming both, nothing written. With matching counts: **one
  `member.removing` version 2 `{node_id, guests, reservations}`**. A
  leader that hands over passes the request on unchanged and the new
  leader makes the same checks.
- **Applying `member.removing` version 2:** every check of version 1
  except "owns a guest or a reservation", which is replaced by: refused
  unless the node owns exactly `guests` guests and `reservations`
  reservations; refused as `invalid` when both are 0 (version 1 is the
  removal of a member that owns nothing). Version 1 is applied exactly as
  before.
- **Amended (amendment 7): counts in place of B13's list of guest
  entries.** A member may own up to 10000 entries; their IDs and names do
  not fit one entry (section 2). The counts make the operator's
  confirmation part of the entry, and apply refuses when the member owns
  anything else, so what is forgotten is what was shown. The names are in
  the audit already: each guest's `guest.add` or `member.join` record
  named it.
- B13's "no new guests on a node being removed" is built by amendment 6:
  a guest entry's owner must be in state `member`.

### 4. `member.removed`: the fifth change made in place (B5)

**Amended (amendment 7): `member.removed` (version 1) removes, after the
member entry, every guest and reservation whose owner is that node, and
sets the guests index to its own index when it removed any.** This is the
**fifth change to how an existing entry type is applied made in place**
(B5; the fourth was amendment 6 section 5). Why it is safe: an owner that
is not in state `member` can add nothing (amendment 6), so a `removing`
member owns something only after a `member.removing` version 2; a build
before this step **stops at that entry**, before it reaches the
`member.removed`. In every log without one, `member.removed` finds nothing
to remove and does what it did. No new state: the member entry, snapshot
format 6 and `membership.json` are unchanged; a snapshot taken between the
two entries holds the guests, and restored, the `member.removed` removes
the same ones (tested).

### 5. The cluster audit

A `member.join` version 2 record names its guests in a new field
`guests` (a list of `{id, kind, name}`); a `member.removing` version 2
record carries `guest_count` and `reservation_count`; a `member.removed`
record carries the same two fields with what it removed, when that is not
zero. Each field is omitted when empty, so every record of an earlier
build is written and verified as before (a test verifies main's segment
with this build and appends the new fields). A build before this step
cannot verify a record with a new field (its `verify` decodes strictly):
the same rule as every field added before.

### 6. Mixed builds

- A build before this step **stops at a version 2 entry** (B5: stop, never
  skip). So **every node is upgraded to this build before the first join
  with guests and before the first `--forget-guests`.**
- The join call: an 8d-1 member answers a body with `guests` as
  `invalid_request` (its strict decoding, F7), so a joining host with
  guests that reaches only 8d-1 members ends "unreached" and gets its
  one-node state back. An 8d-2 leader takes a body without `guests` as a
  host without guests.
- A removal passed on with the new fields to an 8d-1 leader is
  `invalid_request`, nothing written.
- A build before this step cannot read a `join.json` that holds guests:
  only a downgrade in the middle of a join meets that.

### 7. What a joining node cannot do (D18)

Nothing new is built for the time a node is in state `joining`. Its API
has no quorum (reads and power actions only); its guest writes are
refused (`this node is joining`); its own guests cannot be renamed or
added to in the inventory. A guest deleted on it meanwhile is removed
from the inventory by its reconciliation once it is a member. A joining
member that brought guests is removed with `--forget-guests`, then `join
--abandon` on it puts its one-node cluster back.

### 8. B2

**Amended (amendment 7):** unchanged, but for one sentence: root on a
member can make the cluster forget another member's guests by removing it
(`--forget-guests`), which changes nothing on that member's host: its
guests keep running and its agent still has them.

### 9. Not built (backlog)

An operator's way to release a name reservation of a live member;
renaming a guest; `--forget-guests` in the public API.

The agent's drain clear (`DELETE /internal/v1/drain`) removes a drain of
any reason; the join clears only a drain it believes is its own, but
after a lost answer it cannot know. Step 8f, which adds the upgrade
drain, makes the clear name the reason it clears (backlog).
**Amended (amendment 11):** done in step 8f-1.

## Amendment 8 (2026-11-26, Accepted)

Written with the build of step 8e-1, from the fixed decisions D1 to D46
of that run. **Status: Accepted 2026-11-27 (Andy) with
PR #119,** by approving the merge of the step 8e-1 PR. The facts it rests on are in
[0013-evidence/8e1-facts-20261126.md](0013-evidence/8e1-facts-20261126.md).
The passages it changes are marked "Amended (amendment 8)".

### 1. Andy's eight decisions of 2026-11-26, and what each changes

| # | Decision | Changes |
|---|---|---|
| 1 | Step 8e is built as 8e-1 and 8e-2 | B12: 8e-1 is the API node key and pin, the node listener on 8445, the signed envelope and the first forwarded routes; 8e-2 forwards updates, deletes, snapshots, clones and consoles, `?node=` on every route, creates on another node and `skep-cluster key rotate --api` |
| 2 | The API pin reaches the membership by an entry the node registers itself after it is a member, not by a new join-request or admission format | B1: `join-request` and `listen` do not read or carry the API pin; the join request, the admission and the join call's messages are unchanged |
| 3 | No new setting: the node listener binds the cluster's listen address, port 8445, as `skep-cluster` reports it | B1, B8: `node_listen_address` in `api.json` is not built; `skep-cluster listen` and `join-request` write nothing new |
| 4 | A route that names one existing guest by ID is routed to the guest's owner; node-wide routes are served by the node the client talks to unless the request names another node; login, users, cluster and audit routes are never forwarded; lists are not merged | B8: the route table declares a scope per route (`local`, `guest`, `node`) |
| 5 | Another node is named with the query parameter `node` (a node name or ID); B8's "a task lookup by ID alone asks each member" is not built | B8, Tasks |
| 6 | The public code for a receiver that is behind is `503 node_behind` | B8 (the epoch comparison) |
| 7 | The origin applies its own quorum gate as for a local request, and the receiver applies its own again | B8 point 4 |
| 8 | No change to the web interface | B12's "one view in the interface" moves to a later step |

### 2. `member.api_key` and the guard

A new entry type, `member.api_key` version 1, data `{node_id, api_pin,
at}`. Applying it is refused when the node is not a member
(`not_found`), not in state `member`, when the pin is not a pin, or when
it is the node pin, next pin or API pin of another member, this member's
own node or next pin, or a pending entry's pin (`invalid`). The pin the
member already has is a success that changes nothing. Otherwise it sets
the member's API pin, replacing an earlier one; it is a membership change
(`membership.json` first, then the hook). It is allowed while a member
rotates its key and while an admission is pending. No other entry sets an
API pin. The snapshot is format 7 once a member has one; `membership.json`
keeps its format numbers and refuses an API pin that occurs twice or
equals a node pin. The cluster audit records it with the node's ID, name
and the pin in `api_pin`.

`skep-api` sends it through the socket operation `api-key` (the API
account only); the node is always the socket's node, and a member passes
it to the leader as the peer operation `api-key`, where the node is the
calling key's. **The guard:** before writing, the leader asks every other
member entry, whatever its state, the new peer operation `supports` for
`member.api_key` version 1, in parallel, 5 s each, and goes on only when
every one answered true in this call; otherwise it answers `unavailable`
naming the first that did not, and nothing is written. **Reason:**
registration is automatic, and a build before this step stops its state
machine at this entry type (ADR 0013 B5's backstop). Without the guard,
the first upgraded node would stop every node not yet upgraded. **Its
cost:** while any member is down or does not answer `supports`, no API
pin can be registered or replaced, and the guard stays until the feature
level of step 8g replaces it. **Amended (amendment 13):** the guard is
removed; the cluster's feature level allows the entry (`MayWrite`), and
quorum alone writes it.

### 3. The usable-peer rule, and it fails closed

One rule says which peer may be forwarded to and accepted from: state
`member`, a non-empty API pin, a server in the latest Raft configuration,
and not this node (`peerapi.Usable`). `skep-api` keeps the last answer of
the socket operation `peers-read` (a long poll on the membership index)
and its time: an answer older than 15 s, a read that failed, or no answer
yet means no usable peer. Nothing is then forwarded and the node listener
accepts nobody. A node that is joining, removed, stalled or not current
(its accepted keys do not come from an up-to-date state machine) answers
no peers.

**A receiver without a leader still accepts the peers its state machine
holds** (a committed prefix of the log). This extends amendment 1's
stated risk (section 6) to forwarding: a member that was down while a
node was removed still accepts that node's API key until it has caught
up.

### 4. The envelope and the receiver's order of checks

Every forwarded request carries `Skep-Envelope: v1.<payload>.<signature>`
(at most 4096 bytes): the payload is the unpadded base64url of a JSON
object, the signature an ECDSA P-256 SHA-256 signature (ASN.1) by the
origin's API node key over `skep-forward-v1.` and the payload text. Its
fields, all required: `v`, `cluster_id`, `origin`, `origin_key` (the
origin's SubjectPublicKeyInfo), `target`, `user_id`, `epoch`,
`request_id`, `idempotency_key`, `source_ip`, `method`, `path` (with the
query string), `body_sha256`, `issued_at` and `expires_at` (30 s later,
Unix milliseconds, the origin's clock), `nonce`. Besides it the origin
sends only `Content-Type`, `Idempotency-Key` and `X-Request-ID`; never
the client's `Cookie`, `Authorization` or `Origin`.

The receiver checks, in this order, and nothing reaches a handler or the
agent before all have passed: (a) the connection's key is still a usable
peer's API pin (`not_member`); (b) the envelope's form, version and
strict decoding (`version`, `bad_envelope`); (c) `origin_key` is the
connection's key, the signature verifies with it, `origin` is that key's
node and `cluster_id` this cluster (`bad_envelope`); then every field's
shape (`bad_envelope`, audited since the signature verified):
`cluster_id`, `origin`, `target` and `user_id` a lower-case UUID,
`request_id` of the request ID rule (`[A-Za-z0-9._-]{1,64}`),
`idempotency_key` empty or of the agent's rule (`[A-Za-z0-9._:-]{1,128}`),
`source_ip` empty or one IP address without a zone, `method` `GET`,
`HEAD`, `POST`, `PUT` or `DELETE`, `path` starting with `/api/v1/` and at
most 2048 bytes, `body_sha256` 64 and `nonce` 32 lower-case hex digits,
`issued_at` and `expires_at` above 0 (these values reach the access
audit, the log and the agent caller; the origin builds no other, and
answers `400 invalid_request` for a client's malformed `Idempotency-Key`
before sending); (d) the target is
this node (`wrong_target`); (e) the method, the path with its query, the
body's hash and the idempotency key are the request's own
(`bad_envelope`); then time and replay by the receiver's clock (`clock`,
`before_start`, `replay`, `busy`: the cache holds at most 100000 pairs);
then the user in its own read copy: unknown (`user_unknown`), the
envelope's epoch higher (`behind`), lower, or equal and disabled
(`stale_origin`). Then the same path as a local request: the route's
permissions with this node's role, this node's quorum gate, the handler;
the agent records the origin node and the envelope in its "requested"
audit entry. Nothing in the envelope is used before the signature has
verified but its version and the bounded, strict decoding.

### 5. What the origin answers (D35)

| The receiver's outcome | The origin answers |
|---|---|
| Nothing was sent (dial, handshake, or the receiver refused this node's key, seen at the first read in TLS 1.3, facts F8) | one more attempt after 500 ms, then `503 node_unreachable`, outcome `not_written` |
| Sent, no complete answer | `503 node_unreachable`, outcome `unknown`; never repeated |
| `behind`, `user_unknown` | repeated with a new envelope every 500 ms for up to 5 s, then `503 node_behind` |
| `before_start` | repeated the same way, then `503 node_unreachable` ("has just restarted") |
| `stale_origin` | `401 unauthenticated` |
| `clock` | `503 node_clock_skew` (also before sending, when the peer's known offset less its uncertainty is above 15 s) |
| `version`, `no_route` | `503 node_version_mismatch` |
| any other refusal | `503 node_unreachable`, the code in `details.reason` |
| A handler's answer | passed through: status, `Content-Type`, `Location`, `Retry-After`, body, plus `Skep-Node` |

### 6. Keep-alives are off

Both sides turn keep-alives off: every forwarded request is a new TLS 1.3
handshake, checked against the membership as it is then. A connection
kept open would outlive a removal or an API key replaced in between; a
handshake per request costs a few milliseconds on the management network.

### 7. B2 extended

**Amended (amendment 8):** a compromised `skep-api` can ask every other
node to act as any user: it signs the envelope itself, and the receiver
checks that the user exists in its own copy, is enabled and has the
permission there, not that the user asked. It can replace its own node's
API pin (the node of an `api-key` request is always the socket's or the
calling key's) and no other node's.

### 8. Mixed builds

**Amended (amendment 13):** the guard is removed; see amendment 13, section 6, for mixed builds.
The guard keeps a member of an earlier build from meeting
`member.api_key`: registration waits, and the node's health check
`node_forwarding` says why, until every member is upgraded. A receiver
refuses an envelope version or a route it does not serve (`version`,
`no_route`); both reach the user as `503 node_version_mismatch`.
Differences of fields between builds are not detected (backlog, step
8g).

### 9. Not built (step 8e-2 or later)

Forwarding of update, delete, snapshot, clone and console routes; `?node=`
on any route but the two task routes; a create on another node;
`skep-cluster key rotate --api`; B8's task lookup by ID alone that asks
every member; the interface's view of forwarding.

## Amendment 9 (2026-11-30, Accepted)

Written with the build of step 8e-2a, from the fixed decisions D1 to D24
of that run. **Status: Accepted 2026-11-30 (Andy) with
PR #120,** by approving the merge of the step 8e-2a PR. The facts it rests on are in
[0013-evidence/8e2a-facts-20261130.md](0013-evidence/8e2a-facts-20261130.md).
The passages it changes are marked "Amended (amendment 9)".

### 1. Andy's seven decisions of 2026-11-30

| # | Decision | Changes | Built in |
|---|---|---|---|
| 1 | Step 8e-2 is built as 8e-2a (everything that is one request and one answer) and 8e-2b (the serial console stream, `skep-cluster key rotate --api`, `leave --wipe` replacing the API node key) | B12 | 8e-2a, 8e-2b |
| 2 | A create on another node is handed over whole: the receiver reserves the name and owns the guest, the origin writes nothing to the inventory | B8, "What the inventory is for" | 8e-2a |
| 3 | The `node` query parameter is accepted on every route of scope node, and `GET /nodes/{id}/hardware` goes by the ID in its path | B8, "Tasks" | 8e-2a |
| 4 | `skepctl` gets `--node`; its jail commands are a separate run | B12 | 8e-2a |
| 5 | The API node key is replaced in one step, with no second pin and no abort | B1 (`key rotate --api`) | 8e-2b, not built |
| 6 | `leave --wipe` also replaces the API node key | B1 | 8e-2b, not built |
| 7 | A forwarded console follows the local console's one-minute rule on both nodes, with close code 4003 for a connection between the nodes that ended | B8, "Console streams" | 8e-2b, not built |

Still as decided on 2026-11-26 (amendment 8): lists are not merged;
login, users, roles, audit and cluster routes are never forwarded; the
origin applies its own quorum gate and the receiver its own again; the
web interface does not change.

### 2. The routes

Forwarded from this step, besides the six of step 8e-1:

- **By the guest's owner** (scope `guest`): for a VM, `PUT` and `DELETE`,
  the snapshots' list, create, get, delete and rollback, and the clone
  (eight routes); for a jail the same eight and the console log (nine).
  Routed exactly as step 8e-1's: after authentication, the origin check,
  the permissions and the quorum gate on the origin.
- **By the `node` parameter** (scope `node`): `GET /system`, `GET
  /tasks`, `GET` and `POST /vms`, `GET` and `POST /containers`, `GET
  /storage/pools`, `/storage/datasets` and `/storage/media`, `GET
  /metrics`, `GET /storage/template-sources`, `GET` and `POST
  /storage/templates`, `GET` and `DELETE /storage/templates/{id}`
  (fifteen).
- **By the ID in the path** (scope `node path`): `GET
  /nodes/{id}/hardware`. A node ID, never a name, and no `node`
  parameter. This node's ID is served here; a member's is forwarded
  (`503 node_unreachable` when it is not usable); any other node ID
  without a current peer list is `503 node_unreachable`; everything else
  goes to the local handler (404, or 400 for a value that is no ID).

Not forwarded: the VM serial console (8e-2b) and the routes of scope
`local`. A `node` parameter on a guest's route, a local route or the
hardware route is `400`. The rules of the parameter are amendment 8's
(with its fix F1), with one rule before them (review fix F1 of this step):
the origin parses the raw query once and strictly. **A query string that
cannot be parsed, or a `node` parameter given more than once, is `400
invalid_request` on every route**, local ones included, before any other
rule about the node and before anything is sent; nothing of it is echoed.
Go's `URL.Query` drops a pair it cannot parse, so a request that named a
node in one (`?node=%zz`, `?limit=1;node=star`) was served here.

### 3. A create on another node

The origin reads the body of `POST /vms?node=` and `POST
/containers?node=` only to bound, hash and send it. The receiver runs its
local create: it reserves the name and adds the guest through its own
socket. **Amendment 6's rule is therefore unchanged:** a guest entry's
owner comes from the caller's key (the socket's node, or the calling key's
node when a member passes the write to the leader), never from a body.

### 4. The receiver's check of the node parameter

Next to the target check, after the signature has verified: a `node`
parameter in the request's query has exactly one value, and that value is
this node's ID or name; otherwise `wrong_target`, audited as
`forward.refused`. The query is parsed there as strictly as at the origin
(review fix F2): one that cannot be parsed is `bad_envelope`, audited the
same way. Nothing else in the checks or in the envelope changed.

### 5. Time limits

A forward, repeats included, ends within 30 s for `GET` and `HEAD` (as
before) and 50 s for every other method, below both listeners' 60 s write
timeouts. A create's worst case (two inventory writes and two agent calls)
is longer than that, as it is longer than the user listener's 60 s for a
local create; the origin then answers `503 node_unreachable`, outcome
`unknown`, and the receiver goes on and settles the inventory.

### 6. B2 extended

**Amended (amendment 9):** a compromised `skep-api` can now ask every
other node to create, change and delete guests and snapshots and to build
and delete templates, as any user who has the permission there, not only
to read and to run power actions. The receiver authorizes with its own
role table, so roles must stay the same on every node. A permission that
depends on the body (`vm:delete` for an update that removes disks) is
checked by the receiver alone.

### 7. Mixed builds

No entry type, socket or peer operation, message or envelope field is
added. A receiver on a step 8e-1 build answers `no_route` for a route it
does not forward, which reaches the user as `503 node_version_mismatch`
until that node is upgraded.

### 8. The agent

A template submission now carries the origin node and the envelope, as
the VM and jail submissions and the cancellations did: every "requested"
audit entry of a forwarded request stores both, accepted or refused. No
schema change, no new header; the agent verifies nothing.

### 9. Known, and left as it is

- While `skep-cluster` does not answer on a node, a read or a power action
  there for another node's guest is the local `404`.
- For a moment after a create through another node, a read of the new
  guest through a third node can be `404`, until that node has applied
  the entry. In the lab the first read was 200 in 8 ms through the leader
  ([results](../../tests/integration/cluster/results/8e2a-d63dc65-20261130.md));
  through a follower it was 404 (7 ms), and the next one, 108 ms after the
  create's answer, was 200 (118 ms)
  ([fix run](../../tests/integration/cluster/results/8e2afix-9dc6487-20261130.md)).
- For some seconds after `skep-cluster` starts on a node, or after it has
  a leader again, its `skep-api` still refuses forwarded requests (no
  current peer list) or writes (no quorum seen yet): 13.0 s and 2 s in
  the lab. Of the 13.0 s, 7 s passed until the leader reached the
  restarted node and its log was applied again, and 5 s in a long poll
  that began just before; the second part is gone (review fix F4). In the
  fix run the log was applied again 10 s after the start, and the request
  sent at 10.0 s was the first 200 (answered at 10.5 s); three voters with
  health ok were seen at 11.3 s. How long the log takes is Raft's.
- A submission for a guest or template the agent does not have (a bare
  `404`) writes no agent audit entry, forwarded or not.
- `skepctl` gives up on a request after 30 s; a forwarded write may
  answer up to 20 s later.

### 10. Not built (step 8e-2b or later)

Forwarding of the VM serial console; `skep-cluster key rotate --api`;
`leave --wipe` replacing the API node key; `skepctl`'s jail commands; the
web interface's view of forwarding; B8's task lookup by ID alone that asks
every member.

## Amendment 10 (2026-12-01, Accepted)

Written with the build of step 8e-2b, from the fixed decisions D1 to D27
of that run. **Status: Accepted 2026-12-01 (Andy) with PR #122,**
by approving the merge of the step 8e-2b PR. The facts it rests on are in
[0013-evidence/8e2b-facts-20261201.md](0013-evidence/8e2b-facts-20261201.md).
The passages it changes are marked "Amended (amendment 10)".

No entry type or version, socket or peer operation, message between the
`skep-cluster` nodes, envelope field or check of a request is added or
changed, and no public route, permission or HTTP error code.

### 1. Andy's decisions 5 to 7 of 2026-11-30, as built

| # | Decision | Changes |
|---|---|---|
| 5 | The API node key is replaced in one step, with no second pin and no abort. For a second or two forwarded requests to or from that node answer `node_unreachable`, nothing written, and open consoles through it close. It needs every member up (the guard of `member.api_key`) | B1: "the new pin added, then the old one removed, through the log, as for the node key" becomes one replacement; amendment 9's B1 mark |
| 6 | `leave --wipe` also replaces the API node key | B1 (`leave --wipe`): the key is deleted, and a new one is made when the host gets a listen address again |
| 7 | A forwarded console follows the local console's one-minute rule on both nodes; close code 4003 for a connection between the nodes that ended | B8, "Console streams": both nodes check at every tick instead of acting at the moment an epoch rises |

### 2. The stream: how it opens

`GET /vms/{id}/console/serial` is routed by the guest's owner as every
guest route is, after authentication, the origin check, `vm:console` and
the quorum gate on the origin. For another node's VM the origin opens a
new connection to the owner's node listener (TLS 1.3, HTTP/1.1, pinned on
both sides) and makes a WebSocket handshake for the same path with a new
envelope and the request ID; no cookie, Authorization, Origin header or
subprotocol is sent. The receiver makes every check of a forwarded
request, then the permission with its own role table, its quorum gate and
D10's limits, asks its agent, and only then answers 101. Only after that
101 does the origin accept the client's WebSocket, with `Skep-Node`. A
refusal before it is an ordinary answer: the receiver's own (409, 403,
503) passed through whole, or one of the four `node_*` codes. The opening
ends within 30 s.

**The envelope covers the opening only.** What follows is bytes on a
connection whose two ends are pinned keys. That is why each node checks
for itself, below, as long as the stream is open, and why a captured
envelope opens nothing: its nonce was used, and a connection needs the
origin's key.

### 3. What each node checks at every tick, in this order

| | The origin | The receiver |
|---|---|---|
| 1 | the session (not counted as use): ended is 4001 | the stream's client key is still the API pin of the envelope's origin, a usable peer: otherwise 4003 |
| 2 | its quorum gate, as if the console were opened now: 4002, audited `request.no_quorum` | the user in its own copy: gone, disabled or another credential epoch is 4001; a copy that cannot be read is 4002 |
| 3 | the peers copy is fresh and the receiver is a usable peer with the pin the stream was verified against: otherwise 4003 | the user's role there still allows `vm:console`: otherwise 4001 |
| 4 | a ping answered within 10 s: otherwise 4003 | its quorum gate: 4002, audited with the origin node |
| 5 | | a ping answered within 10 s: otherwise the stream is closed |

The tick is the local console's (one minute). A stream also ends at once
when the node listener that accepted it closes, when either `skep-api`
stops, and when either node replaces or loses its API node key. Nothing
is copied any more once a node has decided to end a stream, while the
close handshakes run.

### 4. The close codes and the limits

| Code | A client of a forwarded console sees it when |
|---|---|
| 4001 | the session ended on the origin, or the user is gone, disabled, has new credentials or no `vm:console` on the owner |
| 4002 | either node has no quorum, the session is degraded, or the owner cannot read its copy of the users |
| 4003 (new) | the connection between the nodes ended: a check of the keys, a ping, a listener or `skep-api` that stopped, a replaced key, or any end without one of the other codes |
| 1000 | the console closed on the owner, or the client closed it |

A reason from the other node is cut to 120 bytes of printable ASCII. A
receiver holds at most **8 streams of one origin and 64 in all**; over
either it refuses with the forwarding code `busy` before its agent is
asked (`503 node_unreachable`, reason `busy`). The agent's limit of 4
clients per console is unchanged. Both access audits have the attach and
the detach (with `ended_by` and the close code), and the agent's entries
of the console carry the origin node and the envelope.

### 5. B2 extended

**Amended (amendment 10):** a compromised `skep-api` can open the serial
console of any VM on another node as any user who has `vm:console` there,
and read and type on it for as long as that user stays enabled with the
same credentials and the role, and its node stays a member with the same
API key. It cannot hold more than 8 at a time per receiver. The owner's
audits name the origin node.

### 6. Replacing the API node key

1. `skep-cluster key rotate --api` (root) refuses on a node that is
   joining, removed or not in state `member`, or without a listen
   address. It runs `/usr/local/sbin/skep-api nodekey rotate` as the API
   account: root never opens the API's state directory.
2. That command writes `node.key.next` (exclusive create, `0600`, the file
   and the directory synced), prints both pins and records it in the
   access audit. A second one is refused while a valid key waits: that is
   never replaced. A `node.key.next` that is **no usable key** (what a host
   that lost power during the write keeps) is replaced: a regular file, at
   most 64 KiB, that the command reads in full, that was last modified more
   than 60 s ago, and that still gives no pin. The requested audit entry
   carries `replaced_unfinished_next`, the file is removed, the directory
   synced, and the command goes on (Andy, 2026-12-01). Anything else in its
   place (not a regular file, unreadable, larger, modified within the last
   minute or in the future) is refused and nothing is changed. Two of these
   commands at once are serialized by a lock on the directory.
3. The running `skep-api` registers the next key's pin through `api-key`,
   at most once every 10 s, and no longer the current one's. The leader's
   guard holds it back until every other member answers (**amended
   (amendment 13):** no longer; quorum alone writes it). The node goes on
   with its current key and the health check `node_forwarding` says what
   it waits for.
4. Once its own member entry carries the next pin, it renames
   `node.key.next` to `node.key` and syncs the directory, and only then
   loads the key (a certificate is issued), checks it against the
   registered pin and adopts it in place. Every stream of the node ends
   (4003); `nodekey.switched` is in the access audit and the pin's change
   in every member's cluster audit (`member.api_key`).
5. The command ends with 0 when the status shows the new pin and
   `skep-api nodekey status` the new key and no next; with 3 when its wait
   ended first (it finishes by itself).

**There is no abort, and the service never deletes `node.key.next`**, not
even an unfinished one: only the commands `nodekey rotate` (item 2) and
`nodekey remove` (section 7) do.

| Stopped | What the next start finds | What it does |
|---|---|---|
| during the write of `node.key.next` | a file that is no key | reports it in health and goes on with the current key; the next `nodekey rotate` after a minute replaces it |
| after `node.key.next` | both files, the old pin registered | registers the next pin, then switches |
| after the registration | both files, the next pin registered | switches |
| after the rename, before its sync, the rename kept | `node.key` is the registered key | syncs the directory, issues a certificate, uses it |
| after the rename, before its sync, the rename lost | both files, the next pin registered | switches |
| after the adoption | the new key | nothing |

A failed sync or certificate without a crash is tried again at the next
step; until then the old key stays in memory (no member accepts it any
more) and is never registered again. After a crash between the rename and
the audit entry there is no `nodekey.switched`; the `nodekey.rotate`
entries and the cluster audit have both pins.

**The key in memory is used only while `node.key` on disk is that key**
(checked at every step): when the file is gone the key is forgotten, the
listener closed, and with a listen address a new key made; when another
key is there, forwarding is off with a health error until `skep-api` is
restarted, and nothing is deleted.

**A stolen API key.** Unlike a node key rotation (amendment 1), this does
answer one: the entry replaces the pin, so the old key is refused at once
by every member that has applied it. The exception is a member that was
down or cut off at the time; since the guard needs every member's answer
just before the write, that can only be one that stopped right after it.
The rule stays amendments 1's and 8's: a member that was down during the
change must be wiped before it returns. A `skep-api` that is still
compromised has the new key too; replacing it is worth nothing before the
host is clean.

**Cost:** the guard (every member up; **amended (amendment 13):** no
longer, quorum is enough), a second or two of refused
forwards to and from that node while the members apply the entry and the
node switches, and its open streams.

### 7. `leave --wipe`

After the listen address has left `cluster.json` and before the stage
`wipe-finish`, the command runs `skep-api nodekey remove` as the API
account: `node.key.next`, `node.key` and `node.crt` are deleted, the
directory synced, the removal recorded in the access audit; nothing to
delete is success. It is repeated on every run, a resumed one included;
when it fails the wipe stops there, the service left stopped. The running
`skep-api` forgets the key (section 6), so a host that is wiped and at
once asks to join registers a new pin, never the old one.

### 8. Mixed builds

A receiver on a step 8e-2a build answers `no_route` for the console:
`503 node_version_mismatch` until it is upgraded. A `skep-cluster` of this
step with an older `skep-api` on the same host: `key rotate --api` is
refused and `leave --wipe` stops at its new step. The older program knows
no `nodekey` command: it hands the word to its server's flag check, which
ends it at once with `unexpected argument "nodekey"` and exit 1, before
any configuration, file or port is opened; no server is started (run with
a build of `c832a0f`, 2026-12-01). `skep-setup upgrade` replaces both
together.

### 9. Not built

The web interface's view of forwarding and of 4002 and 4003 (it shows
them as any other close); `skepctl`'s jail commands and a console in
`skepctl`; B8's task lookup by ID alone that asks every member; an abort
or a second pin for the API node key.

## Amendment 11 (2026-12-01, Accepted)

Written with the build of step 8f-1, from the fixed decisions D1 to D25 of
that run. **Status: Accepted 2026-12-01 (Andy, with the merge of PR #123).**
The facts it rests on are in
[0013-evidence/8f1-facts-20261201.md](0013-evidence/8f1-facts-20261201.md).
The passages it changes are marked "Amended (amendment 11)". ADR 0012 has
an amendment of the same date for the upgrade's new order.

No entry type or version, peer operation, or message between the
`skep-cluster` nodes is added or changed, and no public route, permission
or HTTP error code. One socket operation is added (`backup`, root only)
and one local event of the cluster audit (`backup.taken`).

### 1. Andy's decisions of 2026-12-01

| # | Decision |
|---|---|
| 1 | Step 8f is built as 8f-1 (the upgrade drain, the cluster-store backup, the drain clear that names its reason) and 8f-2 (maintenance mode) |
| 2 | The upgrade drains the agent instead of stopping `skep_api` first. Today's API stop stays as the fallback for an agent without the drain operation (0.1) |
| 3 | The backup: a root-only command, whose running service hands a snapshot of its applied state to root over its socket. The upgrade backs up three things into one directory with one `-keep`; a failed cluster backup stops the upgrade before anything is restarted, as a failed database backup does. The copy holds every password hash and no private key. In the first upgrade onto 8f, where the running service is an older build, the copy is taken right after `skep_cluster` restarts as the new build and before `skep_api` starts. With the service stopped the command works only on a node alone in its cluster. Restore is step 8g |
| 4 | Maintenance mode is built in 8f-2, not here, with these rules: set and cleared by an administrator through the API and `skepctl` with `cluster:manage`; setting and clearing need quorum; the agent persists it in `agent.db`; it allows `vm.stop`, `vm.force_stop`, `container.stop`, reads and cancellation, and everything else is `503 node_draining` with the reason `maintenance`; a guard like `member.api_key`'s until every member runs a build that has it; no local root override in 0.2; no web page in 8f-2 |

### 2. B7 as built: the upgrade's drain

**The clear names its reason.** `DELETE /internal/v1/drain?reason=upgrade|join`
(root only): exactly that one query parameter, anything else is `400
invalid_request`. A drain of that reason is cleared and audited; one of
another reason is `409 drain_active` with its reason and expiry, and
stays; without a drain it answers 200 and writes nothing.
`skep-cluster join` sends `reason=join`.

**Which path.** After every refusal it makes before anything changes,
`skep-setup upgrade` reads the drain. No drain active: the drain path. A
drain of any reason active: refused (another upgrade or a join is running
on this host). Any other outcome, a 404 from an older agent among them:
the API-stop path, after one line that says why.

**The drain path before the agent's stop.** The drain (`upgrade`, 60 s) is
set and renewed every 20 s; the unfinished tasks are read from its status
every second for up to `-wait`; the three backups are made; `skep_api`
keeps running and answers reads. A task that remains without `--force`, a
failed backup, a failed renewal, a drain that is gone or another
command's, Ctrl-C and SIGTERM all end the same way: the drain is cleared
if it is still the upgrade's (the clear does not depend on the cancelled
context, 10 s), nothing was restarted, exit 3. A renewal under way is never
cancelled, so none can set the drain again after the clear. A killed
`skep-setup` leaves a drain that expires by itself within 60 s.

**From the agent's stop on** the order is today's, with `skep_api`
restarted at the end instead of started: stop `skep_agent` (the drain ends
with the process; nothing clears it before, so no task can slip in), start
and verify it; init and the enable line where needed; restart
`skep_cluster` and wait for its leader; the postponed backup; stop, start
and verify `skep_api`; the agent's socket and health; the import. Where
the API-stop path starts `skep_api` again after a failure, the drain path
restarts it, because it was never stopped and must run the new build. Exit
codes are unchanged.

### 3. B6 as built: the backup

**The operation** `GET /cluster/v1/backup`, root only, no query, its own
limit of 60 s. `409 removed`, `409 joining`, `409 stalled` (with the
index); a state over 48 MiB is `500 too_large`, never cut (the largest
state under the limits measured 10.0 MiB, 34.6 MiB at the bound the rules
allow). Right after a start the state machine has not replayed the stored
log (found on the lab: a leader was known and the copy was empty), so the
operation first waits, at most 30 s, until the machine has applied every
entry the node had stored when the call came. A machine that has then
applied nothing is an error; otherwise the copy is as of its applied
index, which is in the document. A node without quorum that restarted from
a Raft snapshot therefore answers the snapshot's state, after the wait,
with a warning in its log and a warning line from the command; Andy decided
on 2026-12-01 not to refuse it. It answers one JSON document: `format` 1, `cluster_id`, `node_id`,
`node_name`, `build`, `applied_index`, `taken_at`, `state_format`, `state`
(base64 of the state machine's snapshot) and `state_sha256`. It writes
nothing in `state/`: no Raft snapshot, no compaction. The local event
`backup.taken` (applied index, SHA-256) is written once the answer is
built; a failed write is logged and blocks nothing.

**The command** `skep-cluster db backup [-dir DIR] [-keep N] [-offline]`,
root only. It decodes the answer strictly and checks the format, the IDs,
the SHA-256, that a new state machine restores the state, and that the
restored state has the document's cluster ID, index and format; then it
writes `cluster-store.json` (`0600`, from the checked document, never over
an existing file) and its `.sha256` under `/var/db/skep/backup`, with the
marker and the pruning of the other two commands
(`internal/dbbackup/backupdir`). (Amended (amendment 14, section 6, A2):
`skep-cluster db backup` prunes only when `-keep N` is given.) Exit codes: 0 written; 1 a refusal or a
failure; 3 the running service cannot hand out a backup now (an older
build, or a stopped state machine); 4 the socket does not answer and
`-offline` was not given. Like every root command it ends with the check
for root-owned files, which lists the data directory; it opens nothing
there.

**`-offline`** is refused while the socket answers. Otherwise the stage,
as the `skep-cluster` account, refuses unless `state/` exists, `wipe.json`,
`join.json`, `rotate.json` and `state/removed.json` are absent, and the
store's Raft configuration is this node alone (then every stored entry is
committed). It reads `raft.db` read-only and prints the document; root
reads at most 64 MiB of it. The library's snapshot store still makes and
removes its test file in `snapshots/`.

**What the copy holds:** every user with its password hash, the members
with their pins and API pins, pending admissions, guests and reservations,
operation IDs and indexes. No private key, no TLS key, no audit.

**The upgrade** takes the copy with the two databases, by the command's
exit code alone. Exit 3, or an initialised `skep_cluster` that does not
run: postponed until right after `skep_cluster` restarts as the new build,
before `skep_api`. A postponed backup that fails does not stop the
remaining steps; the upgrade ends incomplete (exit 4). A host without a
cluster has nothing to back up, and nothing is taken later.

**Restore** is step 8g. Nothing reads the file in this step.

### 4. B2 extended

Root on any member can take a copy that holds every password hash. Root
could already read the store's files there, so this gives it nothing new.
The `skep` account cannot: the operation and the command are root's alone.

### 5. Mixed builds

The first upgrade onto step 8f-1 postpones the backup: the running
`skep-cluster` answers 404. `audit verify` of a build without
`backup.taken` accepts a chain that holds it (it checks no record's kind).
A `skep-cluster join` of an older build against an agent of this step gets
`400` for its clear without a reason: its drain then expires within 60 s;
one package holds both, so that is only a host whose services are not all
restarted.

### 6. Reservations of refused creates (D19)

A create or clone that the agent refuses with `503 node_draining`,
`queue_full` or `shutting_down` releases its name reservation. It already
did before this step (`internal/api/guests.go`); the step adds tests.

### 7. Not built

Maintenance mode (8f-2); restore (8g); a copy of the cluster audit; the
name of who set a drain in the refusal's details.

## Amendment 12 (2026-12-01, Accepted)

Written with the build of step 8f-2, from the fixed decisions D1 to D30 of
that run. **Status: Accepted 2026-12-02 (Andy, with the merge of PR #124).**
The facts it rests on are in
[0013-evidence/8f2-facts-20261201.md](0013-evidence/8f2-facts-20261201.md).
The passages it changes are marked "Amended (amendment 12)".

Added: one entry type (`member.maintenance` version 1), one peer operation
(`maintenance`), one socket operation (`maintenance`, the API account only),
two public routes, two agent operations, one agent migration (`0006`).
No existing entry type changes, no new permission, no new HTTP error code,
and nothing in the join request, the admission, the join call's messages or
`membership.json`.

### 1. Andy's decisions of 2026-12-01

| # | Decision |
|---|---|
| – | Amendment 11, section 1, row 4: set and cleared by an administrator through the API and `skepctl` with `cluster:manage`; setting and clearing need quorum; the agent persists it in `agent.db`; it allows `vm.stop`, `vm.force_stop`, `container.stop`, reads and cancellation, and everything else is `503 node_draining` with the reason `maintenance`; a guard like `member.api_key`'s until every member runs a build that has it; no local root override in 0.2; no web page in 8f-2 |
| 1 | 8f-2 is one run and one PR |
| 2 | The agent's own housekeeping (the discovery refresh and retention, actor `system`) also runs in maintenance. This widens row 4's list |
| 3 | The guard's cost is accepted: while any member is down or does not answer, no node can enter or leave maintenance, until step 8g's feature level replaces the guard. **Amended (amendment 13):** replaced; the guard is removed |
| 4 | `skep-cluster join` is refused while the host is in maintenance, and `leave --wipe` ends maintenance |

**Risk accepted with them:** a compromised `skep-api` can put every node
into maintenance, or take it out, under any administrator's name (it cannot
stop a guest that way); and the `skep` account can set or clear its own
agent's maintenance directly.

### 2. `member.maintenance`

Version 1, data `{node_id, on, at}` (`at`: the proposing leader's clock).
Applying it, in this order: refused when the node is not a member
(`not_found`) or not in state `member` (`invalid`); the value the member
already has is a success that changes nothing; otherwise the member's
`maintenance` and `maintenance_at` change, as a membership change, with the
event "member maintenance on" or "member maintenance off". `cluster.init`
refuses a member that carries either field, and a join makes a member
without them. `member.removed` removes them with the member entry; nothing
else touches them. `membership.json` does not carry them: its bytes are
those of the same membership without them. The snapshot is format 8 while a
member is in maintenance, and as before otherwise. The cluster audit
records the node's ID, name, the entry's time and `maintenance` with `on`
or `off`, a field omitted for every other entry.

### 3. The operation and the guard

`POST /cluster/v1/maintenance {name, on, actor, request_id}`, the API account
alone (root is refused), every field required, `on` too: a body without it
is never a clear. A removed node answers `503 removed`, a joining one `503
joining`. The leader handles it itself after its term's barrier; a member
passes it on as the peer operation `maintenance` (member keys), whose body
also carries the operation's UUID, which the receiving service makes for
each call. A caller therefore never repeats a call by itself. The leader
finds the member by its name (`404 not_found`), asks the guard, and writes
the entry with the operation ID `maintenance:<node ID>:<uuid>`, the actor
`user:NAME` and the request ID. The answer names the node, the value, the
index, the cluster, the operation ID and the outcome (`applied`, `unchanged`
or `duplicate`).

**The guard** is `member.api_key`'s, generalised to an entry type and
version: every other member entry, whatever its state, must answer `supports`
with true in the same call, 5 s each, or the answer is `503 unavailable`
naming the first that did not, and nothing is written. **Its cost, plainly:
while any member is down or does not answer, no node can enter or leave
maintenance.** A member that stays down is removed first, or the node stays
as it is. Step 8g's feature level replaces the guard. **Amended (amendment
13):** the guard is removed; the leader checks `MayWrite` and quorum
alone writes the entry.

**The public routes** are `POST` and `DELETE
/api/v1/cluster/members/{name}/maintenance`: `cluster:manage`, quorum, never
forwarded, no body. `GET /api/v1/cluster` carries `maintenance` and
`maintenance_since` per member. The access audit has
`cluster.member.maintenance.set` and `cluster.member.maintenance.clear`.

### 4. B7 as built: the applier and the agent

**`skep-api` applies its own node's flag** (`internal/maintenance`, one
goroutine on every node). It reads this node's member entry from the
peers copy it keeps for forwarding, which runs on a single host too, and
acts only on an answer that is at most 15 s old, current, not joining, not
removed, not stalled, and lists this node. It reads the agent's value and
sets it when the two differ: at start, after every answer, every 60 s, and 5
s after an error. On any other answer, or none, it changes nothing: **a
node without quorum, or without `skep-cluster`, keeps the value its agent
has saved.** It never writes to the cluster. The health check
`cluster_maintenance` says when the two have differed for more than 10 s, or
that the agent cannot be read.

**The agent** has `GET /internal/v1/maintenance` (root and the API account)
and `PUT` (the API account alone). It writes `agent.db` (`node_maintenance`,
one row) first and changes its memory only when that succeeded; a change is
audited (`node.maintenance.set`, `node.maintenance.cleared`), a value it
already has is not. The saved value is read before the engine exists, so it
holds before the first submission of a start. `Submit` decides in this
order: shutting down, an active drain, maintenance, a full queue. A drain
refuses every task, so it is the wider scope and its refusal is the one
given, for the stops too; maintenance is not a drain reason and the drain
operations are unchanged. The refusal is `503 node_draining`, "this node is
in maintenance mode: only stops, cancellation and reads are served", details
`reason` `maintenance` and `since`; a replay by idempotency key is answered.
The allowed types, one list: `vm.stop`, `vm.force_stop`, `container.stop` from
any actor; `discovery.refresh` and `maintenance.retention` only with the actor
ID `system`. Running tasks are not touched. The agent's health check
`maintenance` (not critical) says since when and by whom.

**There is no root override by design:** neither the agent's set operation
nor the socket's is open to root, and no command calls either. Root on the
host can of course change `agent.db` with the agent stopped.

### 5. B2 extended

A compromised `skep-api` can put every node of the cluster into maintenance,
or take it out, under any administrator's name. That refuses new work; it
stops no guest, and every guest can still be stopped. The `skep` account can
set or clear its own agent's maintenance directly on the agent's socket,
which it could already approximate by submitting tasks; the applier of an
honest `skep-api` sets it back within seconds. The agent's audit names the
peer UID, the cluster audit on every node the user and the request.
A compromised member's `skep-cluster` can pass the peer operation
`maintenance` to the leader for any member under any actor name it writes in
the body, as it can `users-write`: for both the leader checks only the
actor's form (`user:NAME`; `users-write` also accepts `local:UID`), not that
the user asked, and takes the entry's origin from the calling key's node,
never from the body, so the cluster audit records the origin node of every
entry (fix round, F4).

### 6. Join, wipe, removal

`skep-cluster join` reads the agent's maintenance right after its root check
and before the admission: in maintenance it is refused (exit 1) and nothing
changed; an agent whose maintenance cannot be read is refused, and the
refusal names that read ("join needs to read skep-agent's maintenance mode:
ERR; nothing was changed"; fix round, F3).
`leave --wipe` makes a new one-node cluster without the flag, and
`skep-api` clears the agent's within a minute; its closing text says so. A
member removed while in maintenance: its flag goes with its member entry,
the removed node's `skep-api` changes nothing (its answer is `removed`), and
its agent stays in maintenance until `leave --wipe`.

### 7. Upgrade

`skep-setup upgrade` prints one line when the node is in maintenance and
goes on; `skep-setup check` prints the state. **An upgrade of a node in
maintenance ends with exit code 0** (changed in the review round, Andy
2026-12-01): the agent's check `maintenance` makes its health `degraded`,
and the upgrade's last check accepts a `degraded` health when every check
that reports a problem is `maintenance` (by name) and none is critical. It
then prints "agent health: degraded only by maintenance mode: accepted (the
node stays in maintenance)" and runs the steps after the check (the import
of a 0.1 host's users). Setup reads the checks' names and critical flags,
never their texts. Any other `degraded` (another check reports a problem,
alone or beside `maintenance`) and `unavailable` end with exit code 4 as
before. The agent's check is unchanged.

### 8. Mixed builds and going back

The guard holds the entry back until every member answers (**amended
(amendment 13):** removed; every member runs 8f-2 or later). Snapshot format 8
and the two member fields stop an older build only while a member is in
maintenance, so **maintenance is cleared on every node before a rollback to
an earlier package**. That is needed and not enough, as with
`member.api_key` since step 8e-1: the `member.maintenance` entries stay in
the log, and an older build's state machine stops at the first one it
replays after its last Raft snapshot; and an older build's `audit verify`
refuses a line with the field `maintenance`, and so does its service when it
opens its cluster audit. After a first maintenance a node goes back to an
earlier package only through its backups, or with `leave --wipe` and a new
join.

### 9. Not built

A web page; a root override; maintenance set by a command on the host.

## Amendment 13 (2026-12-04, Accepted)

Written with the build of step 8g-1, from the fixed decisions D1 to D24 of
that run (Andy, 2026-12-03). **Status: Accepted 2026-12-04 (Andy, with the merge of PR #135),**
with the D12 stopgap: no join into a cluster above feature level 1 until
the joining host's build can be checked. The facts it rests on
are in [0013-evidence/8g1-facts-20261204.md](0013-evidence/8g1-facts-20261204.md).
The passages it changes are marked "Amended (amendment 13)".

Added: one entry type (`cluster.feature_level` version 1), two peer
operations (`features`, `feature-level`), two socket operations
(`feature-level`, `features`), one public route (`POST
/api/v1/cluster/feature-level`), two fields of `GET /api/v1/cluster`, the
command `skep-cluster feature-level`, `skepctl cluster feature-level`, and
snapshot format 9 (written only above level 1). Removed: the guard of
`member.api_key` (amendment 8) and of `member.maintenance` (amendment 12).
No existing entry type changes, no existing peer or socket message gains a
field (the status message gains two on the socket only, read by `skep-api`
and the command, not the peer status), no new permission, no new HTTP
error code, and nothing in the join request, the admission, the join
call's messages, `membership.json` or a cluster backup.

### 1. Feature levels

A **level table** in `clusterstate` maps each feature level to the entry
types and highest versions it allows. `MaxFeatureLevel` is the highest
level in this build's table. **This build has level 1 only, and level 1 is
everything `Supported` lists** (every type and version of steps 8a–8f-2,
and `cluster.feature_level` version 1). A cluster is at level 1 from its
creation; no entry is needed for it. A log written by any earlier build
applies as before, byte for byte (the recorded logs of `main-4dcaeed`,
`main-c60571a` and `main-c6032aa`, state and audit). Tests add a level 2
with a test-only type.

A machine captures its table when it is made. **`Machine.MayWrite(type,
version)`** is true when the cluster's level allows it. It is checked in
one place every Skep entry passes on its way to the log:
`store.(*Node).Apply` refuses before anything is encoded or written, with
code `invalid` and the text "this cluster's feature level N does not allow
TYPE version V; raise it first" (409 on the API). The two paths that had a
guard (`apiKeyAsLeader`, `maintenanceAsLeader`) check it explicitly before
they build their entry. The same check runs at apply time: an entry the
cluster's level does not allow is refused (an audited refusal, no change),
never a stall, so a log is applied the same way by every build that knows
the type.

### 2. `cluster.feature_level`

Version 1, data `{level, at}` (`at`: the leader's clock). Applying it, in
this order:

1. not an integer of at least 1: refused `invalid`;
2. lower than the current level: refused `invalid` ("feature levels only
   go up");
3. equal: a success that changes nothing;
4. above this build's highest level: the state machine **stops** there
   (B5's backstop) and health says "the cluster's feature level becomes N;
   this build supports feature levels up to M";
5. otherwise the level is set.

It is not a membership change. The cluster audit's record carries the
field `feature_level` (a number), absent from every other record; a
segment of an earlier build verifies as before, and one with the field
verifies with this build. The state holds the level; the snapshot carries
`feature_level` and uses **format 9 only above level 1**, so a level-1
cluster's snapshots keep the format of step 8f-2. A machine refuses to
restore a snapshot whose level is above its build's highest.

### 3. The peer operation `features`

No body (an empty object); the answer is `{max_feature_level}`. Open to
joining, member and removing keys. A build before this step does not have
it in its operation table and answers `forbidden`, which reads "does not
know feature levels: upgrade it".

### 4. Raising the level

The leader, after its term's barrier (`notLeader`), in this order:

1. N not an integer of at least 1: `400 invalid_request`;
2. N equal to the current level: outcome `unchanged`, nothing written (no
   index, no operation ID);
3. N lower: `409 invalid`, nothing written;
4. N above the leader's build's highest level: `409 invalid`, naming both;
5. every member entry, whatever its state, asked `features` in parallel, 5
   s each (the leader itself without a call); the first by ID that falls
   short refuses the raise with `503 unavailable` and one of "NAME (ID):
   its build supports up to M", "NAME (ID): does not know feature levels:
   upgrade it", "NAME (ID): did not answer: ERR";
6. the entry, with the operation ID `featurelevel:<N>:<uuid>`; the origin
   is the calling key's node, the actor and request ID the caller's.

A raise cannot be undone. **Ways in:** `skep-cluster feature-level raise
N` (root, through the socket, the cluster ID confirmed on `/dev/tty` or
with `-cluster-id`, never `-yes`); the socket operation `feature-level`,
open to root and the API account under `callerActor`'s rules; a member
passes it to the leader as the peer operation `feature-level` (member keys
only), whose body carries the operation ID made for each call. The answer
carries the levels before and after, the index, the cluster, the operation
ID and the outcome (`applied`, `unchanged` or `duplicate`).

**Public API:** `GET /api/v1/cluster` gains `feature_level` and
`max_feature_level` (this node's build). `POST
/api/v1/cluster/feature-level {"level":N}`: `cluster:manage`, needs
quorum, never forwarded, audited as `cluster.feature_level.raise` with the
levels and the outcome; errors only `400 invalid_request`, `409
cluster_refused`, `503 no_quorum`. `skepctl cluster feature-level [show]`
and `raise N [--cluster-id ID]`.

**Show:** `skep-cluster feature-level show` prints the cluster's level,
this build's highest, every member's highest asked live, and whether a
raise to this build's highest would be accepted now. It reads only through
the socket (the socket's `features` answer carries all of it) and ends
with the root-owned-file check. `skep-cluster status` prints the level on
one line. The peer status answer does not change.

### 5. The guards are removed

`supportsGuard` (and its test hook) is deleted. `member.api_key` and
`member.maintenance` are written with quorum alone, because level 1
allows them and every member runs 8f-2 or later (section 6). **The cost
amendments 8, 10 and 12 accepted ends:** a member that is down or does
not answer no longer holds back an API pin, `key rotate --api`, or
maintenance. The peer operation `supports` stays as it is: an 8f-2 leader
still asks it during a rolling upgrade.

### 6. Mixed builds

**Every member must run 8f-2 or later before any member runs this
build.** An 8f-2 build applies every level-1 type; a build before it
stops at `member.maintenance`. Within that rule a cluster may mix 8f-2 and
this build at level 1 freely: nothing this build writes at level 1 is new
to 8f-2 (`cluster.feature_level` is only written by a raise above the
current level, which needs level 2). An 8f-2 leader still asks `supports`
for its two guarded types; this build answers it.

Going back to 8f-2 by package alone works as long as no
`cluster.feature_level` entry was written; with this build's level table
none can be (level 1 is the only level).

### 7. Changed from the fixed decisions

**D12** said that at a level above 1 `handleJoin` asks the joining host
`features`. It cannot: the first join call runs from `skep-cluster
join`'s stage while the joining host's `skep_cluster` is stopped, so
nothing listens there (facts F2). **Built instead:** at a level above 1
every join is refused, fail closed, with no network call ("this cluster is
at feature level N; a join into a cluster above feature level 1 cannot
check the joining host's build yet"); at level 1 nothing is asked and a
join is as before (tested, no call). A real check needs the joining
host's build in the join request (a new field) or a call after it
starts, both outside D24. It does not matter in this build (level 1 only)
and is in the backlog for the first build with a level 2.

### 8. Not built

A web page; the join check above level 1 (section 7); an automatic raise.
B5's per-build forwarding table is unchanged (D24). How a joining host's
build is checked must be designed before any level 2 exists: its service
is stopped during its first join call, and a join above level 1 is refused
until then. A node that refuses a snapshot above its build's highest level
is not marked stalled or named in health; that is to be made visible when
level 2 exists. Level 1's table is a written-out list that never changes
(PR #135 review, F1); `Supported` is derived from the table.

## Amendment 14 (2026-12-04, Accepted)

Written with the build of step 8g-2, from the fixed decisions D1 to D31 of
that run (Andy, 2026-12-04). **Status: Accepted 2026-12-05 (Andy, with the merge of PR #136).** The facts it rests on
are in [0013-evidence/8g2-facts-20261204.md](0013-evidence/8g2-facts-20261204.md).
The passages it changes are marked "Amended (amendment 14)".

Added: the command `skep-cluster recover` (B4), the command `skep-cluster
db restore` (B6), the leader step for dropped members, the health check
`dropped`, the field `epoch` of the socket's status answer and the
`Epoch:` line of `skep-cluster status`, three cluster-audit kinds
(`recover.started`, `node.recovered`, `node.restored`), and the files
`recover.json`, `restore.json`, `state.restore/` and `replaced.<UTC
time>/` in the data directory. Unchanged (D11, D25): no new entry type or
version, no snapshot format, no feature level, no peer or wire field, no
operation, the peer status answer, `skep-api` (D23).

### 1. `skep-cluster recover`

`skep-cluster recover --keep NODE[,…] --drop NODE[,…] [-check]
[-cluster-id ID]`, run as root on every surviving host while its
`skep_cluster` is stopped. A NODE is a member's name or node ID.

- **Running service.** If the socket answers, it refuses: "skep_cluster is
  running: stop it on this host first (service skep_cluster stop); recover
  is run on every surviving host while its skep_cluster is stopped.
  Nothing was changed" (as corrected by F1 of the review's fixes, section
  6). It never stops or starts a service.
- **The read** (as the `skep-cluster` account) replays every stored entry,
  committed or not, and reports the **position**: the term and index of
  the last stored entry. It refuses: no store; the old layout; `wipe.json`,
  `join.json`, `restore.json` or `removed.json`; a replay that stalls (the
  build the cluster ran must be installed first).
- **The lists** (D3): every member is named exactly once, in `--keep` or
  `--drop`; only a member in state `member` can be kept; this host is
  kept; `--drop` is not empty.
- **The fingerprint** (D4) is the SHA-256 of the text of six lines,
  `skep-recover-v1`, `cluster <ID>`, `epoch <new epoch>`, `position <term>
  <index>`, `keep <node IDs>` and `drop <node IDs>` (sorted, separated by
  spaces), its first 16 hex digits printed as
  `XXXX-XXXX-XXXX-XXXX`. The position and the fingerprint are printed each
  on its own line. Every kept host must print the same fingerprint before
  any is started: equal fingerprints mean the same cluster, epoch, lists
  and last stored entry.
- **`-check`** prints the table, the position and the fingerprint and
  changes nothing (D5).
- **Confirmation** (D6): three statements (stored entries become
  committed; a dropped node must be gone for good and wiped before it
  returns; before any kept host is started, every dropped host's
  `skep_cluster` is stopped and kept stopped, or the host powered off,
  decision A1 of section 6), then the cluster ID typed on `/dev/tty`, or
  `-cluster-id` equal to it. `-check` prints the third statement after
  the fingerprint.
- **Before any change** (D7): the cluster-audit event `recover.started`
  (operator `root`, as step 8g-1's root commands record it; both lists,
  the position, the fingerprint) and a syslog `daemon.notice` line. A failed audit write stops the command;
  a failed syslog write is a warning.
- **The stage** (D8), as the `skep-cluster` account, in order: (a) the
  marker `recover.json` (lists, fingerprint, epochs, position, and the
  dropped members that were joining); (b) `raft.RecoverCluster` with the
  kept members as voters, through an adapter whose snapshot is taken after
  (c) the transform: the epoch becomes the old one plus 1, and a dropped
  member in state `joining` becomes `member`, so the leader's removal
  applies; (d) `membership.json` for the new epoch; (e) the audit mark
  `node.recovered` at the key (new epoch, position index); (f) the marker
  removed.
- **A crash** (D9) leaves `recover.json`. The service refuses to start
  ("recover did not finish; run it again with the same lists"), and the
  other commands that change the data directory refuse (D10). Recover run
  again with the same lists finishes it with the same fingerprint; with
  other lists it refuses and names the marker's.

### 2. The leader's removal of dropped members

After the ghost sweep, when the epoch is above 1 (D12), the leader writes
`member.removing` version 1, actor `system`, operation ID
`dropped:<node ID>:<epoch>`, for each member in state `member` that is
not in the Raft configuration and owns no guest and no reservation (the
dry run of the state machine says the entry applies). The removal then
finishes as any other. At epoch 1 nothing is written: the combination
does not arise without a recover.

The health check **`dropped`** (not critical, D13) names each such member
that owns guests or reservations, with the command to run (`skep-cluster
remove --forget-guests NODE`), and says that until then a join's
promotion and a key rotation wait for it. B2 is stated, not changed (D14).

### 3. `skep-cluster db restore`

`skep-cluster db restore FILE [-cluster-id ID]`, root, local, with
`skep_cluster` stopped: B6's restore and a one-node recover in one
command, with a **new cluster ID** (D15).

- **The file** (D16): root reads it with `O_NOFOLLOW|O_NONBLOCK`, a
  regular file only, at most the backup format's limit, never one under
  the data directory; when `FILE.sha256` exists it must match; the
  document is parsed and its state hash checked.
- **Refusals** (D17): the service running; this host not a member in
  state `member` in the backup; no `state/` (run `init` first); `wipe.json`,
  `join.json`, `rotate.json`, `removed.json`, `recover.json`; a restore of
  another backup that did not finish.
- **Confirmation** (D18) with the backup's cluster ID; a wrong
  `-cluster-id` is refused with "refused: -cluster-id … is not the
  backup's cluster ID …; nothing was changed". After it, before anything
  changes, a syslog `daemon.notice` line names the backup's cluster ID,
  node, applied index and state hash, and the operator `root`; a failed
  write is a warning (section 6, F2 and F3).
- **The transform** (D19): a new cluster ID, the epoch plus 1, this
  host's present pin and address (a rebuilt host's new key is accepted,
  B6), no next pin or key-add index, joining members become `member`, no
  pending admission. The applied index and the operation IDs are kept.
- **The new store** (D20) in `state.restore/`: one snapshot at the applied
  index, term 1, this node the only voter; an empty `raft.db`;
  `membership.json`. The single voter elects itself and its first entry
  is above the applied index.
- **The swap** (D21): `restore.json`, then `state/` renamed to
  `replaced.<UTC time>/`, then `state.restore/` to `state/`, each followed
  by an fsync of the data directory; the reset mark `node.restored` at
  (backup epoch + 1, applied index), whose details include `"operator":
  "root"`; the marker removed. Run without FILE
  it finishes a restore that did not finish. **`replaced.*` is never
  deleted** by Skep, also not by `leave --wipe`: it holds every password
  hash; removing it is the administrator's.
- **After it** (D22): the operator starts the service; the leader removes
  the members that own nothing (section 2); the other hosts are wiped and
  join again.

**`skep-api`** (D23) is unchanged: its read copy sees another cluster ID
and replaces its users with the backup's, ending every session (B6's
"lower users index" problem does not arise, because the cluster ID is
new), and its node-to-node key's pin is registered again by the node
(amendment 8).

### 4. Root-run code

Root does only: the socket probe, lstat of the markers, reading FILE and
its `.sha256` outside the data directory, the terminal, the syslog line
and running the stages. Everything that opens the store, writes a file or
the audit under `/var/db/skep/cluster` runs as the `skep-cluster` account
(D24), and the root-file check runs at the end of both commands.

### 5. Not built

A web or API route (recover and restore are local, root only); a recover
of a host whose kept members disagree on the position (the fingerprint
shows it; the operator decides); detection of a split recovered twice
(the documentation says to recover only when the dropped nodes are known
to be gone). The kept side refuses the dropped hosts by the per-RPC rule
(a node that is not a server of its Raft configuration, or whose key is
no longer pinned). Dropped hosts that are a majority of the old Raft
configuration, started on their old state, elect a leader of the old
cluster again under the same cluster ID (lab case C6), and nothing warns
on that side; the epoch is not checked on the wire (Andy's decision 3 of
2026-12-03). That decision is changed for one message, `stand-down`, by
[ADR 0014](0014-ha-and-backup.md) B13 (Accepted 2026-12-07). The procedure's step A1 (section 6) prevents it; fencing of
a dropped half is in the backlog (after 0.2).

Lab validation on the four lab VMs: passed on 2026-12-04, build
`0.1.0+2088e85`, results in
[tests/integration/cluster/results/8g2-2088e85-20261204.md](../../tests/integration/cluster/results/8g2-2088e85-20261204.md).

### 6. The review's fixes (Andy, 2026-12-04)

From the lab's findings and the review of the build:

- **A1.** Lab finding 1 (case C6) is a limit of recover for 0.2, not
  fixed in code. Before any kept host is started, every dropped host's
  `skep_cluster` is stopped and kept stopped (`service skep_cluster stop`
  and `sysrc skep_cluster_enable=NO`), or the host is powered off; a
  dropped host is wiped (`skep-cluster leave --wipe`) before its
  `skep_cluster` runs again. Recover's statements say so (section 1).
- **A2.** `skep-cluster db backup` deletes nothing unless `-keep N` is
  given (it kept the newest 3 by default, and so also deleted
  `skep-setup upgrade`'s backups in the same directory); `-keep N` is
  unchanged, and so is `skep-setup upgrade`'s own default (3, passed to
  each backup command as `-keep`). This changes amendment 11's pruning.
- **F1.** Recover's refusal while the service runs no longer repeats a
  clause (section 1). `db restore`'s text is unchanged.
- **F2.** Restore's refusal of a wrong `-cluster-id` names the backup's
  cluster ID (section 3); the removal command's text is unchanged.
- **F3.** Restore writes a syslog line as recover does (section 3).
- **F4.** The operator is recorded as `root` (recover's audit event and
  syslog line, restore's syslog line and `node.restored`), never from an
  environment variable.
