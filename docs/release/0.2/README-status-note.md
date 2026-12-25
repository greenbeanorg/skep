# README status note for 0.2

*This note is under "Status and security" in README.md. Change the two together. Links are
relative to the repository root, as README.md needs.*

---

> **Status: 0.2.0, a pre-release. Not for production.**
>
> **0.2 is a cluster preview validated only nested under KVM; it has not
> been run on bare metal.**
>
> Skep 0.2 manages FreeBSD 15.1 hosts, alone or joined into a cluster:
> bhyve virtual machines, jails, ZFS storage and guest-port filtering,
> through a web interface, a REST API and `skepctl`. The cluster (joining
> and removing hosts, one set of users, one guest inventory, requests
> forwarded to the node that owns a guest, maintenance mode, recover and
> restore) is managed with `skep-cluster` on the hosts, `skepctl cluster`
> and the API; the web interface has no cluster page and shows the node
> you log in to. It has been run on lab virtual machines only (Intel
> VT-x, nested under KVM); bare metal and AMD hosts are not validated yet
> ([bare-metal runbook](tests/integration/bare-metal/README.md)). There is
> no fencing, no high availability, no live migration, no shared storage
> and no guest backup in 0.2.
>
> **It runs a root agent.** `skep-agent` runs as root on the host and performs
> privileged operations (bhyve, jails, ZFS, network interfaces) on behalf of
> the unprivileged `skep-api`. The boundary between them is a Unix socket
> with a closed set of typed operations and an allow-list in `agent.json`
> ([ADR 0004](docs/decisions/0004-privilege-boundary.md)), and it has had no
> external security review. A flaw in the agent, or in what it allows, is a
> flaw with root privileges. Run 0.2 on hosts you can afford to rebuild,
> keep `skep-api` on loopback or a management network you trust, and read
> [docs/security/overview.md](docs/security/overview.md) first. Report
> vulnerabilities privately as [SECURITY.md](SECURITY.md) describes, not in a
> public issue.
>
> Release notes: [docs/release/0.2/release-notes.md](docs/release/0.2/release-notes.md).
> Known issues: [docs/release/0.2/known-issues.md](docs/release/0.2/known-issues.md).
