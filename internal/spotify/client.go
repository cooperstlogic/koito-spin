// Package spotify reads and changes a user's Liked Songs and Saved Albums
// through the Spotify Web API. It authenticates with an app's client ID and
// secret and a refresh token the user granted with the user-library-read
// scope (and user-library-modify to change the library).
package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultAPIURL   = "https://api.spotify.com/v1"
	defaultTokenURL = "https://accounts.spotify.com/api/token"
)

// ErrForbidden is returned when Spotify refuses a request (403).
var ErrForbidden = errors.New("spotify: forbidden")

// ErrNoModifyScope is returned when Spotify refuses a change to Liked Songs
// or Saved Albums, almost always because the refresh token wasn't granted
// user-library-modify. It wraps ErrForbidden.
var ErrNoModifyScope = fmt.Errorf("%w: changing the library needs the user-library-modify scope", ErrForbidden)

// SavedTrack is one of the user's Liked Songs.
type SavedTrack struct {
	AddedAt time.Time
	ID      string // Spotify track ID
	Title   string
	Artists []string // as Spotify credits them, lead artist first
	Album   string
}

// SavedAlbum is one of the user's Saved Albums.
type SavedAlbum struct {
	AddedAt time.Time
	Album
}

// Album is an album on Spotify.
type Album struct {
	ID          string // Spotify album ID
	Title       string
	Artists     []string // as Spotify credits them, lead artist first
	TotalTracks int
}

// URI kinds for changeLibrary.
const (
	kindTrack = "track"
	kindAlbum = "album"
)

type Client struct {
	apiURL, tokenURL string
	clientID, secret string
	http             *http.Client

	mu           sync.Mutex
	refreshToken string
	accessToken  string
	expires      time.Time
}

func NewClient(clientID, secret, refreshToken string) *Client {
	return &Client{
		apiURL:       defaultAPIURL,
		tokenURL:     defaultTokenURL,
		clientID:     clientID,
		secret:       secret,
		refreshToken: refreshToken,
		http:         &http.Client{Timeout: 30 * time.Second},
	}
}

// Track is a track found by SearchTracks.
type Track struct {
	ID      string
	Title   string
	Artists []string
}

type apiTrack struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Artists []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		Name string `json:"name"`
	} `json:"album"`
}

func (t *apiTrack) artists() []string {
	var out []string
	for _, a := range t.Artists {
		out = append(out, a.Name)
	}
	return out
}

type apiAlbum struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	TotalTracks int    `json:"total_tracks"`
	Artists     []struct {
		Name string `json:"name"`
	} `json:"artists"`
}

func (a *apiAlbum) album() Album {
	out := Album{ID: a.ID, Title: a.Name, TotalTracks: a.TotalTracks}
	for _, artist := range a.Artists {
		out.Artists = append(out.Artists, artist.Name)
	}
	return out
}

// SavedTracks returns all of the user's Liked Songs, most recently liked
// first. It fails rather than return a partial list.
func (c *Client) SavedTracks(ctx context.Context) ([]SavedTrack, error) {
	var all []SavedTrack
	next := c.apiURL + "/me/tracks?limit=50"
	for next != "" {
		var page struct {
			Items []struct {
				AddedAt time.Time `json:"added_at"`
				Track   *apiTrack `json:"track"`
			} `json:"items"`
			Next  string `json:"next"`
			Total int    `json:"total"`
		}
		if err := c.do(ctx, http.MethodGet, next, &page); err != nil {
			return nil, fmt.Errorf("SavedTracks: %w", err)
		}
		for _, item := range page.Items {
			if item.Track == nil || item.Track.Name == "" || len(item.Track.Artists) == 0 {
				continue
			}
			all = append(all, SavedTrack{
				AddedAt: item.AddedAt, ID: item.Track.ID, Title: item.Track.Name,
				Artists: item.Track.artists(), Album: item.Track.Album.Name,
			})
		}
		next = page.Next
	}
	return all, nil
}

// SearchTracks searches Spotify's catalog for a track by artist and title,
// returning at most 10 results, best first.
func (c *Client) SearchTracks(ctx context.Context, artist, title string) ([]Track, error) {
	q := url.Values{
		"q":     {fmt.Sprintf("track:%s artist:%s", quote(title), quote(artist))},
		"type":  {"track"},
		"limit": {"10"},
	}
	var res struct {
		Tracks struct {
			Items []apiTrack `json:"items"`
		} `json:"tracks"`
	}
	if err := c.do(ctx, http.MethodGet, c.apiURL+"/search?"+q.Encode(), &res); err != nil {
		return nil, fmt.Errorf("SearchTracks: %w", err)
	}
	var out []Track
	for _, t := range res.Tracks.Items {
		if t.ID != "" {
			out = append(out, Track{ID: t.ID, Title: t.Name, Artists: t.artists()})
		}
	}
	return out, nil
}

// SavedAlbums returns all of the user's Saved Albums, most recently saved
// first. It fails rather than return a partial list.
func (c *Client) SavedAlbums(ctx context.Context) ([]SavedAlbum, error) {
	var all []SavedAlbum
	next := c.apiURL + "/me/albums?limit=50"
	for next != "" {
		var page struct {
			Items []struct {
				AddedAt time.Time `json:"added_at"`
				Album   *apiAlbum `json:"album"`
			} `json:"items"`
			Next string `json:"next"`
		}
		if err := c.do(ctx, http.MethodGet, next, &page); err != nil {
			return nil, fmt.Errorf("SavedAlbums: %w", err)
		}
		for _, item := range page.Items {
			if item.Album == nil || item.Album.Name == "" || len(item.Album.Artists) == 0 {
				continue
			}
			all = append(all, SavedAlbum{AddedAt: item.AddedAt, Album: item.Album.album()})
		}
		next = page.Next
	}
	return all, nil
}

// SearchAlbums searches Spotify's catalog for an album by artist and title,
// returning at most 10 results, best first.
func (c *Client) SearchAlbums(ctx context.Context, artist, title string) ([]Album, error) {
	q := url.Values{
		"q":     {fmt.Sprintf("album:%s artist:%s", quote(title), quote(artist))},
		"type":  {"album"},
		"limit": {"10"},
	}
	var res struct {
		Albums struct {
			Items []*apiAlbum `json:"items"`
		} `json:"albums"`
	}
	if err := c.do(ctx, http.MethodGet, c.apiURL+"/search?"+q.Encode(), &res); err != nil {
		return nil, fmt.Errorf("SearchAlbums: %w", err)
	}
	var out []Album
	for _, a := range res.Albums.Items {
		if a != nil && a.ID != "" {
			out = append(out, a.album())
		}
	}
	return out, nil
}

func quote(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, "") + `"`
}

// SaveTracks adds tracks (by Spotify ID) to the user's Liked Songs. It needs
// the user-library-modify scope.
func (c *Client) SaveTracks(ctx context.Context, ids ...string) error {
	return c.changeLibrary(ctx, http.MethodPut, kindTrack, ids)
}

// RemoveTracks removes tracks (by Spotify ID) from the user's Liked Songs.
// It needs the user-library-modify scope.
func (c *Client) RemoveTracks(ctx context.Context, ids ...string) error {
	return c.changeLibrary(ctx, http.MethodDelete, kindTrack, ids)
}

// SaveAlbums adds albums (by Spotify ID) to the user's Saved Albums. It needs
// the user-library-modify scope.
func (c *Client) SaveAlbums(ctx context.Context, ids ...string) error {
	return c.changeLibrary(ctx, http.MethodPut, kindAlbum, ids)
}

// RemoveAlbums removes albums (by Spotify ID) from the user's Saved Albums.
// It needs the user-library-modify scope.
func (c *Client) RemoveAlbums(ctx context.Context, ids ...string) error {
	return c.changeLibrary(ctx, http.MethodDelete, kindAlbum, ids)
}

// changeLibrary adds (PUT) or removes (DELETE) tracks or albums (kind) by
// Spotify ID.
func (c *Client) changeLibrary(ctx context.Context, method, kind string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	uris := make([]string, len(ids))
	for i, id := range ids {
		uris[i] = "spotify:" + kind + ":" + id
	}
	u := c.apiURL + "/me/library?" + url.Values{"uris": {strings.Join(uris, ",")}}.Encode()
	if err := c.do(ctx, method, u, nil); err != nil {
		if errors.Is(err, ErrForbidden) {
			return fmt.Errorf("%s /me/library: %w (%w)", method, ErrNoModifyScope, err)
		}
		return fmt.Errorf("%s /me/library: %w", method, err)
	}
	return nil
}

// do sends a request and decodes the JSON response into out, if out isn't nil.
func (c *Client) do(ctx context.Context, method, u string, out any) error {
	for attempt := 0; ; attempt++ {
		token, err := c.token(ctx)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := c.http.Do(req)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			return err
		}
		switch {
		case resp.StatusCode == http.StatusTooManyRequests && attempt < 3:
			wait, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			if wait < 1 {
				wait = 5
			}
			if wait > 120 {
				return fmt.Errorf("rate limited for %d s", wait)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(wait) * time.Second):
			}
			continue
		case resp.StatusCode == http.StatusUnauthorized && attempt == 0:
			// The access token may have been revoked early; get a new one.
			c.mu.Lock()
			c.accessToken = ""
			c.mu.Unlock()
			continue
		case resp.StatusCode == http.StatusForbidden:
			return fmt.Errorf("%w: %s %s: %s", ErrForbidden, method, strings.SplitN(u, "?", 2)[0], strings.TrimSpace(string(data)))
		case resp.StatusCode < 200 || resp.StatusCode > 299:
			return fmt.Errorf("%s %s: %s: %s", method, strings.SplitN(u, "?", 2)[0], resp.Status, strings.TrimSpace(string(data)))
		}
		if out == nil || len(data) == 0 {
			return nil
		}
		return json.Unmarshal(data, out)
	}
}

// token returns a valid access token, refreshing it when it's about to expire.
func (c *Client) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.accessToken != "" && time.Until(c.expires) > time.Minute {
		return c.accessToken, nil
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.refreshToken}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(c.clientID, c.secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("refresh token: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken  string `json:"access_token"`
		ExpiresIn    int    `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
		Error        string `json:"error"`
		Description  string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("refresh token: %s: %w", resp.Status, err)
	}
	if resp.StatusCode != http.StatusOK || body.AccessToken == "" {
		return "", fmt.Errorf("refresh token: %s: %s %s", resp.Status, body.Error, body.Description)
	}
	c.accessToken = body.AccessToken
	c.expires = time.Now().Add(time.Duration(body.ExpiresIn) * time.Second)
	if body.RefreshToken != "" {
		// Spotify may rotate the refresh token. Keep using the new one; the
		// configured one stays valid until it's revoked.
		c.refreshToken = body.RefreshToken
	}
	return c.accessToken, nil
}
