package loves_test

import (
	"context"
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

type fakeSpotify struct{ saved []spotify.SavedTrack }

func (f *fakeSpotify) SavedTracks(context.Context) ([]spotify.SavedTrack, error) {
	return f.saved, nil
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
	items, err := store.GetLovedTracksForSync(context.Background())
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
