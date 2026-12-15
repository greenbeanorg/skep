# skep-setup: configuring, upgrading and removing a host

`skep-setup` is installed with the package (`/usr/local/sbin/skep-setup`)
and does the host configuration the package itself never does
([ADR 0012](../decisions/0012-installer.md)). It is the automated form of
the manual procedure in [Host requirements](host-requirements.md), and
follows the same rules: it only adds, it never loads a module or reboots,
it never creates a pool, and it never changes an interface or bridge it
did not create.

**Status (2026-11-22):** built and tested on Linux against fixture roots
(copies of a stock UFS install, a stock ZFS install, and `hearst`'s
files), and validated on the two lab VMs ADR 0012 asks for, both nested
under KVM (not bare metal), FreeBSD 15.1-RELEASE-p7: `smith` (UFS root, distribution sets) and `langrishe`
(ZFS root, pkgbase). `check`, `plan`, `apply` (with `-start` and
`-admin`), a second `apply`, `rollback` of an apply and of a remove,
`upgrade` (both refusals and the success path) and `remove` (default and
`-revert-host -purge-data`) ran against the real hosts; rc.conf and
loader.conf came back byte-identical. Three fixes came out of it (sysrc
refuses dotted names; a second apply with `-start -admin` was not a
no-op; revert left `NAME=""`). Record:
[lab-VM validation](../../tests/integration/setup/results/lab-vm-validation-20261122.md).

```
skep-setup check     [answers]   read-only: what is configured, missing, in conflict, refused
skep-setup plan      [answers]   read-only: the exact changes apply would make
skep-setup apply     [answers]   make them (asks first, or -yes)
skep-setup rollback  [ID]        undo one apply or remove where files are unchanged since
skep-setup upgrade               after "pkg upgrade skep"
skep-setup remove    [-plan]     before "pkg delete skep"
```

Run it as root: it reads `agent.json` (`0600`).

`check`, as root on the real root, also reports whether `skep_agent` is
running, whether it is in maintenance mode (step 8f-2; when the agent
answers), and runs the agent's own start check on the paths the rc.d script
would use: the binary, the configuration, the data, database and socket
directories, each with its parents up to `/`, including ACLs. It lists the
paths. A refusal is a `manual` item (exit 1) with the first refused path
and its fix. Extra arguments in `skep_agent_args` are not read; `check`
says so when the variable is set.

| Exit status | Meaning |
|---|---|
| `0` | done, or nothing to do |
| `1` | `check`: something for `apply` or for you; any command: not confirmed |
| `2` | usage |
| `3` | refused: nothing was (or would be) done. `upgrade` also exits 3 for a failure before the agent's stop (for example a backup), after clearing the agent's drain, or with an older agent after starting `skep_api` again; its message says what was left |
| `4` | **incomplete**: changes were made and the run failed or its result could not be verified. The message starts `incomplete:`. `upgrade`: the stop of `skep_api` or of `skep_agent` failed (it may have taken effect), the agent was stopped and did not come back as the new build (its start or its check failed), `skep_api` did not come up after the agent's restart, the agent did not answer on its socket within the wait, or its health was not `ok`; and from step 8c-2 `skep-cluster init` failed, the `skep_cluster_enable` line could not be added, `skep_cluster` did not come up with a leader, the import of the host's users did not finish, or (step 8f-1) the postponed backup of the cluster store failed (see [Upgrades](#upgrades)). `apply`: an action failed after earlier ones changed something, or the failed action may itself have changed something (a failed service stop always counts), or the administrator's creation failed after other changes or was killed or timed out. `rollback`: it failed after restoring or removing some files. `remove`: as `apply`. See [Failures part way](#failures-part-way) |

## A fresh host from the package

The whole path, as run on blazanov (a ZFS-root lab VM nested under KVM,
RACCT off, one NIC) on 2026-12-05
([results](../../tests/integration/release/results/0.2-983b91f-20261205.md)).
Build the package first ([packaging](packaging.md)); then, as root:

```sh
pkg install ./skep-0.2.0.pkg                 # pulls edk2-bhyve; creates skep (409) and skep-cluster (410)
skep-setup check -mgmt vtnet0 -pool zroot    # read-only; exit 1 lists what apply will do
skep-setup plan  -mgmt vtnet0 -pool zroot -start -admin admin
skep-setup apply -mgmt vtnet0 -pool zroot -start -admin admin   # asks yes (or -yes), then the password twice
```

Add the answers your host needs (`-create-bridge`/`-uplink` or `-bridge`
for guest networking, `-no-racct` to leave RACCT off, see
[The answers](#the-answers)). `apply` ends by listing the kernel modules it
configured but did not load: reboot, or run the `kldload` line it prints.
Then `skep-setup check` with the same answers shows the agent, the
cluster (`1 member(s), leader known, health ok`) and the users
(`not_needed`); `skep-cluster status` shows one member, a leader and
`Listener: none`; and the administrator logs in at
`https://<management address>:8443`. To join this host to a cluster, see
[Joining hosts into a cluster](../administration/cluster.md).

## The answers

| Flag | Meaning |
|---|---|
| `-mgmt IF[,IF]` | **Required.** The management interface(s). Never changed. The first one's current address is the default listen address. Guests are refused on any bridge that contains one |
| `-bridge NAME` | An existing guest bridge to allow-list. Setup changes nothing on it |
| `-create-bridge NAME -uplink IF` | Create a new guest bridge on a spare interface with no address and no other settings, `vlanfilter` on |
| `-pool NAME` | A ZFS pool to allow-list; it must be imported and `ONLINE` |
| `-dir-pool NAME=/PATH` | A directory pool for VM disks; the path must be a real directory (not a symbolic link), owned by root (UID 0), and not writable by its group or others |
| `-listen ADDR:PORT` | The API listen address (default: the management address, port 8443). `0.0.0.0` or `::` only with `-listen-all` |
| `-no-racct` | Do not add `kern.racct.enable="1"` (jail limits other than `disk_quota` are then refused) |
| `-start` | At the end of `apply`, start `skep_agent`, initialise the cluster where there is none (`skep-cluster init`), start `skep_cluster`, then `skep_api` (ADR 0013 amendment 5, D6). A service that does not run and whose `_enable` line is set to anything but `YES` (for example `NO` from an earlier `remove`) is refused in the plan ("skep_X_enable is "NO", perhaps from an earlier remove: set it to YES, then run apply again"), so nothing is changed: rc.d would exit 0 without starting it. After each start, `service X status` must succeed within 10 s, or the start fails naming the `_enable` line |
| `-admin NAME` | Create the first administrator (asks for the password, twice, without echo). Needs `-start`, or `/var/db/skep/api` to exist already (the API has run once); otherwise the plan refuses, because `skep-api admin create` run as root first would create the API's data directory owned by root ([ADR 0012 amendment](../decisions/0012-installer.md#amendment-2026-11-22-build-decisions-confirmed), build decision 8). Setup runs `skep-api admin create` **as the `skep` user** (UID and primary GID from `/etc/passwd`, never root), and only once `skep_api` has written `/var/run/skep/api.pid` and created `api.db` (it waits up to 30 s). If it fails, every other change stays made, the journal is finished with the error, and setup prints the same `apply` command to retry: it then plans only the administrator. Whether the administrator exists is asked of `skep-api` itself: with no `api.db` the create is planned; with one, `check`, `plan` and `apply` run `skep-api admin exists --username NAME` as the `skep` user with the fixed environment (read-only; it never creates or migrates `api.db`). Exit 0 is `ok`, 1 plans the create, anything else refuses with skep-api's error. Asking needs root; as another user, or with `-root` other than `/`, the plan refuses `-admin` while `api.db` exists. A NAME that exists already is left as it is: `ok` when it is an enabled `admin`, a **warning** when it is disabled or has another role (setup never changes an existing user). |

## What apply changes

| Item | Change | Effect |
|---|---|---|
| `/boot/loader.conf` | `vmm_load="YES"`, `nmdm_load="YES"` if missing | Next boot |
| `/boot/loader.conf` | `kern.racct.enable="1"` unless `-no-racct` | **Only after a reboot** |
| `/etc/rc.conf` | `kld_list+=` the missing ones of `if_epair netgraph ng_socket ng_ether ng_bpf` | Next boot |
| `/etc/rc.conf` | `zfs_enable="YES"` when a pool is named | Next boot |
| `/etc/rc.conf` | With `-create-bridge`: `cloned_interfaces+=`, `ifconfig_UPLINK="up"`, `ifconfig_BRIDGE="addm UPLINK ifuntagged UPLINK 1 defuntagged 1 vlanfilter up"` | Next boot; the plan prints the `ifconfig` lines to run now |
| `/etc/rc.conf` | `skep_agent_enable="YES"`, `skep_cluster_enable="YES"`, `skep_api_enable="YES"` | |
| The cluster | `skep-cluster init` (a one-node cluster, no network port) when this host has none and the agent runs or `-start` is given; see [The cluster](#the-cluster) | Never undone by rollback |
| `agent.json` | Written once (pools, directory pools, bridges, management interfaces), `0600 root:wheel` | Agent start |
| `api.json` | Written once with the listen address, `0640 root:skep` | API start |
| `/var/db/skep/media` | Created `0700 root:wheel` | |

Every `rc.conf` and `loader.conf` change goes through `sysrc`, except
`kern.racct.enable`: FreeBSD 15.1's `sysrc` refuses a name with a dot
("name contains characters not allowed in shell", for setting, reading
and `-x` alike), so setup appends that one line itself (and `remove
-revert-host` deletes exactly that line), replacing the file atomically
with its mode and owner and syncing the directory; a `loader.conf` that
is not a regular file (a symlink, for one) is refused, never followed.
Every result is read back and checked. A variable already set to another value
is a **conflict**: reported, never overwritten. Each variable is read
again just before its `sysrc NAME=` (or, in `remove`, `sysrc -x`); if
someone set or changed it after the plan, that one change is **skipped**
(printed, and recorded in the journal) and the rest of the run goes on.

`agent.json` and `api.json` are created, never rewritten. One that exists
and that setup did not write is the administrator's: setup parses it and
compares the allow-lists (`storage.pools`, `storage.directories`,
`network.bridges`, `network.management_interfaces`) or the listen address
(`listen_address`; absent means skep-api's default `127.0.0.1:8443`) with
the answers. The same is `ok` and the file is left as it is; different is
a **conflict**, printed with setup's proposed content; a file that is not
JSON is **refused**.

Every program setup runs as root is named by its absolute path
(`/usr/sbin/service`, `/usr/sbin/sysrc`, `/usr/sbin/pw`, `/usr/bin/fstat`,
`/sbin/zfs`, `/sbin/zpool`, `/sbin/ifconfig`, `/usr/sbin/jls`,
`/sbin/sysctl`, `/sbin/kldstat`, `/bin/freebsd-version`) and gets a fixed environment
(`PATH=/sbin:/bin:/usr/sbin:/usr/bin:/usr/local/sbin:/usr/local/bin`,
`HOME=/`; `TERM` is kept only for the interactive `admin create`).
`apply`, `rollback`, `upgrade` and `remove` set umask `022` first. With
`-root` other than `/` (tests), anything that acts on this host's
services or accounts (`-start`, `-admin`, `remove`'s service stops and
`pw`, and `upgrade` as a whole) is refused.

**Kernel modules.** The `loader.conf` and `kld_list` lines take effect at
the next boot; setup never loads a module itself. `check`, `plan` and the
last lines of `apply` therefore compare the guest modules the boot
configuration loads (`vmm`, `nmdm`, and `if_epair netgraph ng_socket
ng_ether ng_bpf` from `kld_list`, including the ones this plan adds) with
what the kernel has now (`kldstat -q -m NAME`; a module compiled into the
kernel counts as loaded). Each one configured but not loaded is listed in
one **warning**, with what does not work without it. A reboot is always the
complete fix. `kldload` loads modules only: loader tunables added since boot
(`kern.racct.enable` when setup added it) still need the reboot. The warning
also prints a `kldload` command for the modules that are safe to load now, for
example

```
  warn     kernel modules                     configured but not loaded: vmm nmdm
                                                ...
                                                $ shutdown -r now
                                                $ kldload -n vmm nmdm
```

`vmm` reads its `hw.vmm.*` tunables from the kernel environment when it
loads, and `kldload` does not read `loader.conf`. Setup therefore compares
each `hw.vmm.*` line of the loader's files with `/bin/kenv -q NAME`. The
files are read in the loader's order: `loader.conf`, each file named by
`loader_conf_files`, the `*.conf` files of `loader_conf_dirs`
(`loader.conf.d`), then `local_loader_conf_files` (`loader.conf.local`);
`product_vars` directories are not read. If one differs, is absent, or cannot be read, `vmm`
is left out of the printed command and the warning says that loader tunables
for vmm set since the last boot are not applied by kldload, so reboot.

A `hw.vmm.*` variable in the kernel environment that no loader file sets
any more gets its own warning: it applies until the next boot and is then
lost.

The warning does not change any exit code. Until the modules are loaded
the agent's health can read `degraded`, and `upgrade` then exits 4
(incomplete) with the same list in its message. `apply` does not load
them, since apply never changes the running kernel: setup reports them
and tells you to reboot (or load the ones it prints yourself; Andy's
decision, 2026-11-23).

**Firmware.** `check` and `plan` print a **warning** when the bhyve UEFI
firmware is missing (`BHYVE_UEFI.fd` or `BHYVE_UEFI_VARS.fd` in
`/usr/local/share/edk2-bhyve`, the files the agent opens): it names the
package, `edk2-bhyve`, and says VMs cannot be created without it. The skep
package depends on it, so a package install has it
([packaging](packaging.md)); the warning is for a host installed by hand,
or one where the firmware was removed afterwards. Setup never installs it:
`pkg install edk2-bhyve`.

## The cluster

From step 8c-1 of ADR 0013 the users are `skep-cluster`'s, so `skep_api`
needs a running `skep_cluster` for its logins. Setup never links the
cluster code: it runs `/usr/local/sbin/skep-cluster` as root with its
fixed environment and reads at most 1 MiB of what it prints; every string
from it (or from `skep-api`'s commands) is cleaned of control and format
characters before setup prints it (line by line: output over several
lines keeps its line breaks), and is never acted on except to refuse. A
node name from it appears in a printed command only when it has the shape
of a node name (letters, digits, dots and hyphens); otherwise the command
shows `NAME` and says the name could not be shown.

- **The account.** `skep-cluster` (UID and GID 410), checked like `skep`:
  missing or half there is refused, other numbers are a warning.
- **The cluster**, decided by `skep-cluster init -check` (read-only; it
  prints `initialised` or `not-initialised`, and fails on a data
  directory that a join, a wipe or a key rotation left: see below):

  | State | Plan |
  |---|---|
  | initialised | `ok` |
  | not initialised, the agent runs or `-start` | `add`: `skep-cluster init` |
  | not initialised, the agent does not run, no `-start` | manual: run the same `apply` again with `-start` (init reads the node ID from the running agent) |
  | `init -check` fails | `apply` refuses ("skep-cluster init -check failed, so apply cannot tell whether to initialise this host: …" with skep-cluster's text); `check` and `plan` warn with the same text |
  | cannot ask (not root, `-root` other than `/`) | `apply` refuses; `check` and `plan` say it was not checked and why |

  `not-initialised` means a host with no cluster store and none of what a
  stopped join, wipe or key rotation leaves. `init -check` and `init`
  both refuse, change nothing, and name what ends it (8c-2 review, F2):

  | In `/var/db/skep/cluster` | Answer names |
  |---|---|
  | `wipe.json` (with or without a store) | `skep-cluster leave --wipe` again |
  | `join.json` and no `state/` | `skep-cluster join --abandon` (or start `skep_cluster` to let the join go on) |
  | one `standalone.*` directory, no `state/`, no `join.json` | start `skep_cluster`: it puts the one-node cluster back |
  | several `standalone.*` directories, no `state/`, no `join.json` | the service refuses to start with them: keep one, move the others out |
  | `rotate.json` and no `state/` | delete it and `node.key.next` if no member lists this node's next pin |

  `init -check` runs as root and opens no file in that directory: it looks
  at the names with `lstat` only, so a symbolic link or a FIFO there is not
  followed or waited on. A `join.json` beside `state/` is `initialised`
  whatever its phase; a join left in phase `abandoning` is refused by the
  service's start rule (run as the account), so `apply` fails at the start
  with that text.

  A store with `rotate.json` (a key rotation under way) or with
  `join.json` (a join in progress) is `initialised`.

  When the running agent is another build than `skep-setup`, the init is
  refused with "run skep-setup upgrade". The init waits up to 60 s for
  the agent's socket; a failed init counts as "may have changed" (exit
  4), and **rollback never undoes it** (`remove -purge-data` deletes it).
- **Before the administrator**, apply waits up to 30 s until
  `skep-cluster status` shows a leader and a state machine that is not
  stopped: the administrator is written through the cluster.
- **check** (as root, on the real root) also prints whether
  `skep_cluster` runs, one line of its status (cluster ID, members, leader
  known, health), and the import state of the host's users: `pending` is
  an item for you with the command, `unmigrated` asks for `skep-setup
  upgrade`.
- At boot `skep_api` starts after `skep_cluster` (its rc.d script
  REQUIREs it); a disabled `skep_cluster` does not stop `skep_api`, which
  then lets only administrators log in, degraded.

## What it refuses

`apply` does nothing at all while any of these stands:

- FreeBSD other than 15.x, an architecture other than amd64, or a kernel
  and userland at different releases (15.x other than 15.1 is a warning);
- no `rc.conf`;
- a management interface that does not exist, has no `ifconfig_` line,
  or has one with neither an address nor DHCP (**DHCP is accepted with a
  warning**: the listen address is the current lease's);
- a bridge to allow-list that has a management interface as a member
  (now, by `ifconfig`, or in `rc.conf`), does not exist, or exists but is
  not a bridge;
- a new bridge whose uplink is a management interface, does not exist,
  has an address (now or in `rc.conf`), has other settings or aliases, or
  is in another bridge (now, by `ifconfig`, or in `rc.conf`); or a new
  bridge name that exists already;
- only one of the `skep` user and group, a `skep` user with a login shell
  or a home, no `skep` account at all (the package creates it), or UID or
  GID 409 held by another name;
- an `agent.json` or `api.json` it did not write and cannot parse;
- a pool that is not imported or not `ONLINE`; a directory pool that is a
  symbolic link, not a directory, not owned by root, or writable by its
  group or others;
- `0.0.0.0` without `-listen-all`; no address to listen on;
- an earlier run that did not finish (roll it back first);
- a `/var/db/skep` or `/var/db/skep/setup` that is a symbolic link or not a
  directory (either may be missing), or any of `/var/db/skep/setup`,
  `/var/db/skep`, `/var/db`, `/var` not owned by root or writable by its
  group or others: every command that reads or writes there (`check`,
  `plan`, `apply`, `rollback`, `upgrade`, `remove`) stops with exit 3 before
  using it.
  As root on FreeBSD the same directories, and every parent up to `/`, must
  also pass the agent's start-check rules, including ACLs: an ACL beyond the
  mode bits is refused (exit 3) with its fix.

Bridges are judged as they are **now** as well as by `rc.conf`: setup
reads `ifconfig -g bridge` and each bridge's `member:` lines and `bridge
flags` (`VLANFILTER`). An allow-listed bridge that exists only at run time
(no `ifconfig_` line in `rc.conf`) is a warning, because it is gone after a
reboot; so is `vlanfilter` that is on now but not in `rc.conf`. When the
members now and in `rc.conf` differ, the plan shows both. If `ifconfig -g
bridge` itself fails, `check` and `plan` stop with the error rather than
assume there is no bridge (on FreeBSD 15.1 it exits 0 with no output when
there is none), as they do when one bridge cannot be read.

For an allow-listed bridge without `vlanfilter`, setup first looks for
Skep guest ports among its live members (`epair*`, `tap*`). If there are
any, it prints no live steps and no `sysrc` step: stop the Skep guests on
this bridge first, then run `plan` again. Setup never sets a PVID on a
guest port; the agent sets each one when the guest starts. Otherwise the
steps are:

- **`vlanfilter` in `rc.conf` but off now**: an item of its own saying so.
  It takes effect at the next boot, or run the printed live steps now;
  there is no `sysrc` step, because the line already has it.
- **a bridge that exists now**: the live steps (each member's PVID with
  `ifuntagged MEMBER 1`, then `defuntagged 1`, then `vlanfilter`, then
  `ifconfig MEMBER up`, because adding a member does not bring it up), run
  from the console, then the `sysrc` lines that keep it across reboots.
- **a bridge that exists only at run time**: also
  `sysrc cloned_interfaces+="BRIDGE"`, unless `cloned_interfaces` already
  names it; without it the bridge is not created at boot.
- **a bridge in `rc.conf` not created yet**: only the `sysrc` line.

The `sysrc ifconfig_BRIDGE=` line names only real uplinks: for a bridge in
`rc.conf`, its `rc.conf` members (the existing line, with `ifuntagged`,
`defuntagged` and `vlanfilter` added where missing); for a run-time
bridge, its live members. An uplink with no `ifconfig_` line also gets
`sysrc ifconfig_UPLINK="up"`; an existing line is never replaced, and if it
does not bring the uplink up the item says to add `up` by hand. Every
interface name put into a printed command must be letters,
digits, `.` and `_`, and every word of a reprinted `rc.conf` line letters,
digits and `. _ : / -`; otherwise setup prints no steps for that bridge and
says which name stopped it.

A file that is not plain `name=value` lines (shell code, a substitution,
a sourced file), or a variable set in `rc.conf.local` or `rc.conf.d`,
makes setup edit nothing there and print the steps instead.

Never touched: any pool, any existing bridge (for one without
`vlanfilter` it prints the safe order: each member's PVID, then
`defuntagged`, then `vlanfilter`), routes, `pf`, `devfs.rules`,
`login.conf`, `sysctl.conf`, running guests.

## The journal and rollback

Each `apply` (and `remove`) creates `/var/db/skep/setup/<UTC timestamp>/`
(`0700`), with a copy of every file before its first change and
`journal.json`: each action, and the SHA-256 of the file before and
after. A second `apply` with the same answers finds nothing to do and
writes no journal: with `-start`, a service that is running already
(`service NAME status`) is `ok`; with `-admin`, a username that exists in
`api.db` is `ok`. The journals do not decide this: they survive
`pkg delete` and `remove -purge-data`, so after a reinstall a journal's
`admin-create` says nothing about the new database (finding 1 of PR #52).

`skep-setup rollback [ID]` (default: the newest run) first prints the
run it would undo (its ID, command, start time, and how many changes it
made), then asks. Without an ID it takes the newest run not rolled back,
and says so in its question: after an upgrade from 0.1 that is the
upgrade's own one-line journal (the `skep_cluster_enable` line), not the
install's `apply`. To undo an earlier run, give its ID (the directory
name under `/var/db/skep/setup/`). It puts a file back only if it is still byte-identical
to what the run left (a new file renamed into place, with the current
owner and mode, synced); a file changed since is reported and left alone.
Files and directories setup created are removed. It does not stop or
start services, delete the administrator, unload modules or destroy
interfaces. If an `apply` fails part-way, it stops, and the next `plan`
refuses until that run is rolled back (a failed `-admin` is the
exception, above).

A journal directory without a readable `journal.json` (a run that
stopped before its first save, a damaged file, or one whose format or ID
this skep-setup does not understand, such as a newer version's or a
directory copied under another name) does not make every
command fail: it shows as an unfinished run with no recorded changes,
which the plans refuse on until `skep-setup rollback ID` clears it.
Rollback then undoes nothing (setup cannot tell what that run changed),
keeps a damaged file as `journal.json.unreadable`, and names the run's
`files/` directory.

## Failures part way

When `apply`, `rollback` or `remove` fails, the exit status says whether it
had changed anything. A failure before any change stays exit 3. After a
change it is exit 4, and the message lists what was changed, what may have
changed (the failed action, when setup cannot show it left things as they
were), what was not changed, and what to do next:

| Failure | Running the same command again |
|---|---|
| `apply`: an action failed | Not yet. The plan refuses until `skep-setup rollback ID` undoes the run. Rollback puts the files back; it does not stop services or delete users |
| `apply`: only the administrator's creation failed | Safe. The journal is complete and the command plans only the administrator |
| `rollback`: failed part way | Safe. Files already put back are left as they are. It can fail the same way until the cause is fixed |
| `remove`: an action failed | Not yet. The plan refuses until `skep-setup rollback ID` clears the run. Rollback puts back the `rc.conf` and `loader.conf` lines; it does not start services, restore deleted data, or create the account again |

An `apply` or `remove` that failed with exit 3 also leaves an unfinished
journal, so it too needs `skep-setup rollback ID` before the next run; that
rollback has nothing to undo. An `apply` whose only action is the
administrator's creation changes nothing when the command exits with an
error: exit 3, and it can be run again. If that command was killed or timed
out, setup cannot tell whether the administrator was created: exit 4, listed
under "May have changed", and running the same command again is still safe.

A failed service stop is always "May have changed", even if the service
still runs, because the stop signal may have been delivered.

## Upgrades

```sh
pkg upgrade skep                   # from a repository; a package file: pkg install -f ./skep-<version>.pkg
skep-setup upgrade                 # asks you to type yes; without a terminal (a script, ssh): -yes
```

`upgrade` refuses, changing nothing, unless the installed `skep-agent`,
`skep-api`, `skep-cluster` and `skep-setup` are one build, and while any agent task is
**pending or running**. A task interrupted by the agent restart is never
resumed or re-run: it ends `interrupted` and must be resubmitted, so only
`-force` upgrades over unfinished tasks. It reads the tasks from the
database the agent's configuration names (`agent.json`, or
`skep_agent_config`, with `skep_agent_data_dir`); if that database is
missing while the agent answers on its socket, it refuses, since it would
be reading the wrong configuration. `-keep` must be at least 1, and
`/var/db/skep/backup` must be creatable, before anything is stopped. A
service whose data directory is not the default (`skep_agent_data_dir` or
`skep_api_data_dir` set in `rc.conf` to anything but `/var/db/skep`) is
refused before anything is stopped: upgrade backs up and checks only the
default layout, so upgrade that host by hand as
[Upgrading a host](upgrading.md) describes (the general steps).
For the cluster (ADR 0013 amendment 5, D10) it also refuses, before
anything is stopped: no `skep-cluster` account; `skep_cluster_enable` set
to anything but `YES` ("set it to YES, then run upgrade again"); an
unset `skep_cluster_enable` in an `rc.conf` setup cannot edit (it prints
the `sysrc` line to run by hand), or while an unfinished journal stands;
a non-default `skep_cluster_data_dir`, `skep_cluster_config`,
`skep_cluster_socket_dir` or `skep_cluster_run_dir`; a failing `init
-check`; and a running `skep_cluster` whose status cannot be read or shows
this node joining (`skep-cluster join --abandon`), rotating its key
(`skep-cluster key rotate --abort`) or removed (`skep-cluster leave
--wipe`). A stopped state machine is not refused: the new build may apply
it. An initialised `skep_cluster` that does not run is started. Then
it:

1. makes sure no new task is accepted, in one of two ways, and waits for
   the unfinished ones, up to `-wait` (default `60s`; `-wait 0` does not
   wait):
   - **drain** (an agent from step 8d-1 on): it sets the agent's drain and
     renews it. `skep_api` keeps running: users read and see their running
     tasks, and a new task gets `503 node_draining` with the reason
     `upgrade`. If tasks remain and there is no `-force` it clears the
     drain and **refuses** (exit 3); nothing was restarted. A drain that is
     already active (another upgrade, or a join) refuses before anything
     changes. A node in maintenance mode (step 8f-2) is upgraded like any
     other; one printed line says that it stays in maintenance;
   - **API stop** (an older agent, 0.1; one printed line says so): it stops
     `skep_api` (a service that is not running is left as it is, here and
     for `skep_agent`) and reads the agent's tasks again. If some remain
     and there is no `-force`, it refuses (exit 3): it starts `skep_api`
     again, checks its pid file and that it runs the installed file, and
     stops there;
2. makes **three backups** into `/var/db/skep/backup/<running
   build>-<timestamp>/` (keeping the newest 3, `-keep`): `agent.db` and
   `api.db` (`skep-agent db backup`, `skep-api db backup`) and the cluster
   store, `cluster-store.json` (`skep-cluster db backup`). The last one is
   **postponed** to step 6 when the running `skep-cluster` cannot hand it
   out (a build before step 8f-1, a stopped state machine) or does not run;
   a host that had no cluster before this upgrade has nothing to back up.
   A failed backup refuses (exit 3) with nothing restarted;
3. stops `skep_agent`, starts it (its schema migrations run) and checks
   the running process is the installed file at the new build. **From the
   agent's stop on, Ctrl-C does not interrupt the upgrade**: stopping half
   way would leave the host without an agent. The commands run in their
   own process group, so the terminal's signal does not reach them either;
   every wait is bounded, and the whole part's limit is their sum (21 min
   50 s with the defaults). The agent's drain ends with its process;
4. only on a host without a cluster: polls the agent's socket (as in 8)
   and runs `skep-cluster init` (a one-node cluster, no network port);
5. only when `skep_cluster_enable` is unset: adds `skep_cluster_enable="YES"`
   with `sysrc`, by the same rules as apply, with a journal of command
   `upgrade` (`skep-setup rollback` and `remove -revert-host` treat it
   like an apply's);
6. stops `skep_cluster` if it runs, starts it, checks its pid file
   (`/var/run/skep/cluster.pid`), that it runs the installed file at the
   new build, and that within 60 s its status shows the new build, a state
   machine that is not stopped and a leader; without them the upgrade
   fails here (exit 4, see below). Within the same 60 s it then waits for
   a settled status: a cluster ID, an up-to-date state machine, the member
   list from the state machine (not the membership file) and this node in
   it. A restarted member hears the leader before it has applied the
   cluster's log, and until then its status shows no cluster ID, no
   members and a health of `unavailable`. Only then it prints the line
   `skep_cluster: cluster <ID>, <n> member(s), leader known, health <status>`.
   A health of `unavailable` is read again every second for up to 5 s
   (within the 60 s) before it counts, and the first settled status with
   another health is the one printed. Two outcomes are reported at the end
   while the remaining steps still run, and the upgrade ends with exit 4
   saying that it need not run again and to check `skep-cluster status`:
   - a leader, but no settled status when the 60 s end: the line as it
     is, then `skep_cluster: the status did not settle within 1m0s:` and
     what is still missing;
   - a settled status whose health is `unavailable`: the line, then
     `skep_cluster: health unavailable:` and each failing critical check
     by name with its text, as `skep-cluster status -json` gives them
     (for example a clock more than 15 s off, or an address that is not
     this host's).
   A health of `degraded` is printed and changes nothing. A node that is
   joining (its line ends `joining (<phase>)`) is printed at its first
   status with a leader, as before. Then the postponed backup: if
   it fails, the remaining steps still run and upgrade ends with exit 4
   ("run skep-cluster db backup as root");
7. starts `skep_api` (after a drain: stops and starts it) and checks it the
   same way;
8. polls the agent's socket, up to 200 s, until it answers and reports the
   new build in `Skep-Agent-Version` (unless 4 did), then reports the
   agent's health. Anything but `ok` ends the upgrade here with exit 4,
   with one exception: a health `degraded` only by the agent's checks
   `maintenance` (a node in maintenance mode stays in it), `backup` (the
   backup directory fails its check, or the last daily copy of Skep's own
   state failed) and/or `set_aside` (set-aside copies
   wait to be discarded), none critical, is accepted. The upgrade prints
   one line for each such check and goes on, ending with exit 0: `agent
   health: degraded only by maintenance mode: accepted (the node stays in
   maintenance)`, `agent health: degraded by the backup check: accepted;
   the backup directory or the last copy of Skep's own state has a problem
   (skepctl backup list --node <this node> and the node's health say
   which)`, and `agent health:
   degraded by the set-aside check: accepted; set-aside copies wait to be
   discarded (skepctl ha set-aside list --node <this node>)`, where `<this
   node>` is the host name. `degraded` by any other
   check, alone or beside these, a critical check, or `unavailable`, is
   still exit 4.
   Setup decides from the checks' names, never their texts. The agent serves its socket only after its start-up
   work, which includes completing any jail stop the restart interrupted
   (up to about 190 s per jail with the default timeouts; ADR 0010
   amendment aa). After 30 s without an answer upgrade prints one line
   saying so (look for `jail_stop_completing` in `/var/log/daemon.log`);
9. reads the import state of the host's users (`skep-api admin list
   --import-state`, as `skep`, waiting up to 30 s, also while it still
   reads `unmigrated` because `skep_api` has not migrated yet). Not `pending`: it is
   printed. `pending` on a node that is alone in its cluster: it runs
   `skep-api admin import-users` (never with `--yes`) and succeeds only if
   the state then reads `done`. `pending` in a cluster of several nodes: it
   prints the steps of [Upgrading a host](upgrading.md) and sends nothing.

Every step is decided from the host's state, so running `skep-setup
upgrade` again after any failure is safe: an initialised host is not
initialised again, the line is not added twice, an imported host is not
imported again. A failure from step 4 on is exit 4; `skep_api` is started
again (after a drain: restarted) before upgrade returns, and the message says what works meanwhile:
without `skep_cluster`, an enabled administrator can log in with a
degraded session of at most an hour, and everyone else gets `503
no_quorum`; with the import unfinished, logins work from the host's own
users and user changes answer `503 users_import_pending` until
`skep-api admin import-users` is run.

**Exit 4, incomplete.** Exit 4 means changes were made and the result
could not be verified. Upgrade exits 4 when the agent was stopped and did
not come back as the new build (its start or its check failed; upgrade
starts `skep_api` again first), when `skep_api` did not come up after the
agent's restart, when the agent did not answer on its socket within 200 s,
or when its health (or reading it) was not `ok`. The agent failing to
stop, or `skep_api` failing to stop, is exit 4 too, because the stop may
have taken effect. After a failed `skep_api` stop the message says whether
`skep_api` was running when checked (a supervisor still holding the failed
stop can stop it afterwards, so check again) and that `skep_agent` was not
restarted; a
`skep_api` that is down gets the usual start, and one still running is left
alone. Find the cause, then run `skep-setup upgrade` again. The message
starts with
`incomplete:`, names the backup directory, and says what to check: the
API's or the agent's log (`/var/log/daemon.log`; `jail_stop_completing`
means the agent is still completing interrupted jail stops and will
answer when they end), `service skep_agent status`, `skep-setup check`,
and, for a degraded health, the kernel modules not loaded yet. For an API
that did not come up, start it with `service skep_api start`. Except when
the agent did not come back (below), running
`skep-setup upgrade` again is safe, since both programs already run the new
build; it backs up and restarts both services again, but does not fix the
cause, and while the agent is still completing interrupted jail stops a
second restart only delays them (each stop is completed at the agent's
next start).

**With the drain**, every refusal before the agent's stop (tasks, a backup,
a lost drain, Ctrl-C) clears the drain and leaves the old agent and the old
API running together: run upgrade again when the cause is gone. If
`skep-setup` itself is killed, the agent refuses new tasks until the drain
expires by itself, within 60 s. A failure after the agent's stop restarts
`skep_api`, so that it runs the new build.

**With the API stop** (an older agent), every refusal or failure after
`skep_api` was stopped (the second look
at the tasks, the wait, a backup, the agent's stop, start or check)
starts `skep_api` again and checks it. The `skep_api` that comes back is
already the **new** build (pkg replaced the file), while `skep-agent` is
still the old one if the failure came before its restart. Until a later
`skep-setup upgrade` completes, the API then answers `503
agent_version_mismatch` to everything that needs the agent, and its
health is `unavailable`. The tasks keep running on the agent; run
`skep-setup upgrade` again once they have finished.

If the **agent** did not come back as the new build, or its stop failed
(exit 4 in both cases), upgrade starts the API and says so; running `skep-setup upgrade` again repeats the same
start, so it helps only once the cause (in `/var/log/daemon.log`) is
fixed. If only the final `skep_api` start fails, the agent is upgraded:
start the API by hand (`service skep_api start`); upgrade need not run
again.
Andy accepted this for 0.1 (2026-11-22, seen on both lab VMs); the drain
(step 8f-1) avoids it.

Running guests are not touched: VM runners and jails survive the agent
restart. If only one of the two services was restarted, the API answers
`503 agent_version_mismatch` until both run the same build.

### Backups by hand

`skep-cluster db backup` is described in
[Joining hosts into a cluster](../administration/cluster.md#backing-up-the-cluster-store-skep-cluster-db-backup).

```sh
skep-agent db backup          # -> /var/db/skep/backup/<version>+<commit>-<timestamp>/agent.db
skep-api db backup            # -> .../api.db
```

Each writes a consistent copy (SQLite `VACUUM INTO`, read-only on the
live database, so the service can keep running), its `.sha256`, and a
listing of the audit archive (names, sizes, SHA-256; the sealed segments
are not copied; each is opened without following a symbolic link and
must be a regular file). The `.skep-backup` marker is written last, so
only a finished backup is counted and pruned; one that failed half way
is left for you. Manual and upgrade backups share one label format,
`<version>+<commit>`. `-dir` names the directory, `-keep N` how many backups
to keep. A downgrade is: install the old package, restore both copies
with the services stopped, start them.

## Removing Skep

```sh
skep-setup remove -plan       # read-only
skep-setup remove             # then: pkg delete skep
```

`remove` refuses while any Skep guest exists, running or stopped (or
use `-keep-guests`: nothing is stopped and nothing will manage them). It
counts them in the database the agent's configuration names; a missing
table is an error, and a missing database while the agent answers on its
socket is refused.
If this host has a cluster (`skep-cluster init -check`), `remove` asks the
running `skep_cluster` whether this node is alone or was removed, and
**refuses otherwise**. Alone means all of: the member list comes from the
state machine (`accepted_by` is `state machine`), which is up to date and
not stopped; the Raft configuration (`servers`) is exactly this node; the
member list is exactly this node; nothing is pending; not joining
(8c-2 review, F1). Otherwise it says what it saw ("the Raft
configuration has 3 servers", "the member list is not current yet (it
comes from the membership file): try again in a moment", …) and names
`skep-cluster remove NAME` on another member and then `skep-cluster
leave --wipe` here; pending admissions must be withdrawn first; a joining
node needs `skep-cluster join --abandon`; no answer asks you to start
`skep_cluster` so that remove can see. There is no override, and the
check trusts the running service's answer. `upgrade`'s import of the
users uses the same rule, and waits up to 30 s while the member list is
only not current yet.
It stops `skep_api`, `skep_cluster` and `skep_agent` and sets the three
`_enable` variables to `NO`. By default it keeps everything else (answer 11):

- `-revert-host` also removes the lines setup's applies added, where
  they are unchanged since ([ADR 0012
  amendment](../decisions/0012-installer.md#amendment-2026-11-22-build-decisions-confirmed),
  build decision 14):
  - a variable setup set is removed (`sysrc -x`) only while it still has
    setup's value; one changed since is reported and left alone;
  - from `kld_list` and `cloned_interfaces` only the words setup added are
    removed (`sysrc NAME-="..."`). Apply records only the words that were
    missing, so a module you had listed before apply (`if_epair` or
    `if_epair.ko`) stays, as does anything you added since that setup did
    not add. Rolling back the apply or the remove keeps them too;
  - a list that apply created (absent before it, per the apply's backup)
    and that holds nothing but setup's words is deleted (`sysrc -x`):
    FreeBSD's `sysrc NAME-="..."` leaves `NAME=""` behind, so this is what
    returns `rc.conf` to its bytes before apply;
  - `zfs_enable` is **kept** while any pool is imported (without it the
    pools are not imported at boot); the plan says so;
  - words are removed one per `sysrc NAME-="WORD"` call;
  - rolled-back applies are ignored; in a file that is not plain
    `name=value` lines, nothing is edited and the `sysrc` steps are printed
    for you.

  Modules stay loaded and interfaces exist until the next boot.
- `-purge-data` (always asks, even with `-yes`) deletes `/var/db/skep`
  except setup's journals (node identity, databases, audit logs and
  archives, backups, the TLS key, install media, and the cluster's node
  key, store and cluster audit in `/var/db/skep/cluster`), `agent.json`,
  `api.json` and `cluster.json` (copies stay in the journal), and the
  `skep` and `skep-cluster` accounts. A symbolic link inside the data
  directory is removed as a link, never followed; `/var/run` is left. It is
  **refused while any Skep guest is running**, with `-keep-guests` too.
  Skep keeps no ZFS encryption key ([ADR 0010](../decisions/0010-storage-and-jails.md):
  the operator holds them); remove looks up the encryption roots of the
  datasets under each pool's `skep` dataset, and if one's `keylocation`
  is a file under `/var/db/skep`, `-purge-data` is refused (without it,
  a warning). When that check cannot run (`zfs list` or `zfs get` failing
  for a pool that is imported), `-purge-data` is refused too, not warned
  or skipped; without it, the plan warns that it is unknown. A pool that
  is not imported is reported as not checked; a pool whose `skep` dataset
  does not exist has nothing to check. The pools are read as the agent
  reads them (`agent.json`, or `skep_agent_config`); without that file the
  agent has no pools. One that cannot be read or parsed stops `remove`
  before any plan, with or without `-purge-data` (the guest count reads it
  first).

It never destroys a dataset; it lists the ones under each pool's
`skep` dataset for you.

**The guard against removing Skep under running guests is `skep-setup
remove`**, which refuses while Skep guests exist; run it before `pkg
delete`. `pkg delete` itself does not refuse: pkg 2.9.2 (measured on both
lab VMs, 2026-11-22) stops on a failing pre-deinstall script only with
`DEVELOPER_MODE` on, and by default prints "DEINSTALL script failed" and
deletes the files anyway (exit 0). The package's pre-deinstall script
therefore prints a **warning** while a Skep guest is running (jails named
`skep-*` in `jls`, VMs named `skep-*` in `/dev/vmm`, also when
`skep_agent` is stopped), saying that pkg deletes the files anyway and
naming `skep-setup remove`; it keeps exit 1 for a pkg that does honour
it. It is silent during `pkg upgrade`. `pkg lock` was considered and
rejected: it would also block `pkg upgrade`. ([ADR 0012 amendment, the
pre-deinstall guard](../decisions/0012-installer.md#amendment-2026-11-22-fix-round-the-pre-deinstall-guard-and-the-review-fixes).)
A failing pre-install, by contrast, does stop `pkg add`.
