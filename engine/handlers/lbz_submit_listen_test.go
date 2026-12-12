package handlers

import (
	"encoding/json"
	"testing"
)

// koito-spin: the album's artists are read from what multi-scrobbler sends.
func TestReleaseArtists(t *testing.T) {
	cases := []struct {
		payload string
		want    []string
	}{
		{`{"release_artist_name":"Various Artists","release_artist_names":["Various Artists"]}`, []string{"Various Artists"}},
		{`{"release_artist_names":["Billy Bragg","Wilco"]}`, []string{"Billy Bragg", "Wilco"}},
		{`{"release_artist_name":"Amon Tobin"}`, []string{"Amon Tobin"}},
		{`{"albumartist":"Amon Tobin"}`, []string{"Amon Tobin"}},
		{`{"artist_names":["Amon Tobin"]}`, nil},
	}
	for _, c := range cases {
		var info LbzAdditionalInfo
		if err := json.Unmarshal([]byte(c.payload), &info); err != nil {
			t.Fatal(err)
		}
		got := info.releaseArtists()
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v, want %v", c.payload, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: got %v, want %v", c.payload, got, c.want)
			}
		}
	}
}
