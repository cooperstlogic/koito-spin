// Package lbzfeedback reads and writes a user's loved recordings ("feedback")
// on a ListenBrainz server.
package lbzfeedback

import (
	"bytes"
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

const DefaultURL = "https://api.listenbrainz.org"

// Love is one loved recording on ListenBrainz. A love made from a listen
// without a MusicBrainz match only has an MSID.
type Love struct {
	RecordingMBID string `json:"recording_mbid"`
	RecordingMSID string `json:"recording_msid"`
	Created       int64  `json:"created"`
	TrackMetadata *struct {
		ArtistName  string `json:"artist_name"`
		TrackName   string `json:"track_name"`
		MbidMapping *struct {
			RecordingMBID string `json:"recording_mbid"`
		} `json:"mbid_mapping"`
	} `json:"track_metadata"`
}

// MBID returns the love's recording MBID, from the love or its mapping.
func (l Love) MBID() string {
	if l.RecordingMBID != "" {
		return l.RecordingMBID
	}
	if l.TrackMetadata != nil && l.TrackMetadata.MbidMapping != nil {
		return l.TrackMetadata.MbidMapping.RecordingMBID
	}
	return ""
}

type Client struct {
	url       string
	token     string
	userAgent string
	http      *http.Client

	mu       sync.Mutex
	username string
}

// NewClient talks to the ListenBrainz API at baseURL (DefaultURL if empty),
// as the user the token belongs to.
func NewClient(baseURL, token, userAgent string) *Client {
	if baseURL == "" {
		baseURL = DefaultURL
	}
	return &Client{
		url:       strings.TrimSuffix(strings.TrimSuffix(baseURL, "/"), "/1"),
		token:     token,
		userAgent: userAgent,
		http:      &http.Client{Timeout: 30 * time.Second},
	}
}

// Username returns the token's user name, asking ListenBrainz once.
func (c *Client) Username(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.username != "" {
		return c.username, nil
	}
	var resp struct {
		Valid    bool   `json:"valid"`
		UserName string `json:"user_name"`
	}
	if err := c.do(ctx, http.MethodGet, "/1/validate-token", nil, &resp); err != nil {
		return "", fmt.Errorf("Username: %w", err)
	}
	if !resp.Valid || resp.UserName == "" {
		return "", errors.New("Username: ListenBrainz token is not valid")
	}
	c.username = resp.UserName
	return c.username, nil
}

// Loves returns every recording the user has loved.
func (c *Client) Loves(ctx context.Context) ([]Love, error) {
	user, err := c.Username(ctx)
	if err != nil {
		return nil, fmt.Errorf("Loves: %w", err)
	}
	const pageSize = 1000
	var all []Love
	for offset := 0; ; offset += pageSize {
		var page struct {
			Feedback   []Love `json:"feedback"`
			TotalCount int    `json:"total_count"`
		}
		path := fmt.Sprintf("/1/feedback/user/%s/get-feedback?score=1&metadata=true&count=%d&offset=%d",
			url.PathEscape(user), pageSize, offset)
		if err := c.do(ctx, http.MethodGet, path, nil, &page); err != nil {
			return nil, fmt.Errorf("Loves: %w", err)
		}
		all = append(all, page.Feedback...)
		if len(page.Feedback) < pageSize || len(all) >= page.TotalCount {
			return all, nil
		}
	}
}

// LookupRecording finds the MusicBrainz recording ListenBrainz maps an artist
// and title to. It returns "" when there's no match.
func (c *Client) LookupRecording(ctx context.Context, artist, title string) (string, error) {
	q := url.Values{"artist_name": {artist}, "recording_name": {title}}
	var resp struct {
		RecordingMBID string `json:"recording_mbid"`
	}
	if err := c.do(ctx, http.MethodGet, "/1/metadata/lookup/?"+q.Encode(), nil, &resp); err != nil {
		return "", fmt.Errorf("LookupRecording: %w", err)
	}
	return resp.RecordingMBID, nil
}

// SetLoved loves (true) or clears the love on (false) a recording, given by
// MBID or, failing that, MSID.
func (c *Client) SetLoved(ctx context.Context, mbid, msid string, loved bool) error {
	body := map[string]any{"score": 0}
	if loved {
		body["score"] = 1
	}
	switch {
	case mbid != "":
		body["recording_mbid"] = mbid
	case msid != "":
		body["recording_msid"] = msid
	default:
		return errors.New("SetLoved: no recording MBID or MSID")
	}
	if err := c.do(ctx, http.MethodPost, "/1/feedback/recording-feedback", body, nil); err != nil {
		return fmt.Errorf("SetLoved: %w", err)
	}
	return nil
}

// do sends a request and decodes the JSON response into out (if not nil).
// When ListenBrainz rate-limits (429), it waits as told and retries.
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.url+path, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Token "+c.token)
		req.Header.Set("User-Agent", c.userAgent)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < 3 {
			wait, _ := strconv.Atoi(resp.Header.Get("X-RateLimit-Reset-In"))
			if wait < 1 || wait > 60 {
				wait = 10
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(wait) * time.Second):
			}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return fmt.Errorf("%s %s: %s: %s", method, strings.SplitN(path, "?", 2)[0], resp.Status, bytes.TrimSpace(data))
		}
		if out == nil || len(data) == 0 {
			return nil
		}
		return json.Unmarshal(data, out)
	}
}
