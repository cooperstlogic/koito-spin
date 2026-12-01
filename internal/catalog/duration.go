package catalog

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/deezer"
	"github.com/gabehf/koito/internal/logger"
	"github.com/gabehf/koito/internal/mbz"
	"github.com/google/uuid"
)

// Pauses between retries when MusicBrainz answers 503. The backfill runs in the
// background, so it can afford to wait; live scrobbles do not retry.
var backfillRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second}

func getTrackWithRetry(ctx context.Context, mbzCaller mbz.MusicBrainzCaller, id uuid.UUID) (*mbz.MusicBrainzTrack, error) {
	track, err := mbzCaller.GetTrack(ctx, id)
	for _, delay := range backfillRetryDelays {
		if !mbz.IsUnavailable(err) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		track, err = mbzCaller.GetTrack(ctx, id)
	}
	return track, err
}

func BackfillTrackDurationsFromMusicBrainz(
	ctx context.Context,
	store db.TrackStore,
	mbzCaller mbz.MusicBrainzCaller,
) error {
	l := logger.FromContext(ctx)
	l.Info().Msg("BackfillTrackDurationsFromMusicBrainz: Starting backfill of track durations from MusicBrainz")

	var from int32 = 0

	for {
		l.Debug().Int32("ID", from).Msg("Fetching tracks to backfill from ID")
		tracks, err := store.GetTracksWithNoDurationButHaveMbzID(ctx, from)
		if err != nil {
			return fmt.Errorf("BackfillTrackDurationsFromMusicBrainz: failed to fetch tracks for duration backfill: %w", err)
		}

		// nil, nil means no more results
		if len(tracks) == 0 {
			if from == 0 {
				l.Info().Msg("BackfillTrackDurationsFromMusicBrainz: No tracks need updating. Skipping backfill...")
			} else {
				l.Info().Msg("BackfillTrackDurationsFromMusicBrainz: Backfill complete")
			}
			return nil
		}

		for _, track := range tracks {
			from = track.ID

			if track.MbzID == nil || *track.MbzID == uuid.Nil {
				continue
			}

			l.Debug().
				Str("title", track.Title).
				Str("mbz_id", track.MbzID.String()).
				Msg("BackfillTrackDurationsFromMusicBrainz: Backfilling duration from MusicBrainz")

			mbzTrack, err := getTrackWithRetry(ctx, mbzCaller, *track.MbzID)
			if err != nil {
				l.Err(err).
					Str("title", track.Title).
					Msg("BackfillTrackDurationsFromMusicBrainz: Failed to fetch track from MusicBrainz")
				continue
			}

			if mbzTrack.LengthMs <= 0 {
				l.Debug().
					Str("title", track.Title).
					Msg("BackfillTrackDurationsFromMusicBrainz: MusicBrainz track has no duration")
				continue
			}

			durationSeconds := int32(mbzTrack.LengthMs / 1000)

			err = store.UpdateTrack(ctx, db.UpdateTrackOpts{
				ID:       track.ID,
				Duration: durationSeconds,
			})
			if err != nil {
				l.Err(err).
					Str("title", track.Title).
					Msg("BackfillTrackDurationsFromMusicBrainz: Failed to update track duration")
			} else {
				l.Info().
					Str("title", track.Title).
					Int32("duration_seconds", durationSeconds).
					Msg("BackfillTrackDurationsFromMusicBrainz: Track duration backfilled successfully")
			}
		}
	}
}

// BackfillTrackDurationsFromDeezer fills lengths for tracks that still have
// none by searching Deezer for the artist and title. withMbzID picks which
// tracks to look at: those without a MusicBrainz ID (MusicBrainz can't help
// them), or those with one, as a fallback after the MusicBrainz backfill.
func BackfillTrackDurationsFromDeezer(
	ctx context.Context,
	store db.TrackStore,
	finder deezer.TrackLengthFinder,
	withMbzID bool,
) error {
	l := logger.FromContext(ctx).With().Bool("with_mbz_id", withMbzID).Logger()
	l.Info().Msg("BackfillTrackDurationsFromDeezer: Starting backfill of track durations from Deezer")

	var from int32
	var found, missed int
	for {
		tracks, err := store.GetTracksWithNoDuration(ctx, from, withMbzID)
		if err != nil {
			return fmt.Errorf("BackfillTrackDurationsFromDeezer: %w", err)
		}
		if len(tracks) == 0 {
			l.Info().Int("found", found).Int("not_found", missed).
				Msg("BackfillTrackDurationsFromDeezer: Backfill complete")
			return nil
		}

		for _, track := range tracks {
			from = track.ID
			names := make([]string, 0, len(track.Artists))
			for _, a := range track.Artists {
				names = append(names, a.Name)
			}

			seconds, err := finder.FindTrackLength(ctx, names, track.Title)
			if errors.Is(err, deezer.ErrNotFound) {
				missed++
				l.Debug().Str("title", track.Title).Strs("artists", names).
					Msg("BackfillTrackDurationsFromDeezer: No match on Deezer")
				continue
			} else if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				missed++
				l.Err(err).Str("title", track.Title).
					Msg("BackfillTrackDurationsFromDeezer: Deezer lookup failed")
				continue
			}

			err = store.UpdateTrack(ctx, db.UpdateTrackOpts{ID: track.ID, Duration: seconds})
			if err != nil {
				l.Err(err).Str("title", track.Title).
					Msg("BackfillTrackDurationsFromDeezer: Failed to update track duration")
				continue
			}
			found++
			l.Debug().Str("title", track.Title).Int32("duration_seconds", seconds).
				Msg("BackfillTrackDurationsFromDeezer: Track duration backfilled")
		}
	}
}
