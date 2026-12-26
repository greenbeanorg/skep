# Upgrading a host

A host installed from the package (Milestone 10) is upgraded with
`pkg upgrade skep` (from a repository; a package you built yourself, as
every 0.1 and 0.2 package is, with `pkg install -f ./skep-<version>.pkg`)
and then [`skep-setup upgrade`](skep-setup.md#upgrades),
which refuses while agent tasks are pending or running, drains the agent
so no new task is accepted (with an agent of 0.1 it stops `skep_api`
instead), waits up to `-wait` (60 s) for the tasks to finish, backs up both
databases and the cluster store (`skep-agent db backup`, `skep-api db
backup`, `skep-cluster db backup`), restarts the services in order and
checks them. The API-stop path ran
on two lab VMs nested under KVM (`smith` and `langrishe`) on 2026-11-22
([record](../../tests/integration/setup/results/lab-vm-validation-20261122.md),
part 7), not on bare metal. A host installed by hand is upgraded as
below: replace the binaries, prepare the host
for whatever the new release needs, and restart the services in order.
This page has one section per upgrade that needs more than the binaries.

The general steps, as root:

```sh
service skep_api stop
service skep_agent stop
install -o root -g wheel -m 0555 skep-agent skep-api /usr/local/sbin/
install -o root -g wheel -m 0555 skepctl /usr/local/bin/
service skep_agent start       # runs the agent's schema migrations, if any
service skep_api start         # runs the API's
service skep_agent status; service skep_api status
skep-agent -version; skep-api -version
```

Before replacing the binaries, copy `/var/db/skep/agent/agent.db` and
`/var/db/skep/api/api.db` somewhere safe: `skep-agent db backup` and
`skep-api db backup` (from a build that has them) write consistent copies
to `/var/db/skep/backup/` while the services run; otherwise stop the
services, or use `sqlite3 <db> ".backup <file>"`. Migrations only go forward, and an
older binary refuses a newer schema, so that copy is the only way back.

Restart both services: from a build with the version handshake on,
`skep-api` answers `503 agent_version_mismatch` while the agent is
another build.

**Running guests are not stopped by an agent restart.** VMs run under
their own runner processes, which survive it (ADR 0009 decision 7);
jails, their interfaces, and their filters are kernel state. A task that
was pending or running when the agent stopped is marked `interrupted`; it
is never resumed or re-run, and must be resubmitted. `skep-setup upgrade`
refuses rather than do that unless given `-force`; by hand, check
`skepctl tasks list --status pending` and `--status running` (or the
Tasks page) first, and stop `skep_api` before the agent.

## From 0.1 to 0.2

Every 0.1 host is a single host, so this is the single-host path of
[the users' section](#to-step-8c-1-or-later-main-the-unreleased-cluster-preview-the-users-move-into-the-cluster)
below. Build the 0.2 package ([packaging](packaging.md); there is no
repository and no release asset, so `pkg upgrade skep` finds nothing to
do: "Your packages are up to date"), copy it to the host, and as root:

```sh
pkg install -f ./skep-0.2.0.pkg    # adds the skep-cluster account (UID/GID 410)
skep-setup upgrade                 # asks you to type yes; without a terminal: skep-setup upgrade -yes
```

The 0.1 agent cannot be drained, so `skep_api` is stopped while tasks
finish. Then the upgrade backs up both databases into
`/var/db/skep/backup/0.1.0+<commit>-<time>/`, restarts the agent, runs
`skep-cluster init` (a one-node cluster, no network port), adds
`skep_cluster_enable="YES"`, starts `skep_cluster` and `skep_api`, imports
the host's users into the cluster and ends with `upgraded to 0.2.0+...`,
exit 0. The users keep their IDs and passwords, and their sessions stay.
Check with `skep-cluster status` (one member, a leader, `Listener: none`)
and `skep-api admin list --import-state` (`done`). Run on blazanov, a lab
VM nested under KVM, on 2026-12-05
([results](../../tests/integration/release/results/0.2-983b91f-20261205.md)).
Running `skep-setup upgrade` again restarts the services and takes
another backup, and changes nothing else. Going back to 0.1 is at the
end of the users' section.

## From 0.2 to a 0.3 development build: mixed builds and feature level 2

0.3's development builds add [feature level 2](../administration/cluster.md#feature-levels-step-8g-1)
(HA and backup; nothing usable is built on it yet). Upgrade a cluster one
host at a time, the leader last, as for any upgrade. While the cluster is at
level 1 its members may mix 0.2 and a 0.3 development build: nothing new is
written, a 0.2 host can still join, and a host can go back to 0.2 by package
alone.

- **Every member must run the 0.3 build before the level is raised to 2.**
  The raise is refused while a member answers "supports up to 1" or "does
  not know feature levels".
- **A 0.2 host cannot join a cluster at level 2**: the join is refused with
  "this cluster is at feature level 2; a host must run 0.3 or later to join
  it: upgrade it; nothing was written". Upgrade the host first.
- **After the raise there is no way back to 0.2 by package**: a 0.2 member's
  state machine stops at the raise entry, and it cannot read the cluster's
  snapshots. A host goes back only with its backups, or by leaving the
  cluster (`skep-cluster leave --wipe`).

`skep-cluster feature-level show` lists each member's highest level; going
back to 0.2 by package alone works while no member's cluster audit holds a
`cluster.feature_level` entry.

## To a 0.3 development build with replication: `agent.db` migration 0007

The agent adds the `replicas` table to `agent.db` (migration 0007) at its
first start on the new build. `skep-setup upgrade` takes the database
backups first (keep them: `-keep 50`).

- **Going back** to a build without replication needs the `agent.db`
  backup taken before the upgrade: an older agent refuses a database at a
  version it does not know ("migrations: database is at version 7
  (replicas) but this binary only knows 6; refusing to run against a newer
  schema").
- **`replication.pool`** in `agent.json` is optional and Skep never writes
  it. If you set it, remove it before going back: an older agent refuses
  to start with a key it does not know.
- Replicas and replication snapshots a host holds stay on its pools after
  going back; they are under `<pool>/<dataset_root>/replica` and named
  `@skep-repl-<n>`, held with the tag `skep-repl`. Remove them with
  `zfs release` and `zfs destroy` if they are not wanted.

## To a 0.3 development build with restore over the original: `agent.db` migration 0008

The agent adds the `set_aside` table to `agent.db` (migration 0008) at its
first start on the new build. `skep-setup upgrade` takes the database
backups first (keep them: `-keep 50`).

- **Going back** to a build without it needs the `agent.db` backup taken
  before the upgrade: an older agent refuses a database at a version it
  does not know ("migrations: database is at version 8 (set_aside) but
  this binary only knows 7; refusing to run against a newer schema").
- Set-aside copies a host holds stay on its pools after going back; they
  are under `<pool>/<dataset_root>/setaside`, and an older build neither
  lists nor discards them. Discard them before going back
  (`skepctl ha set-aside discard`), or remove them by hand afterwards.

## To a 0.3 development build with the daily backup job

There is no migration. Upgrade **every member** before setting a backup
job: a member on an earlier development build stops its cluster state
machine at the first `guest.backup_job` entry ("entry type … is unknown to
this build") and cannot install a snapshot that holds one, until it is
upgraded too. `skep-setup upgrade` keeps working as before.

- The daily copy of Skep's own state starts on its own on every node with
  a `backup.directory`, at 02:00 UTC unless `backup.daily_hour` says
  otherwise; the first copy is made at the agent's first start at or after
  the hour. Each copy adds a set to `/var/db/skep/backup`, which the three
  programs prune to the newest 50 sets together with the upgrades' sets.
- **Going back** to a build without the daily job: remove
  `backup.daily_hour` from `agent.json` first (an older agent refuses to
  start with a key it does not know). The copies under
  `<backup.directory>/skep-state/` stay; an older build neither lists nor
  deletes them.

## To a 0.3 development build with leases

There is no migration, and every member can be upgraded in the usual order,
one at a time, the leader last.

- **Do not start the upgrade while a guest moves** (`skepctl vm|jail move
  show`). An upgraded node acts on a move only with a lease, and gets one
  once the leader and a majority of the voters run the new build: a move
  that is under way waits until then, with the guest possibly down.
- `skep-cluster status` on an upgraded node says `Lease: not held` until
  then. That is not a fault. A node of the earlier build logs a refused
  operation `lease-renew` or `lease-confirm` about once a second.
- **Going back:** remove `cluster_socket` from `agent.json` first, if you set
  it. Nothing else is kept on disk.

## To a 0.3 development build with backups: `backup.directory`

Nothing changes until you set `backup.directory` in `agent.json`; see
[Backups](../administration/backups.md). There is no `agent.db` migration.

- **Going back** to a build without backups: remove `backup.directory`
  from `agent.json` first. An older agent refuses to start with a key it
  does not know.
- Backup files stay in the directory after going back; an older build
  neither reads nor deletes them.
- **An unsafe backup directory, or a failed copy of Skep's own state,
  does not stop an upgrade.** The agent's health check `backup` is
  `degraded` (not critical) while the directory fails its check or the
  last daily copy of Skep's own state failed. `skep-setup upgrade` accepts
  an agent health degraded by `maintenance` and/or `backup` and nothing
  else, prints one line for each (for `backup`: "agent health: degraded by
  the backup check: accepted; the backup directory or the last copy of
  Skep's own state has a problem (skepctl backup list --node <this node>
  and the node's health say which)"), and exits 0. Fix the directory
  afterwards ([Backups](../administration/backups.md#health)). skep-api's
  check `backup_jobs` is not the agent's, and the upgrade does not read it.
- **Set-aside copies do not stop an upgrade either.** The agent's health
  check `set_aside` is `degraded` (not critical) while the node holds
  copies a restore over the original set aside. `skep-setup upgrade`
  accepts it like `backup`, alone or beside `backup` and `maintenance`,
  prints "agent health: degraded by the set-aside check: accepted;
  set-aside copies wait to be discarded (skepctl ha set-aside list --node
  <this node>)", and exits 0. The upgrade never discards a copy
  ([Set-aside copies](../administration/backups.md#set-aside-copies)).

## To step 8f-1 or later: the drain and the cluster-store backup

Nothing to do by hand; one node at a time, as always. In the **first**
upgrade onto step 8f-1 the running `skep-cluster` is an older build that
cannot hand out a backup: `skep-setup upgrade` says so and takes the copy
right after `skep_cluster` has restarted, before `skep_api`. From then on
all three backups are made before anything is restarted. An upgrade from
0.1 takes the API-stop path, and a host that had no cluster has no cluster
store to back up. The cluster store's copy is restored with
`skep-cluster db restore`; see
[Restoring the cluster store: skep-cluster db restore](../administration/cluster.md#restoring-the-cluster-store-skep-cluster-db-restore).

## To step 8f-2 or later: maintenance mode

Nothing to do by hand; one node at a time. No node can be put into
maintenance until every member runs a build that has it (the leader asks
each of them). `agent.db` gets migration `0006`.

**Before going back to an earlier package, clear maintenance on every
node**: a build before step 8f-2 cannot read a snapshot (format 8) or a
member entry that carries it. Once maintenance was ever set in a cluster
that is not enough: the `member.maintenance` entries are in the log, where
an earlier build's state machine stops at the first one it replays, and its
`skep-cluster audit verify` and its service refuse the audit lines with the
field `maintenance`. Such a node goes back only with its backups, or with
`skep-cluster leave --wipe` and a new join. An earlier `skep-agent` also
refuses the newer `agent.db` schema, as after any migration.

## To step 8g-1 or later: feature levels

**Every member of a cluster must run step 8f-2 or later before any member
runs step 8g-1.** Step 8g-1 removes the guard that held back
`member.api_key` and `member.maintenance` until every member answered; a
build before 8f-2 stops its state machine at `member.maintenance`. Upgrade
to 8f-2 first, one node at a time, then to 8g-1 the same way. A cluster may
mix 8f-2 and 8g-1 while it is at feature level 1.

Nothing else to do by hand. Every cluster is at feature level 1, the only
level this build has; `skep-cluster feature-level show` lists each member's
build. Going back to 8f-2 by package alone works while no
`cluster.feature_level` entry was written, which this build cannot do
(a raise to 1 writes nothing). See
[feature levels](../administration/cluster.md#feature-levels-step-8g-1).

## To step 8d-1 or later: the guest inventory

From step 8d-1 the cluster keeps a replicated inventory of every VM and
jail (ADR 0013 amendment 6). **Upgrade every node of a cluster while no
node of the cluster has a guest**, one node at a time as for 8c-1, and
create nothing until all are upgraded: a `skep-cluster` of an earlier
build stops at the first guest entry (it must never meet one), and the
new `skep-api` writes guest entries by itself — within a minute of its
start it adds every VM and jail its agent has. A cluster that has guests
today has to delete them (or wait for a later step) before its nodes are
upgraded.

A **single host** upgraded from 0.1, or from an earlier step, with VMs or
jails is not affected: it is its own cluster, and after `skep-setup
upgrade` its guests appear in `skepctl cluster guests` within about a
minute, added by `reconciliation`.

Until step 8d-2, a host that has guests cannot join a cluster, and a
member that owns guests cannot be removed (the removal is refused: `409
cluster_refused`).

## To step 8d-2 or later: a join with guests, `remove --forget-guests`

A build before step 8d-2 stops at the entry of a join with guests and at
the entry of a removal that forgets guests (ADR 0013 amendment 7). Upgrade
**every node of a cluster** before the first join of a host that has
guests and before the first `skep-cluster remove --forget-guests`. A
joining host with guests whose cluster has only earlier builds is refused
("unreached") and gets its one-node cluster back. Do not downgrade a host
in the middle of a join with guests: an earlier build cannot read its
`join.json`.

## To step 8c-1 or later (main, the unreleased cluster preview): the users move into the cluster

From step 8c-1 the users are `skep-cluster`'s (ADR 0013 amendment 4).
Migration `api/0006` keeps a host's own users and marks them
**pending**: logins work as before, and every user change answers
`503 users_import_pending` until the import. `skep-api` reads the
users from `skep-cluster`'s socket (`cluster_socket` in `api.json`,
default `/var/run/skep-cluster/cluster.sock`), so `skep_cluster` must be
running.

**From step 8c-2, `skep-setup upgrade` does this on a single host**
(ADR 0013 amendment 5, D10–D13): after the package upgrade, run

```sh
pkg upgrade skep
skep-setup upgrade
```

Before it stops anything it refuses (exit 3, nothing changed) on another
build of `skep-cluster`, a missing `skep-cluster` account,
`skep_cluster_enable` set to anything but `YES`, a non-default
`skep_cluster_*` directory, or a running `skep_cluster` that is joining,
rotating its key or removed (the message names the command that ends
that state). Then, in order: it stops `skep_api` and waits for tasks (from
step 8f-1 it drains an agent that can be drained instead), backs up both
databases (and, from step 8f-1, the cluster store), restarts `skep_agent`, runs `skep-cluster init` on a host that has
no cluster yet (a one-node cluster, no network port), adds
`skep_cluster_enable="YES"` where the line is missing (with a journal of
command `upgrade`), restarts `skep_cluster` and waits for its leader and
then, within the same 60 s, for a settled status (a cluster ID, an
up-to-date state machine and this node in the member list) before it
prints the `skep_cluster:` line, starts `skep_api`, and, **on a node that is alone in its cluster**, runs
`skep-api admin import-users` (never with `--yes`) and checks that the
import state is `done`. A failure from the init on is exit 4: `skep_api`
is started again, the message says what to check, and running `skep-setup
upgrade` again is safe. Meanwhile, without `skep_cluster`, an enabled
administrator can still log in with a degraded session of at most an
hour; everyone else gets `503 no_quorum`. After the agent's restart its
health must be `ok`, or `degraded` only by the checks `maintenance` (a node
in maintenance mode stays in it), `backup` (the backup directory fails its
check) and/or `set_aside` (set-aside copies wait to be discarded), none
critical: upgrade prints one line for each such
check and goes on. Any other failing check, or a critical one, is exit 4.
Two outcomes do not stop the
upgrade but end it with exit 4 after every step has run: a status that
had a leader but had not settled when the 60 s ended, and a settled
status whose health stays `unavailable` for 5 s (the failing checks are
printed by name). Upgrade need not run again for either: check `skep-cluster status`
([skep-setup](skep-setup.md) lists the texts).

**In a cluster of several nodes** `skep-setup upgrade` does not import:
it prints the steps and exits 0. Do it by hand:

1. Upgrade **every** node of a cluster first, one at a time
   (`skep-setup upgrade` on each), and wait for all voters and `health ok`
   after each. A `skep-cluster` of an earlier build stops at the first
   user entry and must not meet one.
2. On one node only: `skep-api admin import-users`. It sends this host's
   users to the cluster in one entry (at most 192 KiB; 2000 users at
   most) and records its operation ID first, so running it again after a
   crash finishes the import. The sessions stay.
3. On every other node: `skep-api admin import-users`. The cluster has
   users already: the command lists this node's users and says the
   cluster's replace them; run it again with `--yes` to accept. That
   node's sessions end, and only the cluster's accounts exist on it.

A host whose import is still pending cannot join a cluster:
`skep-cluster join` refuses it until `skep-api admin import-users` has
run there, and refuses an `api.db` older than the installed `skep-api`
(`unmigrated`: run `skep-setup upgrade` first).

**Going back to 0.1** after such an upgrade (run on blazanov,
2026-11-26):

1. Stop the three services **first**: `service skep_api stop`, `service
   skep_cluster stop`, `service skep_agent stop`. The 0.1 package has no
   `skep_cluster` script: installed first, it leaves `skep-cluster`
   running from a deleted file, and `service skep_cluster stop` then
   answers "does not exist" (a reboot ends it).
2. Install the 0.1 package again (`pkg install -f ./skep-0.1.0.pkg`).
3. Restore both copies from `/var/db/skep/backup/<old build>-<time>/`:
   delete `agent.db-wal`, `agent.db-shm`, `api.db-wal` and `api.db-shm`
   next to the live databases, then `install -o root -g wheel -m 0600
   .../agent.db /var/db/skep/agent/agent.db` and `install -o skep -g skep
   -m 0600 .../api.db /var/db/skep/api/api.db` (an older binary refuses the
   newer schema, so the copies are the only way back).
4. `service skep_agent start`, `service skep_api start`. The 0.1 users log
   in with their 0.1 passwords.

The `skep_cluster_enable` line is left over and does nothing: rc prints
nothing about it at boot, and `service skep_cluster status` answers that
the script does not exist (`skep-setup rollback` of the upgrade's journal
removes the line where unchanged). The cluster's data stays in
`/var/db/skep/cluster`, and `cluster.json` in `/usr/local/etc/skep`,
until `skep-setup remove -purge-data`.

## From b61e578 (Milestone 7b) to Milestone 7c (main at 578b7d8 or later)

b61e578 is the build `hearst` runs as of 2026-11-22. Between it and
current main:

- **Guest-port anti-spoofing** (ADR 0011): every jail epair and VM tap
  gets a netgraph `ng_bpf` filter before it joins its bridge, and the
  agent checks every running guest's ports at start and every 10 seconds.
- A fix to TLS key replacement (`skep-api tls regenerate` now takes a
  directory lock); nothing to do.
- The web interface loads by route; nothing to do.

**Nothing changed in the database schema, the configuration files, or
the rc.d scripts.** No migration runs; `agent.json` and `api.json` stay
as they are.

### Before the upgrade

1. **Load the netgraph modules, and make them permanent.** In
   `/etc/rc.conf`:

   ```sh
   sysrc kld_list+="if_epair netgraph ng_socket ng_ether ng_bpf"
   kldload netgraph ng_socket ng_ether ng_bpf     # now
   kldstat -m ng_bpf -m ng_ether -m ng_socket     # all three present
   ```

   `if_epair` was already needed for jails with NICs; on a host where it
   was loaded by hand it disappears at the next reboot, so add it too.
   Without the netgraph modules, the new agent refuses every jail or VM
   start with a NIC (`port_filter_unavailable`, 409) and reports running
   guests as unfiltered.

2. **Check what the filters will enforce on guests that are running.**
   At its first start the new agent installs a filter on every running
   guest's port. From that moment a guest can send only:

   - with the MAC address Skep recorded for that NIC: a guest that set
     another MAC inside itself loses its network;
   - for a jail with a static address: from the IPv4 address Skep
     recorded, and ARP for it only. A jail whose root changed its own
     address in its `rc.conf` loses its network until it uses the
     recorded address again or the NIC is changed through the API;
   - without DHCP-server replies and IPv6 router advertisements: a guest
     that serves DHCP or acts as an IPv6 router stops doing so for the
     rest of the bridge.

   Compare each running static jail's address (`jexec skep-<id> ifconfig`)
   with what the API shows, and fix any difference before upgrading.

3. **Optional: switch on VLAN filtering on the guest bridges.** Not
   needed for the upgrade; without it the agent reports the non-critical
   health check `bridge_vlan_unfiltered` and stops nothing. The order
   matters, because a member without a PVID loses its untagged traffic
   the moment `vlanfilter` is on. For a bridge `bridge0` with uplink
   `vtnet1` on VLAN 1, **from the console or the management interface**:

   ```sh
   ifconfig bridge0 ifuntagged vtnet1 1        # the uplink first
   ifconfig bridge0 defuntagged 1              # new members get PVID 1
   # each running guest port on bridge0 (ifconfig bridge0 shows them):
   ifconfig bridge0 ifuntagged epair3a 1
   ifconfig bridge0 vlanfilter                 # last
   sysrc ifconfig_bridge0="addm vtnet1 ifuntagged vtnet1 1 defuntagged 1 vlanfilter up"
   ```

   A guest port left without a PVID is fixed by restarting that guest.
   Details: [Bridge VLAN filtering](../administration/guest-port-filtering.md#bridge-vlan-filtering).

### The upgrade

The general steps above. Guests can stay running.

### What the first agent start does to running guests

Before it serves its socket (so before `skep-api` can reach it), the
agent checks the ports of every running jail and VM once:

| The host | What happens to each running guest's port |
|---|---|
| Modules loaded | The port has no filter (b61e578 installed none), so the check fails: event `port_filter_missing` and an audit entry, then the filter is installed and read back: `port_filter_restored` and an audit entry. The guest keeps running and keeps its network, now filtered. |
| Modules loaded, but the install fails | The port is **removed from its bridge** (`port_filter_detached`): the guest is cut off rather than left unfiltered, until it is restarted. Not seen in validation. |
| Modules **not** loaded | Nothing is installed and nothing is detached. Health check `port_filters` reports every port unfiltered, the agent's health is `degraded`, and guests keep running unfiltered. Load the modules: the next check, within 10 seconds, installs the filters. New starts with a NIC are refused until then. |

Validated on `hearst`, a lab VM nested under KVM, on 2026-11-21
(m7c-validation item 5): b61e578
rebuilt from its commit, a jail started under it with a bare port, then
the M7c build deployed: the start-up check installed the filter
(`missing`, then `restored`, before the socket was served), the program
read back identical to the generated one, and a forged MAC from that jail
no longer reached another port.

### After the upgrade

```sh
ngctl list | grep skf_                  # one node per running guest port
skepctl system                          # or the web interface's system page
```

With a session, `GET /api/v1/health` should show `port_filters` `ok`
after the first check (it shows the repairs of the first start until
then), and `bridge_vlan_unfiltered` `ok` if you did step 3. The audit log
has one `port_filter.missing` and one `port_filter.restored` entry per
running guest port.

### Going back

Reinstall the b61e578 binaries and restart the services as above; no
database restore is needed for this pair, since neither has a schema
change. Filters installed by the newer agent stay on running guests'
ports (b61e578 neither checks nor removes them) until each guest stops.

### Status of this procedure

- The modules loaded live and the agent upgrade with running guests:
  validated on `hearst`.
- `kld_list` across a reboot (the modules come back, and the next guest
  start is filtered; Skep has no autostart): validated on `hearst`
  2026-11-22 (`tests/integration/jails/results/validation-2026-11-22.md`).
- `vlanfilter` on `bridge0`: set live in this order and persistent in
  `rc.conf` on `hearst`, validated across the same reboot.
