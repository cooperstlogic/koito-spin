package catalog_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gabehf/koito/internal/catalog"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/db/sqlite"
	"github.com/gabehf/koito/internal/mbz"
	"github.com/gabehf/koito/internal/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// koito-spin: a collaboration credit ("Courtney Barnett & Kurt Vile") goes
// to each of its artists when they all exist, and an artist stored with such
// a credit can be split into its artists.

func countOf(t *testing.T, store *sqlite.Sqlite, query string, args ...any) int {
	t.Helper()
	n, err := store.Count(query, args...)
	require.NoError(t, err)
	return n
}

// creditedTo lists the artists of the track with this title, primary first.
func creditedTo(t *testing.T, store *sqlite.Sqlite, title string) string {
	t.Helper()
	var names []string
	ctx := context.Background()
	id := countOf(t, store, `SELECT id FROM tracks_with_title WHERE title = ?`, title)
	require.NotZero(t, id, "no track %q", title)
	artists, err := store.GetArtistsForTrack(ctx, int32(id))
	require.NoError(t, err)
	primary := countOf(t, store, `SELECT COALESCE(MAX(artist_id), 0) FROM artist_tracks WHERE track_id = ? AND is_primary = 1`, id)
	for _, a := range artists {
		if int(a.ID) == primary {
			names = append([]string{a.Name}, names...)
		} else {
			names = append(names, a.Name)
		}
	}
	return strings.Join(names, " | ")
}

func TestSubmitListen_SplitsCreditOfKnownArtists(t *testing.T) {
	cases := []struct {
		credit string
		want   string
	}{
		{"Courtney Barnett & Kurt Vile", "Courtney Barnett | Kurt Vile"},
		{"Courtney Barnett and Kurt Vile", "Courtney Barnett | Kurt Vile"},
		{"Courtney Barnett, Kurt Vile", "Courtney Barnett | Kurt Vile"},
		{"Courtney Barnett / Kurt Vile", "Courtney Barnett | Kurt Vile"},
		{"Courtney Barnett + Kurt Vile", "Courtney Barnett | Kurt Vile"},
		{"Courtney Barnett x Kurt Vile", "Courtney Barnett | Kurt Vile"},
		{"Courtney Barnett with Kurt Vile", "Courtney Barnett | Kurt Vile"},
		{"Courtney Barnett feat. Kurt Vile", "Courtney Barnett | Kurt Vile"},
		{"Courtney Barnett featuring Kurt Vile", "Courtney Barnett | Kurt Vile"},
		{"Courtney Barnett vs. Kurt Vile", "Courtney Barnett | Kurt Vile"},
		{"courtney barnett & KURT VILE", "Courtney Barnett | Kurt Vile"},
		{"Kurt Vile & Courtney Barnett", "Kurt Vile | Courtney Barnett"},
	}
	for _, c := range cases {
		t.Run(c.credit, func(t *testing.T) {
			store := newTestDB()
			submitArtistListen(t, store, "Courtney Barnett", "Avant Gardener")
			submitArtistListen(t, store, "Kurt Vile", "Pretty Pimpin")
			submitArtistListen(t, store, c.credit, "Over Everything")

			assert.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artists`), "the credit created an artist")
			assert.Equal(t, c.want, creditedTo(t, store, "Over Everything"))
			a, err := store.GetArtist(context.Background(), db.GetArtistOpts{Name: "Kurt Vile"})
			require.NoError(t, err)
			assert.EqualValues(t, 2, a.ListenCount, "the play counts for each artist")
		})
	}
}

func TestSubmitListen_SplitsCreditWithoutArtistNames(t *testing.T) {
	// A client that sends only artist_name (no artist_names list).
	store := newTestDB()
	submitArtistListen(t, store, "Billy Bragg", "A New England")
	submitArtistListen(t, store, "Wilco", "Jesus, Etc.")
	require.NoError(t, catalog.SubmitListen(context.Background(), store, catalog.SubmitListenOpts{
		MbzCaller:    &mbz.MbzMockCaller{},
		Artist:       "Billy Bragg & Wilco",
		TrackTitle:   "California Stars",
		ReleaseTitle: "Mermaid Avenue",
		Time:         time.Now(),
		UserID:       1,
	}))
	assert.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artists`))
	assert.Equal(t, "Billy Bragg | Wilco", creditedTo(t, store, "California Stars"))
}

func TestSubmitListen_SplitsCreditIntoNamesWithSeparators(t *testing.T) {
	store := newTestDB()
	submitArtistListen(t, store, "Iron & Wine", "Naked As We Came")
	submitArtistListen(t, store, "Ben Bridwell", "Something")
	submitArtistListen(t, store, "Paco De Lucía", "Entre Dos Aguas")
	submitArtistListen(t, store, "Al Di Meola", "Mediterranean Sundance")
	submitArtistListen(t, store, "John McLaughlin", "Lotus Feet")
	submitArtistListen(t, store, "Iron and Wine & Ben Bridwell", "Am I a Good Man")
	submitArtistListen(t, store, "Paco De Lucia, Al Di Meola, John McLaughlin", "Splendido Sundance")

	assert.Equal(t, 5, countOf(t, store, `SELECT COUNT(*) FROM artists`))
	assert.Equal(t, "Iron & Wine | Ben Bridwell", creditedTo(t, store, "Am I a Good Man"))
	assert.Equal(t, "Paco De Lucía | Al Di Meola | John McLaughlin", creditedTo(t, store, "Splendido Sundance"))
	a, err := store.GetArtist(context.Background(), db.GetArtistOpts{Name: "Paco De Lucia"})
	require.NoError(t, err)
	assert.Equal(t, "Paco De Lucía", a.Name, "a part found by another spelling keeps that spelling as an alias")
}

func TestSubmitListen_OneActIsNotSplit(t *testing.T) {
	store := newTestDB()
	// A known act is found by its own name first, even when artists with
	// the names of its parts exist...
	submitArtistListen(t, store, "Crosby, Stills & Nash", "Suite: Judy Blue Eyes")
	for _, a := range []string{"Crosby", "Stills", "Nash", "Simon", "Death"} {
		submitArtistListen(t, store, a, "Song by "+a)
	}
	submitArtistListen(t, store, "Crosby, Stills and Nash", "Helplessly Hoping")
	// ...and an unknown part keeps the credit whole.
	submitArtistListen(t, store, "Simon & Garfunkel", "America")
	submitArtistListen(t, store, "Death and Vanilla", "California Owls")

	assert.Equal(t, 8, countOf(t, store, `SELECT COUNT(*) FROM artists`))
	assert.Equal(t, "Crosby, Stills & Nash", creditedTo(t, store, "Helplessly Hoping"))
	assert.Equal(t, "Simon & Garfunkel", creditedTo(t, store, "America"))
	assert.Equal(t, "Death and Vanilla", creditedTo(t, store, "California Owls"))
}

func TestSubmitListen_CreditWithMbidMappingIsNotSplit(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitArtistListen(t, store, "Kurt Vile", "Pretty Pimpin")
	submitArtistListen(t, store, "Violators", "Something")
	mbid := uuid.MustParse("00000000-0000-0000-0000-000000000c0c")
	require.NoError(t, catalog.SubmitListen(ctx, store, catalog.SubmitListenOpts{
		MbzCaller:          &mbz.MbzMockCaller{},
		ArtistNames:        []string{"Kurt Vile & the Violators"},
		Artist:             "Kurt Vile & the Violators",
		ArtistMbidMappings: []catalog.ArtistMbidMap{{Artist: "Kurt Vile & the Violators", Mbid: mbid}},
		TrackTitle:         "Jesus Fever",
		ReleaseTitle:       "Smoke Ring for My Halo",
		Time:               time.Now(),
		UserID:             1,
	}))
	assert.Equal(t, "Kurt Vile & the Violators", creditedTo(t, store, "Jesus Fever"),
		"a MusicBrainz ID says the credit is one artist")
}

func TestSubmitListen_CreditWithMbidIsNotSplitWhenMusicBrainzIsDown(t *testing.T) {
	// The mock knows no artist IDs, as when MusicBrainz is unreachable, so
	// the lookup falls back to the names; an ID still says the name is one
	// artist.
	store := newTestDB()
	submitArtistListen(t, store, "Courtney Barnett", "Avant Gardener")
	submitArtistListen(t, store, "Kurt Vile", "Pretty Pimpin")
	require.NoError(t, catalog.SubmitListen(context.Background(), store, catalog.SubmitListenOpts{
		MbzCaller:    &mbz.MbzMockCaller{},
		ArtistMbzIDs: []uuid.UUID{uuid.MustParse("00000000-0000-0000-0000-000000000c0d")},
		ArtistNames:  []string{"Courtney Barnett & Kurt Vile"},
		Artist:       "Courtney Barnett & Kurt Vile",
		TrackTitle:   "Over Everything",
		ReleaseTitle: "Lotta Sea Lice",
		Time:         time.Now(),
		UserID:       1,
	}))
	assert.Equal(t, "Courtney Barnett & Kurt Vile", creditedTo(t, store, "Over Everything"))
}

func TestSubmitListen_RemembersSplitCredits(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitArtistListen(t, store, "Courtney Barnett", "Avant Gardener")
	submitArtistListen(t, store, "Kurt Vile", "Pretty Pimpin")
	submitArtistListen(t, store, "Courtney Barnett & Kurt Vile", "Over Everything")
	assert.Equal(t, 2, countOf(t, store,
		`SELECT COUNT(*) FROM artist_credit_splits WHERE credit = ?`, db.CreditByName("Courtney Barnett and Kurt Vile")),
		"the split is saved under the credit's spelling key")

	// Saved splits are used again...
	submitArtistListen(t, store, "Courtney Barnett and Kurt Vile", "Continental Breakfast")
	assert.Equal(t, "Courtney Barnett | Kurt Vile", creditedTo(t, store, "Continental Breakfast"))

	// ...until one of their artists is gone: then the credit is one artist
	// again, since Kurt Vile no longer exists.
	kv, err := store.GetArtist(ctx, db.GetArtistOpts{Name: "Kurt Vile"})
	require.NoError(t, err)
	require.NoError(t, store.DeleteArtist(ctx, kv.ID))
	submitArtistListen(t, store, "Courtney Barnett & Kurt Vile", "Outta the Woodwork")
	assert.Equal(t, "Courtney Barnett & Kurt Vile", creditedTo(t, store, "Outta the Woodwork"))
}

func TestSplitArtist(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitArtistListen(t, store, "Courtney Barnett", "Avant Gardener")
	// Kurt Vile doesn't exist yet, so the credit is stored as one artist.
	for _, title := range []string{"Over Everything", "Continental Breakfast"} {
		require.NoError(t, catalog.SubmitListen(ctx, store, catalog.SubmitListenOpts{
			MbzCaller:    &mbz.MbzMockCaller{},
			ArtistNames:  []string{"Courtney Barnett & Kurt Vile"},
			Artist:       "Courtney Barnett & Kurt Vile",
			TrackTitle:   title,
			ReleaseTitle: "Lotta Sea Lice",
			Time:         time.Now(),
			UserID:       1,
		}))
	}
	collab, err := store.GetArtist(ctx, db.GetArtistOpts{Name: "Courtney Barnett & Kurt Vile"})
	require.NoError(t, err)
	require.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artists`))
	listens := countOf(t, store, `SELECT COUNT(*) FROM listens`)

	to, err := catalog.SplitArtist(ctx, store, collab.ID, []string{"Courtney Barnett", " Kurt Vile "})
	require.NoError(t, err)
	require.Len(t, to, 2)
	assert.Equal(t, "Courtney Barnett", to[0].Name)
	assert.Equal(t, "Kurt Vile", to[1].Name)

	_, err = store.GetArtist(ctx, db.GetArtistOpts{ID: collab.ID})
	assert.ErrorIs(t, err, db.ErrNotFound, "the credit's artist is gone")
	assert.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artists`))
	assert.Equal(t, listens, countOf(t, store, `SELECT COUNT(*) FROM listens`), "listens are kept")
	assert.Equal(t, "Courtney Barnett | Kurt Vile", creditedTo(t, store, "Over Everything"))
	assert.Equal(t, "Courtney Barnett | Kurt Vile", creditedTo(t, store, "Continental Breakfast"))
	album := countOf(t, store, `SELECT id FROM releases_with_title WHERE title = 'Lotta Sea Lice'`)
	assert.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artist_releases WHERE release_id = ?`, album), "the album has both artists")
	assert.Equal(t, to[0].ID, int32(countOf(t, store, `SELECT artist_id FROM artist_releases WHERE release_id = ? AND is_primary = 1`, album)))
	kv, err := store.GetArtist(ctx, db.GetArtistOpts{ID: to[1].ID})
	require.NoError(t, err)
	assert.EqualValues(t, 2, kv.ListenCount)

	// The next scrobble with the credit goes to both artists.
	submitArtistListen(t, store, "Courtney Barnett & Kurt Vile", "Fear Is Like a Forest")
	assert.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artists`))
	assert.Equal(t, "Courtney Barnett | Kurt Vile", creditedTo(t, store, "Fear Is Like a Forest"))
}

func TestSplitArtist_Refuses(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitArtistListen(t, store, "Simon & Garfunkel", "America")
	sg, err := store.GetArtist(ctx, db.GetArtistOpts{Name: "Simon & Garfunkel"})
	require.NoError(t, err)

	for _, names := range [][]string{
		{"Simon"},
		{"Simon", " "},
		{"Simon", "Simon and Garfunkel"}, // a part is the artist itself
		{"Garfunkel", "garfunkel"},       // one artist twice
	} {
		t.Run(fmt.Sprint(names), func(t *testing.T) {
			_, err := catalog.SplitArtist(ctx, store, sg.ID, names)
			assert.ErrorIs(t, err, catalog.ErrInvalidSplit)
			_, err = store.GetArtist(ctx, db.GetArtistOpts{ID: sg.ID})
			assert.NoError(t, err, "the artist is untouched")
			assert.Equal(t, "Simon & Garfunkel", creditedTo(t, store, "America"))
		})
	}
	assert.Equal(t, 1, countOf(t, store, `SELECT COUNT(*) FROM artists`), "a refused split creates no artist")
	_, err = catalog.SplitArtist(ctx, store, 9999, []string{"A", "B"})
	assert.ErrorIs(t, err, db.ErrNotFound)
}

func TestSplitArtist_RefusesTwoNamesForOneArtist(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	submitArtistListen(t, store, "Belle and Sebastian", "The Boy with the Arab Strap")
	collab, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Belle & Sebastian & Murdoch"})
	require.NoError(t, err)

	_, err = catalog.SplitArtist(ctx, store, collab.ID, []string{"Belle and Sebastian", "Belle & Sebastian", "Murdoch"})
	assert.ErrorIs(t, err, catalog.ErrInvalidSplit)
	assert.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artists`), "no artist is created")
}

func TestSplitArtist_KeepsNamesWhole(t *testing.T) {
	// Crosby, Stills and Nash exist, Crosby, Stills & Nash doesn't: the name
	// given still makes one artist.
	store := newTestDB()
	ctx := context.Background()
	for _, a := range []string{"Crosby", "Stills", "Nash"} {
		submitArtistListen(t, store, a, "Song by "+a)
	}
	submitArtistListen(t, store, "Crosby, Stills, Nash & Young", "Ohio")
	csny, err := store.GetArtist(ctx, db.GetArtistOpts{Name: "Crosby, Stills, Nash & Young"})
	require.NoError(t, err)

	to, err := catalog.SplitArtist(ctx, store, csny.ID, []string{"Crosby, Stills & Nash", "Neil Young"})
	require.NoError(t, err)
	require.Len(t, to, 2)
	assert.Equal(t, "Crosby, Stills & Nash", to[0].Name)
	assert.Equal(t, "Crosby, Stills & Nash | Neil Young", creditedTo(t, store, "Ohio"))
}

func TestSplitArtist_TellsSpellingsApartByExactName(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	beat, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Beat"})
	require.NoError(t, err)
	theBeat, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "The Beat"})
	require.NoError(t, err)
	collab, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Beat vs. The Beat"})
	require.NoError(t, err)

	to, err := catalog.SplitArtist(ctx, store, collab.ID, []string{"The Beat", "Beat"})
	require.NoError(t, err)
	require.Len(t, to, 2)
	assert.Equal(t, theBeat.ID, to[0].ID)
	assert.Equal(t, beat.ID, to[1].ID)
}

func TestSplitArtist_KeepsMusicBrainzID(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	mbid := uuid.MustParse("00000000-0000-0000-0000-000000000b0b")
	listen := func(title string) catalog.SubmitListenOpts {
		return catalog.SubmitListenOpts{
			MbzCaller:          &mbz.MbzMockCaller{},
			ArtistNames:        []string{"Billy Bragg & Wilco"},
			Artist:             "Billy Bragg & Wilco",
			ArtistMbidMappings: []catalog.ArtistMbidMap{{Artist: "Billy Bragg & Wilco", Mbid: mbid}},
			TrackTitle:         title,
			ReleaseTitle:       "Mermaid Avenue",
			Time:               time.Now(),
			UserID:             1,
		}
	}
	require.NoError(t, catalog.SubmitListen(ctx, store, listen("California Stars")))
	collab, err := store.GetArtist(ctx, db.GetArtistOpts{MusicBrainzID: mbid})
	require.NoError(t, err)

	_, err = catalog.SplitArtist(ctx, store, collab.ID, []string{"Billy Bragg", "Wilco"})
	require.NoError(t, err)
	require.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artists`))

	// A scrobble with the ID, as a mapping or as a list of IDs, goes to both.
	require.NoError(t, catalog.SubmitListen(ctx, store, listen("Way Over Yonder in the Minor Key")))
	opts := listen("Hesitating Beauty")
	opts.ArtistMbidMappings = nil
	opts.ArtistMbzIDs = []uuid.UUID{mbid}
	require.NoError(t, catalog.SubmitListen(ctx, store, opts))
	assert.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artists`), "the split artist came back")
	assert.Equal(t, "Billy Bragg | Wilco", creditedTo(t, store, "Way Over Yonder in the Minor Key"))
	assert.Equal(t, "Billy Bragg | Wilco", creditedTo(t, store, "Hesitating Beauty"))
}

func TestSplitArtist_KeepsAlbumCredits(t *testing.T) {
	// The credit is an album artist of an album none of its tracks are on
	// (after an edit or a merge): its artists still get the album.
	store := newTestDB()
	ctx := context.Background()
	submitArtistListen(t, store, "Courtney Barnett", "Avant Gardener")
	require.NoError(t, catalog.SubmitListen(ctx, store, catalog.SubmitListenOpts{
		MbzCaller:    &mbz.MbzMockCaller{},
		ArtistNames:  []string{"Courtney Barnett"},
		Artist:       "Courtney Barnett",
		TrackTitle:   "Blue Cheese",
		ReleaseTitle: "Lotta Sea Lice",
		Time:         time.Now(),
		UserID:       1,
	}))
	collab, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Courtney Barnett & Kurt Vile"})
	require.NoError(t, err)
	album := countOf(t, store, `SELECT id FROM releases_with_title WHERE title = 'Lotta Sea Lice'`)
	require.NoError(t, store.AddArtistsToAlbum(ctx, db.AddArtistsToAlbumOpts{ArtistIDs: []int32{collab.ID}, AlbumID: int32(album)}))

	to, err := catalog.SplitArtist(ctx, store, collab.ID, []string{"Courtney Barnett", "Kurt Vile"})
	require.NoError(t, err)
	assert.Equal(t, 1, countOf(t, store,
		`SELECT COUNT(*) FROM artist_releases WHERE release_id = ? AND artist_id = ?`, album, to[1].ID),
		"Kurt Vile is an album artist")
}

// koito-spin: merging an artist into one that has a MusicBrainz ID of its
// own keeps the merged artist's ID as a pointer to the target, so a scrobble
// with it lands on the target instead of creating the merged artist again.
func TestMergeArtists_KeepsMergedMusicBrainzID(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	cat := uuid.MustParse("00000000-0000-0000-0000-00000000ca75")
	yusuf := uuid.MustParse("00000000-0000-0000-0000-00000000f05f")
	islam := uuid.MustParse("00000000-0000-0000-0000-0000000015a1")
	// MusicBrainz is up and knows Yusuf by both names, so without the
	// pointer the alias lookup would find Cat Stevens with another ID and
	// create Yusuf again.
	mbzc := &mbz.MbzMockCaller{Artists: map[uuid.UUID]*mbz.MusicBrainzArtist{
		yusuf: {Name: "Yusuf", Aliases: []mbz.MusicBrainzArtistAlias{{Name: "Cat Stevens"}}},
	}}
	listen := func(artist string, mbid uuid.UUID, title string) catalog.SubmitListenOpts {
		return catalog.SubmitListenOpts{
			MbzCaller:          mbzc,
			ArtistNames:        []string{artist},
			Artist:             artist,
			ArtistMbidMappings: []catalog.ArtistMbidMap{{Artist: artist, Mbid: mbid}},
			TrackTitle:         title,
			ReleaseTitle:       "Some Album",
			Time:               time.Now(),
			UserID:             1,
		}
	}
	require.NoError(t, catalog.SubmitListen(ctx, store, listen("Cat Stevens", cat, "Wild World")))
	require.NoError(t, catalog.SubmitListen(ctx, store, listen("Yusuf", yusuf, "Roadsinger")))
	require.NoError(t, catalog.SubmitListen(ctx, store, listen("Yusuf Islam", islam, "A Is for Allah")))
	get := func(id uuid.UUID) *models.Artist {
		a, err := store.GetArtist(ctx, db.GetArtistOpts{MusicBrainzID: id})
		require.NoError(t, err)
		return a
	}
	target, from, older := get(cat), get(yusuf), get(islam)

	// An older merge into Yusuf left a pointer at Yusuf; the next merge
	// moves it to the target.
	require.NoError(t, store.MergeArtists(ctx, older.ID, from.ID, false))
	ids, err := store.GetArtistCreditSplit(ctx, db.CreditByMbid(islam))
	require.NoError(t, err)
	assert.Equal(t, []int32{from.ID}, ids)

	require.NoError(t, store.MergeArtists(ctx, from.ID, target.ID, false))
	require.Equal(t, 1, countOf(t, store, `SELECT COUNT(*) FROM artists`))
	assert.Equal(t, cat, *get(cat).MbzID, "the target keeps its own ID")
	for _, id := range []uuid.UUID{yusuf, islam} {
		ids, err := store.GetArtistCreditSplit(ctx, db.CreditByMbid(id))
		require.NoError(t, err)
		assert.Equal(t, []int32{target.ID}, ids, "pointer for %s", id)
	}

	// A scrobble with the merged ID, as a mapping or as a list of IDs, under
	// a name the target isn't known by, goes to the target.
	require.NoError(t, catalog.SubmitListen(ctx, store, listen("Yusuf / Cat Stevens", yusuf, "Peace Train")))
	opts := listen("Yusuf / Cat Stevens", yusuf, "Morning Has Broken")
	opts.ArtistMbidMappings = nil
	opts.ArtistMbzIDs = []uuid.UUID{yusuf}
	require.NoError(t, catalog.SubmitListen(ctx, store, opts))
	require.NoError(t, catalog.SubmitListen(ctx, store, listen("Yusuf Islam", islam, "I Look I See")))
	assert.Equal(t, 1, countOf(t, store, `SELECT COUNT(*) FROM artists`), "the merged artist came back")
	assert.Equal(t, "Cat Stevens", creditedTo(t, store, "Peace Train"))
	assert.Equal(t, "Cat Stevens", creditedTo(t, store, "Morning Has Broken"))
	assert.Equal(t, "Cat Stevens", creditedTo(t, store, "I Look I See"))
	assert.Equal(t, cat, *get(cat).MbzID, "the target still has its own ID")
}

// koito-spin: splitting an artist passes on the IDs of artists merged into
// it, so a scrobble with one goes to the artists it was split into.
func TestSplitArtist_KeepsMergedMusicBrainzIDs(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()
	collabID := uuid.MustParse("00000000-0000-0000-0000-00000000c011")
	mergedID := uuid.MustParse("00000000-0000-0000-0000-00000000c012")
	listen := func(artist string, mbid uuid.UUID, title string) catalog.SubmitListenOpts {
		return catalog.SubmitListenOpts{
			MbzCaller:          &mbz.MbzMockCaller{},
			ArtistNames:        []string{artist},
			Artist:             artist,
			ArtistMbidMappings: []catalog.ArtistMbidMap{{Artist: artist, Mbid: mbid}},
			TrackTitle:         title,
			ReleaseTitle:       "Mermaid Avenue",
			Time:               time.Now(),
			UserID:             1,
		}
	}
	require.NoError(t, catalog.SubmitListen(ctx, store, listen("Billy Bragg & Wilco", collabID, "California Stars")))
	require.NoError(t, catalog.SubmitListen(ctx, store, listen("Bragg and Wilco", mergedID, "Ingrid Bergman")))
	collab, err := store.GetArtist(ctx, db.GetArtistOpts{MusicBrainzID: collabID})
	require.NoError(t, err)
	merged, err := store.GetArtist(ctx, db.GetArtistOpts{MusicBrainzID: mergedID})
	require.NoError(t, err)
	require.NoError(t, store.MergeArtists(ctx, merged.ID, collab.ID, false))

	_, err = catalog.SplitArtist(ctx, store, collab.ID, []string{"Billy Bragg", "Wilco"})
	require.NoError(t, err)
	require.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artists`))

	require.NoError(t, catalog.SubmitListen(ctx, store, listen("Bragg/Wilco", mergedID, "Hesitating Beauty")))
	assert.Equal(t, 2, countOf(t, store, `SELECT COUNT(*) FROM artists`), "the merged artist came back")
	assert.Equal(t, "Billy Bragg | Wilco", creditedTo(t, store, "Hesitating Beauty"))
}
