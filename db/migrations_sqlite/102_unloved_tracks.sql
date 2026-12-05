-- koito-spin: when a track was last unloved in Koito. The Spotify sync doesn't
-- love a track again from a Liked Song added before that, and removes such
-- songs from Liked Songs if removing them at the time failed.

-- +goose Up
CREATE TABLE IF NOT EXISTS unloved_tracks (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    track_id   INTEGER NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    unloved_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, track_id)
);
CREATE INDEX IF NOT EXISTS idx_unloved_tracks_track_id ON unloved_tracks(track_id);

-- +goose Down
DROP TABLE IF EXISTS unloved_tracks;
