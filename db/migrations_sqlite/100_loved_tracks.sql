-- koito-spin: loved tracks. Fork migrations are numbered from 100 so they
-- never collide with upstream's.

-- +goose Up
CREATE TABLE IF NOT EXISTS loved_tracks (
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    track_id INTEGER NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    loved_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, track_id)
);
CREATE INDEX IF NOT EXISTS idx_loved_tracks_track_id ON loved_tracks(track_id);
CREATE INDEX IF NOT EXISTS idx_loved_tracks_loved_at ON loved_tracks(loved_at);

-- +goose Down
DROP TABLE IF EXISTS loved_tracks;
