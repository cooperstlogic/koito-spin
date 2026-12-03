package discogs

import (
	"context"
	"fmt"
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
	return &Client{url: srv.URL, token: "test-token", userAgent: "koito-test", requestQueue: q, releases: map[int]*release{}}
}

const searchOne = `{"results":[{"id":1}]}`

const heavenAndHell = `{
	"title": "Heaven And Hell",
	"artists": [{"name": "Vangelis"}],
	"tracklist": [
		{"title": "Heaven And Hell", "duration": "", "sub_tracks": [
			{"title": "Heaven And Hell, Part I", "duration": "21:54"},
			{"title": "Heaven And Hell, Part II", "duration": "21:15"}
		]},
		{"title": "So Long Ago, So Clear", "duration": "4:58", "artists": [{"name": "Jon & Vangelis"}]}
	]
}`

func TestParseDuration(t *testing.T) {
	assert.Equal(t, int32(170), parseDuration("2:50"))
	assert.Equal(t, int32(3725), parseDuration("1:02:05"))
	assert.Equal(t, int32(0), parseDuration(""))
	assert.Equal(t, int32(0), parseDuration("4"))
	assert.Equal(t, int32(0), parseDuration("a:bc"))
	assert.Equal(t, int32(0), parseDuration("-1:30"))
	assert.Equal(t, int32(0), parseDuration("99999999999:00"))
	assert.Equal(t, int32(0), parseDuration("25:00:00"))
}

func TestFindTrackLengthSearchesWithAlbumFirst(t *testing.T) {
	var searches []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Discogs token=test-token", r.Header.Get("Authorization"))
		if r.URL.Path == "/database/search" {
			searches = append(searches, r.URL.Query().Get("release_title"))
			fmt.Fprint(w, searchOne)
			return
		}
		assert.Equal(t, "/releases/1", r.URL.Path)
		fmt.Fprint(w, heavenAndHell)
	})
	secs, err := c.FindTrackLength(context.Background(), []string{"Vangelis"}, "Heaven and Hell, Part II - Remastered", "Heaven and Hell (Remastered)")
	require.NoError(t, err)
	assert.Equal(t, int32(21*60+15), secs, "sub-track of an index track")
	assert.Equal(t, []string{"Heaven and Hell"}, searches)
}

func TestFindTrackLengthUsesTrackArtists(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/database/search" {
			fmt.Fprint(w, searchOne)
			return
		}
		fmt.Fprint(w, heavenAndHell)
	})
	// The track is credited to Jon & Vangelis, so the release artist doesn't count.
	_, err := c.FindTrackLength(context.Background(), []string{"Vangelis"}, "So Long Ago, So Clear", "")
	assert.ErrorIs(t, err, ErrNotFound)
	secs, err := c.FindTrackLength(context.Background(), []string{"Jon & Vangelis"}, "So Long Ago, So Clear", "")
	require.NoError(t, err)
	assert.Equal(t, int32(298), secs)
}

func TestFindTrackLengthFallsBackToSearchWithoutAlbum(t *testing.T) {
	releaseFetches := 0
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/database/search" {
			if r.URL.Query().Get("release_title") != "" {
				fmt.Fprint(w, `{"results":[]}`)
				return
			}
			fmt.Fprint(w, `{"results":[{"id":1},{"id":2}]}`)
			return
		}
		releaseFetches++
		if r.URL.Path == "/releases/1" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"title":"Pretenders","artists":[{"name":"Pretenders (2)"}],"tracklist":[{"title":"Kid","duration":"3:06"}]}`)
	})
	secs, err := c.FindTrackLength(context.Background(), []string{"The Pretenders"}, "Kid", "Some Compilation")
	require.NoError(t, err)
	assert.Equal(t, int32(186), secs, "Discogs's (2) disambiguation is ignored")
	assert.Equal(t, 2, releaseFetches)

	// The release is cached for the next track.
	_, err = c.FindTrackLength(context.Background(), []string{"The Pretenders"}, "Kid", "")
	require.NoError(t, err)
	assert.Equal(t, 3, releaseFetches, "only release 1 (404, not cached) is fetched again")
}

func TestFindTrackLengthNotFound(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/database/search" {
			fmt.Fprint(w, searchOne)
			return
		}
		fmt.Fprint(w, heavenAndHell)
	})
	_, err := c.FindTrackLength(context.Background(), []string{"Vangelis"}, "Heaven and Hell, Part III", "")
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = c.FindTrackLength(context.Background(), nil, "Anything", "")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestFindTrackLengthRetriesRateLimit(t *testing.T) {
	old := rateLimitRetryDelays
	rateLimitRetryDelays = []time.Duration{time.Millisecond}
	t.Cleanup(func() { rateLimitRetryDelays = old })
	calls := 0
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if r.URL.Path == "/database/search" {
			fmt.Fprint(w, searchOne)
			return
		}
		fmt.Fprint(w, heavenAndHell)
	})
	secs, err := c.FindTrackLength(context.Background(), []string{"Vangelis"}, "Heaven and Hell, Part I", "")
	require.NoError(t, err)
	assert.Equal(t, int32(21*60+54), secs)
}

func TestFindTrackLengthOtherError(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	_, err := c.FindTrackLength(context.Background(), []string{"Vangelis"}, "Anything", "")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNotFound)
}
