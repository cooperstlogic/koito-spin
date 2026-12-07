-- koito-spin: loved albums. Kept in Koito only for now (Last.fm and
-- ListenBrainz have no album loves); source works as for loved_tracks
-- ("web", later "spotify" for Saved Albums).

-- +goose Up
CREATE TABLE IF NOT EXISTS loved_albums (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    release_id INTEGER NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
    loved_at   INTEGER NOT NULL,
    source     TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, release_id)
);
CREATE INDEX IF NOT EXISTS idx_loved_albums_release_id ON loved_albums(release_id);
CREATE INDEX IF NOT EXISTS idx_loved_albums_loved_at ON loved_albums(loved_at);

-- +goose Down
DROP TABLE IF EXISTS loved_albums;
