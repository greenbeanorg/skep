# Step 9a-3a finish run on the lab (faa52bd, 2026-12-10)

Main's build after the merge of PR #158 (review fixes K1, a restore leaves
no backup snapshot, and K2, the backup sweep goes on past a refusal; ADR
0014 amendment 5), on smith (10.79.20.81, UFS, pool `tank`), langrishe
(10.79.20.82, ZFS `zroot`) and star (10.79.20.83, ZFS `zroot`), the lab
cluster `8207b4ac-bd6e-4ce8-a771-489213b3efe0`. Single passes, driven
from merrick; raw logs stay on merrick (`~/skep-lab-logs/9a3afinish/`).
Times are UTC.

**Result: cases A to E as expected.** The driver stopped twice on its own
checks, never on the lab (see "Driver stops" below); both checks were
fixed and the case run again.

## Build

- main `faa52bd9deb0`, build string `0.3.0-dev+faa52bd`.
- Staged on merrick from a clean tree at main's head (`make stage`); `pkg
  create` on langrishe as `docs/installation/packaging.md` gives it; the
  five staged binaries matched `SHA256SUMS.stage`.
- `skep-0.3.0.dev.pkg` sha256
  `c1d6c1c639d5b260b296ce232ffddda75d2c6b6db04651df45f96aab66b2f10d`
  (the same from both `pkg create` runs).

## Before

All three on `0.3.0-dev+8d80eea`, three voters, health ok, leader smith
term 38 commit 308, epoch 1, feature level 2, no maintenance, no replica,
the tunable `hw.vmm.vmx.cap.virtual_interrupt_delivery` 0. On langrishe,
left on purpose by the previous run
([results](9a3a-merge-8d80eea-20261210.md), case D): jail `bk-j1`
(`bde4f8dc-…`, running), jail `bk-j1-copy` (`8c035218-…`, stopped) whose
dataset kept `@skep-backup-8bbd6d04-b822-41ff-8e2b-3aee948d6f2b` (no hold,
no `skep:backup`), and the backup file of `8bbd6d04-…`.

## A. bk-j1 stopped, then langrishe first (18:05–18:26Z): as expected

`skepctl jail stop bk-j1 --wait`: stopped, no jail running on langrishe.

`pkg install -y -f ./skep-0.3.0.dev.pkg`, then `skep-setup upgrade -yes
-keep 50`: exit 0, with

```
  skep_cluster: cluster 8207b4ac-bd6e-4ce8-a771-489213b3efe0, 3 member(s), leader known, health ok
```

and `upgraded to 0.3.0-dev+faa52bd`. Three voters and health ok within
1 s of the upgrade's end; the health check `backup` ok.

**The agent's log of this start has exactly one `backup:` line**, the
start sweep refusing the snapshot an earlier build's restore left
(K2: the sweep logs it and goes on; the agent starts):

```
{"level":"ERROR","msg":"backup: could not sweep backup snapshots","pool":"zroot","error":"zroot/skep/jail/8c035218-7d83-4817-9586-ee118e137965@skep-backup-8bbd6d04-b822-41ff-8e2b-3aee948d6f2b: hostops: refusing zroot/skep/jail/8c035218-7d83-4817-9586-ee118e137965@skep-backup-8bbd6d04-b822-41ff-8e2b-3aee948d6f2b: its skep:backup does not name 8c035218-7d83-4817-9586-ee118e137965"}
```

The snapshot was still there afterwards. With one such snapshot in the
pool, the lab cannot show the sweep going on to a *second* one; that part
of K2 is unit-tested only (`TestSweepBackupSnapshotsGoesOnPastARefusal`).

**`pkg install` was slow:** on langrishe the first `pkg install` took
19 minutes (18:05:51–18:24:40Z) because pkg refreshed its `FreeBSD-ports`
repository catalogue; the driver's 600 s timeout for the step fired
before `skep-setup upgrade` ran, so the services stayed on the old build
and the cluster at three voters and health ok. The case was run again from
the copy (the same package installed again, which took seconds, then the
upgrade above). On star and smith the install took about 9 minutes each,
the same refresh. No Skep part is involved.

## B. star, then smith (the leader) last (18:26–18:44Z): as expected

Each: exit 0, the full `skep_cluster` line, `upgraded to
0.3.0-dev+faa52bd`, three voters and health ok within 1 s, `backup` ok.
smith's upgrade also printed `users: import state done`. Leadership moved
from smith to langrishe (term 39) during smith's restart.

## C. A jail restore leaves no snapshot (18:44:42–18:44:46Z): as expected

```
skepctl backup restore 8bbd6d04-b822-41ff-8e2b-3aee948d6f2b --node langrishe.greenbean.org --name bk-j1-copy2 --wait --json
```

- Succeeded in 3.1 s; `bk-j1-copy2` is `9865e208-d390-47b3-b505-d96519c0d3ce`.
- The 50 MiB file in its root: sha256
  `dcdf547277cf16687d3df616c768a79d239a1cd6e8ae4a00863ef8af2ddd4204`, the
  backed-up file's.
- `zfs list -t snapshot -r zroot/skep/jail/9865e208-…`: empty.
- No `.restoring-` dataset, no `.partial` file, no hold.

On `8d80eea` the same restore left `@skep-backup-8bbd6d04-…` on the new
dataset (the previous run's finding 1); K1 removes it.

## D. A VM backup and restore (18:44:50–18:44:55Z): as expected

`bk-v1` from a definition file (one vCPU, 256M, one 1G disk on `zroot`,
no NIC, no media), never started:

```
skepctl vm create -f bk-v1.json --node langrishe.greenbean.org --wait --json
skepctl vm backup create fe41f4b9-ed3e-4104-9707-2542cb1195df --wait --json
skepctl backup restore 9e824694-b4dd-41c1-a332-2f9d57037bcf --node langrishe.greenbean.org --name bk-v1-copy --wait --json
```

- `bk-v1` is `fe41f4b9-ed3e-4104-9707-2542cb1195df`, observed state
  `stopped`; the backup `9e824694-…` (773,499 bytes) succeeded in 0.5 s;
  the restore succeeded in 0.6 s; `bk-v1-copy` is
  `96a64103-3ece-4cdf-b91f-167a2c2c70aa`.
- Both disks' `/dev/zvol/…/disk0` device nodes were present (no `volmode`
  matter). sha256 of the first 64 MiB read as root, both:
  `3b6a07d0d404fab4e23b6d34bc6696a6a312dd92821332385e5af7c01c421351`.
  That is the sha256 of 64 MiB of zeroes: a VM never started and with no
  media has an empty disk, so this shows that the restored zvol is there
  and reads like the original, not that data written to a disk comes
  back. Content through a backup is shown by case C's file.
- No snapshot on any dataset of `bk-v1` or `bk-v1-copy` (a top dataset
  and a zvol each); no `.restoring-`, no `.partial`, no hold.

## E. Cleanup (18:45:12–18:45:36Z): as expected

- Deleted through Skep: `bk-j1`, `bk-j1-copy` (with it the old
  `@skep-backup-8bbd6d04-…` snapshot), `bk-j1-copy2`, `bk-v1`,
  `bk-v1-copy` (the VMs were stopped already).
- Removed as root: the two backup files, of `8bbd6d04-…` and `9e824694-…`,
  and their per-guest subdirectories; `/var/skep-backup` empty.
- `skepctl backup list --node langrishe.greenbean.org`: no items.
- No guest, backup or scratch dataset left on langrishe.
- `/tmp/skep9a3afix` and this run's `/tmp/skep9a3afinish` removed on the
  three.

## End state (18:45:41Z)

On each of smith, langrishe and star:

- `0.3.0-dev+faa52bd` (`skep-agent -version`: commit faa52bd); three
  voters; `skep-cluster` health ok; leader langrishe, term 39, commit 321.
- Feature level 2, epoch 1, no maintenance.
- `/api/v1/health` ok, check `backup` ok (not critical).
- No jail or VM running, `skepctl cluster guests` empty (guests index
  321), `/replicas` empty.
- No `skep-repl` or `skep-backup` snapshot, no guest, replica or scratch
  dataset, 0 holds.
- `/var/skep-backup` root:wheel `drwx------`, empty, with
  `"backup": {"directory": "/var/skep-backup"}` in `agent.json`;
  `skepctl backup list` ok with no items.
- `skep-agent audit verify`, `skep-api audit verify` and `skep-cluster
  audit verify`: exit 0.
- Nothing root-owned under `/var/db/skep/api` or `/var/db/skep/cluster`.
- The tunable 0. No driver process left on merrick.

## Driver stops (no lab change)

1. The package case expected main's short hash in `pkg info`'s version;
   the package's version is `0.3.0.dev` and the hash is stamped only in
   the binaries. The check now reads the staged `skep-agent`'s stamp; the
   case was run again (`pkg create` again, the same sha256).
2. Case E read a VM's `state` at the top level of `skepctl vm show
   --json`, where it is `observed.state`, and asked to stop a stopped VM:
   `409 vm_not_running`. The three jails before it had been deleted. The
   check was fixed (and a guest that `show` answers `404 not_found` for
   is taken as deleted), and the case run again.
