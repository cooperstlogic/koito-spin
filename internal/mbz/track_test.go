package mbz

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gabehf/koito/queue"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *MusicBrainzClient {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	q := queue.NewRequestQueue(100, 100)
	t.Cleanup(q.Shutdown)
	return &MusicBrainzClient{url: srv.URL, userAgent: "koito-test", requestQueue: q}
}

func TestGetTrackByRecordingID(t *testing.T) {
	id := uuid.New()
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/ws/2/recording/"+id.String(), r.URL.Path)
		w.Write([]byte(`{"id":"` + id.String() + `","title":"Old Man","length":203000}`))
	})

	track, err := c.GetTrack(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, "Old Man", track.Title)
	assert.Equal(t, 203000, track.LengthMs)
}

func TestGetTrackFallsBackToReleaseTrackID(t *testing.T) {
	trackID := uuid.New()
	recordingID := uuid.New()
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws/2/recording/"+trackID.String() {
			http.NotFound(w, r)
			return
		}
		assert.Equal(t, "/ws/2/recording", r.URL.Path)
		assert.Equal(t, "tid:"+trackID.String(), r.URL.Query().Get("query"))
		w.Write([]byte(`{"count":1,"recordings":[{"id":"` + recordingID.String() + `","title":"King of Twilight","length":247000}]}`))
	})

	track, err := c.GetTrack(context.Background(), trackID)
	require.NoError(t, err)
	assert.Equal(t, recordingID.String(), track.ID)
	assert.Equal(t, "King of Twilight", track.Title)
	assert.Equal(t, 247000, track.LengthMs)
}

func TestGetTrackNotFoundEitherWay(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws/2/recording" {
			w.Write([]byte(`{"count":0,"recordings":[]}`))
			return
		}
		http.NotFound(w, r)
	})

	_, err := c.GetTrack(context.Background(), uuid.New())
	require.Error(t, err)
	assert.True(t, IsNotFound(err))
}

func TestGetTrackUnavailableIsNotRetriedAsTrackID(t *testing.T) {
	calls := 0
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
	})

	_, err := c.GetTrack(context.Background(), uuid.New())
	require.Error(t, err)
	assert.True(t, IsUnavailable(err))
	assert.Equal(t, 1, calls)
}
