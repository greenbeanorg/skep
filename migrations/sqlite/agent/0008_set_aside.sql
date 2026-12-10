-- agent/0008_set_aside: the set-aside copies of guests (ADR 0014 A13 and
-- B17.12, amendment 6; step 9a-3b).
--
-- A restore over the original renames the guest's datasets, as they were,
-- to <pool>/<root>/setaside/<guest_id>-<UTC> instead of destroying them.
-- One row per copy. A row in state pending is a restore over that has not
-- settled: the agent's start finishes or undoes it from what is on disk.
-- A kept row is a copy that waits for an administrator's discard; nothing
-- else removes it, not even the guest's delete.
--
-- Going back to a build without this migration needs the agent.db backup
-- taken before the upgrade: an older build refuses a database at a version
-- it does not know.

CREATE TABLE set_aside (
    -- The ID of the task that set the copy aside.
    id           TEXT PRIMARY KEY,
    guest_id     TEXT NOT NULL,
    kind         TEXT NOT NULL CHECK (kind IN ('vm', 'container')),
    guest_name   TEXT NOT NULL,
    pool         TEXT NOT NULL,
    -- The copy's top dataset, under <pool>/<root>/setaside.
    dataset      TEXT NOT NULL UNIQUE,
    -- JSON: the guest's definition as it was, as a backup's header holds it.
    definition   TEXT NOT NULL CHECK (json_valid(definition)),
    -- JSON: the rows the restore writes; emptied once the copy is kept.
    new_rows     TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(new_rows)),
    -- restore: a restore over the original; step 9c-3 adds failover.
    reason       TEXT NOT NULL CHECK (reason IN ('restore')),
    backup_id    TEXT,
    task_id      TEXT NOT NULL,
    state        TEXT NOT NULL CHECK (state IN ('pending', 'kept')),
    set_aside_at TEXT NOT NULL
) STRICT;

CREATE INDEX set_aside_guest ON set_aside (guest_id);
