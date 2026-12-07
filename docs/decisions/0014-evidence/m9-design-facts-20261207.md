# Milestone 9 design facts (2026-12-07, main bb85bef)

The checks behind ADR 0014. Every statement marked [check] in the review
chat's design brief (B1 to B15) is listed here, confirmed or corrected,
with file and line in Skep or in the Raft library's source. B2 has its
own section: the question, then the argument step by step from the
library's source, then the result. This file states facts and draws only
the conclusions the facts force. The design is in ADR 0014.

- **Skep:** main `bb85bef0358b3d613822f6ec39508bf2bfc95380` (the squash
  of #146, version `0.3.0-dev`). Line numbers are those of that commit.
- **Library:** `github.com/hashicorp/raft` v1.8.0 (`go.mod:11`), read in
  the Go module cache on merrick (`~/go/pkg/mod/github.com/hashicorp/raft@v1.8.0`).
  Library lines are written `raft@v1.8.0/<file>:<line>`.
- **How it was read:** `grep -n` and `sed -n` on the tree and in the
  module cache. No test was run, no throwaway program was written (reading
  settled every point), no lab host and no Proxmox host was contacted.
- **FreeBSD facts** that are neither in the repository nor in the two
  facts files of 2026-12-06 are marked **"to be confirmed on the lab"**,
  with the lab test that would confirm them. FreeBSD manual pages are not
  on merrick.
- The two facts files this file builds on:
  [m9-probe-facts-20261206.md](m9-probe-facts-20261206.md) (sections R, A
  to O, cited "probe facts X.n") and
  [m9-lab-facts-20261206.md](m9-lab-facts-20261206.md) (cited "lab facts
  W, P, S, Z, N, C, M, T").

---

## Summary of the checks

| Brief | Statement checked | Result |
|---|---|---|
| B1 | The root agent may already call `skep-cluster`'s socket; no new admission on the agent's socket is needed | **Confirmed, with two additions** (section 1) |
| B2 | `raft.VerifyLeader`: what it proves; whether a deposed leader can still pass it; vote refusal | **Corrected:** a deposed leader **can** pass `VerifyLeader` after a newer leader was elected, for as long as one replication RPC can stay in flight, which pipelining does not bound tightly (section 2) |
| B4 | VM force stop: `bhyvectl --force-poweroff`, then `SIGKILL` after 5 s | **Confirmed** (section 3.1) |
| B4 | Jails: the forced removal `forceRemove` | **Corrected:** `forceRemove` (`jail -R`) runs only after `jail -r` failed or left the jail; there is no direct hard-stop path for a jail today (section 3.2) |
| B5 | `watchdog(4)` ioctl, timeout form, behaviour when the arming process dies | **Not in the repository:** to be confirmed on the lab (section 4) |
| B7 | A clone sent without its origin is a full copy | **Not confirmed by the lab:** the lab's dry run was of a template snapshot, which is not a clone (section 5) |
| B8 | How the console stream is forwarded; whether the agent's socket and the forwarding carry a long one-way byte stream with back-pressure and a cancel | **Confirmed, with the limits that apply** (section 6) |
| B13 | A dropped host can verify a notice from a kept member because it still pins that member's key; what a notice carries | **Confirmed in part, corrected in part:** the key is checked by the transport, but the notice carries only the cluster ID and the node ID, no epoch and no list (section 7) |
| others | Facts the design leans on that the brief did not mark | Section 8 |

---

## 1. B1: the agent asking `skep-cluster` (confirmed, with two additions)

- **The socket admits root.** `skep-cluster`'s listener is opened with
  `AllowedUIDs: []uint32{0, apiUID}` (`cmd/skep-cluster/serve.go:179`).
  Each operation says whether root and the API account may call it
  (`internal/cluster/localapi/handler.go:69-78`, the table `:83-129`), and
  `authorize` admits `(peer.UID == 0 && op.Root) || (peer.UID != 0 &&
  peer.UID == apiUID && op.API)` before the operation runs
  (`handler.go:498-519`, the rule at `:508`). The peer UID comes from the
  kernel (`LOCAL_PEERCRED`, `internal/peercred/peercred_freebsd.go:14-18`).
  So a new operation open to root only (`Root: true, API: false`) is open
  to the root agent and to nobody else but root: **no change to the
  agent's own socket and no new admission rule is needed.** The brief's
  line range "~39 to ~66" of `serve.go` holds the flags and the API
  account lookup (`:39`, `:60-66`); the admission itself is at `:179`.
- **Addition 1: the agent has never been a client of that socket.**
  `skep-agent` does not import or dial it today (`grep -n clusterconf
  cmd/skep-agent/main.go`: no hit; the `socket` flag at `main.go:87` is
  the agent's own). The socket's directory belongs to the service account
  with group `skep`, mode 0750 (`internal/cluster/clusterconf/clusterconf.go:27-30`,
  path `/var/run/skep-cluster/cluster.sock`). A root process that connects
  to a socket in a directory an unprivileged account controls is talking
  to whoever bound that path. The root-run `skep-cluster` commands already
  do that (probe facts R10). **Not found:** a check, on the client side,
  of the UID of the process at the other end (`grep -rn
  'GetsockoptXucred\|LOCAL_PEERCRED' --include=*.go internal cmd`: only the
  server side, `peercred_freebsd.go:16`). Whether `LOCAL_PEERCRED` on a
  connected client socket returns the credentials of the process that
  called `listen(2)`: **to be confirmed on the lab** (from memory it does,
  per `unix(4)`; lab test: a throwaway client on a lab VM printing the
  server's UID for `/var/run/skep-cluster/cluster.sock`).
- **Addition 2: what the agent would believe.** The answer is only a
  duration and a list (ADR 0014 B1). A compromised `skep-cluster` service
  can lie in it: that is A17's accepted risk, and nothing more is reached
  through it, provided the agent parses the answer strictly and bounds it
  (a duration never above the lease length the agent itself knows).
- **Same-host clock.** `skep-cluster` and the agent read the same
  kernel's monotonic clock (Go's `time.Now()` carries a monotonic reading;
  probe facts D.2). Which clock Go's runtime uses for it on FreeBSD
  (`CLOCK_MONOTONIC` or `CLOCK_UPTIME`) and whether it advances while the
  host VM is paused by Proxmox: **to be confirmed on the lab** (lab test:
  pause star for 20 s with `qm suspend` / `qm resume` on garrett, with a
  throwaway program on star printing wall and monotonic time every
  second; needs a prompt that names star).

## 2. B2: who may grant, and what `VerifyLeader` proves

### 2.1 The question

The brief's design: only a leader grants, after confirming quorum
following the request; grants live in the leader's memory; a new leader
knows no grants, so it treats every node as holding a full lease from
the moment it became leader. That is sound only if **no grant made by an
earlier leader can end later than "the new leader's start + L"**. The
brief asks whether `raft.VerifyLeader` gives that.

### 2.2 What `VerifyLeader` does (library source)

1. `VerifyLeader()` sends a future on `verifyCh` (`raft@v1.8.0/api.go:931-941`).
   Only the leader's loop starts a verification; a follower or candidate
   answers `ErrNotLeader` (`raft.go:184-187`, `:397-400`).
2. The leader's loop calls `verifyLeader` (`raft.go:849-852`), which
   counts the leader's own vote, sets the quorum size, **registers the
   future in every follower's `notify` set**, and asks each follower's
   heartbeat goroutine to send at once (`raft.go:966-990`).
3. A follower's answer is counted by `notifyAll`, which hands **every
   future in that follower's `notify` set** one vote, true or false
   (`replication.go:98-110`). `notifyAll` runs on the answer to a
   heartbeat (`replication.go:437`, `s.notifyAll(resp.Success)`), on a
   successful `AppendEntries` (`updateLastAppended`, `replication.go:655-665`,
   used by the pipeline's decoder `replication.go:562`), on a successful
   snapshot install (`replication.go:377`), and with `false` on a stale
   term (`replication.go:646-650`).
4. A follower answers `Success: true` to a heartbeat when the request's
   term is **not lower than its own** (`raft.go:1473-1475`; a heartbeat
   carries no `PrevLogEntry`, so the log check at `:1497` is skipped). It
   raises its term to the request's and records the sender as leader
   (`raft.go:1479-1493`).
5. `verifyFuture.vote` ends the verification successful once the votes
   reach the quorum size, or failed at the first false vote
   (`future.go:274-291`); the leader's loop then answers nil, or steps
   down and answers `ErrNotLeader` (`raft.go:853-871`).

**What a success proves:** for a quorum of voters (the leader included),
each counted follower accepted the leader's term **at the moment it
processed one particular request**, and the answer to that request
**arrived after the future was registered** (step 2). It does **not**
prove that the request was **sent** after registration: step 3 counts the
answer to any request that was already in flight.

### 2.3 How long a request can be in flight

- Skep's transport is the library's `NetworkTransport` with `Timeout:
  dialTimeout` = 10 s (`internal/cluster/raftnet/transport.go:41`,
  `:137-142`); Skep does not override pipelining (`grep -n -i pipeline
  internal/cluster/raftnet/*.go`, non-test: no hit), so the library's
  pipeline is used.
- A plain RPC (`genericRPC`, which carries heartbeats) sets a deadline of
  10 s on the connection before it writes the request
  (`net_transport.go:481-492`): its answer arrives within 10 s of the
  send, or not at all.
- A pipelined `AppendEntries` sets only a **write** deadline at send
  (`net_transport.go:870-873`); the **read** deadline for its answer is
  set when the decoder goroutine takes that request from its queue,
  after the answers to the requests before it (`net_transport.go:838-848`).
  So a pipelined request's answer can arrive more than 10 s after its
  send: up to 10 s per request queued ahead of it.

Call **D** the longest time from the send of a counted request to the
arrival of its answer. D is at least 10 s, and with pipelining it is not
bounded by one timeout.

### 2.4 Votes: when a follower may vote for someone else

- A server that knows a leader refuses every vote request from another
  candidate, unless the request is a leadership transfer
  (`raft.go:1673-1679`). A leader knows itself as leader
  (`raft.go:384`), so a leader refuses votes while it is leader.
- A follower clears its leader only when its heartbeat timer fires and
  the last contact is at least the heartbeat timeout old
  (`raft.go:214-229`); the timer is `randomTimeout(1 s)`, between 1 s and
  2 s (`util.go:29-35`; Skep keeps the default, probe facts C.2). So a
  follower can vote **between 1 s and about 3 s after its last contact
  with the leader**, not sooner.
- Before it grants a vote, a server raises its term to the candidate's
  and persists it (`raft.go:1686-1693`, `setCurrentTerm` persists first,
  `raft.go` `setCurrentTerm`); so every voter of the new leader has a
  term at least the new term from the moment it voted.
- A leader that cannot reach a quorum within the leader lease (500 ms)
  steps down (`checkLeaderLease`, `raft.go:1037-1080`); after that its
  `verifyCh` answers `ErrNotLeader` (`raft.go:184-187`).

### 2.5 The counter-example

Three voters A, B, C; A is leader in term T.

1. At time s, A sends a heartbeat to B. B processes it at p ≥ s
   (term T accepted, leader A recorded) and writes the answer. The answer
   is delayed in the network or in A's receive path (a slow link, or
   A's process descheduled), with its deadline not yet reached.
2. A loses contact with C and B for longer than 500 ms and **would** step
   down at its next lease check; or A's whole process is stalled.
3. B's heartbeat timer fires 1–3 s after p; B clears its leader. With C,
   B elects C leader of term T+1 at time e (B's term is now T+1).
4. Before stepping down, A receives a lease renewal from node N at
   t_r > e, registers a verification at t_d > t_r, and the delayed answer
   of step 1 (sent at s < t_d, processed at p < e) arrives after t_d.
   With A's own vote that is two of three: **`VerifyLeader` succeeds at
   t_d > e**, and A grants N a lease from N's t0 (N's send time, between e
   and t_r).
5. C, leader since e, assumes N's lease ends at e + L at the latest; N's
   lease actually ends at t0 + L > e + L.

The bound the facts give: the counted request was sent at s ≥ t_d − D
and processed at p ≥ s; the follower in both quorums processed it before
it voted, so p < e; hence **t_d < e + D**, and N's lease can end as late
as **e + L + D**. The step 4 window needs A to be still leader in its own
loop at t_d, which the 500 ms lease check makes short in practice, but a
stalled leader process (step 2) runs no lease check until it runs again.

### 2.6 Result for B2

**Not proved; the brief's assumption is corrected.** With `VerifyLeader`
as the confirmation, a new leader that waits only L from its start is
**not safe**: a deposed leader can grant a lease that ends up to D later,
and D is not tightly bounded with pipelining (section 2.3).

**What the library does prove, and a confirmation that is sound:** steps
2.4 show that a follower that is a voter of a newer leader has a term
above T from the moment it voted. So if the leader, **after it received
the renewal**, sends each voter a **new** request and counts only the
answers to those new requests, each saying "my current term is T"
(`Raft.CurrentTerm()`, `raft@v1.8.0/api.go:1268-1271`, exposed as
`store.Node.Stats().Term`, `internal/cluster/store/store.go:408-418`),
then a quorum of such answers proves that, at a moment after the receipt,
a quorum had not yet voted in any newer term. Every newer leader's voters
include one of them (two quorums of one configuration intersect), so no
newer leader was elected before the receipt: **e > t_r ≥ t0**, and N's
lease ends before e + L. This needs no bound on D, because no answer to a
request sent before the receipt is counted. It is a Skep peer operation,
not the library's `VerifyLeader`. Its cost and the two other alternatives
(a longer wait of L + D; grants in the log) are compared in ADR 0014,
Part C, open point 2.

**Assumptions the sound confirmation rests on**, all from the library or
from ADR 0013:

- One Raft configuration at a time is changed by one server at a time
  (the library's single-server changes; ADR 0013 B1), so the quorums of
  two configurations that follow each other intersect;
- the leader counts voters of its **latest** configuration
  (`r.configurations.latest`, as `checkLeaderLease` does,
  `raft.go:1049-1050`);
- a follower's answer is computed from its persisted current term when
  it processes the request (`setCurrentTerm` persists before the term
  changes in memory);
- clocks: the lease's start is the **node's** send time (monotonic, on
  the node), the leader counts from its **receipt** (monotonic, on the
  leader), and the two machines' clock **rates** differ by a bounded
  amount (section 8.4).

## 3. B4: the stop paths that exist

### 3.1 VMs (confirmed)

- The agent asks a runner to force-stop by sending it `SIGUSR1`
  (`SignalRunner`, `internal/hostops/vmm.go:159-169`; the runner's
  handler `cmd/skep-agent/runner.go:62-71`; the caller
  `internal/hypervisor/bhyve/lifecycle.go:218`).
- The runner calls `bhyvectl --force-poweroff` and sets a 5 s timer
  (`forceKillDelay`, `internal/hypervisor/bhyve/runner.go:30-32`,
  `:248-257`); when it fires, bhyve gets `SIGKILL` (`runner.go:258-259`).
- So a VM's process is gone at most about 5 s after the runner receives
  the signal, if the runner itself is responsive. If the runner is not,
  nothing in Skep kills bhyve today: **not found** a path that kills a
  bhyve process without its runner (`grep -rn 'SIGKILL' --include=*.go
  internal cmd`, non-test: only `runner.go:258`).

### 3.2 Jails (corrected)

- A jail's stop is `StopJail` → `removeJail`, which runs `jail -f <conf>
  -r <name>` (the jail's `/etc/rc.shutdown`, bounded by the start and stop
  timeouts plus 30 s, `internal/hostops/jails_host.go:804-823`,
  `jailCommandSlack` `:25`, `StopJail` `:1037-1058`).
- `forceRemove` (`jail -R`, `jails_host.go:902-935`) is called **only**
  when `jail -r` failed or left the jail (`jails_host.go:845-846`); its
  own timeout is `jailCommandSlack`, 30 s (`:907-910`).
- So the brief's "the forced removal that exists" is a fallback after a
  graceful stop that may take up to the jail's stop timeout (default 10 s,
  `packaging/etc/agent.json.sample`, `containers.stop_timeout_seconds`)
  plus 30 s. **A hard stop at the lease deadline needs a new host
  operation that runs `jail -R` directly** (ADR 0014 names it as
  proposed). How long `jail -R` takes on a jail whose processes are in an
  uninterruptible wait (for example on an unreachable NFS mount): **to be
  confirmed on the lab**; the watchdog covers the case where it does not
  end (ADR 0014 B3).

## 4. B5: the watchdog (not in the repository)

- `watchdog`, `/dev/fido` and `WDIOC` appear nowhere in Skep's Go code
  (`grep -rn -i 'watchdog\|/dev/fido\|WDIOC' --include=*.go internal cmd`,
  non-test: no hit; probe facts D.1).
- The lab facts: `/dev/fido` exists on smith, langrishe and star; no
  watchdog driver is attached; `ichwd.ko` and six other drivers are in
  `/boot/kernel`, none loaded; no `options SW_WATCHDOG`; `watchdogd` not
  enabled; star and blazanov are Proxmox `machine: q35` with no
  `watchdog:` line; smith and langrishe were not read (lab facts W, P).
- **Everything else is to be confirmed on the lab** (each item with its
  test; all need approvals today's rules do not give, ADR 0014 "The
  steps"):

| # | Statement (from memory, unchecked) | Lab test |
|---|---|---|
| WD1 | `watchdog(4)` is driven by the ioctl `WDIOCPATPAT` on `/dev/fido`, with the timeout given as a power of two of nanoseconds (`WD_TO_*`), so the nearest values to 16 s are 2^34 ns ≈ 17.2 s and 2^33 ns ≈ 8.6 s | Read `/usr/include/sys/watchdog.h` on a lab VM (read-only, allowed); a throwaway program arming and disarming once (needs approval) |
| WD2 | `ichwd(4)` attaches to the ICH9 TCO timer that QEMU's q35 machine has built in, without a Proxmox `watchdog:` device | `kldload ichwd` on star, then `dmesg` and `ls /dev/fido` (needs approval: a module load) |
| WD3 | Proxmox's `watchdog: model=i6300esb` gives a device FreeBSD has a driver for | Read the FreeBSD 15.1 driver list on a lab VM (read-only); the device needs a `qm set` on garrett (needs approval) |
| WD4 | An armed watchdog that is not patted resets the VM (probe facts N3) | Arm on star with a short timeout and stop patting (needs approval: a reset of star) |
| WD5 | The timer stays armed when the process that armed it exits or is killed (no disarm on close) | Arm from a throwaway program, `kill -9` it, observe the reset (needs approval) |
| WD6 | A stuck user process cannot pat, but the kernel's own patting (`SW_WATCHDOG`, `watchdogd`) is absent unless configured | Lab facts W show both absent; to confirm that nothing else pats `/dev/fido` |
| WD7 | The shortest and longest timeouts the attached driver accepts | `sysctl -a` and the driver's manual on the lab VM after WD2 |

## 5. B7: a clone's full send (not confirmed by the lab)

- The lab's dry run sent the templates' `@skep-base` snapshots:
  `full … 212758736` bytes on langrishe and star (lab facts Z). A template
  is **not** a clone: `zfs list` showed no dataset with an origin on any
  lab host (lab facts Z, "Clones: none").
- So the lab figure shows (a) that a non-incremental send of a snapshot
  is a full stream, and (b) that the stream's size does not follow the
  dataset's `refer` (98.4M with `compression=on`, 218M with
  `compression=off`, the same 212758736 bytes): **without `-c` the stream
  carries the data uncompressed** (inferred from those two figures).
- **Unconfirmed:** that `zfs send <clone>@<snap>` without `-i` or `-R`
  produces a full stream that a host without the origin can receive into
  an independent dataset (no origin). It is standard ZFS behaviour from
  memory. **Lab test** (needs test guests): a jail on langrishe (a clone
  of its template), `zfs send -nvP` of its snapshot, then a real send
  into star's replica subtree, `zfs get origin` on star (expected `-`).
- Received properties: which properties a plain `zfs send` (without
  `-p`, `-R`) carries, and how `zfs receive -o`/`-x` override them in ZFS
  2.4.2: **to be confirmed on the lab**. ADR 0014 B7 sets every property
  that matters explicitly on receive, whatever the stream carries.

## 6. B8: the console stream as a model for a byte stream (confirmed)

- **Agent to `skep-api`:** the console is a WebSocket over the agent's
  Unix socket (`internal/agentclient/console.go:16-50`, `ws://agent…/console/serial`
  at `:30`). The agent's handler clears the server's per-request read and
  write deadlines for the stream (`internal/internalapi/console.go:58-63`;
  the server's limits are `requestTimeout` and `+5 s`,
  `internal/internalapi/server.go:11-21`) and relays message by message
  with a 10 s limit on each write (`internalapi/console.go:22-23`,
  `:77-86`).
- **`skep-api` to `skep-api`:** the origin relays between the browser's
  WebSocket and the WebSocket it opened to the owner's node listener on
  8445 (`internal/api/console_relay.go:73-130`): a read loop per
  direction, each message written to the other side before the next is
  read, each write bounded by `consoleWriteTimeout` = 10 s, each message
  at most `maxConsoleMessage` = 64 KiB (`internal/api/console.go:30-31`,
  `console_relay.go:76-77`, `:93-100`).
- **Back-pressure:** yes, by construction: a reader does not read the
  next message until the previous one is written, so a slow receiver
  slows the sender through TCP; a write blocked for 10 s ends the stream.
- **Cancel:** yes: a context per stream, and close codes 1000, 4001,
  4002, 4003 with each node checking every tick (ADR 0013 amendment 10,
  sections 2–4, `0013-clustering.md:3555-3608`).
- **Limits that would apply to a disk stream as they are today:** at
  most 8 streams of one origin and 64 in all per receiver; the one-minute
  checks are of a **user session** and `vm:console`; the opening ends
  within 30 s (same sections). A replication stream has no user session:
  it needs its own route, its own checks at each tick (the pins, quorum,
  the guest's replication setting), and its own limits. The shape
  (WebSocket over the agent socket, relayed by `skep-api` over 8445 with
  pinned keys and a signed envelope at the opening) carries a long
  one-way byte stream with back-pressure and a cancel.
- **The transport between the two APIs is TLS 1.3 with both sides
  pinned** (ADR 0013 B8 and amendment 8; probe facts D.4). Throughput of
  that path for a stream of gigabytes: not measured; **to be measured on
  the lab** (9a's lab cases).

## 7. B13: what a removed notice carries (confirmed in part, corrected in part)

- The notice is `RemovedNotice{ClusterID, NodeID}` and nothing else
  (`internal/cluster/service/removal.go:222-225`), sent by a member with
  `callMember(…, raftnet.OpRemoved, …)` (`removal.go:213`).
- **The sender's key is checked by the transport** before the handler
  runs: "the transport has checked that the sender's key is a member key
  this node accepts" (`removal.go:236-238`). A dropped host still accepts
  the keys of the members of its old membership (probe facts C.4), so it
  **can** tell that a notice comes from a kept member's key: the brief's
  statement holds.
- **Correction:** the notice carries **no epoch** and **no list of kept
  members**, and it is **not believed on the sender's word**: it starts a
  check that probes every node this node accepts with its own key, and
  enters removed mode only if at least one refuses the key and none
  accepts it (`checkNotice`, `removal.go:264-296`; three rounds 2 s apart,
  `:230-234`). In the dropped-majority case the other dropped host
  accepts the key, so the notice is dropped (`removal.go:292-295`; probe
  facts C.4; lab 8g-2 case C6).
- So B13's "on a verified notice of a higher epoch that leaves it out,
  it stands down" needs **a new notice** (or a new version of this one)
  that carries the sender's epoch and the kept members, and a receiver
  rule that acts on the epoch without the probe rule. That **is** an epoch
  checked on the wire for one message, which Andy's decision 3 of
  2026-12-03 ("the epoch is not checked on the wire",
  `0013-clustering.md:4356-4360`) did not allow. ADR 0014 Part C, open
  point 6, states the change.

## 8. Other facts the design leans on

### 8.1 Reconciliation removes an owned guest the agent does not have

`skep-api`'s reconciliation removes an inventory entry owned by its node
when its agent answers "not found" for that guest
(`internal/guestinv/reconcile.go:303-324`), and adds an entry for a guest
its agent has that the inventory lacks; an add for an ID owned by another
node is refused `not_owner` (`internal/cluster/clusterstate/guests.go:252-257`).
**Consequence for the design:** between an owner change to node B and the
activation of the replica on B, B's reconciliation would remove the
guest's entry; and the old owner A, returning with the guest still in its
`agent.db`, would try to add it every round and be refused. Both need a
rule (ADR 0014 B6, B11).

### 8.2 Node-particular references in `agent.db` are foreign keys

`containers.template_id`, `containers.storage_pool_id`,
`containers.cloned_from_snapshot_id` and
`virtual_machines.cloned_from_snapshot_id` reference local rows with `ON
DELETE RESTRICT` (`migrations/sqlite/agent/0005_storage_and_jails.sql:75-76`,
`:114-117`, `:125-126`); `containers.root_volume_id` references
`storage_volumes` (`0001_initial_schema.sql:144`). A replica activated on
another node cannot keep the source's template, clone source or pool
row IDs: they must be cleared or replaced by the target's rows at
activation (ADR 0014 B7, the node-particular table).

### 8.3 The join messages and their decoders (B10)

- The join call's body is `JoinRequest{op_id, guests}`
  (`internal/cluster/service/peer.go:27-32`); its own comment says "a
  leader of an earlier build answers a body with [an unknown field] as
  invalid_request" (`peer.go:26-28`): bodies are decoded with
  `DisallowUnknownFields` (`strictJSON`, `peer.go:138-143`). Answers are
  decoded strictly too (`internal/cluster/raftnet/peerrpc.go:272-277`).
- The level check today refuses every join above level 1
  (`peer.go:229-237`).
- An operation a build does not have in its table is refused by the
  transport as `forbidden` (`internal/cluster/raftnet/operations.go:154-190`
  is the table; 8g-1 facts F3). The operation names are strings
  (`OpJoin = "join"`, `operations.go:88-89`).
- **Consequence:** a new field in the existing `join` body breaks a
  0.3 host's join into a 0.2 leader's cluster (`invalid_request`), and a
  new field in the admission breaks a 0.2 host's parse before it reaches
  the leader (`joincode.go:166`). A **new operation name** for the
  level-carrying join avoids both (ADR 0014 B10).

### 8.4 Clocks

- The lab hosts run `ntpd` with offsets of milliseconds and the
  `kvmclock` timecounter (lab facts T). How far two FreeBSD hosts'
  monotonic **rates** can differ under `ntpd`: from memory, `ntpd`'s
  frequency correction is limited to 500 ppm, so two machines differ by
  at most about 1000 ppm (1 ms per second, 60 ms over a minute): **to be
  confirmed on the lab** (lab test: two throwaway programs on two lab
  VMs exchanging monotonic readings over an hour). ADR 0014's margin
  allows 100 times that.
- Skep's clock health warns above 5 s of offset and goes critical above
  15 s (probe facts D.2); it measures offsets, not rates.

### 8.5 The 9a ZFS operations do not exist yet

`zfs send`, `receive`, `bookmark`, `hold`, `release` and `rename` are not
among the commands the agent runs (probe facts F, "Not present", and
`grep -rn '"rename"' internal/hostops/*.go`, non-test: no hit). Every one
is new and must pass the confinement (probe facts F).

### 8.6 Backlog line 16

`up_to_date` reads true on a restarted member before its first commit
index is known (`docs/backlog.md:16`; the readers and the span in probe
facts R1). Confirmed as stated; nothing has changed since `ebc352b`
(`git log --stat ebc352b..bb85bef` touches only `docs/decisions/0014-evidence/`, `docs/installation/upgrading.md` and a lab results file; no code).
