package catalog_test

import (
	"context"
	"testing"
	"time"

	"github.com/gabehf/koito/internal/catalog"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/mbz"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// koito-spin: a scrobble that spells an existing artist differently (case,
// accents, "&"/"and", a leading "The", punctuation) goes to that artist, and
// the new spelling becomes one of its aliases.

func submitArtistListen(t *testing.T, store db.DB, artist, title string) {
	t.Helper()
	err := catalog.SubmitListen(context.Background(), store, catalog.SubmitListenOpts{
		MbzCaller:    &mbz.MbzMockCaller{},
		ArtistNames:  []string{artist},
		Artist:       artist,
		TrackTitle:   title,
		ReleaseTitle: title + " (single)",
		Time:         time.Now(),
		UserID:       1,
	})
	require.NoError(t, err)
}

func TestSubmitListen_MatchesArtistSpellings(t *testing.T) {
	cases := [][2]string{
		{"Belle and Sebastian", "Belle & Sebastian"},
		{"The Allman Brothers Band", "Allman Brothers Band"},
		{"Revolutionary Army of the Infant Jesus", "The Revolutionary Army of the Infant Jesus"},
		{"Sharon Jones and the Dap-Kings", "Sharon Jones & The Dap-Kings"},
		{"Lollipops", "The Lollipops"},
		{"Derek and the Dominos", "Derek & The Dominos"},
		{"Booker T. & the MG's", "Booker T. & The MG's"},
		{"Pretenders", "The Pretenders"},
		{"Rubén González", "Ruben Gonzalez"},
		{"Mario Bauzá", "MARIO BAUZÁ"},
		{`Alexander "Skip" Spence`, "Alexander 'Skip' Spence"},
		{"St. Paul & The Broken Bones", "St Paul and the Broken Bones"},
		{"The War on Drugs", "The War On Drugs"},
	}
	for _, c := range cases {
		t.Run(c[1], func(t *testing.T) {
			store := newTestDB()
			submitArtistListen(t, store, c[0], "First Song")
			submitArtistListen(t, store, c[1], "Second Song")

			count, err := store.Count(`SELECT COUNT(*) FROM artists`)
			require.NoError(t, err)
			assert.Equal(t, 1, count, "second spelling created another artist")

			a, err := store.GetArtist(context.Background(), db.GetArtistOpts{Name: c[0]})
			require.NoError(t, err)
			assert.Equal(t, c[0], a.Name, "the first spelling stays the name")
			assert.Contains(t, a.Aliases, c[1], "the second spelling is saved as an alias")
			assert.EqualValues(t, 2, a.ListenCount)
		})
	}
}

func TestSubmitListen_DifferentArtistsStayApart(t *testing.T) {
	store := newTestDB()
	submitArtistListen(t, store, "Neil Young", "Old Man")
	submitArtistListen(t, store, "Neil Young & Crazy Horse", "Cinnamon Girl")
	submitArtistListen(t, store, "!!!", "Me and Giuliani Down by the School Yard")
	submitArtistListen(t, store, "Neil Young", "Harvest")

	count, err := store.Count(`SELECT COUNT(*) FROM artists`)
	require.NoError(t, err)
	assert.Equal(t, 3, count)
}

func TestGetArtist_SpellingPrefersMbzIDThenMostPlayed(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitArtistListen(t, store, "Lollipops", "One")
	// "The Lollipops" saved directly, as an older Koito would have: a second artist.
	other, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "The Lollipops"})
	require.NoError(t, err)

	a, err := store.GetArtist(ctx, db.GetArtistOpts{Name: "LOLLIPOPS!", MatchSpelling: true})
	require.NoError(t, err)
	assert.Equal(t, "Lollipops", a.Name, "most played wins")

	mbid := uuid.MustParse("00000000-0000-0000-0000-000000000123")
	require.NoError(t, store.UpdateArtist(ctx, db.UpdateArtistOpts{ID: other.ID, MusicBrainzID: mbid}))
	a, err = store.GetArtist(ctx, db.GetArtistOpts{Name: "LOLLIPOPS!", MatchSpelling: true})
	require.NoError(t, err)
	assert.Equal(t, "The Lollipops", a.Name, "an artist with a MusicBrainz ID wins")

	a, err = store.GetArtist(ctx, db.GetArtistOpts{Name: "Lollipops", MatchSpelling: true})
	require.NoError(t, err)
	assert.Equal(t, "Lollipops", a.Name, "an exact alias still wins")

	_, err = store.GetArtist(ctx, db.GetArtistOpts{Name: "LOLLIPOPS!"})
	assert.ErrorIs(t, err, db.ErrNotFound, "without MatchSpelling only an exact alias matches")
}

func TestSubmitListen_MbidMappingDoesNotMatchSpelling(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	theirs := uuid.MustParse("00000000-0000-0000-0000-000000000b0b")
	_, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "The Pretenders", MusicBrainzID: theirs})
	require.NoError(t, err)

	ours := uuid.MustParse("00000000-0000-0000-0000-000000000a0a")
	require.NoError(t, catalog.SubmitListen(ctx, store, catalog.SubmitListenOpts{
		MbzCaller:          &mbz.MbzMockCaller{},
		ArtistNames:        []string{"Pretenders"},
		Artist:             "Pretenders",
		ArtistMbidMappings: []catalog.ArtistMbidMap{{Artist: "Pretenders", Mbid: ours}},
		TrackTitle:         "Brass in Pocket",
		ReleaseTitle:       "Pretenders",
		Time:               time.Now(),
		UserID:             1,
	}))

	a, err := store.GetArtist(ctx, db.GetArtistOpts{Name: "The Pretenders"})
	require.NoError(t, err)
	require.NotNil(t, a.MbzID)
	assert.Equal(t, theirs, *a.MbzID, "a scrobble with another MusicBrainz ID leaves this artist alone")
	assert.NotContains(t, a.Aliases, "Pretenders")
	count, err := store.Count(`SELECT COUNT(*) FROM artists`)
	require.NoError(t, err)
	assert.Equal(t, 2, count)
}

func TestSubmitListen_TwoSpellingsInOneScrobbleCreditOnce(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitArtistListen(t, store, "Belle and Sebastian", "The Boy with the Arab Strap")
	require.NoError(t, catalog.SubmitListen(ctx, store, catalog.SubmitListenOpts{
		MbzCaller:    &mbz.MbzMockCaller{},
		ArtistNames:  []string{"Belle & Sebastian", "Belle and Sebastian"},
		Artist:       "Belle & Sebastian",
		TrackTitle:   "Seeing Other People",
		ReleaseTitle: "If You're Feeling Sinister",
		Time:         time.Now(),
		UserID:       1,
	}))
	count, err := store.Count(`SELECT COUNT(*) FROM artists`)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	links, err := store.Count(`SELECT COUNT(*) FROM artist_tracks at2 JOIN tracks_with_title t ON t.id = at2.track_id WHERE t.title = 'Seeing Other People'`)
	require.NoError(t, err)
	assert.Equal(t, 1, links, "the artist is credited once")
}

func TestMergeArtists_KeepsSpellingsAndMbzID(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitArtistListen(t, store, "Belle and Sebastian", "Piazza, New York Catcher")
	from, err := store.SaveArtist(ctx, db.SaveArtistOpts{
		Name: "Belle + Sebastian", MusicBrainzID: uuid.MustParse("00000000-0000-0000-0000-000000000456")})
	require.NoError(t, err)
	to, err := store.GetArtist(ctx, db.GetArtistOpts{Name: "Belle and Sebastian"})
	require.NoError(t, err)

	require.NoError(t, store.MergeArtists(ctx, from.ID, to.ID, false))

	a, err := store.GetArtist(ctx, db.GetArtistOpts{Name: "Belle + Sebastian"})
	require.NoError(t, err)
	assert.Equal(t, to.ID, a.ID, "the merged spelling finds the target")
	assert.Equal(t, "Belle and Sebastian", a.Name)
	require.NotNil(t, a.MbzID)
	assert.Equal(t, "00000000-0000-0000-0000-000000000456", a.MbzID.String())

	submitArtistListen(t, store, "Belle + Sebastian", "Get Me Away From Here, I'm Dying")
	count, err := store.Count(`SELECT COUNT(*) FROM artists`)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "a scrobble with the merged spelling does not recreate the artist")

	a, err = store.GetArtist(ctx, db.GetArtistOpts{Name: "BELLE + SEBASTIAN!", MatchSpelling: true})
	require.NoError(t, err)
	assert.Equal(t, to.ID, a.ID, "copied aliases get spelling keys too")

	assert.Error(t, store.MergeArtists(ctx, to.ID, to.ID, false), "an artist can't be merged into itself")
	_, err = store.GetArtist(ctx, db.GetArtistOpts{ID: to.ID})
	require.NoError(t, err)
	assert.NoError(t, store.MergeArtists(ctx, from.ID, to.ID, false), "merging an artist that is already gone is a no-op")
}
