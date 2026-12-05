# Skep 0.2 known issues

> **0.2 is a cluster preview validated only nested under KVM; it has not
> been run on bare metal.**

## The cluster

- **Dropped hosts can re-form the old cluster after a recover.** Dropped
  hosts that are a majority of the old Raft configuration, started on their
  old state, elect a leader of the old cluster under the same cluster ID,
  and nothing warns on their side; the kept hosts refuse them (lab step
  8g-2, case C6:
  [results](../../../tests/integration/cluster/results/8g2-2088e85-20261204.md)).
  The recover procedure prevents it: **before you start any kept host, stop
  and disable `skep_cluster` on every dropped host** (`service skep_cluster
  stop`, `sysrc skep_cluster_enable=NO`), **or power it off**, and wipe it
  (`skep-cluster leave --wipe`) before it returns
  ([recover](../../administration/cluster.md#when-a-majority-is-lost-for-good-skep-cluster-recover)).
- **No fencing.** Skep never fences a node, and it never starts a guest
  on another node; there is no high availability.
- **A two-node cluster cannot change its membership while one node is
  down.** Two voters need both for every change: a join waits, and a
  removal of the down node is refused (`voters_unanswered`); root's
  `skep-cluster remove -allow-unanswered` starts it, but it cannot finish
  until that node is back
  ([removing a node](../../administration/cluster.md#removing-a-node)).
  Use three nodes; when a majority is lost for good, see `skep-cluster
  recover`.
- **A join and a key rotation wait for every member.** A joining host
  becomes a voter only when every member has applied its entry, and a
  rotating node switches to its new key only when every member has
  applied the new pin; with a member down, both wait until it is back (or
  removed). `skep-cluster health` names the member waited for
  ([join](../../administration/cluster.md#3-on-the-new-host-join),
  [key rotate](../../administration/cluster.md#rotating-a-node-key-key-rotate)).
- **Above feature level 1, every join is refused** until a later build can
  check the joining host's build. 0.2 has level 1 only and never raises
  it, so 0.2 is not affected
  ([feature levels](../../administration/cluster.md#feature-levels-step-8g-1)).
- **Run one build on every node** before a recover or a restore, and
  before the cluster uses a new entry type: a node of an earlier build
  stops its state machine at the first entry it cannot apply, and recover
  refuses a store whose replay stops ("install the build the cluster ran,
  then recover"). Mixed builds during an upgrade are covered in
  [Upgrading a host](../../installation/upgrading.md).
- **No web cluster page and no degraded-session banner.** The web
  interface's Cluster section is a placeholder; membership, maintenance
  and feature levels are managed with `skep-cluster` on the hosts, with
  `skepctl cluster` and through the API. The web interface does not show
  that a session is degraded (a login without quorum, at most one hour)
  or that the node has no quorum (`503 no_quorum`, header `Skep-Quorum:
  none`).
- **No live migration, no shared storage.** A guest stays on the node
  that owns it; nothing moves it.
- **Lists are one node's.** `GET /api/v1/vms` and the other lists answer
  for the node you ask (`?node=NAME` asks another one); `skepctl cluster
  guests` lists every guest with its node
  ([forwarding](../../administration/cluster.md#forwarding-between-nodes-steps-8e-1-to-8e-2b)).
- What the guide lists as not possible yet: releasing a live member's
  name reservation by hand, renaming a guest, removing a member that owns
  guests through the API, setting maintenance as root on the host, and
  changing the address of a clustered node
  ([what you cannot do yet](../../administration/cluster.md#what-you-cannot-do-yet)).
- Limits: at most 2000 users, 10000 guests and name reservations in a
  cluster, and 1000 guests in one join.

## Pending bare-metal validation

Unchanged from 0.1. Each item is a step of the
[bare-metal runbook](../../../tests/integration/bare-metal/README.md), which
gives the commands and the pass criterion. None has run on real hardware.

- **Install on hardware** (step 2): a fresh Auto-ZFS install, the package
  and `skep-setup apply`, with the agent's start check passing on the
  installed paths with no path changed by hand.
- **Discovery** (step 3): CPU cores and threads on a host with SMT, memory,
  every disk and NIC, and the virtualization fields while `vmm` is unloaded.
- **bhyve without the nested-KVM workaround** (step 4):
  `hw.vmm.vmx.cap.virtual_interrupt_delivery` at its default while guests
  run.
- **A VM on real disks** (step 5): non-thin zvols with a full
  `refreservation`, the guest's SMT topology, `nvme` and `ahci-hd` disks
  beyond a smoke boot, and an `e1000` NIC.
- **Thick disks larger than the pool** (step 6): refused with
  `insufficient_space` and nothing created.
- **Zvol device-node miss rate on real disks** (step 7). On the lab VMs'
  virtual disks: 45/50 and 43/50 creates; on file-backed pools, 0/100 on
  hearst and 98/100 on smith, cause not known ([backlog](../../backlog.md)).
  The repair before a VM start covers any rate.
- **A degraded pool** (step 8): reported `DEGRADED` with the storage health
  check degraded, then `ONLINE` after the resilver.
- **The password prompt on the system console** (step 9) of
  `skep-api admin create`.
- **Guest ports on a physical uplink** (step 10): spoofed MAC and IPv4 from a
  static-IPv4 jail stopped, tagged frames kept off the uplink, and the
  filter's throughput cost (about 12 % in a VM).
- **A reboot with guests** (step 11): no guest started, drift recorded, no
  leftover epairs or taps.
- **An AMD-V host with nested paging** (step 12).

A cluster on hardware (several hosts on a real network) has not run
either.

## Platform and validation

- **Only lab virtual machines have run Skep** (FreeBSD 15.1-RELEASE amd64,
  UFS and ZFS root, Intel VT-x nested under KVM). Bare metal, AMD-V hosts,
  real disks, SMT, `nvme`/`ahci-hd` disks beyond a boot and `e1000` NICs are
  unvalidated ([runbook](../../../tests/integration/bare-metal/README.md)).
- **The full VM checks are from an earlier build.** Every check of ADR 0009
  decision 11, including a guest operating system's install and boot to
  its login prompt, passed on `hearst` on 2026-11-14 on build 44a8784
  ([results](../../../tests/integration/vm/results/step6-checks.txt)).
  The 0.1 build booted a VM from the FreeBSD 15.1 bootonly ISO to the
  installer's first prompt on `smith` on 2026-11-24
  ([results](../../../tests/integration/vm/results/smoke-0.1-c8ce17b-20261124-smith.md)).
  A guest operating system's install, its boot from its own disk, and its
  networking have not been checked since 2026-11-14.
- **Nested under KVM**, a guest's first start can stop the whole host unless
  `hw.vmm.vmx.cap.virtual_interrupt_delivery=0` is set before `vmm` loads.
  The agent logs a warning at start and reports a degraded `nested_interrupts`
  health check when it sees this, but does not prevent it
  ([VM guide](../../administration/virtual-machines.md)).
- No high availability, guest backup, network management, graphical
  consoles or metric history in 0.2.

## Installation and upgrade

- **Modules load at the next boot.** `skep-setup apply` configures `vmm`,
  `nmdm` and the netgraph and epair modules but never loads them; until a
  reboot (or the printed `kldload`), VMs and guest networking do not work,
  health reads `degraded`, and the first `skep-setup upgrade` exits 4
  (incomplete) on that health, naming the modules. `check`, `plan` and
  `apply` name them too.
- **Fixed account numbers.** The package refuses to install on a host
  where another account or group already holds UID or GID **409** (the
  `skep` account) or **410** (`skep-cluster`). Neither number is
  registered in the FreeBSD ports `UIDs`/`GIDs` files yet, and 409 is now
  listed there for `emfor`. The numbers stay; registering them comes with
  a port submission ([backlog](../../backlog.md)).
- **Firmware.** The package depends on `edk2-bhyve`: install a local file
  with `pkg install ./skep-0.2.0.pkg`; `pkg add` refuses until the firmware
  is installed.
- **pkg does not stop `pkg delete skep` while guests run.** The package
  script warns, but pkg deletes the files anyway; use `skep-setup remove`,
  which refuses ([packaging](../../installation/packaging.md)).
- **The upgrade from 0.1 stops `skep_api`.** The 0.1 agent has no drain,
  so after a late refusal during that upgrade the new API can answer
  `503 agent_version_mismatch` next to the old agent until both are
  restarted. Upgrades from 0.2 on drain the agent instead.
- **`skep-setup upgrade` with the agent not running.** Upgrade counts
  unfinished tasks from the agent's database. If some are recorded, it
  refuses and says to wait for tasks that cannot finish until the agent
  starts, and `-force` first waits its full task wait (`-wait`, default
  60 s). Start the agent, then upgrade.
- `skep-setup remove -revert-host` also lists lines an earlier install added,
  because journals survive `pkg delete` (backlog).
- **A pool whose root has `mountpoint=none`.** Seen on two lab VMs whose
  `zroot` had `mountpoint=none`: `zroot/skep/templates` then had no mount
  point (inherited), and a template create answered `storage_unavailable`
  ("the dataset zroot/skep/templates is not mounted at an absolute path;
  jails and templates need it mounted"). `skep-setup check` and `apply`
  say nothing about it. It works after `zfs set mountpoint=/skep
  zroot/skep` and making `/skep/templates` root:wheel mode 0700 (the agent
  refuses it otherwise with `jail_parent_insecure`). A `check` item for it
  is in the [backlog](../../backlog.md).

## Jails

- **A stop interrupted by an agent restart is finished at the next agent
  start**, before the agent serves its socket, one jail after another. Each
  can delay the agent's start by up to about 190 s. If finishing it fails,
  the container is recorded `unknown` and then reads `running` with desired
  `stopped` while the jail still runs; the reason stays in its `state_detail`.
  Stop it again ([ADR 0010 amendment aa](../../decisions/0010-storage-and-jails.md)).
- `route: File exists` lines at jail start in `daemon.log` are harmless
  base-system output ([note](../../../tests/integration/jails/results/route-file-exists-at-jail-start.md)).
- Two log records can share one `daemon.log` line (daemon(8)); Skep logging to
  syslog itself is in the backlog
  ([note](../../../tests/integration/rcd/daemon-log-joined-records.md)).

## Storage

- A new zvol often has no `/dev/zvol` node for a while (FreeBSD/OpenZFS);
  Skep repairs it before a VM starts and refuses a zvol at `volmode=none`
  with the exact command to fix it (ADR 0010 amendment z). A report to
  OpenZFS is drafted ([upstream](../../upstream/openzfs-zvol-volmode-dev-node.md)).
- Memory "available" does not count the ZFS ARC.

## Networking

- Guest-port filters cost about 12 % single-stream throughput through an
  epair in a small VM; unmeasured on hardware. Detection of a removed filter
  is by polling (up to 10 s). VLAN isolation relies on the operator's
  `vlanfilter` bridge ([guide](../../administration/guest-port-filtering.md)).
- **IPv4 and ARP addresses are pinned only on static-IPv4 jail NICs.** A DHCP
  jail or a VM keeps its recorded MAC but can send from, or answer ARP for,
  an IPv4 address it does not hold.
- **IPv6 source addresses are not pinned.** VM ports pass IPv6 with the MAC
  check and a best-effort router-advertisement guard; neighbour discovery is
  not pinned either. Jail NICs have no IPv6 setting yet and drop IPv6.
- **Starts are not refused on a bridge without VLAN filtering.** The health
  check `bridge_vlan_unfiltered` degrades the agent's health and stops
  nothing.

## Security

- The agent runs as root; no external review yet, of the agent or of
  `skep-cluster`.
- **The agent refuses to start when a checked path is unsafe:** not owned by
  root, writable by its group or others, or carrying a non-trivial ACL. It
  checks its binary, its configuration file, its data and socket directories,
  and their parents. The message prints the fix (ADR 0004 amendment of
  2026-11-23).
- **What a refusal looks like under the supervisor** (observed on a ZFS-root
  lab VM). `service skep_agent start` exits 1 and warns; `status` says the
  agent has exited and is being restarted. The supervisor retries every 5 s
  and never gives up, so the refusal repeats until the path is fixed or
  `service skep_agent stop` is run. syslogd collapses the repeats into "last
  message repeated N times", so count those too. `skep_api` keeps running and
  its health answers 503 `unavailable`. With a session, the `agent` check says
  the socket is not answering and points at `daemon.log`, which holds the
  cause. After the fix the agent came back by itself within 5 s.
- **`skep-setup check` without `-mgmt`** prints the agent's state and
  start check, then exits 2 with the usage error, so a refusal is visible
  but not in the exit code. Other missing or invalid answers still exit 2
  before the agent is reported. With `-mgmt`, its exit code 1 also covers
  other items for the operator, so read the printed "agent start check"
  line.
- **Recent agent audit entries are read on the host, and only while the
  agent runs.** Entries not yet sealed, such as the start-up sweep's, are
  read with `skep-agent audit export --unsealed` as root while the agent
  runs. It refuses while the agent is stopped, and the API does not serve
  the agent's audit log (backlog).
- **The cluster audit has no anchor outside the node:** a compromised
  `skep-cluster` (or root) can rewrite its own node's audit; compare it
  with another member's ([backlog](../../backlog.md)).
- **The cluster-store backup holds every user's password hash** (`0600`,
  root only); keep copies as you would keep `api.db`. `skep-cluster db
  restore` keeps the store it replaced, with the hashes, in
  `/var/db/skep/cluster/replaced.<time>/`, and no Skep command deletes it.
- **`user:manage` is admin-equivalent:** a holder can assign any role,
  `admin` included. Grant it only to administrators.
- **Task error messages can carry command output** (for example the last
  line of a command's standard error), visible to anyone who can read tasks.
  A review is in the backlog.
