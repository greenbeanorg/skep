# Skep 0.2.0 release notes

*Pre-release; not for production. 0.2 is a cluster preview validated only
nested under KVM; it has not been run on bare metal.*

Skep is an open-source virtualization and infrastructure management platform
built on the FreeBSD® operating system. 0.2.0 is the **cluster preview**:
several FreeBSD 15.1 hosts form one Skep cluster, managed with the command
line (`skep-cluster` on the hosts, `skepctl cluster` from anywhere) and the
REST API under `/api/v1` (OpenAPI in `api/openapi.yaml`). Everything 0.1 does
on one host is still there ([0.1 release notes](../0.1/release-notes.md)).
**The web interface has no cluster page in 0.2:** it shows the node you log
in to.

Clustering is Milestone 8, decided in
[ADR 0013](../../decisions/0013-clustering.md) and its amendments 1 to 14:
Raft compiled into Skep, in an unprivileged service of its own. The
[cluster guide](../../administration/cluster.md) has every command below,
and [the architecture page](../../architecture/skep-cluster.md) how it is
built.

## What is new since 0.1

- **A third service, `skep-cluster`** (step 8a). It runs as its own
  account (`skep-cluster`, UID/GID 410), holds the host's node key (ECDSA
  P-256, trusted by its SHA-256 pin) and a Raft store, and answers root
  and `skep-api` on a Unix socket. Every host is a one-node cluster:
  `skep-setup apply -start` initialises, enables and starts `skep_cluster`.
  A host given a listen address speaks Raft over TLS 1.3 on port 8444, and
  checks the pinned key of the node on the other end. `skep-cluster status`
  shows the cluster
  ([before you start](../../administration/cluster.md#before-you-start)).
- **Joining hosts, with their guests** (steps 8b-1, 8d-2). On the new host
  `skep-cluster join-request -address IP`; on a member, after comparing the
  pin with the new host's own console, `skep-cluster admit` (or `skepctl
  cluster admit`, `POST /api/v1/cluster/admissions`); then `skep-cluster
  join` on the new host. Its VMs and jails join with it, at most 1000
  ([joining](../../administration/cluster.md#1-on-the-new-host-the-request),
  [with guests](../../administration/cluster.md#joining-a-host-that-has-guests)).
  A node leaves with `skep-cluster remove NAME` on a member (`skepctl
  cluster remove`, `POST /api/v1/cluster/members/{name}/remove`), then
  `skep-cluster leave --wipe` on the node; a member that owns guests is
  removed only with root's `skep-cluster remove --forget-guests`
  ([removing](../../administration/cluster.md#removing-a-node),
  [wiping](../../administration/cluster.md#wiping-a-node-leave---wipe)).
  `skep-cluster join --abandon` gives up a join
  ([abandon](../../administration/cluster.md#giving-up-a-join-join---abandon)).
- **One set of users** (steps 8c-1, 8c-2). The users are the cluster's:
  every node's `skep-api` keeps a copy and sends each change through
  `skep-cluster`, the local `skep-api admin` commands included, so a change
  needs quorum. Without quorum only an enabled administrator can log in,
  with a degraded session of at most one hour
  ([users in a cluster](../../administration/cluster.md#users-in-a-cluster-step-8c-1)).
- **One guest inventory** (step 8d-1). VM names and jail names are each
  unique in the cluster: a create or clone reserves its name first, and a
  name another node holds answers `409 vm_name_taken` or `409
  container_name_taken`. `skepctl cluster guests` (`GET
  /api/v1/cluster/guests`) lists every guest with its node. A node without
  quorum serves only reads, logins, power actions and task cancellation,
  and answers `503 no_quorum` to the rest
  ([the guest inventory](../../administration/cluster.md#the-guest-inventory-step-8d-1)).
- **Every guest and node route reaches the owner** (steps 8e-1, 8e-2a).
  Through any node's API, everything on one VM or jail by its ID is
  forwarded to the node that owns it, and `?node=NAME` asks another node
  about itself or creates there (`POST /api/v1/vms?node=NAME`, `skepctl vm
  create --node NAME`). The nodes' `skep-api`s forward to each other on
  port 8445 with mutual TLS; the answer carries `Skep-Node`. Lists are one
  node's and are never merged
  ([forwarding](../../administration/cluster.md#forwarding-between-nodes-steps-8e-1-to-8e-2b)).
- **The serial console across nodes** (step 8e-2b). A VM's serial console
  opens through any node; it closes with code 4001, 4002 or 4003 when the
  session, quorum or the connection between the nodes ends.
  `skep-cluster key rotate --api` replaces a node's key for port 8445
  ([key rotate --api](../../administration/cluster.md#replacing-skep-apis-node-to-node-key-key-rotate---api)).
- **Maintenance mode** (step 8f-2). `skepctl cluster maintenance on|off
  NAME` (`POST` and `DELETE /api/v1/cluster/members/{name}/maintenance`):
  the node's agent refuses every new task except stops and task
  cancellation until it is cleared
  ([maintenance mode](../../administration/cluster.md#maintenance-mode-step-8f-2)).
- **Drained upgrades with a cluster-store backup** (step 8f-1).
  `skep-setup upgrade` drains the agent (no new task is accepted) instead
  of stopping `skep_api`, and backs up the cluster store next to
  `agent.db` and `api.db`. By hand: `skep-cluster db backup -keep N`
  ([backing up](../../administration/cluster.md#backing-up-the-cluster-store-skep-cluster-db-backup),
  [upgrades](../../installation/skep-setup.md#upgrades)).
- **Key rotation** (step 8b-2b). `skep-cluster key rotate` gives a node a
  new key while it stays a member. The same step added the cluster audit
  (`skep-cluster audit verify`) and each member's clock offset in
  `skep-cluster status`
  ([key rotate](../../administration/cluster.md#rotating-a-node-key-key-rotate),
  [the audit](../../administration/cluster.md#reading-the-cluster-audit)).
- **Feature levels** (step 8g-1). `skep-cluster feature-level show` lists
  each member's build and the cluster's level; a future build that adds an
  entry type is used only after a raise (`skep-cluster feature-level raise
  N`, `skepctl cluster feature-level raise N`, `POST
  /api/v1/cluster/feature-level`). 0.2 has level 1 only
  ([feature levels](../../administration/cluster.md#feature-levels-step-8g-1)).
- **Recover and restore** (step 8g-2). When a majority is lost for good,
  `skep-cluster recover -check --keep ... --drop ...` and then `recover`
  make the survivors a cluster again; `skep-cluster db restore FILE` makes
  a new cluster from a backup, which the other hosts join again
  ([recover](../../administration/cluster.md#when-a-majority-is-lost-for-good-skep-cluster-recover),
  [restore](../../administration/cluster.md#restoring-the-cluster-store-skep-cluster-db-restore)).

`skep-setup upgrade` now prints the upgrade guide of the release it runs
(`.../blob/v0.2.0/docs/installation/upgrading.md`) when it sends you to the
manual steps.

## Upgrading from 0.1

Every 0.1 host is a single host. Build the 0.2 package, install it with
`pkg install -f ./skep-0.2.0.pkg` (there is no repository, so `pkg upgrade
skep` finds nothing), then run `skep-setup upgrade` (`-yes` without a
terminal): it creates the host's one-node cluster (`skep-cluster init`),
enables and starts `skep_cluster`, and imports the host's users into it,
with their IDs, passwords and sessions. The 0.1 agent cannot be drained,
so this upgrade stops `skep_api` instead
([From 0.1 to 0.2](../../installation/upgrading.md#from-01-to-02),
[the users](../../installation/upgrading.md#to-step-8c-1-or-later-main-the-unreleased-cluster-preview-the-users-move-into-the-cluster),
going back to 0.1 is described there too). Then join the hosts as the
[cluster guide](../../administration/cluster.md) says.

## How it was validated

Every step of Milestone 8 has unit tests in CI (Linux, with a FreeBSD
amd64 cross-compile) and ran on four lab virtual machines: FreeBSD
15.1-RELEASE amd64, Intel VT-x nested under KVM; `smith` (UFS root),
`langrishe`, `star` and `blazanov` (ZFS root). Each lab run is recorded
with the build it ran (a branch head before its merge) in
`tests/integration/cluster/results/`:

| Step | Results |
|---|---|
| 8a | [8a-67396a5-20261124-smith.md](../../../tests/integration/cluster/results/8a-67396a5-20261124-smith.md) |
| 8b-1 | [8b1-2de184b-20261124.md](../../../tests/integration/cluster/results/8b1-2de184b-20261124.md), [8b1-fix-2007642-20261125.md](../../../tests/integration/cluster/results/8b1-fix-2007642-20261125.md) |
| 8b-2a | [8b2a-25d5fa2-20261125.md](../../../tests/integration/cluster/results/8b2a-25d5fa2-20261125.md), [8b2a-fix-cdd5602-20261125.md](../../../tests/integration/cluster/results/8b2a-fix-cdd5602-20261125.md) |
| 8b-2b | [8b2b-6a3268a-20261125.md](../../../tests/integration/cluster/results/8b2b-6a3268a-20261125.md), [8b2b-fix-ef7c414-20261125.md](../../../tests/integration/cluster/results/8b2b-fix-ef7c414-20261125.md) |
| 8c-1 | [8c1-ac3b632-20261125.md](../../../tests/integration/cluster/results/8c1-ac3b632-20261125.md), [8c1-fix-37ccf1e-20261125.md](../../../tests/integration/cluster/results/8c1-fix-37ccf1e-20261125.md) |
| 8c-2 | [8c2-cluster-20261126.md](../../../tests/integration/cluster/results/8c2-cluster-20261126.md), [8c2-fix-cluster-20261126.md](../../../tests/integration/cluster/results/8c2-fix-cluster-20261126.md), the 0.1 upgrade on blazanov: [8c2-blazanov-20261126.md](../../../tests/integration/setup/results/8c2-blazanov-20261126.md), [8c2-fix-blazanov-20261126.md](../../../tests/integration/setup/results/8c2-fix-blazanov-20261126.md) |
| 8d-1 | [8d1-cluster-20261126.md](../../../tests/integration/cluster/results/8d1-cluster-20261126.md), [8d1-blazanov-20261126.md](../../../tests/integration/setup/results/8d1-blazanov-20261126.md) |
| 8d-2 | [8d2-b481d93-20261126.md](../../../tests/integration/cluster/results/8d2-b481d93-20261126.md) |
| 8e-1 | [8e1-e03b1cd-20261126.md](../../../tests/integration/cluster/results/8e1-e03b1cd-20261126.md), [8e1fix-5cb35e3-20261127.md](../../../tests/integration/cluster/results/8e1fix-5cb35e3-20261127.md) |
| 8e-2a | [8e2a-d63dc65-20261130.md](../../../tests/integration/cluster/results/8e2a-d63dc65-20261130.md), [8e2afix-9dc6487-20261130.md](../../../tests/integration/cluster/results/8e2afix-9dc6487-20261130.md) |
| 8e-2b | [8e2b-453c457-20261201.md](../../../tests/integration/cluster/results/8e2b-453c457-20261201.md), [8e2bfix-084c20f-20261201.md](../../../tests/integration/cluster/results/8e2bfix-084c20f-20261201.md) |
| 8f-1 | [8f1-4f407ea-20261201.md](../../../tests/integration/cluster/results/8f1-4f407ea-20261201.md), [8f1x-4f407ea-20261201.md](../../../tests/integration/cluster/results/8f1x-4f407ea-20261201.md) |
| 8f-2 | [8f2-7b481fd-20261201.md](../../../tests/integration/cluster/results/8f2-7b481fd-20261201.md) |
| 8g-1 | [8g1-b253740-20261204.md](../../../tests/integration/cluster/results/8g1-b253740-20261204.md) |
| 8g-2 | [8g2-2088e85-20261204.md](../../../tests/integration/cluster/results/8g2-2088e85-20261204.md) |

The cluster audit's first month boundary was checked on 2026-12-03
([december-20261203.md](../../../tests/integration/audit/results/december-20261203.md)).
**The partition suite** ran on `main` after the last step (build
`0.1.0+166e4aa`, 2026-12-05): a rolling upgrade, then network partitions
made with pf on port 8444 or 8445 (leader or follower cut off, a key
rotation and a removal during a cut, a minority write, a 2–2 split, all
three cut off, one-way cuts); every case passed
([8gp-166e4aa-20261205.md](../../../tests/integration/cluster/results/8gp-166e4aa-20261205.md)).

**The release check** ran on the 0.2.0 package itself (build
`0.2.0+983b91f`, 2026-12-05): a fresh install on blazanov by the
installation guide, the upgrade of the released 0.1 on blazanov by the
upgrade guide, a rolling upgrade of the three-node lab cluster, and a new
three-node cluster formed from the cluster guide, with a jail created on
one node through another's API and read and deleted through the third's
([0.2-983b91f-20261205.md](../../../tests/integration/release/results/0.2-983b91f-20261205.md)).

## What 0.2 does not do

No fencing, no high availability, no live migration and no shared storage:
a guest runs on the node that owns it and is never started elsewhere by
Skep. No web cluster page. No bare-metal validation. The full list, with
what a recover needs from the operator, is in
[known-issues.md](known-issues.md).

## Requirements

As 0.1: FreeBSD 15.1-RELEASE amd64, UFS or ZFS root; Intel VT-x with EPT
and unrestricted guest for VMs (AMD-V unvalidated); `edk2-bhyve`; a ZFS
pool for jails. A cluster needs ports 8444 and 8445 open between its
members' listen addresses, and NTP on every member. See
[host requirements](../../installation/host-requirements.md). There is no
release asset: build the package yourself
([packaging](../../installation/packaging.md)).

## License

Skep is released under the BSD 2-Clause License ([LICENSE](../../../LICENSE)).

## Thanks and trademarks

FreeBSD® is a registered trademark of The FreeBSD Foundation. Skep is not
affiliated with or endorsed by The FreeBSD Foundation.
