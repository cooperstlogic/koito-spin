-- koito-spin: collaboration credits ("Courtney Barnett & Kurt Vile") and the
-- artists they go to, in order (the first is primary). A credit is either
-- 'mbid:' and the MusicBrainz ID of an artist that was split, so a scrobble
-- with that ID finds the artists it was split into instead of creating it
-- again, or 'name:' and the spelling key (trackmatch.ArtistKey) of a credit,
-- so a credit that was split once isn't looked up part by part again. parts
-- is how many artists the credit had: when one of them is deleted, the rows
-- left no longer add up and the credit is looked up afresh.

-- +goose Up
CREATE TABLE IF NOT EXISTS artist_credit_splits (
    credit    TEXT    NOT NULL,
    position  INTEGER NOT NULL,
    artist_id INTEGER NOT NULL REFERENCES artists(id) ON DELETE CASCADE,
    parts     INTEGER NOT NULL,
    PRIMARY KEY (credit, position)
);
CREATE INDEX IF NOT EXISTS idx_artist_credit_splits_artist ON artist_credit_splits(artist_id);

-- +goose Down
DROP INDEX IF EXISTS idx_artist_credit_splits_artist;
DROP TABLE IF EXISTS artist_credit_splits;
