-- koito-spin: the spelling keys of album and track aliases
-- (trackmatch.AlbumKey and trackmatch.TrackKey), so a scrobble that spells an
-- album or track differently ("Power, Corruption & Lies", "My Sweet Lord (2014
-- Remaster)") finds the one already there with an index lookup, as 104 does
-- for artists. Koito fills NULL keys in Go before each spelling lookup; after
-- a change to AlbumKey or TrackKey, set the keys back to NULL to recompute them.
-- Normalize no longer strips marks outside Latin, Greek and Cyrillic, so the
-- artist keys from 104 are recomputed too.

-- +goose Up
ALTER TABLE release_aliases ADD COLUMN spelling_key TEXT;
CREATE INDEX IF NOT EXISTS idx_release_aliases_spelling_key ON release_aliases(spelling_key);
ALTER TABLE track_aliases ADD COLUMN spelling_key TEXT;
CREATE INDEX IF NOT EXISTS idx_track_aliases_spelling_key ON track_aliases(spelling_key);
UPDATE artist_aliases SET spelling_key = NULL;

-- The MusicBrainz IDs of albums merged into an album that already had one,
-- so a later scrobble with such an ID finds the album it was merged into.
CREATE TABLE IF NOT EXISTS release_merged_mbids (
    musicbrainz_id TEXT PRIMARY KEY,
    release_id     INTEGER NOT NULL REFERENCES releases(id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE IF EXISTS release_merged_mbids;
DROP INDEX IF EXISTS idx_track_aliases_spelling_key;
ALTER TABLE track_aliases DROP COLUMN spelling_key;
DROP INDEX IF EXISTS idx_release_aliases_spelling_key;
ALTER TABLE release_aliases DROP COLUMN spelling_key;
