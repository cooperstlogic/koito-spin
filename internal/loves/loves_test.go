package loves_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/db/sqlite"
	"github.com/gabehf/koito/internal/lbzfeedback"
	"github.com/gabehf/koito/internal/loves"
	"github.com/gabehf/koito/internal/spotify"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeLBZ struct {
	mu      sync.Mutex
	loves   []lbzfeedback.Love
	lookups map[string]string // "artist|title" -> mbid
	sent    []string          // "+mbid" or "-mbid/msid"
}

func (f *fakeLBZ) Loves(context.Context) ([]lbzfeedback.Love, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]lbzfeedback.Love{}, f.loves...), nil
}

func (f *fakeLBZ) LookupRecording(_ context.Context, artist, title string) (string, error) {
	return f.lookups[artist+"|"+title], nil
}

func (f *fakeLBZ) SetLoved(_ context.Context, mbid, msid string, loved bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if loved {
		f.sent = append(f.sent, "+"+mbid)
		f.loves = append(f.loves, lbzfeedback.Love{RecordingMBID: mbid})
		return nil
	}
	id := mbid
	if id == "" {
		id = msid
	}
	f.sent = append(f.sent, "-"+id)
	for i, l := range f.loves {
		if (mbid != "" && l.MBID() == mbid) || (mbid == "" && l.RecordingMSID == msid) {
			f.loves = append(f.loves[:i], f.loves[i+1:]...)
			break
		}
	}
	return nil
}

func (f *fakeLBZ) sentList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.sent...)
}

type fakeSpotify struct {
	mu        sync.Mutex
	saved     []spotify.SavedTrack
	catalog   []spotify.Track // search results, for any query by one of their artists
	forbidden bool            // refuse changes, like a token without user-library-modify
	failSaves int             // fail this many saves, like a network error
	searchForbidden bool      // refuse searches with a 403
	searches  int
	changes   []string // "+id" or "-id,id"
}

func (f *fakeSpotify) SavedTracks(context.Context) ([]spotify.SavedTrack, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]spotify.SavedTrack{}, f.saved...), nil
}

func (f *fakeSpotify) SearchTracks(_ context.Context, artist, _ string) ([]spotify.Track, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches++
	if f.searchForbidden {
		return nil, fmt.Errorf("%w: GET /search", spotify.ErrForbidden)
	}
	var out []spotify.Track
	for _, t := range f.catalog {
		for _, a := range t.Artists {
			if strings.EqualFold(a, artist) {
				out = append(out, t)
				break
			}
		}
	}
	return out, nil
}

func (f *fakeSpotify) SaveTracks(_ context.Context, ids ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.forbidden {
		return fmt.Errorf("%w: PUT /me/library", spotify.ErrNoModifyScope)
	}
	if f.failSaves > 0 {
		f.failSaves--
		return errors.New("PUT /me/library: 502 Bad Gateway")
	}
	f.changes = append(f.changes, "+"+strings.Join(ids, ","))
	for _, id := range ids {
		for _, t := range f.catalog {
			if t.ID == id {
				f.saved = append([]spotify.SavedTrack{{AddedAt: time.Now(), ID: id, Title: t.Title, Artists: t.Artists}}, f.saved...)
			}
		}
	}
	return nil
}

func (f *fakeSpotify) RemoveTracks(_ context.Context, ids ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.forbidden {
		return fmt.Errorf("%w: DELETE /me/library", spotify.ErrNoModifyScope)
	}
	f.changes = append(f.changes, "-"+strings.Join(ids, ","))
	var kept []spotify.SavedTrack
	for _, st := range f.saved {
		if !slices.Contains(ids, st.ID) {
			kept = append(kept, st)
		}
	}
	f.saved = kept
	return nil
}

func (f *fakeSpotify) changeList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.changes...)
}

func lbLove(mbid, msid, artist, title string) lbzfeedback.Love {
	l := lbzfeedback.Love{RecordingMBID: mbid, RecordingMSID: msid}
	l.TrackMetadata = &struct {
		ArtistName  string `json:"artist_name"`
		TrackName   string `json:"track_name"`
		MbidMapping *struct {
			RecordingMBID string `json:"recording_mbid"`
		} `json:"mbid_mapping"`
	}{ArtistName: artist, TrackName: title}
	return l
}

// newStore returns a database with a user and the given tracks, each played
// once, by artist "Artist". It returns their IDs in order.
func newStore(t *testing.T, titles ...string) (*sqlite.Sqlite, []int32) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	require.NoError(t, store.Exec(`INSERT INTO users (username, password) VALUES ('test', 0x123)`))
	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Artist", Aliases: []string{"Artist"}})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Album", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	var ids []int32
	for i, title := range titles {
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: title, AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{TrackID: track.ID, Time: time.Unix(int64(1700000000+i), 0), UserID: 1}))
		ids = append(ids, track.ID)
	}
	return store, ids
}

func lovedIDs(t *testing.T, store *sqlite.Sqlite) map[int32]string {
	t.Helper()
	items, err := store.GetLovedTracksForSync(context.Background(), 1)
	require.NoError(t, err)
	out := map[int32]string{}
	for _, it := range items {
		out[it.TrackID] = it.Source
	}
	return out
}

func TestSyncListenBrainz(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "On LB By Name - 2004 Remaster", "On LB By MBID", "Needs Push", "No Match Anywhere", "From Last.fm", "No Source")
	trackMBID := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	require.NoError(t, store.Exec(`UPDATE tracks SET musicbrainz_id = ? WHERE id = ?`, trackMBID.String(), ids[1]))
	for _, id := range ids[:4] {
		require.NoError(t, store.LoveTrack(ctx, 1, id, time.Unix(1700000000, 0), loves.SourceWeb))
	}
	// Last.fm loves reach ListenBrainz through Last.fm, so they're never sent.
	require.NoError(t, store.LoveTrack(ctx, 1, ids[4], time.Unix(1700000000, 0), loves.SourceLastFM))
	require.NoError(t, store.LoveTrack(ctx, 1, ids[5], time.Unix(1700000000, 0), ""))
	lbz := &fakeLBZ{
		loves: []lbzfeedback.Love{
			// matched by name, ignoring case and the remaster note
			lbLove("", "msid-1", "artist", "on lb by name"),
			lbLove(trackMBID.String(), "", "Someone Else", "Other Title"),
		},
		lookups: map[string]string{
			"Artist|Needs Push":   "22222222-2222-2222-2222-222222222222",
			"Artist|From Last.fm": "44444444-4444-4444-4444-444444444444",
			"Artist|No Source":    "55555555-5555-5555-5555-555555555555",
		},
	}
	svc := loves.NewService(store, lbz, nil)

	require.NoError(t, svc.SyncListenBrainz(ctx))
	// Only the one missing with a known recording is sent.
	assert.Equal(t, []string{"+22222222-2222-2222-2222-222222222222"}, lbz.sentList())

	// Running again sends nothing.
	require.NoError(t, svc.SyncListenBrainz(ctx))
	assert.Len(t, lbz.sentList(), 1)
}

func waitFor(t *testing.T, f func() bool) {
	t.Helper()
	require.Eventually(t, f, 5*time.Second, 10*time.Millisecond)
}

func TestLoveAndUnlovePushToListenBrainz(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "Song", "Name Only")
	lbz := &fakeLBZ{
		lookups: map[string]string{"Artist|Song": "33333333-3333-3333-3333-333333333333"},
		loves:   []lbzfeedback.Love{lbLove("", "msid-2", "Artist", "Name Only")},
	}
	svc := loves.NewService(store, lbz, nil)

	require.NoError(t, svc.Love(ctx, 1, ids[0]))
	waitFor(t, func() bool { return len(lbz.sentList()) == 1 })
	assert.Equal(t, "+33333333-3333-3333-3333-333333333333", lbz.sentList()[0])
	assert.Equal(t, loves.SourceWeb, lovedIDs(t, store)[ids[0]])

	require.NoError(t, svc.Unlove(ctx, 1, ids[0]))
	waitFor(t, func() bool { return len(lbz.sentList()) == 2 })
	assert.Equal(t, "-33333333-3333-3333-3333-333333333333", lbz.sentList()[1])

	// A ListenBrainz love with only an MSID is cleared by its MSID.
	require.NoError(t, store.LoveTrack(ctx, 1, ids[1], time.Now(), loves.SourceLastFM))
	require.NoError(t, svc.Unlove(ctx, 1, ids[1]))
	waitFor(t, func() bool { return len(lbz.sentList()) == 3 })
	assert.Equal(t, "-msid-2", lbz.sentList()[2])
	assert.Empty(t, lovedIDs(t, store))
}

func TestSyncSpotify(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "Liked", "Liked Collab", "Loved On Last.fm", "Unliked Later", "Not Liked")
	liked := time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)
	require.NoError(t, store.LoveTrack(ctx, 1, ids[2], time.Unix(1600000000, 0), loves.SourceLastFM))

	spot := &fakeSpotify{saved: []spotify.SavedTrack{
		{AddedAt: liked, Title: "liked", Artists: []string{"Artist"}},
		// Koito filed it under the second credited artist.
		{AddedAt: liked, Title: "Liked Collab", Artists: []string{"Guest", "Artist"}},
		{AddedAt: liked, Title: "Loved On Last.fm", Artists: []string{"Artist"}},
		{AddedAt: liked, Title: "Unliked Later", Artists: []string{"Artist"}},
		{AddedAt: liked, Title: "Never Played", Artists: []string{"Artist"}},
	}}
	svc := loves.NewService(store, nil, spot)

	res, err := svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, loves.SpotifyResult{Liked: 5, Matched: 4, Loved: 3, NotFound: 1}, *res)
	got := lovedIDs(t, store)
	assert.Equal(t, map[int32]string{
		ids[0]: loves.SourceSpotify, ids[1]: loves.SourceSpotify,
		ids[2]: loves.SourceLastFM, ids[3]: loves.SourceSpotify,
	}, got)
	track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: ids[0]})
	require.NoError(t, err)
	assert.Equal(t, liked.Unix(), track.LovedAt)

	// Unliking on Spotify removes Spotify's loves only.
	spot.saved = spot.saved[:1]
	res, err = svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Unloved)
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceSpotify, ids[2]: loves.SourceLastFM}, lovedIDs(t, store))

	// An empty Liked Songs list is treated as an error, not as unliking all.
	spot.saved = nil
	res, err = svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Zero(t, res.Unloved)
	assert.Len(t, lovedIDs(t, store), 2)
}

func TestLoveAndUnlovePushToSpotify(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "Song", "Liked Twice")
	spot := &fakeSpotify{
		catalog: []spotify.Track{
			{ID: "sp-live", Title: "Song (Live)", Artists: []string{"Artist"}},
			{ID: "sp-song", Title: "Song", Artists: []string{"Artist", "Guest"}},
		},
		saved: []spotify.SavedTrack{
			{ID: "sp-twice-1", Title: "Liked Twice", Artists: []string{"Artist"}},
			{ID: "sp-other", Title: "Liked Twice", Artists: []string{"Someone Else"}},
			{ID: "sp-twice-2", Title: "Liked Twice - 2011 Remaster", Artists: []string{"Guest", "Artist"}},
		},
	}
	svc := loves.NewService(store, nil, spot)

	// A heart in Koito adds the matching song (not the live one) to Liked
	// Songs, and the love is then Spotify's, so unliking there unloves it.
	require.NoError(t, svc.Love(ctx, 1, ids[0]))
	waitFor(t, func() bool { return lovedIDs(t, store)[ids[0]] == loves.SourceSpotify })
	assert.Equal(t, []string{"+sp-song"}, spot.changeList())

	// Unloving in Koito removes it from Liked Songs.
	require.NoError(t, svc.Unlove(ctx, 1, ids[0]))
	waitFor(t, func() bool { return len(spot.changeList()) == 2 })
	assert.Equal(t, "-sp-song", spot.changeList()[1])

	// Whatever the love's source, unloving removes every Liked Song with that
	// title by one of the track's artists.
	require.NoError(t, store.LoveTrack(ctx, 1, ids[1], time.Now(), loves.SourceLastFM))
	require.NoError(t, svc.Unlove(ctx, 1, ids[1]))
	waitFor(t, func() bool { return len(spot.changeList()) == 3 })
	assert.Equal(t, "-sp-twice-1,sp-twice-2", spot.changeList()[2])
	saved, _ := spot.SavedTracks(ctx)
	require.Len(t, saved, 1)
	assert.Equal(t, "sp-other", saved[0].ID)
}

func TestSyncSpotifyAddsKoitoLoves(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "Catch Up", "Not On Spotify", "From Last.fm")
	for _, id := range ids[:2] {
		require.NoError(t, store.LoveTrack(ctx, 1, id, time.Unix(1700000000, 0), loves.SourceWeb))
	}
	require.NoError(t, store.LoveTrack(ctx, 1, ids[2], time.Unix(1700000000, 0), loves.SourceLastFM))
	spot := &fakeSpotify{
		catalog: []spotify.Track{
			{ID: "sp-catch", Title: "Catch Up", Artists: []string{"Artist"}},
			{ID: "sp-lastfm", Title: "From Last.fm", Artists: []string{"Artist"}},
		},
		saved: []spotify.SavedTrack{{ID: "sp-x", Title: "Something Else", Artists: []string{"Nobody"}}},
	}
	svc := loves.NewService(store, nil, spot)

	res, err := svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Added)
	// Last.fm loves aren't added to Liked Songs.
	assert.Equal(t, []string{"+sp-catch"}, spot.changeList())
	assert.Equal(t, map[int32]string{
		ids[0]: loves.SourceSpotify, ids[1]: loves.SourceWeb, ids[2]: loves.SourceLastFM,
	}, lovedIDs(t, store))

	// Nothing is retried in the same run of Koito.
	searches := spot.searches
	res, err = svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Zero(t, res.Added)
	assert.Equal(t, searches, spot.searches)
	assert.Len(t, spot.changeList(), 1)
}

func TestSpotifyWithoutModifyScope(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "One", "Two")
	for _, id := range ids {
		require.NoError(t, store.LoveTrack(ctx, 1, id, time.Unix(1700000000, 0), loves.SourceWeb))
	}
	spot := &fakeSpotify{
		forbidden: true,
		catalog: []spotify.Track{
			{ID: "sp-1", Title: "One", Artists: []string{"Artist"}},
			{ID: "sp-2", Title: "Two", Artists: []string{"Artist"}},
		},
		saved: []spotify.SavedTrack{{ID: "sp-x", Title: "Something Else", Artists: []string{"Nobody"}}},
	}
	svc := loves.NewService(store, nil, spot)

	// The first refusal stops Koito from trying to change Liked Songs.
	_, err := svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, spot.searches)
	_, err = svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, spot.searches)
	assert.Empty(t, spot.changeList())
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceWeb, ids[1]: loves.SourceWeb}, lovedIDs(t, store))
}

func TestListenBrainzCollaborationCredits(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "Collab", "Lookalike")
	for _, id := range ids {
		require.NoError(t, store.LoveTrack(ctx, 1, id, time.Unix(1700000000, 0), loves.SourceWeb))
	}
	lbz := &fakeLBZ{
		loves: []lbzfeedback.Love{
			// Koito files the collaboration under Artist; ListenBrainz keeps it whole.
			lbLove("", "msid-c", "Guest & Artist", "Collab"),
			// Another artist whose name starts with "Artist" isn't a match.
			lbLove("", "msid-l", "Artist Buster", "Lookalike"),
		},
		lookups: map[string]string{
			"Artist|Collab":    "66666666-6666-6666-6666-666666666666",
			"Artist|Lookalike": "77777777-7777-7777-7777-777777777777",
		},
	}
	svc := loves.NewService(store, lbz, nil)
	require.NoError(t, svc.SyncListenBrainz(ctx))
	assert.Equal(t, []string{"+77777777-7777-7777-7777-777777777777"}, lbz.sentList())
}

func TestQuickLoveAndUnloveEndUnloved(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "Song")
	lbz := &fakeLBZ{lookups: map[string]string{"Artist|Song": "33333333-3333-3333-3333-333333333333"}}
	spot := &fakeSpotify{catalog: []spotify.Track{{ID: "sp-song", Title: "Song", Artists: []string{"Artist"}}}}
	svc := loves.NewService(store, lbz, spot)

	// Whichever background push runs first, both send the state they find.
	for range 20 {
		require.NoError(t, svc.Love(ctx, 1, ids[0]))
		require.NoError(t, svc.Unlove(ctx, 1, ids[0]))
	}
	svc.Wait()
	saved, _ := spot.SavedTracks(ctx)
	assert.Empty(t, saved)
	got, _ := lbz.Loves(ctx)
	assert.Empty(t, got)
	assert.Empty(t, lovedIDs(t, store))
}

func TestSyncSpotifyKeepsKoitoUnloves(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "Song", "Liked Again")
	liked := time.Now().Add(-time.Hour)
	spot := &fakeSpotify{
		forbidden: true,
		saved: []spotify.SavedTrack{
			{AddedAt: liked, ID: "sp-song", Title: "Song", Artists: []string{"Artist"}},
			{AddedAt: liked, ID: "sp-again", Title: "Liked Again", Artists: []string{"Artist"}},
		},
	}
	svc := loves.NewService(store, nil, spot)
	_, err := svc.SyncSpotify(ctx)
	require.NoError(t, err)
	require.Len(t, lovedIDs(t, store), 2)

	// Without user-library-modify the songs can't be removed, but the sync
	// doesn't love them again.
	require.NoError(t, svc.Unlove(ctx, 1, ids[0]))
	require.NoError(t, svc.Unlove(ctx, 1, ids[1]))
	svc.Wait()
	// Liked again on Spotify after the unlove: that one is loved again.
	spot.saved[1].AddedAt = time.Now().Add(time.Minute)
	res, err := svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Loved)
	assert.Equal(t, map[int32]string{ids[1]: loves.SourceSpotify}, lovedIDs(t, store))

	// With the scope, a later sync removes the song unloved in Koito.
	spot.forbidden = false
	svc = loves.NewService(store, nil, spot)
	res, err = svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Removed)
	assert.Zero(t, res.Loved)
	assert.Equal(t, []string{"-sp-song"}, spot.changeList())
	assert.Equal(t, map[int32]string{ids[1]: loves.SourceSpotify}, lovedIDs(t, store))
}

func TestSpotifyLoveRetriedAfterFailure(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "Song")
	spot := &fakeSpotify{
		failSaves: 1,
		catalog:   []spotify.Track{{ID: "sp-song", Title: "Song", Artists: []string{"Artist"}}},
		saved:     []spotify.SavedTrack{{ID: "sp-x", Title: "Something Else", Artists: []string{"Nobody"}}},
	}
	svc := loves.NewService(store, nil, spot)
	require.NoError(t, svc.Love(ctx, 1, ids[0]))
	svc.Wait()
	assert.Empty(t, spot.changeList())

	res, err := svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Added)
	assert.Equal(t, []string{"+sp-song"}, spot.changeList())
	assert.Equal(t, loves.SourceSpotify, lovedIDs(t, store)[ids[0]])
}

func TestSpotifyLoveStaysOnItsVersion(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "Song", "Song - 2011 Remaster")
	// The remaster is played more, so it would win a plain match.
	require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{TrackID: ids[1], Time: time.Unix(1700001000, 0), UserID: 1}))
	spot := &fakeSpotify{catalog: []spotify.Track{{ID: "sp-rem", Title: "Song - 2011 Remaster", Artists: []string{"Artist"}}}}
	svc := loves.NewService(store, nil, spot)

	require.NoError(t, svc.Love(ctx, 1, ids[0]))
	svc.Wait()
	assert.Equal(t, []string{"+sp-rem"}, spot.changeList())

	res, err := svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Zero(t, res.Loved)
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceSpotify}, lovedIDs(t, store))

	// Unliking it on Spotify unloves the version that was loved.
	spot.saved = []spotify.SavedTrack{{ID: "sp-x", Title: "Something Else", Artists: []string{"Nobody"}}}
	res, err = svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Unloved)
	assert.Empty(t, lovedIDs(t, store))
}

func TestSpotifySearchRefusalKeepsWrites(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "One", "Two")
	spot := &fakeSpotify{
		searchForbidden: true,
		catalog:         []spotify.Track{{ID: "sp-1", Title: "One", Artists: []string{"Artist"}}},
		saved:           []spotify.SavedTrack{{ID: "sp-2", Title: "Two", Artists: []string{"Artist"}}},
	}
	svc := loves.NewService(store, nil, spot)

	// A refused search isn't a missing scope: unloving still removes the song.
	require.NoError(t, svc.Love(ctx, 1, ids[0]))
	svc.Wait()
	require.NoError(t, store.LoveTrack(ctx, 1, ids[1], time.Now(), loves.SourceWeb))
	require.NoError(t, svc.Unlove(ctx, 1, ids[1]))
	svc.Wait()
	assert.Equal(t, []string{"-sp-2"}, spot.changeList())
}

func TestOnlySyncUserLovesSync(t *testing.T) {
	ctx := context.Background()
	store, ids := newStore(t, "Mine", "Theirs")
	require.NoError(t, store.Exec(`INSERT INTO users (username, password) VALUES ('other', 0x123)`))
	lbz := &fakeLBZ{lookups: map[string]string{
		"Artist|Mine":   "88888888-8888-8888-8888-888888888888",
		"Artist|Theirs": "99999999-9999-9999-9999-999999999999",
	}}
	spot := &fakeSpotify{
		catalog: []spotify.Track{{ID: "sp-theirs", Title: "Theirs", Artists: []string{"Artist"}}},
		saved:   []spotify.SavedTrack{{AddedAt: time.Now().Add(-time.Hour), ID: "sp-mine", Title: "Mine", Artists: []string{"Artist"}}},
	}
	svc := loves.NewService(store, lbz, spot)

	// Another user's love isn't sent anywhere.
	require.NoError(t, svc.Love(ctx, 2, ids[1]))
	svc.Wait()
	assert.Empty(t, lbz.sentList())
	assert.Empty(t, spot.changeList())

	// The sync loves for the sync user only, even when another user loved
	// the track, and doesn't push the other user's love.
	require.NoError(t, store.LoveTrack(ctx, 2, ids[0], time.Now(), loves.SourceWeb))
	res, err := svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Loved)
	assert.Zero(t, res.Added)
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceSpotify}, lovedIDs(t, store))
	assert.Equal(t, []string{"+88888888-8888-8888-8888-888888888888"}, lbz.sentList())

	// Unliking it on Spotify unloves it for the sync user, not the other one.
	spot.saved = []spotify.SavedTrack{{ID: "sp-x", Title: "Something Else", Artists: []string{"Nobody"}}}
	res, err = svc.SyncSpotify(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Unloved)
	assert.Empty(t, lovedIDs(t, store))
	other, err := store.GetLovedTracksForSync(ctx, 2)
	require.NoError(t, err)
	assert.Len(t, other, 2)
}
