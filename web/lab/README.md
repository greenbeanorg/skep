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
  on star (L3; `lab-tpl` for N3).

## The command

From the repository root:

```sh
web/lab/run.sh
```

The notes (`lab-notes.txt`, with the `skep-cluster status` output),
screenshots, pins, certificates and `run.log` go to
`~/skep-test-logs/<UTC time>-web-lab/` (`SKEP_LAB_OUT` names another
directory). Extra arguments go to `playwright test`: by default both
files run, `cluster.lab.ts` first. One file:

```sh
web/lab/run.sh cluster.lab.ts
SKEP_LAB_BUILD=0.3.0-dev+abc1234 web/lab/run.sh node.lab.ts
```

and one case, for example `web/lab/run.sh -g L1`. Each file logs in on
its own; skep-api allows 10 logins per address per minute, which both
files together stay under when run one after the other.
