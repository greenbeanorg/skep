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

## Health

The agent's health check `backup` reports the backup directory's last
check. It is **not critical**:

- `ok` when the node has no `backup.directory`, or when the directory's
  last check passed;
- `degraded` when the directory's last check failed, with the check's
  text: "the backup directory /var/skep-backup is not safe: …", naming the
  component that failed and why (for example its owner, or that it is
  writable by group or others).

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
be discarded", naming at most five) or a restore over the original that did
not settle. It reads the agent's table only. Discard the copies to clear it.

**An upgrade still completes** on a node whose backup directory fails its
check, or that holds set-aside copies: `skep-setup upgrade` accepts an agent health degraded by the
`backup` or `set_aside` check (alone, together, or beside `maintenance`),
prints one line for each (`agent health: degraded by the backup directory
check: accepted; …`, `agent health: degraded by the set-aside check:
accepted; …`), and exits 0. See [Upgrading](../installation/upgrading.md).
