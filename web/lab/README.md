# The lab check of the cluster page

`cluster.lab.ts` checks the web interface's cluster page against the
three-node lab cluster (smith 10.79.20.81, langrishe 10.79.20.82, star
10.79.20.83), from merrick. It is **not** part of `make web-e2e`, of
local CI's browser step or of GitHub CI: it needs the lab. The web type
check (`npm run typecheck`, `make web-check`) covers this directory
(`web/tsconfig.json` includes `lab`); the web interface has no linter.

The cases, each a single pass:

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
  on star (L3).

## The command

From the repository root:

```sh
web/lab/run.sh
```

The notes (`lab-notes.txt`, with the `skep-cluster status` output),
screenshots, pins, certificates and `run.log` go to
`~/skep-test-logs/<UTC time>-web-lab/` (`SKEP_LAB_OUT` names another
directory). Extra arguments go to `playwright test`, for example
`web/lab/run.sh -g L1` for one case.
