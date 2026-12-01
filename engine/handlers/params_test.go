package handlers

import (
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gabehf/koito/internal/cfg"
)

func TestMain(m *testing.M) {
	// OptsFromRequest reads the timezone settings from the global config.
	if err := cfg.Load(func(env string) string {
		if env == cfg.CONFIG_DIR_ENV {
			return os.TempDir()
		}
		return ""
	}, "test"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func TestOptsFromRequestBounds(t *testing.T) {
	cases := []struct {
		query        string
		wantLimit    int
		wantPage     int
		wantArtistID int
	}{
		{"", defaultLimitSize, 1, 0},
		{"limit=-5&page=-1", defaultLimitSize, 1, 0},
		{"limit=0", defaultLimitSize, 1, 0},
		{"limit=600", defaultLimitSize, 1, 0},
		{"limit=50&page=3&artist_id=7", 50, 3, 7},
		{"page=999999999999&artist_id=99999999999", defaultLimitSize, 1, 0},
		{"page=2000000", defaultLimitSize, maximumPage, 0},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/apis/web/v1/top-albums?"+c.query, nil)
		opts := OptsFromRequest(r)
		if opts.Limit != c.wantLimit || opts.Page != c.wantPage || opts.ArtistID != c.wantArtistID {
			t.Errorf("%q: got limit=%d page=%d artist_id=%d, want %d %d %d",
				c.query, opts.Limit, opts.Page, opts.ArtistID, c.wantLimit, c.wantPage, c.wantArtistID)
		}
	}
}

func TestParseBuckets(t *testing.T) {
	for q, ok := range map[string]bool{
		"buckets=16": true, "buckets=1": true, "buckets=500": true,
		"buckets=0": false, "buckets=-3": false, "buckets=501": false,
		"buckets=99999999999": false, "buckets=x": false, "": false,
	} {
		_, err := parseBuckets(httptest.NewRequest("GET", "/?"+q, nil))
		if (err == nil) != ok {
			t.Errorf("%q: err=%v, want ok=%v", q, err, ok)
		}
	}
}
