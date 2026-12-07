package spotify

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSavedTracks(t *testing.T) {
	var refreshes, limited atomic.Int32
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		id, secret, _ := r.BasicAuth()
		require.NoError(t, r.ParseForm())
		assert.Equal(t, "id", id)
		assert.Equal(t, "secret", secret)
		assert.Equal(t, "refresh", r.Form.Get("refresh_token"))
		refreshes.Add(1)
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("/v1/me/tracks", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		if r.URL.Query().Get("offset") == "" {
			fmt.Fprintf(w, `{"items":[
				{"added_at":"2025-03-01T12:00:00Z","track":{"name":"One","artists":[{"name":"A"},{"name":"B"}],"album":{"name":"X"}}},
				{"added_at":"2025-02-01T12:00:00Z","track":null}
			],"next":"%s/v1/me/tracks?offset=50&limit=50","total":3}`, srv.URL)
			return
		}
		if limited.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, `{"items":[{"added_at":"2024-01-01T00:00:00Z","track":{"name":"Two","artists":[{"name":"C"}],"album":{"name":"Y"}}}],"next":null,"total":3}`)
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()

	c := NewClient("id", "secret", "refresh")
	c.apiURL = srv.URL + "/v1"
	c.tokenURL = srv.URL + "/token"

	saved, err := c.SavedTracks(context.Background())
	require.NoError(t, err)
	require.Len(t, saved, 2)
	assert.Equal(t, "One", saved[0].Title)
	assert.Equal(t, []string{"A", "B"}, saved[0].Artists)
	assert.Equal(t, int64(1740830400), saved[0].AddedAt.Unix())
	assert.Equal(t, "Two", saved[1].Title)
	assert.EqualValues(t, 1, refreshes.Load(), "access token is reused")
}

func TestSavedTracksBadRefreshToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Refresh token revoked"}`)
	}))
	defer srv.Close()
	c := NewClient("id", "secret", "refresh")
	c.tokenURL = srv.URL
	_, err := c.SavedTracks(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid_grant")
}

func TestSearchAndChangeLibrary(t *testing.T) {
	var changes []string
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("/v1/search", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, `track:"Say Its Name" artist:"Ana"`, r.URL.Query().Get("q"))
		assert.Equal(t, "track", r.URL.Query().Get("type"))
		assert.Equal(t, "10", r.URL.Query().Get("limit"))
		fmt.Fprint(w, `{"tracks":{"items":[{"id":"abc","name":"Say It's Name","artists":[{"name":"Ana"},{"name":"Bo"}]}]}}`)
	})
	forbid := false
	mux.HandleFunc("/v1/me/library", func(w http.ResponseWriter, r *http.Request) {
		if forbid {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"status":403,"message":"Insufficient client scope"}}`)
			return
		}
		changes = append(changes, r.Method+" "+r.URL.Query().Get("uris"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClient("id", "secret", "refresh")
	c.apiURL = srv.URL + "/v1"
	c.tokenURL = srv.URL + "/token"
	ctx := context.Background()

	found, err := c.SearchTracks(ctx, "Ana", `Say "Its" Name`)
	require.NoError(t, err)
	assert.Equal(t, []Track{{ID: "abc", Title: "Say It's Name", Artists: []string{"Ana", "Bo"}}}, found)

	require.NoError(t, c.SaveTracks(ctx, "abc"))
	require.NoError(t, c.RemoveTracks(ctx, "abc", "def"))
	require.NoError(t, c.RemoveTracks(ctx))
	assert.Equal(t, []string{"PUT spotify:track:abc", "DELETE spotify:track:abc,spotify:track:def"}, changes)

	forbid = true
	err = c.SaveTracks(ctx, "abc")
	assert.ErrorIs(t, err, ErrForbidden)
	assert.ErrorIs(t, err, ErrNoModifyScope)
}

func TestSavedAlbumsSearchAndChange(t *testing.T) {
	var changes []string
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("/v1/me/albums", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "50", r.URL.Query().Get("limit"))
		if r.URL.Query().Get("offset") == "" {
			fmt.Fprintf(w, `{"items":[
				{"added_at":"2025-03-01T12:00:00Z","album":{"id":"al1","name":"One (Deluxe)","total_tracks":14,"artists":[{"name":"A"},{"name":"B"}]}},
				{"added_at":"2025-02-01T12:00:00Z","album":null}
			],"next":"%s/v1/me/albums?offset=50&limit=50"}`, srv.URL)
			return
		}
		fmt.Fprint(w, `{"items":[{"added_at":"2024-01-01T00:00:00Z","album":{"id":"al2","name":"Two","total_tracks":9,"artists":[{"name":"C"}]}}],"next":null}`)
	})
	mux.HandleFunc("/v1/search", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, `album:"Blue" artist:"Joni"`, r.URL.Query().Get("q"))
		assert.Equal(t, "album", r.URL.Query().Get("type"))
		fmt.Fprint(w, `{"albums":{"items":[{"id":"b1","name":"Blue","total_tracks":10,"artists":[{"name":"Joni"}]},null]}}`)
	})
	mux.HandleFunc("/v1/me/library", func(w http.ResponseWriter, r *http.Request) {
		changes = append(changes, r.Method+" "+r.URL.Query().Get("uris"))
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	c := NewClient("id", "secret", "refresh")
	c.apiURL = srv.URL + "/v1"
	c.tokenURL = srv.URL + "/token"
	ctx := context.Background()

	saved, err := c.SavedAlbums(ctx)
	require.NoError(t, err)
	require.Len(t, saved, 2)
	assert.Equal(t, Album{ID: "al1", Title: "One (Deluxe)", Artists: []string{"A", "B"}, TotalTracks: 14}, saved[0].Album)
	assert.Equal(t, int64(1740830400), saved[0].AddedAt.Unix())
	assert.Equal(t, "al2", saved[1].ID)

	found, err := c.SearchAlbums(ctx, "Joni", "Blue")
	require.NoError(t, err)
	assert.Equal(t, []Album{{ID: "b1", Title: "Blue", Artists: []string{"Joni"}, TotalTracks: 10}}, found)

	require.NoError(t, c.SaveAlbums(ctx, "b1"))
	require.NoError(t, c.RemoveAlbums(ctx, "al1", "al2"))
	assert.Equal(t, []string{"PUT spotify:album:b1", "DELETE spotify:album:al1,spotify:album:al2"}, changes)
}
