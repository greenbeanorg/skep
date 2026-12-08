-- agent/0007_replicas: the replicas this node holds of guests owned by
-- other nodes (ADR 0014 B7 and B17.1, amendment 2; step 9a-2a).
--
-- A replica is not a guest: it has no row in virtual_machines or
-- containers, is never started, and is listed only by the internal
-- routes. Its datasets are <pool>/<root>/replica/<guest_id> (and .next and
-- .old while a full copy replaces it), each with skep:replica_of.
--
-- Going back to a build without this migration needs the agent.db backup
-- taken before the upgrade: an older build refuses a database at a version
-- it does not know.

CREATE TABLE replicas (
    guest_id      TEXT PRIMARY KEY,
    kind          TEXT NOT NULL CHECK (kind IN ('vm', 'container')),
    -- receiving: the first copy is on its way, nothing complete is held;
    -- ready: base and definition describe a complete copy in <guest_id>;
    -- replacing: a full copy is in <guest_id>.next and pending describes
    -- it, while base and definition still describe the old copy (if any).
    state         TEXT NOT NULL CHECK (state IN ('receiving', 'ready', 'replacing')),
    -- JSON: {"snapshot": "skep-repl-<n>", "guids": {"<rel>": "<guid>"}}.
    base          TEXT,
    -- JSON: the guest's definition as the origin sent it (D11).
    definition    TEXT,
    -- JSON array of the definition's MAC addresses, lower case.
    mac_addresses TEXT NOT NULL DEFAULT '[]',
    -- JSON: the copy a replacement installs, set only in state replacing.
    pending       TEXT,
    -- The origin node as its caller named it; not verified.
    origin_node   TEXT NOT NULL DEFAULT '',
    received_at   TEXT,
    bytes         INTEGER NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    CHECK (state <> 'ready' OR (base IS NOT NULL AND definition IS NOT NULL)),
    CHECK ((state = 'replacing') = (pending IS NOT NULL))
) STRICT;
