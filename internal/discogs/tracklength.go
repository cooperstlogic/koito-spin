// Package discogs looks up track lengths in Discogs release tracklists, for
// tracks that neither MusicBrainz nor Deezer could give a length. It needs a
// personal access token (KOITO_DISCOGS_TOKEN).
package discogs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gabehf/koito/internal/cfg"
	"github.com/gabehf/koito/internal/trackmatch"
	"github.com/gabehf/koito/queue"
)

// ErrNotFound means no release Discogs returned has a track matching both the
// artist and the title with a length.
var ErrNotFound = errors.New("discogs: no matching track")

// TrackLengthFinder returns a track's length in seconds.
type TrackLengthFinder interface {
	FindTrackLength(ctx context.Context, artists []string, title, album string) (int32, error)
}

type Client struct {
	url          string
	token        string
	userAgent    string
	requestQueue *queue.RequestQueue

	mu       sync.Mutex
	releases map[int]*release
}

const defaultURL = "https://api.discogs.com"

// Discogs allows 60 authenticated requests per minute.
const requestsPerSecond = 1

// Releases checked per search, and releases kept in memory so tracks from the
// same album don't fetch it again.
const (
	releasesPerSearch = 3
	maxCachedReleases = 500
)

// Pauses before retrying after Discogs answers 429 (rate limit exceeded).
var rateLimitRetryDelays = []time.Duration{15 * time.Second, 30 * time.Second, 60 * time.Second}

func NewClient(token string) *Client {
	return &Client{
		url:          defaultURL,
		token:        token,
		userAgent:    cfg.UserAgent(),
		requestQueue: queue.NewRequestQueue(requestsPerSecond, requestsPerSecond),
		releases:     map[int]*release{},
	}
}

func (c *Client) Shutdown() {
	c.requestQueue.Shutdown()
}

type searchResponse struct {
	Results []struct {
		ID int `json:"id"`
	} `json:"results"`
}

type artist struct {
	Name string `json:"name"`
}

type track struct {
	Title     string   `json:"title"`
	Duration  string   `json:"duration"`
	Artists   []artist `json:"artists"`
	SubTracks []track  `json:"sub_tracks"`
}

type release struct {
	Title     string   `json:"title"`
	Artists   []artist `json:"artists"`
	Tracklist []track  `json:"tracklist"`
}

// FindTrackLength searches Discogs for releases with the track, first with the
// album title (so the length comes from that album's version), then without
// it. In each release found it looks for a track whose title matches and whose
// artists (the track's own, else the release's) include one of ours.
func (c *Client) FindTrackLength(ctx context.Context, artists []string, title, album string) (int32, error) {
	if len(artists) == 0 || strings.TrimSpace(title) == "" {
		return 0, ErrNotFound
	}
	names := trackmatch.ExpandArtists(artists)
	lead := artists[0]
	if len(names) > len(artists) {
		lead = names[len(artists)]
	}
	clean := strings.TrimSpace(trackmatch.StripReissueNotes(title))

	var searches []url.Values
	if a := strings.TrimSpace(trackmatch.StripReissueNotes(album)); a != "" {
		searches = append(searches, url.Values{"artist": {lead}, "release_title": {a}, "track": {clean}})
	}
	searches = append(searches, url.Values{"artist": {lead}, "track": {clean}})

	seen := map[int]bool{}
	for _, q := range searches {
		q.Set("type", "release")
		q.Set("per_page", "5")
		var res searchResponse
		if err := c.get(ctx, "/database/search?"+q.Encode(), &res); err != nil {
			return 0, fmt.Errorf("FindTrackLength: %w", err)
		}
		checked := 0
		for _, r := range res.Results {
			if checked == releasesPerSearch {
				break
			}
			if seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			checked++
			rel, err := c.release(ctx, r.ID)
			if errors.Is(err, errNotFoundStatus) {
				continue
			} else if err != nil {
				return 0, fmt.Errorf("FindTrackLength: %w", err)
			}
			if secs := lengthIn(rel, names, title); secs > 0 {
				return secs, nil
			}
		}
	}
	return 0, ErrNotFound
}

// lengthIn returns the length of the first track in the release (including
// the parts of index tracks) that matches the title and artists, or 0.
func lengthIn(rel *release, names []string, title string) int32 {
	var walk func([]track) int32
	walk = func(tracks []track) int32 {
		for _, t := range tracks {
			secs := parseDuration(t.Duration)
			if secs > 0 && trackmatch.TitlesMatch(title, t.Title) {
				credits := t.Artists
				if len(credits) == 0 {
					credits = rel.Artists
				}
				if creditMatches(names, credits) {
					return secs
				}
			}
			if secs := walk(t.SubTracks); secs > 0 {
				return secs
			}
		}
		return 0
	}
	return walk(rel.Tracklist)
}

// Discogs tells apart artists with the same name with a number: "Pretenders (2)".
var disambiguation = regexp.MustCompile(`\s*\(\d+\)$`)

func creditMatches(names []string, credits []artist) bool {
	for _, a := range credits {
		if trackmatch.ArtistMatches(names, disambiguation.ReplaceAllString(a.Name, "")) {
			return true
		}
	}
	return false
}

// No track runs a day; a longer duration is a typo on Discogs.
const maxDurationSeconds = 24 * 60 * 60

// parseDuration reads "m:ss" or "h:mm:ss" as seconds; anything else, or more
// than a day, is 0.
func parseDuration(d string) int32 {
	parts := strings.Split(strings.TrimSpace(d), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	var secs int64
	for _, p := range parts {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			return 0
		}
		secs = secs*60 + int64(n)
	}
	if secs > maxDurationSeconds {
		return 0
	}
	return int32(secs)
}

func (c *Client) release(ctx context.Context, id int) (*release, error) {
	c.mu.Lock()
	rel, ok := c.releases[id]
	c.mu.Unlock()
	if ok {
		return rel, nil
	}
	rel = new(release)
	if err := c.get(ctx, "/releases/"+strconv.Itoa(id), rel); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if len(c.releases) >= maxCachedReleases {
		c.releases = map[int]*release{}
	}
	c.releases[id] = rel
	c.mu.Unlock()
	return rel, nil
}

var (
	errNotFoundStatus = errors.New("discogs: 404 Not Found")
	errRateLimited    = errors.New("discogs: 429 Too Many Requests")
)

func (c *Client) get(ctx context.Context, path string, out any) error {
	body, err := c.fetch(ctx, path)
	for _, delay := range rateLimitRetryDelays {
		if !errors.Is(err, errRateLimited) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		body, err = c.fetch(ctx, path)
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("discogs: bad response: %w", err)
	}
	return nil
}

func (c *Client) fetch(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Discogs token="+c.token)

	result := <-c.requestQueue.Enqueue(func(client *http.Client, done chan<- queue.RequestResult) {
		resp, err := client.Do(req)
		if err != nil {
			done <- queue.RequestResult{Err: err}
			return
		}
		defer resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusNotFound:
			done <- queue.RequestResult{Err: errNotFoundStatus}
		case resp.StatusCode == http.StatusTooManyRequests:
			done <- queue.RequestResult{Err: errRateLimited}
		case resp.StatusCode < 200 || resp.StatusCode >= 300:
			done <- queue.RequestResult{Err: fmt.Errorf("discogs: %s", resp.Status)}
		default:
			body, err := io.ReadAll(resp.Body)
			done <- queue.RequestResult{Body: body, Err: err}
		}
	})
	return result.Body, result.Err
}
