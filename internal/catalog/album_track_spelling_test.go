package catalog_test

import (
	"context"
	"testing"
	"time"

	"github.com/gabehf/koito/internal/catalog"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/mbz"
	"github.com/gabehf/koito/internal/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// koito-spin: a scrobble that spells an album (by the same artist) or a track
// (on the same album) differently goes to the one already there, and the new
// spelling becomes one of its aliases.

func submitTitles(t *testing.T, store db.DB, artist, album, track string) {
	t.Helper()
	require.NoError(t, catalog.SubmitListen(context.Background(), store, catalog.SubmitListenOpts{
		MbzCaller:    &mbz.MbzMockCaller{},
		ArtistNames:  []string{artist},
		Artist:       artist,
		TrackTitle:   track,
		ReleaseTitle: album,
		Time:         time.Now().Add(-time.Duration(listenOffset()) * time.Second),
		UserID:       1,
	}))
}

var offset int

func listenOffset() int { offset += 60; return offset }

func count(t *testing.T, store interface {
	Count(string, ...any) (int, error)
}, q string) int {
	t.Helper()
	n, err := store.Count(q)
	require.NoError(t, err)
	return n
}

func TestSubmitListen_MatchesAlbumSpellings(t *testing.T) {
	cases := []struct{ artist, first, second string }{
		{"New Order", "Power corruption and lies", "Power, Corruption & Lies"},
		{"Graham Nash", "Songs for Beginners", "Songs For Beginners"},
		{"Crosby, Stills, Nash & Young", "Deja Vu", "Déjà Vu"},
		{"The Mamas & the Papas", "If You Can Believe Your Eyes & Ears", "If You Can Believe Your Eyes and Ears"},
		{"Death and Vanilla", "To Where the Wild Things Are", "To Where The Wild Things Are..."},
	}
	for _, c := range cases {
		t.Run(c.second, func(t *testing.T) {
			store := newTestDB()
			submitTitles(t, store, c.artist, c.first, "Track One")
			submitTitles(t, store, c.artist, c.second, "Track Two")
			assert.Equal(t, 1, count(t, store, `SELECT COUNT(*) FROM releases`), "second spelling created another album")

			a, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{Title: c.first, ArtistID: 1})
			require.NoError(t, err)
			assert.Equal(t, c.first, a.Title, "the first spelling stays the title")
			assert.EqualValues(t, 2, a.ListenCount)
			aliases, err := store.GetAllAlbumAliases(context.Background(), a.ID)
			require.NoError(t, err)
			assert.Contains(t, aliasNames(aliases), c.second, "the second spelling is saved as an alias")
		})
	}
}

func TestSubmitListen_MatchesTrackSpellings(t *testing.T) {
	cases := []struct{ artist, album, first, second string }{
		{"George Harrison", "All Things Must Pass", "My Sweet Lord - 2014 Remaster", "My Sweet Lord (2014 Remaster)"},
		{"Prince Far I", "Under Heavy Manners", "Blackman's Word - aka Black Man's Pride", "Blackman's Word (aka Black Man's Pride)"},
		{"Grateful Dead", "American Beauty", "Ripple", "Ripple - 2001 Remaster"},
		{"The Cure", "The Head on the Door", "Close to Me - 2006 Remaster", "Close To Me - Remastered"},
	}
	for _, c := range cases {
		t.Run(c.second, func(t *testing.T) {
			store := newTestDB()
			submitTitles(t, store, c.artist, c.album, c.first)
			submitTitles(t, store, c.artist, c.album, c.second)
			assert.Equal(t, 1, count(t, store, `SELECT COUNT(*) FROM tracks`), "second spelling created another track")
			assert.Equal(t, 2, count(t, store, `SELECT COUNT(*) FROM listens`))

			tr, err := store.GetTrack(context.Background(), db.GetTrackOpts{Title: c.first, ReleaseID: 1, ArtistIDs: []int32{1}})
			require.NoError(t, err)
			assert.Equal(t, c.first, tr.Title, "the first spelling stays the title")
			aliases, err := store.GetAllTrackAliases(context.Background(), tr.ID)
			require.NoError(t, err)
			assert.Contains(t, aliasNames(aliases), c.second, "the second spelling is saved as an alias")
		})
	}
}

func TestSubmitListen_DifferentAlbumsAndTracksStayApart(t *testing.T) {
	store := newTestDB()
	submitTitles(t, store, "New Order", "Brotherhood", "Bizarre Love Triangle")
	submitTitles(t, store, "New Order", "Brotherhood (Collector's Edition)", "Bizarre Love Triangle")
	submitTitles(t, store, "Labradford", ">>", "One")
	submitTitles(t, store, "Labradford", ">>>", "One")
	submitTitles(t, store, "Labradford", ">>>>", "One")
	assert.Equal(t, 5, count(t, store, `SELECT COUNT(*) FROM releases`))

	album := "Odessey and Oracle"
	for _, title := range []string{
		"Song", "Song (Live)", "Song (Demo)", "Song - Part 1", "Song - Part 2",
		"Old Man", "Old Man Blues", "Time of the Season", "Time of the Season - Mono Version",
		"What Is Life", "What Is Life - 2014 Mix", "Night Lights", "Night Lights - 1965 Version",
	} {
		submitTitles(t, store, "The Zombies", album, title)
	}
	assert.Equal(t, 13, count(t, store, `SELECT COUNT(*) FROM tracks_with_title t JOIN releases_with_title r ON r.id = t.release_id WHERE r.title = 'Odessey and Oracle'`))

	// The same title on another album, or by other artists, is another track.
	submitTitles(t, store, "The Zombies", "Begin Here", "Time of the Season (Remastered)")
	submitTitles(t, store, "The Zombies & Friends", album, "Time of the Season - Remastered")
	// Time of the Season and its mono version on Odessey and Oracle, plus these two.
	assert.Equal(t, 4, count(t, store, `SELECT COUNT(*) FROM tracks_with_title WHERE title LIKE 'Time of the Season%'`))
}

func TestGetAlbumAndTrack_SpellingPrefersMbzIDThenMostPlayed(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitTitles(t, store, "New Order", "Power corruption and lies", "Age of Consent")
	submitTitles(t, store, "New Order", "Power corruption and lies", "Age of Consent")
	// A second spelling saved directly, as an older Koito would have.
	other, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Power, Corruption & Lies", ArtistIDs: []int32{1}})
	require.NoError(t, err)
	_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Age of Consent", AlbumID: other.ID, ArtistIDs: []int32{1}})
	require.NoError(t, err)

	a, err := store.GetAlbum(ctx, db.GetAlbumOpts{Title: "POWER CORRUPTION & LIES!", ArtistID: 1, MatchSpelling: true})
	require.NoError(t, err)
	assert.Equal(t, "Power corruption and lies", a.Title, "most played wins")

	require.NoError(t, store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: other.ID, MusicBrainzID: uuid.MustParse("00000000-0000-0000-0000-000000000123")}))
	a, err = store.GetAlbum(ctx, db.GetAlbumOpts{Title: "POWER CORRUPTION & LIES!", ArtistID: 1, MatchSpelling: true})
	require.NoError(t, err)
	assert.Equal(t, other.ID, a.ID, "an album with a MusicBrainz ID wins")

	_, err = store.GetAlbum(ctx, db.GetAlbumOpts{Title: "POWER CORRUPTION & LIES!", ArtistID: 1})
	assert.ErrorIs(t, err, db.ErrNotFound, "without MatchSpelling only the exact title matches")

	album, err := store.GetAlbumWithNoMbzIDByTitles(ctx, 1, []string{"Power, Corruption and Lies"})
	require.NoError(t, err)
	assert.Equal(t, "Power corruption and lies", album.Title, "albums with no MusicBrainz ID match by spelling too")

	_, err = store.GetTrack(ctx, db.GetTrackOpts{Title: "Age Of Consent - 2015 Remaster", ReleaseID: 1, ArtistIDs: []int32{1}})
	assert.ErrorIs(t, err, db.ErrNotFound)
	tr, err := store.GetTrack(ctx, db.GetTrackOpts{Title: "Age Of Consent - 2015 Remaster", ReleaseID: 1, ArtistIDs: []int32{1}, MatchSpelling: true})
	require.NoError(t, err)
	assert.Equal(t, "Age of Consent", tr.Title)
	assert.EqualValues(t, 1, tr.AlbumID, "only tracks on the given album match")
}

func TestMergeAlbumsAndTracks_KeepSpellingsMbzIDAndLength(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitTitles(t, store, "George Harrison", "All Things Must Pass", "My Sweet Lord - 2014 Remaster")
	to, err := store.GetAlbum(ctx, db.GetAlbumOpts{Title: "All Things Must Pass", ArtistID: 1})
	require.NoError(t, err)
	albumMbid := uuid.MustParse("00000000-0000-0000-0000-0000000000a1")
	trackMbid := uuid.MustParse("00000000-0000-0000-0000-0000000000b1")
	from, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "All Things Must Pass (Remastered 2014)", ArtistIDs: []int32{1}, MusicBrainzID: albumMbid})
	require.NoError(t, err)
	fromTrack, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "My Sweet Lord (Remastered 2014)", AlbumID: from.ID, ArtistIDs: []int32{1}, RecordingMbzID: trackMbid, Duration: 282})
	require.NoError(t, err)
	require.NoError(t, store.Exec(`INSERT INTO listens (track_id, listened_at, user_id) VALUES (?, 1000, 1)`, fromTrack.ID))
	require.NoError(t, store.LoveTrack(ctx, 1, fromTrack.ID, time.Unix(500, 0), "web"))

	require.NoError(t, store.MergeAlbums(ctx, from.ID, to.ID, false))
	a, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: to.ID})
	require.NoError(t, err)
	require.NotNil(t, a.MbzID, "the merged album's MusicBrainz ID moves to the target")
	assert.Equal(t, albumMbid, *a.MbzID)
	aliases, err := store.GetAllAlbumAliases(ctx, to.ID)
	require.NoError(t, err)
	assert.Contains(t, aliasNames(aliases), "All Things Must Pass (Remastered 2014)")

	toTrack, err := store.GetTrack(ctx, db.GetTrackOpts{Title: "My Sweet Lord - 2014 Remaster", ReleaseID: to.ID, ArtistIDs: []int32{1}})
	require.NoError(t, err)
	require.NoError(t, store.MergeTracks(ctx, fromTrack.ID, toTrack.ID))
	tr, err := store.GetTrack(ctx, db.GetTrackOpts{ID: toTrack.ID})
	require.NoError(t, err)
	require.NotNil(t, tr.MbzID, "the merged track's MusicBrainz ID moves to the target")
	assert.Equal(t, trackMbid, *tr.MbzID)
	assert.EqualValues(t, 282, tr.Duration, "the target takes the merged track's length when it has none")
	assert.EqualValues(t, 2, tr.ListenCount)
	assert.NotZero(t, tr.LovedAt, "loves move with the merge")
	taliases, err := store.GetAllTrackAliases(ctx, toTrack.ID)
	require.NoError(t, err)
	assert.Contains(t, aliasNames(taliases), "My Sweet Lord (Remastered 2014)")

	// Scrobbles spelled the old ways go to the merged album and track.
	submitTitles(t, store, "George Harrison", "All Things Must Pass (Remastered 2014)", "My Sweet Lord (Remastered 2014)")
	assert.Equal(t, 1, count(t, store, `SELECT COUNT(*) FROM releases`))
	assert.Equal(t, 1, count(t, store, `SELECT COUNT(*) FROM tracks`))
	assert.Equal(t, 3, count(t, store, `SELECT COUNT(*) FROM listens`))

	assert.Error(t, store.MergeAlbums(ctx, to.ID, to.ID, false), "an album can't be merged into itself")
	assert.Error(t, store.MergeTracks(ctx, toTrack.ID, toTrack.ID), "a track can't be merged into itself")
	assert.Equal(t, 1, count(t, store, `SELECT COUNT(*) FROM tracks`))
}

func aliasNames(aliases []models.Alias) []string {
	var names []string
	for _, a := range aliases {
		names = append(names, a.Alias)
	}
	return names
}

func TestMergeAlbums_KeepsMbzIDWhenTargetHasOne(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitTitles(t, store, "George Harrison", "All Things Must Pass", "Isn't It a Pity")
	to, err := store.GetAlbum(ctx, db.GetAlbumOpts{Title: "All Things Must Pass", ArtistID: 1})
	require.NoError(t, err)
	toMbid := uuid.MustParse("00000000-0000-0000-0000-0000000000c1")
	fromMbid := uuid.MustParse("00000000-0000-0000-0000-0000000000c2")
	require.NoError(t, store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: to.ID, MusicBrainzID: toMbid}))
	from, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "All Things Must Pass (Remastered 2014)", ArtistIDs: []int32{1}, MusicBrainzID: fromMbid})
	require.NoError(t, err)
	fromTrack, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Wah-Wah", AlbumID: from.ID, ArtistIDs: []int32{1}})
	require.NoError(t, err)
	require.NoError(t, store.Exec(`INSERT INTO listens (track_id, listened_at, user_id) VALUES (?, 1000, 1)`, fromTrack.ID))

	require.NoError(t, store.MergeAlbums(ctx, from.ID, to.ID, false))
	a, err := store.GetAlbum(ctx, db.GetAlbumOpts{MusicBrainzID: fromMbid})
	require.NoError(t, err, "the merged album's MusicBrainz ID still finds the target")
	assert.Equal(t, to.ID, a.ID)
	require.NotNil(t, a.MbzID)
	assert.Equal(t, toMbid, *a.MbzID, "the target keeps its own MusicBrainz ID")

	// A missing track merges into one with no length without an error.
	toTrack, err := store.GetTrack(ctx, db.GetTrackOpts{Title: "Isn't It a Pity", ReleaseID: to.ID, ArtistIDs: []int32{1}})
	require.NoError(t, err)
	assert.NoError(t, store.MergeTracks(ctx, 99999, toTrack.ID))
}
