# Backups

A **backup** of a guest (a VM or a jail) is one file that holds every one of
the guest's disks in full, with the guest's definition. It is written into a
directory you name on each node. You can restore it **as a new guest** on any
node whose backup directory holds the file, or **over the original guest** on
the node that owns it; the guest's disks as they were are then kept aside
until you discard them.

A backup is a file, not a snapshot: the snapshot Skep takes to write it is
destroyed when the file is complete.

## Setting the backup directory

Each node has one backup directory, set in `/usr/local/etc/skep/agent.json`
(root's file; the API cannot change it):

```json
{
  "backup": { "directory": "/var/skep-backup" }
}
```

Create the directory first, then restart the agent with no guest running on
the node:

```sh
install -d -o root -g wheel -m 0700 /var/skep-backup
service skep_agent restart
```

Without the key, every backup and restore on that node is refused with
`backup_refused` (or `restore_refused`) reason `not_configured`: "this node
has no backup directory: set backup.directory in agent.json and restart
skep_agent".

### The directory's rules, and why

The agent runs as root. It must never follow something an unprivileged
account controls, or a backup could be written, or a restore read, through a
link someone else placed. So:

- The path must be absolute, not `/`, and outside the agent's data directory,
  Skep's datasets (the mount points under `storage.dataset_root`) and every
  directory pool. The agent refuses to load or start otherwise.
- **The directory and every parent up to `/`** must be owned by root, not
  writable by group or others, a real directory and not a symbolic link.
  The agent checks this at start, before every backup, restore and listing,
  and every 10 minutes. A failed check refuses the operation with reason
  `directory_unsafe` and says which component failed and why.
- Inside it the agent makes one subdirectory per guest, named by the guest's
  ID, mode 0700, and files of mode 0600. It never replaces a file and never
  follows a link.
- **The agent deletes no backup file.** The only files it removes are its
  own unfinished `.partial` files. Deleting old backups is yours to do.

### A directory on NFS

A directory on an NFS mount is allowed. Two things to know:

- With root squashing (the NFS default), the agent's writes fail and the
  check says so. Without it, the NFS server's administrators control the
  files the agent reads at a restore. The checksums and the strict reader
  limit what a changed file can do, but a backup is only as trustworthy as
  the directory it is in.
- **The agent does not check that the mount is present.** If the NFS mount
  is missing, the mount point is an ordinary local directory, and a backup
  is written to the local disk.

## Backing a guest up

```
skepctl jail backup create web1 --wait
skepctl vm backup create db1 --wait
```

The backup runs as a task on the guest's node; `--wait` follows it and
prints the file's name and size. The API route is `POST
/api/v1/vms/{id}/backups` or `POST /api/v1/containers/{id}/backups` and needs
the `backup:manage` permission. It works without quorum: a backup changes
nothing shared.

- **A running guest** is backed up from one snapshot of all its disks, taken
  at one instant. The backup is **crash-consistent**: it holds what a power
  cut at that instant would leave. Stop the guest first, or quiesce its
  applications, if that is not enough.
- The file is named `<guest name>-<UTC time>-<backup ID>.skepbak`, in
  `<directory>/<guest ID>/`, for example
  `web1-20261209T160000Z-7c1e….skepbak`. Skep trusts the file's header, never
  its name.
- **The file holds every disk's contents in full, uncompressed.** A
  compressing ZFS dataset under the directory saves the space.
- The file is written as `<name>.partial` and renamed when it is complete; a
  failed or cancelled backup removes its `.partial` and its snapshot. A
  `.partial` left by a crash is removed by the next backup of that guest.

Skep refuses, before anything changes:

| Reason | Meaning |
|---|---|
| `not_configured` | The node has no backup directory. |
| `directory_unsafe` | The directory failed its check; the text says why. |
| `directory_pool` | The guest, or one of a VM's disks, is in a directory pool. |
| `encrypted` | One of the guest's datasets is encrypted. |
| `several_pools` | A VM's disks are in more than one ZFS pool. |
| `no_zfs_disk` | A VM has no disk in a ZFS pool. |
| `busy` | Two backups are already running on the node. |

A backup fails with `no_space` when the directory has less free space than
the streams need; the error gives both figures. Install media is not backed
up. A delete, a rollback or a disk change of the guest cancels a running
backup of it. A backup and a replication of the same guest can run at once.

## The daily backup job

A guest can have a **daily backup job**: Skep backs it up once a day and
keeps its newest N backup files.

```
skepctl jail backup job set web1 --keep 7     # --keep 1 to 365, default 7
skepctl jail backup job show web1
skepctl jail backup job off web1
```

(`skepctl vm backup job …` for a VM.) The API routes are `GET` and `PUT
/api/v1/vms/{id}/backup-job` and `/api/v1/containers/{id}/backup-job`;
reading needs `vm:read` or `container:read` and works without quorum,
setting needs `backup:manage` and quorum. The job is part of the cluster's
state (feature level 2), so every node knows it; the guest's owner runs it.

- **The hour.** Each node's daily backups start at its own
  `backup.daily_hour` in `agent.json`: an hour from 0 to 23, **in UTC**,
  default 2 (02:00 UTC). It is read when the agent starts; the API cannot
  change it. `job show` prints it.
- **Once a day.** The owner's `skep-api` starts a guest's daily backup at
  its first look at or after the hour (it looks every few seconds and
  reads each guest's state at least once a minute), unless one already
  started that UTC day, or a backup of the guest is running (a daily
  backup that was cancelled, or interrupted by a restart of the agent,
  does not count: the next look starts another). A job set
  after the hour has its first daily backup at once. A day whose backup
  never started (the node was down all day after the hour) is not made up:
  the next is the next day's.
- **One at a time.** Each `skep-api` runs one daily backup at a time; the
  guest that has waited longest goes first.
- **Waiting is not failing.** A daily backup that cannot start because the
  guest is busy with another task, two backups already run on the node,
  the node drains or is in maintenance, is tried again every 60 s; one
  whose agent does not answer, every 15 s. `job show` says why it waits.
- **Failure.** A daily backup that fails (or is refused, for example
  `directory_unsafe`) is tried again the same UTC day 10 minutes after it
  ended, then 20, 40 and so on, at most 2 hours apart. The next UTC day
  starts again at the hour. `job show` gives the failures in a row and the
  next try; the health check `backup_jobs` names the guest.
- **Without quorum** the owner's `skep-api` goes on with the jobs it last
  read while it had quorum, but **keep N is not applied** to those
  backups: no file is removed while the node cannot confirm the job. A
  `skep-api` that has not read the cluster's state with quorum since it
  started runs no daily backup.
- **A restart** of `skep-api` loses nothing: the agent's own task history
  says which daily backup ran today.
- **Turning a job off, or deleting the guest, removes no backup file.**
  The guest's files stay in its subdirectory until you remove them.

The backups the job makes are ordinary backups (the actor in the task
history is `skep:backup`): they list, copy and restore as any other.

### Keep N

After every successful backup of a guest that has a job, the backup's own
task removes the guest's oldest backup files so that the newest N stay.
This includes **backups by hand** (`backup create`) of a guest with a job:
their answer says what keep N removed, or why it was not applied ("keep N
is not applied: the guest has no backup job", "… this node has no quorum",
and so on).

Exactly these files are counted and may be removed, and nothing else:

- regular files (a symbolic link is never followed) directly in
  `<directory>/<guest ID>/`;
- named `*.skepbak`;
- whose header can be read and names this guest;
- whose name is exactly the one Skep gave the file:
  `<guest name in the header>-<the header's UTC time>-<backup ID>.skepbak`.

They are ordered by the time in their header (newest first, then by backup
ID); the newest N stay, and the file the backup has just written always
stays. Only the headers are read. A file at the top of the directory,
another guest's subdirectory, a renamed file, a file whose header does not
read, a directory, a link and a `.partial` are **neither counted nor
removed**; the result counts the entries it left alone. Each removal is
named in the task's result and audit entry, with the file's backup ID and
size. A file that cannot be removed is named, the others are still
removed, and the backup still succeeds; so does a backup whose
subdirectory cannot be listed (then nothing is removed).

**To keep a file for good,** rename it (any name other than the one Skep
gave it) or move it out of the guest's subdirectory, for example:

```sh
cp -p /var/skep-backup/<guest-id>/<file>.skepbak /var/skep-backup/keep-web1-before-upgrade.skepbak
```

`backup list` still lists it, and it can still be restored.

## Skep's own state

Each node copies **Skep's own state** once a day, on its own: it needs no
cluster, no quorum and no `skep-api`, and nothing in the API starts or
steers it. The agent looks once a minute, the first time one minute after
it starts. At the first look at or after `backup.daily_hour` (UTC) on a
node with a backup directory, the agent runs the agent's task
`node.state_backup` (actor `skep:backup`):

1. After the backup directory's check, `skep-cluster db backup` runs
   **first** (on a host with a cluster: `skep-cluster init -check` says
   so). While it answers that `skep_cluster` is not running (exit 4) or
   cannot hand out a backup now (exit 3), it is run again every 15 s for
   **up to 5 minutes**; the task's progress says "waiting for
   skep_cluster". So a copy that starts while `skep_cluster` restarts, on
   an upgrade or at boot, waits for it. Then `skep-agent db backup` and
   `skep-api db backup`. All three write into
   `/var/db/skep/backup/daily-<UTC>/`, as `skep-setup upgrade` does (each
   prunes `/var/db/skep/backup` to the newest 50 sets, upgrades' and daily
   ones together). A host with no cluster has no `skep-cluster` part, and
   that is not a failure.
2. Every regular file of that directory is copied into
   `<directory>/skep-state/<UTC>/`: directories `0700`, files `0600`,
   root's, with a marker file `.skep-state`. The copy is written as
   `<UTC>.partial` and renamed when complete.
3. The newest **14** marked copies are kept; an older one is removed only
   when it holds nothing but regular files.

**An incomplete copy.** When a part is missing (for example
`skep_cluster` did not come back within the 5 minutes), what the other
parts wrote is still copied, but into `skep-state/<UTC>.incomplete/`,
**without** the marker: it is not one of the 14 copies and never pushes a
complete copy out. **Only the newest `.incomplete` set is kept**; an
older one is removed under the same rule as an old copy. The task fails,
naming the part (with the last exit code and line) and the incomplete set.

**The next try.** A failed copy is tried again **1 hour** after it ended,
then **2, 4 and 8 hours** after the next failures of the same UTC day; the
next UTC day starts again at the hour. A copy interrupted by a restart of
the agent is tried again at the agent's next look (a minute after its
start), and does not change the health check. The copy is refused
`no_space` before the first byte when the files exceed the free space.
Nothing is started while the node drains or is in maintenance, or without
a backup directory.

**These copies hold every user's password hash, the cluster's state and
the agent's and the API's audit logs.** They are exactly as safe as the
backup directory: keep it root's alone, and anything you copy it to too.
Restoring a node's databases from such a copy is the documented
`db restore` of each program, with the services stopped.

## Copying a backup to another node

To restore on another node, copy the file into that node's backup directory,
at its top level or in a subdirectory one level down, as root, and make it
`0600`:

```sh
ssh root@smith cat /var/skep-backup/<guest-id>/<file>.skepbak |
  ssh root@star 'install -d -o root -g wheel -m 0700 /var/skep-backup/<guest-id> &&
    cat > /var/skep-backup/<guest-id>/<file>.skepbak &&
    chmod 0600 /var/skep-backup/<guest-id>/<file>.skepbak'
```

## Listing backups

```
skepctl backup list --node star
```

One line per file: the backup ID, the guest's name, its kind, when it was
made, its size and the node that wrote it. Only each file's header is read.
A file whose header cannot be read is listed on its own line with the
reason; unfinished `.partial` files too. Two files with the same backup ID
are both marked as duplicates, and a restore of that ID is refused until you
remove one. When the directory's last check failed, that comes first. The
API route is `GET /api/v1/backups?node=<node>` (`system:read`).

## Restoring as a new guest

```
skepctl backup restore 7c1e… --node star --name web1-copy --pool tank
```

`--node` is the node whose directory holds the file; the new guest is made
there. Restore creates a new guest and changes nothing that exists, so it
asks for no confirmation. It needs quorum, `backup:manage`, and `vm:write` or
`container:write` by the backup's kind.

- **The name** defaults to the backup's. It is reserved in the cluster as a
  create's is, so a name in use is refused before anything is read.
- **The pool** defaults to the backup's pool when the node has it in
  `storage.pools`; otherwise name one (`no_pool` lists the node's pools).
- The new guest has a **new ID and new MAC addresses**, so it can run beside
  the original. Its bridges are the backup's; a bridge the node does not have
  is refused (`missing_bridges`).
- **Install media are dropped** (the task's result names them) and the
  template and clone-source fields are empty (the result names the backup's).
  A restored jail's SSH key cannot be changed afterwards, as it has no
  template.
- The guest is created stopped, with no replication.

**A damaged file is refused before anything is received.** The restore reads
the whole file and checks the checksum of every disk, of the header and of
the whole file first. A changed byte fails with `checksum`, a short file with
`truncated`, naming the part. A file from a newer Skep is refused with "this
backup's format N is newer than this build reads (1)".

## Restoring over the original guest

```
skepctl backup restore 7c1e… --node smith --over
```

This puts the backup's disks and settings back on the guest the backup was
made from. `--node` must be the node that owns the guest and holds the file
(copy the file there first if it is elsewhere). The guest must be **stopped**.
skepctl prints what will happen and asks you to type the guest's name back
(`--guest-name NAME` instead, without a terminal). It needs quorum,
`backup:manage`, and `vm:write` or `container:write`.

- The guest **keeps its ID, its name and its MAC addresses**: the MAC of each
  network interface it has today is kept by position; an interface the backup
  has beyond those gets a new MAC. Its pool is the one it is in today.
  `--name` and `--pool` are refused with `--over`.
- A guest with [high availability](high-availability.md) on is refused
  (`ha_on`): turn HA off first.
- Its CPU, memory, disks, interfaces and other settings become the backup's;
  install media are dropped and the template and clone-source fields are
  empty, as for a restore as new.
- **Its present disks and snapshots are set aside, not destroyed.** They are
  renamed under `<pool>/<root>/setaside/<guest-id>-<time>`, protected
  read-only, and listed until you discard them (below). The guest's
  snapshots go with them: its snapshot list is empty afterwards, and the
  task's result names the snapshots that went.
- If the guest is replicated, its **next replication copy is a full copy**,
  because the snapshot the replica was at went with the set-aside copy.
- The guest's entry in the cluster is not changed.

**What is refused, before anything changes** (`restore_refused`, with the
reason): the guest no longer exists (`not_found`: restore it as a new guest
instead); another node owns it (`not_owner`, naming the node: ask with
`--node` that node); the backup is of another kind (`kind`); the guest is
running (`running`); a clone was made from one of its snapshots
(`has_clones`, naming the clones: delete them first); the guest as it is now
could not be backed up (`encrypted`, `directory_pool`, `several_pools`,
`no_zfs_disk`); a backup, restore or replication copy of it has not finished
(`busy`); and every refusal of a restore as new that applies
(`missing_bridges`, `no_space`, a damaged file, the directory's check).

While the restore runs, the guest takes no other task: a start, stop,
delete, snapshot, rollback or settings change is refused `resource_busy`,
and a backup or replication copy of it is refused `busy`.

**If the agent stops part way** (a crash or a power cut), its next start
settles the restore before it accepts anything (a restore that failed
without a stop is settled the same way within a minute): before the guest's datasets
were set aside, the guest is left as it was; after they were set aside but
before the restored ones were moved in, the guest is put back as it was;
after that, the restore is finished. Until it is settled, every change to
the guest (a start, delete, snapshot, rollback, settings change, clone,
backup, replication copy or another restore over) is refused
`resource_busy`, naming the restore's task; a stop is not. It never destroys the guest's datasets
or a set-aside copy. If what it finds fits none of these, it leaves
everything as it is, logs it, and the health check `set_aside` names it.

## Set-aside copies

A set-aside copy is a guest's disks and snapshots as they were before a
restore over the original. Skep keeps it until you discard it: nothing else
destroys it, not the guest's delete, not a later restore (a second restore
makes a second copy), not an upgrade.

```
skepctl ha set-aside list --node smith
skepctl ha set-aside discard 3f9c… --node smith
```

The list shows each copy's ID, its guest, when it was set aside, the backup
it was replaced from, its size and its dataset. `discard` destroys the copy
and its snapshots; it asks you to type the copy's guest ID back
(`--guest-id ID` instead). It needs quorum and `ha:manage`. It is refused if
a clone was made from one of the copy's snapshots (`has_clones`: delete it
first) or if one of its snapshots has a hold Skep did not take (`held`).
A discard that fails part way leaves the copy listed; discard it again.

To get data back from a copy before you discard it, ask an administrator
of the host: the copy's datasets are read-only and not mounted.

A snapshot or template that a set-aside copy was cloned from cannot be
deleted until the copy is discarded; the refusal names the copy and the
discard command.

## In the web interface

A guest's page (VM or jail) has a **Backups** card: its daily backup job
and keep N, the daily hour in UTC with your local time, the last daily
backup, why the last one was refused, the next one or why it waits, and
how many of its backup files its node's directory holds. With
`backup:manage` it offers **Back up now**, **Set daily backup** (keep N
from 1 to 365, 7 by default) and **Turn off** (no file is removed).

**Backups and replicas**, in the navigation, shows one node at a time, the
one chosen in the node selector: its directory's state, its backup files
newest first with whether each guest still exists and which node owns
it, its set-aside copies and the replicas it holds. From there, **Restore
as new** and **Restore over** (the original; offered only on the node
that owns the guest), and the **Discard** of a set-aside copy
(`ha:manage`). A restore over the original and a discard each need the
guest's name typed exactly. The daily hour and the backup directory are
still set in `agent.json`, and a backup is still copied to another node
by hand. See [the web interface](web-ui.md#replication-backups-and-set-aside-copies).

## Health

The agent's health check `backup` reports the backup directory's last
check and the last copy of Skep's own state. It is **not critical**:

- `ok` when the node has no `backup.directory`, or when the directory's
  last check passed and the newest finished copy of Skep's own state did
  not fail;
- `degraded` when the directory's last check failed, with the check's
  text: "the backup directory /var/skep-backup is not safe: …", naming the
  component that failed and why (for example its owner, or that it is
  writable by group or others);
- `degraded` while the newest finished copy of Skep's own state failed:
  "the last copy of Skep's own state failed: <part> (<why>)". The next
  copy that succeeds clears it. It is held in memory, and rebuilt from the
  task history when the agent starts.

`skep-api`'s health check `backup_jobs` is **not critical** either: it is
`degraded` while the last daily backup of a guest this node owns failed,
"daily backups: <guest>: the last daily backup failed (<reason>)", naming
at most five guests, then "and N more". A guest whose daily backup only
waits is not named. It reads `skep-api`'s memory only.

**Why a daily backup was refused.** A daily backup can be refused before
its task exists (for example `directory_unsafe` or `encrypted`): then
there is no task to read. The guest's job view says why: `skepctl jail|vm
backup job show` prints "last refused: <time> <reason>: <the agent's
words>", `GET …/backup-job` carries it as `schedule.last_refusal`
(`at`, `reason`, `message`), and the guest's Backups card in the web
interface shows it. It is the newest such refusal, and it goes away once a
daily backup of the guest has finished after it. Like the health check, it
is kept in `skep-api`'s memory: after a restart of `skep_api` it is not
shown until the next try.

A degraded node keeps serving requests and running its guests:
`GET /api/v1/health` still answers `200`, with `"status": "degraded"`; only
the node's backups and restores are refused (`directory_unsafe`) until the
directory is fixed. The health check reads the last check's outcome only
and never touches the file system, so a stalled NFS mount cannot hang
`/api/v1/health`.

**To clear it,** fix what the text names, for example:

```sh
chown root:wheel /var/skep-backup
chmod 0700 /var/skep-backup
skepctl backup list --node <node>    # runs the check again
```

Every backup, restore and listing runs the check again, and the agent runs
it every 10 minutes; the health check is `ok` again from the next check
that passes. The last check is also shown at the top of `skepctl backup
list` (and in `GET /api/v1/backups`) and in the agent's log.

The agent's health check `set_aside` is **not critical** either: it is
`degraded` while the node holds set-aside copies ("N set-aside copies wait to
be discarded: <guest> (2026-12-15 18:10 UTC), …", naming at most five) or a
restore over the original that did not settle. It reads the agent's table only. Discard the copies to clear it.

**An upgrade still completes** on a node whose backup directory fails its
check, whose last copy of Skep's own state failed, or that holds set-aside
copies: `skep-setup upgrade` accepts an agent health degraded by the
`backup` or `set_aside` check (alone, together, or beside `maintenance`),
prints one line for each (`agent health: degraded by the backup check:
accepted; …`, `agent health: degraded by the set-aside check:
accepted; …`), and exits 0. See [Upgrading](../installation/upgrading.md).
