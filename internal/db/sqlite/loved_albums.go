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
)

func (s *Sqlite) LoveAlbum(ctx context.Context, userID, albumID int32, lovedAt time.Time, source string) error {
	if albumID == 0 {
		return errors.New("LoveAlbum: album id not specified")
	}
	var exists int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM releases WHERE id = ?`, albumID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("LoveAlbum: %w", db.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("LoveAlbum: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO loved_albums (user_id, release_id, loved_at, source) VALUES (?,?,?,?)
		ON CONFLICT (user_id, release_id) DO UPDATE SET loved_at = MIN(loved_at, excluded.loved_at)`,
		userID, albumID, lovedAt.Unix(), source); err != nil {
		return fmt.Errorf("LoveAlbum: %w", err)
	}
	return nil
}

func (s *Sqlite) UnloveAlbum(ctx context.Context, userID, albumID int32) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM loved_albums WHERE user_id = ? AND release_id = ?`, userID, albumID); err != nil {
		return fmt.Errorf("UnloveAlbum: %w", err)
	}
	return nil
}

func (s *Sqlite) GetLovedAlbumsPaginated(ctx context.Context, opts db.GetItemsOpts) (*db.PaginatedResponse[*models.LovedAlbum], error) {
	if opts.Limit == 0 {
		opts.Limit = defaultItemsPerPage
	}
	if opts.Page < 1 {
		opts.Page = 1
	}
	offset := (opts.Page - 1) * opts.Limit

	var count int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT release_id) FROM loved_albums`).Scan(&count); err != nil {
		return nil, fmt.Errorf("GetLovedAlbumsPaginated: count: %w", err)
	}

	// Drain the rows before looking up artists: the connection pool may be a
	// single connection.
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.title, r.image, r.various_artists, MIN(la.loved_at) AS loved_at,
			(SELECT COUNT(*) FROM listens l JOIN tracks t ON l.track_id = t.id WHERE t.release_id = r.id)
		FROM loved_albums la
		JOIN releases_with_title r ON r.id = la.release_id
		GROUP BY r.id
		ORDER BY loved_at DESC, r.id DESC
		LIMIT ? OFFSET ?`, opts.Limit, offset)
	if err != nil {
		return nil, fmt.Errorf("GetLovedAlbumsPaginated: %w", err)
	}
	items := make([]*models.LovedAlbum, 0, 20)
	for rows.Next() {
		var item models.LovedAlbum
		var image sql.NullString
		var variousArtists int
		if err := rows.Scan(&item.Album.ID, &item.Album.Title, &image, &variousArtists, &item.LovedAt, &item.ListenCount); err != nil {
			rows.Close()
			return nil, fmt.Errorf("GetLovedAlbumsPaginated: scan: %w", err)
		}
		item.Album.Image = catalog.BuildImageList(parseNullableUUID(image))
		item.Album.VariousArtists = variousArtists == 1
		item.Album.ListenCount = item.ListenCount
		item.Album.LovedAt = item.LovedAt
		items = append(items, &item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("GetLovedAlbumsPaginated: rows: %w", err)
	}

	for _, item := range items {
		artists, err := s.artistsForRelease(ctx, item.Album.ID)
		if err != nil {
			return nil, fmt.Errorf("GetLovedAlbumsPaginated: artists: %w", err)
		}
		item.Album.Artists = artists
	}

	return &db.PaginatedResponse[*models.LovedAlbum]{
		Items:        items,
		TotalCount:   count,
		ItemsPerPage: int32(opts.Limit),
		HasNextPage:  int64(offset+len(items)) < count,
		CurrentPage:  int32(opts.Page),
	}, nil
}

// albumLovedAt returns when an album was loved (unix seconds), or 0.
func (s *Sqlite) albumLovedAt(ctx context.Context, albumID int32) (int64, error) {
	var lovedAt sql.NullInt64
	if err := s.db.QueryRowContext(ctx,
		`SELECT MIN(loved_at) FROM loved_albums WHERE release_id = ?`, albumID).Scan(&lovedAt); err != nil {
		return 0, fmt.Errorf("albumLovedAt: %w", err)
	}
	return lovedAt.Int64, nil
}
