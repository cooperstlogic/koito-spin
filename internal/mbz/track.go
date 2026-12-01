package mbz

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

type MusicBrainzTrack struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	LengthMs int    `json:"length"`
}

type musicBrainzRecordingSearch struct {
	Recordings []MusicBrainzTrack `json:"recordings"`
}

const (
	recordingFmtStr = "%s/ws/2/recording/%s"
	// Finds the recording behind a release track ID ("tid" in the search index).
	recordingByTrackIDFmtStr = "%s/ws/2/recording?query=tid:%s&limit=1"
)

// GetTrack returns the recording with the given MBID. Some sources (Last.fm in
// particular) label a release track ID as the recording MBID; when the recording
// lookup 404s, GetTrack retries the ID as a release track ID and returns the
// recording it belongs to.
func (c *MusicBrainzClient) GetTrack(ctx context.Context, id uuid.UUID) (*MusicBrainzTrack, error) {
	track := new(MusicBrainzTrack)
	err := c.getEntity(ctx, recordingFmtStr, id, track)
	if err == nil {
		return track, nil
	}
	if !IsNotFound(err) {
		return nil, fmt.Errorf("GetTrack: %w", err)
	}

	search := new(musicBrainzRecordingSearch)
	if serr := c.getEntity(ctx, recordingByTrackIDFmtStr, id, search); serr != nil {
		return nil, fmt.Errorf("GetTrack: track ID fallback: %w", serr)
	}
	if len(search.Recordings) == 0 {
		return nil, fmt.Errorf("GetTrack: %w", err)
	}
	return &search.Recordings[0], nil
}
