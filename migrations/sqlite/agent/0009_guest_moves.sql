-- agent/0009_guest_moves: a planned move's intent rows (ADR 0014 B11,
-- amendment 9; step 9b-1a).
--
-- One row per guest while a move holds it on this node. On the old owner
-- the row is written in state leaving before anything changes, and becomes
-- converting before its tree is made a replica; on the new owner it is
-- written in state activating before its replica is made the guest. The
-- guest's own rows on the new owner are written only in the transaction
-- that deletes the row; so are the replica record on the old owner and the
-- deletion of the guest's rows there. The agent's start finishes an
-- activating or converting row from what is on disk; it never undoes one,
-- and it leaves a leaving row to skep-api.
--
-- Going back to a build without this migration needs the agent.db backup
-- taken before the upgrade: an older build refuses a database at a version
-- it does not know.

CREATE TABLE guest_moves (
    guest_id          TEXT PRIMARY KEY,
    kind              TEXT NOT NULL CHECK (kind IN ('vm', 'container')),
    state             TEXT NOT NULL CHECK (state IN ('leaving', 'activating', 'converting')),
    move_id           TEXT NOT NULL,
    cluster_id        TEXT NOT NULL,
    was_running       INTEGER NOT NULL CHECK (was_running IN (0, 1)),
    discard_snapshots INTEGER NOT NULL CHECK (discard_snapshots IN (0, 1)),
    -- JSON: the final snapshot, its name and every dataset's GUID; NULL
    -- until known.
    base              TEXT CHECK (base IS NULL OR json_valid(base)),
    -- JSON: the guest's definition (converting: as it was here; activating:
    -- the replica record's), with its UEFI variables; NULL until known.
    definition        TEXT CHECK (definition IS NULL OR json_valid(definition)),
    -- JSON: the rows the activation inserts; NULL until known.
    new_rows          TEXT CHECK (new_rows IS NULL OR json_valid(new_rows)),
    since             TEXT NOT NULL
) STRICT;
