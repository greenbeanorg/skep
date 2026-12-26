# The lab checks of the web interface

`cluster.lab.ts` checks the web interface's cluster page, and
`node.lab.ts` the node selector, against the three-node lab cluster
(smith 10.79.20.81, langrishe 10.79.20.82, star 10.79.20.83), from
merrick. It is **not** part of `make web-e2e`, of
local CI's browser step or of GitHub CI: it needs the lab. The web type
check (`npm run typecheck`, `make web-check`) covers this directory
(`web/tsconfig.json` includes `lab`); the web interface has no linter.

The cases of `cluster.lab.ts`, each a single pass:

- **L1** the page on smith: three members in name order, the leader,
  epoch and feature level as `skep-cluster status` prints them, the
  health shown once (the badge), no banner; the dashboard card agrees.
- **L2** `GET /api/v1/cluster` on each node: the same leader and epoch.
- **L3** maintenance on for star from the page, `skep-cluster status`
  agrees, a jail create on star is refused (`503 node_draining`),
  maintenance off.
- **L4** the guests section (nothing is created).
- **L5** no quorum: **stops and starts the `skep_cluster` service on
  langrishe and star**. Run it only when that is approved; if L5 fails
  before the starts, the test starts both again.

The cases of `node.lab.ts`, each a single pass, all on one login to
smith:

- **N1** the selector lists the three members in name order; choosing
  star puts `node=star` in the address, and the top bar and the
  dashboard show star's host name and build; the forwarded answers carry
  `Skep-Node` with star's node ID; a reload keeps star; the back button
  returns to smith.
- **N2** the Nodes page: three members, each with the build
  (`SKEP_LAB_BUILD`, version+commit, when set; otherwise smith's) and
  health ok, read from that node.
- **N3** with star selected, **creates one jail on star** from the
  template `lab-tpl` (name `w2lab-<UTC time>`): the dialog names star,
  the create task succeeds on star's task page, the jail is in star's
  list and not in smith's, the cluster page links it with owner star and
  its page (smith still selected) names star; it is **started, stopped
  and deleted** from that page, each task followed to its end; the
  delete task must succeed and the jail leave star's list and the
  inventory, or the test stops with `skep-cluster status` of star.
- **N4** an address with `node=nosuchnode`: the unknown-node text and the
  button back, which works.
- **N5** **stops and starts the `skep_api` service on star**: the
  `node_unreachable` text naming star and the button; the Nodes page
  shows star's row with the reason and the other two with their builds;
  after the start star answers within 2 minutes, or the test stops with
  the service status and the last 40 lines of its log. If N5 fails
  before the start, the test starts it again.

Run N3 and N5 only when that is approved.

`backup.lab.ts` checks replication, backups, restore and set-aside copies
in the web interface (cases W1 to W9), each a single pass, all on one
login to smith. It needs, made beforehand through `skepctl`, the jail
`w4-j1` on langrishe (running, from `lab-tpl`) and the VM `w4-v1` on
smith (never started), the cluster at feature level 2, and nothing
replicated or backed up yet:

- **W1** "Backups and replicas" from the menu with langrishe selected:
  the directory in order, no file, no set-aside copy, no replica.
- **W2** from `w4-j1`'s page, **sets replication to star** (15 minutes),
  follows the first copy, **replicates now** (incremental); star's page
  lists the replica "in use" with no discard.
- **W3** **backs `w4-j1` up** (keep N not applied), **sets its daily
  job** with keep 2 (the daily backup as the hour on langrishe allows),
  backs it up twice more: keep N leaves two files.
- **W4** **restores it as `w4-j1-new`** on langrishe and **deletes**
  that jail from its page; the delete task, the list, the inventory and
  ZFS must be clear of it, or the test stops with `skep-cluster status`.
- **W5** **restore over** `w4-j1`: refused while it runs; **stops** it;
  restores over it **twice**; the next replication copy is full and is
  run.
- **W6** **discards the older of the two set-aside copies** on
  langrishe, and only that one.
- **W7** backs up `w4-v1`, sets its daily job with keep 1, **restores it
  as `w4-v1-new`** in `tank` on smith and **deletes** that VM from its
  page (W4's stop rule).
- **W8** **stops `skep_api` on star**, turns `w4-j1`'s replication off
  (the replica on star is left), **starts `skep_api` on star** (2 minutes
  to answer, or the test stops with its status and log), **discards the
  left-over replica** on star, and **sets replication to star again**.
  If W8 fails while star's `skep_api` is stopped, the test starts it.
- **W9** the `set_aside` health notice on langrishe, none on smith.

`SKEP_LAB_W3_RESUME=1` continues W3 after a run that stopped once its
job was set (the first backup and the job are not done again). Every
typed-name form is first tried with a wrong name. A backup file the
case did not expect to go, a set-aside copy other than the one named, or
a dataset left by a deleted guest stops the test with the listings of the
three nodes. It leaves in place: `w4-j1` (stopped, replicated to star,
keep 2, one set-aside copy) and `w4-v1` (keep 1) with their files. Run it
only when all of that is approved.

`fixes.lab.ts` checks step 9a-4's review fixes (ADR 0014 amendment 8,
"The review's fixes") on what `backup.lab.ts` leaves, cases X1 to X3,
each a single pass, one login to smith:

- **X1** on `w4-j1`'s page: the Replication card names star, 15 minutes,
  "replica ready" and "(an incremental copy)"; **Replicate now** once,
  its task followed to success; "Last copy" then says "incremental copy"
  and "succeeded"; the API's `last_run` is `increment`, `succeeded`;
  star's replica of `w4-j1` is "in use" with no discard.
- **X2** the texts: `w4-v1`'s "newest 1 backup file", `w4-j1`'s "newest
  2 backup files" and its template "none"; langrishe's directory line
  ("is in order", "Checked", no "))"), its notice "Set-aside copies" with
  the agent's words and a time in UTC, the set-aside row's name on one
  line; no notice on smith; "No containers on smith…".
- **X3** `w4-j1`'s Usage card opened on smith: its text, the browser's
  console, its failed requests and its `metrics` answers are recorded; it
  must show the jail's disk use, not "cannot be reached".

It changes nothing but the one copy of X1, and stops when a backup file,
set-aside copy or replica held before is gone, or one is added. Run it
only when "Replicate now" on `w4-j1` is approved.

`move.lab.ts` checks a planned move in the web interface (cases W1 to
W6), each a single pass, all on one login to smith. It needs, made
beforehand through `skepctl`: the jail `mb-j1` on langrishe (running, from
`lab-tpl`, not replicated, with the rc.d script `slowstop` below), and the VM `mb-v1` on smith (never started, replicated to
langrishe, its first copy done).

`slowstop` (`/usr/local/etc/rc.d/slowstop`, `KEYWORD: shutdown`, enabled in
the jail's own `rc.conf`) does this in its stop: it sleeps 8 s; if
`/stopdata` exists, it writes 400 MiB of random data to `/f2` and removes
`/stopdata`; as its last line it writes the time to `/slowstop.done`. The
new data for a move's last copy so comes from the jail's own stop. A write
from outside could outlast the shutdown and still go to the old copy while
the move goes on.

- **W1** the card says to set up replication first; **sets replication to
  star** from the page; after the first copy the button reads "Move to
  star".
- **W2** **moves `mb-j1` to star** from the page: the steps, the disabled
  buttons with their reason, the page on star without a reload, the replica
  not ready and then ready. **Creates the empty file `/stopdata` in the
  jail's root** as root, over ssh, before the move starts, and writes
  nothing during it.
- **W3** **takes the snapshot `s1`** and **moves the jail back**, which
  **destroys `s1`**; wrong names are tried first.
- **W4** starts a move to star and **aborts it** at `stopping`.
- **W5** **moves `mb-v1`**, stopped, to langrishe and back.
- **W6** `skepctl` (`SKEP_LAB_SKEPCTL`, logged in to langrishe) **moves the
  jail to star**; the page's own second request is refused in words; the
  page **moves it back**.

It leaves both guests where they were, `mb-j1` replicated to star. Run it
only when all of that is approved.

## What it needs

- ssh as `aba` to the three hosts with passwordless `sudo` (the status
  reads, the pins, and L5).
- Each host's skep-api pin. `run.sh` reads it with
  `sudo skep-api tls fingerprint` on the host and trusts the certificate
  the node serves only if it carries that key (`scripts/e2e-trust.mjs`);
  nothing is trusted by ignoring certificate errors. Compare the pins it
  prints with `skep-api tls fingerprint` on the hosts.
- The cluster administrator `admin`'s password file, by default
  `~/skep-lab-creds/smith-admin` (`SKEP_LAB_PASSWORD_FILE` names
  another). The test reads the file itself: the password is never
  printed, logged, written to a file or put on a command line, and no
  cookie or storage state is saved.
- Playwright's Chromium (`npx playwright install chromium` in `web/`).
- The cluster healthy, with three voters, no maintenance and a template
  on star (L3; `lab-tpl` for N3); for `backup.lab.ts`, the two guests
  above and a backup directory on smith and langrishe.

## The command

From the repository root:

```sh
web/lab/run.sh
```

The notes (`lab-notes.txt`, with the `skep-cluster status` output),
screenshots, pins, certificates and `run.log` go to
`~/skep-test-logs/<UTC time>-web-lab/` (`SKEP_LAB_OUT` names another
directory). Extra arguments go to `playwright test`: by default every
`*.lab.ts` file runs, `backup.lab.ts` first, so name the files (cluster
and node before any guest exists, backup after the guests are made):

```sh
web/lab/run.sh cluster.lab.ts node.lab.ts
web/lab/run.sh backup.lab.ts
web/lab/run.sh fixes.lab.ts
SKEP_LAB_SKEPCTL=/path/to/skepctl web/lab/run.sh move.lab.ts
```

One file:

```sh
web/lab/run.sh cluster.lab.ts
SKEP_LAB_BUILD=0.3.0-dev+abc1234 web/lab/run.sh node.lab.ts
```

and one case, for example `web/lab/run.sh -g L1`. Each file logs in on
its own; skep-api allows 10 logins per address per minute, which both
files together stay under when run one after the other.
