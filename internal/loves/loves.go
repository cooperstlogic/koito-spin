// Package loves loves and unloves tracks and keeps loves in step with
// ListenBrainz (Koito → ListenBrainz) and Spotify's Liked Songs
// (Spotify → Koito), when those are configured.
package loves

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/lbzfeedback"
	"github.com/gabehf/koito/internal/logger"
	"github.com/gabehf/koito/internal/spotify"
	"github.com/gabehf/koito/internal/trackmatch"
	"github.com/google/uuid"
)

// Sources of a love.
const (
	SourceWeb     = "web"
	SourceLastFM  = "lastfm"
	SourceSpotify = "spotify"
)

// ListenBrainz is what the service needs from a ListenBrainz client.
type ListenBrainz interface {
	Loves(ctx context.Context) ([]lbzfeedback.Love, error)
	LookupRecording(ctx context.Context, artist, title string) (string, error)
	SetLoved(ctx context.Context, mbid, msid string, loved bool) error
}

// LikedSongs is what the service needs from a Spotify client.
type LikedSongs interface {
	SavedTracks(ctx context.Context) ([]spotify.SavedTrack, error)
}

type Service struct {
	store db.DB
	lbz   ListenBrainz // nil: don't sync to ListenBrainz
	spot  LikedSongs   // nil: don't sync from Spotify

	// One sync at a time, so two pushes can't race on the same recording.
	mu sync.Mutex
}

func NewService(store db.DB, lbz ListenBrainz, spot LikedSongs) *Service {
	return &Service{store: store, lbz: lbz, spot: spot}
}

// Love loves a track from the web UI or API and, in the background, on
// ListenBrainz.
func (s *Service) Love(ctx context.Context, userID, trackID int32) error {
	if err := s.store.LoveTrack(ctx, userID, trackID, time.Now(), SourceWeb); err != nil {
		return err
	}
	if s.lbz != nil {
		go s.pushInBackground(ctx, trackID, true)
	}
	return nil
}

// Unlove removes a love and, in the background, the love on ListenBrainz.
func (s *Service) Unlove(ctx context.Context, userID, trackID int32) error {
	if err := s.store.UnloveTrack(ctx, userID, trackID); err != nil {
		return err
	}
	if s.lbz != nil {
		go s.pushInBackground(ctx, trackID, false)
	}
	return nil
}

func (s *Service) pushInBackground(reqCtx context.Context, trackID int32, loved bool) {
	l := logger.FromContext(reqCtx)
	ctx, cancel := context.WithTimeout(logger.NewContext(l), 2*time.Minute)
	defer cancel()
	track, err := s.store.GetTrackForSync(ctx, trackID)
	if err != nil {
		l.Err(err).Msgf("Loves: Could not read track %d to update ListenBrainz", trackID)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lbLoves, err := s.lbz.Loves(ctx)
	if err != nil {
		l.Err(err).Msg("Loves: Could not read loves from ListenBrainz; the hourly sync will retry loves")
		return
	}
	if loved {
		err = s.pushLove(ctx, *track, lbLoves)
	} else {
		err = s.pushUnlove(ctx, *track, lbLoves)
	}
	if err != nil {
		l.Err(err).Msgf("Loves: Could not update ListenBrainz for %s - %s", firstArtist(track), track.Title)
	}
}

// SyncListenBrainz loves on ListenBrainz every love made in Koito or from
// Spotify that isn't there yet. Loves imported from Last.fm (and older ones
// with no source) are left alone: ListenBrainz gets those from Last.fm itself,
// often under another credit ("The Pink Room" by David Lynch rather than
// Angelo Badalamenti), so sending them would make duplicates. It never removes
// loves from ListenBrainz: only an unlove in Koito or on Spotify does.
func (s *Service) SyncListenBrainz(ctx context.Context) error {
	if s.lbz == nil {
		return nil
	}
	l := logger.FromContext(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	koito, err := s.store.GetLovedTracksForSync(ctx)
	if err != nil {
		return fmt.Errorf("SyncListenBrainz: %w", err)
	}
	lbLoves, err := s.lbz.Loves(ctx)
	if err != nil {
		return fmt.Errorf("SyncListenBrainz: %w", err)
	}
	sent, failed, toSync := 0, 0, 0
	for _, track := range koito {
		if track.Source != SourceWeb && track.Source != SourceSpotify {
			continue
		}
		toSync++
		if findLove(track, "", lbLoves) >= 0 {
			continue
		}
		if err := s.pushLove(ctx, track, lbLoves); err != nil {
			l.Warn().Err(err).Msgf("Loves: Could not love %s - %s on ListenBrainz", firstArtist(&track), track.Title)
			failed++
			continue
		}
		sent++
	}
	l.Info().Msgf("Loves: ListenBrainz sync: %d loves in Koito (%d made in Koito or from Spotify), %d on ListenBrainz, %d sent, %d could not be sent",
		len(koito), toSync, len(lbLoves), sent, failed)
	return nil
}

// pushLove loves a track on ListenBrainz unless it's already loved there.
// Callers hold s.mu.
func (s *Service) pushLove(ctx context.Context, track db.LovedTrackForSync, lbLoves []lbzfeedback.Love) error {
	if findLove(track, "", lbLoves) >= 0 {
		return nil
	}
	mbid, err := s.recordingMBID(ctx, track)
	if err != nil {
		return err
	}
	if mbid == "" {
		return errors.New("no MusicBrainz recording found, so ListenBrainz can't store the love")
	}
	if findLove(track, mbid, lbLoves) >= 0 {
		return nil
	}
	return s.lbz.SetLoved(ctx, mbid, "", true)
}

// pushUnlove clears the track's love on ListenBrainz, if it has one there.
// Callers hold s.mu.
func (s *Service) pushUnlove(ctx context.Context, track db.LovedTrackForSync, lbLoves []lbzfeedback.Love) error {
	i := findLove(track, "", lbLoves)
	if i < 0 {
		mbid, err := s.recordingMBID(ctx, track)
		if err != nil {
			return err
		}
		if i = findLove(track, mbid, lbLoves); i < 0 {
			return nil
		}
	}
	return s.lbz.SetLoved(ctx, lbLoves[i].MBID(), lbLoves[i].RecordingMSID, false)
}

// recordingMBID asks ListenBrainz which recording the track is, falling back
// to the track's own MBID (which, from Last.fm, is sometimes a release track
// ID rather than a recording).
func (s *Service) recordingMBID(ctx context.Context, track db.LovedTrackForSync) (string, error) {
	for _, artist := range track.Artists {
		mbid, err := s.lbz.LookupRecording(ctx, artist, track.Title)
		if err != nil {
			return "", err
		}
		if mbid != "" {
			return mbid, nil
		}
	}
	if track.MbzID != nil && *track.MbzID != uuid.Nil {
		return track.MbzID.String(), nil
	}
	return "", nil
}

// findLove returns the index of the ListenBrainz love for track, matching by
// recording MBID (the track's own, or mbid if given) or by artist and title.
func findLove(track db.LovedTrackForSync, mbid string, lbLoves []lbzfeedback.Love) int {
	mbids := map[string]bool{}
	if mbid != "" {
		mbids[strings.ToLower(mbid)] = true
	}
	if track.MbzID != nil && *track.MbzID != uuid.Nil {
		mbids[track.MbzID.String()] = true
	}
	title := normTitle(track.Title)
	for i, love := range lbLoves {
		if m := strings.ToLower(love.MBID()); m != "" && mbids[m] {
			return i
		}
		md := love.TrackMetadata
		if md == nil || normTitle(md.TrackName) != title {
			continue
		}
		if artistMatches(track.Artists, md.ArtistName) {
			return i
		}
	}
	return -1
}

// normTitle normalizes a title, ignoring remaster and year notes.
func normTitle(s string) string {
	return trackmatch.Normalize(trackmatch.StripReissueNotes(s))
}

// artistMatches compares a ListenBrainz artist credit ("A & B", "A feat. B")
// with a Koito track's artists.
func artistMatches(artists []string, credit string) bool {
	if trackmatch.ArtistMatches(artists, credit) {
		return true
	}
	for _, part := range trackmatch.ExpandArtists([]string{credit})[1:] {
		if trackmatch.ArtistMatches(artists, part) {
			return true
		}
	}
	// Koito splits collaborations into their artists; ListenBrainz keeps the
	// credit whole ("Kenny Barron & Dave Holland").
	c := " " + trackmatch.Normalize(credit) + " "
	for _, a := range artists {
		if n := trackmatch.Normalize(a); n != "" && strings.HasPrefix(c, " "+n+" ") {
			return true
		}
	}
	return false
}

func firstArtist(t *db.LovedTrackForSync) string {
	if len(t.Artists) == 0 {
		return ""
	}
	return t.Artists[0]
}

// SpotifyResult counts what one Spotify sync did.
type SpotifyResult struct {
	Liked, Matched, Loved, Unloved, NotFound int
}

// SyncSpotify loves every Liked Song that matches a track in Koito, dated
// when it was liked, and unloves Spotify-sourced loves whose song is no
// longer liked. Loves from elsewhere are never removed. Liked Songs that
// match no track (never played) are skipped and retried on the next sync.
func (s *Service) SyncSpotify(ctx context.Context) (*SpotifyResult, error) {
	if s.spot == nil {
		return nil, nil
	}
	l := logger.FromContext(ctx)
	saved, err := s.spot.SavedTracks(ctx)
	if err != nil {
		return nil, fmt.Errorf("SyncSpotify: %w", err)
	}
	res := &SpotifyResult{Liked: len(saved)}
	alreadyLoved := map[int32]bool{}
	loved, err := s.store.GetLovedTracksForSync(ctx)
	if err != nil {
		return nil, fmt.Errorf("SyncSpotify: %w", err)
	}
	for _, t := range loved {
		alreadyLoved[t.TrackID] = true
	}
	matched := map[int32]bool{}
	var newLoves []int32
	for _, st := range saved {
		trackID, err := s.matchSaved(ctx, st)
		if errors.Is(err, db.ErrNotFound) {
			l.Debug().Msgf("Loves: No track in Koito for Spotify Liked Song %s - %s", st.Artists[0], st.Title)
			res.NotFound++
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("SyncSpotify: %w", err)
		}
		res.Matched++
		if matched[trackID] {
			continue
		}
		matched[trackID] = true
		if alreadyLoved[trackID] {
			continue
		}
		if err := s.store.LoveTrack(ctx, 1, trackID, st.AddedAt, SourceSpotify); err != nil {
			return nil, fmt.Errorf("SyncSpotify: %w", err)
		}
		newLoves = append(newLoves, trackID)
		res.Loved++
	}

	// Unlikes. An empty list most likely means something went wrong, so
	// don't treat it as "everything was unliked".
	if len(saved) > 0 {
		fromSpotify, err := s.store.GetLovedTrackIDsBySource(ctx, SourceSpotify)
		if err != nil {
			return nil, fmt.Errorf("SyncSpotify: %w", err)
		}
		for _, id := range fromSpotify {
			if matched[id] {
				continue
			}
			track, err := s.store.GetTrackForSync(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("SyncSpotify: %w", err)
			}
			if err := s.store.UnloveTrack(ctx, 1, id); err != nil {
				return nil, fmt.Errorf("SyncSpotify: %w", err)
			}
			res.Unloved++
			l.Info().Msgf("Loves: Unloved %s - %s (no longer a Spotify Liked Song)", firstArtist(track), track.Title)
			if s.lbz != nil {
				s.mu.Lock()
				lbLoves, err := s.lbz.Loves(ctx)
				if err == nil {
					err = s.pushUnlove(ctx, *track, lbLoves)
				}
				s.mu.Unlock()
				if err != nil {
					l.Warn().Err(err).Msgf("Loves: Could not unlove %s - %s on ListenBrainz", firstArtist(track), track.Title)
				}
			}
		}
	}

	l.Info().Msgf("Loves: Spotify sync: %d Liked Songs, %d found in Koito, %d not played yet, %d newly loved, %d unloved",
		res.Liked, res.Matched, res.NotFound, res.Loved, res.Unloved)
	if len(newLoves) > 0 {
		if err := s.SyncListenBrainz(ctx); err != nil {
			l.Err(err).Msg("Loves: ListenBrainz sync after Spotify sync failed")
		}
	}
	return res, nil
}

// matchSaved finds the Koito track for a Liked Song, trying each credited
// artist (Koito may file a collaboration under any of them).
func (s *Service) matchSaved(ctx context.Context, st spotify.SavedTrack) (int32, error) {
	for _, artist := range st.Artists {
		id, err := s.store.MatchTrackForLove(ctx, artist, st.Title, uuid.Nil)
		if err == nil || !errors.Is(err, db.ErrNotFound) {
			return id, err
		}
	}
	return 0, db.ErrNotFound
}

// Run syncs Spotify (every spotifyEvery) and ListenBrainz (every lbzEvery)
// until ctx is done, starting with both right away.
func (s *Service) Run(ctx context.Context, spotifyEvery, lbzEvery time.Duration) {
	l := logger.FromContext(ctx)
	run := func(name string, f func(context.Context) error) {
		if err := f(ctx); err != nil && ctx.Err() == nil {
			l.Err(err).Msgf("Loves: %s sync failed; retrying later", name)
		}
	}
	syncSpotify := func(ctx context.Context) error { _, err := s.SyncSpotify(ctx); return err }
	if s.spot != nil {
		run("Spotify", syncSpotify)
	}
	if s.lbz != nil {
		run("ListenBrainz", s.SyncListenBrainz)
	}
	spotTick := time.NewTicker(spotifyEvery)
	lbzTick := time.NewTicker(lbzEvery)
	defer spotTick.Stop()
	defer lbzTick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-spotTick.C:
			if s.spot != nil {
				run("Spotify", syncSpotify)
			}
		case <-lbzTick.C:
			if s.lbz != nil {
				run("ListenBrainz", s.SyncListenBrainz)
			}
		}
	}
}
