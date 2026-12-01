// Package deezer looks up track lengths on Deezer's public search API, for tracks
// that have no MusicBrainz recording ID to look up instead.
package deezer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/gabehf/koito/internal/cfg"
	"github.com/gabehf/koito/queue"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// ErrNotFound means Deezer had no track matching both the artist and the title.
var ErrNotFound = errors.New("deezer: no matching track")

// TrackLengthFinder returns a track's length in seconds.
type TrackLengthFinder interface {
	FindTrackLength(ctx context.Context, artists []string, title string) (int32, error)
}

type Client struct {
	url          string
	userAgent    string
	requestQueue *queue.RequestQueue
}

const defaultURL = "https://api.deezer.com"

// Deezer allows 50 requests per 5 seconds per IP. The image client uses up to 5
// per second, so this one stays at 4 to leave headroom when both run at once.
const requestsPerSecond = 4

// Pauses before retrying after Deezer reports its quota exceeded.
var quotaRetryDelays = []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second}

func NewClient() *Client {
	return &Client{
		url:          defaultURL,
		userAgent:    cfg.UserAgent(),
		requestQueue: queue.NewRequestQueue(requestsPerSecond, requestsPerSecond),
	}
}

func (c *Client) Shutdown() {
	c.requestQueue.Shutdown()
}

type searchResponse struct {
	Data []struct {
		Title      string `json:"title"`
		TitleShort string `json:"title_short"`
		Duration   int32  `json:"duration"`
		Artist     struct {
			Name string `json:"name"`
		} `json:"artist"`
	} `json:"data"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Deezer's code for "Quota limit exceeded", sent with a 200 status.
const quotaExceededCode = 4

// FindTrackLength searches Deezer for the track and returns the length of the
// first result whose artist and title both match. It tries a fielded search
// (artist:"…" track:"…") first, then a plain one, then a fielded one for the
// title without version notes, then one for the lead artist of a combined
// credit ("A with B", "A, B").
func (c *Client) FindTrackLength(ctx context.Context, artists []string, title string) (int32, error) {
	if len(artists) == 0 || strings.TrimSpace(title) == "" {
		return 0, ErrNotFound
	}
	names := expandArtists(artists)
	// Deezer finds nothing when the query has a note its title words differently
	// ("Apache - Remastered" vs "Apache (2004 Remaster)"), so search without them.
	clean := strings.TrimSpace(stripReissueNotes(title))
	queries := []string{
		fielded(artists[0], clean),
		artists[0] + " " + clean,
	}
	if base := strings.TrimSpace(baseTitle(clean)); base != "" && base != clean {
		queries = append(queries, fielded(artists[0], base))
	}
	if len(names) > len(artists) {
		queries = append(queries, fielded(names[len(artists)], clean))
	}
	for _, q := range queries {
		resp, err := c.search(ctx, q)
		if err != nil {
			return 0, fmt.Errorf("FindTrackLength: %w", err)
		}
		for _, r := range resp.Data {
			if r.Duration <= 0 || !artistMatches(names, r.Artist.Name) {
				continue
			}
			if titlesMatch(title, r.Title) || titlesMatch(title, r.TitleShort) {
				return r.Duration, nil
			}
		}
	}
	return 0, ErrNotFound
}

func fielded(artist, title string) string {
	return fmt.Sprintf(`artist:"%s" track:"%s"`, stripQuotes(artist), stripQuotes(title))
}

var creditSeparators = regexp.MustCompile(`(?i)\s*,\s*|\s+(?:with|feat\.?|ft\.?|featuring)\s+`)

// expandArtists returns the artists followed by the parts of combined credits,
// so "Albert King with Stevie Ray Vaughan" also matches "Albert King". It does
// not split on "&" or "and", which are usually part of one name ("Simon &
// Garfunkel"). The first added part is the lead artist of the first credit.
func expandArtists(artists []string) []string {
	out := append([]string{}, artists...)
	for _, a := range artists {
		parts := creditSeparators.Split(a, -1)
		if len(parts) < 2 {
			continue
		}
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func (c *Client) search(ctx context.Context, q string) (*searchResponse, error) {
	endpoint := c.url + "/search/track?q=" + url.QueryEscape(q)
	resp, err := c.get(ctx, endpoint)
	for _, delay := range quotaRetryDelays {
		if err != nil || resp.Error == nil || resp.Error.Code != quotaExceededCode {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		resp, err = c.get(ctx, endpoint)
	}
	if err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("deezer error %d: %s", resp.Error.Code, resp.Error.Message)
	}
	return resp, nil
}

func (c *Client) get(ctx context.Context, endpoint string) (*searchResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	result := <-c.requestQueue.Enqueue(func(client *http.Client, done chan<- queue.RequestResult) {
		resp, err := client.Do(req)
		if err != nil {
			done <- queue.RequestResult{Err: err}
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			done <- queue.RequestResult{Err: fmt.Errorf("deezer: %s", resp.Status)}
			return
		}
		body, err := io.ReadAll(resp.Body)
		done <- queue.RequestResult{Body: body, Err: err}
	})
	if result.Err != nil {
		return nil, result.Err
	}
	out := new(searchResponse)
	if err := json.Unmarshal(result.Body, out); err != nil {
		return nil, fmt.Errorf("deezer: bad response: %w", err)
	}
	return out, nil
}

func stripQuotes(s string) string {
	return strings.ReplaceAll(s, `"`, "")
}

// artistMatches reports whether candidate is one of the track's artists,
// ignoring a leading "The" ("Beatles" matches "The Beatles").
func artistMatches(artists []string, candidate string) bool {
	c := strings.TrimPrefix(normalize(candidate), "the ")
	if c == "" {
		return false
	}
	for _, a := range artists {
		if strings.TrimPrefix(normalize(a), "the ") == c {
			return true
		}
	}
	return false
}

// titlesMatch compares titles after normalizing, ignoring remaster, mono,
// stereo and year notes on either side ("Apache - Remastered" matches
// "Apache (2004 Remaster)"). It then lets one side carry any other version
// note the other lacks ("(Live)", "- Edit", "[feat. X]"). So "Old Man"
// matches "Old Man - Live", but "Song - Part 1" doesn't match "Song - Part 2",
// "Song (Live)" doesn't match "Song (Demo)", and "Old Man" doesn't match
// "Old Man Blues".
func titlesMatch(a, b string) bool {
	na, nb := normalize(stripReissueNotes(a)), normalize(stripReissueNotes(b))
	if na == "" || nb == "" {
		return false
	}
	if na == nb {
		return true
	}
	ba, bb := normalize(baseTitle(a)), normalize(baseTitle(b))
	return ba != "" && ba == bb && (na == ba || nb == bb)
}

var (
	bracketed  = regexp.MustCompile(`\s*[\(\[][^\)\]]*[\)\]]`)
	dashSuffix = regexp.MustCompile(`\s+[-–—]\s+.*$`)
	featSuffix = regexp.MustCompile(`(?i)\s+(feat\.?|ft\.?|featuring)\s+.*$`)

	// A note that only says the recording was reissued: remaster, mono,
	// stereo, a year, or a mix of those ("Mono/Remastered 2001").
	reissueWords   = `(?:\d{4}|remaster(?:ed)?|digital(?:ly)?|mono|stereo|version|mix|and|/|;|\s)+`
	reissueBracket = regexp.MustCompile(`(?i)\s*[\(\[]` + reissueWords + `[\)\]]`)
	reissueDash    = regexp.MustCompile(`(?i)\s+[-–—]\s+` + reissueWords + `$`)
)

func stripReissueNotes(s string) string {
	s = reissueBracket.ReplaceAllString(s, "")
	return reissueDash.ReplaceAllString(s, "")
}

func baseTitle(s string) string {
	s = bracketed.ReplaceAllString(s, "")
	s = dashSuffix.ReplaceAllString(s, "")
	s = featSuffix.ReplaceAllString(s, "")
	return s
}

var stripMarks = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// normalize lowercases, folds accents, treats "&" as "and", and keeps only
// letters and digits separated by single spaces.
func normalize(s string) string {
	if folded, _, err := transform.String(stripMarks, s); err == nil {
		s = folded
	}
	s = strings.ToLower(strings.ReplaceAll(s, "&", " and "))
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(r)
			space = false
		} else {
			space = true
		}
	}
	return b.String()
}
