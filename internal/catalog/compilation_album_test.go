package catalog_test

import (
	"context"
	"testing"
	"time"

	"github.com/gabehf/koito/internal/catalog"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/db/sqlite"
	"github.com/gabehf/koito/internal/mbz"
	"github.com/google/uuid"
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

func TestSubmitListen_CompilationLeavesAnArtistsOwnAlbumAlone(t *testing.T) {
	store := newTestDB()
	// Low's own album, and a compilation of the same name with a Low track on it.
	submitTitles(t, store, "Low", "Christmas", "Just Like Christmas")
	submitWithAlbumArtists(t, store, []string{"Low"}, "Christmas", "Little Drummer Boy", "Various Artists")
	submitWithAlbumArtists(t, store, []string{"Kurt Vile"}, "Christmas", "Christmas Time", "Various Artists")
	// And another album artist's album of that name.
	submitTitles(t, store, "Kurt Vile", "Bottle It In", "Loading Zones")
	submitWithAlbumArtists(t, store, []string{"Low"}, "Christmas", "Santa's Coming Over", "Kurt Vile")

	ids := albumIDs(t, store)
	require.Len(t, ids, 4, "Low's Christmas, the compilation, Bottle It In, Kurt Vile's Christmas")
	own, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{ID: ids[0]})
	require.NoError(t, err)
	assert.False(t, own.VariousArtists, "Low's own album isn't marked Various Artists")
	assert.EqualValues(t, 1, own.ListenCount, "the compilation's tracks don't land on Low's album")
	comp, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{ID: ids[1]})
	require.NoError(t, err)
	assert.True(t, comp.VariousArtists)
	assert.EqualValues(t, 2, comp.ListenCount)
}

func TestSubmitListen_AlbumArtistBecomesPrimary(t *testing.T) {
	store := newTestDB()
	// Made before album artists were read: the first track's artist is primary.
	submitTitles(t, store, "Oscar Peterson", "Night Train", "C Jam Blues")
	require.NoError(t, catalog.SubmitListen(context.Background(), store, catalog.SubmitListenOpts{
		MbzCaller:    &mbz.MbzMockCaller{},
		ArtistNames:  []string{"Ella Fitzgerald", "Oscar Peterson"},
		Artist:       "Ella Fitzgerald",
		TrackTitle:   "Detour Ahead",
		ReleaseTitle: "Ella and Oscar",
		Time:         time.Now().Add(-time.Duration(listenOffset()) * time.Second),
		UserID:       1,
	}))
	ella, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{Title: "Ella and Oscar", ArtistID: 2})
	require.NoError(t, err)
	require.Equal(t, 1, primaryArtist(t, store, ella.ID, "Ella Fitzgerald"))

	submitWithAlbumArtists(t, store, []string{"Oscar Peterson"}, "Ella and Oscar", "Mean to Me", "Oscar Peterson")
	assert.Len(t, albumIDs(t, store), 2)
	assert.Equal(t, 1, primaryArtist(t, store, ella.ID, "Oscar Peterson"), "the album artist is made primary")
	assert.Equal(t, 0, primaryArtist(t, store, ella.ID, "Ella Fitzgerald"), "the first track's artist no longer is")
	n, err := store.Count(`SELECT COUNT(*) FROM artist_releases WHERE release_id = ?`, ella.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "both artists stay on the album")
}

func submitWithRelease(t *testing.T, store *sqlite.Sqlite, mbzc mbz.MusicBrainzCaller, release uuid.UUID, artist, album, track string, albumArtists ...string) {
	t.Helper()
	require.NoError(t, catalog.SubmitListen(context.Background(), store, catalog.SubmitListenOpts{
		MbzCaller:          mbzc,
		ArtistNames:        []string{artist},
		Artist:             artist,
		TrackTitle:         track,
		ReleaseTitle:       album,
		ReleaseMbzID:       release,
		ReleaseArtistNames: albumArtists,
		Time:               time.Now().Add(-time.Duration(listenOffset()) * time.Second),
		UserID:             1,
	}))
}

func TestSubmitListen_ReleaseIDFindsCompilationByAlbumArtist(t *testing.T) {
	release := uuid.MustParse("00000000-0000-0000-0000-00000000c0de")
	mbzc := &mbz.MbzMockCaller{Releases: map[uuid.UUID]*mbz.MusicBrainzRelease{
		release: {Title: "Holidays Rule", ID: release.String(),
			ArtistCredit: []mbz.MusicBrainzArtistCredit{{Name: "Various Artists"}}},
	}}
	store := newTestDB()
	submitWithAlbumArtists(t, store, []string{"Kurt Vile"}, "Holidays Rule", "Christmas Time", "Various Artists")
	submitWithRelease(t, store, mbzc, release, "The Shins", "Holidays Rule", "Wonderful Christmastime", "Various Artists")
	submitWithAlbumArtists(t, store, []string{"Andrew Bird"}, "Holidays Rule", "Auld Lang Syne", "Various Artists")

	ids := albumIDs(t, store)
	require.Len(t, ids, 1, "a scrobble with a release ID made a second compilation")
	a, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{ID: ids[0]})
	require.NoError(t, err)
	assert.EqualValues(t, 3, a.ListenCount)
	require.NotNil(t, a.MbzID)
	assert.Equal(t, release, *a.MbzID, "the album gets the release ID")
}

func TestSubmitListen_ReleaseIDNewAlbumGetsAlbumArtists(t *testing.T) {
	vaRelease := uuid.MustParse("00000000-0000-0000-0000-0000000000a1")
	named := uuid.MustParse("00000000-0000-0000-0000-0000000000a2")
	// MusicBrainz credits neither release to Various Artists here: the scrobble says so.
	mbzc := &mbz.MbzMockCaller{Releases: map[uuid.UUID]*mbz.MusicBrainzRelease{
		vaRelease: {Title: "Soul Christmas", ID: vaRelease.String()},
		named:     {Title: "Work From Home with Oscar Peterson", ID: named.String()},
	}}
	store := newTestDB()
	submitTitles(t, store, "Oscar Peterson", "Night Train", "C Jam Blues")
	submitWithRelease(t, store, mbzc, vaRelease, "Otis Redding", "Soul Christmas", "Merry Christmas Baby", "Various Artists")
	submitWithAlbumArtists(t, store, []string{"Carla Thomas"}, "Soul Christmas", "Gee Whiz, It's Christmas", "Various Artists")
	submitWithRelease(t, store, mbzc, named, "Stan Getz", "Work From Home with Oscar Peterson", "I'm Glad There Is You", "Oscar Peterson")
	submitWithAlbumArtists(t, store, []string{"Ben Webster"}, "Work From Home with Oscar Peterson", "Sunday", "Oscar Peterson")

	assert.Len(t, albumIDs(t, store), 3)
	soul, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{MusicBrainzID: vaRelease})
	require.NoError(t, err)
	assert.True(t, soul.VariousArtists)
	assert.EqualValues(t, 2, soul.ListenCount)
	wfh, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{MusicBrainzID: named})
	require.NoError(t, err)
	assert.EqualValues(t, 2, wfh.ListenCount)
	assert.Equal(t, 1, primaryArtist(t, store, wfh.ID, "Oscar Peterson"))
	assert.Equal(t, 0, primaryArtist(t, store, wfh.ID, "Stan Getz"))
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
