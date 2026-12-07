-- koito-spin: the spelling key of each artist alias (trackmatch.ArtistKey),
-- so a scrobble spelled differently ("Belle & Sebastian") finds the artist
-- ("Belle and Sebastian") with an index lookup. Koito fills NULL keys in Go
-- before each spelling lookup, so new and copied aliases need no extra step;
-- after a change to ArtistKey, set every key back to NULL to recompute them.

-- +goose Up
ALTER TABLE artist_aliases ADD COLUMN spelling_key TEXT;
CREATE INDEX IF NOT EXISTS idx_artist_aliases_spelling_key ON artist_aliases(spelling_key);

-- +goose Down
DROP INDEX IF EXISTS idx_artist_aliases_spelling_key;
ALTER TABLE artist_aliases DROP COLUMN spelling_key;
