# What works today, in detail

This page holds the detail behind the short table in the
[README](../README.md#what-works-today): what each part does, which build
was checked, on which host and when, and what has not been checked. The
latest release is 0.2.0; `main` is the 0.3 development line.

Skep has run on FreeBSD only on lab virtual machines nested under KVM
(Intel VT-x). It has not been run on bare metal or on an AMD host. The
named hosts (`hearst`, `smith`, `langrishe`, `star`) are those lab VMs. A check
counts for the build it names; a later build was not rechecked unless the
text says so. See also the
[validation status](architecture/overview.md#freebsd-validation-status) and
the [known issues](release/0.2/known-issues.md).

## The agent

`skep-agent`: runs as root with no network listener; discovers the host, runs
tasks, and serves the internal API on a Unix socket to `skep-api` only.

## The API server

`skep-api`: runs unprivileged, serves the public API on loopback over TLS 1.3,
and reaches the host only through the agent socket.

## TLS

Self-signed certificate generated at first start and renewed with the same
key, or an operator-supplied certificate reloaded on change and on `SIGHUP`;
no plaintext listener.

## Host discovery

Read-only: CPU, memory, OS, bhyve, QEMU, ZFS (FreeBSD native, Linux dev mode).
Run on lab VMs only; QEMU detection, core counts with SMT, and a degraded pool
are not validated ([validation
status](architecture/overview.md#freebsd-validation-status)).

## Node API

`GET /api/v1/health`, `/system`, `/nodes/{id}/hardware`, `/tasks`,
`/tasks/{id}`; `POST /tasks/{id}/cancel`. The VM, storage, and container
endpoints are in the sections below ([OpenAPI](../api/openapi.yaml)).

## Task engine

Persistent tasks with states, events, idempotency keys, cancellation, and an
audit trail; nothing is resumed after a restart.

## Cluster

(Milestone 8, steps 8a to 8g-2; 0.2.) `skep-cluster`: a third, unprivileged
service with its own account (UID/GID 410): the node key (ECDSA P-256, trusted
by its pin), a Raft store, a Unix socket for root and `skep-api` with a
per-operation caller check, and, on a host with a listen address, Raft over
TLS 1.3 on port 8444 with the sender's pinned key checked on every RPC.
**Preview:** a host without VMs and jails can join another host's cluster
(`join-request`, `admit`, `join`); removal, `leave --wipe` and key rotation
since 8b-2; since 8c-1 the users are the cluster's (`skep-api` keeps a copy
and writes through it; `skep-api admin import-users` for an upgraded 0.1
host), since 8d-1 a replicated guest inventory keeps VM and jail names unique
in the cluster, and a node without quorum serves only reads, logins, power
actions and task cancellation; since 8e-2a any node's API does everything on
one VM or jail (since 8e-2b a VM's serial console too) on the node that owns
it, and asks or creates on another node with `?node=`, forwarded between the
nodes' `skep-api`s on port 8445 with mutual TLS and a signed envelope; since
8f-2 an administrator puts a node into maintenance, and its agent refuses new
work except stops; since 8g-1 feature levels, and since 8g-2 `skep-cluster
recover` and `db restore` ([what is built](architecture/skep-cluster.md),
[joining](administration/cluster.md), [ADR
0013](decisions/0013-clustering.md)).

## FreeBSD services

rc.d scripts for the three processes, supervised, started at boot (`skep-setup
apply -start` initialises, enables and starts `skep_cluster`; `skep-setup
upgrade` restarts it).

## Database

SQLite with versioned migrations and a stable node ID; separate databases for
the agent and the API.

## Users

Accounts with Argon2id password hashes and three built-in roles; the first
administrator is created with a local command (`skep-api admin create`), never
with default credentials.

## Sessions

Login with a cookie session (browsers) or a bearer session (scripts), never
both; idle and absolute timeouts; logout; login rate limits that never lock an
account; every endpoint except the health status and the login needs a
session.

## Permissions

One role per user; every endpoint requires a permission and is denied by
default; `admin`, `operator`, and `viewer` are built in; every denial is
audited.

## User management

`GET/POST /users`, `GET/PUT/DELETE /users/{id}`, `GET /roles`, `GET /audit`;
the last administrator cannot be removed.

## Retention

Finished tasks are deleted after 90 days; both audit logs are sealed monthly
into hash-chained archive segments, and an entry leaves the live table only
when it is in one (never by default for the agent's log, after 90 days for the
access log); `audit verify` and `audit export` on the host.

## Command line

`skepctl`: command-line client on the public API: bearer-session login with
the token in a `0600` file, the server's public key pinned on first use and
never skipped, logout, read-only `system`, `hardware`, `tasks`, and `audit`
commands, `vm` (Milestone 6), and `vm snapshot` and `vm clone` (phase 7a).

## Web interface

Served by `skep-api` on the same address as the API, embedded in the binary;
cookie-session login; in a cluster (0.3 development line), a node selector for
any member's dashboard, VMs, containers, storage and tasks, the cluster page,
and every member on the Nodes page; a guest's replication and daily backup
job, its backups, restore, set-aside copies and replicas (Backups and
replicas); dashboard, node, tasks (with cancel), virtual machines (with the
serial console and snapshots), containers (jails: create, edit, power,
snapshots, clones, usage), storage, users, roles, access audit log, settings,
own account; the other sections are placeholders that name their milestone.

## Virtual machines

(Milestone 6.) bhyve UEFI guests with zvol or directory-pool disks, bridged
NICs, and install media: create, update while stopped, delete, start, stop,
force-stop, restart, all as tasks; a per-VM runner that survives the agent;
the serial console in the browser; `skepctl vm`. Host confinement in
`agent.json`. **Verified on FreeBSD 15.1 in a lab VM nested under KVM**
(`hearst`): every check of ADR 0009 decision 11 passed on 2026-11-14 on build
44a8784, including a FreeBSD install through the browser console and the
installed guest booting to its login prompt (guest network isolation after a
fix to the lab firewall)
([results](../tests/integration/vm/results/step6-checks.txt),
[tests/integration/vm](../tests/integration/vm/README.md),
[guide](administration/virtual-machines.md)). Decision 11 has not been rerun
since. Later builds started VMs at the bhyve level only, with no console,
guest boot or login inspected: on `hearst` f73f4fd
([2026-11-22](../tests/integration/jails/results/m7c-validation.md)), dd7a8b6
([2026-11-22](../tests/integration/jails/results/validation-2026-11-22.md))
and ce1d910 (2026-11-23, recorded in the [backlog](backlog.md), no results
file); on `smith` and `langrishe` (ZFS root), VMs with empty disks in the
installer's smoke test
([2026-11-22](../tests/integration/setup/results/lab-vm-validation-20261122.md))
and the zvol device-node repair ([2026-11-22 and
23](../tests/integration/setup/results/zvol-device-node-20261122.md),
[c9ecac9](../tests/integration/setup/results/task-error-details-20261123.md)).
On the 0.1 build (the installed package from c8ce17b), on `smith` (UFS root,
nested under KVM) on 2026-11-24: a VM with one zvol disk and no NIC created,
started, stopped, force-stopped and deleted, and booted from the FreeBSD 15.1
bootonly ISO to the installer's first prompt on the serial console
([results](../tests/integration/vm/results/smoke-0.1-c8ce17b-20261124-smith.md));
a guest install, an installed guest's boot and guest networking were not
checked on that build. `virtio-blk` and `virtio-net` are the validated
devices; `nvme` and `ahci-hd` disks beyond a boot, the `e1000` NIC, real
disks, and bare metal are not validated ([known
issues](release/0.2/known-issues.md)).

## Storage

(Milestone 7, phase 7a.) Snapshots of VMs (also while running,
crash-consistent), rollback, linked clones, disks added, grown, and removed
after creation, directory pools for hosts without ZFS, the dataset inventory,
current resource use (`GET /metrics`) with the `storage_capacity` and
`storage_locked` health checks; the Storage section and a VM's snapshots in
the web interface; `skepctl vm snapshot` and `vm clone`. **Verified on FreeBSD
15.1 in a lab VM nested under KVM** (`hearst`, UFS root, a file-backed test
pool): every 7a check of ADR 0010 decision 16 (see
[tests/integration/storage](../tests/integration/storage/README.md) and the
[guide](administration/storage.md)).

## Jail templates

(Milestone 7, phase 7b.) `GET/POST /storage/templates`, `GET/DELETE
/storage/templates/{id}`, `GET /storage/template-sources` (admin-only builds):
a FreeBSD userland built from the host's pkgbase repositories with package
scripts and triggers off, the scripts' known commands run in a throwaway
no-network build jail, every script and trigger checked against a compiled
allowlist, and the host's `/etc`, `/var/db/pkg`, and `/usr/share/certs`
checked unchanged; or from an operator-placed `base.txz`. **Ran on FreeBSD
15.1 in lab VMs nested under KVM**: the pkgbase builder on `hearst` (UFS
root), through its test binary and through the deployed agent, and on
`langrishe` (ZFS root) through the installed agent; the `dist` source on
`smith` (UFS root)
([record](../tests/integration/setup/results/lab-vm-validation-20261122.md),
[guide](administration/jail-templates.md)).

## Jails

(Milestone 7, phase 7b.) `GET/POST /containers`, `GET/PUT/DELETE
/containers/{id}`, `POST /containers/{id}/actions`, `GET
/containers/{id}/console-log`, `/containers/{id}/snapshots`,
`/containers/{id}/clone`: jails on ZFS clones of a template, run by jail(8)
from a generated `jail.conf` with a fixed baseline (VNET, securelevel 2, every
`allow.*` off but `suser` and `reserved_ports`), checked against the kernel
after every start; `/dev` checked against an allow-list before any process
runs; root's SSH key and sshd written before the first start through
`O_RESOLVE_BENEATH` opens, never after. **Networking (step 8):** epairs on
allow-listed bridges, named `skep0`, `skep1`, ... inside every jail, DHCP
(devfs ruleset 6001) or static IPv4 with a gateway and nameservers; a start is
refused when a running jail on the bridge holds the same static address.
**Limits, snapshots, clones (step 9):** RCTL limits (memory soft, CPU
approximate, processes, descriptor-table slots, locked memory for `mlock`) and
a ZFS `refquota`; jail usage in `GET /metrics`; snapshots, rollback, linked
clones (static NICs need new addressing; a started jail with a static address
cannot be cloned). **Verified on FreeBSD 15.1 in lab VMs nested under KVM**
(`hearst` for steps 7 to 9, see
[tests/integration/jails](../tests/integration/jails/README.md) and the
[guide](administration/jails.md)); since then, also nested under KVM: two
jails starting at once with the same static address (`hearst`,
[2026-11-22](../tests/integration/jails/results/validation-2026-11-22.md)) and
a host without RACCT (`langrishe`, ZFS root,
[2026-11-24](../tests/integration/jails/results/racct-off-guest-20261124-langrishe.md)).
Still unvalidated live: a start refused for an RCTL limit without RACCT
(unit-tested only), the refusal to clone a started static-address jail (ADR
0010 amendment ab; unit-tested, and the backlog notes a live check on
`langrishe` at e05b380 that no results file records), and leftover devfs
removal by the start and delete paths (the start-up sweep's removal was
validated). Spoofing protection is in the anti-spoofing section below. The web
interface's Containers section was validated against a real agent on `hearst`
on 2026-11-21 ([web interface](administration/web-ui.md)). On the command
line, jails are managed with `skepctl jail`
([skepctl](administration/skepctl.md)).

## Guest-port anti-spoofing

(Milestone 7c.) Every jail epair and VM tap gets a netgraph `ng_bpf` filter
before it joins its bridge: recorded MAC always, configured IPv4 and ARP
sender on static jail NICs, no rogue DHCP server or IPv6 router
advertisements, default deny for everything else; checked and repaired every
10 s, a port that cannot be kept filtered is detached; health checks
`port_filters` and `bridge_vlan_unfiltered`. Needs `sysrc kld_list+="if_epair
netgraph ng_socket ng_ether ng_bpf"` ([ADR
0011](decisions/0011-guest-port-anti-spoofing.md),
[guide](administration/guest-port-filtering.md)). **Verified on FreeBSD 15.1
in a lab VM nested under KVM** (`hearst`, Decision 12 items 1–9, see
`tests/integration/jails/results/m7c-validation.md`; item 10, a reboot with
`kld_list`, on 2026-11-22:
`tests/integration/jails/results/validation-2026-11-22.md`). IPv4 and ARP
addresses are pinned only on static-IPv4 jail NICs, and a physical uplink is
not validated ([known issues](release/0.2/known-issues.md)).

## Installer

(Milestone 10.) A FreeBSD package (`make stage`, then `pkg create` on a
FreeBSD host) whose scripts create the `skep` account with UID/GID 409 and
warn on removal while guests run (pkg deletes anyway; `skep-setup remove` is
the guard that refuses), and `skep-setup check`, `plan`, `apply`, `rollback`,
`upgrade`, `remove`, with backups and a journal ([ADR
0012](decisions/0012-installer.md), [guide](installation/skep-setup.md));
`skep-agent db backup`, `skep-api db backup`; `503 agent_version_mismatch`
when the agent and the API are different builds. **Ran on FreeBSD 15.1 in two
lab VMs nested under KVM** (`smith`, UFS root, and `langrishe`, ZFS root):
package build and install, `check`, `plan`, `apply` with a reboot, a second
`apply` that changes nothing, `upgrade`, `remove`, `rollback`, and a fresh
`apply` rolled back byte for byte
([record](../tests/integration/setup/results/lab-vm-validation-20261122.md));
`check` and `plan` also read-only on `hearst`. An install on hardware is not
validated, and `skep-setup apply` loads no modules until the next boot ([known
issues](release/0.2/known-issues.md)).

## Replication, backups and planned moves

(Milestone 9, on `main` only; not in a release.) Checked on the three-node
lab cluster, a single pass of each case:

- replication of a guest to another node, by hand and on a schedule
  ([results](../tests/integration/replication/results/9a2c-merge-4f2cb19-20261209.md),
  [guide](administration/replication.md));
- backups by hand and daily, and restore as a new guest or over the
  original
  ([by hand](../tests/integration/backup/results/9a3a-finish-faa52bd-20261210.md),
  [restore over](../tests/integration/backup/results/9a3b-merge-fbf49e5-20261211.md),
  [daily job](../tests/integration/backup/results/9a3c-d505651-20261215.md),
  [guide](administration/backups.md));
- a planned move of a replicated guest to its replication target
  ([results](../tests/integration/replication/results/9b1a-fixes-e2173c6-20261224.md),
  [a guest that is still active](../tests/integration/replication/results/9b1b-active-2bb6841-20261225.md),
  [guide](administration/moving-guests.md)). The VM in those moves had no
  operating system, and neither guest had a NIC.
  The web interface's pages for a move have been checked on the lab
  ([results](../tests/integration/replication/results/9b1b-8e39702-20261225.md),
  [the second check](../tests/integration/replication/results/9b1b-fixes-925db66-20261225.md)).

High availability is not finished. HA can be turned on and off for a guest,
and such a guest starts only on the node that owns it while that node holds a
lease; nothing stops or restarts a guest by itself
([results](../tests/integration/cluster/results/9c1b1-1ff6f32-20261230.md),
[guide](administration/high-availability.md)). The VM in those cases had no
operating system.

## Not yet

Template management in the web interface, admitting or removing cluster
members in the web interface, the daily backup hour and the backup directory
in the web interface, network management, graphical consoles, metric history,
fencing, the restart of a guest on another node after a failure, live migration, guest backup in a release (the 0.3
development line has replication, backups and restore through the API,
`skepctl` and the web interface, and a planned move of a replicated guest to
its replication target through the API, `skepctl` and the web interface:
[guide](administration/moving-guests.md)).
