-- koito-spin: loved albums. Kept in Koito only for now (Last.fm and
-- ListenBrainz have no album loves); source works as for loved_tracks
-- ("web", later "spotify" for Saved Albums). unloved_albums records when an
-- album was last unloved in Koito, as unloved_tracks does for tracks, so a
-- later Saved Albums sync won't love it again.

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

CREATE TABLE IF NOT EXISTS unloved_albums (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    release_id INTEGER NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
    unloved_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, release_id)
);
CREATE INDEX IF NOT EXISTS idx_unloved_albums_release_id ON unloved_albums(release_id);

-- +goose Down
DROP TABLE IF EXISTS unloved_albums;
DROP TABLE IF EXISTS loved_albums;
