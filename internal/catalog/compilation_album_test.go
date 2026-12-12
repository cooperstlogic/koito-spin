package catalog_test

import (
	"context"
	"testing"
	"time"

	"github.com/gabehf/koito/internal/catalog"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/db/sqlite"
	"github.com/gabehf/koito/internal/mbz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// koito-spin: the tracks of a compilation have different artists, so an album
// is looked for under the album artists the scrobble names before the track's
// first artist. Before, each artist on a compilation got an album of their own.

func submitWithAlbumArtists(t *testing.T, store *sqlite.Sqlite, artists []string, album, track string, albumArtists ...string) {
	t.Helper()
	require.NoError(t, catalog.SubmitListen(context.Background(), store, catalog.SubmitListenOpts{
		MbzCaller:          &mbz.MbzMockCaller{},
		ArtistNames:        artists,
		Artist:             artists[0],
		TrackTitle:         track,
		ReleaseTitle:       album,
		ReleaseArtistNames: albumArtists,
		Time:               time.Now().Add(-time.Duration(listenOffset()) * time.Second),
		UserID:             1,
	}))
}

func albumIDs(t *testing.T, store *sqlite.Sqlite) []int32 {
	t.Helper()
	var ids []int32
	for n := count(t, store, `SELECT COUNT(*) FROM releases`); n > 0; n-- {
		id, err := store.Count(`SELECT id FROM releases ORDER BY id LIMIT 1 OFFSET ?`, len(ids))
		require.NoError(t, err)
		ids = append(ids, int32(id))
	}
	return ids
}

// primaryArtist counts the album's primary artists named name.
func primaryArtist(t *testing.T, store *sqlite.Sqlite, albumID int32, name string) int {
	t.Helper()
	n, err := store.Count(`SELECT COUNT(*) FROM artist_releases ar JOIN artists_with_name a ON a.id = ar.artist_id
		WHERE ar.release_id = ? AND ar.is_primary = 1 AND a.name = ?`, albumID, name)
	require.NoError(t, err)
	return n
}

func TestSubmitListen_VariousArtistsCompilationIsOneAlbum(t *testing.T) {
	store := newTestDB()
	submitWithAlbumArtists(t, store, []string{"Kurt Vile"}, "Holidays Rule", "Christmas Time", "Various Artists")
	submitWithAlbumArtists(t, store, []string{"The Shins"}, "Holidays Rule", "Wonderful Christmastime", "Various Artists")
	submitWithAlbumArtists(t, store, []string{"Andrew Bird", "Nora O'Connor"}, "Holidays Rule", "Auld Lang Syne", "Various Artists")

	ids := albumIDs(t, store)
	require.Len(t, ids, 1, "each artist got an album of their own")
	a, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{ID: ids[0]})
	require.NoError(t, err)
	assert.True(t, a.VariousArtists, "the album is marked Various Artists")
	assert.EqualValues(t, 3, a.ListenCount)
	assert.Len(t, a.Artists, 4, "every track artist is one of the album's artists")
	assert.Equal(t, 0, count(t, store, `SELECT COUNT(*) FROM artist_aliases WHERE alias = 'Various Artists'`),
		"no Various Artists artist is created")
}

func TestSubmitListen_VariousArtistsMatchesSpelling(t *testing.T) {
	store := newTestDB()
	submitWithAlbumArtists(t, store, []string{"Pentagon"}, "Welcome to Zamrock! Vol. 1", "Blow Your Mind", "Various Artists")
	submitWithAlbumArtists(t, store, []string{"Amanaz"}, "Welcome To Zamrock!, Vol. 1", "Khala My Friend", "Various Artists")
	assert.Len(t, albumIDs(t, store), 1)
}

func TestSubmitListen_VariousArtistsAdoptsAnAlbumAlreadyThere(t *testing.T) {
	store := newTestDB()
	// An album from before album artists were read, under its first track's artist.
	submitTitles(t, store, "Two Fingers", "Nomark Selects, Vol. 1", "Babou the Dog")
	submitWithAlbumArtists(t, store, []string{"Two Fingers"}, "Nomark Selects, Vol. 1", "Fools Rush", "Various Artists")
	submitWithAlbumArtists(t, store, []string{"Amon Tobin"}, "Nomark Selects, Vol. 1", "Cruel Like Flint", "Various Artists")

	ids := albumIDs(t, store)
	require.Len(t, ids, 1)
	a, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{ID: ids[0]})
	require.NoError(t, err)
	assert.True(t, a.VariousArtists, "the album there is marked Various Artists")
	assert.EqualValues(t, 3, a.ListenCount)
}

func TestSubmitListen_AlbumArtistFindsTheAlbum(t *testing.T) {
	store := newTestDB()
	submitWithAlbumArtists(t, store, []string{"Oscar Peterson"}, "Work From Home with Oscar Peterson", "Hymn to Freedom", "Oscar Peterson")
	submitWithAlbumArtists(t, store, []string{"Ella Fitzgerald", "Oscar Peterson"}, "Work From Home with Oscar Peterson", "Detour Ahead", "Oscar Peterson")
	submitWithAlbumArtists(t, store, []string{"Stan Getz"}, "Work From Home with Oscar Peterson", "I'm Glad There Is You", "Oscar Peterson")

	ids := albumIDs(t, store)
	require.Len(t, ids, 1)
	a, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{ID: ids[0]})
	require.NoError(t, err)
	assert.False(t, a.VariousArtists)
	assert.Equal(t, 1, primaryArtist(t, store, a.ID, "Oscar Peterson"), "the album artist stays the primary artist")
}

func TestSubmitListen_AlbumArtistIsPrimaryWhenATrackArtistComesFirst(t *testing.T) {
	store := newTestDB()
	submitTitles(t, store, "Amon Tobin", "Bricolage", "Stoney Street")
	// The first track heard is by someone else; the album artist is already in Koito.
	submitWithAlbumArtists(t, store, []string{"Two Fingers", "Cujo"}, "Nomark Selects, Vol. 2", "Babou the Dog", "Amon Tobin")
	submitWithAlbumArtists(t, store, []string{"Amon Tobin"}, "Nomark Selects, Vol. 2", "Cruel Like Flint", "Amon Tobin")

	assert.Len(t, albumIDs(t, store), 2, "Bricolage and one Nomark Selects")
	a, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{Title: "Nomark Selects, Vol. 2", ArtistID: 1})
	require.NoError(t, err)
	assert.EqualValues(t, 2, a.ListenCount)
	assert.Equal(t, 1, primaryArtist(t, store, a.ID, "Amon Tobin"), "the album artist is the primary artist")
	assert.Equal(t, 0, primaryArtist(t, store, a.ID, "Two Fingers"))
}

func TestSubmitListen_SameTitleDifferentAlbumArtistsStayApart(t *testing.T) {
	store := newTestDB()
	submitWithAlbumArtists(t, store, []string{"ABBA"}, "Gold", "Waterloo", "ABBA")
	submitWithAlbumArtists(t, store, []string{"Steely Dan"}, "Gold", "Hey Nineteen", "Steely Dan")
	submitTitles(t, store, "Elton John", "Greatest Hits", "Your Song")
	submitTitles(t, store, "Bob Marley", "Greatest Hits", "Jamming")
	assert.Len(t, albumIDs(t, store), 4)
}
