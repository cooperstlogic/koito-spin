package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strconv"
	"time"

	"github.com/gabehf/koito/internal/cfg"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/logger"
	"github.com/google/uuid"
)

// A page of a lastfm.ghan.nl "lovedtracks" JSON export. Unlike recent
// tracks, a loved track's artist has a "name" rather than "#text".
type LastFMLovedPage struct {
	Track []LastFMLovedTrack `json:"track"`
}
type LastFMLovedTrack struct {
	Artist struct {
		Name string `json:"name"`
		MBID string `json:"mbid"`
	} `json:"artist"`
	MBID string     `json:"mbid"`
	Name string     `json:"name"`
	Date LastFMDate `json:"date"`
}

// ImportLastFMLovedFile loves the tracks in a last.fm loved tracks export,
// stamped with their last.fm love times. Loves only attach to tracks already
// in Koito, so import the listening history first. Tracks that match nothing
// are logged and skipped. Re-importing is harmless.
func ImportLastFMLovedFile(ctx context.Context, store db.LovedTrackStore, filename string) error {
	l := logger.FromContext(ctx)
	l.Info().Msgf("Beginning LastFM loved tracks import on file: %s", filename)
	file, err := os.Open(path.Join(cfg.ConfigDir(), "import", filename))
	if err != nil {
		return fmt.Errorf("ImportLastFMLovedFile: %w", err)
	}
	defer file.Close()

	export := make([]LastFMLovedPage, 0)
	if err := json.NewDecoder(file).Decode(&export); err != nil {
		return fmt.Errorf("ImportLastFMLovedFile: %w", err)
	}

	loved, unmatched := 0, 0
	for _, page := range export {
		for _, track := range page.Track {
			if track.Name == "" || track.Artist.Name == "" {
				l.Debug().Msg("Skipping invalid LastFM loved track")
				continue
			}
			lovedAt, err := lastFMTime(track.Date)
			if err != nil {
				l.Err(err).Msgf("Could not parse love time for %s - %s, skipping", track.Artist.Name, track.Name)
				continue
			}
			mbzID, err := uuid.Parse(track.MBID)
			if err != nil {
				mbzID = uuid.Nil
			}
			trackID, err := store.MatchTrackForLove(ctx, track.Artist.Name, track.Name, mbzID)
			if errors.Is(err, db.ErrNotFound) {
				l.Warn().Msgf("No track found for loved track %s - %s; love it on its track page", track.Artist.Name, track.Name)
				unmatched++
				continue
			}
			if err != nil {
				return fmt.Errorf("ImportLastFMLovedFile: %w", err)
			}
			if err := store.LoveTrack(ctx, 1, trackID, lovedAt, "lastfm"); err != nil {
				return fmt.Errorf("ImportLastFMLovedFile: %w", err)
			}
			loved++
		}
	}
	l.Info().Msgf("LastFM loved tracks import: %d loved, %d not found", loved, unmatched)
	return finishImport(ctx, filename, loved)
}

func lastFMTime(d LastFMDate) (time.Time, error) {
	if unix, err := strconv.ParseInt(d.Unix, 10, 64); err == nil {
		return time.Unix(unix, 0).UTC(), nil
	}
	return time.Parse("02 Jan 2006, 15:04", d.Text)
}
