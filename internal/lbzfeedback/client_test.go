package lbzfeedback

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	var posted []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/1/validate-token", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Token secret", r.Header.Get("Authorization"))
		fmt.Fprint(w, `{"valid":true,"user_name":"me"}`)
	})
	mux.HandleFunc("/1/feedback/user/me/get-feedback", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "1", r.URL.Query().Get("score"))
		assert.Equal(t, "true", r.URL.Query().Get("metadata"))
		fmt.Fprint(w, `{"feedback":[
			{"recording_mbid":"m1","created":1,"track_metadata":{"artist_name":"A","track_name":"T"}},
			{"recording_msid":"s2","track_metadata":{"artist_name":"B","track_name":"U","mbid_mapping":{"recording_mbid":"m2"}}}
		],"total_count":2}`)
	})
	mux.HandleFunc("/1/metadata/lookup/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("artist_name") == "A" && r.URL.Query().Get("recording_name") == "T" {
			fmt.Fprint(w, `{"recording_mbid":"m1"}`)
			return
		}
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("/1/feedback/recording-feedback", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		posted = append(posted, body)
		fmt.Fprint(w, `{"status":"ok"}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// A URL ending in /1 (as for Koito's relay setting) works too.
	c := NewClient(srv.URL+"/1/", "secret", "test")
	ctx := context.Background()

	loves, err := c.Loves(ctx)
	require.NoError(t, err)
	require.Len(t, loves, 2)
	assert.Equal(t, "m1", loves[0].MBID())
	assert.Equal(t, "m2", loves[1].MBID())
	assert.Equal(t, "s2", loves[1].RecordingMSID)

	mbid, err := c.LookupRecording(ctx, "A", "T")
	require.NoError(t, err)
	assert.Equal(t, "m1", mbid)
	mbid, err = c.LookupRecording(ctx, "Nobody", "T")
	require.NoError(t, err)
	assert.Empty(t, mbid)

	require.NoError(t, c.SetLoved(ctx, "m3", "", true))
	require.NoError(t, c.SetLoved(ctx, "", "s2", false))
	require.Error(t, c.SetLoved(ctx, "", "", true))
	assert.Equal(t, []map[string]any{
		{"recording_mbid": "m3", "score": float64(1)},
		{"recording_msid": "s2", "score": float64(0)},
	}, posted)
}
