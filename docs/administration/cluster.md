# Joining hosts into a cluster, and removing them

Every Skep host is a one-node cluster (`skep-cluster`, see
[the architecture page](../architecture/skep-cluster.md)). This page joins
a host to another host's cluster, removes it again, and gives up a join,
with the commands of Milestone 8, steps 8b-1 and 8b-2a, and through the
API and `skepctl` from step 8c-2 ([below](#through-the-api-and-skepctl-step-8c-2)).
**This is a preview.** Since step 8d-2 a host's VMs and jails join with
it, under names that must be free in the cluster. Do it on test hosts.

Both sides exchange **key pins** before the first connection: the new
host's request carries its pin, the member's admission carries the pin of
every member. Nothing in either is secret; what matters is that the
request you admit is really the new host's.

## Before you start

On every host, `skep-setup apply -start` (or `skep-setup upgrade` on an
upgraded host) has initialised, enabled and started `skep_cluster`. By
hand, as root:

```
skep-cluster init                          # once, if not done
sysrc skep_cluster_enable=YES
service skep_cluster start
skep-cluster status
```

The member you admit on needs a listen address (port 8444 on its
management address). On the founding node, once:

```
skep-cluster listen -address 10.79.20.81
```

`skep_agent` must be running on the new host: `join` asks it for the
host's VMs and jails, which join with it (step 8d-2; see "Joining a host
that has guests" below). Upgrade every node of the cluster to the same
build first: a build before step 8d-2 stops at the entry of a join with
guests.

## 1. On the new host: the request

```
# skep-cluster join-request -address 10.79.20.82
Join request for this host:
  Node ID:      6c0e...
  Node name:    langrishe
  Address:      10.79.20.82:8444
  Node key pin: sha256:3f1c...

skep-join-request:1:eyJub2RlX2lkIjoi...:9b2e4c1a0f6d3e57

On a member of the cluster, compare the pin above with the one this host shows on its own console
("skep-cluster status", line "Node key pin"), then admit it, as root:
  skep-cluster admit skep-join-request:1:eyJub2RlX2lkIjoi...:9b2e4c1a0f6d3e57
The admission it prints is valid for 30 minutes.
```

`join-request` stops and starts `skep_cluster` once (it reads the store
with the service stopped), opens port 8444 on the address, and refuses on
a host that is already clustered or has guests.

## 2. On a member: compare the pin, then admit

**Compare the pin in the request with `skep-cluster status` on the new
host's own console** (not from the same copy you were sent). An
administrator tricked into admitting someone else's request lets that key
join.

```
# skep-cluster admit skep-join-request:1:...
Admitted langrishe (node ID 6c0e..., address 10.79.20.82:8444)
  pin sha256:3f1c...
  until 2026-11-24T19:02:11Z (operation 1d4f...).

Admission (nothing in it is secret):

skep-admission:1:eyJjbHVzdGVyX2lkIjoi...:0c7d5a2b9e14f386

On langrishe, as root:
  skep-cluster join skep-admission:1:...
To withdraw it before it is used:
  skep-cluster admit --withdraw langrishe
```

`admit` refuses a request whose node ID, name, address or pin a member or
another pending admission already has, and refuses on a node without a
listen address. On a member that is not the leader it is passed to the
leader. With too few voters running it is not committed and says so.

The admission expires after 30 minutes. `skep-cluster status` lists the
pending admissions; an expired one disappears from every member at once
(by a log entry the leader writes).

## 3. On the new host: join

```
# skep-cluster join skep-admission:1:...
This host will join the cluster
  Cluster ID: 61d2a433-...
with the members
  smith                e894...  10.79.20.81:8444
                       pin sha256:2a50...
2 guests of this host join with it; their names must be free in the cluster (a name already taken there refuses the join).
Its own one-node cluster is moved aside.
This host's guests join with it: 0 VMs and 2 jails.
  Jails: j1 j2
This host's users (name, role):
  andy admin
The cluster's users replace them: these accounts exist here after the join only if the cluster has them, and every session on this host ends.
Join cluster 61d2a433-...? Type yes to continue: yes
```

Without a terminal (a script), give the cluster ID instead of answering:
`skep-cluster join -cluster-id 61d2a433-... skep-admission:1:...`. It
must equal the admission's. There is no "yes to everything" flag.

A host in maintenance mode is refused before the admission is read: clear
it first (`skepctl cluster maintenance off NAME`).

After the confirmation `join` sets the agent's drain (no new task is
accepted on the host from the confirmation until the service has been
started again after the join call; `GET /internal/v1/drain` shows it),
waits for the agent's unfinished tasks (`-task-wait`, default
60 s), reads the guest list again (that list joins; if it changed, the
new counts are printed), stops `skep_cluster`, moves the host's one-node
state into `/var/db/skep/cluster/standalone.<UTC time>/`, calls the
cluster, starts the service again, and clears the drain at once, before
it prints the outcome and waits for the member entry: the drain is needed
only until the call is made, since the service, back with the join's
state, refuses guest writes ("this node is joining"). A refusal after
the drain was set says "the drain was set and cleared; nothing else was
changed". If the command is killed, the drain expires by itself after 60
seconds.

- **If the join fails before the cluster added the host** (wrong or stale
  admission, every member unreachable, refused), it says so, lists each
  attempt, and the one-node cluster is back with the same cluster ID and
  pin:

  ```
  The join failed before the cluster added this node:
    smith (10.79.20.81:8444): TLS handshake with 10.79.20.81:8444 failed: ...
  Nothing was written in the cluster. This host's one-node cluster is back (pin sha256:3f1c...).
  ```

- **Once the cluster has added it**, or when the call was sent and no
  answer came, the join is past its point of no return:

  ```
  The cluster accepted this node (cluster 61d2a433-...).
  The join is past its point of no return: the one-node state stays moved aside (standalone.20261124T183211Z)
  and skep-cluster keeps working with the admission's members until it has joined.
  To give it up: on a member, "skep-cluster remove langrishe"; then here "skep-cluster join --abandon".
  This node has applied its member entry: state joining.
  It is a non-voter until it has caught up and every member has applied its entry;
  "skep-cluster health" on any member names the member being waited for.
  ```

The new host first receives the cluster's data as a non-voter. It becomes
a voter when it has caught up **and every member** has applied its entry.
With a member down, the join waits until that member is back; `skep-cluster
health` on every member says which one. When it is a member, the moved-aside
state is deleted.

## Joining a host that has guests

A host's VMs and jails join with it (at most 1000): the cluster's
inventory lists them, owned by the new member, from the moment the
cluster adds it. Their names must be free in the cluster: VM names and
jail names are each unique in the cluster.

- **A name conflict** refuses the join before the cluster adds the host,
  and the host's one-node cluster is back:

  ```
  The join failed before the cluster added this node:
    smith.greenbean.org: refused: the container name "web1" belongs to a guest of node star
  Nothing was written in the cluster. This host's one-node cluster is back (pin sha256:d644...).
  skep-cluster: join failed: smith.greenbean.org: refused: the container name "web1" belongs to a guest of node star
  ```

  It names the first guest of this host whose name is taken and the node
  that holds it, nothing else of the cluster. **A guest cannot be
  renamed:** delete one of the two guests (on this host through its own
  API, or the other on its node), then run `join` again with the same
  admission while it is valid (30 minutes; otherwise ask for a new one).
- **While it is joining** (until every member has applied its entry and
  it is a voter) the host's API has no quorum: reads and start, stop and
  restart of its guests only. Its guest writes are refused (`this node is
  joining`). A guest deleted on it meanwhile leaves the inventory once it
  is a member (its reconciliation).
- **To give up** a join with guests: on a member `skep-cluster remove
  --forget-guests NAME` (the command prints it), then `skep-cluster join
  --abandon` on the host, whose own inventory lists its guests again.
- Limits: at most 1000 guests and 160 KiB of names (far beyond what the
  agents' 63-byte names reach); a host with more cannot join in 0.2.

## Check

On any member:

```
# skep-cluster status
...
Members (2):
  langrishe  6c0e...  member, voter  10.79.20.82:8444  sha256:3f1c...
  smith      e894...  member, voter  10.79.20.81:8444  sha256:2a50...
Health:        ok
```

## Removing a node

On any member, as root (here: removing `star`):

```
# skep-cluster remove star
Removing star (node ID 2a09...) from cluster ff71... (operation 5c1e...): the first entry is committed.
The leader removes it from the Raft configuration, then removes its member entry; it does that by itself.
star is removed: no member pins its key any more once each has applied the removal.
Every member has applied the removal.
On star, as root, before it can join a cluster again:
  skep-cluster leave --wipe
```

- The removal is three records: an entry that marks the member
  `removing`, its removal from the Raft configuration, and an entry that
  removes its member entry and pin. The command writes the first; the
  leader does the other two, and a new leader finishes what the last one
  left. Nothing needs to be run again.
- **Removing the leader** works the same way: it hands the leadership to
  another voter first (the output starts with "This node was the leader:
  it handed the leadership over first."). If the hand-over fails, nothing
  is written and the command says so.
- The removed node is refused by every member as soon as the
  configuration without it reaches them. It is told (best effort), or
  finds out from its own log, shuts its cluster connections and its
  listener, and `skep-cluster status` and `health` there say:

  ```
  REMOVED:       from cluster ff71..., notice from smith.greenbean.org, confirmed by 2 members refusing this key (2026-11-25T03:10:11Z)
  Run "skep-cluster leave --wipe" as root (after removing this node on a member, if that was not done).
  ```

  A notice is believed only after the node has checked it: it asks the
  other members, with its own key, and acts only if at least one answers
  and none still accepts the key (otherwise it drops the notice after
  three tries, 2 s apart). A node that was joining is told to run
  `skep-cluster join --abandon` instead, which puts its one-node cluster
  back.

  Its guests keep running. It cannot join again until it is wiped.
- **A member that owns guests or name reservations** is refused, naming
  what it owns and the command:

  ```
  skep-cluster: skep-cluster answered 409 refused: the leader smith.greenbean.org answered: blazanov.greenbean.org owns 2 guests
  and 0 name reservations in the inventory; it cannot be removed while it owns any. To remove it and make the cluster forget
  them, run "skep-cluster remove --forget-guests blazanov.greenbean.org" as root on a member. Nothing was written
  ```

  With `--forget-guests` the command lists them and asks for their
  number:

  ```
  # skep-cluster remove --forget-guests blazanov.greenbean.org
  blazanov.greenbean.org owns 2 guests and 0 name reservations in the cluster's inventory:
    container j1  5b0e...
    container j2  9c41...
  The cluster forgets these entries. The guests themselves are not touched: they keep running on blazanov.greenbean.org.
  After "skep-cluster leave --wipe" there, that host lists them in its own inventory again.
  Type the number of entries to forget (2) to confirm: 2
  Removing blazanov.greenbean.org ...
  ```

  Without a terminal give `-forget-count 2`. A wrong number changes
  nothing. If the member's guests changed between the listing and the
  removal, the leader refuses ("confirmed for ..., and it owns ... now;
  nothing was written"): run the command again. The removal's entries
  carry the counts and are audited on every member; the entry that
  removes the member removes its guests and reservations from the
  inventory. **What happens to the guests:** nothing on their host. They
  keep running and its agent still has them; after `skep-cluster leave
  --wipe` there (or `join --abandon` for a host that was joining), that
  host's own inventory lists them again within a minute. `--forget-guests`
  is root's on a member only: the API and `skepctl` answer `409
  cluster_refused` naming the command. **Replicas on other members are not
  touched:** a replica another member holds of one of these guests stays
  there as a left-over replica (it may be the only copy left of a dead
  host's guest); see [Replication between nodes](replication.md).
- **Refusals:** a name that is not a member (`not_found`); a member that is
  already being removed; any member while **another** member is joining
  (remove the joining member, or wait for its join); and a removal after
  which too few of the remaining voters answer:

  ```
  skep-cluster: voters_unanswered: without star the cluster has 2 voters and needs 2 of them for every change,
  but only 1 answered now (no answer from langrishe.greenbean.org): after this removal the cluster would accept
  no changes until they return. Nothing was written. To remove it all the same, run the command again with
  -allow-unanswered and confirm the cluster ID
  ```

  With `-allow-unanswered` the command asks for the cluster ID on the
  terminal (or takes `-cluster-id ID`; there is no "yes" flag). The
  removal then starts, but it **cannot finish** while the member that does
  not answer is down: the configuration without the removed node needs
  it. `skep-cluster health` says what it waits for, and the removal
  finishes by itself when the member returns.
- **A removal while a member is down.** When the removal finishes with a
  member down, the command and `skep-cluster health` on every member name
  the members that have not yet applied it:

  ```
  Members that have not yet applied the removal: langrishe.greenbean.org (no answer since this node started).
  ```

  A member is named as "no answer since this node started" or "applied
  N, the removal is M". A member that has once answered with the
  removal applied is not named again, even when it is down later (each
  node remembers this until it restarts).

  **Rule:** if you removed the node because it is compromised, wipe every
  member that was down during the removal (`skep-cluster leave --wipe` on
  it) before it returns to the network, and join it again. Until it has
  caught up it still trusts the removed node's key (ADR 0013 amendment 1,
  point 6).
- A pending admission is withdrawn when a removal starts: admit the host
  again afterwards. **No admission while a member is being removed:**
  `admit` is refused (`refused`, naming the member being removed) until
  the removal has finished, because the admission would list that member
  and the joining host would accept its key.

## Wiping a node: leave --wipe

On the node itself, as root. Remove it on a member first if it is still
a member (the command reminds you).

```
# skep-cluster leave --wipe
This wipes the cluster state of this node (star, node ID 2a09...):
  cluster ff71..., node key pin sha256:8b32...
It becomes a one-node cluster with a new cluster ID and a new node key, and no listener.
Wipe this node's cluster state?
Type the cluster ID (ff71...) to confirm: ff71...
This node is a one-node cluster again.
  Cluster ID:   4d0c...
  Node key pin: sha256:91ae... (new)
  Listener:     none (no network port)
skep-api's node-to-node key (API key) was removed; a new one is made when this host gets a listen address again.
If it has not been removed on a member of its old cluster yet, remove it there, as root:
  skep-cluster remove star
To join a cluster again: skep-cluster join-request -address ADDR
This host has no users now: nobody can log in to skep-api until an administrator is created.
skep-api takes up to about a minute to follow the new one-node cluster. When "skep-api admin list" prints no user,
create one, as root (before that it answers "already exists"):
  skep-api admin create --username NAME
```

Nobody can log in until an administrator is created. `skep-api` takes up
to about a minute to follow the new one-node cluster: when
`skep-api admin list` prints no user, run
`skep-api admin create --username NAME`; before that it answers
"already exists" and changes nothing.

Without a terminal give `-cluster-id ID` (the current cluster ID). The
command asks for the confirmation **before** it stops `skep_cluster`, so a
wrong or missing cluster ID stops nothing; it then stops and starts
`skep_cluster` itself. The exception: when the files cannot tell the
cluster ID (only the Raft store can), `skep_cluster` is stopped first, the ID
is read from the store, and a wrong or missing confirmation then starts
it again. It keeps the node ID and
makes a **new key**, so the old pin is never valid again. `skep-api`'s
node-to-node key is removed too (step 8e-2b); a new one, with a new API
pin, is made when the host gets a listen address again. A host in
maintenance mode leaves it (step 8f-2). If it is
interrupted (a crash, a reboot), `skep_cluster` refuses to start until you
run `skep-cluster leave --wipe` again; the second run finishes the wipe
without asking.

## Giving up a join: join --abandon

A join that is past its point of no return (the cluster added the node,
or the outcome is unknown) is not undone by the join command. To give it
up:

1. On a member, remove the node if it is listed (`skep-cluster status`
   there): `skep-cluster remove langrishe`.
2. On the node, as root:

   ```
   # skep-cluster join --abandon
     smith.greenbean.org (e894..., 10.79.20.81:8444): answers and refuses this key (...)
     star (2a09..., 10.79.20.83:8444): answers and refuses this key (...)
   The join is given up: this host's one-node cluster is back (pin sha256:3f1c...).
   ```

It asks every node of the admission and of the cluster's answer whether
it still accepts this host's key, and puts the one-node state back only if
at least one answers and none accepts it. Otherwise it changes nothing:

```
Refused: smith.greenbean.org still accept(s) this host's key, so the cluster still counts this host.
On smith.greenbean.org, as root, remove this host first:
  skep-cluster remove langrishe
then run "skep-cluster join --abandon" here again.
```

or, when nobody answers, "Run it again when at least one member is
reachable." On a host without a join in progress it refuses ("this host
has no join in progress"). When `join.json` names no moved-aside one-node
state that still exists, it refuses and changes nothing: the one-node
state is gone, and `skep-cluster leave --wipe` is the way out. These
refusals come before `skep_cluster` is stopped: it keeps running. If it is interrupted after it decided,
`skep_cluster` refuses to start until you run it again; the second run
finishes without asking the members.

If members rotated their keys after this host's admission, nobody answers
the abandon's probes (the host only knows the old pins); `skep-cluster
leave --wipe` is then the way out.

## Closing the listener: listen -none

A host that ran `skep-cluster listen` or `join-request` and is still alone
can close port 8444 again, as root:

```
# skep-cluster listen -none
skep-cluster no longer listens on 10.79.20.83:8444: no network port is open, and "skep-cluster admit" is refused.
To listen again: skep-cluster listen -address ADDR
```

It is refused on a node that is not alone in its cluster, that has a
pending admission (withdraw it first), that is joining, or that was
removed; when the running service already shows that, the refusal comes
without stopping `skep_cluster`. Otherwise it stops and starts
`skep_cluster`.

## Rotating a node key: key rotate

Every Skep node in the cluster must run a build with key rotation (0.2,
step 8b-2b or later) before the first rotation: an older build stops its
state machine at the new entries. On the node whose key is to change, as
root:

```
# skep-cluster key rotate
Rotating this node's key:
  old pin: sha256:2a50...
  new pin: sha256:7c41...
The leader added the new pin (log index 131). Every member now accepts both keys as this node.
Done: this node's pin is sha256:7c41... on its applied membership; the old pin is no longer accepted.
```

Nothing is stopped. The node switches to its new key once every member
has applied the new pin (and only once the switch is on disk: the data
directory's fsync must succeed), and the leader drops the old pin once it
has seen the node use the new key; a later connection with the old key
does not undo that. The command waits up to 2 minutes
(`-wait D`) and exits 0 when the old pin is gone; it exits 3 when the
wait ends first and says what the rotation waits for. During a rotation,
`skep-cluster status` shows the member's `next pin` and which key it was
last seen using, and `skep-cluster health` on every member shows
`key_rotation` (a warning). One rotation runs in the cluster at a time;
none is started while an admission is pending or a member is joining, and
`admit`, `join-request`, `join` and `listen -none` are refused while one
runs.

**A member is down.** The rotation waits for it (it must apply the new
pin before the node switches) and finishes by itself when it returns. If
it will not return, remove it (`skep-cluster remove NAME`): a removal is
allowed during a rotation, and the rotation then finishes. Or abort:

```
# skep-cluster key rotate --abort
```

An abort drops the next pin and deletes the next key; the pin stays. It
is refused once `node.key` on disk has the new key, or `node.key.next` is
gone (`409 refused`): the rotation then ends by itself.

**The leader refuses the rotation.** `key rotate` prints the refusal and
its reason, and the rotation is aborted: the node asks the leader to end
it keeping the old key, and deletes the next key only once the leader has
confirmed (it asks again every 10 s while the leader cannot be reached;
`skep-cluster status` shows phase `aborting`). Nothing is deleted on the
refusal alone, because after a change of leader an earlier attempt's
entry may still apply.

If a node's key may have been **stolen**, do not rely on a rotation:
remove the node, or wipe it (`leave --wipe`) and join it again.

## Replacing skep-api's node-to-node key: key rotate --api

On a member, as root, when a node's **API key** (port 8445, the API pin in
`skep-cluster status`) may have been stolen, or as routine:

```
# skep-cluster key rotate --api
Replacing skep-api's node-to-node key:
  old pin: sha256:35f2...
  new pin: sha256:90be...
For a second or two requests forwarded to or from this node answer "node unreachable", and open consoles through it close.
Done: this node's API pin is sha256:90be...; the old key is no longer accepted by any member that has applied the change.
```

It needs **quorum** and `skep_api` running here (since step 8g-1 a member
that is down no longer holds it back). Without quorum it waits (exit 3
after `-wait`, 2 minutes by default), the old key stays in use, forwarding
goes on, and the health check `node_forwarding` says "a new API node key
waits to be registered" with the last answer. Nothing more is needed: it
finishes by itself once quorum is back.
There is **no abort**, and a second `key rotate --api` is refused while
one waits. `skep-api nodekey status` (root or `skep`) shows the key in use
and a waiting one. Do not delete the files by hand: with `node.key` gone
`skep-api` makes another key, and with another key in its place it stops
forwarding until it is restarted.

When the health check `node_forwarding` says **"the new API node key
cannot be used, the current one stays in use"**, the host usually lost
power while the new key was written, and `node.key.next` is no key.
Forwarding goes on with the current key. Wait a minute after the file was
written and run `key rotate --api` again: it replaces the unfinished file
(`replaced_unfinished_next` in the access audit; `skep-api nodekey rotate`
run by itself also says so on stderr). Earlier it is refused with "try
again in a minute". A valid waiting key is never replaced. The command
also refuses a `node.key.next` that is not a regular file,
cannot be read, is larger than 64 KiB or is dated in the future, and says
which; that is not Skep's doing, so find out where it came from first.

With a `skep-api` from before step 8e-2b next to a newer `skep-cluster`,
`key rotate --api` ends with `unexpected argument "nodekey"` and nothing
is changed; `leave --wipe` stops there too, with the service stopped.
`skep-setup upgrade` installs both together; then run the command again.

The old key is refused at once by every member that applied the change,
so this does answer a stolen API key. A member that was down during the
change must be wiped (`leave --wipe`) before it returns. A host that is
still compromised has the new key too: clean it first.

## Backing up the cluster store: skep-cluster db backup

As root, on any member, with the service running:

```sh
skep-cluster db backup             # -> /var/db/skep/backup/<build>-<time>/cluster-store.json
```

`skep-setup upgrade` takes the same copy, next to `agent.db` and `api.db`.
The command deletes no backup unless you give `-keep N`: then it keeps
the newest N backup directories in `/var/db/skep/backup`, this one
included, and deletes the older ones, **also `skep-setup upgrade`'s**,
which share the directory (a bare `db backup` deleted all but 3 until
2026-12-04; the lab lost 39 upgrade backups that way). `-dir DIR` writes
into a given directory directly inside `/var/db/skep/backup`. Nothing is
overwritten, and taking a backup changes nothing in the cluster.

**The copy holds every user's password hash**, the members with their
pins, the guest inventory and pending admissions. It holds no private key.
Only root can take it and read it (`0600`). Keep copies off the host as
you would keep `api.db`.

A follower's copy is as good as the leader's, as of the index it prints.
On a node that has just been started without quorum the copy can be older
(the last Raft snapshot). The command does not refuse it: when the node has
no leader, its state machine is not up to date, or its status cannot be
read, it prints a warning line after the file's line and still exits 0.
Compare the index with another member's. A node that was removed or is
joining refuses.

With `skep_cluster` stopped, `skep-cluster db backup -offline` reads the
store instead. It works only on a host that is alone in its cluster: a
stopped member's last log entries may never have been committed, so start
the service or take the backup on another member.

Exit codes: 0 written; 1 refused or failed; 3 the running service cannot
hand out a backup now (an older build, or a stopped state machine); 4
`skep_cluster` is not running.

The copy is restored with `skep-cluster db restore` (below).

## When a majority is lost for good: skep-cluster recover

A cluster without quorum commits nothing, not even the removal of the lost
hosts. When the lost hosts are **known to be gone for good** (destroyed,
reinstalled, never coming back), `skep-cluster recover` makes the
survivors a cluster again. Never use it for a host that is only
unreachable: if you recover both halves of a split, you make two clusters,
and Skep cannot join them back together.

The commands and output below are from the step 8g-2 lab (2026-12-04,
build `0.1.0+2088e85`): a cluster of four voters, smith, langrishe, star
and blazanov, lost star and blazanov; smith and langrishe survived.
Without a terminal (over ssh, in a script) every command takes its
`-cluster-id`.

On **every surviving host**, as root, first stop the service and check:

```
# service skep_cluster stop
# skep-cluster recover -check --keep smith.greenbean.org,langrishe.greenbean.org --drop star,blazanov.greenbean.org
Cluster: ff712cb0-58a7-41ba-87cf-4bff6b1579d0
Epoch: 2, after the recover 3
NAME                             NODE ID                              STATE     LIST  GUESTS/RESERVATIONS
star                             2a098aca-9d7a-4c10-9b79-3850c7acec79 member    drop  0/0
langrishe.greenbean.org          4ae4a218-b2b0-477d-b8c5-f378cd84229b member    keep  0/0
smith.greenbean.org              e8944569-ddf8-4830-8f99-4adee0a02d57 member    keep  0/0
blazanov.greenbean.org           f556fe86-d9ae-4885-85bc-2a7f8f5988d3 member    drop  0/0
Stored Raft configuration: e894… voter, 4ae4… voter, 2a09… voter, f556… voter
Position: term 70 index 520
Fingerprint: 4824-7573-b15c-5826
Every kept host must print this fingerprint before any is started. Nothing was changed.
```

(Builds after `2088e85` print one more line after the fingerprint, the
step about the dropped hosts below: "Before you start any kept host, stop
skep_cluster on every dropped host and keep it stopped (sysrc
skep_cluster_enable=NO), or power it off: dropped hosts that are a
majority of the old cluster elect a leader of it again." The command
without `-check` prints it before it asks for the cluster ID.)

Every member is named once: in `--keep` the surviving hosts, in `--drop`
the lost ones (a member's name or node ID). A host that was joining can
only be dropped. `-check` prints the members with their guests and
reservations, the position (the term and index of the last entry stored
on this host) and a **fingerprint**, and changes nothing (in the lab the
data directory's files and the hash of `state/raft.db` were the same
before and after).

Compare the fingerprint on every kept host. They must be equal before you
go on: a different fingerprint means a different last stored entry or
different lists. In the lab langrishe printed the same two lines as
smith; the same check on langrishe with other lists (`--keep
langrishe.greenbean.org --drop smith.greenbean.org,star,blazanov.greenbean.org`)
printed `Fingerprint: dfdc-9d45-754c-a366`. Then, on each kept host:

```
# skep-cluster recover --keep smith.greenbean.org,langrishe.greenbean.org --drop star,blazanov.greenbean.org -cluster-id ff712cb0-58a7-41ba-87cf-4bff6b1579d0
(the table, as with -check)
Position: term 70 index 520
Fingerprint: 4824-7573-b15c-5826
Entries stored on this host and not yet committed become committed.
A dropped node must be gone for good, and must be wiped ("skep-cluster leave --wipe") before it returns: recovering both halves of a split makes two clusters.
Recovered: cluster ff712cb0-58a7-41ba-87cf-4bff6b1579d0, epoch 3, fingerprint 4824-7573-b15c-5826.
Compare the fingerprint on every kept host, then start skep_cluster on each: service skep_cluster start
```

With a terminal and no `-cluster-id` it asks you to type the cluster ID.
It writes `recover.started` to the cluster audit and a syslog line
(`skep-cluster recover started: cluster=… keep=… drop=… old_epoch=2
new_epoch=3 position=70/520 fingerprint=4824-7573-b15c-5826
operator=root`; the lab's build wrote `operator=local:0`), and recovers:
the kept hosts become the only voters, entries stored on this host and
not yet committed become committed, and the membership epoch goes up by
one. It never starts the service.

**Before you start any kept host, stop every dropped host's
`skep_cluster` and keep it stopped**, on each dropped host that still
runs:

```
# service skep_cluster stop
# sysrc skep_cluster_enable=NO
```

or power the host off. A dropped host is wiped (`skep-cluster leave
--wipe`) before its `skep_cluster` runs again. Dropped hosts that are a
majority of the old Raft configuration, started on their old state, elect
a leader of the old cluster again under the same cluster ID, and nothing
warns on their side (lab case C6, 2026-12-04: langrishe and star elected
star, whose health said `ok`). Skep has no fencing of the dropped hosts
yet.

When every kept host has finished, and every dropped host is stopped or
off, start the kept hosts:

```
# service skep_cluster start
# skep-cluster status
...
Raft:          leader, term 71, commit 526, last 526
Epoch:         3
Members (2):
  langrishe.greenbean.org  4ae4…  member, voter  10.79.20.82:8444  sha256:895a…
  smith.greenbean.org      e894…  member, voter  10.79.20.81:8444  sha256:c322…
Health:        ok
```

In the lab the two kept hosts had a leader, and the dropped hosts were
removed, 7.6 s after the start commands.

**Afterwards.** The leader removes each dropped host that owns no guests
and no name reservations by itself (cluster audit: `member.removing`,
actor `system`, operation `dropped:<node ID>:<epoch>`, then
`member.removed`). A dropped host that owns some is named by the health
check `dropped` of `skep-cluster status` (not by `skep-api`'s health). In
the lab, after smith was recovered alone with star dropped:

```
Health:        degraded
  dropped: degraded: star was dropped by a recover or restore and owns 1 guests and 0 name reservations: run "skep-cluster remove --forget-guests star" as root on a member. Until then a join's promotion and a key rotation wait for it
```

Remove it on a member once you know what happens to its guests (without
a terminal, `-forget-count` confirms the number of entries it forgets):

```
# skep-cluster remove --forget-guests -forget-count 1 star
```

**A dropped host that comes back** is refused by the kept hosts: they
log `node … is not a server in the Raft configuration` (or, after its
removal, `the client key is not pinned in the cluster membership`). Wipe
it and join it again (sections 1 to 3):

```
# skep-cluster leave --wipe -cluster-id ff712cb0-58a7-41ba-87cf-4bff6b1579d0
# skep-cluster join-request -address 10.79.20.83
```

**Dropped hosts that come back together can form the old cluster.** In
the lab smith was recovered alone, and langrishe and star (two of the
three voters of the old configuration) were then started on their old
state: they elected star leader of the old cluster at the old epoch, with
the same cluster ID, and star's health said `ok`. smith refused both.
Nothing tells you this happened: never start a dropped host before it is
wiped.

**If recover stops halfway** (a crash, a power loss), `recover.json`
stays in `/var/db/skep/cluster`. The service refuses to start ("recover did
not finish; run it again with the same lists"), and so do `init`, `join`,
`listen`, `key rotate`, `leave --wipe` and `db restore`. Run the same
`recover` command again: it finishes with the same fingerprint.

Refusals change nothing: with the service running ("skep_cluster is
running: stop it on this host first …"), a member in neither list ("star
(2a09…) is in neither list: every member is named, in --keep or in
--drop; nothing was changed"), a wrong `-cluster-id` ("refused:
-cluster-id … is not this node's cluster …; nothing was changed"). Exit
code 0 recovered (or `-check` passed); 1 refused or failed.

## Restoring the cluster store: skep-cluster db restore

A restore is disaster recovery, not an undo: it makes **a new cluster**
from a backup, on one host, and every other host joins it again. Restoring
on one member of a running cluster is never right.

On the host you restore on (a member in the backup; its key may be new,
for a reinstalled host), as root, with every host's service stopped. From
the step 8g-2 lab, on smith (the backup was taken there with
`skep-cluster db backup -keep 50`):

```
# service skep_cluster stop
# skep-cluster db restore /var/db/skep/backup/0.1.0+2088e85-20261204T233017Z/cluster-store.json -cluster-id ff712cb0-58a7-41ba-87cf-4bff6b1579d0
Backup /var/db/skep/backup/0.1.0+2088e85-20261204T233017Z/cluster-store.json:
  cluster ff712cb0-58a7-41ba-87cf-4bff6b1579d0, taken on smith.greenbean.org (build 0.1.0+2088e85) at 2026-12-04T23:30:17Z, applied index 537
  3 members, 1 users, 1 guests, 0 name reservations
This restores the backup on this host (smith.greenbean.org):
  - the cluster gets a new cluster ID, and this host is its only voter;
  - every session on this host ends (skep-api replaces its users with the backup's);
  - the present store is kept aside in /var/db/skep/cluster/replaced.<UTC time> (it holds every password hash; removing it is yours);
  - every other host is wiped ("skep-cluster leave --wipe") and joined again.
Restored: new cluster ID a9d16d68-7a6c-472e-ace4-73cc86259509 (the backup's was ff712cb0-58a7-41ba-87cf-4bff6b1579d0), applied index 537.
The store it replaced is /var/db/skep/cluster/replaced.20261204T233217Z: it holds every password hash; no Skep command deletes it.
Start skep_cluster: service skep_cluster start. Then wipe and join every other host.
```

The command checks the file (and its `.sha256` next to it, when there is
one, and the state's own hash), prints the backup's cluster, host, time,
applied index and counts, and asks you to type **the backup's** cluster ID
(or `-cluster-id ID`). Then:

- the cluster gets a new cluster ID and the epoch goes up by one; this host
  is its only voter, with its present key;
- pending admissions are dropped;
- the present store is kept in `/var/db/skep/cluster/replaced.<UTC time>/`
  (`0700`, the `skep-cluster` account's).
  **It holds every password hash, and no Skep command deletes it** (not
  `leave --wipe` either): remove it yourself when you no longer need it.

Then start the service:

```
# service skep_cluster start
```

In the lab smith was the leader of `a9d16d68…` at epoch 4 (the backup's 3
plus one) 2.8 s after the start; the leader had removed langrishe (it
owned nothing in the backup) 4.0 s after it, and `dropped` named star (it
owned a jail in the backup); `skep-cluster remove --forget-guests
-forget-count 1 star` removed it. `skep-api` on this host sees the new
cluster ID and replaces its users with the backup's: every session ends
(the lab's earlier session was refused 0.6 s after the start), and users
log in with the passwords they had in the backup (a user created after
the backup is gone). Replication settings are the backup's too: replicas
on the members are not touched by a restore, and a replication set after
the backup must be set again (its replica stays on its target as a
left-over replica until then; see [Replication between
nodes](replication.md)). `skep-api`'s health check `node_forwarding` was `ok`
at its first read, 1.7 s after the start (the backup holds this node's
API pin).

On each other host, wipe it with the cluster ID it still has (the old
one) and join it again (sections 1 to 3), here langrishe; its guests join
with it:

```
# skep-cluster leave --wipe -cluster-id ff712cb0-58a7-41ba-87cf-4bff6b1579d0
# skep-cluster join-request -address 10.79.20.82
(on smith) # skep-cluster admit skep-join-request:1:…
# skep-cluster join -cluster-id a9d16d68-7a6c-472e-ace4-73cc86259509 skep-admission:1:…
```

Refusals change nothing: the service running; a host that is not a member
in the backup ("this host (node ID f556…) is not a member in this backup of
cluster ff712cb0…: a backup is restored only onto a node that is a member
in it; nothing was changed"); a changed state ("the backup's state does not
match its state_sha256; nothing was changed"); a wrong `-cluster-id`
("refused: -cluster-id … is not the backup's cluster ID …; nothing was
changed"). Exit code 0 restored; 1 refused or failed.

After the confirmation, before it changes anything, the command writes
a syslog line at `daemon.notice` (`skep-cluster db restore started:
cluster=<the backup's cluster ID> backup_node=<the host it was taken on>
applied_index=… state_sha256=… operator=root`; a failed write is a
warning), and the cluster audit's `node.restored` names the operator,
`root`.

**If restore stops halfway**, `restore.json` stays; the service refuses to
start ("restore did not finish"). Run `skep-cluster db restore` again,
without FILE, to finish it.

## Reading the cluster audit

Each node records every replicated entry it applies (or refuses at
apply), with its actor, operation ID and outcome, and its own local steps
(init, join, abandon, removal, wipe, listen address, key rotation), in
`/var/db/skep/cluster/audit/`, as hash-chained JSON lines, one segment per
month. A node's audit of a cluster starts at its join; the members that
were there before have the earlier history. To check it, as root, with
the service running or stopped:

```
# skep-cluster audit verify
Cluster audit:   /var/db/skep/cluster/audit
Records:         57 in 1 segment(s)
Sealed segments: none (a segment is sealed when the next one exists)
Open segment:    audit-00000001.jsonl
First record:    seq 1, 2026-11-25T14:02:11.120Z, audit.started (epoch 1, index 121)
Last record:     seq 57, 2026-11-25T15:40:03.511Z, entry (epoch 1, index 168) member.key_done applied
Highest entry:   epoch 1, index 168
Every hash and every link checks out.
```

It exits 0 when everything checks out and 1 with `BROKEN: <file> line
<n>: <reason>` otherwise (2 for a usage error). The first month boundary
was checked on the lab on 2026-12-03: each member's November segment was
sealed and verified, and its December segment began with the first
record written after the UTC month changed
([results](../../tests/integration/audit/results/december-20261203.md)). `-dir DIR` checks a copy.
A segment that is a symbolic link, a FIFO or anything but a regular file
is a break ("not a regular file"); it is not followed or read.
The audit is written by `skep-cluster` itself, so a compromised node can
rewrite its own audit; compare with another member's. Its first record,
`audit.started`, counts the whole local log at that start, an
uncommitted tail included.

### A broken audit

Nothing more is written to a broken audit, and `skep_cluster` refuses to
start; its error names the break and this procedure. As root:

1. `service skep_cluster stop`
2. `skep-cluster audit verify`: see where it is broken.
3. Move it aside and keep it (use `mv`, which keeps the files' owner):
   `mv /var/db/skep/cluster/audit /var/db/skep/cluster/audit.broken.$(date -u +%Y%m%dT%H%M%SZ)`.
   `skep-cluster audit verify -dir /var/db/skep/cluster/audit.broken.<UTC time>`
   still reads it.
4. `service skep_cluster start`: a new audit begins with `audit.started`.

Compare the broken audit with another member's audit before you discard
anything. `leave --wipe` keeps `audit.broken.*` directories; nothing in
Skep deletes them.

## Clocks

`skep-cluster status` lists each other member's clock offset from this
node (± half the round trip). `skep-cluster health` warns when a member's
offset, less the uncertainty, is over 5 s and reports critical over
15 s; a member running an older build, or not answering, is "not known",
which is no warning. Nothing is refused because of a clock yet. Fix NTP
on the node named.

## A node whose key every member refuses: key_refused

A node that was removed while it was down does not learn it from Raft.
When, three status rounds in a row, every member that answers refuses
its key, `skep-cluster health` on that node shows `key_refused` (a
warning): "every member that answers refuses this node's key; it was
probably removed while it was down". Check with `skep-cluster status` on
a member whether the node is still listed; if it is not, run
`skep-cluster leave --wipe` on the node (or `skep-cluster join --abandon`
if it was joining) and join it again. The warning never shuts anything by
itself.

## Forwarding between nodes (steps 8e-1 to 8e-2b)

On a clustered node `skep-api` opens a second port, **8445**, on the
cluster's listen address (the address `skep-cluster listen` or
`join-request` gave); a single host opens nothing. Open 8445 between the
members as you opened 8444; it is for the nodes only, never for users or
browsers. `skep-cluster status` and `skepctl cluster show` list each
member's **API pin**, which its `skep-api` registers by itself shortly
after the node becomes a member (with quorum; every member must run step
8f-2 or later, see [upgrading](../installation/upgrading.md); the health
check `node_forwarding` says what it waits for).

From any node's API or `skepctl`, everything you do with one VM or jail by
its ID reaches the node that owns it: reading it, changing and deleting
it, its power actions, snapshots, clones, a jail's console log and, since step
8e-2b, a VM's serial console. The answer carries `Skep-Node`, the ID of
the node that served it.

**A serial console through another node** is opened like a local one and
needs `vm:console` on both nodes. It ends within a minute when your
password, role or account changes, when either node has no quorum, or when
either node no longer accepts the other's key. The close codes:

| Code | Means | What to do |
|---|---|---|
| 4001 | your session ended, or your account was changed, disabled or lost `vm:console` | log in again |
| 4002 | one of the two nodes has no quorum, or your session is degraded | wait for quorum; log in again |
| 4003 | the connection between the two nodes ended: one `skep-api` or the network between the nodes stopped, or a node's API key was replaced | open the console again |

A node serves at most 8 consoles to one other node and 64 in all; more are
refused (`503 node_unreachable`, `details.reason` `busy`). Both nodes'
access audits and the VM's node's agent audit record the console.

To ask another node about itself, add `?node=NAME` or `?node=NODE_ID` to
the request: its system document, tasks, VM and jail lists, pools,
datasets, media, templates and metrics (`skepctl system --node NAME`, `tasks
list --node NAME`, `vm list --node NAME`; `skepctl` adds it by itself when
it waits for a task). Its hardware is `/api/v1/nodes/NODE_ID/hardware`
(`skepctl hardware --node NAME`). NAME is the member's name in `skepctl
cluster show`; a node's own ID is served there even while its
`skep-cluster` is stopped. Without `?node=` the node you talk to answers
for itself: **lists are one node's, they are never merged** (`skepctl
cluster guests` lists every guest with its node). Login, users, roles,
audit and cluster requests always stay on the node you talk to.

**Creating on another node:** `POST /api/v1/vms?node=NAME` or
`/containers?node=NAME`, or `skepctl vm create --node NAME`. The named
node checks your permission and its own quorum, reserves the name and owns
the guest; the pool, template, media and bridge names in the request are
that node's. Building and deleting templates with `?node=` works the same
way.

Each node authorizes with its own copy of your role: **keep the roles the
same on every node**.

If the other node has no quorum while yours has, its own `503 no_quorum`
comes back (with `Skep-Node`), and nothing was changed there. If yours has
none, the request is refused before it is sent. For a moment after a
create through one node, another node may answer `404` for the new guest.
While `skep-cluster` is stopped on the node you talk to, another node's
guest is `404` there: ask another node.

When a forward cannot be made the API answers:

| Code | Means | What to do |
|---|---|---|
| `503 node_unreachable` | the owner is down, its `skep-api` is not running or has just restarted, it has not registered its API key yet, it is joining or being removed; `details.outcome` says whether anything may have run (`not_written`, or `unknown` when the request was sent and no answer came) | check `skep-cluster status` and the owner's health; after `unknown`, look at the owner's tasks before trying again |
| `503 node_behind` | the owner has not yet caught up with the latest change of your account (a password or role change) | try again in a few seconds |
| `503 node_clock_skew` | the two nodes' clocks are more than 15 s apart | fix NTP on the nodes (`skep-cluster status` shows the offsets) |
| `503 node_version_mismatch` | the other node's build does not serve this request (a step 8e-1 build forwards only reads, power actions and the task routes; a step 8e-2a build no console) | finish the upgrade of every node |

A write can take up to 50 s before the answer (`skepctl` waits 30 s);
after `unknown`, or if you gave up, look at the other node's tasks before
you repeat it. A client that sends an `Idempotency-Key` can repeat safely.

## What you cannot do yet

- Release a name reservation of a live member by hand, rename a guest, or
  remove a member that owns guests through the API (`--forget-guests` is
  root's command on a member).
- Admit, withdraw, remove, or raise the feature level through the web
  interface (`skepctl` and the API can; the cluster page names the
  commands). Maintenance can be set there ("In the web interface" below).
- See the lists of several members merged in one page of the web
  interface: the node selector shows one member at a time.
- Set or clear maintenance as root on the host.
- Join a host into a cluster whose feature level is above 1 (no build has
  such a level yet).
- Change the address of a clustered node.

## Maintenance mode (step 8f-2)

Before you work on a node, put it into maintenance:

```
skepctl cluster maintenance on smith.greenbean.org
skepctl cluster show                                  # MAINTENANCE since ...
skepctl cluster maintenance off smith.greenbean.org
```

(`POST` and `DELETE /api/v1/cluster/members/{name}/maintenance`, permission
`cluster:manage`, through any member, with the member's full name.) The
flag is replicated; the node's own `skep-api` applies it to its agent within
seconds, and the agent keeps it in `agent.db`, so it survives restarts of
either and an upgrade. It ends only when you clear it.

**What the node still does:** stop a VM (`vm.stop`, `vm.force_stop`) or a
jail (`container.stop`), cancel a task, answer reads and consoles, finish
running tasks, and run the agent's own housekeeping (the discovery refresh,
retention). Every other new task is `503 node_draining` with the reason
`maintenance` and `since`: a start, a restart, a create, a delete, a
snapshot. A restart is refused: stop the guest. Nothing is stopped by
setting it.

**It needs quorum.** Since step 8g-1 a member that is down or does not
answer no longer holds it back (step 8f-2 needed every member's answer): with
three nodes, one may be stopped while you set or clear maintenance on
another.

**Without quorum, or with `skep_cluster` stopped,** a node keeps the value
its agent has saved. After `outcome` `unknown`, look at `skepctl cluster
show`; do not repeat the call blindly.

**Health.** The agent's check `maintenance` says since when; `skep-api`'s
`cluster_maintenance` says when the cluster's flag and the agent's have
differed for more than 10 s.

**Upgrade.** `skep-setup upgrade` says that the node stays in maintenance,
and **ends with exit code 0**: the agent's health is `degraded` in
maintenance, and when the check `maintenance` is the only one that reports a
problem the upgrade prints "agent health: degraded only by maintenance mode:
accepted (the node stays in maintenance)" and goes on to its last steps. Any
other problem in the agent's health still ends it with exit code 4. The node
is still in maintenance afterwards; clear it when you are ready.

**Join, wipe, removal.** `skep-cluster join` is refused while the host is in
maintenance: clear it first. `leave --wipe` ends it: the new one-node
cluster has no flag, and `skep-api` clears the agent's within a minute. A
member removed while in maintenance stays in maintenance on its own host
until `leave --wipe`.

**Going back to an earlier package:** see
[Upgrading a host](../installation/upgrading.md#to-step-8f-2-or-later-maintenance-mode).

Each change is in the access audit (`cluster.member.maintenance.set`,
`.clear`), in every node's cluster audit (`member.maintenance`, `on` or
`off`, the actor `user:NAME`), and in the node's agent audit
(`node.maintenance.set`, `.cleared`, with `skep-api` as the actor).

## Feature levels (step 8g-1)

A cluster has a **feature level**: which entry types its members may write
to the replicated log. A new build that adds an entry type adds a level;
the cluster writes the new type only once an administrator has raised the
level, and the leader raises it only when every member answers that its
build supports it. A member of an older build therefore never meets an
entry it cannot apply. Every cluster is at level 1 from its creation.
**This build has levels 1 and 2.**

```
# skep-cluster feature-level show
Feature level:  1
This build:     supports up to 2
Members (asked now):
  smith  3f0c...  supports up to 2
  langrishe  9a41...  supports up to 2
  star  c2d8...  supports up to 2
A raise to 2:  accepted: every member supports level 2
```

**Level 2** is for HA and backup (replication, planned moves, automatic
restart, guest backups). In this build level 2 brings a guest's
replication setting and its target's replica state, and a guest's daily
backup job ([Replication](replication.md), [Backups](backups.md#the-daily-backup-job));
below level 2 their routes answer `409` with reason `level`. Planned
moves and automatic restart are not built yet. Within 0.3's development a
build adds its new level-2 entry types to level 2: upgrade every member
before using a new one, because a member of an earlier development build
stops its state machine at an entry type it does not know. The raise is accepted only once every member
runs this build or a later one (a member of an earlier build answers
"supports up to 1" or "does not know feature levels"), and, like every
raise, **it cannot be undone**: after it, no member can go back to an
earlier package, and a host must run this build or a later one to join.

A join into a cluster at level 2 tells the cluster which levels the joining
host's build knows. A host of an earlier build (0.2) is refused, and so is
a host whose build knows fewer levels than the cluster's; nothing is
written and the host's one-node cluster is put back. `skep-cluster join`
ends with one of:

```
join failed: smith: this cluster is at feature level 2; a host must run 0.3 or later to join it: upgrade it; nothing was written
join failed: smith: this host's build knows feature levels up to 1; the cluster is at 2: upgrade it; nothing was written
```

(`smith` is the member that answered.) At level 1 a host of either build
joins as before. A member that cannot apply what the cluster sends it
because of its level (an entry, or a snapshot at a level its build does not
know) stops its state machine and says so in `skep-cluster status` ("STOPPED
at log index ...", with both levels) and in health (`state_machine`);
upgrade it.

A member that runs a build before step 8g-1 shows "unknown: does not know
feature levels: upgrade it"; one that is down shows "unknown: did not
answer: ...". `skep-cluster status` prints the level on one line, and
`GET /api/v1/cluster` and `skepctl cluster show --json` carry
`feature_level` and `max_feature_level` (this node's build).

**Raising** is `skep-cluster feature-level raise N` (root, on any member;
it asks you to type the cluster ID, or takes `-cluster-id ID`), `skepctl
cluster feature-level raise N [--cluster-id ID]`, or `POST
/api/v1/cluster/feature-level {"level":N}` (`cluster:manage`, needs quorum).
**A raise cannot be undone**: once raised, every member must keep a build
that supports the level, and going back to an earlier package is no longer
possible by package alone. The answers:

- the current level: "is at feature level N already: nothing was written";
- a lower level: refused (`409 cluster_refused`), "feature levels only go
  up";
- a level above the leader's build: refused (`409`), naming both;
- a member whose build is too old, that does not know feature levels, or
  that does not answer: refused (`503 no_quorum`, `not_written`), naming the
  first such member. Upgrade it, bring it back, or remove it first;
- otherwise the level is set: the answer names the levels, the log index
  and the operation ID `featurelevel:N:...`.

Each raise is in the access audit (`cluster.feature_level.raise`, with the
levels and the outcome) and in every node's cluster audit
(`cluster.feature_level` with the field `feature_level`). A member whose
build cannot apply a raise (it was down and comes back on an older package)
stops its state machine there and reports it in health; upgrade it.

## The guest inventory (step 8d-1)

The cluster keeps a replicated list of every VM and jail: its ID, kind,
name and the node that owns it (no configuration). VM names and jail names
are each unique in the cluster: a create or a clone first reserves its
name, on any node, and a name another node holds answers `409
vm_name_taken` or `409 container_name_taken` naming that node; the host is
not asked.

```
$ skepctl cluster guests
Cluster ff712cb0-…, guest inventory at index 291 (2 entries)
KIND      NAME   ID          STATE    OWNER                    TASK  SINCE
container web1   2f1c…       present  langrishe.greenbean.org  9a0e… 2026-11-26T…
container db1    -           creating star                     -     2026-11-26T…
```

`creating` is a reserved name whose guest is not in the list yet.
`skep-api` on each node keeps the list in line with its own agent: at
start (and every 5 seconds after that until the cluster answers), every
minute, and every 5 seconds while a create, clone or delete
it accepted runs. A guest made on a host by other means appears within a
minute; a deleted guest's entry goes when the agent says it is gone; a
reservation whose guest never appeared is released after 5 minutes. Two
guests of one kind and name (for example one made on a host directly)
are both listed, and every one but the first is **FLAGGED**: delete one
of them (a guest cannot be renamed).

A guest's owner changes only by a planned move to its replication target
([Moving a guest to another node](moving-guests.md)): one entry,
`guest.owner`, makes the target the owner. While a guest moves or its
activation on the new owner is pending, `guest.remove` and changes of its
replication are refused (`moving`).

**Without quorum**, and for a degraded session even after quorum is back,
a node serves only reads (not the serial console: one already open closes
at its next session check, within a minute), logins and logouts,
start, stop and restart of its VMs and jails, and task cancellation;
everything else answers `503 no_quorum` with `details.reason`
`no_quorum` or `degraded_session`, and every answer carries `Skep-Quorum:
none` while there is no quorum. Log in again once the node has quorum to
leave a degraded session.

**Upgrade every node while no node has a guest**
([upgrading](../installation/upgrading.md#to-step-8d-1-or-later-the-guest-inventory)).

## Through the API and skepctl (step 8c-2)

Admitting a host, withdrawing an admission and removing a member are
open to the public API with the permission `cluster:manage` (only the
built-in `admin` role has it). The cluster view needs `system:read`.
`skepctl` uses the same API:

```
skepctl cluster show                       # GET /api/v1/cluster
skepctl cluster admit 'skep-join-request:...'
skepctl cluster withdraw wu
skepctl cluster remove wu                  # shows wu, asks for the cluster ID
skepctl cluster remove wu --cluster-id ID  # without a terminal
skepctl cluster maintenance on|off wu      # see "Maintenance mode"
```

- **admit** takes the line `skep-cluster join-request` printed on the new
  host (at most 2 KiB) and prints the host's name, node ID, address and
  pin, then the admission and the `skep-cluster join` command to run on
  that host. **Compare the pin with the one the host shows on its own
  console** (`skep-cluster status` there) before you join; if it differs,
  withdraw the admission. The node you send it to needs a listen address:
  without one the API answers `409 cluster_refused` naming `skep-cluster
  listen -address ADDR`, which only root on that host can run.
- **remove** needs the cluster ID typed back (`cluster_id` in the body).
  It is compared on the node that receives the request and again on the
  leader: a different one is `409 cluster_id_mismatch` and nothing is
  written (a node that does not know its cluster ID yet answers `503
  no_quorum`, `not_written`: it is not ready). When too few of the
  remaining voters answer, `409 voters_unanswered`, naming the voters
  that did not answer, nothing written: the API offers no override; root's
  `skep-cluster remove -allow-unanswered` on the host stays the only one.
  The answer can take up to about 90 s. Removing the node whose API you
  use hands the leadership over first (`handed_over`); that API then
  answers `503 no_quorum`, because the node is removed.
- Nothing can be committed without quorum: `503 no_quorum` with
  `details.outcome` `not_written` (no leader, `skep-cluster` not
  reachable, joining, removed) or `unknown` (sent and no answer: check
  `skepctl cluster show`). skep-api never repeats a member operation.
- A **degraded session** (an administrator's login without quorum) cannot
  admit, withdraw or remove, even once quorum is back: `503 no_quorum`,
  `not_written`, "a degraded session cannot change the cluster's
  membership; log in again once this node has quorum", audited as a
  failure. `skepctl cluster show` still works with it.
- Each one is in the access audit (`cluster.admit`,
  `cluster.admit.withdraw`, `cluster.member.remove`, with the node name,
  node ID, operation ID, and on failure the error code and outcome), and
  in every node's cluster audit with the actor `user:NAME`.

## In the web interface

The **Cluster** section (`system:read`) shows the cluster as the node
you are logged in to sees it, refreshed every 10 s:

- the cluster ID, the leader (by name; by node ID when the leader is
  not in the membership this node knows), the epoch, the feature level
  and the highest this build supports, the build, and the health with
  every failing check named;
- the members, in name order: state, voter, a leader mark, maintenance and since when,
  address, the clock offset from this node (a warning above 5 s,
  critical above 15 s, the note when it is unknown), and the key pins
  (`pin`, `next_pin`, `api_pin`) in an expandable row;
- pending admissions with their expiry, what removals and key rotations
  wait for, and the members that have not applied the last removal;
- the cluster's guests (with `vm:read` and `container:read`): kind,
  name, owning node, `present` or `creating`, and a **duplicate name**
  badge for a flagged guest (also on the VM and container pages). Every
  present guest links to its page, whichever node owns it; a guest being
  created has no ID yet and is not linked.

Each state of the node has its own text: no leader known, joining
(phase and message), removed (when and how), the state machine stopped
at an index, `skep-cluster` not answering (`503 no_quorum`), and a
single host that is a cluster of one. The dashboard has a small cluster
card.

With `cluster:manage` the page sets and clears **maintenance** on a
member, behind a confirmation that names the node. The request is sent
once per click and never repeated: after an unknown outcome the page
says so and reads the view again; a `409 cluster_refused` shows the
cluster's reason; a `503 no_quorum` says nothing was written. Admit,
withdraw, remove and the feature-level raise stay with `skepctl
cluster` (the page names the commands).

Two banners appear on every page: one while your session was opened
without quorum (degraded, with its end time; log in again once the
cluster has quorum), and one while the latest answer of `skep-api` said
its node has no quorum (`Skep-Quorum: none`); that one goes with the
first answer without it. No button is disabled for them: a refused
change is shown as refused, with nothing written.

The **node selector** in the top bar (every member, in name order)
shows another member's dashboard, VMs, containers, storage and tasks
through forwarding, and creates a guest on the chosen member; the choice
is in the address (`?node=<name>`). A forward that cannot be made is
shown in plain words naming the member (`node_unreachable`,
`node_behind`, `node_clock_skew`, `node_version_mismatch`), with a
button back to the node you are logged in to; a change whose outcome is
unknown is never repeated. The **Nodes** page lists every member with
the build and health read from it. See [the web interface](web-ui.md).

`GET /api/v1/cluster` gives `leader_id`, `leader_name` and `epoch` for
this (since 0.3); `skepctl cluster show` prints the leader's name and
the epoch.

## Users in a cluster (step 8c-1)

The users are the cluster's: every node's `skep-api` keeps a copy of them
and sends every change through `skep-cluster`, the local `skep-api admin`
commands included. A change therefore needs the cluster's quorum. Without
it, a change answers `503 no_quorum`, only an enabled administrator may
log in (with a degraded session of at most one hour), and a password
changed on the majority still works on the cut-off node until it catches
up; its sessions for that user end then.

A host upgraded from 0.1 keeps its own users until they are imported, and
refuses user changes until then (`503 users_import_pending`). Upgrade
every node first (an older `skep-cluster` stops at the first user entry),
then, on one node only:

```sh
skep-api admin import-users
```

On every other node the cluster has users already: the command lists the
node's own users, says that the cluster's replace them, and does it with
`--yes`. A joining host takes the cluster's users (its confirmation lists
its own); `skep-cluster join` refuses a host whose import is still
pending (run `skep-api admin import-users` first, so that its users are
not lost), and goes on, saying so, when it cannot read that state. After
`leave --wipe` a host has no users until `skep-api admin create` runs
(once `skep-api admin list` prints no user, up to about a minute after
the wipe; before that it answers "already exists").

A node that has lost its leader still applies what its own state machine
holds (a committed part of the log): a user disabled or a password
changed before the leader went away takes effect there, and that user's
sessions end. Changes still answer `503 no_quorum`. If the copy cannot be
applied at all, the `cluster_users` health check says so, and the node
counts as having no quorum until it can.
