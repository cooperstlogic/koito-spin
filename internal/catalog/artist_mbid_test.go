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

// koito-spin: a scrobble whose artist MusicBrainz ID is unknown but whose
// name matches an artist that has another ID must not replace that ID.

func submitMappedListen(t *testing.T, store *sqlite.Sqlite, artist string, mbid uuid.UUID, title string) {
	t.Helper()
	require.NoError(t, catalog.SubmitListen(context.Background(), store, catalog.SubmitListenOpts{
		MbzCaller:          &mbz.MbzMockCaller{},
		ArtistNames:        []string{artist},
		Artist:             artist,
		ArtistMbidMappings: []catalog.ArtistMbidMap{{Artist: artist, Mbid: mbid}},
		TrackTitle:         title,
		ReleaseTitle:       title + " (single)",
		Time:               time.Now(),
		UserID:             1,
	}))
}

func artistMbid(t *testing.T, store *sqlite.Sqlite, name string) uuid.UUID {
	t.Helper()
	a, err := store.GetArtist(context.Background(), db.GetArtistOpts{Name: name})
	require.NoError(t, err)
	if a.MbzID == nil {
		return uuid.Nil
	}
	return *a.MbzID
}

func TestSubmitListen_NameMatchKeepsArtistsOwnMbid(t *testing.T) {
	store := newTestDB()
	own := uuid.MustParse("00000000-0000-0000-0000-00000000ca70")
	other := uuid.MustParse("00000000-0000-0000-0000-00000000ca71")
	submitMappedListen(t, store, "Cat Stevens", own, "Wild World")
	require.Equal(t, own, artistMbid(t, store, "Cat Stevens"))

	submitMappedListen(t, store, "Cat Stevens", other, "Father and Son")

	assert.Equal(t, own, artistMbid(t, store, "Cat Stevens"), "the artist's own ID is kept")
	assert.Equal(t, "Cat Stevens", creditedTo(t, store, "Father and Son"), "the listen goes to the artist found by name")
	assert.Equal(t, 1, countOf(t, store, `SELECT COUNT(*) FROM artists`))
	assert.Equal(t, 0, countOf(t, store, `SELECT COUNT(*) FROM artist_credit_splits`),
		"a name match doesn't tie the other ID to the artist")

	// The artist's own ID still finds it.
	submitMappedListen(t, store, "Cat Stevens", own, "Moonshadow")
	assert.Equal(t, "Cat Stevens", creditedTo(t, store, "Moonshadow"))
	assert.Equal(t, 1, countOf(t, store, `SELECT COUNT(*) FROM artists`))
}

func TestSubmitListen_NameMatchGivesMbidToArtistWithout(t *testing.T) {
	store := newTestDB()
	mbid := uuid.MustParse("00000000-0000-0000-0000-00000000ca72")
	submitArtistListen(t, store, "Cat Stevens", "Wild World")
	require.Equal(t, uuid.Nil, artistMbid(t, store, "Cat Stevens"))

	submitMappedListen(t, store, "Cat Stevens", mbid, "Father and Son")

	assert.Equal(t, mbid, artistMbid(t, store, "Cat Stevens"))
	assert.Equal(t, 1, countOf(t, store, `SELECT COUNT(*) FROM artists`))
}

func TestSubmitListen_NameMatchWithMoreIDsThanMappingsMakesNoDuplicate(t *testing.T) {
	// A ListenBrainz payload can list more artist IDs than name mappings.
	// The mapped ID that matched an artist by name must not be looked up
	// again by ID, which would create a second artist with that name.
	store := newTestDB()
	own := uuid.MustParse("00000000-0000-0000-0000-00000000ca70")
	other := uuid.MustParse("00000000-0000-0000-0000-00000000ca71")
	guest := uuid.MustParse("00000000-0000-0000-0000-00000000ca73")
	submitMappedListen(t, store, "Cat Stevens", own, "Wild World")

	mbzc := &mbz.MbzMockCaller{Artists: map[uuid.UUID]*mbz.MusicBrainzArtist{
		other: {Name: "Cat Stevens"},
		guest: {Name: "Other Guy"},
	}}
	require.NoError(t, catalog.SubmitListen(context.Background(), store, catalog.SubmitListenOpts{
		MbzCaller:          mbzc,
		ArtistNames:        []string{"Cat Stevens", "Other Guy"},
		Artist:             "Cat Stevens",
		ArtistMbzIDs:       []uuid.UUID{other, guest},
		ArtistMbidMappings: []catalog.ArtistMbidMap{{Artist: "Cat Stevens", Mbid: other}},
		TrackTitle:         "Father and Son",
		ReleaseTitle:       "Father and Son (single)",
		Time:               time.Now(),
		UserID:             1,
	}))

	assert.Equal(t, "Cat Stevens | Other Guy", creditedTo(t, store, "Father and Son"))
	assert.Equal(t, 1, countOf(t, store, `SELECT COUNT(*) FROM artists_with_name WHERE name = 'Cat Stevens'`))
	assert.Equal(t, own, artistMbid(t, store, "Cat Stevens"))
}
