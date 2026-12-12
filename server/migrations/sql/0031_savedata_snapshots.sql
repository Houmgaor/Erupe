-- Durable per-character savedata snapshots (#77).
--
-- savedata_backups (0007_savedata_integrity.sql) already rotates three fixed
-- slots inside the save transaction, for automatic recovery when the primary
-- blob fails its checksum. This table is the operator-facing history: each row
-- is a complete, timestamped copy of everything the save transaction writes,
-- so a deliberate restore never leaves a character half-rolled back.
--
-- house_tier is bytea in user_binary (it holds a 0xFF "corrupted" marker, see
-- issue #92), so a NULL in a snapshot column means "no user_binary row existed
-- at the time", not "unknown".
CREATE TABLE IF NOT EXISTS public.savedata_snapshots (
    id         BIGSERIAL PRIMARY KEY,
    char_id    INTEGER NOT NULL REFERENCES public.characters(id) ON DELETE CASCADE,
    taken_at   TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- characters columns written by the save path.
    savedata     BYTEA NOT NULL,
    savedata_hash BYTEA,
    hr           INTEGER,
    gr           INTEGER,
    is_female    BOOLEAN,
    weapon_type  INTEGER,
    weapon_id    INTEGER,

    -- user_binary columns written by the same save.
    house_tier    BYTEA,
    house_data    BYTEA,
    bookshelf     BYTEA,
    gallery       BYTEA,
    tore          BYTEA,
    garden        BYTEA
);

-- Listing and pruning both walk one character's snapshots, newest first.
CREATE INDEX IF NOT EXISTS savedata_snapshots_char_time_idx
    ON public.savedata_snapshots (char_id, taken_at DESC);
