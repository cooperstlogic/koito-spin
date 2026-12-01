package catalog_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/gabehf/koito/internal/catalog"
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
