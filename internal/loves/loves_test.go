package loves_test

import (
	"cmp"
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
	mu              sync.Mutex
	saved           []spotify.SavedTrack
	catalog         []spotify.Track // search results, for any query by one of their artists
	forbidden       bool            // refuse changes, like a token without user-library-modify
	failSaves       int             // fail this many saves, like a network error
	searchForbidden bool            // refuse searches with a 403
	searches        int
	changes         []string // "+id" or "-id,id"

	savedAlbums  []spotify.SavedAlbum
	albumCatalog []spotify.Album // album search results, for any query by one of their artists
	albumChanges []string        // "+id" or "-id,id"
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

func (f *fakeSpotify) SavedAlbums(context.Context) ([]spotify.SavedAlbum, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]spotify.SavedAlbum{}, f.savedAlbums...), nil
}

func (f *fakeSpotify) SearchAlbums(_ context.Context, artist, _ string) ([]spotify.Album, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches++
	if f.searchForbidden {
		return nil, fmt.Errorf("%w: GET /search", spotify.ErrForbidden)
	}
	var out []spotify.Album
	for _, a := range f.albumCatalog {
		if slices.ContainsFunc(a.Artists, func(s string) bool { return strings.EqualFold(s, artist) }) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeSpotify) SaveAlbums(_ context.Context, ids ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.forbidden {
		return fmt.Errorf("%w: PUT /me/library", spotify.ErrNoModifyScope)
	}
	if f.failSaves > 0 {
		f.failSaves--
		return errors.New("PUT /me/library: 502 Bad Gateway")
	}
	f.albumChanges = append(f.albumChanges, "+"+strings.Join(ids, ","))
	for _, id := range ids {
		for _, a := range f.albumCatalog {
			if a.ID == id {
				f.savedAlbums = append([]spotify.SavedAlbum{{AddedAt: time.Now(), Album: a}}, f.savedAlbums...)
			}
		}
	}
	return nil
}

func (f *fakeSpotify) RemoveAlbums(_ context.Context, ids ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.forbidden {
		return fmt.Errorf("%w: DELETE /me/library", spotify.ErrNoModifyScope)
	}
	f.albumChanges = append(f.albumChanges, "-"+strings.Join(ids, ","))
	f.savedAlbums = slices.DeleteFunc(f.savedAlbums, func(sa spotify.SavedAlbum) bool { return slices.Contains(ids, sa.ID) })
	return nil
}

func (f *fakeSpotify) albumChangeList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.albumChanges...)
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

// Album loves and Spotify Saved Albums.

func TestStripEdition(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Abbey Road", "Abbey Road"},
		{"Abbey Road (Super Deluxe Edition)", "Abbey Road"},
		{"Abbey Road (Remastered)", "Abbey Road"},
		{"Blue - 2021 Remaster", "Blue"},
		{"Rumours (Remastered) [Expanded Edition]", "Rumours"},
		{"OK Computer OKNOTOK 1997 2017", "OK Computer OKNOTOK 1997 2017"},
		{"Nevermind (30th Anniversary Edition)", "Nevermind"},
		{"Good Kid, M.A.A.D City [Explicit]", "Good Kid, M.A.A.D City"},
		{"Good Kid, M.A.A.D City (Clean)", "Good Kid, M.A.A.D City (Clean)"},
		{"Foo - Special", "Foo - Special"},
		{"Purple Rain – Deluxe Expanded", "Purple Rain"},
		// Not edition notes.
		{"Red (Taylor's Version)", "Red (Taylor's Version)"},
		{"Live at Leeds (Live)", "Live at Leeds (Live)"},
		{"Greatest Hits (Vol. 2)", "Greatest Hits (Vol. 2)"},
		{"Kid A - Mnesia", "Kid A - Mnesia"},
		// A title that is only a note stays.
		{"(Deluxe)", "(Deluxe)"},
	} {
		assert.Equal(t, tc.want, loves.StripEdition(tc.in), tc.in)
	}
}

func TestMatchAlbum(t *testing.T) {
	koito := func(id int32, title string, listens int64, artists ...string) db.AlbumForSync {
		if len(artists) == 0 {
			artists = []string{"Artist"}
		}
		return db.AlbumForSync{AlbumID: id, Title: title, Listens: listens, Artists: artists}
	}
	saved := func(title string, artists ...string) spotify.Album {
		if len(artists) == 0 {
			artists = []string{"Artist"}
		}
		return spotify.Album{ID: "sp", Title: title, Artists: artists}
	}
	for _, tc := range []struct {
		name   string
		saved  spotify.Album
		albums []db.AlbumForSync
		want   int32 // 0: no match
	}{
		{"exact title", saved("Album"), []db.AlbumForSync{koito(1, "Album", 3)}, 1},
		{"edition stripped", saved("Album (Deluxe Edition)"), []db.AlbumForSync{koito(1, "Album", 3)}, 1},
		{"Koito has the edition", saved("Album"), []db.AlbumForSync{koito(1, "Album - 2011 Remaster", 3)}, 1},
		{"exact title beats more plays", saved("Album (Deluxe)"),
			[]db.AlbumForSync{koito(1, "Album", 50), koito(2, "Album (Deluxe)", 2)}, 2},
		{"most played when none is exact", saved("Album [Explicit]"),
			[]db.AlbumForSync{koito(1, "Album", 5), koito(2, "Album (Remastered)", 9), koito(3, "Album (Reissue)", 1)}, 2},
		{"tie goes to the lower ID", saved("Album (Deluxe)"),
			[]db.AlbumForSync{koito(4, "Album", 5), koito(2, "Album (Remastered)", 5)}, 2},
		{"case and punctuation", saved("ALBUM!"), []db.AlbumForSync{koito(1, "album", 1)}, 1},
		{"leading The", saved("Album", "The Artist"), []db.AlbumForSync{koito(1, "Album", 1)}, 1},
		{"second credited artist", saved("Album", "Guest", "Artist"), []db.AlbumForSync{koito(1, "Album", 1)}, 1},
		{"Koito's other name for the artist", saved("Album", "Artiste"), []db.AlbumForSync{koito(1, "Album", 1, "Artist", "Artiste")}, 1},
		{"other artist", saved("Album", "Someone Else"), []db.AlbumForSync{koito(1, "Album", 1)}, 0},
		{"different album", saved("Album II"), []db.AlbumForSync{koito(1, "Album", 1)}, 0},
		{"not an edition", saved("Album (Live)"), []db.AlbumForSync{koito(1, "Album", 1)}, 0},
		{"never played", saved("Album"), []db.AlbumForSync{koito(1, "Album", 0)}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := loves.MatchAlbum(tc.saved, tc.albums)
			if tc.want == 0 {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, tc.want, got.AlbumID)
		})
	}
}

func TestPickSpotifyAlbum(t *testing.T) {
	sp := func(id, title string, tracks int, artists ...string) spotify.Album {
		if len(artists) == 0 {
			artists = []string{"Artist"}
		}
		return spotify.Album{ID: id, Title: title, TotalTracks: tracks, Artists: artists}
	}
	for _, tc := range []struct {
		name    string
		koito   string
		results []spotify.Album
		want    string // "": none
	}{
		{"exact title", "Album", []spotify.Album{sp("dlx", "Album (Deluxe)", 20), sp("std", "Album", 10)}, "std"},
		{"exact edition", "Album (Deluxe)", []spotify.Album{sp("std", "Album", 10), sp("dlx", "Album (Deluxe)", 20)}, "dlx"},
		{"standard edition over deluxe and remaster", "Album [Explicit]",
			[]spotify.Album{sp("rem", "Album (Remastered)", 12), sp("dlx", "Album (Deluxe)", 20), sp("std", "Album", 10)}, "std"},
		{"most tracks among standard editions", "Album (Expanded)",
			[]spotify.Album{sp("a", "Album", 10), sp("b", "Album", 11)}, "b"},
		{"most tracks among other editions", "Album",
			[]spotify.Album{sp("rem", "Album (Remastered)", 12), sp("dlx", "Album (Deluxe)", 20)}, "dlx"},
		{"Spotify's order on a tie", "Album", []spotify.Album{sp("a", "Album", 10), sp("b", "Album", 10)}, "a"},
		{"other artist", "Album", []spotify.Album{sp("x", "Album", 10, "Someone Else")}, ""},
		{"not an edition", "Album", []spotify.Album{sp("live", "Album (Live)", 10)}, ""},
		{"no ID", "Album", []spotify.Album{sp("", "Album", 10)}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := loves.PickSpotifyAlbum(db.AlbumForSync{Title: tc.koito, Artists: []string{"Artist"}}, tc.results)
			if tc.want == "" {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, tc.want, got.ID)
		})
	}
}

type testAlbum struct {
	title  string
	plays  int
	artist string // "Artist" if empty
}

// newAlbumStore returns a database with a user and the given albums, each
// with one track played plays times. It returns their IDs in order.
func newAlbumStore(t *testing.T, albums ...testAlbum) (*sqlite.Sqlite, []int32) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	require.NoError(t, store.Exec(`INSERT INTO users (username, password) VALUES ('test', 0x123)`))
	artists := map[string]int32{}
	var ids []int32
	at := int64(1700000000)
	for _, a := range albums {
		name := cmp.Or(a.artist, "Artist")
		if artists[name] == 0 {
			artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: name, Aliases: []string{name}})
			require.NoError(t, err)
			artists[name] = artist.ID
		}
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: a.title, ArtistIDs: []int32{artists[name]}})
		require.NoError(t, err)
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Track of " + a.title, AlbumID: album.ID, ArtistIDs: []int32{artists[name]}})
		require.NoError(t, err)
		for range a.plays {
			at++
			require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{TrackID: track.ID, Time: time.Unix(at, 0), UserID: 1}))
		}
		ids = append(ids, album.ID)
	}
	return store, ids
}

// lovedAlbums returns the user's album loves and their sources.
func lovedAlbums(t *testing.T, store *sqlite.Sqlite, userID int32) map[int32]string {
	t.Helper()
	items, err := store.GetAlbumsForSync(context.Background(), userID)
	require.NoError(t, err)
	out := map[int32]string{}
	for _, it := range items {
		if it.Loved {
			out[it.AlbumID] = it.Source
		}
	}
	return out
}

func savedAlbum(id, title string, at time.Time, artists ...string) spotify.SavedAlbum {
	if len(artists) == 0 {
		artists = []string{"Artist"}
	}
	return spotify.SavedAlbum{AddedAt: at, Album: spotify.Album{ID: id, Title: title, Artists: artists, TotalTracks: 10}}
}

func TestSyncSpotifyAlbums(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t,
		testAlbum{title: "Deluxe On Spotify", plays: 1},
		testAlbum{title: "Two Editions", plays: 9},
		testAlbum{title: "Two Editions (Remastered)", plays: 2},
		testAlbum{title: "Loved In Koito", plays: 1},
		testAlbum{title: "Removed Later", plays: 1},
		testAlbum{title: "Collab", plays: 1, artist: "Guest"},
		testAlbum{title: "Not Saved", plays: 1},
	)
	saved := time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)
	require.NoError(t, store.LoveAlbum(ctx, 1, ids[3], time.Unix(1600000000, 0), loves.SourceWeb))
	spot := &fakeSpotify{savedAlbums: []spotify.SavedAlbum{
		savedAlbum("sp-dlx", "Deluxe On Spotify (Deluxe Edition)", saved),
		// The exact title wins over the more-played edition.
		savedAlbum("sp-rem", "Two Editions (Remastered)", saved),
		savedAlbum("sp-loved", "Loved In Koito", saved),
		savedAlbum("sp-removed", "Removed Later", saved),
		savedAlbum("sp-collab", "Collab", saved, "Artist", "Guest"),
		savedAlbum("sp-new", "Never Played", saved),
	}}
	svc := loves.NewService(store, nil, spot)

	res, err := svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, loves.SpotifyAlbumResult{Saved: 6, Matched: 5, NotFound: 1, Loved: 4}, *res)
	assert.Equal(t, map[int32]string{
		ids[0]: loves.SourceSpotify, ids[2]: loves.SourceSpotify, ids[3]: loves.SourceWeb,
		ids[4]: loves.SourceSpotify, ids[5]: loves.SourceSpotify,
	}, lovedAlbums(t, store, 1))
	album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: ids[0]})
	require.NoError(t, err)
	assert.Equal(t, saved.Unix(), album.LovedAt)
	// Never-played albums aren't created.
	all, err := store.GetAlbumsForSync(ctx, 1)
	require.NoError(t, err)
	assert.Len(t, all, 7)
	// The love made in Koito was already saved, so nothing was added.
	assert.Empty(t, spot.albumChangeList())

	// Removing albums on Spotify removes Spotify's loves only.
	spot.savedAlbums = spot.savedAlbums[:1]
	res, err = svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, res.Unloved)
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceSpotify, ids[3]: loves.SourceWeb}, lovedAlbums(t, store, 1))

	// An empty Saved Albums list is treated as an error, not as removing all.
	spot.savedAlbums = nil
	res, err = svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Zero(t, res.Unloved)
	assert.Len(t, lovedAlbums(t, store, 1), 2)
}

func TestLoveAndUnloveAlbumPushToSpotify(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t, testAlbum{title: "Album", plays: 1}, testAlbum{title: "Saved Twice", plays: 1})
	spot := &fakeSpotify{
		albumCatalog: []spotify.Album{
			{ID: "sp-dlx", Title: "Album (Deluxe)", Artists: []string{"Artist"}, TotalTracks: 20},
			{ID: "sp-live", Title: "Album (Live)", Artists: []string{"Artist"}, TotalTracks: 12},
			{ID: "sp-std", Title: "Album", Artists: []string{"Artist"}, TotalTracks: 10},
		},
		savedAlbums: []spotify.SavedAlbum{
			savedAlbum("sp-twice-1", "Saved Twice", time.Now()),
			savedAlbum("sp-other", "Saved Twice", time.Now(), "Someone Else"),
			savedAlbum("sp-twice-2", "Saved Twice (2011 Remaster)", time.Now(), "Guest", "Artist"),
		},
	}
	svc := loves.NewService(store, nil, spot)

	// A heart in Koito saves the standard edition, and the love is then
	// Spotify's, so removing the album there unloves it.
	require.NoError(t, svc.LoveAlbum(ctx, 1, ids[0]))
	waitFor(t, func() bool { return lovedAlbums(t, store, 1)[ids[0]] == loves.SourceSpotify })
	assert.Equal(t, []string{"+sp-std"}, spot.albumChangeList())

	// Unloving in Koito removes it from Saved Albums.
	require.NoError(t, svc.UnloveAlbum(ctx, 1, ids[0]))
	waitFor(t, func() bool { return len(spot.albumChangeList()) == 2 })
	assert.Equal(t, "-sp-std", spot.albumChangeList()[1])

	// Whatever the love's source, unloving removes every edition saved by
	// one of the album's artists.
	require.NoError(t, store.LoveAlbum(ctx, 1, ids[1], time.Now(), loves.SourceWeb))
	require.NoError(t, svc.UnloveAlbum(ctx, 1, ids[1]))
	waitFor(t, func() bool { return len(spot.albumChangeList()) == 3 })
	assert.Equal(t, "-sp-twice-1,sp-twice-2", spot.albumChangeList()[2])
	saved, _ := spot.SavedAlbums(ctx)
	require.Len(t, saved, 1)
	assert.Equal(t, "sp-other", saved[0].ID)
	// Album pushes don't touch Liked Songs.
	assert.Empty(t, spot.changeList())
}

func TestUnloveAlbumKeepsEditionOfAnotherLove(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t, testAlbum{title: "Album", plays: 1}, testAlbum{title: "Album (Deluxe)", plays: 1})
	spot := &fakeSpotify{savedAlbums: []spotify.SavedAlbum{savedAlbum("sp-std", "Album", time.Now())}}
	svc := loves.NewService(store, nil, spot)
	require.NoError(t, store.LoveAlbum(ctx, 1, ids[0], time.Now(), loves.SourceSpotify))
	require.NoError(t, store.LoveAlbum(ctx, 1, ids[1], time.Now(), loves.SourceWeb))

	// The saved edition still stands for the other love.
	require.NoError(t, svc.UnloveAlbum(ctx, 1, ids[1]))
	svc.Wait()
	assert.Empty(t, spot.albumChangeList())
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceSpotify}, lovedAlbums(t, store, 1))
}

func TestSyncSpotifyAlbumsAddsKoitoLoves(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t, testAlbum{title: "Catch Up", plays: 1}, testAlbum{title: "Not On Spotify", plays: 1})
	for _, id := range ids {
		require.NoError(t, store.LoveAlbum(ctx, 1, id, time.Unix(1700000000, 0), loves.SourceWeb))
	}
	spot := &fakeSpotify{
		albumCatalog: []spotify.Album{{ID: "sp-catch", Title: "Catch Up", Artists: []string{"Artist"}}},
		savedAlbums:  []spotify.SavedAlbum{savedAlbum("sp-x", "Something Else", time.Now(), "Nobody")},
	}
	svc := loves.NewService(store, nil, spot)

	res, err := svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Added)
	assert.Equal(t, []string{"+sp-catch"}, spot.albumChangeList())
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceSpotify, ids[1]: loves.SourceWeb}, lovedAlbums(t, store, 1))

	// Nothing is retried in the same run of Koito.
	searches := spot.searches
	res, err = svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Zero(t, res.Added)
	assert.Equal(t, searches, spot.searches)
	assert.Len(t, spot.albumChangeList(), 1)
}

func TestQuickAlbumLoveAndUnloveEndUnloved(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t, testAlbum{title: "Album", plays: 1})
	spot := &fakeSpotify{albumCatalog: []spotify.Album{{ID: "sp-album", Title: "Album", Artists: []string{"Artist"}}}}
	svc := loves.NewService(store, nil, spot)

	// Whichever background push runs first, each sends the state it finds.
	for range 20 {
		require.NoError(t, svc.LoveAlbum(ctx, 1, ids[0]))
		require.NoError(t, svc.UnloveAlbum(ctx, 1, ids[0]))
	}
	svc.Wait()
	saved, _ := spot.SavedAlbums(ctx)
	assert.Empty(t, saved)
	assert.Empty(t, lovedAlbums(t, store, 1))
}

func TestSyncSpotifyAlbumsKeepsKoitoUnloves(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t, testAlbum{title: "Album", plays: 1}, testAlbum{title: "Saved Again", plays: 1})
	before := time.Now().Add(-time.Hour)
	spot := &fakeSpotify{
		forbidden: true,
		savedAlbums: []spotify.SavedAlbum{
			savedAlbum("sp-album", "Album (Deluxe)", before),
			savedAlbum("sp-again", "Saved Again", before),
		},
	}
	svc := loves.NewService(store, nil, spot)
	_, err := svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	require.Len(t, lovedAlbums(t, store, 1), 2)

	// Without user-library-modify the albums can't be removed, but the sync
	// doesn't love them again.
	require.NoError(t, svc.UnloveAlbum(ctx, 1, ids[0]))
	require.NoError(t, svc.UnloveAlbum(ctx, 1, ids[1]))
	svc.Wait()
	// Saved again on Spotify after the unlove: that one is loved again.
	spot.savedAlbums[1].AddedAt = time.Now().Add(time.Minute)
	res, err := svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Loved)
	assert.Equal(t, map[int32]string{ids[1]: loves.SourceSpotify}, lovedAlbums(t, store, 1))

	// With the scope, a later sync removes the album unloved in Koito.
	spot.forbidden = false
	svc = loves.NewService(store, nil, spot)
	res, err = svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Removed)
	assert.Zero(t, res.Loved)
	assert.Equal(t, []string{"-sp-album"}, spot.albumChangeList())
	assert.Equal(t, map[int32]string{ids[1]: loves.SourceSpotify}, lovedAlbums(t, store, 1))
}

func TestSpotifyAlbumWithoutModifyScope(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t, testAlbum{title: "One", plays: 1}, testAlbum{title: "Two", plays: 1})
	for _, id := range ids {
		require.NoError(t, store.LoveAlbum(ctx, 1, id, time.Unix(1700000000, 0), loves.SourceWeb))
	}
	spot := &fakeSpotify{
		forbidden: true,
		albumCatalog: []spotify.Album{
			{ID: "sp-1", Title: "One", Artists: []string{"Artist"}},
			{ID: "sp-2", Title: "Two", Artists: []string{"Artist"}},
		},
		savedAlbums: []spotify.SavedAlbum{savedAlbum("sp-x", "Something Else", time.Now(), "Nobody")},
		saved:       []spotify.SavedTrack{{ID: "sp-x", Title: "Something Else", Artists: []string{"Nobody"}}},
	}
	svc := loves.NewService(store, nil, spot)

	// The first refusal stops every Spotify write, track loves included.
	_, err := svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, spot.searches)
	_, err = svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, spot.searches)
	assert.Empty(t, spot.albumChangeList())
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceWeb, ids[1]: loves.SourceWeb}, lovedAlbums(t, store, 1))
}

func TestSpotifyAlbumLoveRetriedAfterFailure(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t, testAlbum{title: "Album", plays: 1})
	spot := &fakeSpotify{
		failSaves:    1,
		albumCatalog: []spotify.Album{{ID: "sp-album", Title: "Album", Artists: []string{"Artist"}}},
		savedAlbums:  []spotify.SavedAlbum{savedAlbum("sp-x", "Something Else", time.Now(), "Nobody")},
	}
	svc := loves.NewService(store, nil, spot)
	require.NoError(t, svc.LoveAlbum(ctx, 1, ids[0]))
	svc.Wait()
	assert.Empty(t, spot.albumChangeList())

	res, err := svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Added)
	assert.Equal(t, []string{"+sp-album"}, spot.albumChangeList())
	assert.Equal(t, loves.SourceSpotify, lovedAlbums(t, store, 1)[ids[0]])
}

func TestSpotifyAlbumLoveStaysOnItsEdition(t *testing.T) {
	ctx := context.Background()
	// The deluxe edition is played more, so it would win a plain match.
	store, ids := newAlbumStore(t, testAlbum{title: "Album", plays: 1}, testAlbum{title: "Album (Deluxe Edition)", plays: 5})
	spot := &fakeSpotify{albumCatalog: []spotify.Album{
		{ID: "sp-dlx", Title: "Album (Deluxe Edition)", Artists: []string{"Artist"}, TotalTracks: 18},
	}}
	svc := loves.NewService(store, nil, spot)

	require.NoError(t, svc.LoveAlbum(ctx, 1, ids[0]))
	svc.Wait()
	assert.Equal(t, []string{"+sp-dlx"}, spot.albumChangeList())

	res, err := svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Zero(t, res.Loved)
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceSpotify}, lovedAlbums(t, store, 1))

	// Removing it on Spotify unloves the edition that was loved.
	spot.savedAlbums = []spotify.SavedAlbum{savedAlbum("sp-x", "Something Else", time.Now(), "Nobody")}
	res, err = svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Unloved)
	assert.Empty(t, lovedAlbums(t, store, 1))
}

func TestSpotifyAlbumSearchRefusalKeepsWrites(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t, testAlbum{title: "One", plays: 1}, testAlbum{title: "Two", plays: 1})
	spot := &fakeSpotify{
		searchForbidden: true,
		albumCatalog:    []spotify.Album{{ID: "sp-1", Title: "One", Artists: []string{"Artist"}}},
		savedAlbums:     []spotify.SavedAlbum{savedAlbum("sp-2", "Two", time.Now())},
	}
	svc := loves.NewService(store, nil, spot)

	// A refused search isn't a missing scope: unloving still removes the album.
	require.NoError(t, svc.LoveAlbum(ctx, 1, ids[0]))
	svc.Wait()
	require.NoError(t, store.LoveAlbum(ctx, 1, ids[1], time.Now(), loves.SourceWeb))
	require.NoError(t, svc.UnloveAlbum(ctx, 1, ids[1]))
	svc.Wait()
	assert.Equal(t, []string{"-sp-2"}, spot.albumChangeList())
}

func TestOnlySyncUserAlbumLovesSync(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t, testAlbum{title: "Mine", plays: 1}, testAlbum{title: "Theirs", plays: 1})
	require.NoError(t, store.Exec(`INSERT INTO users (username, password) VALUES ('other', 0x123)`))
	spot := &fakeSpotify{
		albumCatalog: []spotify.Album{{ID: "sp-theirs", Title: "Theirs", Artists: []string{"Artist"}}},
		savedAlbums:  []spotify.SavedAlbum{savedAlbum("sp-mine", "Mine", time.Now().Add(-time.Hour))},
	}
	svc := loves.NewService(store, nil, spot)

	// Another user's love isn't sent anywhere, and their unlove doesn't
	// stop the sync user's love.
	require.NoError(t, svc.LoveAlbum(ctx, 2, ids[1]))
	require.NoError(t, svc.UnloveAlbum(ctx, 2, ids[0]))
	svc.Wait()
	assert.Empty(t, spot.albumChangeList())

	// The sync loves for the sync user only, even when another user loved
	// the album, and doesn't push the other user's love.
	require.NoError(t, store.LoveAlbum(ctx, 2, ids[0], time.Now(), loves.SourceWeb))
	res, err := svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Loved)
	assert.Zero(t, res.Added)
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceSpotify}, lovedAlbums(t, store, 1))

	// Removing it on Spotify unloves it for the sync user, not the other one.
	spot.savedAlbums = []spotify.SavedAlbum{savedAlbum("sp-x", "Something Else", time.Now(), "Nobody")}
	res, err = svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Unloved)
	assert.Empty(t, lovedAlbums(t, store, 1))
	assert.Equal(t, map[int32]string{ids[0]: loves.SourceWeb, ids[1]: loves.SourceWeb}, lovedAlbums(t, store, 2))
	unloved, err := store.GetUnlovedAlbums(ctx, 1)
	require.NoError(t, err)
	assert.Empty(t, unloved)
}

func TestAlbumMergeKeepsUnloves(t *testing.T) {
	ctx := context.Background()
	store, ids := newAlbumStore(t, testAlbum{title: "Album", plays: 3}, testAlbum{title: "Album (Remastered)", plays: 1})
	early, late := time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour)
	require.NoError(t, store.MarkAlbumUnloved(ctx, 1, ids[0], early))
	require.NoError(t, store.MarkAlbumUnloved(ctx, 1, ids[1], late))

	// Merging moves the unlove to the kept album with the later time.
	require.NoError(t, store.MergeAlbums(ctx, ids[1], ids[0], false))
	unloved, err := store.GetUnlovedAlbums(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, map[int32]time.Time{ids[0]: time.Unix(late.Unix(), 0)}, unloved)

	// So an edition saved between the two unloves isn't loved again, and is
	// removed from Saved Albums.
	spot := &fakeSpotify{savedAlbums: []spotify.SavedAlbum{
		savedAlbum("sp-rem", "Album (Remastered)", early.Add(30*time.Minute)),
	}}
	svc := loves.NewService(store, nil, spot)
	res, err := svc.SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Zero(t, res.Loved)
	assert.Equal(t, 1, res.Removed)
	assert.Equal(t, []string{"-sp-rem"}, spot.albumChangeList())

	// A love moves with a merge too, and the sync keeps it.
	store2, ids2 := newAlbumStore(t, testAlbum{title: "Album", plays: 3}, testAlbum{title: "Album (Deluxe)", plays: 1})
	require.NoError(t, store2.LoveAlbum(ctx, 1, ids2[1], time.Unix(1700000000, 0), loves.SourceSpotify))
	require.NoError(t, store2.MergeAlbums(ctx, ids2[1], ids2[0], false))
	spot2 := &fakeSpotify{savedAlbums: []spotify.SavedAlbum{savedAlbum("sp-dlx", "Album (Deluxe)", time.Unix(1700000000, 0))}}
	res, err = loves.NewService(store2, nil, spot2).SyncSpotifyAlbums(ctx)
	require.NoError(t, err)
	assert.Zero(t, res.Loved)
	assert.Zero(t, res.Unloved)
	assert.Equal(t, map[int32]string{ids2[0]: loves.SourceSpotify}, lovedAlbums(t, store2, 1))
}
