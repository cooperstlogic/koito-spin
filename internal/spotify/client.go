// Package spotify reads a user's Liked Songs from the Spotify Web API. It
// authenticates with an app's client ID and secret and a refresh token the
// user granted with the user-library-read scope.
package spotify

import (
	"context"
	"encoding/json"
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

// SavedTrack is one of the user's Liked Songs.
type SavedTrack struct {
	AddedAt time.Time
	Title   string
	Artists []string // as Spotify credits them, lead artist first
	Album   string
}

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

// SavedTracks returns all of the user's Liked Songs, most recently liked
// first. It fails rather than return a partial list.
func (c *Client) SavedTracks(ctx context.Context) ([]SavedTrack, error) {
	var all []SavedTrack
	next := c.apiURL + "/me/tracks?limit=50"
	for next != "" {
		var page struct {
			Items []struct {
				AddedAt time.Time `json:"added_at"`
				Track   *struct {
					Name    string `json:"name"`
					Artists []struct {
						Name string `json:"name"`
					} `json:"artists"`
					Album struct {
						Name string `json:"name"`
					} `json:"album"`
				} `json:"track"`
			} `json:"items"`
			Next  string `json:"next"`
			Total int    `json:"total"`
		}
		if err := c.get(ctx, next, &page); err != nil {
			return nil, fmt.Errorf("SavedTracks: %w", err)
		}
		for _, item := range page.Items {
			if item.Track == nil || item.Track.Name == "" || len(item.Track.Artists) == 0 {
				continue
			}
			st := SavedTrack{AddedAt: item.AddedAt, Title: item.Track.Name, Album: item.Track.Album.Name}
			for _, a := range item.Track.Artists {
				st.Artists = append(st.Artists, a.Name)
			}
			all = append(all, st)
		}
		next = page.Next
	}
	return all, nil
}

func (c *Client) get(ctx context.Context, u string, out any) error {
	for attempt := 0; ; attempt++ {
		token, err := c.token(ctx)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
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
		case resp.StatusCode < 200 || resp.StatusCode > 299:
			return fmt.Errorf("GET %s: %s: %s", strings.SplitN(u, "?", 2)[0], resp.Status, strings.TrimSpace(string(data)))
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
