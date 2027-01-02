# skepctl

`skepctl` is the command-line client for Skep. It uses only the public REST
API under `/api/v1`, exactly as the web UI will, through the Go client in
`pkg/client`. It never reads Skep's databases or files on the host, and it
runs anywhere it can reach `skep-api` over TLS: on the host itself, or on
an administrator's workstation.

It follows [ADR 0006](../decisions/0006-api-split-authentication-tls.md):
a bearer session whose token is kept in a `0600` file (decision 3), and
trust on first use that pins the SHA-256 of the server's public key
(decision 6). When the server has an operator-supplied certificate,
`skepctl` instead verifies the certificate chain and host name, like any
TLS client (see [below](#operator-supplied-certificates)). There is no
flag that skips both.

Validated on FreeBSD 15.1-RELEASE in a lab VM nested under KVM
(`hearst`), not on bare metal: as an ordinary user with the API on
loopback, and against the `skep_api` rc.d service from another host; see
[tests/integration/skepctl](../../tests/integration/skepctl/README.md).

## Commands

```sh
skepctl login --server HOST[:PORT] --username NAME [--password-stdin] [--trust-key PIN]
skepctl logout [--server HOST[:PORT]]

skepctl system [--node NODE] [--json]
skepctl hardware [--node NODE] [--json]
skepctl tasks list [--node NODE] [--status S] [--limit N] [--cursor C] [--json]
skepctl tasks show ID [--node NODE] [--json]
skepctl audit list [--limit N] [--cursor C] [--json]
skepctl version

skepctl vm list [--node NODE] [--json]
skepctl vm show VM [--json]
skepctl vm create -f FILE [--node NODE] [--wait] [--json]
skepctl vm start VM [--wait] [--json]
skepctl vm stop VM [--timeout SECONDS] [--wait] [--json]
skepctl vm force-stop VM [--wait] [--json]
skepctl vm restart VM [--timeout SECONDS] [--wait] [--json]
skepctl vm delete VM [--wait] [--json]
skepctl vm clone VM NAME [--snapshot SNAPSHOT] [--description TEXT] [--wait] [--json]

skepctl vm snapshot list VM [--json]
skepctl vm snapshot create VM NAME [--description TEXT] [--wait] [--json]
skepctl vm snapshot rollback VM SNAPSHOT [--destroy-newer] [--wait] [--json]
skepctl vm snapshot delete VM SNAPSHOT [--wait] [--json]
skepctl vm replication show VM [--json]
skepctl vm replication set VM --target NODE [--interval DURATION] [--json]
skepctl vm replication off VM [--json]
skepctl vm replication run VM [--wait] [--json]
skepctl vm move VM --to NODE [--discard-snapshots [--yes]] [--wait] [--node NODE] [--json]
skepctl vm move show VM [--node NODE] [--json]
skepctl vm move abort VM [--node NODE] [--json]
skepctl vm ha show|on|off VM [--node NODE] [--json]

skepctl jail list [--node NODE] [--json]
skepctl jail show JAIL [--json]
skepctl jail create -f FILE [--node NODE] [--wait] [--json]
skepctl jail start JAIL [--wait] [--json]
skepctl jail stop JAIL [--timeout SECONDS] [--wait] [--json]
skepctl jail restart JAIL [--timeout SECONDS] [--wait] [--json]
skepctl jail delete JAIL [--wait] [--json]
skepctl jail clone JAIL NAME [--snapshot SNAPSHOT] [--wait] [--json]
skepctl jail console-log JAIL [--json]

skepctl jail snapshot list JAIL [--json]
skepctl jail snapshot create JAIL NAME [--description TEXT] [--wait] [--json]
skepctl jail snapshot rollback JAIL SNAPSHOT [--destroy-newer] [--wait] [--json]
skepctl jail snapshot delete JAIL SNAPSHOT [--wait] [--json]
skepctl jail replication show JAIL [--json]
skepctl jail replication set JAIL --target NODE [--interval DURATION] [--json]
skepctl jail replication off JAIL [--json]
skepctl jail replication run JAIL [--wait] [--json]
skepctl jail move JAIL --to NODE [--discard-snapshots [--yes]] [--wait] [--node NODE] [--json]
skepctl jail move show JAIL [--node NODE] [--json]
skepctl jail move abort JAIL [--node NODE] [--json]
skepctl jail ha show|on|off JAIL [--node NODE] [--json]

skepctl cluster show [--json]
skepctl cluster guests [--json]
skepctl cluster admit REQUEST [--json]
skepctl cluster withdraw NAME [--json]
skepctl cluster remove NAME [--cluster-id ID] [--json]

skepctl replica list [--node NODE] [--json]
skepctl replica discard GUEST_ID [--node NODE] [--guest-id GUEST_ID] [--json]

skepctl vm backup create VM [--node NODE] [--wait] [--json]
skepctl jail backup create JAIL [--node NODE] [--wait] [--json]
skepctl vm|jail backup job show GUEST [--node NODE] [--json]
skepctl vm|jail backup job set GUEST [--keep N] [--node NODE] [--json]
skepctl vm|jail backup job off GUEST [--node NODE] [--json]
skepctl backup list [--node NODE] [--json]
skepctl backup restore BACKUP_ID --node NODE [--name NAME] [--pool POOL] [--wait] [--json]
skepctl backup restore BACKUP_ID --node NODE --over [--guest-name NAME] [--wait] [--json]

skepctl ha set-aside list [--node NODE] [--json]
skepctl ha set-aside discard ID --node NODE [--guest-id GUEST_ID] [--wait] [--json]
```

- The port defaults to `8443`. Only `https` is accepted.
- Every command takes `--server`. Without it, the server of the last
  login is used.
- Text output is for people. `--json` prints the API's response unchanged,
  for scripts. Paged lists print the command for the next page on standard
  error, so standard output stays clean. In text output, control
  characters in values from the server become spaces and Unicode format
  characters (such as the bidirectional overrides) are removed; `--json`
  is not changed.
- `NODE` is another node of the cluster, by its node ID or the member name
  `skepctl cluster show` lists; the server asks that node. `vm list` lists
  its VMs and `vm create` creates the VM on it (`jail list` and
  `jail create` the same for jails). Every other `vm` and `jail` command
  (and `vm snapshot`, `jail snapshot`) takes `--node NODE` too: the node on
  which the guest's **name** is looked up. The operation itself goes by the VM's ID, which
  the server routes to the node that has the VM, so with an ID `--node` is
  not needed. Without `--node` everything is about the node you talk to.
- What a user may read is decided by the server: a `viewer` gets `403` from
  `audit list`, for example.
- `VM` is a VM's ID or its name. A write prints the task it started;
  `--wait` follows the task until it ends and exits non-zero when it
  failed. `vm create -f -` reads the definition from standard input; an
  unknown field in it is an error. The definition is the body of
  `POST /api/v1/vms` (see [Virtual machines](virtual-machines.md)).
  `skepctl` does not attach to consoles yet.
- `SNAPSHOT` is a snapshot's ID or its name. A snapshot of a running VM
  is crash-consistent. A rollback needs the VM stopped and goes to an
  older snapshot only with `--destroy-newer`, which destroys every newer
  one (ADR 0010 decision 2). `vm clone` without `--snapshot` takes a
  snapshot first, named after the clone, and leaves it behind. It prints
  the reminder that a clone is the same guest, with the source's
  hostname, SSH host keys, and machine ID. With `--json`, the reminder
  goes to standard error. Snapshots and clones need a ZFS pool.
- `jail` mirrors `vm`, command for command where the API has the
  operation, with `--node`, `--wait` and `--json` as above. `JAIL` is a
  jail's ID or its name. `jail create -f FILE` takes the body of
  `POST /api/v1/containers` (see [Jails](jails.md)); an unknown field is
  an error. There is no force stop: `--timeout` on `stop` and `restart` is
  the seconds between SIGTERM and SIGKILL (at most 300; without it the
  host's `containers.stop_timeout_seconds`). `jail delete` destroys the
  jail's dataset and its snapshots. `jail clone` has no `--description`
  (the API's clone request has none); it prints the reminder that a jail
  clone keeps the source's SSH host keys and `/etc/hostid`.
  `jail console-log` prints the end of the console log of the jail's last
  start (at most 64 KiB, cleaned by the server and again by `skepctl`);
  when the beginning was cut, it says so on standard error. A jail
  rollback, like a VM rollback, needs the jail stopped and destroys every
  newer snapshot only with `--destroy-newer`.
- `cluster` (step 8c-2): `show` needs `system:read`; `admit`, `withdraw`,
  `remove` and `maintenance` need `cluster:manage` (the `admin` role). `admit` prints
  the host's name, node ID, address and pin, asks you to compare the pin
  with the one the host shows on its own console, then prints the
  admission and the `skep-cluster join` command. `remove` shows the member
  and asks for the cluster ID on the terminal (or takes `--cluster-id`),
  and waits up to two minutes for the answer. `maintenance on|off NAME`
  puts a member into maintenance or takes it out
  ([Maintenance mode](cluster.md#maintenance-mode-step-8f-2)). See [Joining hosts into a
  cluster](cluster.md#through-the-api-and-skepctl-step-8c-2).

### Replication

`vm replication` and `jail replication` copy a guest to another node of
the cluster ([replication.md](replication.md)). `show` prints the target,
the interval, the replica on the target (its base and how long ago it was
received), a copy in progress, and the schedule: the age of the last
accepted copy and whether it is late, when the next copy is due or why it
waits (the reason, then why in words), the last failed copy, and, when the next copy will be a full one
over a ready replica, a note saying why and that it needs room for two
copies on the target. `set --target NODE` names the target by
ID or name, `--interval` how often to copy (default `15m`, at least `1m`,
whole seconds), and starts the first copy at once; setting the same
target and interval again changes nothing. `off` stops replicating the
guest and removes its replication snapshots on its node. `off`, and `set`
with another target, first ask the old target to discard its replica;
when it could not be asked or refused, they print `replica left on NODE
(REASON): …`, and the copy stays on that node until it is discarded
there. When the clear of the snapshots could not be submitted, `off`
prints `its replication snapshots were not cleared: CODE: …`. `run` copies it
now; with `--wait` it waits for the copy and exits as the task ended.
`set`, `off` and `run` need the `ha:manage` permission and quorum; `show`
needs the guest's read permission. A refusal prints its reason (for
example `busy`, `maintenance`, `target_unusable`) and exits 1. Copies
also run by themselves at the interval.

`replica list` prints the replicas a node holds (`--node`, default the
node you talk to), each with its role: `target`, `left_over` or
`unknown`; it needs `system:read`. `replica discard GUEST_ID` discards a
left-over replica: it prints what the replica is and that it may be the
only copy of the guest, and asks for the guest's ID typed back on the
terminal (or takes `--guest-id`); a mismatch sends nothing. It needs
`ha:manage` and quorum, and is refused `in_use` while the node is the
guest's replication target.

### Moves

`vm move` and `jail move` move a guest to its replication target
([moving-guests.md](moving-guests.md)). VM and JAIL are an ID or a name. A
name is looked up on **one** node: the one `--node` gives, by default the
node you talk to. While a guest moves, or after it has moved, ask the node
that holds it, or name the guest by its ID, which works from every node.

### Backups

`vm backup create` and `jail backup create` back a guest up now into its
node's backup directory and print the task; with `--wait` they wait for it
and print the file's name and size, and, for a guest with a daily backup
job, the files keep N removed (or why keep N was not applied). `backup job
set` gives a guest a daily backup at its node's `backup.daily_hour` (UTC)
keeping its newest `--keep` backup files (1 to 365, default 7); `backup job
off` ends it and removes no file; `backup job show` prints the job, the
hour in UTC, the last daily backup and its outcome, the last daily backup
refused before a task existed ("last refused: <time> <reason>: <words>",
when there is one: the only place besides the node's health where that
reason is said), and the next run or why it waits. `show` needs `vm:read` or `container:read` and works without
quorum; `set` and `off` need `backup:manage` and quorum. They need `backup:manage` and work
without quorum. `backup list` prints the backup files a node's directory
holds (`--node`, default the node you talk to): one line per file with its
backup ID, guest name, kind, creation time, size and writing node, then
unreadable and unfinished files on lines of their own, and the directory's
state first when its last check failed; it needs `system:read`. `backup
restore BACKUP_ID --node NODE` restores the file node NODE's directory holds
as a new guest on that node, named `--name` (default the backup's) in
`--pool` (default the backup's pool when the node has it), and prints the new
guest's ID, name and pool and the task; it asks for no confirmation, as it
changes nothing that exists. It needs `backup:manage`, `vm:write` or
`container:write`, and quorum. A refusal prints its reason (for example
`directory_unsafe`, `no_pool`, `checksum`) and exits 1.

`backup restore BACKUP_ID --node NODE --over` restores the file over the
stopped guest it was made from, on the node that owns it: it prints what
will happen (the guest, the backup's time, that the guest's present disks
and snapshots are set aside, not destroyed) and asks "Type the guest's
name to confirm: ". `--guest-name NAME` answers it without a terminal; a
name that is not the guest's sends nothing. `--over` with `--name` or
`--pool` is refused before anything is sent. It prints the guest, the
set-aside copy's ID and the task.

`ha set-aside list` prints a node's set-aside copies (`--node`, default the
node you talk to): one line per copy with its ID, guest ID and name, kind,
reason, time, size, backup and dataset, and a line for any restore that did
not settle; it needs `system:read`. `ha set-aside discard ID --node NODE`
destroys one copy: it prints the copy and asks "Type the guest ID to
confirm: " (`--guest-id` answers it without a terminal). An ID typed on the
terminal is compared before anything is sent; with `--guest-id` the ID is
sent and the agent refuses one that is not the copy's guest (`400`); nothing
is destroyed either way. It needs `ha:manage` and quorum. See
[Backups](backups.md).

`ha` turns [high availability](high-availability.md) on or off for a guest.
It is not finished: this version neither stops nor restarts a guest by itself.

## First login: trusting the server's key

On first contact `skepctl` connects, shows the certificate the server
presented, and asks before it sends anything else:

```
$ skepctl login --server 10.79.20.170 --username andy
The server https://10.79.20.170:8443 presented this certificate:
  public key:   sha256:3f0c…
  subject:      CN=hearst
  names:        hearst, localhost, 10.79.20.170
  valid until:  2027-12-14T10:02:11Z
skepctl has not connected to this server before. Compare the public key with the
output of "skep-api tls fingerprint" on the host before you trust it.
Trust this key? [y/N] y
Password for andy at https://10.79.20.170:8443:
Logged in to https://10.79.20.170:8443 as andy (role admin).
```

Compare the key with what the host prints:

```sh
skep-api tls fingerprint        # on the host, as root or skep
```

Without a terminal, or to skip the question after comparing the key by
other means, pass it: `--trust-key sha256:3f0c…`. A key given this way must
match what the server presents, or nothing is trusted.

The pin is the SHA-256 of the certificate's public key, not of the
certificate. `skep-api` renews its self-signed certificate with the same
key, so renewals do not disturb `skepctl`.

## When the key changes

A new key comes only from `skep-api tls regenerate` on the host (or a new
operator certificate with a new key). `skepctl` then refuses to connect,
sends nothing (not the token, not a password), and says what it expected
and what it got:

```
skepctl: the public key of https://10.79.20.170:8443 has changed; nothing was sent to it.
  pinned:    sha256:3f0c…
  presented: sha256:91aa…
```

That is also what an attack in the middle looks like. Check
`skep-api tls fingerprint` on the host; only if it prints the presented
key, accept it by naming it:

```sh
skepctl login --server 10.79.20.170 --username andy --trust-key sha256:91aa…
```

There is no interactive "accept anyway" for a changed key.

## Operator-supplied certificates

Pinning is for `skep-api`'s self-signed certificate, which is renewed
with the same key. An operator-supplied certificate (`tls.cert_file` and
`tls.key_file`) is usually renewed with a **new** key, and a pin would
lock every client out at each renewal. For such a server, tell `skepctl`
what to verify the certificate against:

```sh
skepctl login --server mgmt.example.org --username andy --ca-file /etc/ssl/operator-ca.pem
skepctl login --server mgmt.example.org --username andy --system-roots
```

- The chain is verified against the CA certificates in the file, or
  against the system's roots, and the server's name (or IP address) must
  be in the certificate. TLS 1.3 only, as always.
- Nothing is asked: the CA decides. The setting is checked with a TLS
  handshake before it is stored, so a CA that does not verify the server
  changes nothing and no password is asked for.
- Renewals, including with a new key, need no action as long as the new
  certificate is issued by the same CA.
- A pin is optional in this mode: `--trust-key PIN` together with
  `--ca-file` or `--system-roots` checks both. With a pin, a renewal with
  a new key needs a new login, as in pin mode.
- The CA file is read again on every run, so replacing it takes effect at
  once. If the CA changes, log in again with the new `--ca-file`.
- To go back to pinning, log in with `--trust-key PIN` alone.

Choosing the mode is up to the user, never the server: `skepctl` does not
switch modes by itself, and a server cannot ask for it.

## Sessions

- `login` asks the server for a bearer session (`"session": "bearer"`).
  The server sets no cookie for it and accepts its token only in an
  `Authorization: Bearer` header.
- The token is stored in the state directory; see below. A new login to the
  same server ends the previous session on the server before replacing it:
  only the session whose token `skepctl` stored. The user's other sessions
  (a browser, `skepctl` on another machine) are not touched, and neither
  are they by `logout`.
- `logout` ends the session on the server and then deletes the token. If
  the server cannot be reached, the token is kept so the logout can be
  retried; a session the server already ended is simply forgotten.
- When the server answers `401` (idle or absolute timeout, a password
  change, the user disabled, an administrator's action), `skepctl` deletes
  the token and asks you to log in again.
- The password is read from the terminal without echo. `--password-stdin`
  reads one line from standard input instead. It is never accepted as an
  argument or from the environment.

## State directory

`$SKEPCTL_CONFIG_DIR`, or `skepctl` in `$XDG_CONFIG_HOME` (normally
`~/.config/skepctl`):

| File | Holds | Mode |
|---|---|---|
| (directory) | | `0700` |
| `pins.json` | How each server is trusted: its pinned public key, or chain verification with a CA file (or the system roots) and an optional pin; and when | `0600` |
| `sessions.json` | The bearer token, username, and expiry for each server; the server of the last login | `0600` |

Files are replaced atomically (temporary file, `fsync`, rename). `skepctl`
refuses to use the directory or a file if it belongs to another user, is a
symbolic link, or is readable or writable by others, and says which
`chmod` fixes it. A readable `sessions.json` would leak a token, and a
writable `pins.json` would let someone else choose the key `skepctl`
trusts.

The token is stored as it is, because it must be sent as it is. Anyone who
can read the file as you can use the session until it expires or you log
out. Long-lived tokens for automation are a separate, future credential
type (ADR 0006 decision 3).

## Local administrator commands on the host

These are part of `skep-api`, not `skepctl`. They open `api.db` directly,
have no network path, and are for the host's administrator:

```sh
skep-api admin disable --username NAME       # disable a user; ends that user's sessions
skep-api admin delete  --username NAME --yes # delete a user; ends that user's sessions
```

Both refuse the only enabled administrator, exactly as the API does
(ADR 0006 decision 5), and both are written to the access audit log with
the actor `local:<uid>`, including a refusal. `delete` does nothing without
`--yes`. Through the API the same is `PUT /users/{id}` with
`{"disabled": true}` and `DELETE /users/{id}`.
