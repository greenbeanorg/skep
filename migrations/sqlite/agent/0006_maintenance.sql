-- agent/0006_maintenance: this node's maintenance mode (ADR 0013 amendment
-- 12, step 8f-2).
--
-- The cluster's member entry holds the flag an administrator set; skep-api
-- applies its own node's flag to the agent, which keeps it here so that it
-- survives a restart of either process. One row at most; no row means off.
-- nodes.desired_state (0001) is not used for it.

CREATE TABLE node_maintenance (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    enabled    INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    changed_at TEXT NOT NULL,
    -- The actor of the change, as asserted by the API (never verified).
    changed_by TEXT NOT NULL
) STRICT;
