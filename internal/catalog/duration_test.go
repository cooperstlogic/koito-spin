package catalog_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gabehf/koito/internal/catalog"
	"github.com/gabehf/koito/internal/deezer"
	"github.com/gabehf/koito/internal/discogs"
	"github.com/gabehf/koito/internal/mbz"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackfillDuration(t *testing.T) {
	store := newTestDB()

	setupTestDataWithMbzIDs(store, t)

	ctx := context.Background()
	mbzc := &mbz.MbzMockCaller{
		Artists:  mbzArtistData,
		Releases: mbzReleaseData,
		Tracks:   mbzTrackData,
	}

	var err error

	err = catalog.BackfillTrackDurationsFromMusicBrainz(context.Background(), store, &mbz.MbzErrorCaller{})
	assert.NoError(t, err)

	err = catalog.BackfillTrackDurationsFromMusicBrainz(ctx, store, mbzc)
	assert.NoError(t, err)

	count, err := store.Count(`
		SELECT COUNT(*) FROM tracks_with_title WHERE title = $1 AND duration > 0
		`, "Tokyo Calling")
	require.NoError(t, err)
	assert.Equal(t, 1, count, "track was not updated with duration")
}

// Answers 503 for the first `failures` calls, then defers to the mock.
type flakyMbzCaller struct {
	*mbz.MbzMockCaller
	failures int
	calls    int
}

func (f *flakyMbzCaller) GetTrack(ctx context.Context, id uuid.UUID) (*mbz.MusicBrainzTrack, error) {
	f.calls++
	if f.calls <= f.failures {
		return nil, &mbz.StatusError{Code: http.StatusServiceUnavailable, Status: "503 Service Unavailable"}
	}
	return f.MbzMockCaller.GetTrack(ctx, id)
}

func TestBackfillDurationRetriesUnavailable(t *testing.T) {
	store := newTestDB()
	setupTestDataWithMbzIDs(store, t)

	mbzc := &flakyMbzCaller{
		MbzMockCaller: &mbz.MbzMockCaller{
			Artists:  mbzArtistData,
			Releases: mbzReleaseData,
			Tracks:   mbzTrackData,
		},
		failures: 1,
	}

	err := catalog.BackfillTrackDurationsFromMusicBrainz(context.Background(), store, mbzc)
	require.NoError(t, err)

	count, err := store.Count(`
		SELECT COUNT(*) FROM tracks_with_title WHERE title = $1 AND duration > 0
		`, "Tokyo Calling")
	require.NoError(t, err)
	assert.Equal(t, 1, count, "track was not updated after a 503")
}

type fakeLengthFinder struct {
	lengths map[string]int32 // key: first artist + "|" + title
	asked   []string
}

func (f *fakeLengthFinder) FindTrackLength(ctx context.Context, artists []string, title string) (int32, error) {
	key := strings.Join(artists, ",") + "|" + title
	f.asked = append(f.asked, key)
	if secs, ok := f.lengths[key]; ok {
		return secs, nil
	}
	return 0, deezer.ErrNotFound
}

func TestBackfillDurationFromDeezer(t *testing.T) {
	store := newTestDB()
	setupTestDataSansMbzIDs(store, t)
	// A second track without an ID that Deezer doesn't know, and one with an ID.
	require.NoError(t, store.Exec(`INSERT INTO tracks (release_id, musicbrainz_id) VALUES (1, NULL)`))
	require.NoError(t, store.Exec(`INSERT INTO track_aliases (track_id, alias, source, is_primary) VALUES (2, 'Unknown Song', 'Testing', true)`))
	require.NoError(t, store.Exec(`INSERT INTO artist_tracks (artist_id, track_id) VALUES (1, 2)`))
	require.NoError(t, store.Exec(`INSERT INTO tracks (release_id, musicbrainz_id) VALUES (1, '00000000-0000-0000-0000-000000009999')`))
	require.NoError(t, store.Exec(`INSERT INTO track_aliases (track_id, alias, source, is_primary) VALUES (3, 'Has An ID', 'Testing', true)`))
	require.NoError(t, store.Exec(`INSERT INTO artist_tracks (artist_id, track_id) VALUES (1, 3)`))

	finder := &fakeLengthFinder{lengths: map[string]int32{
		"ATARASHII GAKKO!|Tokyo Calling": 214,
		"ATARASHII GAKKO!|Has An ID":     190,
	}}

	err := catalog.BackfillTrackDurationsFromDeezer(context.Background(), store, finder, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"ATARASHII GAKKO!|Tokyo Calling", "ATARASHII GAKKO!|Unknown Song"}, finder.asked)

	count, err := store.Count(`SELECT COUNT(*) FROM tracks_with_title WHERE title = $1 AND duration = 214`, "Tokyo Calling")
	require.NoError(t, err)
	assert.Equal(t, 1, count, "track without MBID was not filled")
	count, err = store.Count(`SELECT COUNT(*) FROM tracks WHERE duration > 0`)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "only the matched track should be filled")

	finder.asked = nil
	err = catalog.BackfillTrackDurationsFromDeezer(context.Background(), store, finder, true)
	require.NoError(t, err)
	assert.Equal(t, []string{"ATARASHII GAKKO!|Has An ID"}, finder.asked)
	count, err = store.Count(`SELECT COUNT(*) FROM tracks_with_title WHERE title = $1 AND duration = 190`, "Has An ID")
	require.NoError(t, err)
	assert.Equal(t, 1, count, "track with MBID was not filled")
}

type fakeDiscogsFinder struct {
	lengths map[string]int32 // key: artists + "|" + title + "|" + album
	asked   []string
}

func (f *fakeDiscogsFinder) FindTrackLength(ctx context.Context, artists []string, title, album string) (int32, error) {
	key := strings.Join(artists, ",") + "|" + title + "|" + album
	f.asked = append(f.asked, key)
	if secs, ok := f.lengths[key]; ok {
		return secs, nil
	}
	return 0, discogs.ErrNotFound
}

func TestBackfillDurationFromDiscogs(t *testing.T) {
	store := newTestDB()
	setupTestDataSansMbzIDs(store, t)
	require.NoError(t, store.Exec(`INSERT INTO tracks (release_id, musicbrainz_id) VALUES (1, '00000000-0000-0000-0000-000000009999')`))
	require.NoError(t, store.Exec(`INSERT INTO track_aliases (track_id, alias, source, is_primary) VALUES (2, 'Has An ID', 'Testing', true)`))
	require.NoError(t, store.Exec(`INSERT INTO artist_tracks (artist_id, track_id) VALUES (1, 2)`))

	finder := &fakeDiscogsFinder{lengths: map[string]int32{
		"ATARASHII GAKKO!|Tokyo Calling|AG! Calling": 214,
		"ATARASHII GAKKO!|Has An ID|AG! Calling":     190,
	}}

	err := catalog.BackfillTrackDurationsFromDiscogs(context.Background(), store, finder)
	require.NoError(t, err)
	// Tracks without a MusicBrainz ID first, then those with one, each with its album.
	assert.Equal(t, []string{
		"ATARASHII GAKKO!|Tokyo Calling|AG! Calling",
		"ATARASHII GAKKO!|Has An ID|AG! Calling",
	}, finder.asked)
	count, err := store.Count(`SELECT COUNT(*) FROM tracks WHERE duration > 0`)
	require.NoError(t, err)
	assert.Equal(t, 2, count)
}
