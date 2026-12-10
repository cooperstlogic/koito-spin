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
		{"Courtney Barnett/Kurt Vile", "Courtney Barnett | Kurt Vile"},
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
	_, err = catalog.SplitArtist(ctx, store, 9999, []string{"A", "B"})
	assert.ErrorIs(t, err, db.ErrNotFound)
}
