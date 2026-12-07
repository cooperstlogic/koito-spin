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
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM unloved_albums WHERE user_id = ? AND release_id = ?`, userID, albumID); err != nil {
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

func (s *Sqlite) MarkAlbumUnloved(ctx context.Context, userID, albumID int32, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO unloved_albums (user_id, release_id, unloved_at) VALUES (?,?,?)
		ON CONFLICT (user_id, release_id) DO UPDATE SET unloved_at = MAX(unloved_at, excluded.unloved_at)`,
		userID, albumID, at.Unix()); err != nil {
		return fmt.Errorf("MarkAlbumUnloved: %w", err)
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
	// Count with the list's join, so an album the list can't show isn't counted.
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT la.release_id) FROM loved_albums la
		JOIN releases_with_title r ON r.id = la.release_id`).Scan(&count); err != nil {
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

// moveAlbumLoves moves the loves and unloves of one album to another inside a
// merge. When both are loved, the earlier love wins, with its source; when
// both were unloved, the later unlove is kept. The "from" album's own rows go
// with it when it is deleted.
func moveAlbumLoves(ctx context.Context, tx *sql.Tx, fromID, toID int32) error {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO loved_albums (user_id, release_id, loved_at, source)
		SELECT user_id, ?, loved_at, source FROM loved_albums WHERE release_id = ?
		ON CONFLICT (user_id, release_id) DO UPDATE SET
			source = CASE WHEN excluded.loved_at < loved_at THEN excluded.source ELSE source END,
			loved_at = MIN(loved_at, excluded.loved_at)`,
		toID, fromID); err != nil {
		return fmt.Errorf("move loves: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO unloved_albums (user_id, release_id, unloved_at)
		SELECT user_id, ?, unloved_at FROM unloved_albums WHERE release_id = ?
		ON CONFLICT (user_id, release_id) DO UPDATE SET unloved_at = MAX(unloved_at, excluded.unloved_at)`,
		toID, fromID); err != nil {
		return fmt.Errorf("move unloves: %w", err)
	}
	return nil
}

func (s *Sqlite) GetUnlovedAlbums(ctx context.Context, userID int32) (map[int32]time.Time, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT release_id, unloved_at FROM unloved_albums WHERE user_id = ?`, userID)
	if err != nil {
		return nil, fmt.Errorf("GetUnlovedAlbums: %w", err)
	}
	defer rows.Close()
	out := map[int32]time.Time{}
	for rows.Next() {
		var id int32
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("GetUnlovedAlbums: %w", err)
		}
		out[id] = time.Unix(at, 0)
	}
	return out, rows.Err()
}

func (s *Sqlite) SetAlbumLoveSource(ctx context.Context, userID, albumID int32, source string) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE loved_albums SET source = ? WHERE user_id = ? AND release_id = ?`, source, userID, albumID); err != nil {
		return fmt.Errorf("SetAlbumLoveSource: %w", err)
	}
	return nil
}

// albumsForSyncQuery selects albums with the user's plays and love; callers
// add a WHERE clause. Its parameters are the user ID twice.
const albumsForSyncQuery = `
	WITH plays AS (
		SELECT t.release_id, COUNT(*) AS n
		FROM listens l JOIN tracks t ON t.id = l.track_id
		WHERE l.user_id = ?
		GROUP BY t.release_id
	)
	SELECT r.id, r.title, COALESCE(p.n, 0), COALESCE(la.source, ''), la.release_id IS NOT NULL
	FROM releases_with_title r
	LEFT JOIN plays p ON p.release_id = r.id
	LEFT JOIN loved_albums la ON la.release_id = r.id AND la.user_id = ?`

func (s *Sqlite) GetAlbumsForSync(ctx context.Context, userID int32) ([]db.AlbumForSync, error) {
	items, err := s.scanAlbumsForSync(ctx, albumsForSyncQuery+`
		WHERE p.n > 0 OR la.release_id IS NOT NULL
		ORDER BY r.id`, userID, userID)
	if err != nil {
		return nil, fmt.Errorf("GetAlbumsForSync: %w", err)
	}
	return items, nil
}

func (s *Sqlite) GetAlbumForSync(ctx context.Context, userID, albumID int32) (*db.AlbumForSync, error) {
	items, err := s.scanAlbumsForSync(ctx, albumsForSyncQuery+`
		WHERE r.id = ?`, userID, userID, albumID)
	if err != nil {
		return nil, fmt.Errorf("GetAlbumForSync: %w", err)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("GetAlbumForSync: %w", db.ErrNotFound)
	}
	return &items[0], nil
}

func (s *Sqlite) scanAlbumsForSync(ctx context.Context, query string, args ...any) ([]db.AlbumForSync, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var items []db.AlbumForSync
	index := map[int32]int{}
	for rows.Next() {
		var item db.AlbumForSync
		if err := rows.Scan(&item.AlbumID, &item.Title, &item.Listens, &item.Source, &item.Loved); err != nil {
			rows.Close()
			return nil, err
		}
		index[item.AlbumID] = len(items)
		items = append(items, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return items, nil
	}

	// Artists, with every name each is known by, in one pass. Drained before
	// returning: the connection pool may be a single connection.
	q := `
		SELECT ar.release_id, aa.alias
		FROM artist_releases ar
		JOIN artist_aliases aa ON aa.artist_id = ar.artist_id`
	var aargs []any
	if len(items) == 1 {
		q += ` WHERE ar.release_id = ?`
		aargs = append(aargs, items[0].AlbumID)
	}
	q += ` ORDER BY ar.release_id, ar.is_primary DESC, aa.is_primary DESC, aa.alias`
	arows, err := s.db.QueryContext(ctx, q, aargs...)
	if err != nil {
		return nil, err
	}
	defer arows.Close()
	for arows.Next() {
		var id int32
		var name string
		if err := arows.Scan(&id, &name); err != nil {
			return nil, err
		}
		if i, ok := index[id]; ok {
			items[i].Artists = append(items[i].Artists, name)
		}
	}
	return items, arows.Err()
}
