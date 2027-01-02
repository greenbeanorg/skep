-- agent/0010_guest_ha: which guests of this node are highly available, and
-- which the cluster gives to another node (ADR 0014 A8, B9, amendment 13).
--
-- guest_ha is the agent's own flag. A row in either state means that the
-- guest is started here only while this node holds a lease and the
-- cluster's confirmed state shows this node as its owner. "pending" is
-- written before the cluster's state gets HA, "on" when that state was seen
-- to have it. The agent never removes a row by itself.
--
-- guest_elsewhere is a finding: a confirmed state gave a guest that is here,
-- and that no move holds, to another node. While the row stands the guest is
-- not started here.
--
-- Both are tables of their own, not columns of the guests' rows: a restore
-- over the original writes those rows anew. They go in the transaction in
-- which the guest's rows go.
--
-- Going back to a build without this migration needs the agent.db backup
-- taken before the upgrade: an older build refuses a database at a version
-- it does not know.

CREATE TABLE guest_ha (
    guest_id   TEXT PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('vm', 'container')),
    cluster_id TEXT NOT NULL,
    state      TEXT NOT NULL CHECK (state IN ('pending', 'on')),
    -- The operation ID of the guest.ha entry the row was written for; empty
    -- when the agent wrote it from the cluster's state.
    op_id      TEXT NOT NULL,
    since      TEXT NOT NULL
) STRICT;

CREATE TABLE guest_elsewhere (
    guest_id   TEXT PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('vm', 'container')),
    -- The node the cluster's state gives the guest to.
    owner      TEXT NOT NULL,
    cluster_id TEXT NOT NULL,
    since      TEXT NOT NULL
) STRICT;
