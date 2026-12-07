package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/gabehf/koito/internal/catalog"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/models"
	"github.com/google/uuid"
)

func (s *Sqlite) LoveTrack(ctx context.Context, userID, trackID int32, lovedAt time.Time, source string) error {
	if trackID == 0 {
		return errors.New("LoveTrack: track id not specified")
	}
	var exists int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM tracks WHERE id = ?`, trackID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("LoveTrack: %w", db.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("LoveTrack: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO loved_tracks (user_id, track_id, loved_at, source) VALUES (?,?,?,?)
		ON CONFLICT (user_id, track_id) DO UPDATE SET loved_at = MIN(loved_at, excluded.loved_at)`,
		userID, trackID, lovedAt.Unix(), source); err != nil {
		return fmt.Errorf("LoveTrack: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM unloved_tracks WHERE user_id = ? AND track_id = ?`, userID, trackID); err != nil {
		return fmt.Errorf("LoveTrack: %w", err)
	}
	return nil
}

func (s *Sqlite) UnloveTrack(ctx context.Context, userID, trackID int32) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM loved_tracks WHERE user_id = ? AND track_id = ?`, userID, trackID); err != nil {
		return fmt.Errorf("UnloveTrack: %w", err)
	}
	return nil
}

func (s *Sqlite) MarkUnloved(ctx context.Context, userID, trackID int32, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO unloved_tracks (user_id, track_id, unloved_at) VALUES (?,?,?)
		ON CONFLICT (user_id, track_id) DO UPDATE SET unloved_at = MAX(unloved_at, excluded.unloved_at)`,
		userID, trackID, at.Unix()); err != nil {
		return fmt.Errorf("MarkUnloved: %w", err)
	}
	return nil
}

func (s *Sqlite) GetUnlovedTracks(ctx context.Context, userID int32) (map[int32]time.Time, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT track_id, unloved_at FROM unloved_tracks WHERE user_id = ?`, userID)
	if err != nil {
		return nil, fmt.Errorf("GetUnlovedTracks: %w", err)
	}
	defer rows.Close()
	out := map[int32]time.Time{}
	for rows.Next() {
		var id int32
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("GetUnlovedTracks: %w", err)
		}
		out[id] = time.Unix(at, 0)
	}
	return out, rows.Err()
}

func (s *Sqlite) SetLoveSource(ctx context.Context, userID, trackID int32, source string) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE loved_tracks SET source = ? WHERE user_id = ? AND track_id = ?`, source, userID, trackID); err != nil {
		return fmt.Errorf("SetLoveSource: %w", err)
	}
	return nil
}

func (s *Sqlite) GetLovedTracksPaginated(ctx context.Context, opts db.GetItemsOpts) (*db.PaginatedResponse[*models.LovedTrack], error) {
	if opts.Limit == 0 {
		opts.Limit = defaultItemsPerPage
	}
	if opts.Page < 1 {
		opts.Page = 1
	}
	offset := (opts.Page - 1) * opts.Limit

	var count int64
	// Count with the list's joins, so a track the list can't show isn't counted.
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT lt.track_id) FROM loved_tracks lt
		JOIN tracks_with_title t ON t.id = lt.track_id
		JOIN releases r ON r.id = t.release_id`).Scan(&count); err != nil {
		return nil, fmt.Errorf("GetLovedTracksPaginated: count: %w", err)
	}

	// Drain the rows before looking up artists: the connection pool may be a
	// single connection.
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.title, r.image, MIN(lt.loved_at) AS loved_at,
			(SELECT COUNT(*) FROM listens l WHERE l.track_id = t.id)
		FROM loved_tracks lt
		JOIN tracks_with_title t ON t.id = lt.track_id
		JOIN releases r ON r.id = t.release_id
		GROUP BY t.id
		ORDER BY loved_at DESC, t.id DESC
		LIMIT ? OFFSET ?`, opts.Limit, offset)
	if err != nil {
		return nil, fmt.Errorf("GetLovedTracksPaginated: %w", err)
	}
	items := make([]*models.LovedTrack, 0, 20)
	for rows.Next() {
		var item models.LovedTrack
		var image sql.NullString
		if err := rows.Scan(&item.Track.ID, &item.Track.Title, &image, &item.LovedAt, &item.ListenCount); err != nil {
			rows.Close()
			return nil, fmt.Errorf("GetLovedTracksPaginated: scan: %w", err)
		}
		item.Track.Image = catalog.BuildImageList(parseNullableUUID(image))
		item.Track.LovedAt = item.LovedAt
		items = append(items, &item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("GetLovedTracksPaginated: rows: %w", err)
	}

	for _, item := range items {
		artists, err := s.artistsForTrack(ctx, item.Track.ID)
		if err != nil {
			return nil, fmt.Errorf("GetLovedTracksPaginated: artists: %w", err)
		}
		item.Track.Artists = artists
	}

	return &db.PaginatedResponse[*models.LovedTrack]{
		Items:        items,
		TotalCount:   count,
		ItemsPerPage: int32(opts.Limit),
		HasNextPage:  int64(offset+len(items)) < count,
		CurrentPage:  int32(opts.Page),
	}, nil
}

func (s *Sqlite) MatchTrackForLove(ctx context.Context, artist, title string, recordingMbzID uuid.UUID) (int32, error) {
	var mbzID any
	if recordingMbzID != uuid.Nil {
		mbzID = recordingMbzID.String()
	}
	// Candidates: the track with this recording MBID, plus every track with
	// an alias equal to the title (ignoring case) by an artist with an alias
	// equal to the artist name. An already-loved candidate wins, so a love
	// doesn't move to another version when play counts change.
	var id int32
	err := s.db.QueryRowContext(ctx, `
		WITH candidates AS (
			SELECT id AS track_id FROM tracks WHERE ? IS NOT NULL AND musicbrainz_id = ?
			UNION
			SELECT ta.track_id
			FROM track_aliases ta
			JOIN artist_tracks at2 ON at2.track_id = ta.track_id
			JOIN artist_aliases aa ON aa.artist_id = at2.artist_id
			WHERE ta.alias = ? COLLATE NOCASE AND aa.alias = ? COLLATE NOCASE
		)
		SELECT c.track_id
		FROM candidates c
		ORDER BY EXISTS (SELECT 1 FROM loved_tracks lt WHERE lt.track_id = c.track_id) DESC,
			(SELECT COUNT(*) FROM listens l WHERE l.track_id = c.track_id) DESC, c.track_id
		LIMIT 1`, mbzID, mbzID, title, artist).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("MatchTrackForLove: %w", db.ErrNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("MatchTrackForLove: %w", err)
	}
	return id, nil
}

// trackLovedAt returns when a track was loved (unix seconds), or 0.
func (s *Sqlite) trackLovedAt(ctx context.Context, trackID int32) (int64, error) {
	var lovedAt sql.NullInt64
	if err := s.db.QueryRowContext(ctx,
		`SELECT MIN(loved_at) FROM loved_tracks WHERE track_id = ?`, trackID).Scan(&lovedAt); err != nil {
		return 0, fmt.Errorf("trackLovedAt: %w", err)
	}
	return lovedAt.Int64, nil
}

func (s *Sqlite) GetLovedTrackIDsBySource(ctx context.Context, userID int32, source string) ([]int32, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT track_id FROM loved_tracks WHERE user_id = ? AND source = ? ORDER BY track_id`, userID, source)
	if err != nil {
		return nil, fmt.Errorf("GetLovedTrackIDsBySource: %w", err)
	}
	defer rows.Close()
	var ids []int32
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("GetLovedTrackIDsBySource: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Sqlite) GetLovedTracksForSync(ctx context.Context, userID int32) ([]db.LovedTrackForSync, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.title, t.musicbrainz_id, lt.source
		FROM loved_tracks lt
		JOIN tracks_with_title t ON t.id = lt.track_id
		WHERE lt.user_id = ?
		ORDER BY t.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("GetLovedTracksForSync: %w", err)
	}
	var items []db.LovedTrackForSync
	for rows.Next() {
		var item db.LovedTrackForSync
		var mbzID sql.NullString
		if err := rows.Scan(&item.TrackID, &item.Title, &mbzID, &item.Source); err != nil {
			rows.Close()
			return nil, fmt.Errorf("GetLovedTracksForSync: scan: %w", err)
		}
		item.MbzID = parseNullableUUID(mbzID)
		item.Loved = true
		items = append(items, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("GetLovedTracksForSync: %w", err)
	}
	for i := range items {
		if items[i].Artists, err = s.artistNamesForTrack(ctx, items[i].TrackID); err != nil {
			return nil, fmt.Errorf("GetLovedTracksForSync: %w", err)
		}
	}
	return items, nil
}

func (s *Sqlite) GetTrackForSync(ctx context.Context, userID, trackID int32) (*db.LovedTrackForSync, error) {
	item := db.LovedTrackForSync{TrackID: trackID}
	var mbzID sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT t.title, t.musicbrainz_id,
			COALESCE((SELECT source FROM loved_tracks WHERE user_id = ? AND track_id = t.id), ''),
			EXISTS (SELECT 1 FROM loved_tracks WHERE user_id = ? AND track_id = t.id)
		FROM tracks_with_title t WHERE t.id = ?`, userID, userID, trackID).Scan(&item.Title, &mbzID, &item.Source, &item.Loved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("GetTrackForSync: %w", db.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("GetTrackForSync: %w", err)
	}
	item.MbzID = parseNullableUUID(mbzID)
	if item.Artists, err = s.artistNamesForTrack(ctx, trackID); err != nil {
		return nil, fmt.Errorf("GetTrackForSync: %w", err)
	}
	return &item, nil
}

// artistNamesForTrack returns a track's artist names, primary artists first
// (artistsForTrack's order).
func (s *Sqlite) artistNamesForTrack(ctx context.Context, trackID int32) ([]string, error) {
	artists, err := s.artistsForTrack(ctx, trackID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(artists))
	for _, a := range artists {
		names = append(names, a.Name)
	}
	return names, nil
}
