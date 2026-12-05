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
