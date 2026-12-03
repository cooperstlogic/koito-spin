package deezer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gabehf/koito/queue"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	q := queue.NewRequestQueue(100, 100)
	t.Cleanup(q.Shutdown)
	return &Client{url: srv.URL, userAgent: "koito-test", requestQueue: q}
}

func TestFindTrackLength(t *testing.T) {
	var queries []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/search/track", r.URL.Path)
		queries = append(queries, r.URL.Query().Get("q"))
		w.Write([]byte(`{"data":[
			{"title":"Old Man Blues","title_short":"Old Man Blues","duration":180,"artist":{"name":"Neil Young"}},
			{"title":"Old Man (2009 Remaster)","title_short":"Old Man","duration":0,"artist":{"name":"Neil Young"}},
			{"title":"Old Man","title_short":"Old Man","duration":200,"artist":{"name":"Someone Else"}},
			{"title":"Old Man - 2009 Remaster","title_short":"Old Man","duration":203,"artist":{"name":"Neil Young"}}
		]}`))
	})

	secs, err := c.FindTrackLength(context.Background(), []string{"Neil Young"}, `Old "Man"`)
	require.NoError(t, err)
	assert.Equal(t, int32(203), secs)
	assert.Equal(t, []string{`artist:"Neil Young" track:"Old Man"`}, queries)
}

func TestFindTrackLengthFallsBackToPlainSearch(t *testing.T) {
	var queries []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		queries = append(queries, q)
		if q == "Wilco Jesus, Etc." {
			w.Write([]byte(`{"data":[{"title":"Jesus, Etc.","title_short":"Jesus, Etc.","duration":231,"artist":{"name":"Wilco"}}]}`))
			return
		}
		w.Write([]byte(`{"data":[]}`))
	})

	secs, err := c.FindTrackLength(context.Background(), []string{"Wilco"}, "Jesus, Etc.")
	require.NoError(t, err)
	assert.Equal(t, int32(231), secs)
	assert.Len(t, queries, 2)
}

func TestFindTrackLengthTriesLeadArtist(t *testing.T) {
	var queries []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		queries = append(queries, q)
		if q == `artist:"Albert King" track:"Pride And Joy"` {
			w.Write([]byte(`{"data":[{"title":"Pride and Joy","duration":250,"artist":{"name":"Albert King"}}]}`))
			return
		}
		w.Write([]byte(`{"data":[]}`))
	})
	secs, err := c.FindTrackLength(context.Background(), []string{"Albert King with Stevie Ray Vaughan"}, "Pride And Joy")
	require.NoError(t, err)
	assert.Equal(t, int32(250), secs)
	assert.Len(t, queries, 3)
}

func TestFindTrackLengthSearchesWithoutNotes(t *testing.T) {
	var queries []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		queries = append(queries, q)
		if q == `artist:"The Shadows" track:"Apache"` {
			w.Write([]byte(`{"data":[{"title":"Apache (2004 Remaster)","duration":177,"artist":{"name":"The Shadows"}}]}`))
			return
		}
		w.Write([]byte(`{"data":[]}`))
	})
	secs, err := c.FindTrackLength(context.Background(), []string{"The Shadows"}, "Apache - Remastered")
	require.NoError(t, err)
	assert.Equal(t, int32(177), secs)
	assert.Equal(t, `artist:"The Shadows" track:"Apache"`, queries[0])
}

func TestFindTrackLengthNotFound(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[{"title":"Other","duration":100,"artist":{"name":"Wilco"}}]}`))
	})
	_, err := c.FindTrackLength(context.Background(), []string{"Wilco"}, "Jesus, Etc.")
	assert.ErrorIs(t, err, ErrNotFound)

	_, err = c.FindTrackLength(context.Background(), nil, "Jesus, Etc.")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestFindTrackLengthRetriesQuota(t *testing.T) {
	quotaRetryDelays = []time.Duration{0, 0, 0}
	calls := 0
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Write([]byte(`{"error":{"type":"Exception","message":"Quota limit exceeded","code":4}}`))
			return
		}
		w.Write([]byte(`{"data":[{"title":"Jesus, Etc.","duration":231,"artist":{"name":"Wilco"}}]}`))
	})
	secs, err := c.FindTrackLength(context.Background(), []string{"Wilco"}, "Jesus, Etc.")
	require.NoError(t, err)
	assert.Equal(t, int32(231), secs)
	assert.Equal(t, 2, calls)
}

func TestFindTrackLengthOtherDeezerError(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"error":{"type":"DataException","message":"no data","code":800}}`))
	})
	_, err := c.FindTrackLength(context.Background(), []string{"Wilco"}, "Jesus, Etc.")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNotFound)
}
