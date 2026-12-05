-- koito-spin: where each love came from ("lastfm", "web", "spotify"; empty for
-- loves made before this column existed). The Spotify sync only removes
-- loves it added itself.

-- +goose Up
ALTER TABLE loved_tracks ADD COLUMN source TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE loved_tracks DROP COLUMN source;
